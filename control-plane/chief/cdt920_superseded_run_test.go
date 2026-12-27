package chief

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// CDT-920 AC1/AC3: recovery acts on the journal's attempt family, not on the
// subset of attempts that happens to be live in this process.
func TestCDT920SupersededPremiseLadderSkipsAndJournalsOnce(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const ticket = "CDT-920"
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "sess-920-r1")
	cdt918Halt(t, eng, ticket, run.ReasonPremiseUndelivered)
	for _, id := range []string{"CDT-920-r4", "CDT-920-r5", "CDT-920-r6", "CDT-920-r7", "CDT-920-r8"} {
		cdt918SeedRunning(t, eng, id, ticket, cdt918Premise, "")
		cdt918Halt(t, eng, id, run.ReasonWorkflowHalt)
	}

	steps, err := c.ScanPremiseUndelivered(context.Background())
	if err != nil {
		t.Fatalf("ScanPremiseUndelivered: %v", err)
	}
	for _, step := range steps {
		if step.Step == stepPremiseResend || step.Step == stepQuestion {
			t.Fatalf("superseded run took a ladder action: %+v", steps)
		}
	}
	if got := len(ag.recorded()); got != 0 {
		t.Fatalf("spawns = %d, want none for a superseded run", got)
	}
	if got := stateOfRun(t, eng, ticket).Name(); got != "halted:premise_undelivered" {
		t.Fatalf("state = %s, want the original halt to stand", got)
	}
	if !cdt920RepairNamed(t, eng, ticket, recoveryTarget(LadderPremiseUndelivered), "CDT-920-r8") {
		t.Fatalf("no skipped repair row names the newest attempt")
	}
	before := cdt920RepairCount(t, eng, ticket, recoveryTarget(LadderPremiseUndelivered))
	restarted := newActionsChief(t, eng, ag)
	if _, err := restarted.ScanPremiseUndelivered(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := cdt920RepairCount(t, eng, ticket, recoveryTarget(LadderPremiseUndelivered)); after != before {
		t.Fatalf("skip row count = %d after restart, want %d", after, before)
	}
}

func TestCDT920SupersededHandshakeFreshRetryDoesNotAllocate(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const ticket = "CDT-920-HS"
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "")
	cdt918Halt(t, eng, ticket, run.ReasonHandshakeFailed)
	cdt918SeedRunning(t, eng, ticket+"-r2", ticket, cdt918Premise, "")
	cdt918Halt(t, eng, ticket+"-r2", run.ReasonWorkflowHalt)

	steps, err := c.ScanHandshakes(context.Background())
	if err != nil {
		t.Fatalf("ScanHandshakes: %v", err)
	}
	for _, step := range steps {
		if step.Step == stepRetry || step.Step == stepQuestion {
			t.Fatalf("superseded first attempt took a ladder action: %+v", steps)
		}
	}
	if got := len(ag.recorded()); got != 0 {
		t.Fatalf("spawns = %d, want no fresh attempt", got)
	}
	if events, err := eng.Events(context.Background(), ticket+"-r3"); err != nil || len(events) != 0 {
		t.Fatalf("a new attempt was allocated: events=%d err=%v", len(events), err)
	}
	if !cdt920RepairNamed(t, eng, ticket, recoveryTarget(LadderHandshakeFailed), ticket+"-r2") {
		t.Fatalf("no skipped handshake row names the newer attempt")
	}
}

