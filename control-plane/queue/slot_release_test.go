package queue

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 CDT-838 AC1 and AC4: every halt and every terminal state releases
// the run's slot inside its own transaction. These pins drive the machine's
// verbs with the queue wired as the machine's slot seam and nothing else — on
// the pre-fix tree the machine wrote no release row, so every case here fails
// at that lost-release seam.

// CDT-920 AC5 (driver evidence, item 4): the wait ledger pairs each wait
// intent with its own outcome row. A second wait after a closed wait is the one
// a halt closes; the closed first wait never takes a second outcome.
func TestCDT920SecondWaitClosesOnHaltAfterAClosedWait(t *testing.T) {
	q, eng, root := newTestQueue(t)
	ctx := context.Background()
	writeMap(t, root, ".claude/dev-team/models.local.json",
		`{"version":1,"concurrency":1}`)
	token := claim(t, eng, "R1")

	// Holder a holds the one slot; b waits (#1).
	if granted, err := q.Grant(ctx, "runner-a", token,
		request("R1", "a", "sonnet")); err != nil || !granted {
		t.Fatalf("Grant a: granted=%v err=%v", granted, err)
	}
	if granted, err := q.Grant(ctx, "runner-a", token,
		request("R1", "b", "sonnet")); err != nil || granted {
		t.Fatalf("Grant b: granted=%v err=%v", granted, err)
	}
	if got := stateOf(t, q, "R1", "b"); got != SlotWaiting {
		t.Fatalf("b = %q, want waiting", got)
	}
	// a releases; b's wait (#1) closes granted by the next admission.
	if err := q.Release(ctx, "runner-a", token, request("R1", "a", "sonnet")); err != nil {
		t.Fatalf("Release a: %v", err)
	}
	if granted, err := q.Grant(ctx, "runner-a", token,
		request("R1", "b", "sonnet")); err != nil || !granted {
		t.Fatalf("Grant b: granted=%v err=%v", granted, err)
	}
	if err := q.Release(ctx, "runner-a", token, request("R1", "b", "sonnet")); err != nil {
		t.Fatalf("Release b: %v", err)
	}
	// a re-holds; b waits again (#2) — the halt's closure must target #2.
	if granted, err := q.Grant(ctx, "runner-a", token,
		request("R1", "a", "sonnet")); err != nil || !granted {
		t.Fatalf("second Grant a: granted=%v err=%v", granted, err)
	}
	if granted, err := q.Grant(ctx, "runner-a", token,
		request("R1", "b", "sonnet")); err != nil || granted {
		t.Fatalf("second Grant b: granted=%v err=%v", granted, err)
	}
	m := run.New(eng, "R1")
	m.Slots = q
	if err := m.Halt(ctx, "runner-a", token, run.ReasonOperatorHalt,
		"stopped"); err != nil {
		t.Fatalf("Halt with a waiting second pair: %v", err)
	}
	if got := stateOf(t, q, "R1", "b"); got != SlotReleased {
		t.Fatalf("b after halt = %q, want released (the second wait closed)", got)
	}
	if got := stateOf(t, q, "R1", "a"); got != SlotReleased {
		t.Fatalf("a after halt = %q, want released", got)
	}
	if _, err := eng.RunState(ctx, "R1"); err != nil {
		t.Fatalf("replay after halt: %v", err)
	}
}

// heldRun claims, starts, and grants one run a slot, then returns the machine
// with the queue wired as its slot seam — the shape the node agent drives.
func heldRun(t *testing.T, q *Queue, eng *journal.Engine, runID string) (*run.Machine, int64) {
	t.Helper()
	ctx := context.Background()
	token := claim(t, eng, runID)
	granted, err := q.Grant(ctx, "runner-a", token, request(runID, runID, "sonnet"))
	if err != nil || !granted {
		t.Fatalf("Grant %s: %v (granted %v)", runID, err, granted)
	}
	if got := stateOf(t, q, runID, runID); got != SlotHeld {
		t.Fatalf("slot after the grant = %q, want held", got)
	}
	m := run.New(eng, runID)
	m.Slots = q
	return m, token
}

// lastEffectRow is the newest intent row of one effect, with its payload.
func lastEffectRow(t *testing.T, eng *journal.Engine, runID, effect string) (journal.Event, journal.Effect) {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var (
		out   journal.Event
		outEf journal.Effect
		found bool
	)
	for _, ev := range events {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var ef journal.Effect
		if err := json.Unmarshal(ev.Payload, &ef); err != nil || ef.Effect != effect {
			continue
		}
		if ef.IntentSeq != 0 {
			continue // the outcome row closes a pair; the intent is the record
		}
		out, outEf, found = ev, ef, true
	}
	if !found {
		t.Fatalf("run %s carries no %s intent row", runID, effect)
	}
	return out, outEf
}

