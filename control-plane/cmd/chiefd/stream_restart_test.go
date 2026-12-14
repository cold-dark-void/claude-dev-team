package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	runmachine "github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// AC3 and AC4 of SPEC-047, proved where they are claimed: a real chiefd
// process on a temp journal, a live SSE client on /v1/stream, SIGTERM, a
// relaunch on the same file, and a reconnect from the client's own
// Last-Event-ID. Exactly-once across that boundary is the journal-cursor seed
// of chief/stream.go (CDT-732 P2) — a fresh process whose hub cursor starts at
// 0 queues the whole backlog at its first tick, which is a duplicate for every
// row the client already saw and an overflow past the frame buffer on a deep
// journal.
//
// The process mechanism is the package's own: TestMain turns this test binary
// into chiefd when CDT660_CHIEFD_ARGS carries the argv, so the child that
// takes SIGTERM runs cmd/chiefd.main. No build step, and no simulated signal.

// streamRowKinds is SPEC-047 M1's closed emit set, read from the consumer's
// side: the rows the feed may carry, and the rows the exactly-once
// comparison counts.
var streamRowKinds = map[journal.Kind]bool{
	journal.KindRunClaimed:   true,
	journal.KindLeaseAcquire: true,
	journal.KindRunStarted:   true,
	journal.KindStintStarted: true,
	journal.KindRunHalted:    true,
	journal.KindRunResumed:   true,
	journal.KindRunCompleted: true,
	journal.KindRunFailed:    true,
}

// chiefdWait bounds a child's start and its exit. The start covers the journal
// open and the bind; the exit covers the 5 s drain of srv.Shutdown plus slack.
const chiefdWait = 20 * time.Second

// freeLoopbackAddr returns an address the ephemeral allocator just released.
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// chiefdProc is a child process and the single consumer of its Wait. Every
// reader waits on done, which the reaper closes, so a SIGTERM that reaps the
// child never strands a cleanup that waits for the same exit (the killtest
// precedent gives its waited channel exactly one reader).
type chiefdProc struct {
	cmd  *exec.Cmd
	exit chan error
	done chan struct{}
	err  error
}

// exitedWithin reports whether the child has been reaped within the window.
func (p *chiefdProc) exitedWithin(within time.Duration) bool {
	select {
	case <-p.done:
		return true
	case <-time.After(within):
		return false
	}
}

// startChiefd spawns a real chiefd on db at addr. Readiness is the serving line
// on stdout and then a 200 from GET /v1/version — the API answers before the
// test opens a stream.
func startChiefd(t *testing.T, dir, db, addr, tag string) *chiefdProc {
	t.Helper()
	return startChiefdWithEnv(t, dir, db, addr, tag)
}

// startChiefdWithEnv is startChiefd with extra environment entries, appended
// after the fixed list so a caller can move a value it sets — the shim suite
// runs the takeover clock with a short stall limit (SPEC-044 CDT-829 AC6).
func startChiefdWithEnv(t *testing.T, dir, db, addr, tag string, extra ...string) *chiefdProc {
	t.Helper()
	out, err := os.Create(filepath.Join(dir, "chiefd-"+tag+".out"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	errLog, err := os.Create(filepath.Join(dir, "chiefd-"+tag+".err"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = errLog.Close() })

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(),
		helperArgsEnv+"=--addr\n"+addr+"\n--db\n"+db+"\n",
		"DEVTEAM_MROOT="+dir,
		"DEVTEAM_RUN_DB="+db,
		// A wide stall limit keeps the watcher off the runs this test drives:
		// the journal gains no row the exactly-once comparison did not write.
		"DEVTEAM_STALL_LIMIT=270",
	)
	cmd.Env = append(cmd.Env, extra...)
	cmd.Stdout, cmd.Stderr = out, errLog
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &chiefdProc{cmd: cmd, exit: make(chan error, 1), done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		p.exit <- p.err
		close(p.done)
	}()
	t.Cleanup(func() {
		if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
			_ = cmd.Process.Kill()
		}
		if !p.exitedWithin(chiefdWait) {
			t.Errorf("chiefd (%s) was never reaped", tag)
		}
		// A clean exit is the only failure here: a process killed by a signal
		// (the SIGTERM the test sends, the Kill the cleanup falls back to)
		// reports Exited() false.
		if p.err != nil && cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			t.Errorf("chiefd (%s) exited with %v\nstdout: %s\nstderr: %s",
				tag, p.err, read(t, out.Name()), read(t, errLog.Name()))
		}
	})

	stdout := waitForFile(t, out.Name(), "chief: serving", chiefdWait, cmd, p.exit)
	if strings.Contains(stdout, "panic") {
		t.Fatalf("chiefd served with a panic: %s", stdout)
	}
	deadline := time.Now().Add(chiefdWait)
	for {
		res, err := http.Get("http://" + addr + "/v1/version")
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return p
			}
			err = fmt.Errorf("status %d", res.StatusCode)
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("chiefd at %s never served GET /v1/version: %v\nstdout: %s\nstderr: %s",
				addr, err, read(t, out.Name()), read(t, errLog.Name()))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stopChiefd sends SIGTERM and returns how long the process took to exit.