func TestCDT920ResumeAndRetryRefuseALiveSibling(t *testing.T) {
	t.Run("resume", func(t *testing.T) {
		eng := newEngine(t)
		ag := &actionsAgent{}
		c := newActionsChief(t, eng, ag)
		const ticket = "CDT-920-RESUME"
		cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "sess-old")
		cdt918Halt(t, eng, ticket, run.ReasonStalled)
		cdt918SeedRunning(t, eng, ticket+"-r2", ticket, cdt918Premise, "sess-live")

		_, err := c.Resume(context.Background(), ticket)
		if err == nil || !strings.Contains(err.Error(), "live") || !strings.Contains(err.Error(), ticket+"-r2") {
			t.Fatalf("resume err = %v, want a named refusal naming the live run", err)
		}
		if got := len(ag.recorded()); got != 0 {
			t.Fatalf("spawns = %d, want no resume spawn", got)
		}
		if got := stateOfRun(t, eng, ticket).Name(); got != "halted:stalled" {
			t.Fatalf("state = %s, want the halt to stand", got)
		}
		if !cdt920RepairAnywhere(t, eng, ticket+"-r2") {
			t.Fatalf("no repair reason names the live run")
		}
	})

	t.Run("retry", func(t *testing.T) {
		eng := newEngine(t)
		ag := &actionsAgent{}
		c := newActionsChief(t, eng, ag)
		const ticket = "CDT-920-RETRY"
		cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "sess-old")
		st := stateOfRun(t, eng, ticket)
		if err := run.New(eng, ticket).Fail(context.Background(), st.Owner, st.Token, "failed"); err != nil {
			t.Fatal(err)
		}
		cdt918SeedRunning(t, eng, ticket+"-r2", ticket, cdt918Premise, "sess-live")

		_, err := c.Retry(context.Background(), ticket, "")
		if err == nil || !strings.Contains(err.Error(), "live") || !strings.Contains(err.Error(), ticket+"-r2") {
			t.Fatalf("retry err = %v, want a named refusal naming the live run", err)
		}
		if got := len(ag.recorded()); got != 0 {
			t.Fatalf("spawns = %d, want no retry spawn", got)
		}
		if events, err := eng.Events(context.Background(), ticket+"-r3"); err != nil || len(events) != 0 {
			t.Fatalf("retry allocated an attempt: events=%d err=%v", len(events), err)
		}
		if !cdt920RepairAnywhere(t, eng, ticket+"-r2") {
			t.Fatalf("no repair reason names the live run")
		}
	})
}

func TestCDT920HighestAttemptKeepsItsPositiveArms(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const ticket = "CDT-920-HIGHEST"
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "sess-high")
	cdt918Halt(t, eng, ticket, run.ReasonPremiseUndelivered)

	steps, err := c.ScanPremiseUndelivered(context.Background())
	if err != nil {
		t.Fatalf("ScanPremiseUndelivered: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepPremiseResend || steps[0].Outcome != "resumed" {
		t.Fatalf("highest attempt steps = %+v, want its shipped resend", steps)
	}
	if got := len(ag.recorded()); got != 1 {
		t.Fatalf("spawns = %d, want the highest attempt's one resume", got)
	}
}

func TestCDT920ChiefStopAcceptsEveryNamedHalt(t *testing.T) {
	for _, reason := range journal.HaltReasons {
		t.Run(reason, func(t *testing.T) {
			eng := newEngine(t)
			c := newActionsChief(t, eng, &actionsAgent{})
			runID := "CDT-920-CHIEF-" + reason
			cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-stop")
			cdt918Halt(t, eng, runID, reason)
			res, err := c.Stop(context.Background(), runID)
			if err != nil {
				t.Fatalf("Stop from halted:%s: %v", reason, err)
			}
			if res.Halted != run.ReasonOperatorHalt || stateOfRun(t, eng, runID).Name() != "halted:operator_halt" {
				t.Fatalf("Stop from halted:%s = %+v, state %s", reason, res, stateOfRun(t, eng, runID).Name())
			}
		})
	}
}

func cdt920RepairNamed(t *testing.T, eng *journal.Engine, runID, target, needle string) bool {
	t.Helper()
	st := stateOfRun(t, eng, runID)
	for _, repair := range st.Repairs {
		if repair.Target == target && strings.Contains(repair.Observation, needle) {
			return true
		}
	}
	return false
}

func cdt920RepairCount(t *testing.T, eng *journal.Engine, runID, target string) int {
	t.Helper()
	st := stateOfRun(t, eng, runID)
	n := 0
	for _, repair := range st.Repairs {
		if repair.Target == target {
			n++
		}
	}
	return n
}

func cdt920RepairAnywhere(t *testing.T, eng *journal.Engine, needle string) bool {
	t.Helper()
	events, err := eng.AllEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Kind == journal.KindRepair && strings.Contains(string(ev.Payload), needle) {
			return true
		}
	}
	return false
}

