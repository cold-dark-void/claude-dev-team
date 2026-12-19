package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// ---------------------------------------------------------------------------
// SPEC-054 CDT-834 — the boundary park, the boundary report, the resume's
// continue prompt
// ---------------------------------------------------------------------------

// AC1: the park ends the supervision at the step boundary the correction rides.
// The verb's fold (run.Machine.SuspendClose) wrote run_suspended, the slot
// release, and the lease release; the supervision reads the state on its poll
// tick, stops the runner with its shim, removes the run files, and exits with
// nothing written — a park names no failure (D1), so no halt row lands.
func TestSuspendEndsTheSupervisionAndTheRunner(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-834-AC1"
	ctx := context.Background()
	a := nativeAgent()
	req := startReq(runID, `printf 'sess-1\n'; sleep 30`)
	done := supervise(t, a, eng, req)
	st := waitRunner(t, eng, runID)
	rec, err := readPIDFile(runID)
	if err != nil {
		t.Fatal(err)
	}

	m := run.New(eng, runID)
	if err := m.SuspendClose(ctx, st.Owner, st.Token, 0, "", nil,
		journal.SuspendPayload{Detail: "suspended by the operator"}); err != nil {
		t.Fatalf("suspend fold: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the supervision of a parked run ended with %v, want the quiet exit", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the parked run's supervision never ended at the boundary")
	}
	if got := probePID(rec.RunnerPID); got == processAlive {
		t.Errorf("the parked run's runner pid %d is alive after the boundary", rec.RunnerPID)
	}
	if rec, err := readPIDFile(runID); err != nil || rec.RunnerPID > 0 {
		t.Errorf("the parked run keeps its pid record (%+v, %v): the run files go with the unload",
			rec, err)
	}
	after := state(t, eng, runID)
	if after.Name() != "suspended" {
		t.Fatalf("state = %s, want suspended", after.Name())
	}
	if after.Halt != nil {
		t.Errorf("the park wrote a halt (%s), want none (D1)", after.Halt.Reason)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("run_halted rows = %d, want none", n)
	}
}

// AC7 (SPEC-054): the operator's Stop reaches a parked run. The park's unload
// ended the runner, removed the run files, and dropped the lease, so the verb
// signals nothing and writes no slot row: it lands the named halt alone.
func TestStopFromSuspendedClosesTheParkedRun(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-834-AC7"
	ctx := context.Background()
	a := nativeAgent()
	done := supervise(t, a, eng, startReq(runID, `printf 'sess-1\n'; sleep 30`))
	st := waitRunner(t, eng, runID)

	m := run.New(eng, runID)
	if err := m.SuspendClose(ctx, st.Owner, st.Token, 0, "", nil,
		journal.SuspendPayload{Detail: "suspended by the operator"}); err != nil {
		t.Fatalf("suspend fold: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the parked run's supervision ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the parked run's supervision never ended at the boundary")
	}

	if err := a.Stop(ctx, eng, runID, DefaultGrace); err != nil {
		t.Fatalf("stop a suspended run: %v", err)
	}
	after := state(t, eng, runID)
	if after.Name() != "halted:operator_halt" {
		t.Fatalf("state after the stop = %s, want halted:operator_halt", after.Name())
	}
	if after.Halt == nil || !strings.Contains(after.Halt.Detail, "suspended") {
		t.Errorf("the halt detail = %+v, want it to name the park", after.Halt)
	}
	if n := countEffectRows(t, eng, runID, EffectStop); n != 0 {
		t.Errorf("the stop of a parked run wrote %d agent.stop rows, want none: "+
			"the park left no runner to signal", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunClaimed); n != 1 {
		t.Errorf("run_claimed rows = %d, want the run's one original claim", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunSuspended); n != 1 {
		t.Errorf("run_suspended rows = %d, want the park's one row", n)
	}
}

// AC4: the boundary report the chief asks for. The runner's shim answers with
// every item the unload ends, each by its own name.
func TestSuspendBlockersReadsTheRunnersBoundary(t *testing.T) {
	newEngine(t) // the record root the pidfile is read from
	runID := "CDT-834-AC4"
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "shim.sock")
	// Serve ignores its context: the shim ends when its runner does, so the
	// test stops it on the way out (SPEC-044 CDT-829 AC5's stop verb).
	t.Cleanup(func() { _, _ = shim.NewClient(sock).Stop(0) })
	go func() {
		_ = shim.Serve(t.Context(), shim.Config{Spec: shim.Spec{
			RunID: runID, Command: "sh", Args: []string{"-c", "sleep 30"},
		}, SocketPath: sock, Logf: func(string, ...any) {},
			Blockers: func() ([]journal.Blocker, bool) {
				return []journal.Blocker{
					{Kind: journal.BlockerSubagent, Name: "ic5-impl"},
					{Kind: journal.BlockerShell, Name: "npm test"},
				}, true
			}})
	}()
	client := shim.NewClient(sock)
	deadline := time.Now().Add(10 * time.Second)
	for {
		rep, err := client.Status()
		if err == nil && rep.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shim never served %s", sock)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := writePIDRecord(runID, pidRecord{RunnerPID: 1, SupervisorPID: os.Getpid(),
		StartedTS: time.Now().Unix(), RunnerType: RunnerNative, ShimSocket: sock}); err != nil {
		t.Fatal(err)
	}

	a := &Agent{}
	items, observed, err := a.SuspendBlockers(runID)
	if err != nil {
		t.Fatalf("suspend blockers: %v", err)
	}
	if !observed {
		t.Error("the report of a shim with a reader answers unobserved")
	}
	want := []journal.Blocker{
		{Kind: journal.BlockerSubagent, Name: "ic5-impl"},
		{Kind: journal.BlockerShell, Name: "npm test"},
	}
	if len(items) != len(want) {
		t.Fatalf("blockers = %+v, want %+v", items, want)
	}
	for i := range want {
		if items[i] != want[i] {
			t.Errorf("blocker %d = %+v, want %+v", i, items[i], want[i])
		}
	}
}

// AC4/D4: a run with no shim, and a shim that speaks no boundary reading, are
// both the vacuous check — no items, observed false, no error. The check is
// skipped; nothing is guessed, and the refusal never fires on a host that
// cannot observe its own boundary.
func TestSuspendBlockersIsVacuousWithoutAReading(t *testing.T) {
	newEngine(t) // the record root the pidfile is read from
	a := &Agent{}
	items, observed, err := a.SuspendBlockers("CDT-834-NONE")
	if err != nil {
		t.Fatalf("suspend blockers with no pidfile: %v", err)
	}
	if observed || len(items) != 0 {
		t.Errorf("no pidfile answers (%+v, observed %v), want nothing observed", items, observed)
	}

	// A pidfile that names a shim socket the process cannot reach: a stale
	// socket is no reading either.
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "shim.sock")
	if err := writePIDRecord("CDT-834-STALE", pidRecord{RunnerPID: 1, SupervisorPID: os.Getpid(),
		StartedTS: time.Now().Unix(), RunnerType: RunnerNative, ShimSocket: sock}); err != nil {
		t.Fatal(err)
	}
	items, observed, err = a.SuspendBlockers("CDT-834-STALE")
	if err != nil {
		t.Fatalf("suspend blockers with a dead shim: %v", err)
	}
	if observed || len(items) != 0 {
		t.Errorf("a dead shim answers (%+v, observed %v), want nothing observed", items, observed)
	}

	// A live shim whose host exposes no boundary reading: the vacuous answer
	// (D4), not a clean reading.
	live := filepath.Join(dir, "live.sock")
	t.Cleanup(func() { _, _ = shim.NewClient(live).Stop(0) })
	go func() {
		_ = shim.Serve(t.Context(), shim.Config{Spec: shim.Spec{
			RunID: "CDT-834-VAC", Command: "sh", Args: []string{"-c", "sleep 30"},
		}, SocketPath: live, Logf: func(string, ...any) {}})
	}()
	c := shim.NewClient(live)
	ready := time.Now().Add(10 * time.Second)
	for {
		if rep, err := c.Status(); err == nil && rep.Running {
			break
		}
		if time.Now().After(ready) {
			t.Fatalf("the shim never served %s", live)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := writePIDRecord("CDT-834-VAC", pidRecord{RunnerPID: 1, SupervisorPID: os.Getpid(),
		StartedTS: time.Now().Unix(), RunnerType: RunnerNative, ShimSocket: live}); err != nil {
		t.Fatal(err)
	}
	items, observed, err = a.SuspendBlockers("CDT-834-VAC")
	if err != nil {
		t.Fatalf("suspend blockers of a readerless shim: %v", err)
	}
	if observed {
		t.Error("a live shim with no reader reports a boundary reading it does not have")
	}
	if len(items) != 0 {
		t.Errorf("a readerless shim names %d items, want none: %+v", len(items), items)
	}
}

// AC2/AC5: the operator's resume of a parked run is the run's next spawn. The
// leg moves the state on the no-budget edge before any side-effect row is
// written (the queue's rows and the orphan kill are running-only, SPEC-044
// CDT-721-C4), so the resumed runner starts, the run gains no claim row, and the
// park's record clears.
func TestResumeOfAParkedRunSpawnsTheNextAttempt(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-834-AC2"
	ctx := context.Background()
	a := nativeAgent()
	done := supervise(t, a, eng, startReq(runID, `printf 'sess-1\n'; sleep 30`))
	st := waitRunner(t, eng, runID)

	m := run.New(eng, runID)
	if err := m.SuspendClose(ctx, st.Owner, st.Token, 0, "", nil,
		journal.SuspendPayload{Detail: "suspended by the operator"}); err != nil {
		t.Fatalf("suspend fold: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the parked run's supervision ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the parked run's supervision never ended at the boundary")
	}

	req := startReq(runID, `printf 'sess-2\n'; sleep 30`)
	req.OperatorResume = true
	resume := supervise(t, a, eng, req)
	after := waitRunner(t, eng, runID)
	if after.Name() != "running" {
		t.Fatalf("state after the resume = %s, want running", after.Name())
	}
	if after.Suspend != nil {
		t.Errorf("the resumed run keeps the park record: %+v", after.Suspend)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunResumed); n != 1 {
		t.Errorf("run_resumed rows = %d, want the resume's one row", n)
	}
	if p := newestResumePayload(t, eng, runID); !p.NoBudget {
		t.Errorf("the resume row = %+v, want the no-budget marker (AC2, D3)", p)
	}
	if n := countStartIntents(t, eng, runID); n != 2 {
		t.Errorf("agent.start intents = %d, want the run's spawn and the resume's (AC5)", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunClaimed); n != 1 {
		t.Errorf("run_claimed rows = %d, want the run's one original claim (AC2)", n)
	}

	if err := a.Stop(ctx, eng, runID, DefaultGrace); err != nil {
		t.Fatalf("stop the resumed run: %v", err)
	}
	select {
	case <-resume:
	case <-time.After(10 * time.Second):
		t.Fatal("the resumed supervision never ended")
	}
}

// newestResumePayload is the payload of a run's newest run_resumed row.
func newestResumePayload(t *testing.T, eng *journal.Engine, runID string) journal.ResumePayload {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out journal.ResumePayload
	found := false
	for _, r := range rows {
		if r.Kind != journal.KindRunResumed {
			continue
		}
		var p journal.ResumePayload
		if err := json.Unmarshal(r.Payload, &p); err != nil {
			t.Fatalf("decode the resume row: %v", err)
		}
		out, found = p, true
	}
	if !found {
		t.Fatal("the run carries no run_resumed row")
	}
	return out
}

// AC8: the resume off an unload prompts the parent. The prompt is one turn that
// names every subagent and background shell the restart ended — the S41 idle
// shape (a loaded session with no turn for ~10 hours) is what it closes. The
// frame the child read carries the captured session id and the text, and the
// journal carries one closed agent.continue pair for the attempt.
func TestResumePromptsTheParentWithTheEndedSubagents(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-834-AC8"
	out := firstFrameFile(t)
	sc := &sessionCapture{}
	a := &Agent{Runner: Native{Stdout: sc, Stderr: io.Discard}}

	const prompt = "The runner restart ended the subagent ic5-impl and the " +
		"background shell npm test. Continue the work: report on each and carry on."
	req := startReq(runID,
		`printf 'sess-1\n'; read l; printf '%s\n' "$l" > "$CDT665_TEST_FIRST_FRAME_OUT"`)
	req.Continue = prompt
	req.ContinueFrame = premiseTestFrame
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	sessionID, delivered := readFirstFrame(t, out)
	if sessionID != "sess-1" || delivered != prompt {
		t.Errorf("the resumed parent read (%q, %q), want the captured id and the prompt",
			sessionID, delivered)
	}
	key := "agent:continue:" + runID + "#1"
	e := effectByKey(t, eng, runID, key)
	if e.Effect != EffectContinue || e.Pending() {
		t.Fatalf("continue effect = %+v, want a closed agent.continue row pair", e)
	}
	if !strings.Contains(string(e.Intent), prompt) {
		t.Errorf("intent %s does not carry the prompt text", e.Intent)
	}
	if !strings.Contains(string(e.Outcome), `"delivered":true`) {
		t.Errorf("outcome %s does not close the delivery", e.Outcome)
	}
	if n := countEffectRows(t, eng, runID, EffectContinue); n != 2 {
		t.Errorf("agent.continue rows = %d, want the intent and its outcome", n)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Errorf("state = %s, want completed", st.Name())
	}
}

// The prompt rides a resume only: a plain start carries no continue text and
// the session's first turn stays the premise's (CDT-665). A start that names
// no prompt writes no agent.continue row at all.
func TestStartWithNoContinuePromptWritesNoContinueRow(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-834-NOAC8"
	out := firstFrameFile(t)
	sc := &sessionCapture{}
	a := &Agent{Runner: Native{Stdout: sc, Stderr: io.Discard}}
	req := startReq(runID,
		`printf 'sess-1\n'; read l; printf '%s\n' "$l" > "$CDT665_TEST_FIRST_FRAME_OUT"`)
	req.Premise = "the plain premise"
	req.PremiseFrame = premiseTestFrame
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if n := countEffectRows(t, eng, runID, EffectContinue); n != 0 {
		t.Errorf("agent.continue rows = %d, want none for a start that names no prompt", n)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want the plain start's pair", n)
	}
	if _, delivered := readFirstFrame(t, out); delivered != "the plain premise" {
		t.Errorf("the child read %q, want the premise and nothing else", delivered)
	}
}

// leaseMatchesReplay pins SPEC-044 CDT-881 AC1's invariant at the node: the lease
// row's (owner, token) equals the replayed (owner, token). A row that names a
// token the journal never carried fences every write its own owner makes next.
func leaseMatchesReplay(t *testing.T, eng *journal.Engine, runID, owner string, token int64) {
	t.Helper()
	st := state(t, eng, runID)
	if st.Owner != owner || st.Token != token {
		t.Fatalf("replayed owner/token = %q/%d, want %q/%d", st.Owner, st.Token, owner, token)
	}
	l, err := run.New(eng, runID).ReadLease(context.Background())
	if err != nil {
		t.Fatalf("read the lease of %s: %v", runID, err)
	}
	if l.Owner != st.Owner || l.Token != st.Token {
		t.Fatalf("lease row = %q/%d over replayed %q/%d: the row and the journal diverge",
			l.Owner, l.Token, st.Owner, st.Token)
	}
}

// leaseTokenPath is one run's lease_acquired token path in journal order; the test
// fails on a row that does not rise above the last.
func leaseTokenPath(t *testing.T, eng *journal.Engine, runID string) []int64 {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var path []int64
	for _, ev := range events {
		if ev.Kind != journal.KindLeaseAcquire {
			continue
		}
		var p journal.LeasePayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			t.Fatalf("decode the lease row: %v", err)
		}
		if len(path) > 0 && p.Token <= path[len(path)-1] {
			t.Fatalf("lease_acquired token %d follows %d: the token path does not rise",
				p.Token, path[len(path)-1])
		}
		path = append(path, p.Token)
	}
	return path
}

// cdt881TakeoverOwner is the lease identity of the node agent that took the run
// over before its park: a pid no process carries, so the row it leaves is stale
// the way a real dead agent's is.
const cdt881TakeoverOwner = "node-agent-999998"

// SPEC-044 CDT-881 AC2/AC4: suspend → resume of a run that had a takeover. The
// park frees the lease row (SPEC-054 D6) and the resuming node agent is a new
// owner, so its claim continues the journal at the next token and journals the
// acquisition; Agent.Stop then presents that token and lands the named halt.
// Before the fix the resume inserted a row at token 1 over a replayed token 2 and
// the stop answered journal.ErrStaleToken (the recorded CDT-874 case).
func TestCdt881SuspendResumeAfterTakeoverStops(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-881-AC4"
	ctx := context.Background()

	// The run's record before the park: one owner, its start, and its takeover.
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-881", "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if token != 1 {
		t.Fatalf("first token = %d, want 1", token)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	leaseMatchesReplay(t, eng, runID, deadOwner, 1)

	time.Sleep(takeoverWait) // the dead owner's lease ages past its stall limit
	tok2, err := m.Claim(ctx, cdt881TakeoverOwner, "CDT-881", "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("takeover claim: %v", err)
	}
	if tok2 != 2 {
		t.Fatalf("takeover token = %d, want 2", tok2)
	}
	leaseMatchesReplay(t, eng, runID, cdt881TakeoverOwner, 2)

	if err := m.SuspendClose(ctx, cdt881TakeoverOwner, tok2, 0, "", nil,
		journal.SuspendPayload{Detail: "suspended by the operator"}); err != nil {
		t.Fatalf("suspend fold: %v", err)
	}
	if _, err := run.New(eng, runID).ReadLease(ctx); !errors.Is(err, journal.ErrNoLease) {
		t.Fatalf("lease after the park: err = %v, want %v", err, journal.ErrNoLease)
	}
	if st := state(t, eng, runID); st.Owner != cdt881TakeoverOwner || st.Token != 2 {
		t.Fatalf("parked state = %q token %d, want the run parked on (%s, 2)",
			st.Owner, st.Token, cdt881TakeoverOwner)
	}

	// The operator's resume is a fresh node agent: a new owner, so the claim
	// continues the journal at token 3 and journals lease_acquired for it.
	a := nativeAgent()
	req := startReq(runID, `printf 'sess-2\n'; sleep 30`)
	req.OperatorResume = true
	resume := supervise(t, a, eng, req)
	st := waitRunner(t, eng, runID)
	if st.Name() != "running" {
		t.Fatalf("state after the resume = %s, want running", st.Name())
	}
	leaseMatchesReplay(t, eng, runID, a.owner(), 3)
	if n := rowsByKind(t, eng, runID, journal.KindRunClaimed); n != 1 {
		t.Errorf("run_claimed rows = %d, want the run's one original claim (AC2)", n)
	}
	if path := leaseTokenPath(t, eng, runID); len(path) != 2 ||
		path[0] != 2 || path[1] != 3 {
		t.Errorf("lease_acquired token path = %v, want [2 3]", path)
	}

	if err := a.Stop(ctx, eng, runID, DefaultGrace); err != nil {
		t.Fatalf("stop the resumed run: %v (AC2)", err)
	}
	select {
	case <-resume:
	case <-time.After(10 * time.Second):
		t.Fatal("the resumed supervision never ended")
	}
	after := state(t, eng, runID)
	if after.Name() != "halted:operator_halt" {
		t.Fatalf("state after the stop = %s, want halted:operator_halt", after.Name())
	}
	// The close lands on the token the resume took, and the journal's path rose
	// the whole way.
	leaseMatchesReplay(t, eng, runID, a.owner(), 3)
	if path := leaseTokenPath(t, eng, runID); len(path) != 2 || path[1] != 3 {
		t.Errorf("lease_acquired token path = %v, want [2 3]", path)
	}
}

// SPEC-044 CDT-881 AC2's second sentence: the operator's Stop of a run that is
// still parked after a prior takeover (Agent.Stop's suspended branch). The park
// freed the lease row and the journal names the taking-over owner at token 2, so
// the verb's claim continues the journal at token 3 and journals that acquisition
// before it lands the named halt — the recorded case answered journal.ErrStaleToken.
func TestCdt881StopOfASuspendedRunAfterTakeoverStops(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-881-AC2"
	ctx := context.Background()

	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-881", "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	leaseMatchesReplay(t, eng, runID, deadOwner, 1)

	time.Sleep(takeoverWait) // the dead owner's lease ages past its stall limit
	tok2, err := m.Claim(ctx, cdt881TakeoverOwner, "CDT-881", "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("takeover claim: %v", err)
	}
	if tok2 != 2 {
		t.Fatalf("takeover token = %d, want 2", tok2)
	}
	if err := m.SuspendClose(ctx, cdt881TakeoverOwner, tok2, 0, "", nil,
		journal.SuspendPayload{Detail: "suspended by the operator"}); err != nil {
		t.Fatalf("suspend fold: %v", err)
	}
	if _, err := run.New(eng, runID).ReadLease(ctx); !errors.Is(err, journal.ErrNoLease) {
		t.Fatalf("lease after the park: err = %v, want %v", err, journal.ErrNoLease)
	}
	if st := state(t, eng, runID); st.Name() != "suspended" {
		t.Fatalf("state before the stop = %s, want suspended", st.Name())
	}

	a := nativeAgent()
	if err := a.Stop(ctx, eng, runID, DefaultGrace); err != nil {
		t.Fatalf("stop a parked run after a takeover: %v (AC2)", err)
	}

	// The verb took the lease the park released at the next token, journaled it,
	// and closed the run with it.
	leaseMatchesReplay(t, eng, runID, a.owner(), 3)
	if path := leaseTokenPath(t, eng, runID); len(path) != 2 ||
		path[0] != 2 || path[1] != 3 {
		t.Errorf("lease_acquired token path = %v, want [2 3]", path)
	}
	after := state(t, eng, runID)
	if after.Name() != "halted:operator_halt" {
		t.Fatalf("state after the stop = %s, want halted:operator_halt", after.Name())
	}
	if after.Halt == nil || !strings.Contains(after.Halt.Detail, "suspended") {
		t.Errorf("the halt %+v carries no detail naming the park", after.Halt)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunClaimed); n != 1 {
		t.Errorf("run_claimed rows = %d, want the run's one original claim", n)
	}
	if n := countEffectRows(t, eng, runID, EffectStop); n != 0 {
		t.Errorf("the stop of a parked run wrote %d agent.stop rows, want none: "+
			"the park left no runner to signal", n)
	}
}
