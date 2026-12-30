package hostadapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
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
	// toolTS is the moment of the LAST tool-boundary frame the capture decoded
	// (SPEC-044 CDT-828 AC1): the mid-turn boundary a queued correction rides.
	// A host whose spec names no tool-boundary source never stamps it — the
	// reading reports no boundary, never a guess.
	toolTS time.Time
	// idle is the session's current idle reading (SPEC-058 AC1): true when the
	// newest event this capture decoded is its turn-end frame — the turn ended
	// and no tool call is open — and nothing has cleared the reading since. A
	// decoded tool frame clears it (an open tool call, the subagent wait, is
	// never idle), a later decoded turn-end re-arms it, and a request id this
	// client wrote clears it because the session is being worked. It is also
	// the reading a reattached capture is seeded with (AC2: the state survives
	// takeover), so it is a reading, never a sticky latch.
	idle bool
	// completedTurnIdle is the completed-turn half of the idle reading. Client
	// request-id writes clear idle but not this reading; a decoded tool boundary
	// or a new turn-begin clears it.
	completedTurnIdle bool
	// idleSeed is the idle reading a caller proved on a session outside this
	// capture (SPEC-044 ### CDT-860 AC3): the resume of a session the host
	// stopped mid-turn starts no turn, so this capture decodes no frame that
	// names the reading, and the frames it writes are the very frames that
	// session never answers. The seed survives a request id this client wrote —
	// that rule is what left S118's corrections unwritten — and the first frame
	// the session itself streams replaces it.
	idleSeed bool
	// toolStopPending marks a tool boundary this client has not stopped
	// (SPEC-044 ### CDT-854 AC2): the boundary the halted run's stop leg reads,
	// cleared when the stop frame is written. It is what keeps the leg at one
	// frame per tool call instead of one per tick.
	toolStopPending bool
	// answered stamps the response that answered one request id this client
	// wrote (SPEC-044 CDT-828 AC2): the host's answer to a `session/prompt`
	// frame is the witness that the session consumed that frame, so the steer
	// leg journals a correction as injected on this stamp and never on the
	// write. A JSON-RPC error answer records its host message beside the stamp
	// so the pair closes failed with that cause (SPEC-057 CDT-855-C1 AC3).
	// nil is a capture that has read no answer.
	answered map[int]steerAnswer
	// armed names the request ids whose answer the writer is watching
	// (SPEC-044 CDT-828 AC2): the steer leg arms a frame's id as it writes the
	// frame, and only an answer that lands after the arm is a witness. Request
	// ids are reused on this transport — the session frame of the route answers
	// under id 1, and so can a prompt — so an un-armed id records nothing.
	armed map[int]bool

	// knownIDs are the request ids of the frames this client sent: the session
	// frame of the route it rides, the in-flight id the run's shim reported
	// across a chiefd restart, and every steer frame id written since
	// (SPEC-044 CDT-829 AC2). A response that answers an id outside the set is
	// ignored with one log line — never a crash and never a dropped turn end,
	// because the ended-turn reading keys on the frame's shape, not on this set.
	knownIDs map[int]bool
	// notedIDs dedups the unknown-id log line: one line per id, not per frame.
	notedIDs map[int]bool
	// inflight is the newest in-flight request id the capture was handed across
	// a chiefd restart (SPEC-044 CDT-829 AC2). It is the reading a reattached
	// client answers: the turn the previous client left open.
	inflight int
	// permOpen is the "this client has one unanswered permission ask" flag
	// (SPEC-044 ### CDT-854 AC2). It is the sentinel — never the id: id 0 is a
	// legal JSON-RPC id (this client sends `initialize` as id 0, launch.go's
	// acpInitializeRequestID), so an ask answered with id 0 must refuse.
	permOpen bool
	// permID is the request id of that ask, valid only while permOpen is true:
	// the newest open ask is the one the halted run's stop leg answers, and the
	// refusal clears the flag.
	permID int
	// permTool is the tool the open permission request names, the human-readable
	// title the host printed with its ask. "" alongside permOpen false is the
	// no-request state.
	permTool string
	// askOpen is the "this client has one unanswered question ask" flag
	// (SPEC-059 ### CDT-883 AC1). It is the sentinel — never the id: the agent's
	// ask request ids start at 0 (probe P-GK-ASK-2 answered its ask with id 0),
	// the id this client sends its `initialize` with, so an ask with id 0 must
	// park.
	askOpen bool
	// ask is the open question, valid only while askOpen is true: the request id
	// the answer must echo, the tool call and session it binds, and the questions
	// to put to the operator.
	ask acpwire.AskRequest
	// mcpInitTS is the moment the capture decoded the frame naming the session's
	// MCP init completed (SPEC-044 ### CDT-884 AC2, probe P-GK-PREMISE): the
	// reading the premise's first prompt waits for. The zero time is "not yet".
	mcpInitTS time.Time
	// turnBeginTS is the moment of the LAST turn-begin witness the capture
	// decoded (SPEC-044 ### CDT-884 AC1): the frame that proves a model turn is
	// running, the reading `agent.premise` closes `delivered: true` on. Like
	// turnEndTS it is a stamp of the newest frame, never a sticky latch.
	turnBeginTS time.Time
	// steerWitness is the delivery witness of one armed steer frame (SPEC-057
	// ### CDT-888 AC1): the moment of the FIRST live frame that named the
	// session taking the correction — its echoed user message carrying the
	// correction's tag or text, or a model turn that began after the frame's
	// write. The first witness wins; the watch ends with the pair, so a late
	// frame after the close changes nothing.
	steerWitness map[int]time.Time
	// steerPairs is the open delivery watch of each armed request id: the
	// frame's signature, the echo THIS pair has accumulated since its own arm,
	// and the stamp of the frame's write. The echo is per pair on purpose — a
	// rolling buffer that survives an arm lets an echo from before the arm
	// witness a frame written later.
	steerPairs map[int]*steerPair
}

