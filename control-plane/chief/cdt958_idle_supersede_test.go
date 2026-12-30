package chief

import (
	"context"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt958AssertBoardSupersede(t *testing.T, c *Chief, want map[string]string) {
	t.Helper()
	rows := servedRuns(t, c)
	for id, wantID := range want {
		row, ok := rows[id]
		if !ok {
			t.Errorf("%s is missing from the served board", id)
			continue
		}
		if got := row.SupersededBy; got != wantID {
			t.Errorf("%s superseded_by = %q, want %q", id, got, wantID)
		}
	}
}

// MUST/CDT-958 AC2: a stopped later attempt is not a carrier over the live
// attempt that owns the idle finding.
func TestCDT958IdleLadderIgnoresLaterStoppedAttempts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		end    string
		reason string
		old    bool
	}{
		{name: "operator halt", end: "halted", reason: run.ReasonOperatorHalt},
		{name: "failed", end: "failed", reason: run.ReasonBudgetExhausted},
		{name: "archived operator halt", end: "halted", reason: run.ReasonOperatorHalt, old: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			turnEnd := cdt859Stamp(0)
			at := turnEnd.Add(DefaultIdleTurnBound)
			const liveID = "CDT-958-idle-live"
			const laterID = "CDT-958-idle-live-r2"
			f := cdt859FixSession(t, "sess-"+liveID)
			f.turnEndedIdle(turnEnd)
			cdt860SeedHosted(t, eng, liveID, f, turnEnd)
			laterClock := func() time.Time { return turnEnd }
			if tc.old {
				laterClock = func() time.Time { return turnEnd.Add(-8 * 24 * time.Hour) }
			}
			seedLiveWorkRun(t, eng, laterID, liveID, tc.end, tc.reason, laterClock)
			c := cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })

			steps := tick(t, c)
			if len(steps) != 1 || steps[0].Step != stepNudge {
				t.Fatalf("idle ladder steps = %+v, want the live attempt's nudge", steps)
			}
			cdt958AssertBoardSupersede(t, c, map[string]string{liveID: "", laterID: liveID})
			for _, row := range recoveryRowsOf(t, eng, liveID) {
				if row.Step == stepSuperseded {
					t.Errorf("the live attempt was skipped by a stopped later attempt: %+v", row)
				}
			}
		})
	}
}

// MUST/CDT-958 AC2: the newest non-carrier keeps the board's empty superseder.
func TestCDT958NewestNonCarrierDoesNotSupersedeToOlderAttempt(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	const ticket = "CDT-958-non-carrier"
	const olderID = ticket
	const newestID = ticket + "-r2"
	seedLiveWorkRun(t, eng, olderID, ticket, "halted", run.ReasonOperatorHalt, nil)
	seedLiveWorkRun(t, eng, newestID, ticket, "failed", run.ReasonBudgetExhausted, nil)
	states, err := c.attemptStates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, skip := supersededByAt(states, states[newestID], c.now())
	if got != "" || !skip {
		t.Fatalf("supersededByAt(newest non-carrier) = (%q, %v), want (\"\", true)", got, skip)
	}
	cdt958AssertBoardSupersede(t, c, map[string]string{olderID: newestID, newestID: ""})
}

// MUST/CDT-958 AC2: equal-attempt siblings use the board's timestamp/run-id order.
func TestCDT958EqualAttemptSiblingUsesBoardOrdering(t *testing.T) {
	const ticket = "CDT-958-equal-attempt"
	older := cdt921AttemptState(ticket+"-r1", ticket, journal.StatusRunning, "", "", "2026-12-01T00:00:00Z")
	newer := cdt921AttemptState(ticket, ticket, journal.StatusRunning, "", "", "2026-12-02T00:00:00Z")
	states := map[string]*journal.State{older.RunID: older, newer.RunID: newer}
	got, skip := supersededByAt(states, older, time.Now())
	if got != newer.RunID || !skip {
		t.Fatalf("supersededByAt(equal-attempt sibling) = (%q, %v), want (%q, true)", got, skip, newer.RunID)
	}
}

// MUST/CDT-958 AC2: the ladder and board share the shipped carrier reading.
func TestCDT958LadderUsesShippedCarrierReading(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	const ticket = "CDT-958-shipped-carrier"
	masterRepoWithFolds(t, foldSubject(ticket))
	plantShipCard(t, ticket, "ship-choice", "merge")
	const liveID = ticket
	const shippedID = ticket + "-r2"
	seedLiveWorkRun(t, eng, liveID, ticket, "running", "", nil)
	seedLiveWorkRun(t, eng, shippedID, ticket, "halted", run.ReasonOperatorHalt, nil)
	states, err := c.attemptStates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	skipped, err := c.skipSupersededOrLive(context.Background(), states, states[liveID], "idle_turn", "cdt958-shipped")
	if err != nil {
		t.Fatal(err)
	}
	if !skipped {
		t.Fatal("live attempt was not skipped for the newer shipped carrier")
	}
	cdt958AssertBoardSupersede(t, c, map[string]string{liveID: shippedID, shippedID: ""})
}

// MUST/CDT-958 AC2: the newest live carrier is not skipped toward an older sibling.
func TestCDT958NewestLiveCarrierIsNotSkipped(t *testing.T) {
	const ticket = "CDT-958-newest-live"
	older := cdt921AttemptState(ticket, ticket, journal.StatusRunning, "", "", "2026-12-01T00:00:00Z")
	newer := cdt921AttemptState(ticket+"-r2", ticket, journal.StatusRunning, "", "", "2026-12-02T00:00:00Z")
	states := map[string]*journal.State{older.RunID: older, newer.RunID: newer}
	c := newTestChief(t, newEngine(t), &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	skipped, err := c.skipSupersededOrLive(context.Background(), states, newer, "idle_turn", "cdt958-newest-live")
	if err != nil {
		t.Fatal(err)
	}
	if skipped {
		t.Fatal("the newest live carrier was skipped toward an older live sibling")
	}
}

// MUST/CDT-958 AC2: the carrier rule does not disable supersession by a newer
// live or result-bearing attempt.
func TestCDT958IdleLadderKeepsNewerCarrierSupersession(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  string
	}{
		{name: "newer live", end: "running"},
		{name: "newer result", end: "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			turnEnd := cdt859Stamp(0)
			at := turnEnd.Add(DefaultIdleTurnBound)
			const liveID = "CDT-958-carrier-live"
			const newerID = "CDT-958-carrier-live-r2"
			f := cdt859FixSession(t, "sess-"+liveID)
			f.turnEndedIdle(turnEnd)
			cdt860SeedHosted(t, eng, liveID, f, turnEnd)
			seedLiveWorkRun(t, eng, newerID, liveID, tc.end, "", func() time.Time { return turnEnd })
			c := cdt860IdleChief(t, eng, &fakeAgent{}, func() time.Time { return at })

			steps := tick(t, c)
			if len(steps) != 0 {
				t.Fatalf("idle ladder steps = %+v, want a superseded skip", steps)
			}
			cdt958AssertBoardSupersede(t, c, map[string]string{liveID: newerID, newerID: ""})
			rows := recoveryRowsOf(t, eng, liveID)
			if len(rows) != 1 || rows[0].Step != stepSuperseded {
				t.Fatalf("recovery rows = %+v, want one superseded skip", rows)
			}
		})
	}
}
