package chief

import (
	"encoding/json"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

func cdt921AttemptState(runID, ticket string, status journal.Status,
	session, progress, last string) *journal.State {
	st := &journal.State{RunID: runID, Ticket: ticket, Status: status,
		ProgressTS: progress, LastTS: last}
	if session != "" {
		st.Effects = []journal.RecordedEffect{{
			Effect: "agent.session", Intent: json.RawMessage(`{"session_id":"` + session + `"}`),
		}}
	}
	return st
}

func TestCDT921LiveAttemptFoldPrefersSessionAndProgress(t *testing.T) {
	const ticket = "CDT-921-FOLD"
	sessionOld := cdt921AttemptState(ticket+"-r3", ticket, journal.StatusHalted,
		"sess-old", "2026-12-01T00:00:00Z", "2026-12-01T00:00:00Z")
	sessionlessNew := cdt921AttemptState(ticket+"-r8", ticket, journal.StatusRunning,
		"", "", "2026-12-02T00:00:00Z")
	states := map[string]*journal.State{sessionOld.RunID: sessionOld, sessionlessNew.RunID: sessionlessNew}
	if got := liveSibling(states, sessionOld); got != "" {
		t.Fatalf("sessionless live sibling displaced session-bearing source: %s", got)
	}
	operatorHalt := cdt921AttemptState(ticket+"-r4", ticket, journal.StatusHalted,
		"sess-operator", "", "")
	operatorHalt.Halt = &journal.Halt{Reason: journal.ReasonOperatorHalt}
	states = map[string]*journal.State{operatorHalt.RunID: operatorHalt, sessionlessNew.RunID: sessionlessNew}
	if got := liveSibling(states, operatorHalt); got != "" {
		t.Fatalf("sessionless live sibling displaced operator-halted session source: %s", got)
	}

	older := cdt921AttemptState(ticket+"-r2", ticket, journal.StatusRunning,
		"sess-two", "2026-12-03T00:00:00Z", "2026-12-01T00:00:00Z")
	newerAttempt := cdt921AttemptState(ticket+"-r8", ticket, journal.StatusRunning,
		"sess-eight", "2026-12-02T00:00:00Z", "2026-12-04T00:00:00Z")
	states = map[string]*journal.State{older.RunID: older, newerAttempt.RunID: newerAttempt}
	if got := liveSibling(states, older); got != newerAttempt.RunID {
		// The source is excluded; the other session-bearing attempt is the only
		// candidate and therefore remains the live sibling.
		t.Fatalf("live sibling = %s, want %s", got, newerAttempt.RunID)
	}
	if got := liveSibling(states, newerAttempt); got != older.RunID {
		t.Fatalf("progress did not select the session-bearing sibling: %s", got)
	}

	suspendedOld := cdt921AttemptState(ticket+"-r2", ticket, journal.StatusSuspended,
		"sess-two", "2026-12-03T00:00:00Z", "2026-12-01T00:00:00Z")
	suspendedNew := cdt921AttemptState(ticket+"-r8", ticket, journal.StatusSuspended,
		"sess-eight", "2026-12-02T00:00:00Z", "2026-12-04T00:00:00Z")
	selected, _ := deploySuspendedSelection(map[string]*journal.State{
		suspendedOld.RunID: suspendedOld, suspendedNew.RunID: suspendedNew,
	}, []string{suspendedOld.RunID, suspendedNew.RunID})
	if !selected[suspendedOld.RunID] || selected[suspendedNew.RunID] {
		t.Fatalf("deploy selection = %+v, want newest progress attempt r2", selected)
	}
}