// steerPair is the capture's open delivery watch on one armed steer frame
// (SPEC-057 ### CDT-888 AC1). It travels with the arm and ends with the watch,
// the way the armed id does.
type steerPair struct {
	// tag is the frame's `[correction_seq=<seq>]` marker, "" when the frame
	// carries none.
	tag string
	// text is the correction's message text: the frame's text before the appended
	// tag trailer, trimmed. Empty text witnesses nothing.
	text string
	// echo is the live user-message text this pair has accumulated since the arm,
	// oldest dropped past steerEchoBytes. A session streams an echoed prompt as
	// chunks, so the tag can land split across them.
	echo []byte
	// writtenAt is the moment the writer's steer call returned nil for this
	// frame; the zero time is "the write has not completed". A turn-begin that
	// lands between the arm and the write names a turn the write did not cause.
	writtenAt time.Time
}

// captureLog is where a capture names a response it cannot match: chiefd's
// stdout, which journald captures — the same sink the takeover report uses.
var captureLog io.Writer = os.Stdout

// The tail the capture retains (CDT-690 AC2): the completed session-text lines
// the node agent scans for the workflow's banner, and the one unfinished line
// that can still grow. The bound is what keeps a long session's output from
// accumulating in the agent's memory — the scan reads the tail, never a transcript.
const (
	sessionTailLines = 128
	sessionTailBytes = 64 << 10
	// steerEchoBytes bounds the live user-message text one open pair keeps for
	// the delivery-witness match (SPEC-057 ### CDT-888 AC1(a)): an echoed prompt
	// is one message, so text older than the bound can name no frame the writer
	// armed.
	steerEchoBytes = 64 << 10
)

// NewCapture returns the capture of one host session. Its transport is the
// host's start transport, so it reads the start's session frame.
func NewCapture(h Host) *Capture {
	return newCapture(h, nil, acpNewSessionFrame)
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
	return newCapture(h, idSource, frame)
}

// newCapture is the one constructor: the route's session frame is the first id
// this client knows an answer to.
func newCapture(h Host, idSource func(line string) string, frame acpSessionFrame) *Capture {
	return &Capture{host: h, idSource: idSource, sessionFrame: frame,
		knownIDs: map[int]bool{frame.id: true}, notedIDs: map[int]bool{}}
}

// NoteInflight records the in-flight request id a run's shim reported across a
// chiefd restart (SPEC-044 CDT-829 AC2): the response that ends the turn
// belongs to the frame the previous client wrote, so this capture matches it.
func (c *Capture) NoteInflight(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.knownIDs == nil {
		c.knownIDs = map[int]bool{}
	}
	if id > 0 {
		c.knownIDs[id] = true
		c.inflight = id
	}
}

// InflightRequestID is the newest in-flight request id this capture was handed
// across a chiefd restart (SPEC-044 CDT-829 AC2), 0 when none was named.
func (c *Capture) InflightRequestID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inflight
}

// NoteRequestID records one request id this client wrote (SPEC-044 CDT-829
// AC2): the frame's own id is how the capture matches the response that answers
// it, so the response of a frame the agent wrote — the handshake, the first
// turn, a correction — is never read as a stranger's.
func (c *Capture) NoteRequestID(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.knownIDs == nil {
		c.knownIDs = map[int]bool{}
	}
	c.knownIDs[id] = true
	// A frame this client wrote — the handshake, the first turn, a correction —
	// ends the idle reading: the session has work in flight (SPEC-058 AC1 Q4).
	// The seed a caller proved on the session this capture re-spawned is the
	// exception: that session answers no frame at all, and its own turn-end
	// frame is what replaces the seed (SPEC-044 ### CDT-860 AC3).
	if !c.idleSeed {
		c.idle = false
	}
}

