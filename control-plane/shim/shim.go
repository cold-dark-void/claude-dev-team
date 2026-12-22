package shim

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// gapCap bounds the buffer of runner output the shim holds while no client is
// attached (SPEC-044 CDT-829 AC1): a run whose chiefd gap outlasts the buffer
// drops the oldest bytes, so the runner never blocks on a full pipe and the
// shim's memory stays bounded.
const gapCap = 1 << 20

// liveQueue is the depth of a subscriber's byte queue. A subscriber that falls
// this far behind is dropped (its bytes are lost, the stream stays alive); the
// queue is what keeps a slow reader from ever blocking the runner's pipe.
const liveQueue = 256

// exitTail is how long the socket stays open after the runner exits: the window
// in which a supervising chiefd reads the exit event and the reply of the verb
// that stopped the runner. It is bounded, so a shim never outlives its runner
// by more than this.
const exitTail = 2 * time.Second

// Config is one shim's contract: the runner to own and the socket to serve.
type Config struct {
	// Spec is the runner spawn contract, read from the launch pipe.
	Spec Spec
	// SocketPath is the run's socket. Empty selects SocketPath(Spec.RunID).
	SocketPath string
	// Logf is the shim's log sink, nil meaning the discard sink. The shim runs
	// detached in its own scope, so its writer is inherited from the launcher
	// (journald for a chiefd launched under a unit).
	Logf func(format string, args ...any)
	// Blockers is the boundary reader SPEC-054 AC4 asks for: what the runner's
	// session carries that a `session/load` cannot restore, and whether this
	// host exposes such a reading at all. nil is the vacuous check (D4): the
	// shim answers a report of nothing, so the host's limitation lands in the
	// capability matrix instead of a probe promise.
	Blockers func() (items []journal.Blocker, observed bool)
	// streams is the registry Serve fills with its live streams, keyed by stream
	// name ("stdout", "stderr"): the map the caller supplies, so a test of this
	// package can read the slots out of the Config it handed over and wait on a
	// slot's release instead of retrying the attach to a deadline
	// (SPEC-060 CDT-891 AC3). Unexported with its element type: a supervisor
	// outside this package reaches a stream through the socket's verbs, not
	// through the Config. A nil map installs nothing. Filled before the socket
	// serves, read-only afterwards.
	streams map[string]*stream
}

// StartedLog is the line Serve writes once the socket is bound, the runner is
// spawned, and the accept loop runs — the shim's ready event, which a supervisor
// of a shim it spawned waits on (SPEC-060 CDT-891 AC3).
const StartedLog = "shim %s: runner pid %d owns %s on %s (scope %s)"

