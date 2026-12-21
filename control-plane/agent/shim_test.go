package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// fakeShim is a stand-in for one run's shim supervisor: a ShimConn the tests
// drive without a systemd manager. The two output streams are net.Pipe ends the
// test writes through, so the pumps the runner starts are the real ones.
type fakeShim struct {
	mu      sync.Mutex
	status  shim.Reply
	path    string
	writes  []shim.Request
	stops   []time.Duration
	signals []syscall.Signal
	servers map[string]net.Conn
	// gapText is the gap buffer one stream hands over on its attach reply.
	gapText map[string]string
	gap     map[string]chan struct{}
	exit    chan shim.ExitEvent
	closes  int32
}

func newFakeShim(t *testing.T, status shim.Reply) *fakeShim {
	t.Helper()
	return &fakeShim{
		status:  status,
		path:    filepath.Join(testutil.SocketRoot(t, "shim.sock"), "shim.sock"),
		servers: map[string]net.Conn{},
		gapText: map[string]string{},
		gap:     map[string]chan struct{}{},
		exit:    make(chan shim.ExitEvent, 1),
	}
}

func (f *fakeShim) Status() (shim.Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, nil
}

func (f *fakeShim) Write(data string, requestID int) (shim.Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, shim.Request{Op: shim.OpWrite, Data: data, RequestID: requestID})
	return shim.Reply{OK: true, RequestID: requestID}, nil
}

func (f *fakeShim) Stop(grace time.Duration) (shim.Reply, error) {
	f.mu.Lock()
	f.stops = append(f.stops, grace)
	f.status.Running = false
	servers := f.servers
	f.servers = map[string]net.Conn{}
	f.mu.Unlock()
	for _, c := range servers {
		_ = c.Close()
	}
	f.exit <- shim.ExitEvent{Event: "exit", Code: 0}
	return shim.Reply{OK: true}, nil
}

func (f *fakeShim) Signal(sig syscall.Signal) (shim.Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signals = append(f.signals, sig)
	return shim.Reply{OK: true}, nil
}

func (f *fakeShim) Attach(name string) (*shim.Stream, error) {
	client, server := net.Pipe()
	f.mu.Lock()
	f.servers[name] = server
	gap := f.gapText[name]
	done := make(chan struct{})
	f.gap[name] = done
	f.mu.Unlock()
	if gap != "" {
		// The shim's contract: the gap buffer is handed over on the attach
		// reply, ahead of every live byte.
		go func() {
			_, _ = server.Write([]byte(gap))
			close(done)
		}()
		return &shim.Stream{Conn: client, Replayed: len(gap), ReplayedBytes: []byte(gap)}, nil
	}
	close(done)
	return &shim.Stream{Conn: client}, nil
}

func (f *fakeShim) WatchExit() (shim.ExitEvent, error) {
	ev, ok := <-f.exit
	if !ok {
		return shim.ExitEvent{}, context.Canceled
	}
	return ev, nil
}

func (f *fakeShim) Path() string { return f.path }

func (f *fakeShim) Close() error { atomic.AddInt32(&f.closes, 1); return nil }