// stateRowSeq is the seq of the row that landed one state name.
func stateRowSeq(t *testing.T, eng *journal.Engine, runID, state string) int64 {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		switch {
		case ev.Kind == journal.KindRunHalted && state != "" &&
			strings.HasPrefix(state, string(journal.StatusHalted)+":") &&
			strings.HasSuffix(state, haltReasonOf(t, ev)):
			return ev.Seq
		case ev.Kind == journal.KindRunCompleted && state == string(journal.StatusCompleted):
			return ev.Seq
		case ev.Kind == journal.KindRunFailed && state == string(journal.StatusFailed):
			return ev.Seq
		}
	}
	t.Fatalf("run %s carries no row for state %s", runID, state)
	return 0
}

// haltReasonOf is the reason a run_halted row names.
func haltReasonOf(t *testing.T, ev journal.Event) string {
	t.Helper()
	var p journal.HaltPayload
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		t.Fatalf("run_halted payload: %v", err)
	}
	return p.Reason
}

// pinReleaseRows is AC1's ledger proof for one close: the slot carries its
// release pair, the release intent names the state as its cause, and the pair
// landed ahead of the row that moved the state (the CDT-721-C4 order, now
// inside one fence).
func pinReleaseRows(t *testing.T, eng *journal.Engine, runID, cause string) {
	t.Helper()
	intent, ef := lastEffectRow(t, eng, runID, EffectRelease)
	if ef.IntentSeq != 0 {
		t.Fatalf("the newest %s row is an outcome, want the intent", EffectRelease)
	}
	var ri releaseIntent
	if err := json.Unmarshal(ef.Intent, &ri); err != nil {
		t.Fatalf("release intent payload: %v", err)
	}
	if ri.Cause != cause {
		t.Errorf("release cause = %q, want %q", ri.Cause, cause)
	}
	stateSeq := stateRowSeq(t, eng, runID, cause)
	if intent.Seq >= stateSeq {
		t.Errorf("release intent seq %d is not ahead of the %s row seq %d",
			intent.Seq, cause, stateSeq)
	}
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range st.Effects {
		if e.Seq == intent.Seq && e.Pending() {
			t.Errorf("the release intent %d has no outcome row: the pair dangles", intent.Seq)
		}
	}
}

// AC4: the machine's whole named halt set, driven halt by halt on a run that
// holds a slot. The set is journal.HaltReasons — the closed vocabulary the fold
// accepts — so a reason added to the machine runs here the moment it is legal
// to journal, and ships only with its release pinned. CDT-920 AC5 releases the
// slot for every reason, including workflow_halt and operator_ask; the host
// session may remain parked after its slot closes.
func TestEveryNamedHaltReleasesItsSlot(t *testing.T) {
	for _, reason := range journal.HaltReasons {
		t.Run(reason, func(t *testing.T) {
			q, eng, _ := newTestQueue(t)
			ctx := context.Background()
			runID := "HALT-" + strings.ToUpper(reason)
			m, token := heldRun(t, q, eng, runID)

			if err := m.Halt(ctx, "runner-a", token, reason, "the pin"); err != nil {
				t.Fatalf("Halt %s: %v", reason, err)
			}
			// CDT-920 AC5: the session may stay parked, but its slot closes
			// with every halt, including workflow_halt and operator_ask.
			if got := stateOf(t, q, runID, runID); got != SlotReleased {
				t.Fatalf("slot after halted:%s = %q, want released", reason, got)
			}
			pinReleaseRows(t, eng, runID, string(journal.StatusHalted)+":"+reason)
		})
	}
}

// AC1: both terminal states release in their own transaction.
func TestTerminalStatesReleaseTheSlot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close func(t *testing.T, m *run.Machine, token int64) error
		cause string
	}{
		{
			name: "completed",
			close: func(t *testing.T, m *run.Machine, token int64) error {
				return m.Complete(context.Background(), "runner-a", token, nil, nil)
			},
			cause: string(journal.StatusCompleted),
		},
		{
			name: "failed",
			close: func(t *testing.T, m *run.Machine, token int64) error {
				return m.Fail(context.Background(), "runner-a", token, "the pin")
			},
			cause: string(journal.StatusFailed),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, eng, _ := newTestQueue(t)
			m, token := heldRun(t, q, eng, "TERM-"+strings.ToUpper(tc.name))
			if err := tc.close(t, m, token); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if got := stateOf(t, q, "TERM-"+strings.ToUpper(tc.name),
				"TERM-"+strings.ToUpper(tc.name)); got != SlotReleased {
				t.Fatalf("slot after %s = %q, want released", tc.name, got)
			}
			pinReleaseRows(t, eng, "TERM-"+strings.ToUpper(tc.name), tc.cause)
		})
	}
}

