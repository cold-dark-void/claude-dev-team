package chief

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The GET /v1/stream constants (SPEC-047 M1/M2/M6/M7).
const (
	// DefaultStreamClientsCap is the open-stream ceiling of M6: at the cap a
	// new stream request answers 503 before any stream byte.
	DefaultStreamClientsCap = 32

	// DefaultStreamPoll is the live-tail interval of M2. 250 ms keeps the
	// worst-case delivery inside the 1 s budget with margin for the page's
	// refetch.
	DefaultStreamPoll = 250 * time.Millisecond

	// streamHeartbeatIdle is the idle span after which a stream writes one SSE
	// comment (M7). It is measured on the Chief's clock seam, so a test
	// injects the clock and proves the comment.
	streamHeartbeatIdle = 15 * time.Second

	// streamFrameBuffer is one client's frame queue. A queue that fills marks
	// the client's overflow, and the handler ends that stream — the
	// disconnect-and-let-resume policy, which drops no row silently because
	// the client resumes from its own Last-Event-ID.
	streamFrameBuffer = 256

	// streamPing is the idle heartbeat comment of M7.
	streamPing = "ping"
)

// streamKinds is the pinned emit set of SPEC-047 M1. The set is closed: a row
// of any other kind advances the hub cursor and reaches no client.
var streamKinds = map[journal.Kind]bool{
	journal.KindRunClaimed:   true,
	journal.KindLeaseAcquire: true,
	journal.KindRunStarted:   true,
	journal.KindStintStarted: true,
	journal.KindRunHalted:    true,
	journal.KindRunResumed:   true,
	journal.KindRunCompleted: true,
	journal.KindRunFailed:    true,
}

// ErrStreamCap refuses a stream request at the per-client ceiling (SPEC-047
// M6). statusOf maps it to 503 — a temporary overload, not a malformed
// request — and the refusal rides the writeError JSON envelope, so the answer
// is the shape every other /v1 refusal gives. It is written before any stream
// byte.
var ErrStreamCap = errors.New("chief: the stream registry is at its client cap")

// ErrStreamJournal refuses a stream whose journal read failed before its first
// byte (SPEC-044 CDT-808 AC7). statusOf maps it to 503 beside ErrStreamCap:
// the read is transient, so the client's reconnect is the recovery. It exists
// so a failed read is a named refusal — the chained cause carries the read
// error — where the flake was a 200 whose first byte was an EOF.
var ErrStreamJournal = errors.New("chief: the stream journal read failed")

// streamEvent is one SSE data document: the journal row's own fields and
// nothing else (SPEC-047 M1). The field order is the frame's contract.
type streamEvent struct {
	Seq     int64           `json:"seq"`
	RunID   string          `json:"run_id"`
	Kind    journal.Kind    `json:"kind"`
	TS      string          `json:"ts"`
	Payload json.RawMessage `json:"payload"`
}

// streamFrame is one queued SSE frame: the journal seq as the event id and the
// rendered data document.
type streamFrame struct {
	id   int64
	data []byte
}

// streamClient is one connected stream: its frame queue and the overflow flag
// the fan-out raises when the queue is full. Both are read and written under
// the hub's lock.
type streamClient struct {
	frames   chan streamFrame
	overflow bool
}