// noteUnknownResponse names a response frame whose id this client never sent:
// one log line per id, and the frame is ignored (SPEC-044 CDT-829 AC2). The
// ended-turn reading above keys on the frame's shape, so an unmatched id never
// drops a turn end, and nothing here can fail a parse far enough to crash the
// chief.
func (c *Capture) noteUnknownResponse(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return
	}
	var frame struct {
		Method string          `json:"method"`
		ID     *int            `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return
	}
	if frame.Method != "" || frame.ID == nil ||
		(len(frame.Result) == 0 && len(frame.Error) == 0) {
		return
	}
	id := *frame.ID
	if c.knownIDs[id] {
		return
	}
	if c.notedIDs == nil {
		c.notedIDs = map[int]bool{}
	}
	if c.notedIDs[id] {
		return
	}
	c.notedIDs[id] = true
	if captureLog != nil {
		fmt.Fprintf(captureLog,
			"hostadapter: the %s host answered request id %d, which this client never "+
				"sent: the response is ignored (SPEC-044 CDT-829 AC2)\n", c.host, id)
	}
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
	c.noteUnknownResponse(line)
	c.noteResponseAnswer(line)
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
			// The conservative last-event rule (SPEC-058 AC1): the session is
			// idle when the newest event it decoded is this turn end, so the
			// reading is the turn-end stamp against the last tool boundary.
			c.idle = !c.turnEndTS.Before(c.toolTS)
			c.completedTurnIdle = c.idle && acpwire.CompletedTurnFrame(line)
			// The session has now spoken: its own frame is the reading.
			c.idleSeed = false
		}
		// The tool boundary is also the halted run's stop point: the frame lands
		// at the call the client has not stopped yet (SPEC-044 ### CDT-854 AC2).
		if sp.ToolBoundaryFromLine != nil && sp.ToolBoundaryFromLine(line) {
			c.toolTS = time.Now().UTC()
			c.toolStopPending = true
			// An open tool call is not an idle session (SPEC-058 Q6): the
			// boundary stamp moves past the turn end and clears the reading,
			// and the session has spoken, so a seed is gone with it.
			c.idle = false
			c.completedTurnIdle = false
			c.idleSeed = false
		}
		// The tool-call permission request the host asks its client (SPEC-044
		// ### CDT-854 AC2): the newest open ask is the one the halted run's
		// stop leg answers. An ask the client already refused is not re-opened
		// by the same id.
		if sp.PermissionRequestFromLine != nil {
			if id, tool, ok := sp.PermissionRequestFromLine(line); ok &&
				(!c.permOpen || id >= c.permID) {
				c.permOpen, c.permID, c.permTool = true, id, tool
				c.completedTurnIdle = false
			}
		}
		// The question ask the host asks its client (SPEC-059 ### CDT-883 AC1):
		// the newest open ask is the one the run parks on, and the same
		// ask-answered flag keeps the transport's turn-cancel leg shut while it
		// stands. An ask the client answered is not re-opened by the same id.
		if sp.AskRequestFromLine != nil {
			if ask, ok := sp.AskRequestFromLine(line); ok &&
				(!c.askOpen || ask.RequestID >= c.ask.RequestID) {
				c.askOpen, c.ask = true, ask
				c.completedTurnIdle = false
			}
		}
		// The host's witness that it took the answer to the open ask: the pair
		// closes on this stamp and never on the write (SPEC-044 CDT-828 AC2's
		// rule, reused). An un-armed id records nothing, and the ask closes only
		// when the resolution names its own tool call.
		if sp.AskResolvedFromLine != nil && c.askOpen {
			if toolCallID, ok := sp.AskResolvedFromLine(line); ok &&
				toolCallID == c.ask.ToolCallID && c.armed[c.ask.RequestID] {
				c.recordAnswer(c.ask.RequestID, "")
				c.askOpen, c.ask = false, acpwire.AskRequest{}
			}
		}
		// The MCP-init completion frame (SPEC-044 ### CDT-884 AC2): the first
		// premise prompt rides the tick this stamp lands on. One stamp per session:
		// a re-init stream changes nothing the premise waits for.
		if sp.MCPInitFromLine != nil && sp.MCPInitFromLine(line) && c.mcpInitTS.IsZero() {
			c.mcpInitTS = time.Now().UTC()
		}
		// A new active turn closes the previous idle reading without becoming a
		// premise-delivery witness on hosts that name no witness pair.
		if sp.TurnActiveFromLine != nil && sp.TurnActiveFromLine(line) {
			c.idle = false
			c.completedTurnIdle = false
			c.idleSeed = false
		}
		// The turn-begin witness (SPEC-044 ### CDT-884 AC1): the newest witness
		// frame's stamp is the reading, so a turn begun after a re-spawn moves it.
		if sp.TurnBeginFromLine != nil && sp.TurnBeginFromLine(line) {
			c.turnBeginTS = time.Now().UTC()
			c.completedTurnIdle = false
			// The same frame is a steer frame's delivery witness when the pair
			// was already open (SPEC-057 ### CDT-888 AC1(b)): a model turn that
			// begins after the write consumed what the write carried.
			if sp.SteerWitnessFromLine != nil {
				c.noteTurnBeginWitness()
			}
		}
		// The session's echo of a prompt (SPEC-057 ### CDT-888 AC1(a)): the live,
		// non-replayed `user_message_chunk` that carries an armed frame's tag or
		// text is that frame's delivery witness. A host that names no echo decoder
		// streams no echo, and its written frames keep the answer-channel closure.
		if sp.SteerWitnessFromLine != nil {
			if text, ok := sp.SteerWitnessFromLine(line); ok {
				c.noteUserEcho(text)
			}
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
		c.lines = capTailLines(c.lines)
	}
	if n := len(c.pending); n > sessionTailBytes {
		c.pending = append(c.pending[:0], c.pending[n-sessionTailBytes:]...)
	}
}

func capTailLines(lines []string) []string {
	if n := len(lines); n > sessionTailLines {
		return append(lines[:0], lines[n-sessionTailLines:]...)
	}
	return lines
}

// SessionTail returns the session's text lines, oldest first, each trimmed as
// it landed and capped at sessionTailLines. Hosts that name SessionTailPending
// also expose the unfinished line, because omp deltas carry no newline. The
// copy keeps the capture's buffer private.
func (c *Capture) SessionTail() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	lines := append([]string(nil), c.lines...)
	if specs[c.host].SessionTailPending {
		if pending := strings.TrimSpace(string(c.pending)); pending != "" {
			lines = append(lines, pending)
		}
	}
	lines = capTailLines(lines)
	if len(lines) == 0 {
		return nil
	}
	return lines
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

// CapturedPermissionRequest reports the tool-call permission request the host
// asked and this client has not answered (SPEC-044 ### CDT-854 AC2): its
// request id and the tool it names. ok is false for a host that asks no
// permission and for an ask this client already refused; the id it reports can
// be 0, a legal JSON-RPC id, because the open flag is the sentinel (CDT-854
// review 2). It satisfies the agent package's PermissionAskSource seam, the
// same per-run capture the session id, the progress time, and the banner tail
// ride.
func (c *Capture) CapturedPermissionRequest() (int, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.permOpen {
		return 0, "", false
	}
	return c.permID, c.permTool, true
}

// CapturedAsk reports the question request the host asked and this client has
// not answered (SPEC-059 ### CDT-883 AC1): the request id its answer must echo,
// the tool call and session it binds to, and every question with each option's
// label. ok is false for a host whose spec names no ask decoder, and for an ask
// this client answered; the id it reports can be 0 — the agent's own request ids
// start there — so the open state keys on a flag, never on the id. It satisfies
// the agent package's AskSource seam, the same per-run capture the session id,
// the progress time, and the banner tail ride.
func (c *Capture) CapturedAsk() (acpwire.AskRequest, bool) {
	sp, known := specs[c.host]
	if !known || sp.AskRequestFromLine == nil {
		return acpwire.AskRequest{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.askOpen {
		return acpwire.AskRequest{}, false
	}
	return c.ask, true
}

// PermissionRefusalFrame encodes this client's refusal of one permission
// request — the cancelled outcome that leaves the tool call unrun (SPEC-044
// ### CDT-854 AC2). ok is false for a host whose spec names no refusal frame:
// on that transport there is nothing to answer, and the caller writes nothing.
func (c *Capture) PermissionRefusalFrame(requestID int) (string, bool) {
	sp, known := specs[c.host]
	if !known || requestID < 0 || sp.PermissionRefusalFrame == nil {
		return "", false
	}
	return sp.PermissionRefusalFrame(requestID), true
}

// NotePermissionRefused closes the open ask (SPEC-044 ### CDT-854 AC2): the
// client has answered that request id, so the stop leg never writes the same
// refusal twice. A lower id than the open ask closes nothing.
func (c *Capture) NotePermissionRefused(requestID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.permOpen && requestID >= c.permID {
		c.permOpen, c.permID, c.permTool = false, 0, ""
	}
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

// steerAnswer is one recorded host answer to a request id this client wrote:
// the stamp the response landed and, for a JSON-RPC error answer, the host's
// message ("" for a successful answer).
type steerAnswer struct {
	stamp   string
	errText string
}

// noteResponseAnswer records the moment a response answered one of the request
// ids this client wrote (SPEC-044 CDT-828 AC2). The answer to a `session/prompt`
// frame — a frame with that id and no method — is the host's own witness that
// the session took that prompt, so the steer leg closes a correction on this
// stamp and never on the stdin write. A JSON-RPC error answer names a refused
// request: it records the host's message so the steer leg closes the pair
// failed with that cause (SPEC-057 CDT-855-C1 AC3). A frame that is not a
// response, and a response to an id this client never sent or never armed,
// record nothing.
//
// It runs under the capture's mutex, the way every readFrame reading does.
func (c *Capture) noteResponseAnswer(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return
	}
	var frame struct {
		Method string          `json:"method"`
		ID     *int            `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return
	}
	if frame.Method != "" || frame.ID == nil ||
		(len(frame.Result) == 0 && len(frame.Error) == 0) {
		return
	}
	id := *frame.ID
	if !c.knownIDs[id] || !c.armed[id] {
		// Only a frame the writer armed answers: an id reused by the route's
		// own handshake cannot witness a correction written later.
		return
	}
	errText := ""
	if len(frame.Error) != 0 {
		errText = steerAnswerError(frame.Error)
		if errText == "" {
			errText = "host refused the steer frame"
		}
	}
	c.recordAnswer(id, errText)
}

