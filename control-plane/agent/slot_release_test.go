package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 CDT-838 AC1: the halt, completion, and failure of a host-admitted
// run close its queue slot inside the same transaction that writes the state.
// These pins run the node agent's own paths; on the pre-fix tree the release was
// a separate best-effort call, so each one fails at that lost-release seam.

// dyingReleaser is the real queue with its standalone Release verb broken — the
// release write that dies before the state row, which is the CDT-721-C4 fail-open
// window. The machine's fold rides the same queue, so the slot still closes
// inside the halt's transaction.
type dyingReleaser struct{ *queue.Queue }

func (dyingReleaser) Release(context.Context, string, int64, queue.Request) error {
	return errors.New("test: the release write died")
}

// releaseCauseOfRun is the cause the run's newest slot.release intent names.
func releaseCauseOfRun(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	cause, found := "", false
	for _, ev := range events {
		if ev.Kind != journal.KindSideEffect || !ev.IntentRow() {
			continue
		}
		var ef journal.Effect
		if err := json.Unmarshal(ev.Payload, &ef); err != nil || ef.Effect != journal.EffectSlotRelease {
			continue
		}
		var payload struct {
			Cause string `json:"cause"`
		}
		if err := json.Unmarshal(ef.Intent, &payload); err != nil {
			t.Fatalf("release intent payload: %v", err)
		}
		cause, found = payload.Cause, true
	}
	if !found {
		t.Fatalf("run %s carries no slot.release intent row", runID)
	}
	return cause
}

// AC1: a stop whose best-effort release write dies still closes the slot — the
// halt carries the release with it, so the run leaves no held slot behind.
func TestStopReleasesTheSlotWhenTheReleaseVerbDies(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir()) // no global layer: the shipped caps stand
	writeHostRunCap(t, 2)
	q := admissionQueue(t, eng)
	ctx := context.Background()

	a := nativeAgent()
	a.NewQueue = func(*journal.Engine) Admitter { return dyingReleaser{q} }
	req := startReq("SLOT-DIE", "sh")
	req.Host = admissionHost
	req.Args = []string{"-c", "while :; do sleep 0.05; done"}
	done := supervise(t, a, eng, req)
	waitRunner(t, eng, "SLOT-DIE")

	if err := a.Stop(ctx, eng, "SLOT-DIE", time.Second); err != nil {
		t.Fatalf("Stop with a dead release verb: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("supervise with a dead release verb: %v", err)
	}
	if got := state(t, eng, "SLOT-DIE").Name(); got != "halted:operator_halt" {
		t.Fatalf("state = %s, want halted:operator_halt", got)
	}
	if got := slotStateOf(t, q, "SLOT-DIE"); got != queue.SlotReleased {
		t.Fatalf("slot = %q, want released — the halt carried the release", got)
	}
	if got := releaseCauseOfRun(t, eng, "SLOT-DIE"); got != "halted:operator_halt" {
		t.Fatalf("release cause = %q, want halted:operator_halt", got)
	}
}

// AC1 and the CDT-721-C4 amendment: the watchdog's stalled halt releases its
// slot with the halt. The re-admission re-enters the gate and re-grants; it no
// longer rides a held grant it kept for itself.
func TestStalledHaltReleasesItsSlotAndTheReAdmissionReGrants(t *testing.T) {
	eng := newEngine(t)
	q := admissionQueue(t, eng)
	ctx := context.Background()

	clk := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	const (
		runID = "SLOT-STALL"
		owner = "node-agent-1"
	)
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit } // the fixture's 1 s limit
	m.Now = func() time.Time { return clk }
	m.Slots = q
	token, err := m.Claim(ctx, owner, "CDT-838", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	adReq := queue.Request{RunID: runID, Runner: runID, Model: "sonnet", Host: admissionHost}
	granted, err := q.Grant(ctx, owner, token, adReq)
	if err != nil || !granted {
		t.Fatalf("grant: %v (granted %v)", err, granted)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotHeld {
		t.Fatalf("slot after the grant = %q, want held", got)
	}

	clk = clk.Add(3 * time.Second)
	halted, err := m.Watchdog(ctx, owner, token)
	if err != nil || !halted {
		t.Fatalf("watchdog past the limit: halted=%v err=%v", halted, err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:stalled" {
		t.Fatalf("state = %s, want halted:stalled", got)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotReleased {
		t.Fatalf("slot after the stalled halt = %q, want released", got)
	}
	if got := releaseCauseOfRun(t, eng, runID); got != "halted:stalled" {
		t.Fatalf("release cause = %q, want halted:stalled", got)
	}

	// The re-admission re-grants through the queue: a fresh grant row, not a
	// re-derived held row.
	if err := m.Resume(ctx, owner, token); err != nil {
		t.Fatalf("the stalled resume: %v", err)
	}
	granted, err = q.Grant(ctx, owner, token, adReq)
	if err != nil || !granted {
		t.Fatalf("the re-admission grant: %v (granted %v), want the slot", err, granted)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotHeld {
		t.Fatalf("slot after the re-admission = %q, want held", got)
	}
	if n := countEffectRows(t, eng, runID, journal.EffectSlotRelease); n != 2 {
		t.Fatalf("slot.release rows = %d, want the one pair the halt wrote", n)
	}
}

func TestCDT920StopFromHaltedReleasesLeakedSlot(t *testing.T) {
	eng := newEngine(t)
	q := admissionQueue(t, eng)
	ctx := context.Background()
	const runID = "SLOT-HALTED-STOP"
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, "node-agent-1", "CDT-920", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "node-agent-1", token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	granted, err := q.Grant(ctx, "node-agent-1", token, queue.Request{
		RunID: runID, Runner: runID, Model: "sonnet", Host: admissionHost,
	})
	if err != nil || !granted {
		t.Fatalf("grant = %v, %v", granted, err)
	}
	if err := m.Halt(ctx, "node-agent-1", token, run.ReasonWorkflowHalt, "leaked slot fixture"); err != nil {
		t.Fatal(err)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotHeld {
		t.Fatalf("leaked slot = %q, want held", got)
	}
	if err := nativeAgent().Stop(ctx, eng, runID, time.Second); err != nil {
		t.Fatalf("Stop from halted workflow_halt: %v", err)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotReleased {
		t.Fatalf("slot after Stop = %q, want released", got)
	}
	if got := releaseCauseOfRun(t, eng, runID); got != "halted:operator_halt" {
		t.Fatalf("release cause = %q, want halted:operator_halt", got)
	}
}
