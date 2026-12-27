package journal

import (
	"context"
	"testing"
)

func TestCDT921RunStateRereadsWhenConcurrentRepairAlreadyExists(t *testing.T) {
	ctx := context.Background()
	eng, runID, _ := cdt921DuplicateJournal(t)
	if _, err := eng.RunState(ctx, runID); err != nil {
		t.Fatal(err)
	}
	events, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	full, err := Replay(events)
	if err != nil {
		t.Fatal(err)
	}
	stale := full.clone()
	stale.Repairs = nil
	eng.storeState(runID, stale)
	got, err := eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Repairs) != 1 || got.Repairs[0].Action != "replay_anomaly" {
		t.Fatalf("RunState returned pre-repair projection: %+v", got.Repairs)
	}
}
