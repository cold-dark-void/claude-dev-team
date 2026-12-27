package run

import (
	"context"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

type cdt921SlotRecorder struct{ calls int }

func (r *cdt921SlotRecorder) ReleaseHeld(context.Context, *journal.Tx, string, string) (bool, error) {
	r.calls++
	return true, nil
}

func TestCDT921SuspendedTransitionClosesSlot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close func(context.Context, *Machine, int64) error
	}{
		{name: "completed", close: func(ctx context.Context, m *Machine, token int64) error {
			return m.Complete(ctx, "runner-a", token, nil, nil)
		}},
		{name: "failed", close: func(ctx context.Context, m *Machine, token int64) error {
			return m.Fail(ctx, "runner-a", token, "recovery")
		}},
		{name: "halt", close: func(ctx context.Context, m *Machine, token int64) error {
			return m.Halt(ctx, "runner-a", token, ReasonOperatorHalt, "recovery")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			m, _, _ := newTestMachine(t, "CDT-921-SUSPENDED-SLOT-"+tc.name, "sonnet")
			token, err := m.Claim(ctx, "runner-a", "CDT-921", "orchestrate", "sonnet")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Start(ctx, "runner-a", token, "sonnet"); err != nil {
				t.Fatal(err)
			}
			if err := m.SuspendClose(ctx, "runner-a", token, 0, "", nil, journal.SuspendPayload{}); err != nil {
				t.Fatal(err)
			}
			token, err = m.Claim(ctx, "runner-a", "CDT-921", "orchestrate", "sonnet")
			if err != nil {
				t.Fatal(err)
			}
			recorder := &cdt921SlotRecorder{}
			m.Slots = recorder
			if err := tc.close(ctx, m, token); err != nil {
				t.Fatal(err)
			}
			if recorder.calls != 1 {
				t.Fatalf("slot close calls = %d, want one", recorder.calls)
			}
		})
	}
}