func stopChiefd(t *testing.T, p *chiefdProc, within time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("SIGTERM: %v", err)
	}
	if !p.exitedWithin(within) {
		_ = p.cmd.Process.Kill()
		<-p.done
		t.Fatalf("chiefd did not exit within %s of SIGTERM", within)
		return 0
	}
	return time.Since(start)
}

// journalFeed is an SSE client of GET /v1/stream. It parses every frame's id —
// the journal seq — and hands the seqs to the test. A frame already queued is
// read before the end signal is honoured, so a stream that ends with its last
// frame delivers that frame (SPEC-047 carry 1).
type journalFeed struct {
	seqs chan int64
	ends chan error
	body io.ReadCloser
}

func openJournalFeed(t *testing.T, addr, lastEventID string) *journalFeed {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/v1/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s/v1/stream: %v", addr, err)
	}
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(res.Body)
		res.Body.Close()
		t.Fatalf("GET %s/v1/stream = %d %s, want 200", addr, res.StatusCode, raw)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("the stream's Content-Type = %q, want text/event-stream", ct)
	}
	f := &journalFeed{
		seqs: make(chan int64, 8192),
		ends: make(chan error, 1),
		body: res.Body,
	}
	t.Cleanup(func() { _ = f.body.Close() })
	go func() {
		br := bufio.NewReader(res.Body)
		var id int64
		for {
			line, err := br.ReadString('\n')
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				if strings.HasSuffix(line, "\n") && id != 0 {
					f.seqs <- id
					id = 0
				}
			} else if seq, ok := strings.CutPrefix(trimmed, "id: "); ok {
				id, _ = strconv.ParseInt(seq, 10, 64)
			}
			if err != nil {
				if id != 0 {
					f.seqs <- id
				}
				f.ends <- err
				return
			}
		}
	}()
	return f
}

// takeSeq returns a seq the feed already holds.
func (f *journalFeed) takeSeq() (int64, bool) {
	select {
	case s := <-f.seqs:
		return s, true
	default:
		return 0, false
	}
}

// collect drains every seq that arrives within the window, stopping at the end
// of the stream.
func (f *journalFeed) collect(t *testing.T, within time.Duration) []int64 {
	t.Helper()
	var out []int64
	deadline := time.After(within)
	for {
		if s, ok := f.takeSeq(); ok {
			out = append(out, s)
			continue
		}
		select {
		case s := <-f.seqs:
			out = append(out, s)
		case <-f.ends:
			return out
		case <-deadline:
			return out
		}
	}
}

// ended returns the error that ended the stream, and false while it is open.
// It is goroutine-safe, so a watcher can start before the signal that ends the
// stream and measure the drain.
func (f *journalFeed) ended(within time.Duration) (error, bool) {
	select {
	case err := <-f.ends:
		return err, true
	case <-time.After(within):
		return nil, false
	}
}

