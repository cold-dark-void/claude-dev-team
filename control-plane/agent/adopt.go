package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// EnvTakeoverRevert is the CDT-840 AC3 red seam. Set to 1, the takeover runs
// as the 2026-12-15 build did: it confirms a taken run from its own claim row
// alone, and an adoption leg that cannot record the runner stops the runner it
// reattached. The variable exists so the spec's red/green proof can reproduce
// the pre-fix behavior in-binary on the fixed build — the fixture arms set it
// and no product path ever does (SPEC-044 CDT-840 AC3).
const EnvTakeoverRevert = "DEVTEAM_CDT840_REVERT"

// TakeoverReverted reports whether the red seam is armed.
func TakeoverReverted() bool { return os.Getenv(EnvTakeoverRevert) == "1" }

// Adopter is the node agent's reattach verb (SPEC-044 CDT-829 AC2): the host
// adapter asks for it through the optional seam, so a node agent that carries
// no shim route is unchanged and every existing fake keeps its shape.
type Adopter interface {
	AdoptSupervise(ctx context.Context, eng *journal.Engine, req StartRequest,
		sessionOut io.Writer) error
}

// adopter is the runner shape the adoption needs: a runner that supervises a
// runner process it did not spawn. control-plane/shim's route answers it
// (agent.ShimRunner); the native and container runners do not.
type adopter interface {
	Adopt(runID string) (Process, error)
}

// AdoptWithRunner is the adoption verb on the run's registered runner: the run
// keeps the host process it already has, and this agent becomes the session's
// client again (SPEC-044 CDT-829 AC2).
func (a *Agent) AdoptWithRunner(ctx context.Context, eng *journal.Engine,
	req StartRequest, r Runner) error {
	if err := validRunID(req.RunID); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("%w: set $%s or the runner key of the node config",
			ErrNoRunnerSelected, EnvRunner)
	}
	if _, ok := r.(adopter); !ok {
		return fmt.Errorf("%w: the %s runner carries no shim reattach route",
			ErrNoRunnerSelected, r.Name())
	}
	epoch := a.registerRunnerHost(req.RunID, r, req.Host)
	defer a.releaseRunner(req.RunID, epoch)
	return a.adoptRun(ctx, eng, req)
}

// adoptRun is the start verb without the start: claim the lease, re-derive the
// admission slot, attach to the live shim, and run the same supervision loop.
//
// What it does not do is the AC2 contract: no spawn intent row (so no attempt
// increment), no handshake (the session the old client opened is open — writing
// the handshake again would open a second one), no new event kind. The claim
// row is the takeover record, the stint row names the road, and every row after
// them is the loop's own.
func (a *Agent) adoptRun(ctx context.Context, eng *journal.Engine, req StartRequest) (retErr error) {
	m := run.New(eng, req.RunID)
	if a.Now != nil {
		m.Now = a.Now
	}
	var token int64
	claimed := false
	supervisionEntered := false
	var adoptedProc Process
	defer func() {
		if retErr == nil || !claimed || errors.Is(retErr, context.Canceled) || supervisionEntered {
			return
		}
		if adoptedProc != nil {
			if st, err := m.State(context.Background()); err == nil {
				_ = a.closeAdoptedStart(context.Background(), m, token, st, adoptedProc, retErr)
			}
			return
		}
		_ = a.failSpawn(context.Background(), m, token, req.RunID, 0, 0, nil, retErr)
	}()
	st0, err := m.State(ctx)
	if err != nil {
		return err
	}
	if st0.Status == journal.StatusHalted && !resumesHalt(st0, req.OperatorResume) {
		return fmt.Errorf("%w: %s", ErrHaltState, st0.Name())
	}
	// One supervisor per run, the start verb's rule: a live pidfile names a
	// chiefd that is still supervising this run, and an adoption would put two
	// clients on one session.
	if pidRec, pidErr := readPIDFile(req.RunID); pidErr != nil {
		return pidErr
	} else if err := a.refuseLiveSupervisor(ctx, m, req, pidRec); err != nil {
		return err
	}

	// The re-adoption's premise renderer must travel with the verb: the run's
	// PENDING premise row carries the text, and the crash window it names is
	// performed on the session this client just took over (SPEC-044 CDT-665).
	token, err = a.claim(ctx, m, req)
	if err != nil {
		return err
	}
	claimed = true
	if st, err := m.State(ctx); err == nil && st.Status == journal.StatusHalted &&
		resumesHalt(st, req.OperatorResume) {
		if req.CorrectionResume {
			if err := m.ResumeCorrection(ctx, a.owner(), token); err != nil {
				return err
			}
		} else if err := m.Resume(ctx, a.owner(), token); err != nil {
			return err
		}
	}
	var adm Admitter
	if req.admits() {
		adm = a.admitter(eng)
		if err := adm.Preflight(req.queueRequest()); err != nil {
			return err
		}
	}
	var ad *admission
	if adm != nil {
		ad = &admission{adm: adm, req: req.queueRequest(), token: token}
		// The halt, complete, and fail verbs close the run's held slot in their own
		// transaction (SPEC-044 CDT-838 AC1).
		m.Slots = ad.releaser()
		proceed, err := a.admit(ctx, m, ad)
		if err != nil || !proceed {
			return err
		}
	}

	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	spawnSeq := st.LastSeq
	proc, err := a.attachShim(ctx, m, token, req.RunID)
	adoptedProc = proc
	if err != nil {
		return err
	}
	// Adoption reuses an already-open session and writes no session/new
	// handshake, so it does not register the fresh-start per-host bound; the
	// premise poll keeps its legacy clock unless a reload bound is present.
	supervisionEntered = true
	return a.supervise(ctx, m, token, req.RunID, proc,
		&premiseDelivery{text: req.Premise, frame: req.PremiseFrame, resumeSuppressesPremiseFallback: true},
		// No continue prompt: the adopted session was never unloaded, so
		// nothing the parent is waiting on ended (SPEC-054 AC8 names the
		// resumes that load a session back).
		&continueDelivery{},
		// No handshake: the adopted session is already open, and the frames
		// that open it belong to the client that ran before the restart.
		&handshake{dir: inheritedDir()}, ad, true, spawnSeq)
}