// streamHub is the registry of open journal streams, the tail cursor the
// one-per-tick read rides, and the fan-out that serves every client from that
// one read (SPEC-047 M1/M2/M6).
type streamHub struct {
	mu      sync.Mutex
	clients map[*streamClient]struct{}

	// output is the output-stream set. It shares the cap and the shutdown
	// sweep with clients and takes no part in the journal fan-out: a
	// transcript feed's cursor is a byte offset, so a journal row has no frame
	// for it, and a client queued by a fan-out it never reads overflows and is
	// severed (SPEC-047 ruling b8).
	output map[*streamClient]struct{}

	// cursor is the highest seq the tail read has taken from the journal. It
	// advances over every row, in the emit set or not.
	cursor int64

	// cap is the ceiling WithStreamClientsCap sets; poll is the interval
	// WithStreamPoll sets.
	cap  int
	poll time.Duration

	// query is the tail read — journal.Engine.EventsAfter. It is a seam so a
	// test counts one query per tick for the whole hub.
	query func(ctx context.Context, after int64) ([]journal.Event, error)

	// seed is the O(1) high-water read used only when the fan starts. The tail
	// keeps using query; a fan start never decodes the journal backlog.
	seed func(ctx context.Context) (int64, error)

	// base resolves the Chief's service context, which the fan-out lives
	// under and every handler selects on (M8).
	base func() context.Context

	// cancel stops the fan-out when the last client leaves; gen names the
	// fan-out that owns the cancel slot, so a superseded goroutine clears
	// nothing.
	cancel context.CancelFunc
	gen    uint64
}

// streamHub returns the registry, built on first use under the Chief's lock.
// It is the only writer of the Chief's streams field.
func (c *Chief) streamHub() *streamHub {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.streams == nil {
		h := &streamHub{
			clients: map[*streamClient]struct{}{},
			cap:     DefaultStreamClientsCap,
			poll:    DefaultStreamPoll,
			query:   c.eng.EventsAfter,
			seed: func(ctx context.Context) (int64, error) {
				return journal.MaxSeq(ctx, c.eng)
			},
		}
		h.base = c.baseContext
		c.streams = h
	}
	return c.streams
}

// baseContext is the Chief's service context: the chiefd lifetime, never one
// HTTP request. It is the second wake of every stream handler (SPEC-047 M8),
// so shutdown ends every stream and holds srv.Shutdown's drain open for
// nothing.
func (c *Chief) baseContext() context.Context {
	if c.baseCtx == nil {
		return context.Background()
	}
	return c.baseCtx
}

// count is the registry's open-stream count — both sets, because the cap is
// one ceiling over both endpoints (SPEC-047 M6).
func (h *streamHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients) + len(h.output)
}

// tailCursor is the hub's tail position: the highest seq the tail read has
// taken from the journal.
func (h *streamHub) tailCursor() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cursor
}

// clientCap is the ceiling the refusal names, read under the lock the option
// writes under.
func (h *streamHub) clientCap() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cap
}

// interval is the tail interval, floored at the default.
func (h *streamHub) interval() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.poll <= 0 {
		return DefaultStreamPoll
	}
	return h.poll
}

// register adds one client and returns the hub cursor as its replay snapshot.
// The snapshot is taken under the lock that adds the client, so the replay
// covers (lastID, S] and the live tail covers (S, ∞): no row sits in both
// halves and no row sits in neither (SPEC-047 M1).
//
// The third result is false at the cap, with nothing registered. The fourth is
// the fan seed's read failure (SPEC-044 CDT-808 AC7): nothing is registered
// then, and the caller refuses the stream before its first byte, because an
// unseeded cursor is a snapshot bound that drops every row the client never
// sees.
func (h *streamHub) register() (*streamClient, int64, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients)+len(h.output) >= h.cap {
		return nil, 0, false, nil
	}
	cl := &streamClient{frames: make(chan streamFrame, streamFrameBuffer)}
	h.clients[cl] = struct{}{}
	if len(h.clients) == 1 {
		if err := h.startFanLocked(); err != nil {
			delete(h.clients, cl)
			return nil, 0, false, err
		}
	}
	return cl, h.cursor, true, nil
}

// registerOutput adds one output-stream client. It takes a slot in the same
// cap as the journal set (SPEC-047 M6, ruling b8) and joins no broadcast set,
// so the fan-out queues nothing for it and an output viewer alone starts no
// tail poll. It takes no cursor snapshot: its cursor is a byte offset the
// client names, never a journal seq.
func (h *streamHub) registerOutput() (*streamClient, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients)+len(h.output) >= h.cap {
		return nil, false
	}
	if h.output == nil {
		h.output = map[*streamClient]struct{}{}
	}
	cl := &streamClient{frames: make(chan streamFrame, streamFrameBuffer)}
	h.output[cl] = struct{}{}
	return cl, true
}

