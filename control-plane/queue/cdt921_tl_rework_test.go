package queue

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func TestCDT921DuplicateWaitOutcomeKeepsFirst(t *testing.T) {
	q, eng, _ := newTestQueue(t)
	ctx := context.Background()
	const runID = "CDT-921-WAIT-DUPLICATE"
	_ = claim(t, eng, runID)
	raw, err := jsonMarshal(waitIntent{Runner: runID, Model: "sonnet", Host: "testhost"})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{Effect: EffectWait, Intent: raw})
	if err != nil {
		t.Fatal(err)
	}
	ev.IdempotencyKey = WaitKey(runID, runID, 0)
	seq, err := eng.Append(ctx, ev)
	if err != nil {
		t.Fatal(err)
	}
	appendOutcome := func(outcome waitOutcome) {
		t.Helper()
		raw, err := jsonMarshal(outcome)
		if err != nil {
			t.Fatal(err)
		}
		ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
			Effect: EffectWait, IntentSeq: seq, Outcome: raw,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := eng.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	appendOutcome(waitOutcome{Runner: runID, Granted: true})
	appendOutcome(waitOutcome{Runner: runID, Released: true})
	slots, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.RunID == runID && slot.State != SlotHeld {
			t.Fatalf("duplicate wait outcome changed first outcome: slot=%+v", slot)
		}
	}
}

func TestCDT921RawHaltClosesClaimedWaiter(t *testing.T) {
	q, eng, root := newTestQueue(t)
	writeMap(t, root, ".claude/dev-team/models.local.json", `{"version":1,"concurrency":1}`)
	ctx := context.Background()
	_, _ = heldRun(t, q, eng, "CDT-921-CLAIMED-HOLDER")
	const runID = "CDT-921-CLAIMED-WAIT"
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, "runner-a", runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if granted, err := q.Grant(ctx, "runner-a", token, request(runID, runID, "sonnet")); err != nil || granted {
		t.Fatalf("claimed wait grant = %v, %v; want waiting", granted, err)
	}
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{"unknown":true}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(ctx, ev); err != nil {
		t.Fatal(err)
	}
	m.Slots = q
	if err := m.HaltWithoutReplay(ctx, "runner-a", token, run.ReasonOperatorHalt, "raw claimed close"); err != nil {
		t.Fatal(err)
	}
	slots, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.RunID == runID && slot.State == SlotWaiting {
			t.Fatalf("claimed waiter remained waiting after raw halt: %+v", slot)
		}
	}
}
