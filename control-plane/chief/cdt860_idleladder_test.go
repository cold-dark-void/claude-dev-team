package chief

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-860 AC2: the idle-turn ladder acts on the CDT-859 finding —
// the same detector, the same bound, the same episode key — and walks nudge →
// second nudge → operator question. The fixtures are the CDT-859 fixture session
// tree and a temp record root on an injected clock, so the 10-minute second-nudge
// gap is pinned at 9m59s and 10m with no sleeping and no live chiefd.

// cdt860IdleChief builds the ladder's chief over one seam: a fixed clock the
// test moves, the named idle bound, and no git (the finished-workflow read is
// not this ladder's leg).
func cdt860IdleChief(t *testing.T, eng *journal.Engine, seam *fakeAgent,
	now func() time.Time) *Chief {
	t.Helper()
	c := newTestChief(t, eng, seam, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Now = now
	c.idleBound = DefaultIdleTurnBound
	c.gitRun = func(_ context.Context, _ string, _ ...string) (string, error) {
		return "", fmt.Errorf("test: no git in this fixture")
	}
	return c
}

// cdt860IdleRun seeds one running Grok run whose session ended a completed turn
// at the given stamp, and returns the fixture session. The run machine's clock
// is the test's clock, so the attempt stamp and the ladder stamps are on the
// same day — the reading that clears a question compares them.
func cdt860IdleRun(t *testing.T, eng *journal.Engine, runID string,
	turnEnd, at time.Time) *cdt859Session {
	t.Helper()
	f := cdt859FixSession(t, "sess-"+runID)
	f.turnEndedIdle(turnEnd)
	cdt860SeedHosted(t, eng, runID, f, at)
	return f
}

// cdt860SeedHosted records one running Grok run on the fixture session, on the
// test's clock: the claim, the start, and the start/premise/session rows the
// host reads take.
func cdt860SeedHosted(t *testing.T, eng *journal.Engine, runID string,
	f *cdt859Session, at time.Time) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Now = func() time.Time { return at }
	token, err := m.Claim(ctx, "node-agent-1", runID, "orchestrate", "opus")
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, "node-agent-1", token, "opus"); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	appendSeededEffect(t, eng, runID, agent.EffectStart,
		map[string]any{"command": "grok", "args": []string{"-p"}, "attempt": 1},
		fmt.Sprintf("agent:start:%s#1", runID))
	appendSeededEffect(t, eng, runID, agent.EffectPremise,
		map[string]any{"premise": "the premise", "attempt": 1},
		fmt.Sprintf("agent:premise:%s#1", runID))
	appendSeededEffect(t, eng, runID, agent.EffectSession,
		map[string]any{"session_id": f.sid, "attempt": 1},
		fmt.Sprintf("agent:session:%s#1", runID))
}

// tick runs the CDT-859 scan and then the ladder, the watch's own order, and
// returns the ladder's report.
func tick(t *testing.T, c *Chief) []IdleLadderStep {
	t.Helper()
	if _, err := c.ScanIdleTurns(context.Background()); err != nil {
		t.Fatalf("ScanIdleTurns: %v", err)
	}
	steps, err := c.RunIdleTurnLadder(context.Background())
	if err != nil {
		t.Fatalf("RunIdleTurnLadder: %v", err)
	}
	return steps
}

