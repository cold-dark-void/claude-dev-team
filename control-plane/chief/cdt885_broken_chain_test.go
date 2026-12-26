package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt885ToolLessTurn(start, end time.Time, outcome string) []string {
	return []string{
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(start), ""),
		cdt859EventLine(sessionEventTurnEnded, journal.FormatTS(end), outcome),
	}
}

func cdt885OrphanToolTurn(start, end time.Time, outcome string) []string {
	return []string{
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(start), ""),
		cdt859EventLine(sessionEventToolStarted, journal.FormatTS(start), ""),
		cdt859EventLine(sessionEventTurnEnded, journal.FormatTS(end), outcome),
	}
}

func cdt885HealthyToolTurn(start, end time.Time) []string {
	return []string{
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(start), ""),
		cdt859EventLine(sessionEventToolStarted, journal.FormatTS(start), ""),
		cdt859EventLine(sessionEventToolCompleted, journal.FormatTS(end), "ok"),
		cdt859EventLine(sessionEventTurnEnded, journal.FormatTS(end), sessionOutcomeCompleted),
	}
}

// MUST/CDT-885 AC1/AC2: both structured broken shapes raise on the first scan,
// serve the existing idle finding, and take exactly one neutral continue.
func TestCDT885BrokenToolChainShapesRaiseImmediateFinding(t *testing.T) {
	for _, tc := range []struct {
		name, runID, shape, outcome string
		turn                        func(time.Time, time.Time, string) []string
	}{
		{name: "tool-less completed turn", runID: "CDT-885-TOOL-LESS", shape: BrokenToolChainToolLessCompleted, outcome: sessionOutcomeCompleted, turn: cdt885ToolLessTurn},
		{name: "orphaned tool started", runID: "CDT-885-ORPHAN", shape: BrokenToolChainOrphanedToolStarted, outcome: sessionOutcomeError, turn: cdt885OrphanToolTurn},
		{name: "orphaned tool started completed", runID: "CDT-885-ORPHAN-COMPLETE", shape: BrokenToolChainOrphanedToolStarted, outcome: sessionOutcomeCompleted, turn: cdt885OrphanToolTurn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			turnEnd := cdt859Stamp(0)
			f := cdt859FixSession(t, "sess-"+tc.runID)
			f.events(tc.turn(turnEnd.Add(-time.Minute), turnEnd, tc.outcome)...)
			cdt860SeedHosted(t, eng, tc.runID, f, turnEnd)
			seam := &fakeAgent{}
			c := cdt860IdleChief(t, eng, seam, func() time.Time { return turnEnd })

			found, err := c.ScanIdleTurns(context.Background())
			if err != nil {
				t.Fatalf("ScanIdleTurns: %v", err)
			}
			if len(found) != 1 || !found[0].BrokenToolChain || found[0].BrokenToolShape != tc.shape {
				t.Fatalf("findings = %+v, want one %s broken-chain finding", found, tc.shape)
			}
			if found[0].TurnEndTS != journal.FormatTS(turnEnd) {
				t.Errorf("turn end = %q, want %q", found[0].TurnEndTS, journal.FormatTS(turnEnd))
			}
			rows := idleTurnRows(t, eng, tc.runID)
			if len(rows) != 1 {
				t.Fatalf("idle_turn rows = %d, want one", len(rows))
			}
			var obs map[string]any
			if err := json.Unmarshal([]byte(rows[0].Observation), &obs); err != nil {
				t.Fatal(err)
			}
			if obs["broken_tool_shape"] != tc.shape || obs["turn_end_ts"] != journal.FormatTS(turnEnd) {
				t.Errorf("observation = %+v, want structured shape and turn-end stamp", obs)
			}

			steps, err := c.RunIdleTurnLadder(context.Background())
			if err != nil {
				t.Fatalf("RunIdleTurnLadder: %v", err)
			}
			if len(steps) != 1 || steps[0].Step != stepNudge || steps[0].Outcome != "queued" {
				t.Fatalf("ladder steps = %+v, want one queued neutral continue", steps)
			}
			frames := seam.steered()
			if len(frames) != 1 || !strings.Contains(frames[0], BrokenToolChainContinueMessage) {
				t.Fatalf("steer frames = %q, want exactly %q", frames, BrokenToolChainContinueMessage)
			}
			if BrokenToolChainContinueMessage != "Your last turn ended without finishing a tool call. Continue from your last step using the tools." {
				t.Errorf("neutral continue drifted: %q", BrokenToolChainContinueMessage)
			}

			raw, err := os.ReadFile(filepath.Join(f.dir, "events.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), `"type":"tool_call"`) || strings.Contains(string(raw), `"type":"tool_completed"`) {
				t.Errorf("the reading synthesized a tool event: %s", raw)
			}
			checks, err := c.Checks(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			foundCheck := false
			for _, check := range checks {
				if check.RunID == tc.runID && check.IdleTurn {
					foundCheck = true
				}
			}
			if !foundCheck {
				t.Error("checks reading does not serve idle_turn")
			}
			srv := httptest.NewServer(c.Handler())
			defer srv.Close()
			if body := string(get(t, srv, "/v1/checks")); !strings.Contains(body, `"idle_turn":true`) {
				t.Errorf("GET /v1/checks lacks idle_turn: %s", body)
			}
		})
	}
}

// MUST/CDT-885 AC1/AC10: the broken bound defaults to zero and is overridable;
// a healthy tool pair remains on the generic 600 s idle bound.
func TestCDT885BrokenToolChainBoundAndHealthyTurn(t *testing.T) {
	t.Run("zero default and test override", func(t *testing.T) {
		eng := newEngine(t)
		turnEnd := cdt859Stamp(0)
		f := cdt859FixSession(t, "sess-cdt885-bound")
		f.events(cdt885ToolLessTurn(turnEnd.Add(-time.Minute), turnEnd, sessionOutcomeCompleted)...)
		cdt860SeedHosted(t, eng, "CDT-885-BOUND", f, turnEnd)
		at := turnEnd
		c := cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })
		if got := c.brokenToolChainIdleTurnBound(); got != 0 {
			t.Fatalf("default broken-chain bound = %s, want zero", got)
		}
		c.brokenToolChainIdleBound = 2 * time.Second
		at = turnEnd.Add(time.Second)
		if found, err := c.ScanIdleTurns(context.Background()); err != nil || len(found) != 0 {
			t.Fatalf("finding inside override = %+v, %v; want none", found, err)
		}
		at = turnEnd.Add(2 * time.Second)
		if found, err := c.ScanIdleTurns(context.Background()); err != nil || len(found) != 1 {
			t.Fatalf("finding at override = %+v, %v; want one", found, err)
		}
	})

	t.Run("healthy pair keeps generic bound", func(t *testing.T) {
		eng := newEngine(t)
		turnEnd := cdt859Stamp(0)
		f := cdt859FixSession(t, "sess-cdt885-healthy")
		f.events(cdt885HealthyToolTurn(turnEnd.Add(-time.Minute), turnEnd)...)
		cdt860SeedHosted(t, eng, "CDT-885-HEALTHY", f, turnEnd)
		seam := &fakeAgent{}
		c := cdt860IdleChief(t, eng, seam, func() time.Time { return turnEnd })
		if found, err := c.ScanIdleTurns(context.Background()); err != nil || len(found) != 0 {
			t.Fatalf("healthy turn raised an immediate finding: %+v, %v", found, err)
		}
		at := turnEnd.Add(DefaultIdleTurnBound)
		c.Now = func() time.Time { return at }
		found, err := c.ScanIdleTurns(context.Background())
		if err != nil || len(found) != 1 || found[0].BrokenToolChain {
			t.Fatalf("healthy turn at generic bound = %+v, %v; want one non-broken finding", found, err)
		}
		steps, err := c.RunIdleTurnLadder(context.Background())
		if err != nil || len(steps) != 1 || steps[0].Step != stepNudge {
			t.Fatalf("generic ladder = %+v, %v; want its first nudge", steps, err)
		}
		if frames := seam.steered(); len(frames) != 1 || !strings.Contains(frames[0], IdleTurnNudgeMessage) {
			t.Fatalf("generic nudge = %q, want the unchanged sentence", frames)
		}
	})
}

