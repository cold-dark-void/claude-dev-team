package agent

import (
	"context"
	"errors"
	"fmt"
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

// SPEC-060 CDT-891 (the QA-bounce proof): the quiet shutdown IS the cancellation,
// not a leg's own failure. chiefd's SIGTERM closes the supervision context and the
// loop's tick is ready in the same instant, so the select splits the two and a leg
// wakes to find its first write answering context.Canceled. That cause is chiefd's
// restart (SPEC-044 M8), so the release is the restart release: the shim-supervised
// runner rides with its turn (SPEC-044 CDT-829 AC6) and a runner this agent only
// reattached is never signalled (SPEC-044 CDT-840 AC1). Pre-fix the leg's road
// spoke Stop(0) — the upgrade's quiet shutdown SIGKILLed the runner it had just
// adopted, which is how control-plane/cmd/chiefd's
// TestRecoveryStartedShimRidesTheUpgrade failed 3/150 runs (2/100 on master, the
// same assertion, no CDT-891 change involved).
func TestACancelledLegReleaseLeavesTheAdoptedRunnerRiding(t *testing.T) {
	a := &Agent{Diagnostics: io.Discard}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// A leg that failed for its own cause on a live context keeps its own road:
	// this reading releases nothing.
	live := newFakeShim(t, runningStatus(4242))
	liveProc, err := newShimProcess(live, io.Discard, io.Discard)
	if err != nil {
		t.Fatalf("attach the live-context shim: %v", err)
	}
	if a.releaseLoopCancel(context.Background(), "CDT-891-live", liveProc,
		errors.New("journal is busy")) {
		t.Error("a leg failure on a live context read as the quiet shutdown")
	}
	if got := atomic.LoadInt32(&live.closes); got != 0 {
		t.Errorf("the live-context reading closed the shim connection %d times, want 0", got)
	}

	// A cancelled context whose leg failed for another cause is that cause: the
	// cancellation reading answers only to the cancellation.
	cause := newFakeShim(t, runningStatus(4242))
	causeProc, err := newShimProcess(cause, io.Discard, io.Discard)
	if err != nil {
		t.Fatalf("attach the other-cause shim: %v", err)
	}
	if a.releaseLoopCancel(ctx, "CDT-891-cause", causeProc, errors.New("journal is busy")) {
		t.Error("a leg that failed for its own cause on a closed context read as the shutdown")
	}
	if got := atomic.LoadInt32(&cause.closes); got != 0 {
		t.Errorf("the other-cause reading closed the shim connection %d times, want 0", got)
	}

	// The cancellation is the shutdown: the shim-supervised runner rides, with no
	// verb past the shim.
	fs := newFakeShim(t, runningStatus(4242))
	proc, err := newShimProcess(fs, io.Discard, io.Discard)
	if err != nil {
		t.Fatalf("attach the shim: %v", err)
	}
	if !a.releaseLoopCancel(ctx, "CDT-891", proc,
		fmt.Errorf("agent: heartbeat: append the row: %w", context.Canceled)) {
		t.Fatal("the leg the cancellation failed read as the leg's own failure, whose road " +
			"stops the runner the restart is meant to hand over")
	}
	if got := fs.nStops(); got != 0 {
		t.Errorf("the cancelled leg spoke %d stop verbs past the shim, want 0 "+
			"(SPEC-044 CDT-829 AC6)", got)
	}
	if len(fs.signals) != 0 {
		t.Errorf("the cancelled leg sent %v past the shim, want no signal", fs.signals)
	}
	if got := atomic.LoadInt32(&fs.closes); got != 1 {
		t.Errorf("the cancelled-leg release closed the shim connection %d times, want the "+
			"detach's 1", got)
	}
	if rep, err := fs.Status(); err != nil || !rep.Running {
		t.Errorf("the shim reports %+v (err %v) after the cancelled-leg release, want a live "+
			"runner", rep, err)
	}

	// A plain child is the quiet shutdown's other shape: M8 stops it, the restart
	// re-spawns a fresh attempt.
	child := &spyProcess{done: make(chan error, 1)}
	if !a.releaseLoopCancel(ctx, "CDT-891-child", child, context.Canceled) {
		t.Fatal("the cancelled leg read as the leg's own failure for a plain child")
	}
	if child.stops != 1 {
		t.Errorf("the cancelled-leg release left its own child at %d stops, want 1", child.stops)
	}
}
