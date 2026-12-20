package hostadapter

import (
	"sync"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
)

// cdt874TurnEndFrame is Grok's turn-end frame on the extension channel
// (`_x.ai/session/update` carrying `turn_completed`, SPEC-044 CDT-812 AC1c) —
// the frame the idle reading keys on.
func cdt874TurnEndFrame() string {
	return `{"jsonrpc":"2.0","method":"` + acpwire.TurnEndChannel + `",` +
		`"params":{"update":{"sessionUpdate":"` + acpwire.TurnEndUpdate + `"}}}`
}

// SPEC-058 AC1 (CDT-874-C1 Q1/Q4/Q6): the idle reading is the conservative
// last-event reading — the turn-end frame arms it, a decoded tool frame clears
// it (an open tool call, the subagent wait, is never idle), a request id this
// client wrote clears it, and a later turn-end frame re-arms it.
func TestCdt874IdleReadingFollowsTheDecodedFrames(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	if idle, named := cap.Idle(); idle || !named {
		t.Fatalf("idle before any frame = (%v,%v), want (false,true)", idle, named)
	}

	// The turn ended and nothing is open: idle.
	writeLines(t, cap, cdt874TurnEndFrame())
	if idle, named := cap.Idle(); !idle || !named {
		t.Errorf("idle after the turn-end frame = (%v,%v), want (true,true)", idle, named)
	}

	// A prompt written for this session ends the idle reading: the session is
	// being worked, and the reading is not a latch (AC4).
	cap.NoteRequestID(3)
	if idle, named := cap.Idle(); idle || !named {
		t.Errorf("idle after a request id was written = (%v,%v), want (false,true)", idle, named)
	}

	// The session takes a tool: an open tool call is never idle — the subagent
	// wait stays on the boundary gate (Q6).
	writeLines(t, cap, toolUpdateFrameLine("tool_call"))
	if idle, named := cap.Idle(); idle || !named {
		t.Errorf("idle with an open tool call = (%v,%v), want (false,true)", idle, named)
	}
	writeLines(t, cap, toolUpdateFrameLine("tool_call_update"))
	if idle, _ := cap.Idle(); idle {
		t.Error("idle reads true while the tool stream is still landing")
	}

	// The turn ends again: the reading re-arms on the newest event.
	writeLines(t, cap, cdt874TurnEndFrame())
	if idle, named := cap.Idle(); !idle || !named {
		t.Errorf("idle after the later turn-end frame = (%v,%v), want (true,true)", idle, named)
	}
}

// SPEC-058 AC2 (CDT-874-C1 Q3/Q4): NoteIdle seeds the reading across a reattach,
// before any frame has decoded, and the replayed stream keeps precedence — a
// decoded tool frame clears the seed. The seed is cleared by NoteRequestID and
// by a later NoteIdle.
func TestCdt874NoteIdleSeedsTheIdleReadingOnANamedHost(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)

	cap.NoteIdle(true)
	if idle, named := cap.Idle(); !idle || !named {
		t.Errorf("idle after the seed = (%v,%v), want (true,true)", idle, named)
	}
	cap.NoteIdle(false)
	if idle, named := cap.Idle(); idle || !named {
		t.Errorf("idle after the false seed = (%v,%v), want (false,true)", idle, named)
	}

	// The seed survives a frame that names neither boundary: text streams.
	cap.NoteIdle(true)
	writeLines(t, cap, acpChunkFrame("still idle here"))
	if idle, named := cap.Idle(); !idle || !named {
		t.Errorf("idle after a text frame on a seed = (%v,%v), want (true,true)", idle, named)
	}

	// The replayed stream wins: the tool frame it decodes clears the seed.
	writeLines(t, cap, toolUpdateFrameLine("tool_call"))
	if idle, named := cap.Idle(); idle || !named {
		t.Errorf("idle after a decoded tool frame on a seed = (%v,%v), want (false,true)", idle, named)
	}

	// A prompt written for the run clears the seed.
	cap.NoteIdle(true)
	cap.NoteRequestID(4)
	if idle, named := cap.Idle(); idle || !named {
		t.Errorf("idle after a request id on a seed = (%v,%v), want (false,true)", idle, named)
	}
}