// AC1: the release contract is the ledger's own row, never a field the caller
// carries. A held row whose grant named no host and no model — the row the
// stop verb used to skip, because its release request refused a nameless host —
// releases on what the row carries.
func TestHeldRowWithNoHostInItsGrantStillReleases(t *testing.T) {
	q, eng, _ := newTestQueue(t)
	ctx := context.Background()
	const runID = "HOSTLESS"
	token := claim(t, eng, runID)

	// The held row, written as a grant intent that names nothing but the runner.
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: EffectGrant, Intent: json.RawMessage(`{"runner":"` + runID + `"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	ev.IdempotencyKey = GrantKey(runID, runID, 1)
	if _, _, err := eng.AppendChecked(ctx, ev); err != nil {
		t.Fatalf("append the nameless grant: %v", err)
	}
	if got := stateOf(t, q, runID, runID); got != SlotHeld {
		t.Fatalf("slot = %q, want held", got)
	}

	m := run.New(eng, runID)
	m.Slots = q
	if err := m.Halt(ctx, "runner-a", token, run.ReasonOperatorHalt, "the pin"); err != nil {
		t.Fatalf("Halt: %v", err)
	}
	if got := stateOf(t, q, runID, runID); got != SlotReleased {
		t.Fatalf("slot after the halt = %q, want released — a nameless grant still closes", got)
	}
}

// AC3: the caps fold the same rows the surface shows. A host capped to one run
// admits its second run the moment the first halts — the halt's own transaction
// released the slot, with no serve-time mask between the surface and the caps.
func TestCapsFoldCountsTheHaltRelease(t *testing.T) {
	q, eng, root := newTestQueue(t)
	ctx := context.Background()
	writeMap(t, root, ".claude/dev-team/models.local.json",
		`{"version":1,"host_run_limit":{"testhost":1}}`)

	first, second := "CAP-A", "CAP-B"
	mA, tokA := heldRun(t, q, eng, first)

	tokB := claim(t, eng, second)
	granted, err := q.Grant(ctx, "runner-a", tokB, hostRequest(second, "sonnet", "testhost"))
	if err != nil || granted {
		t.Fatalf("the second run on a capped host: granted %v, err %v, want the wait", granted, err)
	}
	if got := stateOf(t, q, second, second); got != SlotWaiting {
		t.Fatalf("second run slot = %q, want waiting", got)
	}

	if err := mA.Halt(ctx, "runner-a", tokA, run.ReasonOperatorHalt, "the cap proof"); err != nil {
		t.Fatalf("Halt: %v", err)
	}
	if got := stateOf(t, q, first, first); got != SlotReleased {
		t.Fatalf("first run slot = %q, want released", got)
	}

	// The same host, the same cap, read over the repaired ledger.
	granted, err = q.Grant(ctx, "runner-a", tokB, hostRequest(second, "sonnet", "testhost"))
	if err != nil || !granted {
		t.Fatalf("the waiter after the halt: granted %v, err %v, want the slot", granted, err)
	}
	if got := stateOf(t, q, second, second); got != SlotHeld {
		t.Fatalf("second run slot = %q, want held", got)
	}
}

// AC4: the closed set is the assertion's source. The named halt constants the
// machine declares must be exactly the set these pins drive — a new reason in
// control-plane/run/machine.go fails here until the fold and the pin carry it.
func TestMachineHaltReasonsAreThePinnedSet(t *testing.T) {
	declared := machineReasonConstants(t)
	if len(declared) == 0 {
		t.Fatal("control-plane/run/machine.go declares no Reason constants")
	}
	for _, r := range journal.HaltReasons {
		if !declared[r] {
			t.Errorf("journal.HaltReasons names %q, which the machine declares no constant for", r)
		}
	}
	want := map[string]bool{}
	for _, r := range journal.HaltReasons {
		want[r] = true
	}
	for r := range declared {
		if !want[r] {
			t.Errorf("the machine declares halt reason %q, which is not in the pinned set — "+
				"pin its slot release before it ships", r)
		}
	}
}

// machineReasonConstants reads the halt-reason constants out of the machine's
// own source, so the closed set has one source and the proof cannot drift from
// it.
func machineReasonConstants(t *testing.T) map[string]bool {
	t.Helper()
	path := filepath.Join("..", "run", "machine.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	out := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range spec.Names {
			if !strings.HasPrefix(name.Name, "Reason") || i >= len(spec.Values) {
				continue
			}
			lit, ok := spec.Values[i].(*ast.BasicLit)
			if !ok {
				continue
			}
			v, err := strconv.Unquote(lit.Value)
			if err != nil {
				continue
			}
			out[v] = true
		}
		return true
	})
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}