// server is the write end of one stream, once the runner has attached to it.
func (f *fakeShim) server(t *testing.T, name string) net.Conn {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		c := f.servers[name]
		f.mu.Unlock()
		if c != nil {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("the runner never attached to the %s stream", name)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// writeStream delivers runner output and waits for the pump to consume it:
// net.Pipe is unbuffered, so the write landing is the read landing. The gap
// buffer of the attach reply is written first — the shim's own ordering.
func (f *fakeShim) writeStream(t *testing.T, name, data string) {
	t.Helper()
	f.mu.Lock()
	done := f.gap[name]
	c := f.servers[name]
	f.mu.Unlock()
	if done == nil {
		done = make(chan struct{})
		close(done)
	}
	<-done
	if c == nil {
		c = f.server(t, name)
	}
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte(data)); err != nil {
		t.Fatalf("write the %s stream: %v", name, err)
	}
}

// lockedBuf is a writer a pump can write to while the test reads it.
type lockedBuf struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitForText polls a sink for one substring.
func waitForText(t *testing.T, b *lockedBuf, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if strings.Contains(b.String(), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q; sink holds %q", want, b.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// countStartIntents counts the run's agent.start intent rows — the attempt
// count. The reattach adds none (SPEC-044 CDT-829 AC2).
func countStartIntents(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Kind != journal.KindSideEffect || !r.IntentRow() {
			continue
		}
		var ef journal.Effect
		if json.Unmarshal(r.Payload, &ef) == nil && ef.Effect == EffectStart {
			n++
		}
	}
	return n
}

// runningStatus is a shim's answer for a live runner.
func runningStatus(pid int) shim.Reply {
	return shim.Reply{OK: true, Version: shim.ProtocolVersion, PID: pid, Running: true}
}

// stintLabel is the label of the newest stint_started row.
func stintLabel(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	label := ""
	for _, r := range rows {
		if r.Kind != journal.KindStintStarted {
			continue
		}
		var p journal.StintPayload
		if err := json.Unmarshal(r.Payload, &p); err == nil {
			label = p.Label
		}
	}
	return label
}

// AC1: the native start spawns the run's shim and supervises the runner through
// its socket. The pid is the shim's child, the stdio is the shim's streams, and
// the stop is a socket verb — no signal ever goes past the shim.
func TestShimRunnerStartSupervisesThroughTheSocket(t *testing.T) {
	fs := newFakeShim(t, runningStatus(4242))
	out, errOut := &lockedBuf{}, &lockedBuf{}
	var launched int32
	var spec shim.Spec
	r := &ShimRunner{
		Native: Native{Stdout: out, Stderr: errOut},
		Launch: func(s shim.Spec) (ShimConn, error) {
			atomic.AddInt32(&launched, 1)
			spec = s
			return fs, nil
		},
	}
	p, err := r.Start(Spec{RunID: "CDT-829", Command: "grok",
		Args: []string{"agent", "--stdio"}, Dir: t.TempDir(),
		JournalPath: "/store/.claude/runs/run.db"})
	if err != nil {
		t.Fatalf("start through the shim: %v", err)
	}
	if got := atomic.LoadInt32(&launched); got != 1 {
		t.Fatalf("shim launches = %d, want 1", got)
	}
	if spec.RunID != "CDT-829" || spec.Command != "grok" || spec.Dir == "" {
		t.Errorf("the launch spec is %+v, want the run's argv and directory", spec)
	}
	if spec.Owner != "/store/.claude/runs/run.db" {
		t.Errorf("the launch spec owner = %q, want the spawning journal (CDT-841 AC2)",
			spec.Owner)
	}
	if p.PID() != 4242 {
		t.Errorf("pid = %d, want the shim's runner pid 4242", p.PID())
	}
	if p.(shimSocketed).ShimSocket() != fs.Path() {
		t.Errorf("shim socket = %q, want %q", p.(shimSocketed).ShimSocket(), fs.Path())
	}
	fs.writeStream(t, shim.OpStdout, "the session speaks\n")
	fs.writeStream(t, shim.OpStderr, "the session grumbles\n")
	waitForText(t, out, "the session speaks")
	waitForText(t, errOut, "the session grumbles")

	if err := p.Stop(2 * time.Second); err != nil {
		t.Fatalf("stop through the shim: %v", err)
	}
	if got := fs.stops; len(got) != 1 || got[0] != 2*time.Second {
		t.Errorf("shim stops = %v, want one stop with the 2s grace", got)
	}
	if len(fs.signals) != 0 {
		t.Errorf("signals past the shim = %v, want none (AC5)", fs.signals)
	}
}

// AC2: the spawn site stamps the run's shim spec with the journal the run rides,
// so the shim carries the ownership record a foreign chiefd's sweep reads before
// it stops anything. The record is the open engine's own path.
func TestSpawnStampsTheShimSpecWithTheJournalOwner(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-841"
	fs := newFakeShim(t, runningStatus(4242))
	var (
		mu       sync.Mutex
		launched shim.Spec
	)
	r := &ShimRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		Launch: func(s shim.Spec) (ShimConn, error) {
			mu.Lock()
			launched = s
			mu.Unlock()
			return fs, nil
		},
	}
	a := &Agent{Runner: r}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.SuperviseWithRunner(ctx, eng, startReq(runID, "sleep 30"), r) }()
	waitRunner(t, eng, runID)

	mu.Lock()
	spec := launched
	mu.Unlock()
	if spec.RunID != runID {
		t.Fatalf("the shim launched %+v, want the run's launch spec", spec)
	}
	if spec.Owner != eng.Path() {
		t.Errorf("the launch spec owner = %q, want the spawning journal %q (AC2)",
			spec.Owner, eng.Path())
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervisor exit = %v, want context.Canceled", err)
	}
}