// MUST/CDT-885 AC8: a second broken turn without a healthy intervening turn
// halts stalled, names the structured shape, and sends no second nudge.
func TestCDT885SecondBrokenTurnHaltsWithoutSecondNudge(t *testing.T) {
	eng := newEngine(t)
	firstEnd := cdt859Stamp(0)
	secondEnd := cdt859Stamp(1)
	f := cdt859FixSession(t, "sess-cdt885-second")
	first := cdt885ToolLessTurn(firstEnd.Add(-time.Minute), firstEnd, sessionOutcomeCompleted)
	f.events(first...)
	cdt860SeedHosted(t, eng, "CDT-885-SECOND", f, firstEnd)
	seam := &fakeAgent{}
	at := firstEnd
	c := cdt860IdleChief(t, eng, seam, func() time.Time { return at })
	if steps := tick(t, c); len(steps) != 1 || steps[0].Step != stepNudge {
		t.Fatalf("first broken turn = %+v, want one neutral continue", steps)
	}
	second := cdt885OrphanToolTurn(secondEnd.Add(-time.Minute), secondEnd, sessionOutcomeCompleted)
	f.events(append(append([]string{}, first...), second...)...)
	at = secondEnd
	steps := tick(t, c)
	if len(steps) != 1 || steps[0].Step != stepHalt || steps[0].Outcome != "halted" {
		t.Fatalf("second broken turn = %+v, want one halt step", steps)
	}
	st := stateOfRun(t, eng, "CDT-885-SECOND")
	if st.Name() != "halted:stalled" || st.Halt == nil || st.Halt.Reason != run.ReasonStalled {
		t.Fatalf("state = %s, halt = %+v; want halted:stalled", st.Name(), st.Halt)
	}
	if !strings.Contains(st.Halt.Detail, "broken tool chain") || !strings.Contains(st.Halt.Detail, BrokenToolChainOrphanedToolStarted) {
		t.Errorf("halt detail = %q, want broken chain and structured shape", st.Halt.Detail)
	}
	if frames := seam.steered(); len(frames) != 1 || !strings.Contains(frames[0], BrokenToolChainContinueMessage) {
		t.Fatalf("steer frames = %q, want no second nudge", frames)
	}
	for _, step := range recoveryRowsOf(t, eng, "CDT-885-SECOND") {
		if step.Step == stepSecondNudge || step.Step == stepQuestion {
			t.Errorf("broken chain walked generic step %q", step.Step)
		}
	}
}