// Serve owns one runner process and serves its socket until the runner exits
// and every attached stream has drained (SPEC-044 CDT-829 AC1/AC2). It removes
// the socket on the way out, so a scan never meets a stale socket (AC5).
//
// The runner is a child of this process and this process runs in its own
// transient systemd scope (the launcher's doing), so the chiefd unit's
// KillMode=control-group reaches neither of them.
func Serve(ctx context.Context, cfg Config) error {
	if cfg.Spec.RunID == "" || cfg.Spec.Command == "" {
		return fmt.Errorf("%w: a shim needs a run id and a runner command", ErrInvalid)
	}
	// SPEC-061 AC3: the run's scope ends with the run. On every exit path the
	// shim kills every process still in its own scope cgroup, so the transient
	// scope unloads instead of staying loaded on leftover processes.
	defer killScopeLeftovers(cfg.Spec.ScopeUnit, cfg.Logf)
	path := cfg.SocketPath
	if path == "" {
		var err error
		path, err = SocketPath(cfg.Spec.RunID)
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dirOf(path), 0o700); err != nil {
		return fmt.Errorf("shim: create %s: %w", dirOf(path), err)
	}
	s := &server{cfg: cfg, path: path, logf: cfg.Logf, exitWatch: map[chan ExitEvent]bool{},
		streams: map[string]*stream{streamStdout: {}, streamStderr: {}}}
	for name, st := range s.streams {
		st.name, st.logf = name, s.log
		if cfg.streams != nil {
			cfg.streams[name] = st
		}
	}
	ln, err := listen(path)
	if err != nil {
		return err
	}
	s.ln = ln
	// Accept starts with the runner. The listener is bound before the spawn, so a
	// client that attaches in that window rides the kernel backlog and is served
	// after it; accepting first would hand a client a server whose runner stdin,
	// done channel, and command are not assigned yet — the write verb's nil
	// pointer, and `running` reads the nil done channel as running.
	if err := s.spawn(); err != nil {
		s.closeAll()
		return err
	}
	go s.acceptLoop()
	s.log(StartedLog, s.cfg.Spec.RunID, s.pid(), s.cfg.Spec.Command, path,
		s.cfg.Spec.ScopeUnit)
	go s.reap()

	<-s.doneCh()
	s.log("shim %s: runner pid %d exited (%v)", s.cfg.Spec.RunID, s.pid(), s.waitErr)
	// The exit tail: the socket stays up for one bounded window after the runner
	// is gone, so a supervising chiefd reads the exit event and the reply of the
	// verb that stopped the runner before the socket closes.
	<-time.After(exitTail)
	s.closeAll()
	return s.exitErr()
}

// stream names of the runner's output.
const (
	streamStdout = "stdout"
	streamStderr = "stderr"
)

// ErrInvalid is the shape refusal of a shim contract.
var ErrInvalid = errors.New("shim: invalid contract")

// server is one running shim.
type server struct {
	cfg  Config
	path string
	logf func(string, ...any)

	ln     net.Listener
	mu     sync.Mutex
	conns  []net.Conn
	closed bool

	cmd   *exec.Cmd
	stdin io.WriteCloser

	// exitErr is the runner's wait result, written by reap before s.done
	// closes.
	waitErr error
	done    chan struct{}

	// idle is the runner session's sticky idle reading, decoded off stdout
	// and cleared on a successful stdin write (SPEC-058 AC2). It rides the
	// server, not a connection, so it survives a chiefd detach and reattach.
	idle idleReading

	// requestID is the newest in-flight ACP request id the client reported
	// (AC2). The shim stores it and never parses the frame it rode.
	requestID int

	exitMu    sync.Mutex
	exitWatch map[chan ExitEvent]bool
	exitEvent *ExitEvent

	// streams is fixed at construction: stdout and stderr.
	streams map[string]*stream
}

// stream is one output stream's fan-out: the gap buffer that fills while no
// client is attached, and the live queue of the one attached client (AC2's
// replay-then-live contract).
type stream struct {
	mu   sync.Mutex
	gap  []byte
	ch   chan []byte
	conn net.Conn
	// droppedWarned pins the live-queue drop report to one line per stream. The
	// dropped bytes are not counted: nothing reads a count of them.
	droppedWarned bool
	// gapWarned pins the gap-bound report to one line per stream.
	gapWarned bool

	// name and logf are the drop report's identity and sink: bytes dropped for a
	// client that fell behind are named on the shim's log, never silent (AC1).
	name string
	logf func(string, ...any)

	// released is closed the moment the live slot frees — the client left, or
	// the runner's exit closed the stream. A supervisor that wants to reattach
	// waits on it instead of retrying the attach to a deadline
	// (SPEC-060 CDT-891 AC3).
	released chan struct{}
}