// SPEC-058 AC1 (CDT-874-C1 Q5): a host whose spec names no turn-end decoder or
// no tool-boundary decoder names no idle reading at all — the reading stays
// (false,false) through every frame and every seed, the same fail shape
// ToolBoundary reports on those transports.
//
// SPEC-044 ### CDT-882 AC1/AC3 moved Claude Code and omp out of this set: the
// halt probes recorded both frames on each route (`result` + `tool_use` on
// stream-json, `prompt_result` + `tool_execution_start` on RPC), so the reading
// is named there too (TestCdt882IdleIsNamedOnTheProbedTransports). mini-swe —
// the documentation-only host — and any host outside the closed set keep the
// shape this test pins.
func TestCdt874IdleIsSilentForAHostThatNamesNoFrames(t *testing.T) {
	captureLogTo(t)
	for _, host := range []Host{HostMiniSwe, Host("stranger")} {
		cap := NewCapture(host)
		cap.NoteIdle(true)
		writeLines(t, cap, cdt874TurnEndFrame(), toolUpdateFrameLine("tool_call"), "plain text")
		cap.NoteRequestID(2)
		cap.NoteIdle(true)
		if idle, named := cap.Idle(); idle || named {
			t.Errorf("%s: idle = (%v,%v), want (false,false)", host, idle, named)
		}
	}
}

// SPEC-058 AC1 (CDT-874-C1 Q3): the idle reading is the idle reading alone.
// Neither the seed nor the read fabricates a stamp — TurnEnded, TurnEndTS, and
// ToolBoundary stay frame-derived.
func TestCdt874IdleReadingAltersNoFrameStamp(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)

	cap.NoteIdle(true)
	if cap.TurnEnded() {
		t.Error("the idle seed reports an ended turn the stream never named")
	}
	if got := cap.TurnEndTS(); got != "" {
		t.Errorf("the idle seed stamped the turn end %q, want \"\"", got)
	}
	if ts, named := cap.ToolBoundary(); ts != "" || !named {
		t.Errorf("the idle seed set the tool boundary = (%q,%v), want (\"\",true)", ts, named)
	}

	writeLines(t, cap, toolUpdateFrameLine("tool_call"), cdt874TurnEndFrame())
	endTS := cap.TurnEndTS()
	toolTS, _ := cap.ToolBoundary()
	if endTS == "" || toolTS == "" {
		t.Fatalf("the frames named no readings: turnEnd=%q tool=%q", endTS, toolTS)
	}
	for i := 0; i < 3; i++ {
		cap.Idle()
		cap.NoteIdle(false)
	}
	if !cap.TurnEnded() {
		t.Error("reading Idle cleared the ended-turn reading")
	}
	if got := cap.TurnEndTS(); got != endTS {
		t.Errorf("turn-end stamp moved from %q to %q", endTS, got)
	}
	if got, _ := cap.ToolBoundary(); got != toolTS {
		t.Errorf("tool-boundary stamp moved from %q to %q", toolTS, got)
	}
}

// SPEC-058 AC1 (CDT-874-C1 Q6): every idle read and write happens under the
// capture's mutex — this is the -race proof, the same discipline the tool and
// turn-end stamps keep.
func TestCdt874IdleReadingIsRaceSafe(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	const rounds = 300
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			// writeLinesErr, not writeLines: t.Fatal is not allowed here.
			if err := writeLinesErr(cap, cdt874TurnEndFrame(), toolUpdateFrameLine("tool_call")); err != nil {
				t.Errorf("write the capture: %v", err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			cap.NoteIdle(i%2 == 0)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			cap.NoteRequestID(3 + i%4)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			cap.Idle()
			_ = cap.TurnEndTS()
			_, _ = cap.ToolBoundary()
		}
	}()
	wg.Wait()
}
