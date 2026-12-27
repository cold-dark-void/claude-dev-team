package run

import (
	"context"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

func TestCDT921SuspendedRunCanReachTerminalOrNamedHalt(t *testing.T) {
	tests := []struct {
		name  string
		want  string
		close func(context.Context, *Machine, int64) error
	}{
		{name: "completed", want: "completed", close: func(ctx context.Context, m *Machine, token int64) error {
			return m.Complete(ctx, "runner-a", token, nil, nil)
		}},
		{name: "failed", want: "failed", close: func(ctx context.Context, m *Machine, token int64) error {
			return m.Fail(ctx, "runner-a", token, "replay recovery")
		}},
	}
	for _, reason := range journal.HaltReasons {
		reason := reason
		tests = append(tests, struct {
			name  string
			want  string
			close func(context.Context, *Machine, int64) error
		}{name: "halt-" + reason, want: "halted:" + reason, close: func(ctx context.Context, m *Machine, token int64) error {
			return m.Halt(ctx, "runner-a", token, reason, "replay recovery")
		}})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			m, eng, _ := newTestMachine(t, "CDT-921-"+tc.name, "sonnet")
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
			if err := tc.close(ctx, m, token); err != nil {
				t.Fatalf("transition from suspended: %v", err)
			}
			st, err := eng.RunState(ctx, m.RunID())
			if err != nil {
				t.Fatal(err)
			}
			if st.Name() != tc.want {
				t.Fatalf("state = %s, want %s", st.Name(), tc.want)
			}
		})
	}
}
