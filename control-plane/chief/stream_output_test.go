package chief

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The C3 fixture shape: one grok-hosted run whose journal names a host session
// id, and the Grok transcript path that id resolves to. The path is spelled
// out here, so the endpoint is pinned against the layout the probe record
// names, not against the reader's own (output_test.go:282 is the precedent).
const (
	outputCwd     = "/home/malcolm/proj"
	outputSession = "01a1dead-0000-7000-8000-000000000001"
)

// useGrokRoots points the transcript seams at one fixture home and returns it.
func useGrokRoots(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	useTranscriptRoots(t, home, outputCwd)
	return home
}

// outputFanQuiesce is the grace a test gives the hub's tail fan after its
// context is cancelled: one tick in flight finishes its query, and that query
// touches the journal directory.
const outputFanQuiesce = 20 * time.Millisecond

// outputStreamChief is streamChief plus its server, with a cleanup that quenches
// the hub's tail fan before the test's journal directory is removed. A tick
// already in flight when the base context is cancelled completes its query, and
// the SQLite driver touches the journal directory inside it — after
// t.TempDir's RemoveAll has scanned the directory, so the removal answers
// "directory not empty". Cleanups run last-registered-first, so ordering this
// one before the server's puts it after srv.Close and before the temp dirs.
func outputStreamChief(t *testing.T, eng *journal.Engine, opts ...Option) (*Chief, *httptest.Server) {
	t.Helper()
	c, cancel := streamChief(t, eng, opts...)
	t.Cleanup(func() {
		cancel()
		awaitRegistry(t, c, 0)
		time.Sleep(outputFanQuiesce)
	})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return c, srv
}

// grokTranscriptPath is the Grok layout:
// ~/.grok/sessions/<url-encoded cwd>/<id>/chat_history.jsonl
func grokTranscriptPath(home, sessionID string) string {
	return filepath.Join(home, ".grok", "sessions", "%2Fhome%2Fmalcolm%2Fproj",
		sessionID, "chat_history.jsonl")
}

// outputStreamURL is the endpoint under test.
func outputStreamURL(runID string) string {
	return "/v1/runs/" + runID + "/output/stream"
}

// outputStreamResponse sends one GET on the run's output stream. A nil
// lastEventID sends no Last-Event-ID header; a pointer to "" sends the header
// with an empty value.
func outputStreamResponse(t *testing.T, srv *httptest.Server, runID string,
	lastEventID *string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+outputStreamURL(runID), nil)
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

// outputStreamReader splits an SSE body into frames.
//
// It is C2's streamReader (stream_test.go:88) with one change, which the
// terminal drain forced: a stream that ends in the same read as io.EOF carries
// its last frame's blank terminator in that read, so the terminator never
// arrives as a line of its own. A reader that reports the end before it
// flushes drops a frame the endpoint did write — the raw body carries it — so
// this reader flushes what it holds when the read reports the end.
type outputStreamReader struct {
	frames chan string
	ends   chan error
	end    error
	body   io.ReadCloser
}

func newOutputStreamReader(body io.ReadCloser) *outputStreamReader {
	r := &outputStreamReader{
		frames: make(chan string),
		ends:   make(chan error),
		body:   body,
	}
	go func() {
		br := bufio.NewReader(body)
		var b strings.Builder
		flush := func() {
			if b.Len() == 0 {
				return
			}
			r.frames <- b.String()
			b.Reset()
		}
		for {
			line, err := br.ReadString('\n')
			if trimmed := strings.TrimRight(line, "\r\n"); trimmed != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(trimmed)
			} else if strings.HasSuffix(line, "\n") {
				flush()
			}
			if err != nil {
				flush()
				r.end = err
				r.ends <- err
				return
			}
		}
	}()
	return r
}

// next returns the next frame, failing the test on an end or a stall.
func (r *outputStreamReader) next(t *testing.T) string {
	t.Helper()
	select {
	case f := <-r.frames:
		return f
	case err := <-r.ends:
		t.Fatalf("the stream ended before the frame: %v", err)
	case <-time.After(streamTimeout):
		t.Fatal("no stream frame arrived")
	}
	return ""
}