// unregister releases the client's registry slot (SPEC-047 M6). The slot goes
// on every handler return: request disconnect, overflow, and Chief shutdown
// included. The client is deleted from both sets, so it needs no knowledge of
// the one it joined. The fan-out lives under the journal set alone: an output
// client leaving never stops a poll the journal streams depend on.
func (h *streamHub) unregister(cl *streamClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, cl)
	delete(h.output, cl)
	if len(h.clients) == 0 && h.cancel != nil {
		h.cancel()
		h.cancel = nil
		h.gen++
	}
}

// startFanLocked starts the tail poll for the first client. The caller holds
// the hub lock. Its error is the seed read's (SPEC-044 CDT-808 AC7): with no
// seed there is no cursor, so the fan starts on nothing and the caller refuses
// the client that asked for it.
func (h *streamHub) startFanLocked() error {
	if h.cancel != nil {
		return nil
	}
	base := h.base
	fanCtx := context.Background()
	if base != nil {
		fanCtx = base()
	}
	// Seed only the journal's high-water mark. EventsAfter(0) would decode the
	// entire backlog on every new fan and block the engine's one connection;
	// the first tail tick reads only rows above this cursor. The seed uses a
	// fresh context so a post-shutdown replay can still establish its bound.
	seed := h.seed
	if seed == nil {
		return fmt.Errorf("%w: %w", ErrStreamJournal, errors.New("stream seed is not configured"))
	}
	cursor, err := seed(context.Background())
	if err != nil {
		// A cursor that stays 0 bounds every client's replay below the
		// journal's rows. Name the failure and start no fan.
		return fmt.Errorf("%w: %w", ErrStreamJournal, err)
	}
	h.cursor = cursor
	ctx, cancel := context.WithCancel(fanCtx)
	h.cancel = cancel
	h.gen++
	go h.fan(ctx, h.gen)
	return nil
}

// fan is the hub's tail poll: one EventsAfter per tick serves every client
// (SPEC-047 M2). It holds no transaction and keeps no connection — the engine
// pool is one connection wide, so each tick is one short query.
func (h *streamHub) fan(ctx context.Context, gen uint64) {
	t := time.NewTicker(h.interval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			h.mu.Lock()
			if h.gen == gen {
				h.cancel = nil
			}
			h.mu.Unlock()
			return
		case <-t.C:
			h.tailTick(ctx)
		}
	}
}

// tailTick reads the journal once from the hub cursor and fans the rows out.
func (h *streamHub) tailTick(ctx context.Context) {
	h.mu.Lock()
	after, query := h.cursor, h.query
	h.mu.Unlock()
	if query == nil {
		return
	}
	events, err := query(ctx, after)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		// A tail read that fails leaves the cursor where it is, so a lost row
		// is not possible. The stream is the observable place, so the failure
		// ends every stream and the client's reconnect resumes the cursor.
		h.failAll()
		return
	}
	h.broadcast(events)
}

// failAll ends every open stream of both sets: the handler returns on its next
// wake, the registry slot is released, and the client resumes from its own
// cursor — a journal stream by seq, a transcript stream by byte offset.
func (h *streamHub) failAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for cl := range h.clients {
		cl.overflow = true
	}
	for cl := range h.output {
		cl.overflow = true
	}
}

// broadcast advances the hub cursor over every row and sends each row of the
// emit set to every client. A send that would block marks that client's
// overflow and is not retried: the client is disconnected, and its resume from
// Last-Event-ID is exact, so nothing is dropped silently.
func (h *streamHub) broadcast(events []journal.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ev := range events {
		if ev.Seq > h.cursor {
			h.cursor = ev.Seq
		}
		if !streamKinds[ev.Kind] {
			continue
		}
		data, err := streamFrameData(ev)
		if err != nil {
			// The append path validates every payload, so this is a row this
			// build cannot render. It reaches no client; the cursor moved.
			continue
		}
		fr := streamFrame{id: ev.Seq, data: data}
		for cl := range h.clients {
			select {
			case cl.frames <- fr:
			default:
				cl.overflow = true
			}
		}
	}
}