// trimGap enforces AC1's bound on the gap buffer: the newest gapCap bytes are
// kept, the oldest are dropped, so the runner never blocks on a full pipe and
// the shim's memory stays bounded. The caller holds st.mu.
func (st *stream) trimGap() {
	if n := len(st.gap); n > gapCap {
		st.gap = append(st.gap[:0], st.gap[n-gapCap:]...)
		// The bound is what carries AC1's promise, so a drop past it is named on
		// the shim's log — once per stream, so a long gap stays readable.
		if !st.gapWarned && st.logf != nil {
			st.gapWarned = true
			st.logf("shim: the %s stream is over its gap bound of %d bytes and drops "+
				"the oldest bytes (the newest %d are kept, the runner never blocks)",
				st.name, gapCap, gapCap)
		}
	}
}

func (s *server) log(format string, args ...any) {
	if s.logf != nil {
		s.logf(format, args...)
	}
}

func dirOf(path string) string { return filepath.Dir(path) }

// ---------------------------------------------------------------------------
// The scope's end (SPEC-061 AC3): when the run's shim exits, every process
// still in its own scope cgroup is killed, so the transient scope unloads with
// the run instead of staying loaded on leftovers. The kill reads ONLY the
// shim's own scope — the cgroup this process sits in, named by the launch
// spec — never a foreign cgroup, and it is inert on a host with no cgroup v2
// reading (the shape every shim test runs in: an injected seam, or a scope
// name that is not this process's own cgroup).

// cgroupRoot is the cgroup v2 mount the scope's cgroup.procs are read from.
// A var (not const) so the production-reading pin can point it at a temp tree.
var cgroupRoot = "/sys/fs/cgroup"

// The reading seams of the scope end, injected by the red/green pins so they
// run with no systemd manager and no real scope.
var (
	scopeSelfCgroup  = readSelfCgroupPath
	scopeProcsOf     = readScopeProcs
	scopeKillProcess = syscall.Kill
)

// readSelfCgroupPath is this process's own cgroup path (the cgroup v2 "0::"
// line of /proc/self/cgroup). ok=false is a host with no v2 reading.
func readSelfCgroupPath() (string, bool) {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, found := strings.CutPrefix(line, "0::"); found {
			if p := strings.TrimSpace(rest); p != "" && p != "/" {
				return p, true
			}
			return "", false
		}
	}
	return "", false
}

// readScopeProcs lists the pids holding the cgroup at the unit-relative path.
func readScopeProcs(rel string) ([]int, error) {
	raw, err := os.ReadFile(filepath.Join(cgroupRoot, rel, "cgroup.procs"))
	if err != nil {
		return nil, err
	}
	var out []int
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pid, err := strconv.Atoi(line)
		if err != nil {
			return nil, fmt.Errorf("shim: cgroup.procs line %q: %w", line, err)
		}
		out = append(out, pid)
	}
	return out, nil
}

// killScopeLeftovers is the scope end: every pid still in the shim's own
// scope cgroup is SIGKILLed, so the transient scope unloads with the run. The
// kill is gated on the cgroup being the scope the launch spec named (the
// basename of the self cgroup is `<scopeUnit>.scope`): a shim that never ran
// in its own scope — the direct-serve test shape, the AC1 child-spawn host —
// kills nothing. A kill that lands on an already-gone pid is the finished
// shape, not a failure.
func killScopeLeftovers(scopeUnit string, logf func(string, ...any)) {
	if scopeUnit == "" {
		return
	}
	rel, ok := scopeSelfCgroup()
	if !ok || filepath.Base(rel) != scopeUnit+".scope" {
		return
	}
	pids, err := scopeProcsOf(rel)
	if err != nil {
		if logf != nil {
			logf("shim: the scope %s cannot be read at exit (%v) — its processes "+
				"may hold the unit loaded (SPEC-061 AC3)", scopeUnit, err)
		}
		return
	}
	self := os.Getpid()
	var killed []int
	for _, pid := range pids {
		if pid <= 0 || pid == self {
			continue
		}
		if err := scopeKillProcess(pid, syscall.SIGKILL); err != nil &&
			!errors.Is(err, syscall.ESRCH) && !errors.Is(err, os.ErrProcessDone) {
			if logf != nil {
				logf("shim: the scope %s leaves pid %d unkilled: %v", scopeUnit, pid, err)
			}
			continue
		}
		killed = append(killed, pid)
	}
	if len(killed) > 0 && logf != nil {
		logf("shim: the scope %s ends with the run — killed %d leftover process(es) %v",
			scopeUnit, len(killed), killed)
	}
}