// AC2: the episode walks nudge, second nudge, and question — one step per tick,
// the exact AC2 sentence on the wire, one row per step, and the second nudge due
// at the named 10 minutes.
func TestIdleTurnLadderWalksNudgeSecondNudgeThenAsks(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	at := turnEnd.Add(DefaultIdleTurnBound)
	cdt860IdleRun(t, eng, "CDT-860-IDLE", turnEnd, turnEnd)
	seam := &fakeAgent{}
	c := cdt860IdleChief(t, eng, seam, func() time.Time { return at })

	// Tick 1 — the nudge: the exact sentence, through the shipped correction
	// path, journaled as the ladder's first step.
	steps := tick(t, c)
	if len(steps) != 1 || steps[0].Step != stepNudge {
		t.Fatalf("tick 1 = %+v, want the one nudge step", steps)
	}
	if steps[0].Episode != journal.FormatTS(turnEnd) {
		t.Errorf("the episode = %q, want the turn-end stamp the finding is keyed on",
			steps[0].Episode)
	}
	if steps[0].Outcome != "queued" {
		t.Errorf("the nudge outcome = %q, want the correction path's answer", steps[0].Outcome)
	}
	frames := seam.steered()
	if len(frames) != 1 {
		t.Fatalf("steer frames = %v, want the one nudge", frames)
	}
	if !strings.Contains(frames[0], IdleTurnNudgeMessage) {
		t.Errorf("the nudge frame = %q, want the exact AC2 sentence %q",
			frames[0], IdleTurnNudgeMessage)
	}
	if IdleTurnNudgeMessage != "Your last turn ended without a tool call. "+
		"Continue your plan, or raise a halt card if you have a question." {
		t.Errorf("the nudge sentence drifted from the ticket's text: %q", IdleTurnNudgeMessage)
	}
	if rows := recoveryRowsOf(t, eng, "CDT-860-IDLE"); len(rows) != 1 ||
		rows[0].Step != stepNudge {
		t.Fatalf("the record carries %+v, want the one nudge row", rows)
	}

	// 9m59s after the nudge the second one is not due: the ladder writes nothing.
	at = at.Add(DefaultIdleTurnSecondNudge - time.Second)
	if steps = tick(t, c); len(steps) != 0 {
		t.Errorf("the second nudge ran 1 s early: %+v", steps)
	}

	// 10m — the second nudge, and no second row for a re-tick of the same tick.
	at = at.Add(time.Second)
	steps = tick(t, c)
	if len(steps) != 1 || steps[0].Step != stepSecondNudge {
		t.Fatalf("the 10m tick = %+v, want the one second-nudge step", steps)
	}
	if frames = seam.steered(); len(frames) != 2 {
		t.Fatalf("steer frames = %d, want two nudges", len(frames))
	}

	// The two nudges went out and the session stayed quiet: the question is the
	// third step, one step per tick, and it is the ladder's last word — the
	// ticks after it write nothing.
	steps = tick(t, c)
	if len(steps) != 1 || steps[0].Step != stepQuestion {
		t.Fatalf("the tick after two nudges = %+v, want the question step", steps)
	}
	for i := 0; i < 2; i++ {
		if steps = tick(t, c); len(steps) != 0 {
			t.Errorf("the ladder spoke past its question: %+v", steps)
		}
	}
	rows := recoveryRowsOf(t, eng, "CDT-860-IDLE")
	if len(rows) != 3 {
		t.Fatalf("the record carries %d rows, want the ladder's 3: %+v", len(rows), rows)
	}
	for i, want := range []string{stepNudge, stepSecondNudge, stepQuestion} {
		if rows[i].Step != want {
			t.Errorf("row %d = %q, want %q", i+1, rows[i].Step, want)
		}
	}

	// The question is served: the run needs the operator and names the sentence.
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/runs/CDT-860-IDLE"))
	for _, want := range []string{`"needs_operator":true`, `"operator_question"`} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /v1/runs/{run} carries no %s: %s", want, body)
		}
	}

	// No halt and no budget was spent on the way: the ladder is nudge and ask.
	st := stateOfRun(t, eng, "CDT-860-IDLE")
	if st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want the run still running", st.Name())
	}
	if st.Halt != nil {
		t.Errorf("the ladder landed a halt: %+v", st.Halt)
	}
	if n := countRows(t, eng, "CDT-860-IDLE", journal.KindRunHalted, ""); n != 0 {
		t.Errorf("run_halted rows = %d, want none", n)
	}
}

// AC2 + AC8: the ladder is idempotent across a chiefd restart — a fresh Chief
// over the same record writes no step the record already carries — and a newer
// turn-end stamp is a new episode with its own walk.
func TestIdleTurnLadderRestartsCleanAndFollowsANewEpisode(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	at := turnEnd.Add(DefaultIdleTurnBound)
	f := cdt860IdleRun(t, eng, "CDT-860-RESTART", turnEnd, turnEnd)
	seam := &fakeAgent{}
	c := cdt860IdleChief(t, eng, seam, func() time.Time { return at })
	if steps := tick(t, c); len(steps) != 1 {
		t.Fatalf("the first tick = %+v, want the one nudge", steps)
	}

	// The restart arm: a fresh Chief over the same record, the same finding.
	c2 := cdt860IdleChief(t, eng, seam, func() time.Time { return at })
	if steps := tick(t, c2); len(steps) != 0 {
		t.Errorf("the restarted chief re-ran the episode: %+v", steps)
	}

	// The session works again and goes quiet on a newer stamp: that is the next
	// episode, and the ladder walks it from its first step.
	f.turnEndedIdle(turnEnd.Add(2 * time.Hour))
	at = turnEnd.Add(2*time.Hour + DefaultIdleTurnBound)
	steps := tick(t, c2)
	if len(steps) != 1 || steps[0].Step != stepNudge ||
		steps[0].Episode != journal.FormatTS(turnEnd.Add(2*time.Hour)) {
		t.Fatalf("the new episode = %+v, want its own nudge keyed on the new stamp", steps)
	}
	rows := recoveryRowsOf(t, eng, "CDT-860-RESTART")
	if len(rows) != 2 {
		t.Fatalf("the record carries %d rows, want one per episode: %+v", len(rows), rows)
	}
}