// overflowed reports the slow-consumer flag of one client.
func (h *streamHub) overflowed(cl *streamClient) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return cl.overflow
}

// streamFrameData renders one journal row's data document.
func streamFrameData(ev journal.Event) ([]byte, error) {
	return json.Marshal(streamEvent{
		Seq:     ev.Seq,
		RunID:   ev.RunID,
		Kind:    ev.Kind,
		TS:      ev.TS,
		Payload: ev.Payload,
	})
}

// writeSSEFrame writes one id/data frame and flushes it. Every frame of the
// stream — replay and live tail alike — leaves through here, which is what
// makes the boundary one code path (SPEC-047 M1).
func writeSSEFrame(w io.Writer, f http.Flusher, id int64, data []byte) error {
	if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", id, data); err != nil {
		return err
	}
	f.Flush()
	return nil
}

// writeSSEComment writes one SSE comment line and flushes it (SPEC-047 M7).
func writeSSEComment(w io.Writer, f http.Flusher, text string) error {
	if _, err := fmt.Fprintf(w, ": %s\n\n", text); err != nil {
		return err
	}
	f.Flush()
	return nil
}

// emitStream renders one journal row and writes it through the shared frame
// path.
func emitStream(w io.Writer, f http.Flusher, ev journal.Event) error {
	data, err := streamFrameData(ev)
	if err != nil {
		return err
	}
	return writeSSEFrame(w, f, ev.Seq, data)
}

// parseLastEventID reads the resume cursor of GET /v1/stream. The after query
// parameter is the first-connect form a browser EventSource can carry; once a
// stream has emitted a frame, its Last-Event-ID header takes precedence. With
// neither, the cursor is seq 0 and the whole journal replays. A supplied cursor
// that is not a non-negative journal seq is a typed 400 on the ErrInvalid
// chain, refused before any stream byte. A value at or above the journal is
// legal: apiStream clamps the guard to the journal's last seq, so a stale seq
// from a replaced journal streams from its tail.
func parseLastEventID(r *http.Request) (int64, error) {
	if len(r.Header.Values("Last-Event-ID")) == 0 {
		if raw, ok := r.URL.Query()["after"]; ok {
			r = r.Clone(r.Context())
			r.Header.Set("Last-Event-ID", raw[0])
		}
	}
	return parseLastEventIDIn(r, "journal seq")
}

// parseLastEventIDIn is parseLastEventID for either stream endpoint: the
// grammar is one grammar (a non-negative integer) and only the cursor's name in
// the refusal differs — a journal seq for GET /v1/stream, a byte offset for the
// output stream.
func parseLastEventIDIn(r *http.Request, cursor string) (int64, error) {
	raw := r.Header.Values("Last-Event-ID")
	if len(raw) == 0 {
		return 0, nil
	}
	n, err := strconv.ParseInt(raw[0], 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: Last-Event-ID must be a non-negative %s: %q",
			ErrInvalid, cursor, strings.Join(raw, ","))
	}
	return n, nil
}