// spawn starts the runner as this shim's child. The environment is the spec's
// verbatim: the launcher resolved it (the agent's own child-environment rule
// runs there), so the shim assembles nothing.
func (s *server) spawn() error {
	cmd := exec.Command(s.cfg.Spec.Command, s.cfg.Spec.Args...)
	cmd.Dir = s.cfg.Spec.Dir
	if len(s.cfg.Spec.Env) > 0 {
		cmd.Env = s.cfg.Spec.Env
	}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("shim: stdin pipe: %w", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("shim: stdout pipe: %w", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("shim: stderr pipe: %w", err)
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("shim: spawn %s: %w", s.cfg.Spec.Command, err)
	}
	// The shim holds no write end: the runner owns the stream, and the wait
	// lands the moment the runner's own process exits.
	_ = outW.Close()
	_ = errW.Close()
	s.cmd, s.stdin = cmd, stdin
	s.done = make(chan struct{})
	// The stdout pump feeds the idle reading before it publishes: a client
	// that has received a boundary frame reads the shim's status of it.
	outSink := s.publish(streamStdout)
	go pump(outR, func(b []byte) {
		s.idle.feed(b)
		outSink(b)
	})
	go pump(errR, s.publish(streamStderr))
	return nil
}

// reap waits for the runner and publishes its exit to the stream drains and
// the exit watchers.
func (s *server) reap() {
	defer close(s.done)
	err := s.cmd.Wait()
	s.waitErr = err
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	s.publishExit(ExitEvent{Event: "exit", Code: code, Err: errText(err)})
	// Every byte the pumps published is queued by now: the pumps see EOF the
	// moment the runner's write ends close, which is the exit this wait
	// returned from. Closing the streams after it loses no queued byte.
	s.closeStreams()
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *server) doneCh() <-chan struct{} { return s.done }

func (s *server) exitErr() error { return s.waitErr }

// publish returns the sink of one output stream.
func (s *server) publish(name string) func([]byte) {
	st := s.streams[name]
	return func(b []byte) {
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.ch == nil {
			// No client is attached: buffer it, oldest dropped past the cap
			// (AC1's bound — the runner must never block on a full pipe).
			st.gap = append(st.gap, b...)
			st.trimGap()
			return
		}
		select {
		case st.ch <- b:
		default:
			// AC1's bound: a client that falls this far behind never blocks the
			// runner's pipe, so its bytes are dropped. The first drop of the
			// stream names it on the shim's log — the log rides the journal of
			// the scope, so an operator sees what the run lost.
			if !st.droppedWarned && st.logf != nil {
				st.droppedWarned = true
				st.logf("shim: the %s stream is dropping bytes to a client that fell "+
					"behind (the live queue of %d chunks is full)", st.name, liveQueue)
			}
		}
	}
}

// publishExit hands the exit event to every exit watcher.
func (s *server) publishExit(ev ExitEvent) {
	s.exitMu.Lock()
	s.exitEvent = &ev
	for ch := range s.exitWatch {
		select {
		case ch <- ev:
		default:
		}
	}
	s.exitMu.Unlock()
}

// acceptLoop serves connections until the listener closes.
func (s *server) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.track(conn)
		go s.handle(conn)
	}
}

func (s *server) track(c net.Conn) {
	s.mu.Lock()
	if !s.closed {
		s.conns = append(s.conns, c)
	}
	s.mu.Unlock()
}

func (s *server) untrack(c net.Conn) {
	s.mu.Lock()
	for i, v := range s.conns {
		if v == c {
			s.conns = append(s.conns[:i], s.conns[i+1:]...)
			break
		}
	}
	s.mu.Unlock()
}