// recordAnswer stamps the moment the capture witnessed one armed request id
// answered, with the host's message when the answer was a refusal ("" for a
// successful one). One answer per armed id: a late second answer changes
// nothing, and the watch ends with the stamp.
//
// It runs under the capture's mutex, the way every readFrame reading does.
func (c *Capture) recordAnswer(id int, errText string) {
	ans := steerAnswer{stamp: journal.FormatTS(time.Now().UTC()), errText: errText}
	if c.answered == nil {
		c.answered = map[int]steerAnswer{}
	}
	c.answered[id] = ans
	delete(c.armed, id)
	// The answer is a terminal signal, so the delivery-witness watch ends with
	// it: a later echo names nothing (SPEC-057 ### CDT-888 AC1). A witness the
	// capture recorded before the answer stays readable, because the earlier of
	// the two is the frame's terminal signal.
	delete(c.steerPairs, id)
}

// steerAnswerError reads a JSON-RPC error member: a string as-is, or the
// object's "code" and "message" (SPEC-057 CDT-855-C1 AC3). An absent or
// unreadable error answers the raw member text.
func steerAnswerError(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		switch {
		case obj.Code != nil && obj.Message != "":
			return fmt.Sprintf("code %d: %s", *obj.Code, obj.Message)
		case obj.Message != "":
			return obj.Message
		case obj.Code != nil:
			return fmt.Sprintf("code %d", *obj.Code)
		}
	}
	return strings.TrimSpace(string(raw))
}