// apiStream serves GET /v1/stream: the journal as one server-sent-events feed
// (SPEC-047 M1). Every in-scope row reaches every client, the cursor is the
// journal seq, and the resume is exact. A Last-Event-ID at or above the
// journal's last seq replays nothing and clamps the live tail's guard to that
// last seq, so a cursor from a replaced journal streams new rows at once
// instead of starving until the journal reaches it.
func (c *Chief) apiStream(w http.ResponseWriter, r *http.Request) {
	lastID, err := parseLastEventID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, fmt.Errorf(
			"chief: the response writer carries no http.Flusher, so the stream cannot flush"))
		return
	}

	hub := c.streamHub()
	cl, snapshot, ok, err := hub.register()
	if err != nil {
		// The fan seed read failed: no cursor, so no honest replay bound.
		// Refuse with the JSON envelope before any stream byte (CDT-808 AC7).
		writeError(w, err)
		return
	}
	if !ok {
		writeError(w, fmt.Errorf("%w: %d open streams", ErrStreamCap, hub.clientCap()))
		return
	}
	defer hub.unregister(cl)

	// The replay read is pre-header as well (SPEC-044 CDT-808 AC7): the rows
	// this stream replays are in hand before the first byte, so a journal read
	// that fails answers the JSON envelope and never a 200 that closes with no
	// frame. The output stream reads its rows the same way before its headers.
	events, err := c.eng.EventsAfter(r.Context(), lastID)
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	lastSeen, sawRow, err := c.replayStream(w, flusher, lastID, snapshot, events)
	if err != nil {
		return
	}

	// A cursor at or above the journal's last seq has nothing to replay, and
	// the guard below would then drop every live frame until the journal
	// reached that seq. The usual shape is a tab that outlived the journal it
	// read — chiefd restarted on a fresh file. Unclamped, the page — whose
	// polls a connected stream suspends (SPEC-047 M10) — shows a frozen board
	// forever. Clamp the guard to the hub cursor, taken here under the hub lock:
	// the fan-out advances that cursor in the same critical section that queues
	// a row, so every row this stream has not been queued yet sits above it and
	// passes the guard. The replay stays empty.
	//
	// The clamp is gated on the replay finding no row above the cursor: a legal
	// cursor below the journal's tail must resume from its own seq (SPEC-047
	// M1, AC2), and the hub cursor lags the journal by up to one tick, so
	// clamping unconditionally would replay rows the client already saw.
	if !sawRow && lastSeen > snapshot {
		if cursor := hub.tailCursor(); cursor < lastSeen {
			lastSeen = cursor
		}
	}

	// The live tail: frames the fan-out queued above lastSeen, the heartbeat
	// on the Chief's clock, and the two ends of M8 — the request context and
	// the Chief's base context.
	ticker := time.NewTicker(hub.interval())
	defer ticker.Stop()
	// The idle clock starts here, after the replay wrote its last frame, so the
	// first heartbeat measures 15 s of real idle and not the replay's length.
	idle := c.now()
	base := c.baseContext()
	for {
		select {
		case fr := <-cl.frames:
			// The monotonic guard: the live tail owns (snapshot, ∞), so a row
			// at or below what this stream already wrote is a duplicate of the
			// replay and drops here.
			if fr.id > lastSeen {
				if err := writeSSEFrame(w, flusher, fr.id, fr.data); err != nil {
					return
				}
				lastSeen = fr.id
				idle = c.now()
			}
		case <-ticker.C:
			if c.now().Sub(idle) >= streamHeartbeatIdle {
				if err := writeSSEComment(w, flusher, streamPing); err != nil {
					return
				}
				idle = c.now()
			}
		case <-r.Context().Done():
			return
		case <-base.Done():
			return
		}
		if hub.overflowed(cl) {
			// The slow-consumer ruling: end the stream on its next wake. The
			// client reconnects with the last id it read and replays the rest
			// exactly once, so the queue's ceiling drops nothing silently.
			return
		}
	}
}

// replayStream emits every in-scope row of events up to the snapshot the
// registry took, and returns the highest seq it emitted. Rows above the
// snapshot belong to the live tail, which drops anything at or below lastSeen.
// The second result says the journal held a row above lastID at all.
//
// The rows arrive read: apiStream reads them before it writes the headers, so
// a failed read is a refusal with no stream byte in it (SPEC-044 CDT-808 AC7).
func (c *Chief) replayStream(w io.Writer, f http.Flusher,
	lastID, snapshot int64, events []journal.Event) (int64, bool, error) {
	// sawRow says the journal holds a row above the cursor. It is what tells
	// apiStream that a cursor with nothing to replay sits beyond the journal,
	// rather than above rows that are waiting for it.
	sawRow := len(events) > 0
	last := lastID
	for _, ev := range events {
		if ev.Seq > snapshot {
			break
		}
		if !streamKinds[ev.Kind] {
			continue
		}
		if err := emitStream(w, f, ev); err != nil {
			return last, sawRow, err
		}
		if ev.Seq > last {
			last = ev.Seq
		}
	}
	return last, sawRow, nil
}