// awaitEnd reads every remaining frame and stops at the end.
func (r *outputStreamReader) awaitEnd(t *testing.T) {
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

// close is the client hanging up mid-flush.
func (r *outputStreamReader) close() { _ = r.body.Close() }

// openOutputStream opens the run's output stream and returns a reader of its
// frames, asserting the SSE response contract on the way.
func openOutputStream(t *testing.T, srv *httptest.Server, runID, lastEventID string) *outputStreamReader {
	t.Helper()
	var raw *string
	if lastEventID != "" {
		raw = &lastEventID
	}
	resp := outputStreamResponse(t, srv, runID, raw)
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return newOutputStreamReader(resp.Body)
}

// appendTranscript writes bytes at the end of one transcript, the way a host
// session appends its output.
func appendTranscript(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

// wantLineFrame is the frame one transcript line must arrive as: the byte
// offset after the line's newline as the id, the line text as the data
// document (SPEC-047 M3).
func wantLineFrame(id int64, line string) string {
	return fmt.Sprintf("id: %d\ndata: {\"line\":%q}", id, line)
}

// wantSessionFrame is the boundary frame of M4.
func wantSessionFrame(sessionID string) string {
	return fmt.Sprintf("id: 0\nevent: session\ndata: {\"session_id\":%q}", sessionID)
}

// assertNoFrame proves no frame arrives inside the window — the shape of an
// idle stream: no error, no end, no byte (SPEC-047 M3, ruling b2).
func assertNoFrame(t *testing.T, r *outputStreamReader, window time.Duration) {
	t.Helper()
	select {
	case f := <-r.frames:
		t.Fatalf("a frame arrived where none may: %q", f)
	case err := <-r.ends:
		t.Fatalf("the stream ended where it must stay open: %v", err)
	case <-time.After(window):
	}
}

// AC4: every complete transcript line reaches the stream as one frame whose id
// is the byte offset immediately after that line's newline, and new lines
// arrive as the host writes them.
func TestOutputStreamDeliversLinesWithinOnePollInterval(t *testing.T) {
	t.Run("complete lines arrive as the host writes them", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		seedHostedRun(t, eng, "r-out", "r-out", "grok", outputSession, "the premise")
		path := grokTranscriptPath(home, outputSession)
		writeFile(t, path, `{"line":1}`+"\n"+`{"line":2}`+"\n")

		r := openOutputStream(t, srv, "r-out", "")
		if got := r.next(t); got != wantLineFrame(11, `{"line":1}`) {
			t.Errorf("frame = %q, want %q", got, wantLineFrame(11, `{"line":1}`))
		}
		if got := r.next(t); got != wantLineFrame(22, `{"line":2}`) {
			t.Errorf("frame = %q, want %q", got, wantLineFrame(22, `{"line":2}`))
		}

		appendTranscript(t, path, `{"line":3}`+"\n")
		if got := r.next(t); got != wantLineFrame(33, `{"line":3}`) {
			t.Errorf("frame = %q, want %q", got, wantLineFrame(33, `{"line":3}`))
		}
	})

	// Ruling b2: an absent transcript is not an error and does not end the
	// stream — the stream idles, and a first line written after the stream
	// started still delivers.
	t.Run("transcript absent at connect appears late", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		seedHostedRun(t, eng, "r-late", "r-late", "grok", outputSession, "the premise")

		r := openOutputStream(t, srv, "r-late", "")
		assertNoFrame(t, r, 40*time.Millisecond)
		writeFile(t, grokTranscriptPath(home, outputSession), `{"line":1}`+"\n")
		if got := r.next(t); got != wantLineFrame(11, `{"line":1}`) {
			t.Errorf("frame = %q, want %q", got, wantLineFrame(11, `{"line":1}`))
		}
	})

	// Ruling b9: the 64 KiB figure is a per-read chunk bound, never a start
	// clamp — a transcript larger than it streams line-by-line from offset 0.
	t.Run("a transcript over the chunk bound streams from 0", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		seedHostedRun(t, eng, "r-big", "r-big", "grok", outputSession, "the premise")

		line := strings.Repeat("x", 1024)
		var b strings.Builder
		for i := 0; i < 200; i++ { // 200 KiB: three times OutputByteCap
			b.WriteString(line + "\n")
		}
		writeFile(t, grokTranscriptPath(home, outputSession), b.String())

		r := openOutputStream(t, srv, "r-big", "")
		for i := int64(1); i <= 3; i++ {
			want := wantLineFrame(i*1025, line)
			if got := r.next(t); got != want {
				t.Fatalf("frame %d = %.60q, want the frame at offset %d (the stream starts "+
					"at 0, never at size minus the chunk bound)", i, got, i*1025)
			}
		}
	})
}