// AC1: a host that scopes no process runs today's child spawn and says so once,
// and such a run takes the CDT-660 re-spawn on the next restart.
func TestShimRunnerFallsBackToTheChildSpawnWithNoScope(t *testing.T) {
	warn := &lockedBuf{}
	warned := new(atomic.Bool)
	base := ShimRunner{
		Native:    Native{Stdout: io.Discard, Stderr: io.Discard},
		Warned:    warned,
		Warn:      warn,
		Available: func() (bool, string) { return false, "systemd-run --user --scope is absent" },
		Launch: func(shim.Spec) (ShimConn, error) {
			t.Error("the shim launched on a host with no scope")
			return nil, nil
		},
	}
	for i := 0; i < 2; i++ {
		r := base
		r.Native = Native{Stdout: io.Discard, Stderr: io.Discard}
		p, err := r.Start(Spec{RunID: "CDT-829", Command: "sh",
			Args: []string{"-c", "echo native-fallback"}})
		if err != nil {
			t.Fatalf("start %d on a scope-less host: %v", i, err)
		}
		if err := p.Wait(); err != nil {
			t.Fatalf("wait for the native child %d: %v", i, err)
		}
	}
	got := warn.String()
	if n := strings.Count(got, "chief-shim is unavailable"); n != 1 {
		t.Fatalf("AC1 warnings = %d, want exactly one: %q", n, got)
	}
	if !strings.Contains(got, "systemd-run --user --scope is absent") {
		t.Errorf("the warning names no reason: %q", got)
	}
	if !strings.Contains(got, "takeover re-spawn") {
		t.Errorf("the warning never names the fallback road: %q", got)
	}
}

// AC1, the per-run reading: a run whose shim cannot be launched for a reason
// the shim reports as "no scope" (a record root too deep for a unix socket, a
// scope that refused this unit) rides today's child spawn and says so once.
func TestShimRunnerFallsBackWhenTheLaunchRefusesTheScope(t *testing.T) {
	warn := &lockedBuf{}
	r := ShimRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		Warned: new(atomic.Bool),
		Warn:   warn,
		Launch: func(shim.Spec) (ShimConn, error) {
			return nil, fmt.Errorf("%w: the shim socket path is 120 bytes", shim.ErrNoScope)
		},
	}
	p, err := r.Start(Spec{RunID: "CDT-829", Command: "sh",
		Args: []string{"-c", "echo native-fallback"}})
	if err != nil {
		t.Fatalf("start with an unbindable socket path: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("wait for the native child: %v", err)
	}
	if n := strings.Count(warn.String(), "chief-shim is unavailable"); n != 1 {
		t.Fatalf("AC1 warnings = %d, want exactly one: %q", n, warn.String())
	}
	if !strings.Contains(warn.String(), "shim socket path is 120 bytes") {
		t.Errorf("the warning names no reason: %q", warn.String())
	}
}