// streamSessionEvent is the event name of the transcript's session boundary
// frame (SPEC-047 M4). The page listens for it by name and refetches its tail.
const streamSessionEvent = "session"

// outputLineFrame is one transcript line's data document (SPEC-047 M3).
type outputLineFrame struct {
	Line string `json:"line"`
}

// stampGrokOutputFrames clocks line data after the raw reader has produced its
// byte-offset frames. The cursor still indexes the untouched transcript.
func stampGrokOutputFrames(frames []outputEvent, path string) {
	stampGrokOutputFramesIncremental(frames, path)
}

// outputSessionFrame is the session boundary's data document (SPEC-047 M4).
type outputSessionFrame struct {
	SessionID string `json:"session_id"`
}

// outputEvent is one frame the output stream writes: the byte offset that names
// the frame's line boundary, its data document, and an event name for the one
// frame that needs one.
type outputEvent struct {
	name string
	id   int64
	data []byte
}

// write sends the frame through the shared SSE writer, so the journal stream
// and the output stream share one frame path.
func (e outputEvent) write(w io.Writer, f http.Flusher) error {
	if e.name == "" {
		return writeSSEFrame(w, f, e.id, e.data)
	}
	return writeSSENamedEvent(w, f, e.name, e.id, e.data)
}

// writeSSENamedEvent writes one frame that carries an event name and flushes
// it. writeSSEFrame covers the unnamed id/data frames; the session boundary
// needs a name, so the page's EventSource listener sees it as an event and not
// as a message (SPEC-047 M4).
func writeSSENamedEvent(w io.Writer, f http.Flusher, event string, id int64, data []byte) error {
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", id, event, data); err != nil {
		return err
	}
	f.Flush()
	return nil
}

// outputReader is one output stream client's tail of one run's transcript
// (SPEC-047 M3): the byte cursor, the bytes it has read but not yet seen a
// newline after, and the journaled session and transcript file the cursor
// indexes into. A byte offset means nothing outside the file it was taken
// from, which is why curFile travels with it.
type outputReader struct {
	offset  int64
	partial []byte
	session string
	curFile string

	// clientSeek marks a cursor the client supplied, which has seen no byte
	// this stream emitted. Rulings b3 and b4 turn on that difference: a cursor
	// beyond EOF from a client jumps to EOF, while a file that shrinks under a
	// cursor this stream wrote is a rewritten file.
	clientSeek bool
}

// follow advances the reader over one transcript and returns the frames the
// advance produced. An absent, unopenable, or empty transcript produces no
// frame and no error: the stream idles and keeps ticking, and the file may
// appear later (ruling b2, the same shape as the tail's empty result).
func (o *outputReader) follow(path, sessionID string) []outputEvent {
	var out []outputEvent
	switch {
	case o.session == "":
		// The session the stream starts on is not a boundary: the client has
		// seen no byte of it, so the first frames carry this file's offsets.
	case sessionID != "" && sessionID != o.session:
		// M4: a takeover or a repair started a new host session.
		out = append(out, o.boundary(sessionID))
	case path != "" && o.curFile != "" && path != o.curFile:
		// The cursor's file is gone: bytes at a new path are a rewritten
		// transcript, which ruling b4 reads as boundary-equivalent.
		out = append(out, o.boundary(sessionID))
	}
	if sessionID != "" {
		o.session = sessionID
	}
	o.curFile = path
	if path == "" {
		return out
	}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return out
	}
	size := info.Size()
	switch {
	case o.clientSeek:
		// Ruling b3: a client cursor beyond EOF jumps to EOF and continues.
		// Clamping it to 0 would re-stream the whole transcript and duplicate
		// every line the client already has (AC5).
		o.clientSeek = false
		if size < o.offset {
			o.offset, o.partial = size, nil
		}
	case size < o.offset:
		// Ruling b4: the file shrank under a cursor this stream wrote, which
		// is indistinguishable from a rewritten file: boundary-equivalent.
		out = append(out, o.boundary(o.session))
	}
	return append(out, o.readThrough(f, size)...)
}

