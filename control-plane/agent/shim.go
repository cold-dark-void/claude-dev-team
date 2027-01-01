package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// ShimConn is the shim socket contract the agent speaks through
// (SPEC-044 CDT-829). control-plane/shim's *Client satisfies it; a test injects
// a stand-in and drives the runner route without a systemd manager.
type ShimConn interface {
	// Status is the one-frame reading: version, pid, liveness, exit code.
	Status() (shim.Reply, error)
	// Write delivers bytes to the runner's stdin.
	Write(data string, requestID int) (shim.Reply, error)
	// Stop signals the runner and waits for its exit.
	Stop(grace time.Duration) (shim.Reply, error)
	// Signal sends one numbered signal.
	Signal(sig syscall.Signal) (shim.Reply, error)
	// Attach opens one output stream: the gap buffer, then live bytes.
	Attach(name string) (*shim.Stream, error)
	// WatchExit blocks for the runner's exit event.
	WatchExit() (shim.ExitEvent, error)
	// Path is the socket this client speaks to.
	Path() string
	// Close releases the client.
	Close() error
}

// shimSocketed is the runner process that names the shim socket it is
// supervised through: the stop verb and the pid record both need it, so a
// stop and an orphan kill reach the runner through its shim and never as a
// signal past it (SPEC-044 CDT-829 AC5).
type shimSocketed interface{ ShimSocket() string }

// ShimSocket is the socket this runner's shim serves.
func (p *shimProcess) ShimSocket() string { return p.conn.Path() }

// shimRunnerLive reports whether the socket answers with a live runner. A
// socket that answers nothing is a stale file: the shim is gone and its runner
// went with it, so the file is removed here and the next scan meets no stale
// shim twice (SPEC-044 CDT-829 AC5).
func shimRunnerLive(path string) (bool, error) {
	c := shim.NewClient(path)
	rep, err := c.Status()
	if err != nil {
		if rmErr := os.Remove(path); rmErr == nil {
			os.Remove(filepath.Dir(path))
		}
		return false, nil
	}
	return rep.Running, nil
}

// stopViaShim stops one run's runner through its shim: SIGTERM, then SIGKILL
// after the grace, and the shim ends with the runner, so the transient scope
// ends and the socket file goes with it (SPEC-044 CDT-829 AC5). An absent
// socket is the answer a caller expects after the shim already exited: the
// runner is gone with it, which is the outcome the stop asked for.
func stopViaShim(path string, grace time.Duration) error {
	conn, err := net.Dial("unix", path)
	if err != nil {
		if os.IsNotExist(err) || errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return fmt.Errorf("agent: dial the shim socket %s: %w", path, err)
	}
	defer conn.Close()
	c := shim.NewClient(path)
	if _, err := c.Stop(grace); err != nil {
		return fmt.Errorf("agent: stop through the shim %s: %w", path, err)
	}
	return nil
}

// ShimLaunch is the launch seam: start one run's shim and answer its client.
// control-plane/shim's Launcher.Launch matches it.
type ShimLaunch func(spec shim.Spec) (ShimConn, error)

// ShimAttach is the reattach seam: reconnect to one live shim with no spawn
// (SPEC-044 CDT-829 AC2's adoption).
type ShimAttach func(runID string) (ShimConn, error)

// idleSeeder is the capture's idle-seed seam (SPEC-058 AC2): the reattached
// capture is handed the shim's fresh reading before the streams attach.
type idleSeeder interface{ NoteIdle(bool) }

// ShimAvailability is the AC1 host condition: can a runner leave this process's
// cgroup at all, and why not.
type ShimAvailability func() (ok bool, why string)

// ShimRunner is the shim-backed native runner (SPEC-044 CDT-829): the runner
// process and its stdio live in the run's own shim, outside this process and
// its cgroup, so a chiefd restart leaves the run's host process alive with the
// same pid and stdio peer (AC1), and a restarted chiefd reattaches through the
// shim's socket (AC2).
//
// It is the native runner wherever the shim is not an option: the embedded
// Native carries the capture readings (the session id, the progress time, the
// session-text tail, the turn end — every one of them reads the same sink this
// runner drains into) and answers the AC1 fallback, today's child spawn, when
// the host runs no `systemd-run --user --scope`.
type ShimRunner struct {
	Native

	// Launch starts one run's shim. Nil means the shim route is off: every
	// start rides the native child spawn unchanged.
	Launch ShimLaunch
	// Attach reconnects to a live shim. Nil means this runner adopts nothing.
	Attach ShimAttach
	// Available is the AC1 probe. Nil means the shim route is available.
	Available ShimAvailability

	// Warn is where the AC1 warning lands, nil meaning os.Stderr.
	Warn io.Writer

	// warned is the once-flag of the AC1 warning. It is a pointer so a run can
	// carry its own ShimRunner value (the adapter names the runner per run,
	// CDT-805 AC3) and still share one warning across them.
	Warned *atomic.Bool
}