// M3, ruling b1: a byte offset never lands mid-line. The half line is not a
// frame; when its newline arrives, one frame carries the whole line at the
// offset after that newline.
func TestOutputStreamPartialLineWaitsForItsNewline(t *testing.T) {
	eng := newEngine(t)
	home := useGrokRoots(t)
	_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	seedHostedRun(t, eng, "r-part", "r-part", "grok", outputSession, "the premise")
	path := grokTranscriptPath(home, outputSession)
	writeFile(t, path, "alpha\n")

	r := openOutputStream(t, srv, "r-part", "")
	if got := r.next(t); got != wantLineFrame(6, "alpha") {
		t.Fatalf("frame = %q, want %q", got, wantLineFrame(6, "alpha"))
	}

	appendTranscript(t, path, "partial")
	assertNoFrame(t, r, 40*time.Millisecond)

	appendTranscript(t, path, "rest\n")
	if got := r.next(t); got != wantLineFrame(18, "partialrest") {
		t.Errorf("frame = %q, want %q — the whole line at the offset after its newline",
			got, wantLineFrame(18, "partialrest"))
	}
}

// AC5: reconnecting with the last byte offset yields exactly the bytes after it
// — no duplicate line, no lost line — including lines written while the client
// was disconnected.
func TestOutputStreamResumeFromByteOffset(t *testing.T) {
	eng := newEngine(t)
	home := useGrokRoots(t)
	_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	seedHostedRun(t, eng, "r-resume", "r-resume", "grok", outputSession, "the premise")
	path := grokTranscriptPath(home, outputSession)
	writeFile(t, path, "one\ntwo\nthree\n")

	r := openOutputStream(t, srv, "r-resume", "")
	if got := r.next(t); got != wantLineFrame(4, "one") {
		t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
	}
	if got := r.next(t); got != wantLineFrame(8, "two") {
		t.Fatalf("frame = %q, want %q", got, wantLineFrame(8, "two"))
	}

	// The client hangs up at offset 8 and the host writes on.
	r.close()
	appendTranscript(t, path, "four\nfive\n")

	back := openOutputStream(t, srv, "r-resume", "8")
	want := []string{wantLineFrame(14, "three"), wantLineFrame(19, "four"), wantLineFrame(24, "five")}
	for i, w := range want {
		if got := back.next(t); got != w {
			t.Fatalf("resume frame %d = %q, want %q (exactly the bytes after 8)", i, got, w)
		}
	}

	// Ruling b3: a cursor beyond EOF jumps to EOF and continues. Clamping it to
	// 0 would re-stream the transcript and duplicate every line the client has.
	t.Run("a cursor beyond EOF continues at EOF", func(t *testing.T) {
		far := openOutputStream(t, srv, "r-resume", "99999")
		assertNoFrame(t, far, 40*time.Millisecond)
		appendTranscript(t, path, "six\n")
		if got := far.next(t); got != wantLineFrame(28, "six") {
			t.Errorf("frame = %q, want %q — new bytes stream from the EOF it jumped to",
				got, wantLineFrame(28, "six"))
		}
	})
}