// boundary is the M4 frame: the stream names the session it moves to and
// restarts at offset 0 of that session's transcript. The frame's own id is 0 —
// the offset a resume from this frame must start at.
func (o *outputReader) boundary(sessionID string) outputEvent {
	// A struct of one string field cannot fail to marshal.
	data, _ := json.Marshal(outputSessionFrame{SessionID: sessionID})
	o.offset, o.partial, o.curFile = 0, nil, ""
	return outputEvent{name: streamSessionEvent, id: 0, data: data}
}

// readThrough reads from the cursor to size and turns every complete line into
// one frame. Bytes after the last newline stay in partial, so an offset never
// names a mid-line position and a partial line waits for its newline (M3); no
// byte is lost, because the next tick appends to the same partial.
func (o *outputReader) readThrough(f *os.File, size int64) []outputEvent {
	var out []outputEvent
	for o.offset < size {
		want := size - o.offset
		if want > OutputByteCap {
			// Ruling b9: OutputByteCap bounds one read chunk, never where the
			// stream starts.
			want = OutputByteCap
		}
		buf := make([]byte, want)
		n, err := f.ReadAt(buf, o.offset)
		if n <= 0 {
			// Nothing readable this tick — the idle shape. A read failure is
			// the tail's empty result: no frame, no end, no error, and the
			// cursor holds so the next tick reads the same bytes.
			_ = err
			return out
		}
		o.offset += int64(n)
		o.partial = append(o.partial, buf[:n]...)
		out = append(out, o.completeLines()...)
	}
	return out
}

// completeLines emits one frame per newline-terminated line in partial and
// keeps the rest. Each frame's id is the byte offset immediately after that
// line's newline (SPEC-047 M3).
func (o *outputReader) completeLines() []outputEvent {
	var out []outputEvent
	for {
		i := bytes.IndexByte(o.partial, '\n')
		if i < 0 {
			return out
		}
		line := string(o.partial[:i])
		o.partial = o.partial[i+1:]
		// A struct of one string field cannot fail to marshal.
		data, _ := json.Marshal(outputLineFrame{Line: line})
		// o.offset sits after every byte read so far, and len(partial) of them
		// trail this line's newline.
		out = append(out, outputEvent{id: o.offset - int64(len(o.partial)), data: data})
	}
}

// drainTerminal is a terminal run's last frames: the bytes to EOF, every
// complete line, and the final unterminated partial emitted exactly once
// (ruling b7 — M4 drains the remaining transcript bytes, so a newline that will
// never arrive does not hold the stream open). The last frame's id is the
// offset after the transcript's last byte.
func (o *outputReader) drainTerminal(path string) []outputEvent {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	out := o.readThrough(f, info.Size())
	if len(o.partial) == 0 {
		return out
	}
	// A struct of one string field cannot fail to marshal.
	data, _ := json.Marshal(outputLineFrame{Line: string(o.partial)})
	// offset already counts every byte read — the partial tail included — so it
	// is the offset after the transcript's last byte.
	o.partial = nil
	return append(out, outputEvent{id: o.offset, data: data})
}