// ToolBoundary reports the tool-boundary reading (SPEC-044 CDT-828 AC1): the
// journal stamp of the last tool frame this capture decoded, and false from a
// host whose spec names no tool-boundary frame at all — the boundary gate's
// fail-open answer, so a transport that streams no tool frame is never made to
// queue a correction. ("", true) is a host that names the frame and has streamed
// none yet: the boundary has not landed.
func (c *Capture) ToolBoundary() (string, bool) {
	sp, known := specs[c.host]
	if !known || sp.ToolBoundaryFromLine == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.toolTS.IsZero() {
		return "", true
	}
	return journal.FormatTS(c.toolTS), true
}

// PremiseWitness reads the two SPEC-044 ### CDT-884 readings a premise's delivery
// is measured against in one pass, from one lock: the stamp of the frame that
// named the session's MCP init completed (AC2 — the moment the first premise
// prompt waits for), and the stamp of the newest frame that named a running model
// turn (AC1 — the witness `agent.premise` closes `delivered: true` on).
//
// named=false is the fail-open answer: this host's spec names no witness pair
// (Claude Code, omp, mini-swe), so a premise on it keeps the write-side closure
// CDT-665 shipped and is never made to hold a prompt. A spec names the pair of
// frames together — the Grok row is the only one that names them — so one flag
// answers both. ("", true) on either stamp is a host that names the frame and has
// streamed none of it yet: the gate is open, no turn has begun.
func (c *Capture) PremiseWitness() (mcpInitTS, turnBeginTS string, named bool) {
	sp, known := specs[c.host]
	if !known || sp.MCPInitFromLine == nil || sp.TurnBeginFromLine == nil {
		return "", "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.mcpInitTS.IsZero() {
		mcpInitTS = journal.FormatTS(c.mcpInitTS)
	}
	if !c.turnBeginTS.IsZero() {
		turnBeginTS = journal.FormatTS(c.turnBeginTS)
	}
	return mcpInitTS, turnBeginTS, true
}

// idleNamed reports the spec of a host the idle reading can name: one whose
// spec carries BOTH the turn-end decoder and the tool-boundary decoder, the two
// frames the reading is made of (SPEC-058 AC1 Q5). A host that names neither,
// one that names only one, mini-swe, the documentation-only host, and any host
// outside the closed host set answer false — the reading reports no idle
// session, never a guess, the same fail shape ToolBoundary has.
func (c *Capture) idleNamed() bool {
	sp, known := specs[c.host]
	return known && sp.TurnEndFromLine != nil && sp.ToolBoundaryFromLine != nil
}

