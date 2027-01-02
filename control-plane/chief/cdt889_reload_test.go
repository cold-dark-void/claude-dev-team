package chief

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// reloadBoundDetail is the halt wording an expired reload bound lands
// (control-plane/agent, SPEC-044 ### CDT-889 AC1) — the shape AC2 feeds to the
// shipped CDT-860 ladder.
const reloadBoundDetail = "no captured session id within the reload bound 10m0s: " +
	"the host never answered the session/load frame"

// seedReloadHalt leaves a run halted by an expired reload bound: the start
// record names the Grok host, the session row names the journaled session the
// reload was loading, and the halt carries the agent's reload-bound wording.
func seedReloadHalt(t *testing.T, eng *journal.Engine, runID, sessionID string) {
	t.Helper()
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedSessionRow(t, eng, runID, sessionID, true)
	m := run.New(eng, runID)
	if err := m.Halt(context.Background(), takeoverOwner, 1,
		run.ReasonHandshakeFailed, reloadBoundDetail); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}
}

// AC2: a reload that expired its bound lands halted:handshake_failed and the
// next watch tick's ScanHandshakes grants its one automatic retry of this boot
// through the shipped c.Resume → session/load route — the same journaled
// session, no second ladder and no second retry allowance. A second failure in
// the same boot asks the operator once and spawns nothing more.
func TestReloadBoundExpiryRidesThePerBootHandshakeLadder(t *testing.T) {
	eng := newEngineWideStall(t)
	const runID = "CDT-889-LADDER"
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	c.Queue = queue.New(eng)
	// The seam pins the old one-retry allowance so the second reload failure in
	// this boot still exercises the question step.
	c.handshakeBootAllowance = 1
	seedReloadHalt(t, eng, runID, "sess-889")
	ctx := context.Background()

	cdt957PastHandshakeBackoff(t, c, runID)
	steps, err := c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatalf("ScanHandshakes: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "resumed" {
		t.Fatalf("the reload halt's first pass = %+v, want the boot's one automatic retry", steps)
	}
	calls := ag.recorded()
	if len(calls) != 1 {
		t.Fatalf("spawns = %d, want the boot's one retry", len(calls))
	}
	// The retry rides the reload route of the same journaled session, so the
	// resumed attempt waits under the AC1 bound (the agent sizes it from the
	// route and the id it is handed here).
	if got := calls[0].Request.SessionRoute; got != "session/load" {
		t.Errorf("the retry's session route = %q, want session/load (AC2)", got)
	}
	if got := calls[0].Request.ResumeSessionID; got != "sess-889" {
		t.Errorf("the retry reloads %q, want the journaled session (AC2)", got)
	}
	if n := countRows(t, eng, runID, journal.KindRunResumed, ""); n != 1 {
		t.Errorf("run_resumed rows = %d, want the retry's one", n)
	}

	// The reload expires again in the same boot: the boot's allowance is spent,
	// so the ladder asks the operator once and spawns nothing.
	m := run.New(eng, runID)
	if err := m.Halt(ctx, takeoverOwner, 1, run.ReasonHandshakeFailed, reloadBoundDetail); err != nil {
		t.Fatalf("the second reload halt: %v", err)
	}
	cdt957PastHandshakeBackoff(t, c, runID)
	steps, err = c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatalf("the second-failure pass: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepQuestion {
		t.Fatalf("the second-failure pass = %+v, want the operator question", steps)
	}
	if n := len(ag.recorded()); n != 1 {
		t.Errorf("spawns = %d, want none: the boot's allowance is spent (AC2)", n)
	}
	if run.RetryBudgets[run.ReasonHandshakeFailed] != 3 {
		t.Errorf("RetryBudgets[handshake_failed] = %d, want 3 (SPEC-080 CDT-962 AC1)",
			run.RetryBudgets[run.ReasonHandshakeFailed])
	}
}

// AC4: a restart with no live shim reloads the journaled session over
// `session/load` — the spawn names the load route and the session it reloads,
// so it rides the AC1 bound — and a run with no journaled session is the fresh
// start, which names no reload route.
func TestTakeoverReloadRidesTheLoadRouteOfTheJournaledSession(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	seedTakeoverRunning(t, eng, "r-reload", takeoverOwner, "grok")
	seedSessionRow(t, eng, "r-reload", "sess-889", true)
	seedTakeoverRunning(t, eng, "r-fresh", takeoverOwner, "grok")

	ag := &takeoverAgent{now: takeoverClock(30 * time.Second)}
	c := newTakeoverChief(t, eng, ag, &fakePhone{})
	c.Now = takeoverClock(30 * time.Second)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); len(got) != 2 {
		t.Fatalf("taken = %v, want both runs (%s)", got, joinReport(rep))
	}
	byRun := map[string]takeoverCall{}
	for _, call := range ag.recorded() {
		byRun[call.RunID] = call
	}
	reload, ok := byRun["r-reload"]
	if !ok {
		t.Fatalf("the reload run spawned nothing: %+v", byRun)
	}
	if got := reload.Request.SessionRoute; got != "session/load" {
		t.Errorf("the takeover reload's route = %q, want session/load (AC4)", got)
	}
	if got := reload.Request.ResumeSessionID; got != "sess-889" {
		t.Errorf("the takeover reload names %q, want the journaled session (AC4)", got)
	}
	fresh, ok := byRun["r-fresh"]
	if !ok {
		t.Fatalf("the session-less run spawned nothing: %+v", byRun)
	}
	if got := fresh.Request.SessionRoute; got == "session/load" {
		t.Errorf("the fresh start rides the reload route %q, want a plain session/new (AC4)", got)
	}
	if got := fresh.Request.ResumeSessionID; got != "" {
		t.Errorf("the fresh start reloads %q, want no session (AC4)", got)
	}
	awaitStartIntents(t, eng, "r-reload", 2)
	awaitStartIntents(t, eng, "r-fresh", 2)
}

// AC4, the first arm: with a live shim AND a journaled session both present, the
// takeover adopts the runner — no reload spawn, no fresh spawn. The reload is
// what a restart without a live shim takes, never the run that is already
// working.
func TestTakeoverAdoptsBeforeItReloadsAJournaledSession(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	const runID = "r-889-adopt"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedSessionRow(t, eng, runID, "sess-889", true)

	ag := &adoptAgent{takeoverAgent: &takeoverAgent{now: takeoverClock(30 * time.Second)}}
	c := newAdoptChief(t, eng, ag)
	c.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion, PID: 4242, RequestID: 7}})
	c.Now = takeoverClock(30 * time.Second)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != runID {
		t.Fatalf("taken = %v, want the run with the live shim (%s)", got, joinReport(rep))
	}
	if n := len(ag.recorded()); n != 0 {
		t.Errorf("re-spawns = %d, want none: the adoption rides ahead of the reload (AC4)", n)
	}
	if adopts := ag.adopted(); len(adopts) != 1 || adopts[0].RunID != runID {
		t.Errorf("adopts = %+v, want the one reattach of the live runner", adopts)
	}
}