// apiRunOutputStream serves GET /v1/runs/{runID}/output/stream: one run's host
// transcript as a server-sent-events feed of lines (SPEC-047 M3/M4, AC4/AC5).
//
// The cursor is a byte offset, and every id this endpoint emits is the offset
// immediately after one line's newline, so a resume from a cursor it emitted
// lands on a line boundary. Last-Event-ID is opaque: a client cursor mid-line
// is a client error, and the stream reads bytes from it verbatim, so the resume
// is byte-exact for every cursor it emitted (ruling b6).
//
// The journaled session id and the run state are re-read from the journal every
// tick — one Events query per tick feeds the state, host, and session folds —
// so a takeover that moves the run to a new host session is seen, and the
// stream never follows an in-memory capture (M4).
//
// OutputByteCap bounds one read chunk only; a transcript larger than it streams
// line-by-line from offset 0 (ruling b9). The client shares the Chief's one
// stream registry with GET /v1/stream — one cap (M6) and one shutdown sweep
// (M8) over both endpoints (ruling b8) — while the journal's fan-out serves
// only its own set, so no frame is ever queued for this client.
//
// The cap check precedes the run lookup, so at the cap an unknown run answers
// 503 before its 404: the refusal sheds load without a journal read.
func (c *Chief) apiRunOutputStream(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("runID")
	cursor, err := parseLastEventIDIn(r, "byte offset")
	if err != nil {
		writeError(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, fmt.Errorf(
			"chief: the response writer carries no http.Flusher, so the stream cannot flush"))
		return
	}
	// The cap is one ceiling over journal and output clients together, and it
	// is checked before the run lookup: at the cap an unknown run answers 503
	// before its 404, because the refusal sheds load with no journal read.
	hub := c.streamHub()
	cl, ok := hub.registerOutput()
	if !ok {
		writeError(w, fmt.Errorf("%w: %d open streams", ErrStreamCap, hub.clientCap()))
		return
	}
	defer hub.unregister(cl)

	// The run's rows are read before any byte: a run the journal holds no row
	// for answers 404, and that answer carries no stream byte (AC4).
	events, err := c.eng.Events(r.Context(), runID)
	if err != nil {
		writeError(w, err)
		return
	}
	if len(events) == 0 {
		writeError(w, fmt.Errorf("%w: %s", ErrUnknownRun, runID))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	rd := outputReader{offset: cursor, clientSeek: cursor > 0}
	ticker := time.NewTicker(hub.interval())
	defer ticker.Stop()
	base := c.baseContext()
	// The read that answered the 404 check is this tick's read: one journal
	// query per tick, none wasted at connect.
	pending := events
	idle := c.now()
	first := true
	for {
		rows := pending
		pending = nil
		if rows == nil {
			if rows, err = c.eng.Events(r.Context(), runID); err != nil {
				return
			}
		}
		state, err := journal.Replay(rows)
		if err != nil {
			return
		}
		host, _, _ := detailFold(rows)
		sessionID := SessionIDFromEvents(rows)
		path, _ := transcriptLocate(host, sessionID)

		frames := rd.follow(path, sessionID)
		terminal := state.IsTerminal()
		if terminal {
			frames = append(frames, rd.drainTerminal(path)...)
		}
		if host == hostadapter.HostGrok && len(frames) > 0 {
			stampGrokOutputFrames(frames, path)
		}
		for _, fr := range frames {
			if err := fr.write(w, flusher); err != nil {
				return
			}
		}
		if terminal {
			// M4: the transcript is drained and the run is over — the response
			// ends, and the registry slot goes with the deferred unregister.
			return
		}
		if first || len(frames) > 0 {
			// The heartbeat measures idle from the last byte this stream wrote,
			// not from the connect handshake (C2's D3 ruling).
			idle = c.now()
		}
		first = false

		select {
		case <-ticker.C:
			if c.now().Sub(idle) >= streamHeartbeatIdle {
				if err := writeSSEComment(w, flusher, streamPing); err != nil {
					return
				}
				idle = c.now()
			}
		case <-r.Context().Done():
			return
		case <-base.Done():
			return
		}
		if hub.overflowed(cl) {
			// failAll marks every client when a journal read fails, and a
			// client that stopped reading ends the same way (SPEC-047 M6).
			return
		}
	}
}