// Name is the runner's selection token: a shim-backed runner is the native
// runner with its process owned elsewhere, not a new runner type.
func (r *ShimRunner) Name() RunnerType { return RunnerNative }

// available is the AC1 condition, answered once per process and cached.
func (r *ShimRunner) available() (bool, string) {
	if r.Launch == nil {
		return false, "the shim route is not configured on this node"
	}
	if r.Available == nil {
		return true, ""
	}
	return r.Available()
}

// warnNoScope writes AC1's warning exactly once per process: a host without
// `systemd-run --user --scope` runs the native child spawn, and its runs take
// the takeover re-spawn on a restart.
func (r *ShimRunner) warnNoScope(why string) {
	warned := r.Warned
	if warned == nil {
		warned = new(atomic.Bool)
		r.Warned = warned
	}
	if !warned.CompareAndSwap(false, true) {
		return
	}
	w := r.Warn
	if w == nil {
		w = os.Stderr
	}
	fmt.Fprintf(w, "warning: chief-shim is unavailable, so the runner rides this process's "+
		"cgroup and takes the takeover re-spawn on a restart (SPEC-044 CDT-829 AC1): %s\n", why)
}

// Start spawns the run's shim and supervises the runner through it. A host that
// cannot scope a process falls back to the native child spawn with the AC1
// warning, and such a run takes the CDT-660 fallback on the next restart.
func (r *ShimRunner) Start(spec Spec) (Process, error) {
	if spec.Command == "" {
		return nil, ErrNoCommand
	}
	ok, why := r.available()
	if !ok {
		r.warnNoScope(why)
		return r.Native.Start(spec)
	}
	conn, err := r.Launch(shim.Spec{
		RunID:   spec.RunID,
		Command: spec.Command,
		Args:    spec.Args,
		// The environment is resolved here, the native runner's own rule: the
		// cap keys are per run and the host adapter's proven-name table owns
		// the channel (SPEC-046 AC3).
		Env: childEnv(os.Environ(), spec.Env),
		Dir: spec.Dir,
		// The journal the run rides is the shim's owner: the sweep and the
		// takeover of every other chiefd read the record and stand down
		// (SPEC-052 CDT-841 AC2).
		Owner: spec.JournalPath,
	})
	if errors.Is(err, shim.ErrNoScope) {
		// The per-run reading of AC1: this run cannot get a scope or a bindable
		// socket, so it rides today's child spawn and the AC5 fallback.
		r.warnNoScope(err.Error())
		return r.Native.Start(spec)
	}
	if err != nil {
		return nil, err
	}
	return newShimProcess(conn, sink(r.Native.Stdout, os.Stdout), sink(r.Native.Stderr, os.Stderr))
}

// Adopt reconnects to the run's live shim and supervises the runner that is
// already running (SPEC-044 CDT-829 AC2): no spawn, no new attempt, and the
// stream replays the gap buffer of the chiefd gap before live output.
func (r *ShimRunner) Adopt(runID string) (Process, error) {
	if r.Attach == nil {
		return nil, fmt.Errorf("%w: this runner carries no shim reattach route", ErrNotRunning)
	}
	conn, err := r.Attach(runID)
	if err != nil {
		return nil, err
	}
	rep, err := conn.Status()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !rep.Running {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: the shim of run %s reports an exited runner (code %d)",
			ErrNotRunning, runID, rep.Code)
	}
	// The fresh reattach reading supersedes the probe's (SPEC-058 AC2): a shim
	// that decoded a turn-end while chiefd was down answers idle true, and the
	// capture is seeded before the streams attach, so the gap replay's frames
	// decode after the seed and win. nil is unknown (an old shim): no seed.
	if rep.Idle != nil {
		if seeder, ok := r.Native.Stdout.(idleSeeder); ok {
			seeder.NoteIdle(*rep.Idle)
		}
	}
	p, err := newShimProcess(conn, sink(r.Native.Stdout, os.Stdout),
		sink(r.Native.Stderr, os.Stderr))
	if err != nil {
		return nil, err
	}
	p.pid = rep.PID
	return p, nil
}