// AC4: a run the journal holds no row for answers 404 before any stream byte,
// and a malformed cursor is refused the same way — no stream headers, no frame.
func TestOutputStreamUnknownRunIs404BeforeStreaming(t *testing.T) {
	eng := newEngine(t)
	useGrokRoots(t)
	_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))

	resp := outputStreamResponse(t, srv, "no-such-run", nil)
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d (%s), want 404", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "chief: unknown run") {
		t.Errorf("the 404 is not the typed refusal: %s", body)
	}
	if ct := resp.Header.Get("Content-Type"); ct == "text/event-stream" {
		t.Errorf("the 404 opened a stream: Content-Type = %q", ct)
	}
	if strings.Contains(string(body), "data:") {
		t.Errorf("the 404 carried stream bytes: %s", body)
	}

	// The cursor grammar is the journal stream's: a non-negative integer,
	// refused before any byte.
	for _, raw := range []string{"", "abc", "-1", "1.5"} {
		bad := raw
		resp := outputStreamResponse(t, srv, "no-such-run", &bad)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Last-Event-ID %q: status = %d (%s), want 400", raw, resp.StatusCode, body)
		}
		if !strings.Contains(string(body), "chief: invalid input") {
			t.Errorf("Last-Event-ID %q: refusal is not typed: %s", raw, body)
		}
		if strings.Contains(string(body), "data:") {
			t.Errorf("Last-Event-ID %q: the refusal carried stream bytes: %s", raw, body)
		}
	}
}

// AC4: halted:<reason> sets neither terminal status nor the end of the stream —
// the stream keeps following the transcript.
func TestOutputStreamHaltedDoesNotEnd(t *testing.T) {
	eng := newEngine(t)
	home := useGrokRoots(t)
	_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	seedHostedRun(t, eng, "r-halt", "r-halt", "grok", outputSession, "the premise")
	path := grokTranscriptPath(home, outputSession)
	writeFile(t, path, "one\n")

	r := openOutputStream(t, srv, "r-halt", "")
	if got := r.next(t); got != wantLineFrame(4, "one") {
		t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
	}

	ctx := context.Background()
	m := run.New(eng, "r-halt")
	st, err := m.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(ctx, st.Owner, st.Token, run.ReasonOperatorHalt, "the operator"); err != nil {
		t.Fatal(err)
	}

	assertNoFrame(t, r, 40*time.Millisecond)
	appendTranscript(t, path, "two\n")
	if got := r.next(t); got != wantLineFrame(8, "two") {
		t.Errorf("frame = %q, want %q — a halt does not end the stream",
			got, wantLineFrame(8, "two"))
	}
}