// attachShim reconnects this agent to the run's live shim, records the process
// it adopted, and journals the road the run took.
//
// Every failure leg releases the shim and returns the error: an adoption owns
// nothing of the runner it reattached, so a leg that cannot record the adoption
// leaves the runner, its transient scope, and its socket exactly as they were
// (SPEC-044 CDT-840 AC1). Stopping the adopted runner is the takeover ending a
// shim scope — the 2026-12-15 upgrade lost CDT-828's and CDT-742-r3's turns
// that way, with no journal row and no log line left to name it. What happens to
// a runner this agent could not adopt belongs to the caller's road: the
// takeover's refusal line, then the next pass.
func (a *Agent) attachShim(ctx context.Context, m *run.Machine, token int64,
	runID string) (Process, error) {
	ad, ok := a.runRunner(runID).(adopter)
	if !ok {
		return nil, fmt.Errorf("%w: the run's runner carries no shim reattach route",
			ErrNoRunnerSelected)
	}
	unlockAttempt, err := lockRunAttemptExclusive(runID)
	if err != nil {
		return nil, err
	}
	defer unlockAttempt()
	proc, err := ad.Adopt(runID)
	if err != nil {
		if proc != nil {
			return proc, a.adoptLegFailed(runID, proc, "adopt the runner", err)
		}
		return nil, err
	}
	st, err := m.State(ctx)
	if err != nil {
		return proc, a.adoptLegFailed(runID, proc, "read the run state", err)
	}
	runSeq := latestEffectSeq(st, EffectStart)
	if runSeq == 0 {
		runSeq = st.LastSeq
	}
	setRunSeq(proc, runSeq)
	rec := pidRecord{RunnerPID: proc.PID(), SupervisorPID: os.Getpid(),
		StartedTS: time.Now().Unix(), RunSeq: runSeq,
		RunnerType: a.runRunner(runID).Name()}
	if socketed, ok := proc.(shimSocketed); ok {
		rec.ShimSocket = socketed.ShimSocket()
	}
	if err := writePIDRecordSerialized(runID, rec); err != nil {
		return proc, a.adoptLegFailed(runID, proc, "record the adopted runner", err)
	}
	if err := a.closeAdoptedStart(ctx, m, token, st, proc, nil); err != nil {
		return proc, a.adoptLegFailed(runID, proc, "close the pending start", err)
	}
	// The road the journal names (SPEC-044 CDT-829 AC5): the adoption reattached
	// to the attempt the run already had — the count of start intents is
	// unchanged — while the fallback row names a fresh one.
	label := fmt.Sprintf("adopted attempt %d", countEffects(st, EffectStart))
	if err := m.Stint(ctx, a.owner(), token, label); err != nil {
		return proc, a.adoptLegFailed(runID, proc, "journal the adoption", err)
	}
	return proc, nil
}

func (a *Agent) closeAdoptedStart(ctx context.Context, m *run.Machine, token int64,
	st *journal.State, proc Process, cause error) error {
	pending, found := pendingIntent(st, EffectStart)
	if !found {
		return nil
	}
	outcome := map[string]any{"pid": proc.PID(), "attempt": countEffects(st, EffectStart)}
	if cause != nil {
		outcome["error"] = cause.Error()
	}
	_, err := m.Outcome(ctx, a.owner(), token, pending.Seq, EffectStart, outcome)
	return err
}

// adoptLegFailed is one adoption leg's outcome. The fixed leg releases the
// runner and names the leg on the diagnostics channel; the red seam arms the
// pre-fix leg, which stopped the runner it had reattached — the scope end the
// 2026-12-15 upgrade rode — and left no row and no line behind
// (SPEC-044 CDT-840 AC1/AC3).
func (a *Agent) adoptLegFailed(runID string, proc Process, leg string, err error) error {
	if TakeoverReverted() {
		_ = proc.Stop(0)
		return err
	}
	a.releaseAdopted(runID, proc, leg, err)
	return err
}

// releaseAdopted is an adoption failure leg's release (SPEC-044 CDT-840 AC1):
// the runner belongs to its shim, never to this agent, so the leg detaches the
// connection and names the leg that failed on the diagnostics channel. A silent
// release is what made the 2026-12-15 incident unreadable: the runner was gone,
// the journal carried only the claim row, and nothing named the leg that did it.
func (a *Agent) releaseAdopted(runID string, proc Process, leg string, err error) {
	if d, ok := proc.(shimDetacher); ok {
		d.Detach()
	}
	out := a.Diagnostics
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintf(out, "agent: the adoption of run %s failed to %s: %v — the runner (pid %d), "+
		"its shim scope, and its socket are left running (SPEC-044 CDT-840 AC1)\n",
		runID, leg, err, proc.PID())
}
