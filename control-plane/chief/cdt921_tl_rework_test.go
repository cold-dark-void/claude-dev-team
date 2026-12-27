package chief

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func TestCDT921SessionBearingSuspendedSourceIgnoresSessionlessSibling(t *testing.T) {
	const ticket = "CDT-921-AC3-SUSPENDED"
	source := cdt921AttemptState(ticket+"-r3", ticket, journal.StatusSuspended,
		"sess-source", "2026-12-01T00:00:00Z", "2026-12-01T00:00:00Z")
	sibling := cdt921AttemptState(ticket+"-r8", ticket, journal.StatusRunning,
		"", "2026-12-04T00:00:00Z", "2026-12-04T00:00:00Z")
	states := map[string]*journal.State{source.RunID: source, sibling.RunID: sibling}
	if got := liveSibling(states, source); got != "" {
		t.Fatalf("sessionless sibling displaced session-bearing suspended source: %s", got)
	}
}

func TestCDT921DeploySelectionRanksSessionBeforeLiveState(t *testing.T) {
	const ticket = "CDT-921-AC3-DEPLOY"
	suspended := cdt921AttemptState(ticket+"-r3", ticket, journal.StatusSuspended,
		"sess-suspended", "2026-12-01T00:00:00Z", "2026-12-01T00:00:00Z")
	running := cdt921AttemptState(ticket+"-r8", ticket, journal.StatusRunning,
		"", "2026-12-04T00:00:00Z", "2026-12-04T00:00:00Z")
	states := map[string]*journal.State{suspended.RunID: suspended, running.RunID: running}
	selected, skipped := deploySuspendedSelection(states, []string{suspended.RunID, running.RunID})
	if !selected[suspended.RunID] || selected[running.RunID] {
		t.Fatalf("session-bearing suspended attempt did not win: selected=%+v skipped=%+v", selected, skipped)
	}
	if skipped[running.RunID] != "" {
		t.Fatalf("live sessionless attempt was incorrectly skipped: %+v", skipped)
	}

	sessionlessSuspended := cdt921AttemptState(ticket+"-r4", ticket, journal.StatusSuspended,
		"", "2026-12-05T00:00:00Z", "2026-12-05T00:00:00Z")
	sessionRunning := cdt921AttemptState(ticket+"-r9", ticket, journal.StatusRunning,
		"sess-running", "2026-12-01T00:00:00Z", "2026-12-01T00:00:00Z")
	selected, skipped = deploySuspendedSelection(map[string]*journal.State{
		sessionlessSuspended.RunID: sessionlessSuspended, sessionRunning.RunID: sessionRunning,
	}, []string{sessionlessSuspended.RunID, sessionRunning.RunID})
	if selected[sessionlessSuspended.RunID] || skipped[sessionlessSuspended.RunID] != sessionRunning.RunID {
		t.Fatalf("session-bearing live attempt did not displace sessionless suspended attempt: selected=%+v skipped=%+v", selected, skipped)
	}
}

func cdt921TLAppendUnknownOutcome(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{"unknown":true}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
}

func TestCDT921StartupHaltsTerminalReplayFailure(t *testing.T) {
	for _, terminal := range []string{"completed", "failed"} {
		t.Run(terminal, func(t *testing.T) {
			ctx := context.Background()
			eng := newEngine(t)
			c := newActionsChief(t, eng, &actionsAgent{})
			runID := "CDT-921-TERMINAL-" + terminal
			cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-terminal")
			st := stateOfRun(t, eng, runID)
			m := run.New(eng, runID)
			var err error
			if terminal == "completed" {
				err = m.Complete(ctx, st.Owner, st.Token, nil, nil)
			} else {
				err = m.Fail(ctx, st.Owner, st.Token, "terminal fixture")
			}
			if err != nil {
				t.Fatal(err)
			}
			cdt921TLAppendUnknownOutcome(t, eng, runID)
			if _, err := c.ScanJournalConsistency(ctx); err != nil {
				t.Fatal(err)
			}
			rows := cdt921RawRows(t, eng, runID, journal.KindRunHalted)
			if len(rows) != 1 {
				t.Fatalf("terminal replay-failing run has %d halt rows, want one", len(rows))
			}
			var payload journal.HaltPayload
			if err := json.Unmarshal(rows[0].Payload, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Reason != run.ReasonJournalInconsistent || payload.RetryBudget != 0 || payload.RetryRemaining != 0 {
				t.Fatalf("terminal halt payload = %+v", payload)
			}
			raw, replayErr := run.New(eng, runID).RawState(ctx)
			if replayErr == nil || raw == nil || raw.Name() != "halted:journal_inconsistent" {
				t.Fatalf("raw terminal recovery = %+v, %v", raw, replayErr)
			}
			if !raw.Terminal {
				t.Fatalf("terminal replay-failing run lost Terminal=true: %+v", raw)
			}
			if _, err := c.Stop(ctx, runID); !errors.Is(err, ErrNotStoppable) {
				t.Fatalf("Stop terminal replay-failing run = %v, want ErrNotStoppable", err)
			}
			if _, err := c.ScanJournalConsistency(ctx); err != nil {
				t.Fatal(err)
			}
			if got := len(cdt921RawRows(t, eng, runID, journal.KindRunHalted)); got != 1 {
				t.Fatalf("second scan wrote %d halt rows", got)
			}
		})
	}
}

func TestCDT921StartupDoesNotRehaltOperatorStoppedRun(t *testing.T) {
	ctx := context.Background()
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	const runID = "CDT-921-OPERATOR-IDEMPOTENT"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-operator")
	cdt918Halt(t, eng, runID, run.ReasonOperatorHalt)
	cdt921TLAppendUnknownOutcome(t, eng, runID)
	if _, err := c.ScanJournalConsistency(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(cdt921RawRows(t, eng, runID, journal.KindRunHalted)); got != 1 {
		t.Fatalf("scan after operator stop wrote %d halt rows, want the original one", got)
	}
	if _, err := c.ScanJournalConsistency(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(cdt921RawRows(t, eng, runID, journal.KindRunHalted)); got != 1 {
		t.Fatalf("second scan wrote %d halt rows", got)
	}
}