// awaitEnd returns the error that ended the stream, failing the test when it is
// still open within the window.
func (f *journalFeed) awaitEnd(t *testing.T, within time.Duration) error {
	t.Helper()
	err, ok := f.ended(within)
	if !ok {
		t.Fatal("the stream stayed open")
	}
	return err
}

// openStreamJournal opens the journal file the child serves. The open is WAL
// with the busy timeout, so the test process and chiefd are two processes on
// the one file (ADR 0001 § Cost 3).
func openStreamJournal(t *testing.T, db string) *journal.Engine {
	t.Helper()
	eng, err := journal.OpenPath(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

// claimStart writes a run's Claim and Start rows from this process: the state
// machine is the only writer of those kinds, so every row this test adds is one
// the feed is bound to carry.
func claimStart(t *testing.T, eng *journal.Engine, runID, owner string) {
	t.Helper()
	ctx := context.Background()
	m := runmachine.New(eng, runID)
	token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
}

// stints writes n stint_started rows on a started run — the cheap in-scope row,
// one per call, for a backlog deep past the frame buffer.
func stints(t *testing.T, eng *journal.Engine, runID, owner string, n int) {
	t.Helper()
	ctx := context.Background()
	m := runmachine.New(eng, runID)
	st, err := m.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := m.Stint(ctx, st.Owner, st.Token, fmt.Sprintf("s%d", i)); err != nil {
			t.Fatal(err)
		}
	}
}

// streamSeqs is the ground truth: every in-scope seq in the journal, ascending.
func streamSeqs(t *testing.T, eng *journal.Engine) []int64 {
	t.Helper()
	rows, err := eng.EventsAfter(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, r := range rows {
		if streamRowKinds[r.Kind] {
			out = append(out, r.Seq)
		}
	}
	return out
}

// seqsAbove trims a seq list to the rows strictly above a cursor.
func seqsAbove(want []int64, above int64) []int64 {
	var out []int64
	for _, s := range want {
		if s > above {
			out = append(out, s)
		}
	}
	return out
}

// assertExactlyOnce pins the AC3 contract on one received list: every in-scope
// row above the cursor, in order, once — no gap, no duplicate, nothing at or
// below the cursor, and no frame that the journal does not hold.
func assertExactlyOnce(t *testing.T, got, want []int64, cursor int64) {
	t.Helper()
	t.Logf("exactly-once: %d frames received above cursor %d, the journal offers %d rows there (%v)",
		len(got), cursor, len(want), want)
	if len(got) == 0 {
		t.Fatalf("the stream carried no frame above the cursor %d: want %v", cursor, want)
	}
	for i, s := range got {
		if s <= cursor {
			t.Fatalf("frame %d is at %d, at or below the reconnect cursor %d — the stream "+
				"re-delivered rows the client already had", i, s, cursor)
		}
		if i > 0 && s <= got[i-1] {
			t.Fatalf("frame %d is %d after %d: the frames are not ascending, so a row "+
				"arrived twice or out of order", i, s, got[i-1])
		}
	}
	if got[len(got)-1] != want[len(want)-1] {
		t.Fatalf("the stream stopped at %d, want the journal's last in-scope row %d — "+
			"rows were lost across the restart", got[len(got)-1], want[len(want)-1])
	}
	wantSet := map[int64]bool{}
	for _, s := range want {
		wantSet[s] = true
	}
	seen := map[int64]int{}
	for _, s := range got {
		seen[s]++
	}
	for s, n := range seen {
		if n > 1 {
			t.Fatalf("seq %d arrived %d times, want once", s, n)
		}
		if !wantSet[s] {
			t.Fatalf("seq %d is not an in-scope row above the cursor: the feed carried a "+
				"row the journal does not offer", s)
		}
	}
	missing := []int64{}
	for _, s := range want {
		if seen[s] == 0 {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("the stream lost %d of %d rows above the cursor, first missing %d — "+
			"a gap at the replay/live boundary", len(missing), len(want), missing[0])
	}
}

// AC3: a client that reconnects to a restarted chiefd on the same journal
// resumes with no loss and no duplicate, across the replay/live boundary of
// the new process (SPEC-047 AC3, M8).
func TestStreamResumeAcrossChiefdRestart(t *testing.T) {
	const owner = "restart-owner"

	// AC3 + M8 (PM b2): rows before the connect, rows during the stream, rows
	// while the process is down. The client reconnects with its own cursor and
	// sees each of them exactly once.
	t.Run("a client reconnects after SIGTERM and sees every row once", func(t *testing.T) {
		dir := t.TempDir()
		db := filepath.Join(dir, "run.db")
		eng := openStreamJournal(t, db)
		claimStart(t, eng, "r-before", owner)

		addr := freeLoopbackAddr(t)
		proc := startChiefd(t, dir, db, addr, "first")
		feed := openJournalFeed(t, addr, "")
		before := feed.collect(t, 2*time.Second)
		if len(before) == 0 {
			t.Fatal("a fresh client received no frame — the full replay (0, tail] is missing")
		}

		claimStart(t, eng, "r-live", owner)
		stints(t, eng, "r-before", owner, 2)
		live := feed.collect(t, 2*time.Second)
		got := append(before, live...)
		cursor := got[len(got)-1]
		if len(live) == 0 {
			t.Fatal("the open stream carried no live row — the tail poll is not pushing")
		}

		// M8/AC4: SIGTERM ends every open stream, and the process exits inside
		// the 5 s drain srv.Shutdown is given. The watcher starts before the
		// signal, so it measures the drain, not the read.
		type endAt struct {
			err error
			at  time.Time
		}
		sawEnd := make(chan endAt, 1)
		go func() {
			err, _ := feed.ended(chiefdWait)
			sawEnd <- endAt{err: err, at: time.Now()}
		}()
		sigAt := time.Now()
		exited := stopChiefd(t, proc, chiefdWait)
		ended := <-sawEnd
		if ended.err == nil {
			t.Fatal("the open SSE body stayed open across the shutdown (M8)")
		}
		if ended.err != io.EOF && ended.err != io.ErrUnexpectedEOF {
			t.Errorf("the stream ended with %v, want the connection close", ended.err)
		}
		if took := ended.at.Sub(sigAt); took > 6*time.Second {
			t.Errorf("the open stream ended %s after SIGTERM, want inside the 5 s drain", took)
		}
		if exited > 6*time.Second {
			t.Errorf("chiefd exited %s after SIGTERM, want inside the 5 s drain", exited)
		}
		t.Logf("M8: the open stream ended %s after SIGTERM and chiefd exited %s after it",
			ended.at.Sub(sigAt), exited)

		claimStart(t, eng, "r-down", owner)
		stints(t, eng, "r-down", owner, 2)

		_ = startChiefd(t, dir, db, addr, "second")
		want := seqsAbove(streamSeqs(t, eng), cursor)
		if len(want) == 0 {
			t.Fatal("the journal gained no in-scope row while chiefd was down")
		}
		back := openJournalFeed(t, addr, strconv.FormatInt(cursor, 10))
		resumed := back.collect(t, 3*time.Second)
		assertExactlyOnce(t, resumed, want, cursor)
	})

	// PM b6 (the proof's bite): the backlog this test appends while the process
	// is down runs past the fan's frame buffer. A fresh hub that seeds its
	// cursor at the journal tail replays (cursor, tail] and nothing else; a
	// fresh hub that starts at 0 queues the whole journal at its first tick, so
	// the client re-receives rows below its cursor and the queue overflows.
	t.Run("a backlog deeper than the frame buffer resumes without duplication", func(t *testing.T) {
		dir := t.TempDir()
		db := filepath.Join(dir, "run.db")
		eng := openStreamJournal(t, db)
		claimStart(t, eng, "r-deep", owner)

		addr := freeLoopbackAddr(t)
		proc := startChiefd(t, dir, db, addr, "first")
		feed := openJournalFeed(t, addr, "")
		got := feed.collect(t, 2*time.Second)
		if len(got) == 0 {
			t.Fatal("a fresh client received no frame")
		}
		cursor := got[len(got)-1]
		stopChiefd(t, proc, chiefdWait)

		stints(t, eng, "r-deep", owner, 400)

		_ = startChiefd(t, dir, db, addr, "second")

		want := seqsAbove(streamSeqs(t, eng), cursor)
		if len(want) < 400 {
			t.Fatalf("the journal holds %d in-scope rows above the cursor, want the "+
				"backlog past the frame buffer", len(want))
		}
		back := openJournalFeed(t, addr, strconv.FormatInt(cursor, 10))
		resumed := back.collect(t, 5*time.Second)
		assertExactlyOnce(t, resumed, want, cursor)
	})

	// Carry 5 (PM b1, C2's clamp across a real process boundary): a tab that
	// outlived the journal it read — chiefd restarted on a fresh file — carries
	// a cursor above every seq. The stream is not starved: the clamp puts it at
	// the head and the next row arrives.
	t.Run("a cursor above a fresh journal resumes at the head", func(t *testing.T) {
		dir := t.TempDir()
		db := filepath.Join(dir, "run.db")
		eng := openStreamJournal(t, db)
		claimStart(t, eng, "r-fresh", owner)
		last := streamSeqs(t, eng)

		addr := freeLoopbackAddr(t)
		_ = startChiefd(t, dir, db, addr, "fresh")
		feed := openJournalFeed(t, addr, strconv.FormatInt(last[len(last)-1]+9999, 10))
		stints(t, eng, "r-fresh", owner, 1)
		got := feed.collect(t, 3*time.Second)
		if len(got) == 0 {
			t.Fatal("the stream starved: a cursor above the journal must resume at the head")
		}
		for _, s := range got {
			if s <= last[len(last)-1] {
				t.Fatalf("frame %d is at or below the cursor: the clamp did not place the "+
					"stream at the head", s)
			}
		}
	})

	// PM b1 (ruling 4): the kill lands between commits. The journal keeps one
	// seq per row in ascending order and every payload parses, and the frames
	// the client received are an ascending prefix of that record — no torn row
	// reaches the feed.
	t.Run("the kill leaves no torn row and the frames stay monotonic", func(t *testing.T) {
		dir := t.TempDir()
		db := filepath.Join(dir, "run.db")
		eng := openStreamJournal(t, db)
		claimStart(t, eng, "r-kill", owner)

		addr := freeLoopbackAddr(t)
		proc := startChiefd(t, dir, db, addr, "first")
		feed := openJournalFeed(t, addr, "")
		got := feed.collect(t, 1500*time.Millisecond)
		stints(t, eng, "r-kill", owner, 20)
		got = append(got, feed.collect(t, 1500*time.Millisecond)...)
		stopChiefd(t, proc, chiefdWait)

		rows, err := eng.EventsAfter(context.Background(), 0)
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range rows {
			if r.Seq != int64(i+1) {
				t.Fatalf("row %d carries seq %d: the journal's seq is not contiguous, so "+
					"the kill tore a row", i, r.Seq)
			}
			if len(r.Payload) == 0 || !isValidJSON(r.Payload) {
				t.Fatalf("row %d carries the payload %s: the kill tore a row", r.Seq, r.Payload)
			}
		}
		for i := 1; i < len(got); i++ {
			if got[i] <= got[i-1] {
				t.Fatalf("frames %v are not ascending at %d", got, i)
			}
			if got[i] > int64(len(rows)) {
				t.Fatalf("frame %d names seq %d, past the journal's %d rows", i, got[i], len(rows))
			}
		}
	})
}

// isValidJSON reports whether raw parses, which is the torn-row test a payload
// can pass: a truncated append never parses.
func isValidJSON(raw []byte) bool {
	var v any
	return json.Unmarshal(raw, &v) == nil
}