// closeAll closes the listener and every connection, and removes the socket
// file: a scan meets no stale shim twice (AC5).
func (s *server) closeAll() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	_ = s.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	_ = os.Remove(s.path)
	_ = os.Remove(dirOf(s.path))
}

// handle serves one connection: one request frame, then the answer, then close.
func (s *server) handle(conn net.Conn) {
	defer func() {
		s.untrack(conn)
		_ = conn.Close()
	}()
	enc := json.NewEncoder(conn)
	dec := json.NewDecoder(bufio.NewReader(conn))
	var req Request
	if err := readFrame(dec, &req); err != nil {
		_ = writeFrame(enc, Reply{Error: err.Error()})
		return
	}
	if req.Version != ProtocolVersion {
		// AC7: a version this shim does not speak is refused in full — never a
		// half-spoken socket.
		_ = writeFrame(enc, Reply{Error: fmt.Sprintf("%v: client %d, shim %d",
			ErrVersion, req.Version, ProtocolVersion), Reason: ReasonVersion,
			Version: ProtocolVersion})
		return
	}
	switch req.Op {
	case OpStatus:
		_ = writeFrame(enc, s.status())
	case OpWrite:
		_ = writeFrame(enc, s.write(req.Data, req.RequestID))
	case OpSteer:
		_ = writeFrame(enc, s.write(req.Data+"\n", req.RequestID))
	case OpStop:
		_ = writeFrame(enc, s.stop(time.Duration(req.GraceMS)*time.Millisecond))
	case OpSignal:
		_ = writeFrame(enc, s.signal(syscall.Signal(req.Signal)))
	case OpBlockers:
		_ = writeFrame(enc, s.blockers())
	case OpStdout, OpStderr:
		s.stream(conn, enc, req.Op)
	case OpExit:
		s.watchExit(conn, enc)
	default:
		_ = writeFrame(enc, Reply{Error: fmt.Sprintf("shim: unknown op %q", req.Op)})
	}
}

// status is the one-frame reading of the run. The owner is the spec's, fixed at
// launch: the shim answers the journal that spawned it on every frame
// (SPEC-052 CDT-841 AC2).
func (s *server) status() Reply {
	r := Reply{OK: true, Version: ProtocolVersion, RunID: s.cfg.Spec.RunID,
		Owner: s.cfg.Spec.Owner}
	s.exitMu.Lock()
	r.RequestID = s.requestID
	s.exitMu.Unlock()
	r.Idle = s.idle.snapshot()
	if s.cmd != nil && s.cmd.Process != nil {
		r.PID = s.cmd.Process.Pid
	}
	select {
	case <-s.done:
		r.Running = false
		r.Code = exitCode(s.waitErr)
	default:
		r.Running = true
	}
	return r
}

