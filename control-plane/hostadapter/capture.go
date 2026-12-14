package hostadapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// Capture records the session id of one runner session from its output
// stream (AC2: the session id is captured at start, from the matrix AC-4
// session-id source of the host). It is an io.Writer the node agent's
// runner output drains into; the bytes pass through untouched, so the
// capture never alters what the run's output surfaces carry.
type Capture struct {
	host Host

	// idSource is the session-id source of the route this spawn rides, when
	// that is not the host's start source (SPEC-044 CDT-760 AC2: the Grok ACP
	// load transport answers with result._meta.sessionId, the frame the load
	// route reads). nil reads the host spec's source.
	idSource func(line string) string

	// sessionFrame is the session frame of the route this spawn rides: the
	// frame its handshake sent and the request id it carried (SPEC-044
	// CDT-807 AC1). The capture reads that frame's answer — and its refusal —
	// by that id, so a refused `session/load` is named as the load frame's
	// refusal, never as a `session/new` one.
	sessionFrame acpSessionFrame

	mu   sync.Mutex
	buf  []byte
	line []byte
	id   string
	// handshakeErr is the message of the JSON-RPC error the route's session
	// response carried (SPEC-044 CDT-679 AC3, CDT-807 AC1: the frame is the
	// one this spawn sent — session/new on a start, session/load on a resume).
	// It is read only while no session id has landed: once the session is
	// open, a response with the same id is a prompt answer, not a failed
	// handshake.
	handshakeErr string
	// lastOut is the moment the stream last landed (SPEC-044 CDT-671 AC2): the
	// progress reading, stamped from the bytes, never parsed out of them.
	lastOut time.Time
	// pending holds the decoded session text that has not reached a line end
	// yet, and lines the completed lines behind it (CDT-690 AC2). The host
	// streams its reply in token-sized chunks, so a line exists only once the
	// chunks that spell it have arrived — this is where they are joined.
	pending []byte
	lines   []string
	// turnEnd is the session's ended turn (SPEC-044 CDT-812 AC1c): true once
	// the stream named the host's turn-end frame. A host whose spec names no
	// turn-end source never sets it — the reading reports none, never a guess.
	turnEnd bool
	// turnEndTS is the moment of the LAST ended-turn frame the capture decoded
	// (SPEC-044 CDT-826 AC2). The shipped close leg reads it to prove the ended
	// turn belongs to the current turn: a later frame moves the reading, so the
	// stamp is never the sticky latch that closed CDT-816 mid-release.
	turnEndTS time.Time
}

// The tail the capture retains (CDT-690 AC2): the completed session-text lines
// the node agent scans for the workflow's banner, and the one unfinished line
// that can still grow. The bound is what keeps a long session's output from
// accumulating in the agent's memory — the scan reads the tail, never a transcript.
const (
	sessionTailLines = 128
	sessionTailBytes = 64 << 10
)

// NewCapture returns the capture of one host session. Its transport is the
// host's start transport, so it reads the start's session frame.
func NewCapture(h Host) *Capture {
	return &Capture{host: h, sessionFrame: acpNewSessionFrame}
}

// NewCaptureRoute returns the capture of one spawn that rides a route whose
// transport answers a different frame than the host's start route does
// (SPEC-044 CDT-760 AC2). A nil source is the host's start source, so a route
// that names none captures exactly like a start. frame is the session frame
// the route sent, and the id its answer carries (SPEC-044 CDT-807 AC1); the
// zero frame is the start's `session/new`.
func NewCaptureRoute(h Host, idSource func(line string) string, frame acpSessionFrame) *Capture {
	if frame.method == "" {
		frame = acpNewSessionFrame
	}
	return &Capture{host: h, idSource: idSource, sessionFrame: frame}
}

// Write scans the stream line by line and records the first session id the
// host's matrix AC-4 source names, the refusal of the session frame its route
// sent when the transport is the client's, and the session's visible text
// (AC2: captured at start).
// Later ids never overwrite an earlier one: the id captured at start is the id
// every resume rides.
func (c *Capture) Write(p []byte) (int, error) {
	c.stamp(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			c.consumeLine()
			continue
		}
		c.line = append(c.line, b)
	}
	return len(p), nil
}

// stamp records the moment the stream last landed. It is a fact about the
// bytes, not a reading of the host, so an unknown host stamps as well: the
// progress time answers "the capture saw the stream then", nothing more
// (SPEC-044 CDT-671 AC2).
func (c *Capture) stamp(p []byte) {
	if len(p) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastOut = time.Now().UTC()
}

// LastOutputTS returns the time the capture last saw the host's stream, in the
// journal's timestamp shape, and "" when it has seen nothing at all. It
// satisfies the agent package's ProgressSource seam, which is how the node
// agent carries the progress time without parsing host output (SPEC-044
// CDT-671 AC2).
func (c *Capture) LastOutputTS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastOut.IsZero() {
		return ""
	}
	return journal.FormatTS(c.lastOut)
}

// consumeLine parses one complete output line for the session id, for the error
// the route's session response carries on a host whose transport the client
// opens (SPEC-044 CDT-679, CDT-807 AC1), and for the session's visible text.
func (c *Capture) consumeLine() {
	if len(c.line) > 0 {
		c.readFrame(string(c.line))
	}
	c.line = c.line[:0]
}

