package chief

import (
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// MUST/CDT-956 AC1: a running attempt carries its ticket over every newer
// operator stop, and the carrier omits superseded_by while every other attempt names it.
func TestCDT956RunningAttemptCarriesTicketOverNewerOperatorStops(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	seedLiveWorkRun(t, eng, "CDT-904-r3", "CDT-904", "running", "", nil)
	for _, id := range []string{
		"CDT-904-r4", "CDT-904-r5", "CDT-904-r6", "CDT-904-r7", "CDT-904-r8",
	} {
		seedLiveWorkRun(t, eng, id, "CDT-904", "halted", run.ReasonOperatorHalt, nil)
	}

	byID := servedRuns(t, c)
	if got := byID["CDT-904-r3"]; got.State != "running" || got.SupersededBy != "" {
		t.Errorf("running carrier = %+v, want running with no superseded_by", got)
	}
	for _, id := range []string{
		"CDT-904-r4", "CDT-904-r5", "CDT-904-r6", "CDT-904-r7", "CDT-904-r8",
	} {
		if got := byID[id].SupersededBy; got != "CDT-904-r3" {
			t.Errorf("%s superseded_by = %q, want CDT-904-r3", id, got)
		}
	}
	for _, row := range servedRunsRaw(t, c) {
		if jsonKey(t, row, "run_id") != "CDT-904-r3" {
			continue
		}
		if _, present := row["superseded_by"]; present {
			t.Error("the running carrier serves a superseded_by key")
		}
	}
}

// MUST/CDT-956 AC1: an unarchived halt the operator did not choose outranks a
// newer operator stop or failed attempt and keeps its needs_operator reading.
func TestCDT956LiveHaltCarriesTicketOverNewerTerminalAttempt(t *testing.T) {
	for _, tc := range []struct {
		name         string
		firstReason  string
		secondEnd    string
		secondReason string
	}{
		{name: "stalled over operator stop", firstReason: run.ReasonStalled,
			secondEnd: "halted", secondReason: run.ReasonOperatorHalt},
		{name: "workflow halt over failure", firstReason: run.ReasonWorkflowHalt,
			secondEnd: "failed", secondReason: run.ReasonBudgetExhausted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
			seedLiveWorkRun(t, eng, "carrier-run", "carrier-run", "halted", tc.firstReason, nil)
			seedLiveWorkRun(t, eng, "carrier-run-r2", "carrier-run", tc.secondEnd, tc.secondReason, nil)

			byID := servedRuns(t, c)
			carrier := byID["carrier-run"]
			if carrier.SupersededBy != "" || !carrier.NeedsOperator {
				t.Errorf("carrier = %+v, want no superseded_by and needs_operator", carrier)
			}
			if got := byID["carrier-run-r2"].SupersededBy; got != "carrier-run" {
				t.Errorf("newer attempt superseded_by = %q, want carrier-run", got)
			}
		})
	}
}

// MUST/CDT-956 AC1: a completed result remains the carrier over a newer failed
// attempt, which names the completed row instead.
func TestCDT956CompletedCarrierSurvivesNewerFailedAttempt(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedLiveWorkRun(t, eng, "complete-run", "complete-run", "completed", "", nil)
	seedLiveWorkRun(t, eng, "complete-run-r2", "complete-run", "failed", run.ReasonBudgetExhausted, nil)

	byID := servedRuns(t, c)
	if got := byID["complete-run"]; got.State != "completed" || got.SupersededBy != "" {
		t.Errorf("completed carrier = %+v, want completed with no superseded_by", got)
	}
	if got := byID["complete-run-r2"].SupersededBy; got != "complete-run" {
		t.Errorf("failed attempt superseded_by = %q, want complete-run", got)
	}
}
