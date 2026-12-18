package agent

import (
	"io"
	"sync"
	"testing"
)

// cdt874C3SeedSink is the stdout sink of the reattach seed proof: it records
// every NoteIdle seed the runner hands its capture.
type cdt874C3SeedSink struct {
	mu    sync.Mutex
	seeds []bool
}

func (s *cdt874C3SeedSink) Write(p []byte) (int, error) { return len(p), nil }

func (s *cdt874C3SeedSink) NoteIdle(idle bool) {
	s.mu.Lock()
	s.seeds = append(s.seeds, idle)
	s.mu.Unlock()
}

func (s *cdt874C3SeedSink) got() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]bool(nil), s.seeds...)
}

// SPEC-058 AC2 (CDT-874-C3 Q2/Q4/Q9): ShimRunner.Adopt re-seeds the capture
// sink from the fresh status reading its own reattach, before newShimProcess
// attaches the streams — &true seeds idle, &false seeds busy, and nil (an old
// shim, absent key) leaves the sink untouched.
func TestCdt874C3ShimRunnerAdoptSeedsTheIdleReading(t *testing.T) {
	tr, fa := true, false
	cases := []struct {
		name string
		idle *bool
		want []bool
	}{
		{"idle reading", &tr, []bool{true}},
		{"busy reading", &fa, []bool{false}},
		{"unknown reading (nil) leaves the sink untouched", nil, nil},
	}
	for _, tc := range cases {
		status := runningStatus(9999)
		status.Idle = tc.idle
		fs := newFakeShim(t, status)
		sink := &cdt874C3SeedSink{}
		r := &ShimRunner{
			Native: Native{Stdout: sink, Stderr: io.Discard},
			Attach: func(string) (ShimConn, error) { return fs, nil },
		}
		p, err := r.Adopt("CDT-874-C3")
		if err != nil {
			t.Fatalf("%s: adopt: %v", tc.name, err)
		}
		got := sink.got()
		if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
			t.Errorf("%s: seeds = %v, want %v", tc.name, got, tc.want)
		}
		_ = p.Stop(0)
	}
}

// SPEC-058 AC2 (CDT-874-C3 Q4): a stdout sink that carries no NoteIdle seam
// (io.Discard, the bare stdout) leaves the reattach unchanged — the seed is
// type-asserted, never assumed.
func TestCdt874C3ShimRunnerAdoptWithNoSeedSinkIsUnchanged(t *testing.T) {
	status := runningStatus(9999)
	tr := true
	status.Idle = &tr
	fs := newFakeShim(t, status)
	r := &ShimRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		Attach: func(string) (ShimConn, error) { return fs, nil },
	}
	p, err := r.Adopt("CDT-874-C3")
	if err != nil {
		t.Fatalf("adopt over a sink with no idle seam: %v", err)
	}
	_ = p.Stop(0)
}
