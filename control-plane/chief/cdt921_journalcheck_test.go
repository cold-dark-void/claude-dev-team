package chief

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func TestCDT921SnapshotBuildHonorsHighWater(t *testing.T) {
	ctx := context.Background()
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	const runID = "CDT-921-SNAPSHOT"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-snapshot")
	events, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 2 {
		t.Fatalf("fixture rows = %d, want at least two", len(events))
	}
	max := events[len(events)-2].Seq
	if !c.buildFromSnapshots(ctx, &c.board, max) {
		t.Fatal("snapshot build did not complete")
	}
	if err := c.refreshBoard(ctx); err != nil {
		t.Fatal(err)
	}
	st, ok := c.modelState(ctx, runID)
	if !ok || st == nil {
		t.Fatal("snapshot build lost the run")
	}
	if st.ReplayFailed {
		t.Fatalf("rows beyond the build high-water were replayed twice: %+v", st)
	}
	if want := events[len(events)-1].Seq; st.LastSeq != want {
		t.Fatalf("LastSeq = %d, want %d", st.LastSeq, want)
	}
}

func TestCDT921StartupHaltClosesHeldSlot(t *testing.T) {
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	const runID = "CDT-921-SLOT"
	_, _ = grantSlot(t, eng, runID)
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ScanJournalConsistency(context.Background()); err != nil {
		t.Fatal(err)
	}
	slots, err := c.Queue.Slots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.RunID == runID && slot.State != "released" {
			t.Fatalf("slot after startup halt = %+v, want released", slot)
		}
	}
}

func TestCDT921StartupHaltsReplayFailureOnceAndServesIt(t *testing.T) {
	ctx := context.Background()
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	clean := "CDT-921-CLEAN"
	bad := "CDT-921-BAD"
	cdt918SeedRunning(t, eng, clean, clean, cdt918Premise, "sess-clean")
	cdt921CorruptRunningRun(t, eng, bad)

	halted, err := c.ScanJournalConsistency(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(halted) != 1 || halted[0] != bad {
		t.Fatalf("halted = %+v, want only %s", halted, bad)
	}
	rows := cdt921RawRows(t, eng, bad, journal.KindRunHalted)
	if len(rows) != 1 {
		t.Fatalf("journal_inconsistent rows = %d, want one", len(rows))
	}
	var payload journal.HaltPayload
	if err := json.Unmarshal(rows[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Reason != run.ReasonJournalInconsistent || payload.RetryBudget != 0 ||
		payload.RetryRemaining != 0 || !strings.Contains(payload.Detail, "unknown intent") {
		t.Fatalf("halt payload = %+v", payload)
	}
	if _, err := c.ScanJournalConsistency(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(cdt921RawRows(t, eng, bad, journal.KindRunHalted)); got != 1 {
		t.Fatalf("second self-check wrote %d halt rows", got)
	}
	if got := len(cdt921RawRows(t, eng, clean, journal.KindRunHalted)); got != 0 {
		t.Fatalf("clean run was halted %d times", got)
	}

	halts, err := c.Halts(ctx)
	if err != nil {
		t.Fatalf("Halts with one bad run: %v", err)
	}
	count := 0
	for _, h := range halts {
		if h.RunID == bad && h.Reason == run.ReasonJournalInconsistent {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("Halts journal_inconsistent count = %d, want one: %+v", count, halts)
	}
	runs, err := c.Runs(ctx)
	if err != nil {
		t.Fatalf("Runs with one bad run: %v", err)
	}
	count = 0
	for _, r := range runs {
		if r.RunID == bad && r.State == "halted:journal_inconsistent" {
			count++
			if !r.NeedsOperator {
				t.Errorf("Runs bad row does not need the operator: %+v", r)
			}
		}
	}
	if count != 1 {
		t.Fatalf("Runs bad row count = %d, want one: %+v", count, runs)
	}
	res, err := c.Stop(ctx, bad)
	if err != nil || res.Halted != run.ReasonOperatorHalt {
		t.Fatalf("Stop journal_inconsistent = %+v, %v", res, err)
	}
	if got := len(cdt921RawRows(t, eng, bad, journal.KindRunHalted)); got != 2 {
		t.Fatalf("stop should add only operator_halt; halt rows = %d", got)
	}
}

func TestCDT921StartupHaltsReplayFailureFromNewAndHalted(t *testing.T) {
	for _, tc := range []struct {
		name   string
		halted bool
	}{{"new", false}, {"halted", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			eng := newEngine(t)
			c := newActionsChief(t, eng, &actionsAgent{})
			runID := "CDT-921-RAW-" + tc.name
			if tc.halted {
				cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-raw")
				cdt918Halt(t, eng, runID, run.ReasonStalled)
			}
			ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
				Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := eng.Append(ctx, ev); err != nil {
				t.Fatal(err)
			}

			if _, err := c.ScanJournalConsistency(ctx); err != nil {
				t.Fatal(err)
			}
			countJournals := func() int {
				count := 0
				for _, row := range cdt921RawRows(t, eng, runID, journal.KindRunHalted) {
					var p journal.HaltPayload
					if json.Unmarshal(row.Payload, &p) == nil && p.Reason == run.ReasonJournalInconsistent {
						count++
					}
				}
				return count
			}
			if got := countJournals(); got != 1 {
				t.Fatalf("journal_inconsistent rows = %d, want one", got)
			}
			raw, replayErr := run.New(eng, runID).RawState(ctx)
			if replayErr == nil || raw == nil || raw.Halt == nil ||
				raw.Halt.Reason != run.ReasonJournalInconsistent {
				t.Fatalf("raw recovery state = %+v, %v; want journal_inconsistent halt", raw, replayErr)
			}
			if _, err := c.ScanJournalConsistency(ctx); err != nil {
				t.Fatal(err)
			}
			if got := countJournals(); got != 1 {
				t.Fatalf("second self-check wrote %d journal_inconsistent rows", got)
			}
		})
	}
}