// shimWarned is the process-wide once-flag of the AC1 warning: every run's own
// ShimRunner value shares it, so a node without a scope says it once.
var shimWarned = new(atomic.Bool)

// EnvShimBin is the shim-binary selection: a path to chief-shim, `off` to
// disable the shim route outright, unset to use the binary beside this
// executable. It mirrors control-plane/shim's own selection, read here so the
// `off` value can refuse the route before a probe runs.
const EnvShimBin = shim.EnvShimBin

// NewShimRunner returns the shim-backed runner over one native runner's sinks
// (SPEC-044 CDT-829). $DEVTEAM_CHIEF_SHIM=off answers the plain native runner:
// the node then runs exactly as it did before the shim, and every run takes the
// CDT-660 fallback on a restart.
func NewShimRunner(n Native) Runner {
	switch bin := strings.TrimSpace(os.Getenv(EnvShimBin)); bin {
	case "off", "no", "0", "none":
		return n
	}
	l := &shim.Launcher{Bin: strings.TrimSpace(os.Getenv(EnvShimBin)), Warn: io.Discard}
	return &ShimRunner{
		Native:    n,
		Warned:    shimWarned,
		Available: l.Available,
		Launch: func(spec shim.Spec) (ShimConn, error) {
			c, err := l.Launch(spec)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		Attach: func(runID string) (ShimConn, error) {
			c, err := shim.DialRun(runID)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
	}
}

const shimStderrTailBytes = 4096

type shimStderrTail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *shimStderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(p) >= shimStderrTailBytes {
		t.buf = append(t.buf[:0], p[len(p)-shimStderrTailBytes:]...)
		return len(p), nil
	}
	t.buf = append(t.buf, p...)
	if len(t.buf) > shimStderrTailBytes {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-shimStderrTailBytes:]...)
	}
	return len(p), nil
}