// AC4, ruling b7: completed and failed drain the remaining transcript bytes —
// the complete lines, then the final unterminated line exactly once — and end
// the stream.
func TestOutputStreamEndsAtTerminalState(t *testing.T) {
	for _, kind := range []string{"completed", "failed"} {
		t.Run("run_"+kind, func(t *testing.T) {
			eng := newEngine(t)
			home := useGrokRoots(t)
			_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
			runID := "r-" + kind
			seedHostedRun(t, eng, runID, runID, "grok", outputSession, "the premise")
			path := grokTranscriptPath(home, outputSession)
			writeFile(t, path, "one\n")

			r := openOutputStream(t, srv, runID, "")
			if got := r.next(t); got != wantLineFrame(4, "one") {
				t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
			}
			appendTranscript(t, path, "two\n")
			if got := r.next(t); got != wantLineFrame(8, "two") {
				t.Fatalf("frame = %q, want %q", got, wantLineFrame(8, "two"))
			}
			// The host's last line never gets its newline — the run is over, so
			// a newline is not coming (ruling b7).
			appendTranscript(t, path, "partial")
			assertNoFrame(t, r, 40*time.Millisecond)

			ctx := context.Background()
			m := run.New(eng, runID)
			st, err := m.State(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "failed" {
				if err := m.Fail(ctx, st.Owner, st.Token, "the run failed"); err != nil {
					t.Fatal(err)
				}
			} else if err := m.Complete(ctx, st.Owner, st.Token, nil, nil); err != nil {
				t.Fatal(err)
			}

			// The drain: the unterminated tail, exactly once, then the end.
			if got := r.next(t); got != wantLineFrame(15, "partial") {
				t.Fatalf("drain frame = %q, want %q", got, wantLineFrame(15, "partial"))
			}
			r.awaitEnd(t)
		})
	}

	// A run that is already terminal when the stream connects drains its whole
	// transcript and ends: the page's output pane reaches its final state.
	t.Run("already terminal at connect", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		seedHostedRun(t, eng, "r-done", "r-done", "grok", outputSession, "the premise")
		writeFile(t, grokTranscriptPath(home, outputSession), "one\ntail")
		ctx := context.Background()
		m := run.New(eng, "r-done")
		st, err := m.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Complete(ctx, st.Owner, st.Token, nil, nil); err != nil {
			t.Fatal(err)
		}

		r := openOutputStream(t, srv, "r-done", "")
		if got := r.next(t); got != wantLineFrame(4, "one") {
			t.Errorf("drain frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
		if got := r.next(t); got != wantLineFrame(8, "tail") {
			t.Errorf("drain frame = %q, want %q — the unterminated tail is flushed once, "+
				"at the offset after the transcript's last byte", got, wantLineFrame(8, "tail"))
		}
		r.awaitEnd(t)
	})
}

// M4: when the journaled session id changes, the stream emits the session
// boundary and continues at offset 0 of the new transcript.
func TestOutputStreamSessionChangeEmitsBoundaryAndResetsOffset(t *testing.T) {
	const secondSession = "01a1dead-0000-7000-8000-000000000002"

	eng := newEngine(t)
	home := useGrokRoots(t)
	c, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	seedHostedRun(t, eng, "r-sess", "r-sess", "grok", outputSession, "the premise")
	writeFile(t, grokTranscriptPath(home, outputSession), "one\n")

	r := openOutputStream(t, srv, "r-sess", "")
	if got := r.next(t); got != wantLineFrame(4, "one") {
		t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
	}

	// The takeover shape: a second agent.session row for the next attempt.
	appendSeededEffect(t, eng, "r-sess", agent.EffectSession,
		map[string]any{"session_id": secondSession, "attempt": 2}, "agent:session:r-sess#2")
	if got := r.next(t); got != wantSessionFrame(secondSession) {
		t.Fatalf("boundary frame = %q, want %q", got, wantSessionFrame(secondSession))
	}

	// Offsets restart at 0 of the new session's transcript, and the first line
	// of the new session arrives with its own offset.
	writeFile(t, grokTranscriptPath(home, secondSession), "new-first\n")
	if got := r.next(t); got != wantLineFrame(10, "new-first") {
		t.Errorf("frame = %q, want %q — offsets restart at 0 of the new transcript",
			got, wantLineFrame(10, "new-first"))
	}

	// Ruling b4: a shrink with NO session change is indistinguishable from a
	// rewritten file, so it is boundary-equivalent: the frame names the current
	// session and the stream restarts at 0.
	//
	// The transcript roots are package state, so the sub-test repoints them
	// only after this stream's handler has returned: unregister is the handler's
	// last act, so an empty registry is the edge that orders its reads before
	// the write.
	r.close()
	awaitRegistry(t, c, 0)
	t.Run("same session id, file shrinks", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		seedHostedRun(t, eng, "r-shrunk", "r-shrunk", "grok", outputSession, "the premise")
		path := grokTranscriptPath(home, outputSession)
		writeFile(t, path, "one\ntwo\n")

		r := openOutputStream(t, srv, "r-shrunk", "")
		if got := r.next(t); got != wantLineFrame(4, "one") {
			t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
		if got := r.next(t); got != wantLineFrame(8, "two") {
			t.Fatalf("frame = %q, want %q", got, wantLineFrame(8, "two"))
		}

		writeFile(t, path, "fresh\n")
		if got := r.next(t); got != wantSessionFrame(outputSession) {
			t.Fatalf("boundary frame = %q, want %q", got, wantSessionFrame(outputSession))
		}
		if got := r.next(t); got != wantLineFrame(6, "fresh") {
			t.Errorf("frame = %q, want %q — the stream restarts at 0 of the new file",
				got, wantLineFrame(6, "fresh"))
		}
	})
}

// M6/AC6/AC7/AC8, ruling b8: one registry over both endpoints. The heartbeat is
// the Chief's clock seam; the cap counts journal and output connections
// together; a terminal end releases its slot; shutdown ends every stream.
func TestOutputStreamHeartbeatAndCapShareTheHub(t *testing.T) {
	// AC6: one SSE comment per 15 s of the injected clock, no wall-clock wait.
	t.Run("heartbeat on the injected clock", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		_, srv := outputStreamChief(t, eng, WithNow(steppedClock(time.Second)),
			WithStreamPoll(5*time.Millisecond))
		seedHostedRun(t, eng, "r-ping", "r-ping", "grok", outputSession, "the premise")
		writeFile(t, grokTranscriptPath(home, outputSession), "one\n")

		r := openOutputStream(t, srv, "r-ping", "")
		if got := r.next(t); got != wantLineFrame(4, "one") {
			t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
		raw := r.next(t)
		f := parseSSEFrame(raw)
		if !f.comment {
			t.Fatalf("the idle frame is not a heartbeat comment: %q", raw)
		}
		if f.data != "ping" {
			t.Errorf("heartbeat = %q, want the : ping comment", f.data)
		}
	})

	// AC7: at the cap a new stream of EITHER endpoint answers 503 before any
	// byte, and every open stream is untouched.
	t.Run("the cap counts journal and output connections together", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		c, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		seedHostedRun(t, eng, "r-cap", "r-cap", "grok", outputSession, "the premise")
		writeFile(t, grokTranscriptPath(home, outputSession), "one\n")

		journalStreams := make([]*http.Response, DefaultStreamClientsCap)
		for i := range journalStreams {
			resp := streamResponse(t, srv, nil)
			// Every open stream needs its body closed at the sub-test's end:
			// srv.Close waits for the handlers, and a live stream has no end.
			t.Cleanup(func() { _ = resp.Body.Close() })
			journalStreams[i] = resp
		}
		awaitRegistry(t, c, DefaultStreamClientsCap)

		resp := outputStreamResponse(t, srv, "r-cap", nil)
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

		// Every open stream is untouched, and a released slot lets the output
		// stream in.
		journalStreams[0].Body.Close()
		awaitRegistry(t, c, DefaultStreamClientsCap-1)
		in := openOutputStream(t, srv, "r-cap", "")
		if got := in.next(t); got != wantLineFrame(4, "one") {
			t.Errorf("frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
	})

	// M6/AC7, ruling b8: one cap over both sets, proven from the output side.
	// Output clients alone fill the cap, and the overflow answer is the same
	// for a third output request and for a journal request.
	t.Run("the cap fills with output clients alone", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		c, srv := outputStreamChief(t, eng, WithStreamClientsCap(2),
			WithStreamPoll(5*time.Millisecond))
		// Three runs on one session: the two open streams fill the cap, and the
		// third proves the 503 is the cap and not an unknown run.
		for _, runID := range []string{"r-fill1", "r-fill2", "r-fill3"} {
			seedHostedRun(t, eng, runID, runID, "grok", outputSession, "the premise")
		}
		writeFile(t, grokTranscriptPath(home, outputSession), "one\n")

		first := openOutputStream(t, srv, "r-fill1", "")
		if got := first.next(t); got != wantLineFrame(4, "one") {
			t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
		second := openOutputStream(t, srv, "r-fill2", "")
		if got := second.next(t); got != wantLineFrame(4, "one") {
			t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
		awaitRegistry(t, c, 2)

		// The status code is read before the body, so a stream that is served
		// where a 503 is owed fails by assertion — never by a read timeout.
		over := outputStreamResponse(t, srv, "r-fill3", nil)
		if over.StatusCode != http.StatusServiceUnavailable {
			_ = over.Body.Close()
			t.Fatalf("third output stream status = %d, want 503 — the output set "+
				"takes no slot in the shared cap", over.StatusCode)
		}
		overBody, err := io.ReadAll(over.Body)
		if err != nil {
			t.Fatal(err)
		}
		_ = over.Body.Close()
		if ct := over.Header.Get("Content-Type"); ct == "text/event-stream" {
			t.Errorf("the 503 opened a stream: Content-Type = %q", ct)
		}
		if strings.Contains(string(overBody), "data:") {
			t.Errorf("the 503 carried stream bytes: %s", overBody)
		}

		// The journal side of the same cap answers the same way: the two output
		// clients occupy both slots of one registry.
		journalOver := streamResponse(t, srv, nil)
		if journalOver.StatusCode != http.StatusServiceUnavailable {
			_ = journalOver.Body.Close()
			t.Fatalf("journal stream status = %d, want 503 — the cap counted the "+
				"journal set alone", journalOver.StatusCode)
		}
		journalBody, err := io.ReadAll(journalOver.Body)
		if err != nil {
			t.Fatal(err)
		}
		_ = journalOver.Body.Close()
		if strings.Contains(string(journalBody), "data:") {
			t.Errorf("the journal 503 carried stream bytes: %s", journalBody)
		}

		if got := c.streamHub().count(); got != 2 {
			t.Errorf("the registry holds %d open streams, want 2 — the two output "+
				"clients", got)
		}
	})

	// M6: a stream that ends on its own — the terminal drain — releases its
	// slot, so a new stream of either kind fits.
	t.Run("a terminal end releases its slot", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		c, srv := outputStreamChief(t, eng, WithStreamClientsCap(2), WithStreamPoll(5*time.Millisecond))
		seedHostedRun(t, eng, "r-slot", "r-slot", "grok", outputSession, "the premise")
		writeFile(t, grokTranscriptPath(home, outputSession), "one\n")

		journalStream := openStream(t, srv, "")
		journalStream.next(t)
		r := openOutputStream(t, srv, "r-slot", "")
		if got := r.next(t); got != wantLineFrame(4, "one") {
			t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
		awaitRegistry(t, c, 2)

		ctx := context.Background()
		m := run.New(eng, "r-slot")
		st, err := m.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Complete(ctx, st.Owner, st.Token, nil, nil); err != nil {
			t.Fatal(err)
		}
		r.awaitEnd(t)
		awaitRegistry(t, c, 1)

		// The freed slot takes a journal stream: the cap is one ceiling over
		// both endpoints.
		second := openStream(t, srv, "")
		second.next(t)
		awaitRegistry(t, c, 2)
	})

	// AC8/M8: chief shutdown ends every stream of both endpoints and leaves the
	// registry empty.
	t.Run("chief shutdown ends every stream", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		c, cancel := streamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		// The same quiesce outputStreamChief registers: this sub-test drives the
		// shutdown seam itself.
		t.Cleanup(func() {
			cancel()
			awaitRegistry(t, c, 0)
			time.Sleep(outputFanQuiesce)
		})
		srv := httptest.NewServer(c.Handler())
		t.Cleanup(srv.Close)
		seedHostedRun(t, eng, "r-shut", "r-shut", "grok", outputSession, "the premise")
		writeFile(t, grokTranscriptPath(home, outputSession), "one\n")

		journalStream := openStream(t, srv, "")
		journalStream.next(t)
		out := openOutputStream(t, srv, "r-shut", "")
		if got := out.next(t); got != wantLineFrame(4, "one") {
			t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
		awaitRegistry(t, c, 2)

		cancel()
		out.awaitEnd(t)
		journalStream.awaitEnd(t)
		awaitRegistry(t, c, 0)
	})
}

// QA P2: an output client shares the hub's cap registry, never the journal
// fan-out's broadcast set. Its cursor is a byte offset, so a journal row has no
// frame for it; a client that sits in the broadcast set and never reads its
// queue overflows at row streamFrameBuffer+1, and the overflow guard severs the
// stream — the page's output pane died every ~256 journal rows.
//
// The main proof streams 300 rows of the emit set through the fan — more than
// one client's queue holds — with both endpoints open: the journal client
// receives every row and the transcript feed is untouched.
func TestOutputStreamSurvivesJournalFanOut(t *testing.T) {
	eng := newEngine(t)
	home := useGrokRoots(t)
	c, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))

	// The tail-read seam is installed before any client registers, so the count
	// is the fan's and no unsynchronized write races a running fan.
	hub := c.streamHub()
	var queries atomic.Int64
	inner := hub.query
	hub.query = func(ctx context.Context, after int64) ([]journal.Event, error) {
		queries.Add(1)
		return inner(ctx, after)
	}

	seedHostedRun(t, eng, "r-fan", "r-fan", "grok", outputSession, "the premise")
	path := grokTranscriptPath(home, outputSession)
	writeFile(t, path, "one\n")

	r := openOutputStream(t, srv, "r-fan", "")
	if got := r.next(t); got != wantLineFrame(4, "one") {
		t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
	}
	journalStream := openStream(t, srv, "")

	// The flood: 300 rows of the emit set in batches of 20, so the journal
	// client stays a live consumer and the fan-out keeps delivering. The rows
	// belong to a second run — a second run_started for r-fan would put an
	// illegal sequence in its journal, and a run whose Replay fails ends its
	// stream by design.
	const batches, perBatch = 15, 20
	for i := 0; i < batches; i++ {
		appendRows(t, eng, "r-fan-flood", perBatch)
		for k := 0; k < perBatch; k++ {
			if seq := journalStream.nextSeq(t); seq <= 0 {
				t.Fatalf("journal frame %d of batch %d carries id %d", k, i, seq)
			}
		}
	}
	if got := queries.Load(); got == 0 {
		t.Errorf("the tail poll ran %d queries with a journal client open, want at least 1", got)
	}
	if got := c.streamHub().count(); got != 2 {
		t.Errorf("registry = %d with both endpoints open, want 2", got)
	}

	// The transcript feed survived the whole fan-out.
	appendTranscript(t, path, "two\n")
	if got := r.next(t); got != wantLineFrame(8, "two") {
		t.Errorf("frame = %q, want %q — the journal fan-out severed the output stream",
			got, wantLineFrame(8, "two"))
	}

	// End both streams before the sub-test repoints the package's transcript
	// roots: unregister is a handler's last act, so an empty registry is the
	// edge that orders its reads before that write.
	journalStream.close()
	r.close()
	awaitRegistry(t, c, 0)

	// Ruling b8, other half: the fan lives under the journal set alone, so an
	// output viewer never queries the journal.
	t.Run("an output-only client starts no tail poll", func(t *testing.T) {
		eng := newEngine(t)
		home := useGrokRoots(t)
		c, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
		hub := c.streamHub()
		var queries atomic.Int64
		inner := hub.query
		hub.query = func(ctx context.Context, after int64) ([]journal.Event, error) {
			queries.Add(1)
			return inner(ctx, after)
		}
		seedHostedRun(t, eng, "r-fan-solo", "r-fan-solo", "grok", outputSession, "the premise")
		writeFile(t, grokTranscriptPath(home, outputSession), "one\n")

		r := openOutputStream(t, srv, "r-fan-solo", "")
		if got := r.next(t); got != wantLineFrame(4, "one") {
			t.Fatalf("frame = %q, want %q", got, wantLineFrame(4, "one"))
		}
		time.Sleep(4 * outputFanQuiesce)
		if got := queries.Load(); got != 0 {
			t.Errorf("the tail poll ran %d queries for an output-only client, want 0", got)
		}
		if got := c.streamHub().count(); got != 1 {
			t.Errorf("registry = %d, want 1 — the output client holds its slot", got)
		}
	})
}
