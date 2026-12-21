package chief

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// SPEC-061 AC3 — the loaded-scope refusal reaches the operator. The refusal
// rides the seams as the shim launcher's own named error (the sentinel with
// the unit and the leftover processes in its words); chiefd surfaces it in
// the resume error and in the takeover report line, and never re-attempts the
// refused launch within the same call. The pins run with an injected scope
// reading — the node-agent seam answers the launcher's refusal — and need no
// systemd manager.

// cdt887ScopeRefusal is the launcher's refusal over an injected scope reading
// that found the 2026-12-20 incident's shape: the unit of a finished run held
// loaded by a leaked lane chiefd and a leaked fake host. It rides the real
// shim.ScopeLoadedError constructor, so chief pins catch launcher wording
// drift (a hand-copied sentence would not).
func cdt887ScopeRefusal() error {
	return shim.ScopeLoadedError("dev-team-shim-CDT-887-scope-4242",
		[]shim.ScopeProcess{
			{PID: 4242, Argv: []string{"/tmp/chief-needs.ABCD/chiefd", "-addr",
				"127.0.0.1:23000", "-db", "/tmp/chief-needs.ABCD/journal.db"}},
			{PID: 4343, Argv: []string{"sh", "-c", "read a; read b; sleep 30"}},
		})
}

// cdt887CheckRefusal pins the naming duty: the sentinel is preserved and the
// words carry the unit and every leftover process.
func cdt887CheckRefusal(t *testing.T, err error, where string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s accepted a launch the scope refuses", where)
	}
	if !errors.Is(err, shim.ErrScopeLoaded) {
		t.Errorf("%s error = %v, want the shim.ErrScopeLoaded sentinel", where, err)
	}
	for _, want := range []string{"dev-team-shim-CDT-887-scope-4242.scope",
		"pid 4242", "chief-needs.ABCD/chiefd", "pid 4343", "read a; read b"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s error names neither %q:\n%v", where, want, err)
		}
	}
}

// AC3: the resume verb answers the loaded-scope refusal as its own error —
// the sentinel intact, the unit and the leftovers named — and attempts the
// refused launch exactly once.
func TestResumeSurfacesTheLoadedScopeRefusal(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-887-resume"
	seedPark(t, eng, runID, "grok", "sess-1", nil)
	ag := &takeoverAgent{now: takeoverClock(0),
		errs: map[string]error{runID: cdt887ScopeRefusal()}}
	c := newTakeoverChief(t, eng, ag, &fakePhone{})
	c.Now = takeoverClock(0)

	_, err := c.Resume(context.Background(), runID)
	cdt887CheckRefusal(t, err, "the resume of the parked run")

	if calls := ag.recorded(); len(calls) != 1 {
		t.Errorf("the resume attempted the refused launch %d times, want one "+
			"attempt with no same-call re-attempt", len(calls))
	}
}

// AC3: the takeover pass reports the refusal as a report line — the run lands
// in the refused bucket, the line names the unit and the leftovers, and the
// pass spawns the run once.
func TestTakeoverReportsTheLoadedScopeRefusalOnce(t *testing.T) {
	logBuf := captureTakeoverLog(t)
	eng := newEngine(t)
	const runID = "CDT-887-take"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedSessionRow(t, eng, runID, "sess-1", true)
	clock := takeoverClock(30 * time.Second)
	ag := &takeoverAgent{now: clock, errs: map[string]error{runID: cdt887ScopeRefusal()}}
	c := newTakeoverChief(t, eng, ag, &fakePhone{})
	c.Now = clock

	rep, err := c.TakeoverScan(context.WithValue(context.Background(),
		takeoverScanKey, true))
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if len(rep.Refused) != 1 || rep.Refused[0].RunID != runID {
		t.Fatalf("refused = %v, want the one scope-refused run (%s)",
			runIDsOf(rep.Refused), joinReport(rep))
	}
	line := rep.Refused[0].Line()
	for _, want := range []string{"takeover refused: run " + runID,
		"dev-team-shim-CDT-887-scope-4242.scope", "pid 4242",
		"chief-needs.ABCD/chiefd", "pid 4343"} {
		if !strings.Contains(line, want) {
			t.Errorf("the takeover report line names neither %q:\n%s", want, line)
		}
	}
	if !strings.Contains(logBuf.String(), line) {
		t.Errorf("the refusal never reached chiefd's stdout:\n%s", logBuf.String())
	}
	if calls := ag.recorded(); len(calls) != 1 {
		t.Errorf("the pass attempted the refused launch %d times, want one "+
			"attempt with no same-call re-attempt", len(calls))
	}
}