// readFrame applies every reading of one output line.
func (c *Capture) readFrame(line string) {
	sp, known := specs[c.host]
	if known {
		src := c.idSource
		if src == nil {
			src = sp.SessionIDFromLine
		}
		if c.id == "" && src != nil {
			if id := src(line); id != "" {
				c.id = id
			} else if sp.HandshakeFrames != nil && c.handshakeErr == "" {
				c.handshakeErr = acpSessionFrameError(line, c.sessionFrame.id)
			}
		}
		if sp.TurnEndFromLine != nil && sp.TurnEndFromLine(line) {
			c.turnEnd = true
			c.turnEndTS = time.Now().UTC()
		}
		if sp.SessionTextFromLine != nil {
			c.appendText(sp.SessionTextFromLine(line))
			return
		}
	}
	// A host whose spec names no text decoder — mini-swe, the
	// documentation-only host, and any host outside the closed host set —
	// streams plain text: the line is the session's text, as the bytes say.
	c.appendText(line + "\n")
}

// appendText accumulates decoded session text and keeps the lines it completes,
// oldest dropped first past sessionTailLines. A line is trimmed as it lands, so
// a reader compares a line, never a chunk. The unfinished tail is capped at
// sessionTailBytes: text that never reaches a line end cannot grow the retained
// session text without bound.
func (c *Capture) appendText(s string) {
	if s == "" {
		return
	}
	c.pending = append(c.pending, s...)
	for {
		i := bytes.IndexByte(c.pending, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSpace(string(c.pending[:i]))
		c.pending = append(c.pending[:0], c.pending[i+1:]...)
		if line == "" {
			continue
		}
		c.lines = append(c.lines, line)
		if n := len(c.lines); n > sessionTailLines {
			c.lines = append(c.lines[:0], c.lines[n-sessionTailLines:]...)
		}
	}
	if n := len(c.pending); n > sessionTailBytes {
		c.pending = append(c.pending[:0], c.pending[n-sessionTailBytes:]...)
	}
}

// SessionTail returns the session's completed text lines, oldest first, each
// trimmed as it landed, capped at sessionTailLines. It satisfies the agent
// package's BannerSource seam, which is how the node agent reads the workflow's
// own end signal without parsing host output (CDT-690 AC2). The copy keeps the
// capture's buffer private.
func (c *Capture) SessionTail() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.lines) == 0 {
		return nil
	}
	return append([]string(nil), c.lines...)
}

// acpSessionFrameError reads the message of a JSON-RPC error response to the
// client's session request — the frame the route sent, `session/new` on the
// start (probe P-GK-ACP-1 fixes its id) or `session/load` on the resume
// (probe P-GK-ACP-4) — and "" for every other frame. The id is the route's
// own, so the refusal the capture reports is the refusal of the frame this
// spawn sent (SPEC-044 CDT-807 AC1). A response that answers with a result is
// not an error; a notification carries no id.
func acpSessionFrameError(line string, requestID int) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return ""
	}
	var frame struct {
		ID    *int `json:"id"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return ""
	}
	if frame.ID == nil || *frame.ID != requestID || frame.Error == nil {
		return ""
	}
	if frame.Error.Message == "" {
		return fmt.Sprintf("code %d", frame.Error.Code)
	}
	return fmt.Sprintf("code %d: %s", frame.Error.Code, frame.Error.Message)
}

// SessionID returns the captured session id, empty before the host named
// one.
func (c *Capture) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id
}

// TurnEnded reports whether the stream named the host's turn-end frame
// (SPEC-044 CDT-812 AC1c): the session's turn has ended once. A host whose
// spec names no turn-end source, and a stream that never carried the frame,
// answer false — the reading reports no ended turn, never a guess. It
// satisfies the agent package's TurnEndSource seam, the same per-run capture
// the session id, the progress time, and the banner tail ride.
func (c *Capture) TurnEnded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turnEnd
}

// TurnEndTS returns the journal stamp of the LAST ended-turn frame the capture
// decoded (SPEC-044 CDT-826 AC2), and "" when the stream has named none. Each
// ended-turn frame restamps the reading, so the shipped close leg reads the
// current turn's end — the reading is not the sticky latch that closed CDT-816
// mid-release. It satisfies the agent package's TurnEndTSSource seam.
func (c *Capture) TurnEndTS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turnEndTS.IsZero() {
		return ""
	}
	return journal.FormatTS(c.turnEndTS)
}

// HandshakeError reports why the host refused to open the session: the
// message of the JSON-RPC error on the response to the session frame this
// route sent, empty while the handshake can still land (SPEC-044 CDT-679 AC3).
// It satisfies the agent package's HandshakeSource seam, which is how the node
// agent learns of the refusal without parsing host output.
func (c *Capture) HandshakeError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.handshakeErr
}

// HandshakeSessionFrame names the session frame this capture's route sent —
// "session/new" on the start transport, "session/load" on the resume's load
// transport (SPEC-044 CDT-807 AC1). It satisfies the agent package's
// HandshakeFrameSource seam, which is how the node agent names the frame a
// refusal belongs to in the handshake halt, without parsing host output.
func (c *Capture) HandshakeSessionFrame() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionFrame.method
}
