package hostadapter

import (
	"context"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
)

// Capture satisfies the idle seam shape the CDT-874-C2 gate reads through
// Native.CapturedIdle (SPEC-058 AC1 Q2).
var _ agent.IdleSource = (*Capture)(nil)

// SPEC-058 AC1 (CDT-874-C2 Q1): the queue-time Steer must not clear the idle
// reading. The pre-fix code registered the frame's request id at queue time
// (Capture.NoteRequestID clears the reading because a written frame ends the
// idle window), so the next supervision tick's gate snapshot read a busy
// session and a correction queued to an idle session stayed queued forever —
// the id is registered on the write path instead (noteFrameID →
// Native.CaptureRequestID → Capture.NoteRequestID, before proc.Steer).
func TestAdapterSteerOnAnIdleLiveRunLeavesTheIdleReadingTrue(t *testing.T) {
	captureLogTo(t)
	cap := NewCapture(HostGrok)
	writeLines(t, cap, cdt874TurnEndFrame())
	if idle, named := cap.Idle(); !idle || !named {
		t.Fatalf("idle before the queue = (%v,%v), want (true,true)", idle, named)
	}

	f := &fakeAgent{}
	a := newFakeAdapter(f)
	a.runs = map[string]*runRecord{"run-1": {Host: HostGrok, Cap: cap}}

	if err := a.Steer(context.Background(), nil,
		SteerRequest{RunID: "run-1", Host: HostGrok, SessionID: "sess-1",
			Message: "STEER-QUEUE-874 deliver on the idle reading"}); err != nil {
		t.Fatalf("steer: %v", err)
	}
	if idle, named := cap.Idle(); !idle || !named {
		t.Errorf("idle after the queue Steer = (%v,%v), want (true,true): "+
			"the queue call cleared the reading (SPEC-058 AC1 Q1)", idle, named)
	}
	if len(f.frames) != 1 {
		t.Fatalf("frames handed to the agent = %d, want 1", len(f.frames))
	}
	// The minting is unchanged (Q9): the frame still rides above the
	// handshake ids 0/1/2.
	if id := agent.FrameRequestID(f.frames[0]); id <= 2 {
		t.Errorf("steer frame request id = %d, want above the handshake ids (Q9)", id)
	}
}
