package agent

import (
	"io"
	"testing"
)

// cdt874IdleSink is the SPEC-058 CDT-874-C2 gate fixture: a stdout sink that
// carries the three readings steerBoundaryOpen asks — the tool boundary, the
// turn-end stamp, and the idle reading — exactly as hostadapter.Capture
// shapes them. The gate reads it from this test's goroutine alone.
type cdt874IdleSink struct {
	toolTS   string
	named    bool
	turnTS   string
	idle     bool
	idleName bool
}

func (s *cdt874IdleSink) Write(p []byte) (int, error) { return len(p), nil }

func (s *cdt874IdleSink) ToolBoundary() (string, bool) { return s.toolTS, s.named }

func (s *cdt874IdleSink) TurnEndTS() string { return s.turnTS }

func (s *cdt874IdleSink) Idle() (bool, bool) {
	if !s.idleName {
		return false, false
	}
	return s.idle, true
}

// SPEC-058 AC1 Q2: the agent reads the idle reading through the seam — the
// native runner over an IdleSource sink reports it, a capture-less runner
// answers (false,false), the no-idle shape.
func TestCapturedIdleReadsTheIdleSeam(t *testing.T) {
	sink := &cdt874IdleSink{named: true, idleName: true, idle: true}
	a := &Agent{Runner: Native{Stdout: sink, Stderr: io.Discard}}
	if idle, named := a.capturedIdle("run-1"); !idle || !named {
		t.Errorf("capturedIdle over an IdleSource sink = (%v,%v), want (true,true)", idle, named)
	}
	bare := &Agent{Runner: Native{Stdout: io.Discard, Stderr: io.Discard}}
	if idle, named := bare.capturedIdle("run-1"); idle || named {
		t.Errorf("capturedIdle over a capture-less runner = (%v,%v), want (false,false)", idle, named)
	}
}

// SPEC-058 AC1 Q4/Q5/Q6: the idle leg is additive to the boundary gate — the
// existing checks keep their order verbatim, the idle snapshot opens the gate
// with NO stamp (the write payload stays {"delivered": true}), and an unnamed
// host keeps today's fail-open path byte-for-byte.
func TestSteerBoundaryOpenIdleLegIsAdditive(t *testing.T) {
	const queued = "2026-12-18T10:00:05Z"
	cases := []struct {
		name string
		sink cdt874IdleSink
		idle bool
		want string
		open bool
	}{
		{"unnamed host fails open, idle or not",
			cdt874IdleSink{named: false}, false, "", true},
		{"named host, no boundary, no idle: closed (pre-fix idle shape)",
			cdt874IdleSink{named: true}, false, "", false},
		{"named host, no boundary, idle snapshot: open with no stamp (Q6)",
			cdt874IdleSink{named: true, idleName: true, idle: true}, true, "", true},
		{"tool boundary at/after the queue stamp wins over idle",
			cdt874IdleSink{named: true, toolTS: "2026-12-18T10:00:06Z", idleName: true, idle: true},
			true, "2026-12-18T10:00:06Z", true},
		{"turn end at/after the queue stamp wins over idle",
			cdt874IdleSink{named: true, turnTS: "2026-12-18T10:00:07Z"},
			true, "2026-12-18T10:00:07Z", true},
		{"stale stamps and no idle stay closed",
			cdt874IdleSink{named: true, toolTS: "2026-12-18T10:00:01Z",
				turnTS: "2026-12-18T10:00:02Z"},
			false, "", false},
		{"(false,false) idle — the unnamed-host shape — keeps today's path",
			cdt874IdleSink{named: true}, false, "", false},
	}
	for _, tc := range cases {
		sink := tc.sink
		a := &Agent{Runner: Native{Stdout: &sink, Stderr: io.Discard}}
		stamp, open := a.steerBoundaryOpen("run-1", queued, tc.idle)
		if stamp != tc.want || open != tc.open {
			t.Errorf("%s: steerBoundaryOpen = (%q,%v), want (%q,%v)",
				tc.name, stamp, open, tc.want, tc.open)
		}
	}
}