// blockers is the boundary report SPEC-054 AC4 asks for: the reader's items,
// and the reader's own reading of whether this host exposes the boundary at
// all. With no reader the answer is the vacuous check (D4) — an OK reply that
// observed nothing — so the caller never mistakes a silent host for a clean one.
func (s *server) blockers() Reply {
	r := Reply{OK: true, Version: ProtocolVersion, RunID: s.cfg.Spec.RunID}
	if s.cfg.Blockers == nil {
		return r
	}
	items, observed := s.cfg.Blockers()
	r.Observed, r.Blockers = observed, items
	return r
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

func (s *server) running() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// write delivers bytes to the runner's stdin and records the frame's request
// id (AC2: the in-flight id rides the restart through the shim, which stores
// the newest one it was told about and never parses the frame).
func (s *server) write(data string, requestID int) Reply {
	if !s.running() {
		return Reply{Error: "shim: the runner has exited"}
	}
	// The epoch is taken before the bytes go in: the clear that follows the
	// write is ordered ahead of any frame the runner prints in response to them,
	// so that frame's reading stands (SPEC-060 CDT-891 AC2).
	epoch := s.idle.mark()
	if _, err := io.WriteString(s.stdin, data); err != nil {
		return Reply{Error: fmt.Sprintf("shim: write: %v", err)}
	}
	// The session is being worked: a successful stdin write ends the idle
	// reading (SPEC-058 AC1), the same clear Capture.NoteRequestID applies on
	// the chiefd side. It covers OpWrite and OpSteer alike.
	s.idle.clearAfter(epoch)
	if requestID != 0 {
		s.exitMu.Lock()
		if requestID > s.requestID {
			s.requestID = requestID
		}
		s.exitMu.Unlock()
	}
	return Reply{OK: true, Running: true, PID: s.pid()}
}

func (s *server) pid() int {
	if s.cmd != nil && s.cmd.Process != nil {
		return s.cmd.Process.Pid
	}
	return 0
}

// stop signals the runner and waits for the exit: SIGTERM, then SIGKILL after
// the grace; a zero grace is SIGKILL now.
func (s *server) stop(grace time.Duration) Reply {
	if grace == 0 {
		grace = -1
	}
	if !s.running() {
		return Reply{OK: true, Running: false, Code: exitCode(s.waitErr)}
	}
	if grace >= 0 {
		_ = s.signal(syscall.SIGTERM)
		select {
		case <-s.done:
			return Reply{OK: true, Running: false, Code: exitCode(s.waitErr), PID: s.pid()}
		case <-time.After(grace):
		}
	}
	_ = s.signal(syscall.SIGKILL)
	<-s.done
	return Reply{OK: true, Running: false, Code: exitCode(s.waitErr), PID: s.pid()}
}

func (s *server) signal(sig syscall.Signal) Reply {
	if s.cmd == nil || s.cmd.Process == nil {
		return Reply{Error: "shim: no runner process"}
	}
	if err := s.cmd.Process.Signal(sig); err != nil {
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return Reply{OK: true, Running: false, Code: exitCode(s.waitErr)}
		}
		return Reply{Error: fmt.Sprintf("shim: signal %d: %v", int(sig), err)}
	}
	return Reply{OK: true, Running: s.running(), PID: s.pid()}
}

// stream answers the attach reply, replays the gap buffer, then streams live
// bytes until the runner exits (AC2: every line the runner wrote while no
// client was attached, in order, before live output).
func (s *server) stream(conn net.Conn, enc *json.Encoder, name string) {
	st := s.streams[name]
	st.mu.Lock()
	if st.ch != nil {
		st.mu.Unlock()
		_ = writeFrame(enc, Reply{Error: "shim: a client is already attached to this stream"})
		return
	}
	replay := st.gap
	st.gap = nil
	ch := make(chan []byte, liveQueue)
	st.ch = ch
	st.conn = conn
	st.released = make(chan struct{})
	st.mu.Unlock()

	// The shim learns that its client left by reading the stream connection: a
	// client sends nothing on a stream, so the EOF of this read is its
	// departure. A shim that learns only from a failed write keeps the slot of a
	// stream that carries no traffic at the detach moment, and the restarted
	// chiefd never gets that stream (AC2). Closing the connection here also
	// wakes the writer leg below.
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		st.detach(conn)
		_ = conn.Close()
	}()

	if err := writeFrame(enc, Reply{OK: true, Running: s.running(), PID: s.pid(),
		Version: ProtocolVersion, RunID: s.cfg.Spec.RunID, Replayed: len(replay)}); err != nil {
		st.detachIntoGap(conn, replay)
		return
	}
	if len(replay) > 0 {
		if _, err := conn.Write(replay); err != nil {
			st.detachIntoGap(conn, replay)
			return
		}
	}
	for b := range ch {
		if _, err := conn.Write(b); err != nil {
			st.detachIntoGap(conn, b)
			return
		}
	}
}

