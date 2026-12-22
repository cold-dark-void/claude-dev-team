package shim

import (
	"sync"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
)

// idleLineCap bounds the partial stdout line the idle reading retains between
// chunks: a line past the bound drops its excess bytes until the newline, so
// the reading's memory stays bounded whatever the runner streams.
const idleLineCap = 64 << 10

// idleReading is the shim's sticky idle reading of the runner's session
// (SPEC-058 AC1/AC2): the shim decodes the same boundary frames the capture
// reads — a turn-end frame arms idle, a tool frame clears it, and a successful
// stdin write clears it (the session has work in flight) — so the reading
// survives a chiefd restart inside the shim's own process. It is a leaf mutex:
// feed, clear, and snapshot never hold a stream lock.
type idleReading struct {
	mu    sync.Mutex
	line  []byte
	idle  bool
	known bool
	// epoch counts the boundary frames applied to the reading. A stdin write
	// takes it before the write and clears only while it stands unchanged, so
	// the write's clear is ordered before any frame the runner prints in
	// response to those bytes (SPEC-060 CDT-891 AC2).
	epoch int64
}

// feed decodes one stdout chunk: bytes accumulate into the current line, and a
// complete line arms or clears the reading on the boundary frame's decode.
func (r *idleReading) feed(p []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			r.apply(r.line)
			r.line = r.line[:0]
			continue
		}
		if len(r.line) < idleLineCap {
			r.line = append(r.line, b)
		}
	}
}

// apply reads one complete line: a turn-end frame arms the reading, a tool
// frame clears it (an open tool call, the subagent wait, is never idle). A
// line that names neither boundary moves nothing. The caller holds r.mu.
func (r *idleReading) apply(line []byte) {
	if len(line) == 0 {
		return
	}
	s := string(line)
	if acpwire.TurnEndFrame(s) {
		r.idle, r.known, r.epoch = true, true, r.epoch+1
	}
	if acpwire.ToolBoundaryFrame(s) {
		r.idle, r.known, r.epoch = false, true, r.epoch+1
	}
}

// clear ends the idle reading on a successful stdin write (SPEC-058 AC1): the
// session is being worked. A write never makes an unknown reading known — the
// first decoded boundary frame is what names the session's state.
func (r *idleReading) clear() {
	r.mu.Lock()
	r.idle = false
	r.mu.Unlock()
}

// mark takes the reading's epoch — the count of decoded boundary frames — for a
// write that is about to deliver bytes to the runner's stdin.
func (r *idleReading) mark() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch
}

// clearAfter ends the idle reading for a successful stdin write that marked
// epoch, and only while no boundary frame has decoded since (SPEC-060 CDT-891
// AC2): a frame decoded inside that window is the runner's answer to the write,
// so the write's clear is ordered ahead of it and must not wipe it.
func (r *idleReading) clearAfter(epoch int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.epoch != epoch {
		return
	}
	r.idle = false
}

// snapshot answers the current reading, nil while no boundary frame has been
// decoded (the pre-C3 shim shape: absent key, nil pointer).
func (r *idleReading) snapshot() *bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.known {
		return nil
	}
	v := r.idle
	return &v
}