// Idle reports the session's idle reading (SPEC-058 AC1) and whether the host
// names the reading at all. The second answer is false for a host whose spec
// carries no turn-end decoder or no tool-boundary decoder, and for such a host
// the first is always false: an idle session is a reading of the two frames,
// not a guess about the transport.
//
// For a named host the reading is the newest event the capture decoded: true
// once a turn-end frame landed and nothing has cleared it since — a decoded
// tool frame (an open tool call, the subagent wait) clears it, a later decoded
// turn-end re-arms it, a request id this client wrote clears it, and
// NoteIdle seeds it across a reattach. It satisfies the agent package's
// IdleSource seam shape: a current-state reading, never a sticky latch.
func (c *Capture) idleReading(completed bool) (bool, bool) {
	if !c.idleNamed() {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if completed {
		return c.completedTurnIdle, true
	}
	return c.idle, true
}

func (c *Capture) Idle() (bool, bool) {
	return c.idleReading(false)
}

// CompletedTurnIdle reports the completed-turn reading independently of the
// client-write-sensitive idle latch. It is cleared by a tool boundary or a new
// turn-begin, so an open turn never opens the correction gate.
func (c *Capture) CompletedTurnIdle() (bool, bool) {
	return c.idleReading(true)
}

// CapturedToolStop reports the frame that stops the session's open tool call
// (SPEC-044 ### CDT-854 AC2): the transport's turn-cancel frame, for the tool
// boundary the stream carried and this client has not stopped. ok is false for
// a transport that names no cancel frame, for a stream with no unstopped
// boundary, for a session the host has not named yet when the frame addresses
// one by id (spec.TurnCancelFrameNeedsSession — the route whose stream carries
// no session frame at all, omp's RPC, has no id to wait on, probe P-OMP-HALT-1),
// for a boundary that landed before haltTS — the halt stops the
// work that follows it, never the turn its own card landed in — and for a
// session with an open question ask (SPEC-059 ### CDT-883 AC1/AC4): the cancel
// answers the tool call the operator's answer belongs to, and that is the
// `mid_turn_abort` a parked ask must never induce. An unparsable
// haltTS stops on the boundary: a run parked on a halt is stopped work.
func (c *Capture) CapturedToolStop(haltTS string) (string, bool) {
	sp, known := specs[c.host]
	if !known || sp.TurnCancelFrame == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.toolStopPending || c.toolTS.IsZero() || c.askOpen {
		return "", false
	}
	if sp.TurnCancelFrameNeedsSession && c.id == "" {
		return "", false
	}
	if haltTS != "" {
		if haltAt, err := journal.ParseTS(haltTS); err == nil && c.toolTS.Before(haltAt) {
			return "", false
		}
	}
	return sp.TurnCancelFrame(c.id), true
}

// NoteToolStopSent closes the open tool boundary (SPEC-044 ### CDT-854 AC2) so
// the stop leg answers one tool call once; the next boundary the stream carries
// opens the next one.
func (c *Capture) NoteToolStopSent() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.toolStopPending = false
}

// NoteIdle seeds the idle reading (SPEC-058 AC2): the reattached capture of an
// adopted run decodes only the shim's gap buffer, which is empty for a session
// that streamed nothing while idle, so the reading the previous client held is
// handed to this one. On a host the reading cannot name it records nothing —
// the seed never makes an unnamed host named.
//
// The seed touches the idle reading alone: TurnEnded, TurnEndTS, and
// ToolBoundary stay frame-derived, so a seeded idle fabricates no stamp. It
// persists until a decoded tool frame, a decoded turn-end frame, or
// NoteRequestID moves the stream past it, or a later NoteIdle replaces it.
func (c *Capture) noteIdleNamed(update func()) {
	if !c.idleNamed() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	update()
}

func (c *Capture) NoteIdle(idle bool) {
	c.noteIdleNamed(func() {
		c.idle = idle
		c.completedTurnIdle = false
	})
}

// NoteIdleSeed carries a reading a caller proved on the session itself into a
// capture that has decoded nothing yet (SPEC-044 ### CDT-860 AC3). The resume of
// a session the host stopped mid-turn writes the frames that session never
// answers, so NoteRequestID would clear an ordinary seed and the correction the
// session is owed would sit unwritten to the queue bound. The seed therefore
// outlives this client's own writes; the first frame the session streams — its
// tool boundary or its turn end — replaces it, and so does a later seed. On a
// host the reading cannot name it records nothing.
func (c *Capture) NoteIdleSeed(idle bool) {
	c.noteIdleNamed(func() {
		c.idle = idle
		c.completedTurnIdle = false
		c.idleSeed = idle
	})
}

// NoteCompletedTurnIdleSeed carries a caller-proved completed-turn reading
// without changing the legacy idle seed. Resume uses it only when the session
// tree names a completed turn; a generic idle seed proves no turn outcome.
func (c *Capture) NoteCompletedTurnIdleSeed(completed bool) {
	c.noteIdleNamed(func() {
		c.completedTurnIdle = completed
	})
}

