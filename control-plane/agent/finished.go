package agent

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The finished-run close (SPEC-044 ### CDT-859 AC3): the Chief reads a run's
// session, finds it idle on a completed turn, and asks the two questions the
// supervision loop's own close legs ask — did the ticket ship, did the session
// print its banner. When one stands, the run is finished and its record must
// close the way a supervised close closes. This file is that close, reached from
// outside the supervision loop.
//
// The signals are the supervision loop's own words (workflowEnd's banner leg and
// shipped leg): the terminal row of a run closed on a finished workflow carries
// result.signal "banner" or "shipped" beside the evidence it matched.
const (
	// SignalShipped is the terminal signal of a run whose ticket shipped.
	SignalShipped = "shipped"
	// SignalBanner is the terminal signal of a run whose session printed the
	// plugin's completion banner.
	SignalBanner = "banner"
)

// ErrCloseRefused names a close the state machine refused: the state moved under
// the caller — a stop landed, a halt landed, the lease moved, the run is
// terminal. Nothing was touched (completeRun's rule), and the caller writes
// nothing further.
var ErrCloseRefused = errors.New("agent: the run's record refused the close")

// FinishedSignal is the finished-workflow close one caller hands another: the
// signal word the terminal row carries, the evidence the reader matched, and the
// release commit the shipped leg matched (empty for a banner close).
type FinishedSignal struct {
	Signal  string
	Matched string
	Commit  string
}

// CompleteFinished closes a running run on a finished-workflow signal a reader
// proved (SPEC-044 ### CDT-859 AC3). It is `completeRun`'s close order, reached
// from outside the supervision loop the banner and shipped legs live in: the
// slot goes back, the `run_completed` row lands with the signal and its
// evidence, and only then the host process is stopped and the run files removed.
// The row lands before the process is touched, so a close the machine refuses
// touches nothing.
//
// It runs on a `running` run and on nothing else (the plan's scope answer 5): a
// halted, suspended, parked, claimed, and terminal run answer ErrNotRunning, so
// a reader that asks about a run the journal does not call running closes
// nothing. The lease is the record's own — the verb presents the owner and token
// the live lease carries, the identity the run machine fences on.
//
// A host this process did not spawn is stopped through the seam the run's record
// names — the shim socket, the container, the runner pid — the same three arms
// the stop verb switches on. A record that names no runner is a run with no
// process to stop, and the close is the release, the row, and the files alone.
func (a *Agent) CompleteFinished(ctx context.Context, eng *journal.Engine,
	runID string, res FinishedSignal) error {
	if res.Signal != SignalShipped && res.Signal != SignalBanner {
		return fmt.Errorf("%w: finished signal %q is no close signal",
			journal.ErrInvalid, res.Signal)
	}
	if res.Matched == "" {
		return fmt.Errorf("%w: the finished close needs the evidence it matched",
			journal.ErrInvalid)
	}
	if err := validRunID(runID); err != nil {
		return err
	}
	m := run.New(eng, runID)
	if a.Now != nil {
		m.Now = a.Now
	}
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	if st.Status != journal.StatusRunning {
		return fmt.Errorf("%w: %s is %s", ErrNotRunning, runID, st.Name())
	}
	// The release the C5 ledger is owed, derived from its own row (the stop
	// verb's read): the close carries its own release, which the machine folds
	// into the completion transaction (SPEC-044 CDT-721-C4, CDT-838 AC1).
	ad := a.stopAdmission(ctx, eng, st)
	m.Slots = ad.releaser()

	proc, err := a.recordedProcess(runID)
	if err != nil {
		// The host is unprovable: complete nothing. The finding stands and the
		// next tick asks again — the close never lands ahead of a host it
		// cannot stop.
		return err
	}
	result := map[string]any{"exit_code": 0, "signal": res.Signal, "matched": res.Matched}
	if res.Commit != "" {
		result["commit"] = res.Commit
	}
	// No correction stays open across a terminal row (SPEC-057 CDT-855-C1 AC6),
	// the same close the supervision loop's legs run.
	if err := a.closeOpenSteers(ctx, m, st.Token, runID); err != nil {
		return err
	}
	if !a.completeRun(ctx, m, st.Token, runID, proc, ad, result) {
		return fmt.Errorf("%w: run %s close on signal %s", ErrCloseRefused, runID, res.Signal)
	}
	return nil
}

// recordedProcess is the host handle of a run this process did not spawn: the
// pidfile's own seam, taken through the plane's one stop-handle selection with
// the arm a close that outlives its host needs — a runner that already exited is
// nothing to stop, so a finished run whose host is gone still closes
// (SPEC-044 ### CDT-859 AC3). The shim and container arms are unchanged: their
// stops reach the host the record names.
func (a *Agent) recordedProcess(runID string) (Process, error) {
	rec, err := readPIDFile(runID)
	if err != nil {
		return nil, err
	}
	return a.stopHandle(rec, runID, true)
}

// shimHandle is the host handle of a shim-owned run. It stops and names the
// runner; it steers and signals nothing — the shim owns the process, and a
// handle that reached past it is the CDT-829 orphan.
type shimHandle struct {
	socket string
	pid    int
}

func (h *shimHandle) PID() int           { return h.pid }
func (h *shimHandle) Done() <-chan error { return nil }
func (h *shimHandle) Wait() error        { return nil }
func (h *shimHandle) Steer(string) error {
	return fmt.Errorf("%w: shim-owned run %s is steered through its shim socket",
		ErrNotRunning, h.socket)
}
func (h *shimHandle) Signal(syscall.Signal) error {
	return fmt.Errorf("%w: shim-owned run %s is stopped through its shim socket",
		ErrNotRunning, h.socket)
}
func (h *shimHandle) Stop(grace time.Duration) error {
	return stopViaShim(h.socket, grace)
}

// containerHandle is the host handle of a container run: the container outlives
// its client process, so the recorded pid reaches only the client.
type containerHandle struct {
	cs        containerStopper
	container string
	pid       int
}

func (h *containerHandle) PID() int           { return h.pid }
func (h *containerHandle) Done() <-chan error { return nil }
func (h *containerHandle) Wait() error        { return nil }
func (h *containerHandle) Steer(string) error {
	return fmt.Errorf("%w: container run %s is steered through its session",
		ErrNotRunning, h.container)
}
func (h *containerHandle) Signal(syscall.Signal) error {
	return fmt.Errorf("%w: container run %s is stopped by name",
		ErrNotRunning, h.container)
}
func (h *containerHandle) Stop(grace time.Duration) error {
	return h.cs.StopContainer(h.container, grace)
}

// noRunnerHandle is the host handle of a run that recorded no runner: a queued
// run, and the pre-pidfile window. Nothing is signalled and nothing that implies
// a signal is claimed — the close is the release, the row, and the files.
type noRunnerHandle struct{}

func (h *noRunnerHandle) PID() int           { return 0 }
func (h *noRunnerHandle) Done() <-chan error { return nil }
func (h *noRunnerHandle) Wait() error        { return nil }
func (h *noRunnerHandle) Steer(string) error {
	return fmt.Errorf("%w: the run recorded no runner process", ErrNotRunning)
}
func (h *noRunnerHandle) Signal(syscall.Signal) error {
	return fmt.Errorf("%w: the run recorded no runner process", ErrNotRunning)
}
func (h *noRunnerHandle) Stop(time.Duration) error { return nil }