func TestCDT920SupersededSkipsEveryRecoveryLadder(t *testing.T) {
	tests := []struct {
		name   string
		slug   string
		ladder string
		seed   func(*testing.T, *journal.Engine, *Chief, string, string)
		scan   func(*Chief) error
	}{
		{
			name: "lease_lost", slug: "LEASE", ladder: LadderLeaseLost,
			seed: func(t *testing.T, eng *journal.Engine, _ *Chief, older, newer string) {
				cdt918SeedRunning(t, eng, older, older, cdt918Premise, "sess-old")
				cdt918SeedRunning(t, eng, newer, older, cdt918Premise, "sess-live")
				cdt860PidFile(t, older, map[string]any{
					"runner_pid": cdt860DeadPID(t), "supervisor_pid": 1, "started_unix": 1,
				})
			},
			scan: func(c *Chief) error {
				_, err := c.ScanRunners(context.Background())
				return err
			},
		},
		{
			name: "idle_turn", slug: "IDLE", ladder: LadderIdleTurn,
			seed: func(t *testing.T, eng *journal.Engine, c *Chief, older, newer string) {
				turnEnd := cdt859Stamp(0)
				at := turnEnd.Add(DefaultIdleTurnBound)
				cdt860IdleRun(t, eng, older, turnEnd, turnEnd)
				cdt918SeedRunning(t, eng, newer, older, cdt918Premise, "sess-live")
				c.Now = func() time.Time { return at }
				c.idleBound = DefaultIdleTurnBound
				c.gitRun = func(context.Context, string, ...string) (string, error) {
					return "", context.Canceled
				}
			},
			scan: func(c *Chief) error {
				if _, err := c.ScanIdleTurns(context.Background()); err != nil {
					return err
				}
				_, err := c.RunIdleTurnLadder(context.Background())
				return err
			},
		},
		{
			name: "model_outage", slug: "MODEL", ladder: LadderModelOutage,
			seed: func(t *testing.T, eng *journal.Engine, c *Chief, older, newer string) {
				const model = "local-llama/test-slug"
				cdt860ModelHome(t, model, "http://127.0.0.1:1/v1")
				at := cdt859Stamp(0)
				cdt860OutageRun(t, eng, older, model, at)
				cdt918SeedRunning(t, eng, newer, older, cdt918Premise, "sess-live")
				c.Now = func() time.Time { return at }
				c.ModelProbe = func(context.Context, string) ModelAnswer {
					return ModelAnswer{Up: false, Detail: "locked"}
				}
			},
			scan: func(c *Chief) error {
				_, err := c.ScanModelOutage(context.Background())
				return err
			},
		},
		{
			name: "turn_error", slug: "TURN", ladder: LadderTurnError,
			seed: func(t *testing.T, eng *journal.Engine, c *Chief, older, newer string) {
				first := cdt859Stamp(0)
				at := first.Add(5 * time.Minute)
				cdt860TurnRun(t, eng, older, first, "max_tokens")
				cdt918SeedRunning(t, eng, newer, older, cdt918Premise, "sess-live")
				c.Now = func() time.Time { return at }
				c.gitRun = func(context.Context, string, ...string) (string, error) {
					return "", context.Canceled
				}
			},
			scan: func(c *Chief) error {
				_, err := c.ScanTurnErrors(context.Background())
				return err
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			ag := &actionsAgent{}
			c := newActionsChief(t, eng, ag)
			older := "CDT-920-" + tc.slug
			newer := older + "-r2"
			tc.seed(t, eng, c, older, newer)
			if err := tc.scan(c); err != nil {
				t.Fatalf("%s scan: %v", tc.name, err)
			}
			cdt920AssertLadderSkip(t, eng, ag, older, newer, tc.ladder)
		})
	}
}

func cdt920AssertLadderSkip(t *testing.T, eng *journal.Engine, ag *actionsAgent,
	older, newer, ladder string) {
	t.Helper()
	for _, step := range recoveryStepsOf(stateOfRun(t, eng, older)) {
		if step.Ladder == ladder && step.Step != stepSuperseded {
			t.Fatalf("superseded %s took a %s action: %+v", older, ladder, step)
		}
	}
	if !cdt920RepairNamed(t, eng, older, recoveryTarget(ladder), newer) {
		t.Fatalf("no %s skip row names %s", ladder, newer)
	}
	for _, call := range ag.recorded() {
		if call.RunID == older {
			t.Fatalf("superseded %s spawned or resumed: %+v", older, call)
		}
	}
	if events, err := eng.Events(context.Background(), older+"-r3"); err == nil && len(events) != 0 {
		t.Fatalf("superseded %s allocated a fresh attempt: %+v", older, events)
	}
}