// SteerAnswer returns the stamp of the response that answered one request id
// this client wrote (SPEC-044 CDT-828 AC2) and, for a JSON-RPC error answer,
// the host's error message (SPEC-057 CDT-855-C1 AC3). Both are "" when the
// host has answered nothing for the id. It is the whole of the steer leg's
// consumption proof for the host whose steer frame names a request id: a
// successful answer returns its stamp and "", a refusal returns its stamp and
// the host message.
func (c *Capture) SteerAnswer(requestID int) (string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.answered[requestID]
	return a.stamp, a.errText
}

// DisarmSteerAnswer ends the watch on one request id after its pair closed
// without a usable answer (SPEC-057 CDT-855-C1 AC5): a late answer after the
// close is inert — it records nothing. It ends the delivery-witness watch too
// (SPEC-057 ### CDT-888 AC1): a late echo or turn-begin after the close changes
// nothing.
func (c *Capture) DisarmSteerAnswer(requestID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.armed, requestID)
	delete(c.answered, requestID)
	delete(c.steerPairs, requestID)
	delete(c.steerWitness, requestID)
}

// ArmSteerAnswer starts the watch on one request id (SPEC-044 CDT-828 AC2): the
// steer leg calls it as it writes the frame, and any answer recorded for the id
// before the arm is dropped. An id the route's own handshake answered is
// thereby no witness for a correction written later.
func (c *Capture) ArmSteerAnswer(requestID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.armed == nil {
		c.armed = map[int]bool{}
	}
	c.armed[requestID] = true
	delete(c.answered, requestID)
}

// ArmSteerWitness starts the delivery watch on one steer frame the leg is about
// to write (SPEC-057 ### CDT-888 AC1): the frame's request id and the frame
// itself, whose signature the capture reads at the arm — the correction's
// `[correction_seq=<seq>]` tag and its message text. The arm opens a fresh pair,
// so the echo it matches is its own: text the session echoed before this arm
// names nothing. The arm also drops the witness the same id carried before,
// because request ids are reused on this transport.
//
// It pairs with ArmSteerAnswer: the answer channel and the delivery witness are
// the two ways this transport proves a session took a prompt, and the leg arms
// both as it writes.
func (c *Capture) ArmSteerWitness(requestID int, frame string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.steerPairs == nil {
		c.steerPairs = map[int]*steerPair{}
	}
	tag, text := steerFrameSignature(frame)
	c.steerPairs[requestID] = &steerPair{tag: tag, text: text}
	delete(c.steerWitness, requestID)
}

// MarkSteerWritten stamps that the writer's steer call returned nil for one
// armed pair (SPEC-057 ### CDT-888 AC1(b)): the frame's write is complete, so a
// model turn that begins from here is a turn the write caused. A turn-begin that
// lands between the arm and this stamp names a turn the frame did not cause, and
// witnesses nothing. An id with no open pair records nothing.
func (c *Capture) MarkSteerWritten(requestID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pair, ok := c.steerPairs[requestID]
	if !ok || !pair.writtenAt.IsZero() {
		return
	}
	pair.writtenAt = time.Now().UTC()
}