// AC2: the frame's own request id rides the socket write, so the in-flight id
// survives the chiefd gap. A line with no id names nothing.
func TestFrameRequestID(t *testing.T) {
	tests := []struct {
		name, line string
		want       int
	}{
		{"prompt frame", `{"jsonrpc":"2.0","id":7,"method":"session/prompt"}`, 7},
		{"string id is not a request id", `{"id":"7","method":"x"}`, 0},
		{"no id", `{"jsonrpc":"2.0","method":"session/cancel"}`, 0},
		{"notification", `{"jsonrpc":"2.0","method":"session/update","params":{}}`, 0},
		{"plain text steer", "keep going\n", 0},
		{"empty", "", 0},
		{"broken json", `{"id":`, 0},
	}
	for _, tc := range tests {
		if got := FrameRequestID(tc.line); got != tc.want {
			t.Errorf("%s: FrameRequestID = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestShimProcessSteerNamesTheInflightRequestID(t *testing.T) {
	fs := newFakeShim(t, runningStatus(4242))
	p, err := newShimProcess(fs, io.Discard, io.Discard)
	if err != nil {
		t.Fatalf("attach the fake shim: %v", err)
	}
	if err := p.Steer(`{"jsonrpc":"2.0","id":7,"method":"session/prompt","params":{}}`); err != nil {
		t.Fatalf("steer through the shim: %v", err)
	}
	if err := p.Steer("plain steering text"); err != nil {
		t.Fatalf("steer plain text through the shim: %v", err)
	}
	if len(fs.writes) != 2 {
		t.Fatalf("shim writes = %d, want 2", len(fs.writes))
	}
	if fs.writes[0].RequestID != 7 {
		t.Errorf("in-flight id of the prompt frame = %d, want 7", fs.writes[0].RequestID)
	}
	if fs.writes[1].RequestID != 0 || fs.writes[1].Data != "plain steering text\n" {
		t.Errorf("plain steer wrote %+v, want the text with a newline and no id", fs.writes[1])
	}
	_ = p.Stop(0)
}

// AC2: the reattach spawns nothing, replays the gap buffer of the chiefd gap in
// order before live output, and keeps the runner's pid.
func TestShimRunnerAdoptReplaysTheGapThenLiveOutput(t *testing.T) {
	fs := newFakeShim(t, runningStatus(9999))
	fs.gapText[shim.OpStdout] = "before the restart\n"
	fs.gapText[shim.OpStderr] = "grumbled before the restart\n"
	var launched int32
	out, errOut := &lockedBuf{}, &lockedBuf{}
	r := &ShimRunner{
		Native: Native{Stdout: out, Stderr: errOut},
		Launch: func(shim.Spec) (ShimConn, error) {
			atomic.AddInt32(&launched, 1)
			return nil, nil
		},
		Attach: func(string) (ShimConn, error) { return fs, nil },
	}
	p, err := r.Adopt("CDT-829")
	if err != nil {
		t.Fatalf("adopt the live shim: %v", err)
	}
	if got := atomic.LoadInt32(&launched); got != 0 {
		t.Errorf("shim launches on the reattach = %d, want 0 (AC2)", got)
	}
	if p.PID() != 9999 {
		t.Errorf("pid = %d, want the runner the shim already owns", p.PID())
	}
	fs.writeStream(t, shim.OpStdout, "after the restart\n")
	waitForText(t, out, "after the restart")
	waitForText(t, errOut, "grumbled before the restart")
	if got := out.String(); strings.Index(got, "before the restart") >
		strings.Index(got, "after the restart") {
		t.Errorf("the gap buffer replayed out of order: %q", got)
	}
	_ = p.Stop(0)
}

// AC5: a shim that reports an exited runner is nothing to reattach to — the
// adoption refuses and the caller takes the CDT-660 re-spawn.
func TestShimRunnerAdoptRefusesAnExitedRunner(t *testing.T) {
	fs := newFakeShim(t, shim.Reply{OK: true, Version: shim.ProtocolVersion,
		PID: 9999, Running: false, Code: 137})
	var launched int32
	r := &ShimRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		Launch: func(shim.Spec) (ShimConn, error) {
			atomic.AddInt32(&launched, 1)
			return nil, nil
		},
		Attach: func(string) (ShimConn, error) { return fs, nil },
	}
	if _, err := r.Adopt("CDT-829"); err == nil {
		t.Fatal("adopting an exited runner answered no error")
	} else if !strings.Contains(err.Error(), "137") {
		t.Errorf("the refusal names no exit code: %v", err)
	}
	if got := atomic.LoadInt32(&launched); got != 0 {
		t.Errorf("shim launches = %d, want 0", got)
	}
	if atomic.LoadInt32(&fs.closes) == 0 {
		t.Error("the refused adoption left its socket connection open")
	}
}

func TestShimRunnerAdoptWithNoReattachRoute(t *testing.T) {
	r := &ShimRunner{Native: Native{Stdout: os.Stdout, Stderr: os.Stderr}}
	if _, err := r.Adopt("CDT-829"); err == nil {
		t.Fatal("a runner with no reattach route answered no error")
	}
}

// AC2: the adoption journals the road on the kinds the journal already has. The
// run's start-intent count is unchanged — no new attempt — and the lease row
// plus the stint row are the whole takeover record.
func TestAdoptWithRunnerJournalsTheReattach(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-829"
	seedDeadAttempt(t, eng, runID, true)
	fs := newFakeShim(t, runningStatus(9999))
	a := &Agent{Runner: &ShimRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		Attach: func(string) (ShimConn, error) { return fs, nil },
	}}
	done := make(chan error, 1)
	go func() {
		done <- a.AdoptWithRunner(context.Background(), eng,
			startReq(runID, "never spawned"), a.Runner)
	}()

	st := waitFor(t, eng, runID, func(st *journal.State) bool {
		return rowsByKind(t, eng, runID, journal.KindStintStarted) >= 1
	}, "the adoption's stint row")

	if got := countStartIntents(t, eng, runID); got != 1 {
		t.Errorf("spawn intent rows = %d, want the one the dead attempt left (AC2)", got)
	}
	if got := rowsByKind(t, eng, runID, journal.KindLeaseAcquire); got != 1 {
		t.Errorf("lease_acquired rows = %d, want the adoption's takeover claim (AC2)", got)
	}
	if got := rowsByKind(t, eng, runID, journal.KindStintStarted); got != 1 {
		t.Errorf("stint rows = %d, want the adoption's one stint row (AC2)", got)
	}
	if got := stintLabel(t, eng, runID); got != "adopted attempt 1" {
		t.Errorf("the adoption's stint label = %q, want %q", got, "adopted attempt 1")
	}
	if st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want running", st.Name())
	}
	if rec, err := readPIDFile(runID); err != nil {
		t.Fatalf("read the pid record: %v", err)
	} else if rec.ShimSocket != fs.Path() || rec.RunnerPID != 9999 {
		t.Errorf("pid record = %+v, want the adopted runner and its shim socket", rec)
	}

	if _, err := fs.Stop(0); err != nil {
		t.Fatalf("end the adopted runner: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the adopted run's supervision ended in error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the adopted run's supervision never ended")
	}
}

