package queue

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func TestCDT921TransitionClosesWaitingSlot(t *testing.T) {
	tests := []struct {
		name  string
		close func(context.Context, *run.Machine, int64) error
	}{
		{name: "completed", close: func(ctx context.Context, m *run.Machine, token int64) error {
			return m.Complete(ctx, "runner-a", token, nil, nil)
		}},
		{name: "failed", close: func(ctx context.Context, m *run.Machine, token int64) error {
			return m.Fail(ctx, "runner-a", token, "recovery")
		}},
	}
	for _, reason := range journal.HaltReasons {
		reason := reason
		tests = append(tests, struct {
			name  string
			close func(context.Context, *run.Machine, int64) error
		}{name: "halt-" + reason, close: func(ctx context.Context, m *run.Machine, token int64) error {
			return m.Halt(ctx, "runner-a", token, reason, "recovery")
		}})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q, eng, root := newTestQueue(t)
			writeMap(t, root, ".claude/dev-team/models.local.json", `{"version":1,"concurrency":1}`)
			ctx := context.Background()
			_, _ = heldRun(t, q, eng, "HOLDER-"+tc.name)
			runID := "WAIT-" + tc.name
			token := claim(t, eng, runID)
			m := run.New(eng, runID)
			if granted, err := q.Grant(ctx, "runner-a", token, request(runID, runID, "sonnet")); err != nil || granted {
				t.Fatalf("waiting grant = %v, %v", granted, err)
			}
			m.Slots = q
			if err := tc.close(ctx, m, token); err != nil {
				t.Fatal(err)
			}
			if got := stateOf(t, q, runID, runID); got != SlotReleased {
				t.Fatalf("slot after %s = %s, want released", tc.name, got)
			}
			events, err := eng.Events(ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			closed := false
			for _, ev := range events {
				var ef journal.Effect
				if ev.Kind != journal.KindSideEffect || json.Unmarshal(ev.Payload, &ef) != nil ||
					ef.Effect != EffectWait || ef.IntentSeq == 0 {
					continue
				}
				if outcome := waitOutcomeOf(ev); outcome != nil && outcome.Released && !outcome.Granted {
					closed = true
				}
			}
			if !closed {
				t.Fatalf("%s left no released wait outcome", tc.name)
			}
		})
	}
}

func TestCDT921AdmissionClosesBadWaitAndGrantsOldestRunnableOnce(t *testing.T) {
	q, eng, root := newTestQueue(t)
	ctx := context.Background()
	writeMap(t, root, ".claude/dev-team/models.local.json", `{"version":1,"concurrency":3}`)

	var holders []*run.Machine
	var tokens []int64
	for _, id := range []string{"HOLD-1", "HOLD-2", "HOLD-3"} {
		m, token := heldRun(t, q, eng, id)
		holders = append(holders, m)
		tokens = append(tokens, token)
	}
	_ = holders
	_ = tokens

	badToken := claim(t, eng, "WAIT-BAD")
	if granted, err := q.Grant(ctx, "runner-a", badToken, request("WAIT-BAD", "WAIT-BAD", "sonnet")); err != nil || granted {
		t.Fatalf("bad waiter grant = %v, %v; want waiting", granted, err)
	}
	ev, err := journal.NewEvent("WAIT-BAD", journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(ctx, ev); err != nil {
		t.Fatal(err)
	}

	oldToken := claim(t, eng, "WAIT-OLD")
	if granted, err := q.Grant(ctx, "runner-a", oldToken, request("WAIT-OLD", "WAIT-OLD", "sonnet")); err != nil || granted {
		t.Fatalf("old waiter grant = %v, %v; want waiting", granted, err)
	}
	newToken := claim(t, eng, "WAIT-NEW")
	if granted, err := q.Grant(ctx, "runner-a", newToken, request("WAIT-NEW", "WAIT-NEW", "sonnet")); err != nil || granted {
		t.Fatalf("new waiter grant = %v, %v; want waiting", granted, err)
	}

	for i := 1; i <= 2; i++ {
		id := "HOLD-" + string(rune('0'+i))
		if err := q.Release(ctx, "runner-a", tokens[i], request(id, id, "sonnet")); err != nil {
			t.Fatal(err)
		}
	}
	// The newer waiter's grant call is one admission tick: it closes the bad
	// wait and grants the oldest runnable waiter without admitting itself too.
	if granted, err := q.Grant(ctx, "runner-a", newToken, request("WAIT-NEW", "WAIT-NEW", "sonnet")); err != nil || granted {
		t.Fatalf("newer waiter admission = %v, %v; want one older grant only", granted, err)
	}
	if got := stateOf(t, q, "WAIT-BAD", "WAIT-BAD"); got != SlotReleased {
		t.Fatalf("replay-failing waiter = %s, want released", got)
	}
	if got := stateOf(t, q, "WAIT-OLD", "WAIT-OLD"); got != SlotHeld {
		t.Fatalf("oldest runnable waiter = %s, want held", got)
	}
	if got := stateOf(t, q, "WAIT-NEW", "WAIT-NEW"); got != SlotWaiting {
		t.Fatalf("newer waiter = %s, want still waiting after one tick", got)
	}
}