// SteerWitness returns the stamp of the first delivery witness of one armed
// steer frame and the request id it witnesses (SPEC-057 ### CDT-888 AC1) —
// ("", 0) when the frame carries none. It is the whole of the steer leg's
// consumption proof for a host whose prompt answer never lands: the session
// echoed the correction, or a model turn began after the write.
//
// named=false is not this reading's shape: a host whose spec names no echo
// decoder answers ("", 0) for every id, which is the fail-open answer — its
// written frames close on the answer channel exactly as CDT-828 shipped.
func (c *Capture) SteerWitness(requestID int) (string, int) {
	sp, known := specs[c.host]
	if !known || sp.SteerWitnessFromLine == nil {
		return "", 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	at, ok := c.steerWitness[requestID]
	if !ok || at.IsZero() {
		return "", 0
	}
	return journal.FormatTS(at), requestID
}

// noteUserEcho accumulates the session's live echoed user input on every open
// pair and witnesses each pair its own post-arm echo names
// (SPEC-057 ### CDT-888 AC1(a)). Each pair carries its own buffer, bounded by
// steerEchoBytes: an echoed prompt is one message, and text older than the bound
// cannot witness a frame the writer armed.
//
// It runs under the capture's mutex, the way every readFrame reading does.
func (c *Capture) noteUserEcho(text string) {
	for id, pair := range c.steerPairs {
		pair.echo = append(pair.echo, text...)
		if len(pair.echo) > steerEchoBytes {
			pair.echo = append(pair.echo[:0], pair.echo[len(pair.echo)-steerEchoBytes:]...)
		}
		if steerEchoWitnesses(string(pair.echo), pair.tag, pair.text) {
			c.noteWitness(id)
		}
	}
}

// noteTurnBeginWitness witnesses every pair whose write has completed
// (SPEC-057 ### CDT-888 AC1(b)): a model turn that begins after a written frame
// consumed the prompt that frame carried. A pair armed but not yet written is
// untouched — the turn that is beginning is not its write's turn — and a pair
// armed after this frame is untouched for the same reason.
//
// It runs under the capture's mutex, the way every readFrame reading does.
func (c *Capture) noteTurnBeginWitness() {
	for id, pair := range c.steerPairs {
		if pair.writtenAt.IsZero() {
			continue
		}
		c.noteWitness(id)
	}
}

// noteWitness stamps the delivery witness of one open pair, the first witness
// winning: a pair that carries one keeps its stamp, so a later echo or
// turn-begin moves nothing (SPEC-057 ### CDT-888 AC1). It runs under the
// capture's mutex, the way every readFrame reading does.
func (c *Capture) noteWitness(requestID int) {
	if _, done := c.steerWitness[requestID]; done {
		return
	}
	if c.steerWitness == nil {
		c.steerWitness = map[int]time.Time{}
	}
	c.steerWitness[requestID] = time.Now().UTC()
}

// steerFrameSignature is the echo's signature of one written frame, read at the
// arm (SPEC-057 ### CDT-888 AC1(a)): the frame's `[correction_seq=<seq>]` tag
// marker, and the correction's message text — the text before the appended
// `\n\n[correction_seq=…]` trailer, trimmed. A frame that carries no tag answers
// an empty tag; a frame whose text is nothing but the tag answers empty text,
// and empty text witnesses nothing.
func steerFrameSignature(frame string) (tag, text string) {
	tag, text, _ = DecodeSteerFrame(frame)
	return tag, strings.TrimSpace(text)
}

// DecodeSteerFrame decodes the message carried by a host steer frame. It
// returns the correction tag separately and removes that tag from the text so
// callers compare the operator's message rather than its transport trailer.
// The text is still returned for an unrelated JSON object with ok=false: the
// capture's signature fold uses that fallback, while correction readers reject
// it through ok.
func DecodeSteerFrame(frame string) (tag, text string, ok bool) {
	text, ok = steerFrameText(frame)
	tag = correctionTagMarker(text)
	if tag != "" {
		text = strings.TrimSpace(text[:strings.Index(text, tag)])
	}
	return tag, text, ok
}

// steerFrameText is the single wire-layout decoder for ACP prompts, omp steer
// commands, Claude stream-json user messages, JSON strings, and plain text.
func steerFrameText(frame string) (string, bool) {
	trimmed := strings.TrimSpace(frame)
	if trimmed == "" {
		return "", false
	}
	if trimmed[0] != '{' {
		var text string
		if json.Unmarshal([]byte(trimmed), &text) == nil {
			return text, true
		}
		if trimmed[0] != '[' {
			return trimmed, true
		}
		return trimmed, false
	}
	var f struct {
		Method  string          `json:"method"`
		Type    string          `json:"type"`
		Message json.RawMessage `json:"message"`
		Params  struct {
			Message json.RawMessage `json:"message"`
			Prompt  json.RawMessage `json:"prompt"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &f) != nil {
		return trimmed, false
	}
	if len(f.Params.Prompt) > 0 {
		var text string
		if json.Unmarshal(f.Params.Prompt, &text) == nil {
			return text, true
		}
		return acpwire.ContentText(f.Params.Prompt), true
	}
	if len(f.Params.Message) > 0 {
		var text string
		if json.Unmarshal(f.Params.Message, &text) == nil {
			return text, true
		}
	}
	if f.Method == "session/prompt" {
		return "", false
	}
	if f.Type == "steer" {
		var text string
		if json.Unmarshal(f.Message, &text) == nil {
			return text, true
		}
		return "", true
	}
	if f.Type == "user" {
		var message struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(f.Message, &message) == nil && len(message.Content) > 0 {
			return acpwire.ContentText(message.Content), true
		}
	}
	return trimmed, false
}

// steerEchoWitnesses reports whether one pair's accumulated echo witnesses the
// frame the pair armed (SPEC-057 ### CDT-888 AC1(a)). The tag names the frame
// when the echo carries it — the marker survives a chunked echo and a re-wrapped
// prompt — and the message text names it when the echo carries that. AC1(a) is
// tag OR text: an echo that prints the correction and drops the tag witnesses a
// tagged frame too. Empty text names nothing.
func steerEchoWitnesses(echo, tag, text string) bool {
	if tag != "" && strings.Contains(echo, tag) {
		return true
	}
	return text != "" && strings.Contains(echo, text)
}

// correctionTagMarker is the bracketed `[correction_seq=<seq>]` marker inside a
// correction's text: the trailer the steer frame carries (adapter.go's
// correctionTag) and the session echoes. A text with no marker answers "".
func correctionTagMarker(text string) string {
	i := strings.Index(text, "[correction_seq=")
	if i < 0 {
		return ""
	}
	j := strings.Index(text[i:], "]")
	if j < 0 {
		return ""
	}
	return text[i : i+j+1]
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