// AC2's negatives: a run the record no longer calls running, and a session that
// is mid-turn, quiet inside the bound, or busy with a helper, get no nudge.
func TestIdleTurnLadderStaysSilentOnItsNegativeArms(t *testing.T) {
	// A finished run is named by its terminal state: the nudge never fires.
	t.Run("the finished run gets no nudge", func(t *testing.T) {
		eng := newEngine(t)
		turnEnd := cdt859Stamp(0)
		cdt860IdleRun(t, eng, "CDT-860-DONE", turnEnd, turnEnd)
		cm := run.New(eng, "CDT-860-DONE")
		if err := cm.Complete(context.Background(), "node-agent-1", 1, nil, nil); err != nil {
			t.Fatalf("complete: %v", err)
		}
		seam := &fakeAgent{}
		c := cdt860IdleChief(t, eng, seam, func() time.Time {
			return turnEnd.Add(DefaultIdleTurnBound)
		})
		if steps := tick(t, c); len(steps) != 0 {
			t.Errorf("the ladder acted on a finished run: %+v", steps)
		}
		if frames := seam.steered(); len(frames) != 0 {
			t.Errorf("a finished run was steered: %v", frames)
		}
	})

	// A session whose newest event is a tool call is mid-turn: no finding, no
	// ladder step.
	t.Run("a mid-turn session gets no nudge", func(t *testing.T) {
		eng := newEngine(t)
		stamp := cdt859Stamp(0)
		f := cdt859FixSession(t, "sess-CDT-860-MIDTURN")
		f.events(
			cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(stamp), ""),
			cdt859EventLine(sessionEventToolCompleted, journal.FormatTS(stamp), "ok"),
		)
		cdt860SeedHosted(t, eng, "CDT-860-MIDTURN", f, stamp)
		seam := &fakeAgent{}
		c := cdt860IdleChief(t, eng, seam, func() time.Time {
			return stamp.Add(DefaultIdleTurnBound)
		})
		if steps := tick(t, c); len(steps) != 0 {
			t.Errorf("the ladder acted on a mid-turn session: %+v", steps)
		}
	})

	// Quiet inside the bound: the finding itself stands, so the ladder has
	// nothing to act on.
	t.Run("quiet inside the bound gets no nudge", func(t *testing.T) {
		eng := newEngine(t)
		turnEnd := cdt859Stamp(0)
		cdt860IdleRun(t, eng, "CDT-860-EARLY", turnEnd, turnEnd)
		seam := &fakeAgent{}
		c := cdt860IdleChief(t, eng, seam, func() time.Time {
			return turnEnd.Add(DefaultIdleTurnBound - time.Second)
		})
		if steps := tick(t, c); len(steps) != 0 {
			t.Errorf("the ladder acted inside the bound: %+v", steps)
		}
	})

	// A running helper agent is AC4's exclusion: no finding, no step.
	t.Run("a busy helper gets no nudge", func(t *testing.T) {
		eng := newEngine(t)
		turnEnd := cdt859Stamp(0)
		f := cdt860IdleRun(t, eng, "CDT-860-BUSY", turnEnd, turnEnd)
		f.subagent("sub-1", "running")
		seam := &fakeAgent{}
		c := cdt860IdleChief(t, eng, seam, func() time.Time {
			return turnEnd.Add(DefaultIdleTurnBound)
		})
		if steps := tick(t, c); len(steps) != 0 {
			t.Errorf("the ladder acted on a session with a running helper: %+v", steps)
		}
	})
}

// AC2/AC8: the ceiling is the named limit of the ladder and the seam overrides
// it; a ladder that reached it stops writing rows.
func TestIdleTurnLadderCeilingStopsTheWalk(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	at := turnEnd.Add(DefaultIdleTurnBound)
	cdt860IdleRun(t, eng, "CDT-860-CAP", turnEnd, turnEnd)
	c := cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
	c.ladderCeilings = map[string]int{LadderIdleTurn: 2}
	c.idleSecondNudge = time.Second

	if steps := tick(t, c); len(steps) != 1 {
		t.Fatalf("tick 1 = %+v, want the nudge", steps)
	}
	at = at.Add(time.Second)
	if steps := tick(t, c); len(steps) != 1 || steps[0].Step != stepSecondNudge {
		t.Fatalf("the seam tick = %+v, want the second nudge", steps)
	}
	at = at.Add(time.Second)
	if steps := tick(t, c); len(steps) != 0 {
		t.Errorf("the ladder ran past its ceiling of 2: %+v", steps)
	}
	if rows := recoveryRowsOf(t, eng, "CDT-860-CAP"); len(rows) != 2 {
		t.Errorf("the record carries %d rows, want the ceiling's 2", len(rows))
	}
	// The ceiling is the ladder's named production limit, not the seam's.
	if ladderCeilings[LadderIdleTurn] != len(ladderSteps[LadderIdleTurn]) {
		t.Errorf("the named idle_turn ceiling is %d, want its %d steps",
			ladderCeilings[LadderIdleTurn], len(ladderSteps[LadderIdleTurn]))
	}
}

// recoveryRowsOf folds one run's ladder step rows off its record.
func recoveryRowsOf(t *testing.T, eng *journal.Engine, runID string) []RecoveryStep {
	t.Helper()
	return recoveryStepsOf(stateOfRun(t, eng, runID))
}
