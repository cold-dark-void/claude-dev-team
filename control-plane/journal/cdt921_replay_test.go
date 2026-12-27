package journal

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func cdt921Event(t *testing.T, runID string, kind Kind, payload any) Event {
	t.Helper()
	ev, err := NewEvent(runID, kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func cdt921DuplicateJournal(t *testing.T) (*Engine, string, []Event) {
	t.Helper()
	ctx := context.Background()
	eng, err := OpenPath(ctx, filepath.Join(t.TempDir(), "cdt921.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	runID := "CDT-921-DUP"
	appendEvent := func(ev Event) int64 {
		t.Helper()
		seq, err := eng.Append(ctx, ev)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	appendEvent(cdt921Event(t, runID, KindRunClaimed, ClaimPayload{Owner: "runner", Token: 1}))
	appendEvent(cdt921Event(t, runID, KindRunStarted, StartPayload{StallLimitS: 30}))
	intent := cdt921Event(t, runID, KindSideEffect, Effect{Effect: "push", Intent: json.RawMessage(`{"sha":"first"}`)})
	intent.IdempotencyKey = "cdt921:push"
	intentSeq := appendEvent(intent)
	appendEvent(cdt921Event(t, runID, KindSideEffect, Effect{Effect: "push", IntentSeq: intentSeq, Outcome: json.RawMessage(`{"sha":"first"}`)}))
	duplicateSeq := appendEvent(cdt921Event(t, runID, KindSideEffect, Effect{Effect: "push", IntentSeq: intentSeq, Outcome: json.RawMessage(`{"sha":"duplicate"}`)}))
	events, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if events[len(events)-1].Seq != duplicateSeq {
		t.Fatal("duplicate fixture did not land last")
	}
	return eng, runID, events
}

func TestCDT921DuplicateOutcomeKeepsFirstAndJournalsOneRepair(t *testing.T) {
	ctx := context.Background()
	eng, runID, events := cdt921DuplicateJournal(t)
	st, err := Replay(events)
	if err != nil {
		t.Fatalf("Replay duplicate outcome: %v", err)
	}
	if len(st.Effects) != 1 || st.Effects[0].OutcomeSeq == 0 {
		t.Fatalf("effects = %+v, want the first outcome", st.Effects)
	}
	if got := string(st.Effects[0].Outcome); got != `{"sha":"first"}` {
		t.Fatalf("outcome = %s, want first outcome", got)
	}
	if st.Effects[0].OutcomeSeq != events[len(events)-2].Seq || st.LastSeq != events[len(events)-1].Seq {
		t.Fatalf("outcome/last seq = %d/%d, want %d/%d", st.Effects[0].OutcomeSeq, st.LastSeq, events[len(events)-2].Seq, events[len(events)-1].Seq)
	}
	if len(st.ReplayAnomalies) != 1 {
		t.Fatalf("anomalies = %+v, want one", st.ReplayAnomalies)
	}
	a := st.ReplayAnomalies[0]
	if a.IntentSeq != st.Effects[0].Seq || a.KeptOutcomeSeq != st.Effects[0].OutcomeSeq || a.DuplicateOutcomeSeq != st.LastSeq {
		t.Fatalf("anomaly = %+v, want intent/kept/duplicate seqs", a)
	}

	before := len(events)
	replayed, err := eng.RunState(ctx, runID)
	if err != nil {
		t.Fatalf("RunState: %v", err)
	}
	if len(replayed.Repairs) != 1 || replayed.Repairs[0].Action != "replay_anomaly" {
		t.Fatalf("repairs = %+v, want one replay_anomaly", replayed.Repairs)
	}
	obs := replayed.Repairs[0].Observation
	for _, needle := range []string{"intent", "kept", "duplicate"} {
		if !strings.Contains(obs, needle) {
			t.Errorf("observation %q does not name %s", obs, needle)
		}
	}
	after, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != before+1 {
		t.Fatalf("rows = %d, want one repair appended to %d", len(after), before)
	}
	for i := range events {
		if string(events[i].Payload) != string(after[i].Payload) || events[i].Seq != after[i].Seq {
			t.Fatalf("existing row %d changed", i)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := eng.RunState(ctx, runID); err != nil {
			t.Fatal(err)
		}
	}
	again, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != len(after) {
		t.Fatalf("repeated replay appended rows: %d -> %d", len(after), len(again))
	}
}

func TestCDT921DuplicateRepairIsIdempotentAcrossRestart(t *testing.T) {
	ctx := context.Background()
	eng, runID, events := cdt921DuplicateJournal(t)
	path := eng.Path()
	if _, err := eng.RunState(ctx, runID); err != nil {
		t.Fatal(err)
	}
	before, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(events)+1 {
		t.Fatalf("rows before restart = %d, want one repair", len(before))
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := OpenPath(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	for i := 0; i < 2; i++ {
		if _, err := restarted.RunState(ctx, runID); err != nil {
			t.Fatal(err)
		}
	}
	after, err := restarted.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("restart appended rows: %d -> %d", len(before), len(after))
	}
}

func TestCDT921CleanJournalAppendsNoRepair(t *testing.T) {
	ctx := context.Background()
	eng, err := OpenPath(ctx, filepath.Join(t.TempDir(), "cdt921-clean.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	runID := "CDT-921-CLEAN"
	for _, ev := range []Event{
		cdt921Event(t, runID, KindRunClaimed, ClaimPayload{Owner: "runner", Token: 1}),
		cdt921Event(t, runID, KindRunStarted, StartPayload{StallLimitS: 30}),
	} {
		if _, err := eng.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	intent := cdt921Event(t, runID, KindSideEffect, Effect{Effect: "push", Intent: json.RawMessage(`{"sha":"first"}`)})
	intent.IdempotencyKey = "cdt921:clean:push"
	intentSeq, err := eng.Append(ctx, intent)
	if err != nil {
		t.Fatal(err)
	}
	outcome := cdt921Event(t, runID, KindSideEffect, Effect{Effect: "push", IntentSeq: intentSeq, Outcome: json.RawMessage(`{"sha":"first"}`)})
	if _, err := eng.Append(ctx, outcome); err != nil {
		t.Fatal(err)
	}
	before, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	st, err := eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.ReplayAnomalies) != 0 || len(st.Repairs) != 0 {
		t.Fatalf("clean state has anomalies/repairs: %+v", st)
	}
	after, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("clean replay appended rows: %d -> %d", len(before), len(after))
	}
}
