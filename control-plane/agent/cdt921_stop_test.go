package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func TestCDT921RawStopClosesHeldSlot(t *testing.T) {
	eng := newEngine(t)
	a := nativeAgent()
	q := queue.New(eng)
	a.NewQueue = func(*journal.Engine) Admitter { return q }
	const runID = "CDT-921-AGENT-SLOT"
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, "runner-a", runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "runner-a", token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	req := queue.Request{RunID: runID, Runner: runID, Model: "sonnet", Host: "testhost"}
	if granted, err := q.Grant(ctx, "runner-a", token, req); err != nil || !granted {
		t.Fatalf("grant = %v, %v", granted, err)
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
	if err := a.Stop(ctx, eng, runID, time.Second); err != nil {
		t.Fatalf("raw Stop: %v", err)
	}
	slots, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.RunID == runID && slot.State != queue.SlotReleased {
			t.Fatalf("slot after raw Stop = %+v, want released", slot)
		}
	}
}

func TestCDT921RawStopClaimsNewReleaseWatchEpisode(t *testing.T) {
	eng := newEngine(t)
	a := nativeAgent()
	const runID = "postrelease:v9.9.10"
	ctx := context.Background()
	repair, err := journal.NewEvent(runID, journal.KindRepair, journal.RepairPayload{
		Target: "postrelease:deploy", Observation: `{"step":"deploy","outcome":"spawned"}`,
		Action: "the post-release watch ran deploy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(ctx, repair); err != nil {
		t.Fatal(err)
	}
	bad, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(ctx, bad); err != nil {
		t.Fatal(err)
	}
	if err := a.Stop(ctx, eng, runID, time.Second); err != nil {
		t.Fatalf("raw Stop of new release episode: %v", err)
	}
	events, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	claims, halts := 0, 0
	for _, ev := range events {
		switch ev.Kind {
		case journal.KindRunClaimed:
			claims++
		case journal.KindRunHalted:
			halts++
		}
	}
	if claims != 1 || halts != 1 {
		t.Fatalf("claim/halt rows = %d/%d, want 1/1", claims, halts)
	}
	raw, replayErr := run.New(eng, runID).RawState(ctx)
	if replayErr == nil || raw == nil || raw.Name() != "halted:operator_halt" {
		t.Fatalf("raw state = %+v, %v; want halted:operator_halt beside the replay error", raw, replayErr)
	}
}

func TestCDT921AgentStopWritesWithoutFullReplay(t *testing.T) {
	eng := newEngine(t)
	a := nativeAgent()
	const runID = "CDT-921-AGENT-STOP"
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, "runner-a", runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "runner-a", token, "sonnet"); err != nil {
		t.Fatal(err)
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
	if err := a.Stop(ctx, eng, runID, time.Second); err != nil {
		t.Fatalf("Stop on replay-failing run: %v", err)
	}
	if got := cdt920CountRows(t, eng, runID, journal.KindRunHalted); got != 1 {
		t.Fatalf("halt rows = %d, want one", got)
	}
	if err := a.Stop(ctx, eng, runID, time.Second); err != nil {
		t.Fatalf("idempotent re-stop: %v", err)
	}
	if got := cdt920CountRows(t, eng, runID, journal.KindRunHalted); got != 1 {
		t.Fatalf("re-stop wrote %d halt rows", got)
	}
}