// MUST/CDT-885 AC8: a healthy tool-completed turn between broken turns starts
// a new chain, so the next broken turn gets one continue rather than a halt.
func TestCDT885HealthyTurnResetsBrokenChain(t *testing.T) {
	eng := newEngine(t)
	firstEnd := cdt859Stamp(0)
	healthyEnd := cdt859Stamp(0)
	secondEnd := cdt859Stamp(1)
	f := cdt859FixSession(t, "sess-cdt885-reset")
	first := cdt885ToolLessTurn(firstEnd.Add(-time.Minute), firstEnd, sessionOutcomeCompleted)
	f.events(first...)
	cdt860SeedHosted(t, eng, "CDT-885-RESET", f, firstEnd)
	seam := &fakeAgent{}
	at := firstEnd
	c := cdt860IdleChief(t, eng, seam, func() time.Time { return at })
	if steps := tick(t, c); len(steps) != 1 || steps[0].Step != stepNudge {
		t.Fatalf("first broken turn = %+v, want one continue", steps)
	}
	healthy := cdt885HealthyToolTurn(firstEnd, healthyEnd)
	second := cdt885ToolLessTurn(secondEnd.Add(-time.Minute), secondEnd, sessionOutcomeCompleted)
	f.events(append(append(append([]string{}, first...), healthy...), second...)...)
	at = secondEnd
	steps := tick(t, c)
	if len(steps) != 1 || steps[0].Step != stepNudge || steps[0].Outcome != "queued" {
		t.Fatalf("broken turn after healthy turn = %+v, want a fresh continue", steps)
	}
	if st := stateOfRun(t, eng, "CDT-885-RESET"); st.Status != journal.StatusRunning {
		t.Fatalf("state = %s, want running after a healthy intervening turn", st.Name())
	}
	if frames := seam.steered(); len(frames) != 2 {
		t.Fatalf("steer frames = %d, want one continue per broken chain", len(frames))
	}
}

// MUST/CDT-885 AC1/AC8: an errored orphan-tool turn belongs to the broken-chain
// path. The turn-error ladder stays silent so the run receives one neutral
// continue rather than a second, different correction.
func TestCDT885OrphanedErroredTurnKeepsNeutralContinueOnly(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	runID := "CDT-885-ORPHAN-ERROR"
	f := cdt859FixSession(t, "sess-"+runID)
	f.cdt860ErroredTurn(turnEnd, "max_tokens")
	f.events(cdt885OrphanToolTurn(turnEnd.Add(-time.Minute), turnEnd, sessionOutcomeError)...)
	cdt860SeedHosted(t, eng, runID, f, turnEnd)
	seam := &fakeAgent{}
	c := cdt860IdleChief(t, eng, seam, func() time.Time { return turnEnd })

	if steps := tick(t, c); len(steps) != 1 || steps[0].Step != stepNudge {
		t.Fatalf("broken errored turn = %+v, want one neutral continue", steps)
	}
	if steps, err := c.ScanTurnErrors(context.Background()); err != nil || len(steps) != 0 {
		t.Fatalf("turn-error pass = %+v, %v; want no second correction", steps, err)
	}
	frames := seam.steered()
	if len(frames) != 1 || !strings.Contains(frames[0], BrokenToolChainContinueMessage) ||
		strings.Contains(frames[0], TurnErrorResumeMessage) {
		t.Fatalf("steer frames = %q, want only the neutral broken-chain continue", frames)
	}
	if rows := turnErrorRows(t, eng, runID); len(rows) != 0 {
		t.Fatalf("turn-error rows = %+v, want none", rows)
	}
}