// detach clears the live subscriber, so publishing resumes buffering into the
// gap. The client's bytes are then buffered for the next attach (the shim keeps
// reading the runner for the whole chiefd gap, AC1). Every byte still in the
// queue is one the client never got, so it joins the gap before the queue
// closes: the writer leg holds the chunk it dequeued ahead of these, and the
// close is what wakes it to fold that chunk in front of them. Clearing the slot
// and draining under one st.mu hold is what keeps a publish out of the middle —
// publishing goes to the gap from the moment the slot is cleared, and the queue
// is only ever sent to under st.mu.
func (st *stream) detach(conn net.Conn) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.conn != conn {
		return
	}
	st.conn = nil
	st.releaseLocked()
	if q := st.ch; q != nil {
		st.ch = nil
		close(q)
		for v := range q {
			st.gap = append(st.gap, v...)
		}
		st.trimGap()
	}
}

// detachIntoGap is the detach of a stream whose write to its client failed: the
// bytes that never went out are not lost — they head the gap buffer the next
// client replays, ahead of everything buffered after them and in order (AC2).
// b is the chunk this leg dequeued before the queue's current contents were ever
// published, so b goes in first and the queue follows in its own order.
func (st *stream) detachIntoGap(conn net.Conn, b []byte) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.conn == conn {
		st.conn = nil
		st.releaseLocked()
		if q := st.ch; q != nil {
			st.ch = nil
			st.gap = append(st.gap, b...)
			close(q)
			for v := range q {
				st.gap = append(st.gap, v...)
			}
			st.trimGap()
			return
		}
	}
	// The gap was already re-armed by the read leg, which drained its queue into
	// the gap: prepend, so the bytes that failed to go out stay ahead of them.
	st.gap = append(append(make([]byte, 0, len(b)+len(st.gap)), b...), st.gap...)
	st.trimGap()
}

// closeStreams closes every live stream after its queue drains.
func (s *server) closeStreams() {
	for _, st := range s.streams {
		st.mu.Lock()
		if st.ch != nil {
			close(st.ch)
			st.ch = nil
		}
		st.releaseLocked()
		st.mu.Unlock()
	}
}

// releaseLocked names the moment the live slot is free for the attach that
// armed it. The caller holds st.mu.
func (st *stream) releaseLocked() {
	if ch := st.released; ch != nil {
		st.released = nil
		close(ch)
	}
}

// slotReleased answers the release channel of the stream's current attach: the
// channel closes when that client's slot frees, and is nil while no client
// holds the slot.
func (st *stream) slotReleased() <-chan struct{} {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.released
}

// watchExit streams the runner's one exit event, then closes.
func (s *server) watchExit(conn net.Conn, enc *json.Encoder) {
	ch := make(chan ExitEvent, 1)
	s.exitMu.Lock()
	if s.exitEvent != nil {
		ev := *s.exitEvent
		s.exitMu.Unlock()
		_ = writeFrame(enc, Reply{OK: true, Running: false})
		_ = writeFrame(enc, ev)
		return
	}
	s.exitWatch[ch] = true
	s.exitMu.Unlock()
	defer func() {
		s.exitMu.Lock()
		delete(s.exitWatch, ch)
		s.exitMu.Unlock()
	}()
	if err := writeFrame(enc, Reply{OK: true, Running: true, PID: s.pid()}); err != nil {
		return
	}
	select {
	case ev := <-ch:
		_ = writeFrame(enc, ev)
	case <-s.done:
		s.exitMu.Lock()
		ev := s.exitEvent
		s.exitMu.Unlock()
		if ev != nil {
			_ = writeFrame(enc, *ev)
		}
	}
}

// pump copies one output pipe to the sink until every writer of it is gone.
func pump(r *os.File, sink func([]byte)) {
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			sink(append([]byte(nil), buf[:n]...))
		}
		if err != nil {
			_ = r.Close()
			return
		}
	}
}