// AC2: two clients on one session is the failure the pidfile fence keeps. A
// live supervisor's record refuses the adoption.
func TestAdoptRefusesARunWithALiveSupervisor(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-829"
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, "node-agent-1", runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "node-agent-1", token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := writePIDFile(runID, os.Getpid(), os.Getpid()); err != nil {
		t.Fatal(err)
	}
	fs := newFakeShim(t, runningStatus(9999))
	a := &Agent{Runner: &ShimRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		Attach: func(string) (ShimConn, error) { return fs, nil },
	}}
	if err := a.AdoptWithRunner(ctx, eng, startReq(runID, "never spawned"), a.Runner); err == nil {
		t.Fatal("the adoption of a live-supervised run answered no error")
	}
	if got := countEffectRows(t, eng, runID, EffectStart); got != 0 {
		t.Errorf("spawn intent rows = %d, want the refusal to write none", got)
	}
}

// AC5: the stop of a shim-owned run goes through its socket. The runner dies,
// the socket file goes with the shim, and the stop row names the socket.
func TestStopOfAShimRunGoesThroughTheSocket(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-829"
	ctx := context.Background()
	dir := testutil.SocketRoot(t, "shim.sock")
	sock := filepath.Join(dir, "shim.sock")
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- shim.Serve(serveCtx, shim.Config{Spec: shim.Spec{
			RunID: runID, Command: "sh", Args: []string{"-c", "sleep 30"},
		}, SocketPath: sock, Logf: func(string, ...any) {}})
	}()

	client := shim.NewClient(sock)
	var rep shim.Reply
	deadline := time.Now().Add(10 * time.Second)
	for {
		var err error
		rep, err = client.Status()
		if err == nil && rep.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shim never served %s: last status %+v err %v", sock, rep, err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	m := run.New(eng, runID)
	owner := (&Agent{}).owner()
	token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := writePIDRecord(runID, pidRecord{RunnerPID: rep.PID,
		SupervisorPID: os.Getpid(), StartedTS: time.Now().Unix(),
		RunnerType: RunnerNative, ShimSocket: sock}); err != nil {
		t.Fatal(err)
	}

	a := &Agent{}
	if err := a.Stop(ctx, eng, runID, 2*time.Second); err != nil {
		t.Fatalf("stop the shim-owned run: %v", err)
	}
	if got := probePID(rep.PID); got == processAlive {
		t.Errorf("the shim's runner pid %d is alive after the stop", rep.PID)
	}
	// The shim keeps its socket for its exit-tail window, so a supervising
	// chiefd can still read the exit event; the file is gone when it closes.
	sockGone := false
	sockDeadline := time.Now().Add(10 * time.Second)
	for {
		if _, statErr := os.Stat(sock); os.IsNotExist(statErr) {
			sockGone = true
			break
		}
		if time.Now().After(sockDeadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !sockGone {
		t.Errorf("the shim socket %s survived the stop (AC5)", sock)
	}
	row := effectByKey(t, eng, runID, "agent:stop:"+runID+"#1")
	var payload struct {
		Shim string `json:"shim"`
	}
	if err := json.Unmarshal(row.Intent, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Shim != sock {
		t.Errorf("the stop row names shim %q, want %q (AC5)", payload.Shim, sock)
	}
	select {
	case err := <-serveDone:
		// The runner was signalled, so the shim reports its death. The shim
		// ending with its runner is the point: it never outlives it (AC5).
		if err != nil && !strings.Contains(err.Error(), "terminated") {
			t.Errorf("the shim ended in an unexpected error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the shim never ended with its runner")
	}
}

// AC5: a stop of a run whose shim already exited is the outcome the stop asked
// for — the runner went with it.
func TestStopViaShimOfAnAbsentSocketIsDone(t *testing.T) {
	absent := filepath.Join(testutil.SocketRoot(t, "shim.sock"), "shim.sock")
	if err := stopViaShim(absent, time.Second); err != nil {
		t.Fatalf("stop through an absent socket: %v", err)
	}
}

// AC5: a socket file that answers nothing is a stale file. The probe removes it
// so a later scan meets no stale shim twice.
func TestShimRunnerLiveRemovesAStaleSocket(t *testing.T) {
	stale := filepath.Join(testutil.SocketRoot(t, "shim.sock"), "shim.sock")
	l, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	l.Close() // the file stays, the shim behind it is gone

	ok, err := shimRunnerLive(stale)
	if err != nil {
		t.Fatalf("probe the stale socket: %v", err)
	}
	if ok {
		t.Error("a socket with no shim behind it answered live")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the stale socket survived the probe: %v", err)
	}
}

// serveResult carries one fixture shim's Serve result to the two readers it has:
// the readiness loop, which must name a Serve that died at the bind, and the
// cleanup, which must report how the shim ended. The write of err happens
// before the close of done, so a reader that observed the close reads it under
// the channel's own ordering — a drained channel can never hide the result from
// the second reader.
type serveResult struct {
	done chan struct{}
	err  error
}

// finished reports whether Serve has returned.
func (r *serveResult) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// startShimServe is the one shim-serve lifecycle of this package's socket
// fixtures: the Serve goroutine over sock with cfg, the readiness poll that
// answers once the socket serves a live runner, and the cleanup that ends the
// runner through the shim's stop verb and reports how Serve ended. Serve
// ignores its context — the shim ends when its runner does (SPEC-044 CDT-829
// AC5) — so a Serve that dies at the bind is named, never discarded
// (SPEC-060 CDT-866 AC2). The readiness bound and poll are the fixtures' own
// 10 s at 20 ms: nothing is raised, nothing is retried.
func startShimServe(t *testing.T, sock string, cfg shim.Config) (*shim.Client, shim.Reply) {
	t.Helper()
	cfg.SocketPath = sock
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	res := &serveResult{done: make(chan struct{})}
	go func() {
		res.err = shim.Serve(t.Context(), cfg)
		close(res.done)
	}()
	c := shim.NewClient(sock)
	var rep shim.Reply
	deadline := time.Now().Add(10 * time.Second)
	for {
		var err error
		rep, err = c.Status()
		if err == nil && rep.Running {
			break
		}
		if res.finished() {
			t.Fatalf("the shim's Serve ended before it served %s: %v", sock, res.err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shim never served %s: %v", sock, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Cleanup(func() {
		_, _ = shim.NewClient(sock).Stop(0)
		select {
		case <-res.done:
			// The shim ends with its runner, so the stop verb's signal is the
			// expected end; anything else Serve reports is a defect.
			var exitErr *exec.ExitError
			if res.err != nil && !errors.As(res.err, &exitErr) {
				t.Errorf("the shim ended in an unexpected error: %v", res.err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the shim never ended with its runner")
		}
	})
	return c, rep
}

// serveShim starts one shim over a temp socket and answers its client and
// status once the socket serves a live runner.
func serveShim(t *testing.T, args ...string) (*shim.Client, shim.Reply) {
	t.Helper()
	sock := filepath.Join(testutil.SocketRoot(t, "shim.sock"), "shim.sock")
	return startShimServe(t, sock, shim.Config{Spec: shim.Spec{
		RunID: "CDT-829", Command: "sh", Args: args}})
}

// AC7: steering a run through the socket reaches the runner's stdin — the bytes
// travel as data, never as a command line, and the runner answers on its stdout.
// The steer verb is one of the two verbs the socket carries (AC7).
func TestShimSteerReachesTheRunnersStdin(t *testing.T) {
	c, _ := serveShim(t, "-c", "cat")
	out := &lockedBuf{}
	p, err := newShimProcess(c, out, io.Discard)
	if err != nil {
		t.Fatalf("attach the shim: %v", err)
	}
	if err := p.Steer("ping-829\n"); err != nil {
		t.Fatalf("steer through the socket: %v", err)
	}
	waitForText(t, out, "ping-829")
	_ = p.Stop(0)
}

// idSink is a capture sink that records the request ids the loop writes, the
// shape the hostadapter capture is through NoteRequestID.
type idSink struct {
	mu  sync.Mutex
	ids []int
}

func (s *idSink) Write(p []byte) (int, error) { return len(p), nil }

func (s *idSink) NoteRequestID(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids = append(s.ids, id)
}

func (s *idSink) noted() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.ids...)
}

// AC2: the frame writer hands the request id of every frame it sends to the
// run's capture seam, before the write. A frame with no id, and a run with no
// registered capture, name nothing.
func TestNoteFrameIDRecordsTheFrameIDsTheCaptureMatches(t *testing.T) {
	sink := &idSink{}
	a := &Agent{}
	a.registerRunner("CDT-829", Native{Stdout: sink})
	a.noteFrameID("CDT-829", `{"jsonrpc":"2.0","id":4,"method":"session/prompt"}`)
	a.noteFrameID("CDT-829", `{"jsonrpc":"2.0","method":"session/cancel","params":{}}`)
	a.noteFrameID("CDT-829", "plain correction text")
	a.noteFrameID("r-unregistered", `{"jsonrpc":"2.0","id":9,"method":"x"}`)
	got := sink.noted()
	if len(got) != 1 || got[0] != 4 {
		t.Errorf("recorded request ids = %v, want [4]", got)
	}
	// The runner seam the sink rides.
	Native{Stdout: sink}.CaptureRequestID(7)
	Native{}.CaptureRequestID(8)
	if got := sink.noted(); len(got) != 2 || got[1] != 7 {
		t.Errorf("the runner seam recorded %v, want the capture's id 7", got)
	}
}