func (t *shimStderrTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// shimProcess is one runner process this agent supervises through its shim
// (SPEC-044 CDT-829 AC1). The pid, the stdio peer, and the process all belong
// to the shim: this agent holds no pipe the session needs.
type shimProcess struct {
	conn ShimConn
	pid  int
	runMeta

	done       chan error
	pumps      sync.WaitGroup
	streams    []*shim.Stream
	closeOne   sync.Once
	stderrTail *shimStderrTail
}

// newShimProcess attaches the runner's two output streams and starts the pumps
// that feed this process's capture sinks — the same sinks the native runner
// drains, so every capture (session id, progress, tail, turn end) reads the
// stream unchanged across a reattach.
func newShimProcess(conn ShimConn, out, errOut io.Writer) (*shimProcess, error) {
	rep, err := conn.Status()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	tail := &shimStderrTail{}
	p := &shimProcess{conn: conn, pid: rep.PID, done: make(chan error, 1), stderrTail: tail}
	for _, name := range []string{shim.OpStdout, shim.OpStderr} {
		s, err := conn.Attach(name)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		p.streams = append(p.streams, s)
		w := out
		if name == shim.OpStderr {
			if errOut == nil {
				errOut = io.Discard
			}
			w = io.MultiWriter(errOut, tail)
		}
		p.pumps.Add(1)
		go func(s *shim.Stream, w io.Writer) {
			defer p.pumps.Done()
			_, _ = io.Copy(w, s.Conn)
			_ = s.Close()
		}(s, w)
	}
	go func() {
		ev, err := conn.WatchExit()
		// The exit frame lands before the streams close; drain the pumps so the
		// capture sees every line the runner wrote before the exit is reported.
		p.pumps.Wait()
		p.closeOne.Do(func() { _ = conn.Close() })
		switch {
		case err != nil:
			p.done <- err
		case ev.Code != 0:
			p.done <- &shimExitError{code: ev.Code, stderr: tail.String()}
		default:
			p.done <- nil
		}
	}()
	return p, nil
}

// shimExitError names the runner's exit code for the supervision loop's
// exitCode reading.
type shimExitError struct {
	code   int
	stderr string
}

func (e *shimExitError) Error() string {
	if e.stderr != "" {
		return fmt.Sprintf("agent: shim runner exited with code %d; stderr tail: %s", e.code, e.stderr)
	}
	return fmt.Sprintf("agent: shim runner exited with code %d", e.code)
}

// ExitCode is the code the runner exited with.
func (e *shimExitError) ExitCode() int { return e.code }

// StderrTail is the bounded runner stderr captured before the exit report.
func (e *shimExitError) StderrTail() string { return e.stderr }

// PID is the runner's OS process id — the shim's child, not this agent's.
func (p *shimProcess) PID() int { return p.pid }

// Done yields the wait result once the runner exits.
func (p *shimProcess) Done() <-chan error { return p.done }

// Wait blocks until the runner exits.
func (p *shimProcess) Wait() error { return <-p.done }

// Steer writes one control message to the runner's stdin through the shim. The
// message is untrusted text: it travels as data over the socket and the pipe,
// never as a command line.
//
// The frame's own request id rides the write as the in-flight id (SPEC-044
// CDT-829 AC2): the shim stores the newest one it was told about and reports it
// back, so a restarted chiefd continues the id space of the frames the previous
// client wrote and matches the response that ends the turn. It is the client's
// outbound JSON-RPC envelope — never host output — and the reading is
// best-effort: a frame with no id answers 0, which names nothing.
func (p *shimProcess) Steer(message string) error {
	if _, err := p.conn.Write(message+"\n", FrameRequestID(message)); err != nil {
		return fmt.Errorf("agent: steer through the shim of pid %d: %w", p.pid, err)
	}
	return nil
}

// FrameRequestID is the top-level "id" of one JSON-RPC frame, 0 when the line
// carries none. It is the canonical reader for both the agent package and the
// hostadapter (SPEC-057 CDT-855-C1 AC2).
func FrameRequestID(line string) int {
	id, ok := frameRequestID(line)
	if !ok {
		return 0
	}
	return id
}

// frameRequestID is FrameRequestID with the sentinel kept apart from the id:
// JSON-RPC id 0 is a real id — the Grok host asks its `ask_user_question` with
// id 0 (probe P-GK-ASK-2), and this client sends its `initialize` with the same
// id — so a caller that must watch one answers on the flag, never on the number
// (SPEC-044 CDT-854 review 2, SPEC-059 ### CDT-883 AC2). ok is false only for a
// frame that carries no id at all: a notification, a plain-text line, and a line
// that is not JSON.
func frameRequestID(line string) (int, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return 0, false
	}
	var frame struct {
		ID *int `json:"id"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil || frame.ID == nil {
		return 0, false
	}
	return *frame.ID, true
}

// Stop signals the runner through its shim and waits for the exit: SIGTERM,
// then SIGKILL after the grace. A grace of zero is SIGKILL now. The shim owns
// the process, so no signal is ever sent past it (SPEC-044 CDT-829 AC5).
func (p *shimProcess) Stop(grace time.Duration) error {
	if grace < 0 {
		return fmt.Errorf("%w: %s", ErrGraceInvalid, grace)
	}
	rep, err := p.conn.Stop(grace)
	if err != nil {
		return fmt.Errorf("agent: stop the shim of pid %d: %w", p.pid, err)
	}
	// The runner is gone; the exit leg still has to drain the streams and
	// report the code, which is what Done answers.
	select {
	case werr := <-p.done:
		return werr
	case <-time.After(shimStopWait):
	}
	if rep.Running {
		return fmt.Errorf("agent: the shim of pid %d reports a live runner after the stop", p.pid)
	}
	return nil
}

// shimStopWait bounds the wait for the shim's own exit report after a stop.
const shimStopWait = 30 * time.Second

// shimDetacher is the seam the quiet shutdown uses: a supervised process that
// can release this agent's hold and keep running.
type shimDetacher interface{ Detach() }

// Detach releases this agent's shim connection and both output streams and
// leaves the runner running (SPEC-044 CDT-829 AC6). The shim sees its client
// leave and re-arms the gap buffering of each stream, so the bytes the runner
// writes in the chiefd gap are replayed to the client that reconnects (AC2).
// It speaks no verb: the stop verb belongs to an operator's stop and to the
// named halts, never to a restart.
func (p *shimProcess) Detach() {
	for _, s := range p.streams {
		_ = s.Close()
	}
	p.closeOne.Do(func() { _ = p.conn.Close() })
}

// Signal sends one signal to the runner through its shim.
func (p *shimProcess) Signal(sig syscall.Signal) error {
	if _, err := p.conn.Signal(sig); err != nil {
		return fmt.Errorf("agent: signal the shim of pid %d: %w", p.pid, err)
	}
	return nil
}
