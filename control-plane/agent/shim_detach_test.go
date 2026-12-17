package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// nStops is the number of stop verbs the shim heard.
func (f *fakeShim) nStops() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.stops)
}

// recordingTripwire is a TripwireReleaser that counts the releases it is asked
// for, so a test can name the session a release names.
type recordingTripwire struct {
	mu       sync.Mutex
	released []string
}

func (r *recordingTripwire) Release(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.released = append(r.released, sessionID)
}

func (r *recordingTripwire) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.released)
}

// streamRefused reports whether the shim's write end of one stream now fails:
// the detach closed this side, so the shim sees its client leave (the shim's
// own detach rule re-arms the gap buffer behind it).
func streamRefused(t *testing.T, fs *fakeShim, name string) bool {
	t.Helper()
	c := fs.server(t, name)
	_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := c.Write([]byte("after the detach\n"))
	return err != nil
}

// AC6 (SPEC-044 CDT-829): a chiefd restart is the M8 quiet shutdown of the
// supervision, and a shim-supervised run rides it. The agent releases its socket
// and its streams and leaves the runner running for the next chiefd: the shim
// hears no stop verb, the journal gains no row, the handover record keeps
// naming the socket, and the run's host session lives on — so its tripwire
// slots stay held, which is what the parked-session rule already requires of a
// session that is still working (SPEC-044 CDT-731 AC1).
func TestQuietShutdownOfAShimRunDetaches(t *testing.T) {
	eng := newEngine(t)
	// A wide stall limit keeps the heartbeat out of the measured window.
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	runID := "CDT-829-restart"
	// The runner pid is this test process: it answers "alive" for the whole
	// test, so a stop verb is the only way this run can die.
	fs := newFakeShim(t, runningStatus(os.Getpid()))
	var launched int32
	rel := &recordingTripwire{}
	a := &Agent{
		Runner: &ShimRunner{
			Native: Native{Stdout: io.Discard, Stderr: io.Discard},
			Launch: func(shim.Spec) (ShimConn, error) {
				atomic.AddInt32(&launched, 1)
				return fs, nil
			},
		},
		Tripwire: rel,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Supervise(ctx, eng, startReq(runID, "sleep 30")) }()
	waitRunner(t, eng, runID)
	before, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervisor exit = %v, want context.Canceled", err)
	}

	if got := fs.nStops(); got != 0 {
		t.Errorf("the quiet shutdown spoke %d stop verbs to the shim, want 0 (AC6)", got)
	}
	if atomic.LoadInt32(&launched) != 1 {
		t.Errorf("shim launches = %d, want the one start", launched)
	}
	if atomic.LoadInt32(&fs.closes) == 0 {
		t.Errorf("the detach never released the shim connection: the shim keeps a " +
			"client attached across the restart (AC2)")
	}
	rec, err := readPIDFile(runID)
	if err != nil || rec.RunnerPID <= 0 {
		t.Errorf("pidfile after the shutdown = %+v (err %v), want the handover record kept", rec, err)
	}
	if rec.ShimSocket == "" {
		t.Errorf("pidfile names no shim socket after the shutdown: %+v", rec)
	}
	if st := state(t, eng, runID); st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want running", st.Name())
	}
	after, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("journal rows went %d → %d across the shutdown, want no write", len(before), len(after))
	}
	if got := rel.count(); got != 0 {
		t.Errorf("tripwire releases = %d, want 0 — the session lives on (AC6)", got)
	}
}

// AC6: the detach is the shim's own detach contract — the streams close, the
// connection closes once, and the runner is left running with no verb.
func TestShimProcessDetachLeavesTheRunnerRunning(t *testing.T) {
	fs := newFakeShim(t, runningStatus(4242))
	p, err := newShimProcess(fs, io.Discard, io.Discard)
	if err != nil {
		t.Fatalf("attach the shim: %v", err)
	}
	p.Detach()
	if !streamRefused(t, fs, shim.OpStdout) || !streamRefused(t, fs, shim.OpStderr) {
		t.Error("the detach left a stream attached")
	}
	if got := fs.nStops(); got != 0 {
		t.Errorf("detach spoke %d stop verbs, want 0", got)
	}
	if len(fs.signals) != 0 {
		t.Errorf("detach sent %v past the shim, want no signal", fs.signals)
	}
	if got := atomic.LoadInt32(&fs.closes); got != 1 {
		t.Errorf("shim closes = %d, want the connection closed once", got)
	}
	if rep, err := fs.Status(); err != nil || !rep.Running {
		t.Errorf("the shim reports %+v (err %v) after the detach, want a live runner", rep, err)
	}
	// The detach is idempotent: a second call closes nothing twice.
	p.Detach()
	if got := atomic.LoadInt32(&fs.closes); got != 1 {
		t.Errorf("shim closes after a second detach = %d, want 1", got)
	}
}

// spyProcess is a Process that counts the verbs it is handed, for the release
// legs that judge a child this agent spawned rather than adopted.
type spyProcess struct {
	stops   int
	signals int
	done    chan error
}

func (p *spyProcess) PID() int           { return 4242 }
func (p *spyProcess) Done() <-chan error { return p.done }
func (p *spyProcess) Steer(string) error { return nil }
func (p *spyProcess) Signal(syscall.Signal) error {
	p.signals++
	return nil
}
func (p *spyProcess) Stop(time.Duration) error {
	p.stops++
	p.done <- nil
	return nil
}
func (p *spyProcess) Wait() error { return <-p.done }

// SPEC-044 CDT-840 AC1 read on the supervision loop's legs: a leg that cannot
// read the journal names this agent's own reading, never the runner's, so it
// releases an adopted runner to its shim and stops only a child it spawned. The
// park's leg reads the state on every tick (SPEC-054 AC1), so a journal this
// chiefd cannot answer must never end a run it only reattached.
func TestALoopLegReleaseLeavesTheAdoptedRunnerRunning(t *testing.T) {
	fs := newFakeShim(t, runningStatus(4242))
	proc, err := newShimProcess(fs, io.Discard, io.Discard)
	if err != nil {
		t.Fatalf("attach the shim: %v", err)
	}
	a := &Agent{Diagnostics: io.Discard}

	a.releaseLoopLeg("CDT-840-leg", proc, true, "read the park", errors.New("journal is busy"))

	if got := fs.nStops(); got != 0 {
		t.Errorf("the loop-leg release spoke %d stop verbs to an adopted runner, want 0 "+
			"(SPEC-044 CDT-840 AC1)", got)
	}
	if len(fs.signals) != 0 {
		t.Errorf("the loop-leg release sent %v past the shim, want no signal", fs.signals)
	}
	if got := atomic.LoadInt32(&fs.closes); got != 1 {
		t.Errorf("the release closed the shim connection %d times, want the detach's 1", got)
	}
	if rep, err := fs.Status(); err != nil || !rep.Running {
		t.Errorf("the shim reports %+v (err %v) after the release, want a live runner", rep, err)
	}

	stopped := &spyProcess{done: make(chan error, 1)}
	a.releaseLoopLeg("CDT-840-child", stopped, false, "read the park", errors.New("journal is busy"))
	if stopped.stops != 1 {
		t.Errorf("the loop-leg release stopped its own child %d times, want 1", stopped.stops)
	}
}
