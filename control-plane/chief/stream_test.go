package chief

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// streamTimeout bounds one frame read. It is a deadlock guard, never a
// delivery budget: the AC1 proof is structural (the frame arrives through the
// stream's own channel), so no test measures a delivery latency.
const streamTimeout = 10 * time.Second

// streamChief builds a chief for the stream suite over the shared fixtures,
// under a base context the test cancels — the M8 shutdown seam. The options
// ride the same Option functions NewWithAdapter applies.
func streamChief(t *testing.T, eng *journal.Engine, opts ...Option) (*Chief, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "stream-run"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	WithBaseContext(ctx)(c)
	for _, o := range opts {
		o(c)
	}
	t.Cleanup(cancel)
	return c, cancel
}

// streamResponse sends one GET /v1/stream and hands the raw response back —
// the shape the 400 and 503 proofs read. A nil lastEventID sends no
// Last-Event-ID header; a pointer to "" sends the header with an empty value.
// The optional after value carries the first-connect query cursor.
func streamResponse(t *testing.T, srv *httptest.Server, lastEventID *string, after ...string) *http.Response {
	t.Helper()
	target := srv.URL + "/v1/stream"
	if len(after) > 0 {
		target += "?after=" + url.QueryEscape(after[0])
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	if lastEventID != nil {
		req.Header.Set("Last-Event-ID", *lastEventID)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// openStream opens GET /v1/stream and returns a reader of its frames. The SSE
// headers are asserted here, so every stream test proves the M1 response
// contract.
func openStream(t *testing.T, srv *httptest.Server, lastEventID string, after ...string) *streamReader {
	t.Helper()
	var raw *string
	if lastEventID != "" {
		raw = &lastEventID
	}
	resp := streamResponse(t, srv, raw, after...)
	// A refusal is named here, with the server's own cause: a test that reads
	// a refused stream must not report a bare EOF (SPEC-044 CDT-808 AC7).
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		t.Fatalf("GET /v1/stream answered %d, not a stream: %s",
			resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return newStreamReader(resp.Body)
}

// streamReader reads one SSE response frame by frame. A frame is the text
// between blank-line separators, so the ": ping" comment reads the same way as
// an id/data frame.
type streamReader struct {
	body   io.Closer
	frames chan string
	ends   chan error
	// end is the end-of-stream error, set before its send so a consumer that
	// drains ends reads it safely.
	end error
}

func newStreamReader(body io.ReadCloser) *streamReader {
	r := &streamReader{body: body, frames: make(chan string, 512), ends: make(chan error, 1)}
	go func() {
		br := bufio.NewReader(body)
		var b strings.Builder
		for {
			line, err := br.ReadString('\n')
			if trimmed := strings.TrimRight(line, "\r\n"); trimmed != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(trimmed)
			} else if strings.HasSuffix(line, "\n") {
				f := b.String()
				b.Reset()
				if f != "" {
					r.frames <- f
				}
			}
			if err != nil {
				r.end = err
				r.ends <- err
				return
			}
		}
	}()
	return r
}

// takeFrame returns a frame the reader has already queued. A stream that ends
// with its last frame queues the frame and the end together, and a select over
// the two channels picks at random — so every consumer of a stream that can
// END takes from the frame queue first, or a delivered frame reads as the end
// of the stream (SPEC-047 carry 1).
func (r *streamReader) takeFrame() (string, bool) {
	select {
	case f := <-r.frames:
		return f, true
	default:
		return "", false
	}
}

// next returns the next frame, failing the test on an end or a stall.
func (r *streamReader) next(t *testing.T) string {
	t.Helper()
	if f, ok := r.takeFrame(); ok {
		return f
	}
	select {
	case f := <-r.frames:
		return f
	case err := <-r.ends:
		// The last frame is queued before the end is sent, so an end that
		// wins the select can still have a delivered frame behind it.
		if f, ok := r.takeFrame(); ok {
			return f
		}
		// The end error and the frames that arrived first name the shape: 0
		// frames is a pre-frame end (SPEC-044 CDT-808 AC7).
		t.Fatalf("the stream ended before the frame: %v (%d frame(s) had arrived)",
			err, len(r.frames))
	case <-time.After(streamTimeout):
		t.Fatal("no stream frame arrived")
	}
	return ""
}

// nextSeq returns the next frame's id as a journal seq.
func (r *streamReader) nextSeq(t *testing.T) int64 {
	t.Helper()
	raw := r.next(t)
	f := parseSSEFrame(raw)
	if f.comment {
		t.Fatalf("a heartbeat comment arrived where a frame was due: %q", raw)
	}
	seq, err := strconv.ParseInt(f.id, 10, 64)
	if err != nil {
		t.Fatalf("frame id %q is not a journal seq: %v (%s)", f.id, err, raw)
	}
	return seq
}

// awaitEnd proves the stream ended, after any frames still in flight.
func (r *streamReader) awaitEnd(t *testing.T) {
	t.Helper()
	for {
		select {
		case <-r.frames:
		case <-r.ends:
			return
		case <-time.After(streamTimeout):
			t.Fatal("the stream stayed open")
		}
	}
}

// drain reads every remaining frame and stops at the end.
func (r *streamReader) drain(t *testing.T) []int64 {
	t.Helper()
	var out []int64
	for {
		f, ok := r.takeFrame()
		if !ok {
			select {
			case f = <-r.frames:
			case <-r.ends:
				return out
			case <-time.After(streamTimeout):
				t.Fatalf("the stream stalled after %d frames", len(out))
			}
		}
		seq, err := strconv.ParseInt(parseSSEFrame(f).id, 10, 64)
		if err != nil {
			t.Fatalf("frame id %q is not a journal seq: %v (%s)", parseSSEFrame(f).id, err, f)
		}
		out = append(out, seq)
	}
}

// nextSeqs reads exactly n frames.
func (r *streamReader) nextSeqs(t *testing.T, n int) []int64 {
	t.Helper()
	out := make([]int64, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, r.nextSeq(t))
	}
	return out
}

// endErr is the end-of-stream error. Read it after the stream ended: the
// channel receive that proved the end orders this read.
func (r *streamReader) endErr() error { return r.end }

// close is the client hanging up mid-flush.
func (r *streamReader) close() { _ = r.body.Close() }

// sseFrame is one parsed SSE frame.
type sseFrame struct {
	id      string
	data    string
	comment bool
}

func parseSSEFrame(raw string) sseFrame {
	f := sseFrame{}
	for _, line := range strings.Split(raw, "\n") {
		switch {
		case strings.HasPrefix(line, "id:"):
			f.id = strings.TrimSpace(line[len("id:"):])
		case strings.HasPrefix(line, "data:"):
			f.data = strings.TrimSpace(line[len("data:"):])
		case strings.HasPrefix(line, ":"):
			f.comment = true
			f.data = strings.TrimSpace(line[1:])
		}
	}
	return f
}

// appendRow journals one event and returns its seq.
func appendRow(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind,
	payload any) int64 {
	t.Helper()
	ev, err := journal.NewEvent(runID, kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	seq, err := eng.Append(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

// streamFloodBlob pads the burst rows so one frame is real work: rendering and
// queueing one frame for every open client outruns writing one, which is the
// slow consumer the queue's ceiling turns into a disconnect.
var streamFloodBlob = strings.Repeat("x", 1024)

// appendRows journals n in-scope events in one transaction and returns the
// first seq — the burst the boundary and slow-consumer proofs push live.
func appendRows(t *testing.T, eng *journal.Engine, runID string, n int) int64 {
	t.Helper()
	var first int64
	err := eng.Transact(context.Background(), func(tx *journal.Tx) error {
		for i := 0; i < n; i++ {
			ev, err := journal.NewEvent(runID, journal.KindRunStarted,
				map[string]any{"i": i, "blob": streamFloodBlob})
			if err != nil {
				return err
			}
			seq, err := tx.Append(context.Background(), ev)
			if err != nil {
				return err
			}
			if first == 0 {
				first = seq
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return first
}

// steppedClock is the injected clock of the heartbeat proof: every read moves
// the clock one step, so 15 s of idle arrives in 15 reads with no wall-clock
// wait (SPEC-047 M7).
func steppedClock(step time.Duration) func() time.Time {
	base := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	var n atomic.Int64
	return func() time.Time { return base.Add(time.Duration(n.Add(1)) * step) }
}

// AC1: every in-scope journal row reaches every connected client through the
// stream's own channel, with no client poll. An out-of-scope kind stays silent
// and only advances the cursor.
func TestStreamDeliversEachJournalRowToEveryClient(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	clients := []*streamReader{openStream(t, srv, ""), openStream(t, srv, "")}

	seq := appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"n": 1})
	for i, r := range clients {
		if got := r.nextSeq(t); got != seq {
			t.Errorf("client %d frame id = %d, want %d", i, got, seq)
		}
	}

	// heartbeat is outside the pinned emit set: silent, and it does not stop
	// the next in-scope row.
	appendRow(t, eng, "run-a", journal.KindHeartbeat, map[string]any{"n": 2})
	seq = appendRow(t, eng, "run-a", journal.KindRunCompleted, map[string]any{"n": 3})
	for i, r := range clients {
		if got := r.nextSeq(t); got != seq {
			t.Errorf("client %d frame id = %d, want %d — the out-of-scope row must "+
				"advance the cursor only", i, got, seq)
		}
	}
}

// AC2: every event carries id := the journal seq and the row's own kind, ts,
// run_id, and payload JSON — byte for byte.
func TestStreamEventCarriesSeqKindPayload(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	ev, err := journal.NewEvent("run-a", journal.KindRunClaimed,
		struct {
			Owner string `json:"owner"`
		}{Owner: "ic5"})
	if err != nil {
		t.Fatal(err)
	}
	seq, err := eng.Append(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}

	r := openStream(t, srv, "")
	got := r.next(t)
	want := fmt.Sprintf("id: %d\ndata: {\"seq\":%d,\"run_id\":\"run-a\",\"kind\":\"run_claimed\","+
		"\"ts\":%q,\"payload\":{\"owner\":\"ic5\"}}", seq, seq, ev.TS)
	if got != want {
		t.Errorf("frame =\n%s\nwant\n%s", got, want)
	}
}

// MUST AC2: Last-Event-ID and the first-connect after query resume from that
// seq — every in-scope row after it, in order, then the live tail. A reconnect
// header takes precedence over the original query.
func TestStreamLastEventIDResumesFromSeq(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header bool
		after  string
	}{
		{name: "Last-Event-ID", header: true},
		{name: "after query", after: "cursor"},
		{name: "reconnect precedence", header: true, after: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c, _ := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)

			var seqs []int64
			for i := 0; i < 5; i++ {
				seqs = append(seqs, appendRow(t, eng, fmt.Sprintf("run-%d", i),
					journal.KindRunClaimed, map[string]any{"i": i}))
			}

			cursor := strconv.FormatInt(seqs[2], 10)
			header := ""
			if tc.header {
				header = cursor
			}
			var after []string
			if tc.after == "cursor" {
				after = []string{cursor}
			} else if tc.after != "" {
				after = []string{tc.after}
			}
			r := openStream(t, srv, header, after...)
			for _, want := range seqs[3:] {
				if got := r.nextSeq(t); got != want {
					t.Fatalf("replayed frame id = %d, want %d (every row above the cursor)", got, want)
				}
			}
			live := appendRow(t, eng, "run-live", journal.KindRunStarted, map[string]any{"i": 9})
			if got := r.nextSeq(t); got != live {
				t.Fatalf("live frame id = %d, want %d", got, live)
			}
		})
	}
}

// A malformed cursor is a typed 400 on the existing ErrInvalid chain, answered
// before any stream byte. A missing header replays from seq 0.
func TestStreamRefusesAMalformedLastEventID(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": 1})

	for _, mode := range []string{"Last-Event-ID", "after query"} {
		for _, raw := range []string{"", "abc", "-1", "1.5", "7 8", "9223372036854775808"} {
			t.Run(fmt.Sprintf("%s:%q", mode, raw), func(t *testing.T) {
				var header *string
				var after []string
				if mode == "Last-Event-ID" {
					header = &raw
				} else {
					after = []string{raw}
				}
				resp := streamResponse(t, srv, header, after...)
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("status = %d (%s), want 400", resp.StatusCode, body)
				}
				if ct := resp.Header.Get("Content-Type"); ct == "text/event-stream" {
					t.Errorf("the refusal opened a stream: Content-Type = %q", ct)
				}
				if strings.Contains(string(body), "data:") {
					t.Errorf("the refusal carried stream bytes: %s", body)
				}
				if !strings.Contains(string(body), "chief: invalid input") {
					t.Errorf("the refusal is not the typed error: %s", body)
				}
			})
		}
	}

	// The missing header is the seq-0 cursor: the whole journal replays.
	r := openStream(t, srv, "")
	if r.nextSeq(t) != 1 {
		t.Errorf("a request with no Last-Event-ID must replay from seq 0")
	}
}

// AC3 (in-process half): replay and the live tail share one boundary, so a
// client that connects mid-burst sees every row above its cursor exactly once,
// in order — no gap, no duplicate.
func TestStreamReplayAndLiveShareOneBoundary(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithStreamPoll(time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	first := appendRows(t, eng, "run-a", 10)
	r := openStream(t, srv, "")

	// The second burst is live while the first is still replaying: the
	// register-before-replay snapshot is what keeps the seam exact.
	last := appendRows(t, eng, "run-a", 10) + 9

	var got []int64
	for len(got) < 20 {
		got = append(got, r.nextSeq(t))
	}
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("frame seqs %v are not ascending at index %d", got, i)
		}
	}
	if got[0] != first || got[len(got)-1] != last {
		t.Fatalf("frame seqs = %v, want exactly %d..%d (every row above the cursor, once)",
			got, first, last)
	}
}

// AC6: an idle stream writes one SSE comment per 15 s of the Chief's clock.
// The clock is the WithNow seam, so the comment arrives in 15 clock reads with
// no wall-clock wait.
func TestStreamsHeartbeatEveryFifteenSecondsOnInjectedClock(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithNow(steppedClock(time.Second)),
		WithStreamPoll(5*time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	raw := openStream(t, srv, "").next(t)
	f := parseSSEFrame(raw)
	if !f.comment {
		t.Fatalf("the first frame is not a heartbeat comment: %q", raw)
	}
	if f.data != "ping" {
		t.Errorf("heartbeat comment = %q, want the : ping comment", f.data)
	}
}

// M2: the live tail reads the journal on the injected interval, with one
// EventsAfter query per tick per hub serving every client.
func TestStreamTailPollUsesTheInjectedInterval(t *testing.T) {
	eng := newEngine(t)
	const poll = 40 * time.Millisecond
	c, _ := streamChief(t, eng, WithStreamPoll(poll))
	if got := c.streamHub().poll; got != poll {
		t.Fatalf("WithStreamPoll did not set the tail interval: %s", got)
	}

	var queries atomic.Int64
	hub := c.streamHub()
	hub.query = func(ctx context.Context, after int64) ([]journal.Event, error) {
		queries.Add(1)
		return eng.EventsAfter(ctx, after)
	}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	const clients = 3
	const rows = 5
	rs := make([]*streamReader, clients)
	for i := range rs {
		rs[i] = openStream(t, srv, "")
	}

	start := time.Now()
	before := queries.Load()
	for i := 0; i < rows; i++ {
		appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": i})
	}
	for i, r := range rs {
		for j := 0; j < rows; j++ {
			if r.nextSeq(t) == 0 {
				t.Fatalf("client %d row %d carried no seq", i, j)
			}
		}
	}
	elapsed := time.Since(start)

	// One query per tick: with three clients, a per-client tail poll issues
	// about clients times as many (SPEC-047 M2).
	ticks := int64(elapsed/poll) + 1
	if got := queries.Load() - before; got == 0 {
		t.Fatal("the tail poll issued no query — the injected interval is not the tick")
	} else if got > ticks+2 {
		t.Errorf("the tail poll issued %d queries in %s at the injected %s interval: want at "+
			"most one per %d tick", got, elapsed, poll, ticks)
	}
}

// awaitCursor waits for the hub's tail read to take every row through want —
// the point where the fan-out has finished pushing one burst at every client.
func awaitCursor(t *testing.T, c *Chief, want int64) {
	t.Helper()
	deadline := time.Now().Add(streamTimeout)
	for {
		got := c.streamHub().tailCursor()
		if got >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the tail cursor is at %d, want at least %d", got, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// assertSequential proves one frame run is exactly want..want+len(got)-1:
// ascending, contiguous, no duplicate, no gap.
func assertSequential(t *testing.T, want int64, got []int64) {
	t.Helper()
	for i, seq := range got {
		if seq != want+int64(i) {
			t.Fatalf("frame run %v is not the contiguous sequence from %d at index %d",
				got, want, i)
		}
	}
}

// awaitRegistry waits for the registry to hold want streams. A handler returns
// asynchronously — request disconnect included — so the count is read with a
// deadline.
func awaitRegistry(t *testing.T, c *Chief, want int) {
	t.Helper()
	deadline := time.Now().Add(streamTimeout)
	for {
		got := c.streamHub().count()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the registry holds %d open streams, want %d", got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// AC7: at the cap a new stream request answers 503 before any stream byte,
// every open stream is untouched, and a handler return releases its slot.
func TestStreamCapAnswers503AndLeavesOpenStreams(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithStreamClientsCap(2), WithStreamPoll(5*time.Millisecond))
	if got := c.streamHub().cap; got != 2 {
		t.Fatalf("WithStreamClientsCap did not set the cap: %d", got)
	}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": 0})

	open := []*streamReader{openStream(t, srv, ""), openStream(t, srv, "")}
	for _, r := range open {
		r.nextSeq(t)
	}
	awaitRegistry(t, c, 2)

	resp := streamResponse(t, srv, nil)
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("over-cap status = %d (%s), want 503", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct == "text/event-stream" {
		t.Errorf("the 503 opened a stream: Content-Type = %q", ct)
	}
	if strings.Contains(string(body), "data:") {
		t.Errorf("the 503 carried stream bytes: %s", body)
	}
	// The refusal is the JSON error envelope every other /v1 refusal gives
	// (writeError/statusOf), not a plain-text body.
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("the 503 Content-Type = %q, want the JSON error envelope", ct)
	}
	if !strings.Contains(string(body), "the stream registry is at its client cap") {
		t.Errorf("the 503 is not the typed refusal: %s", body)
	}

	// Every open stream is untouched: the next row reaches both.
	seq := appendRow(t, eng, "run-a", journal.KindRunCompleted, map[string]any{"i": 1})
	for i, r := range open {
		if got := r.nextSeq(t); got != seq {
			t.Errorf("open stream %d after the 503: frame id = %d, want %d", i, got, seq)
		}
	}

	// The registry releases the slot when a handler returns, so the cap counts
	// open streams and never a closed one.
	open[0].close()
	awaitRegistry(t, c, 1)
	r := openStream(t, srv, "")
	if got := r.nextSeq(t); got == 0 {
		t.Fatal("the freed slot served no stream")
	}
}

// AC8/M8: chief shutdown ends every open stream — the client sees the
// connection close — and the registry releases every slot, including the slot
// of a client that hangs up mid-flush.
func TestChiefShutdownClosesEveryStreamAndReleasesTheRegistry(t *testing.T) {
	eng := newEngine(t)
	c, cancel := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": 0})

	const open = 3
	rs := make([]*streamReader, open)
	for i := range rs {
		rs[i] = openStream(t, srv, "")
		rs[i].nextSeq(t)
	}
	awaitRegistry(t, c, open)

	cancel()
	for i, r := range rs {
		select {
		case <-r.ends:
		case <-time.After(streamTimeout):
			t.Fatalf("stream %d stayed open through chief shutdown", i)
		}
	}
	awaitRegistry(t, c, 0)

	// 50 connect/disconnect cycles: a client that hangs up mid-flush releases
	// its slot, so the registry never leaks.
	for i := 0; i < 50; i++ {
		r := openStream(t, srv, "")
		r.nextSeq(t)
		r.close()
	}
	awaitRegistry(t, c, 0)
}

// SPEC-044 CDT-808 AC7: a journal read that fails before the first frame is a
// refusal, never a 200 whose first byte is an EOF.
//
// This is flake 3's shape. Chief shutdown ends every stream (SPEC-047 M8), so
// a client that connects after the cancel lives on its replay, and two reads
// sit between the SSE headers and that first frame: the replay's EventsAfter,
// and the fan seed's EventsAfter whose failure startFanLocked swallowed and
// left the hub cursor at 0. Either one handed the client a 200, no frame, and
// an immediate EOF — the recorded `the stream ended before the frame: EOF` —
// with no cause anywhere. Both reads are pre-header now, so the answer is the
// JSON error envelope with zero stream bytes.
func TestStreamPreFrameJournalFailureRefusesBeforeAnyStreamByte(t *testing.T) {
	t.Run("the fan seed read fails", func(t *testing.T) {
		eng := newEngine(t)
		c, cancel := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		srv := httptest.NewServer(c.Handler())
		t.Cleanup(srv.Close)
		seq := appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": 0})

		// The hub's O(1) seed read fails, so the fan start seeds no cursor:
		// the hub cursor stays 0 while the journal holds row seq.
		hub := c.streamHub()
		hub.seed = func(context.Context) (int64, error) {
			return 0, errors.New("injected: database is locked")
		}
		cancel()

		resp := streamResponse(t, srv, nil)
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode == http.StatusOK {
			frames := newStreamReader(resp.Body).drain(t)
			t.Fatalf("the unseeded hub opened a stream: status 200, %d frames, row %d unsent — "+
				"the replay bound by the unseeded cursor writes nothing and the M8 wake closes the 200",
				len(frames), seq)
		}
		assertStreamRefusal(t, resp, http.StatusServiceUnavailable, "the stream journal read failed")
	})

	t.Run("the replay read fails", func(t *testing.T) {
		eng := newEngine(t)
		c, cancel := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		srv := httptest.NewServer(c.Handler())
		t.Cleanup(srv.Close)
		appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": 0})
		cancel()
		// The journal goes unreadable with the request in flight: both pre-frame
		// reads ride the same engine, so the refusal names the read that failed.
		if err := eng.Close(); err != nil {
			t.Fatal(err)
		}

		resp := streamResponse(t, srv, nil)
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode == http.StatusOK {
			frames := newStreamReader(resp.Body).drain(t)
			t.Fatalf("the failed replay read opened a stream: status 200, %d frames — "+
				"headers before the first fallible read leave the client an EOF", len(frames))
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("the refusal Content-Type = %q, want the JSON error envelope", ct)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "data:") {
			t.Errorf("the refusal carried stream bytes: %s", body)
		}
		if resp.StatusCode == http.StatusOK || resp.StatusCode < 400 {
			t.Errorf("the failed replay read answered %d, want a refusal", resp.StatusCode)
		}
	})
}

func TestStreamFanStartUsesHighWaterSeed(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithStreamPoll(time.Hour))
	hub := c.streamHub()
	var seedCalls, queryCalls atomic.Int64
	hub.seed = func(context.Context) (int64, error) {
		seedCalls.Add(1)
		return 41, nil
	}
	hub.query = func(context.Context, int64) ([]journal.Event, error) {
		queryCalls.Add(1)
		return nil, errors.New("the full journal read must not run at fan start")
	}

	cl, cursor, ok, err := hub.register()
	if err != nil || !ok {
		t.Fatalf("register() = ok %v, err %v", ok, err)
	}
	defer hub.unregister(cl)
	if seedCalls.Load() != 1 {
		t.Fatalf("fan seed calls = %d, want 1", seedCalls.Load())
	}
	if queryCalls.Load() != 0 {
		t.Fatalf("fan start decoded the journal with %d full reads", queryCalls.Load())
	}
	if cursor != 41 || hub.tailCursor() != 41 {
		t.Fatalf("fan cursor = %d/%d, want the MaxSeq seed 41", cursor, hub.tailCursor())
	}
}

// assertStreamRefusal proves a stream refusal is the JSON error envelope with
// no stream byte in it, and that its message names the cause.
func assertStreamRefusal(t *testing.T, resp *http.Response, want int, cause string) {
	t.Helper()
	if resp.StatusCode != want {
		t.Errorf("status = %d, want %d", resp.StatusCode, want)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want the JSON error envelope", ct)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "data:") {
		t.Errorf("the refusal carried stream bytes: %s", body)
	}
	if !strings.Contains(string(body), cause) {
		t.Errorf("the refusal does not name %q: %s", cause, body)
	}
}

// The slow-consumer ruling: a client whose 256-frame queue fills is
// disconnected, not silently trimmed. It saw a contiguous prefix with no gap,
// its stream ended, and its resume from the last id it read replays the rest
// exactly once.
func TestStreamSlowConsumerEndsTheStreamAndResumesExactlyOnce(t *testing.T) {
	eng := newEngine(t)
	const clients = 4
	c, _ := streamChief(t, eng, WithStreamClientsCap(clients), WithStreamPoll(5*time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	first := appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": 0})
	rs := make([]*streamReader, clients)
	for i := range rs {
		rs[i] = openStream(t, srv, "")
		if got := rs[i].nextSeq(t); got != first {
			t.Fatalf("client %d frame id = %d, want the replayed row %d", i, got, first)
		}
	}

	// Flood the live tail. One burst renders a frame for every client, so the
	// fan-out outruns every writer and each client's queue fills.
	const burst = 2000
	burstLast := appendRows(t, eng, "run-a", burst) + burst - 1
	awaitCursor(t, c, burstLast)

	var seen []int64
	for i, r := range rs {
		// The stream ends: the queue's ceiling is a disconnect, never a
		// silent trim. What the client did receive is a contiguous prefix.
		got := r.drain(t)
		assertSequential(t, first+1, got)
		last := first
		if len(got) > 0 {
			last = got[len(got)-1]
		}
		if last >= burstLast {
			t.Fatalf("client %d: the flood delivered every row (%d..%d): the queue never "+
				"overflowed, so the disconnect policy is unproven", i, first, last)
		}
		seen = append(seen, last)
	}
	awaitRegistry(t, c, 0)

	// Every client resumes from the last id it read and replays exactly the
	// rows it never saw, once each.
	for _, s := range seen {
		back := openStream(t, srv, strconv.FormatInt(s, 10))
		assertSequential(t, s+1, back.nextSeqs(t, int(burstLast-s)))
	}
}

// noFrameWithin proves no frame arrives in the window — the bounded probe the
// empty-replay and no-duplicate proofs need.
func (r *streamReader) noFrameWithin(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case f := <-r.frames:
		t.Fatalf("a frame arrived where none was due: %q", f)
	case err := <-r.ends:
		t.Fatalf("the stream ended where it must stay open: %v", err)
	case <-time.After(d):
	}
}

// A Last-Event-ID above every seq the journal carries is a tab that outlived
// the journal it read — chiefd restarted on a fresh file. The guard clamps to
// the hub cursor at the boundary, so the replay is empty and the live tail
// flows at once: the stream is never starved waiting for the journal to reach
// a seq it never had.
func TestStreamLastEventIDBeyondMaxResumesFromHead(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	first := appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": 0})
	max := appendRow(t, eng, "run-a", journal.KindRunCompleted, map[string]any{"i": 1})

	r := openStream(t, srv, strconv.FormatInt(max+99, 10))
	a := appendRow(t, eng, "run-a", journal.KindRunStarted, map[string]any{"i": 2})
	b := appendRow(t, eng, "run-a", journal.KindRunCompleted, map[string]any{"i": 3})

	// The replay is empty and the stream is not starved: rows arrive in order,
	// each once, up through the last row written. Where they start is the hub
	// cursor the clamp reads — the journal head before its first poll, the row
	// above the tail after one — and both are correct resumes.
	var got []int64
	for {
		seq := r.nextSeq(t)
		if seq > b {
			t.Fatalf("frame id = %d is past the last row written (%d): %v", seq, b, got)
		}
		got = append(got, seq)
		if seq == b {
			break
		}
	}
	assertSequential(t, got[0], got)
	if got[0] != first && got[0] != a {
		t.Fatalf("the stream resumed at %d, want the journal head (%d) or the first row "+
			"above the tail (%d)", got[0], first, a)
	}
	r.noFrameWithin(t, 100*time.Millisecond)
}

// Carry 1 (CDT-716-C4): a stream that ends with its last frame delivers that
// frame. The reader goroutine queues every frame and then the end, so a
// consumer that selects on the two channels at random reads a delivered frame
// as the end of the stream. The frame queue is the authority: a frame that is
// already in it is read before the end signal is honoured.
func TestStreamReaderDeliversEveryFrameOfAStreamThatEndsWithItsLastFrame(t *testing.T) {
	const first, second = "id: 4\ndata: A", "id: 8\ndata: B"
	r := newStreamReader(&singleReadBody{
		raw: []byte(first + "\n\n" + second + "\n\n"),
	})
	if got := r.next(t); got != first {
		t.Fatalf("frame = %q, want %q", got, first)
	}
	if got := r.next(t); got != second {
		t.Errorf("frame = %q, want %q — the stream ended on the frame the reader "+
			"already holds", got, second)
	}
	r.awaitEnd(t)
}

// singleReadBody is an SSE body that hands over every byte in one Read and
// reports io.EOF with it — the shape net/http gives a response whose last
// flush and end coalesce (chiefd's terminal drain and shutdown).
type singleReadBody struct {
	raw  []byte
	done bool
}

func (b *singleReadBody) Read(p []byte) (int, error) {
	if b.done {
		return 0, io.EOF
	}
	b.done = true
	return copy(p, b.raw), io.EOF
}

func (b *singleReadBody) Close() error { return nil }

// SPEC-044 CDT-731 AC4: the halt and its resume reach the page stream — both
// journal rows ride the stream's own channel with their payloads intact, so
// the board reflects the halt and the operator's resume without a reload
// (SPEC-047's stream contract, unchanged).
func TestStreamCarriesTheWorkflowHaltAndResumeRows(t *testing.T) {
	eng := newEngine(t)
	c, _ := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	r := openStream(t, srv, "")
	haltDetail := "the last autopilot card of ticket CDT-731 is a halt: bc=BC1 " +
		"(terminal autopilot card) gate=plan-approve rationale=approval-wait: the " +
		"plan asks for your approval before the implement wave"
	haltSeq := appendRow(t, eng, "run-parked", journal.KindRunHalted, journal.HaltPayload{
		Reason: "workflow_halt", Detail: haltDetail, RetryBudget: 0, RetryRemaining: 0,
	})
	// The halt row reaches the stream with the card's question intact — the
	// gate and the rationale the board words the reading from.
	haltFrame := r.next(t)
	haltID, err := strconv.ParseInt(parseSSEFrame(haltFrame).id, 10, 64)
	if err != nil {
		t.Fatalf("the halt frame carries no journal seq: %q (%v)", haltFrame, err)
	}
	if haltID != haltSeq {
		t.Fatalf("the halt frame id = %d, want %d", haltID, haltSeq)
	}
	for _, want := range []string{
		fmt.Sprintf(`"kind":"run_halted"`),
		fmt.Sprintf(`"seq":%d`, haltSeq),
		`"reason":"workflow_halt"`,
		`gate=plan-approve`,
		`rationale=approval-wait: the plan asks for your approval before the implement wave`,
	} {
		if !strings.Contains(haltFrame, want) {
			t.Errorf("the halt frame lacks %s\nframe: %s", want, haltFrame)
		}
	}

	resumeSeq := appendRow(t, eng, "run-parked", journal.KindRunResumed,
		journal.ResumePayload{Reason: "workflow_halt"})
	if got := r.nextSeq(t); got != resumeSeq {
		t.Fatalf("the resume frame id = %d, want %d", got, resumeSeq)
	}
	if resumeSeq <= haltSeq {
		t.Fatalf("resume seq %d does not follow the halt seq %d", resumeSeq, haltSeq)
	}
}
