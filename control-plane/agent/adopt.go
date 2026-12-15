package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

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
	epoch := a.registerRunner(req.RunID, r)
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
func (a *Agent) adoptRun(ctx context.Context, eng *journal.Engine, req StartRequest) error {
	m := run.New(eng, req.RunID)
	if a.Now != nil {
		m.Now = a.Now
	}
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
	} else if pidRec.live() {
		return fmt.Errorf("%w: pid %d supervises %s", ErrRunning, pidRec.SupervisorPID, req.RunID)
	}

	// The re-adoption's premise renderer must travel with the verb: the run's
	// PENDING premise row carries the text, and the crash window it names is
	// performed on the session this client just took over (SPEC-044 CDT-665).
	token, err := a.claim(ctx, m, req)
	if err != nil {
		return err
	}
	if st, err := m.State(ctx); err == nil && st.Status == journal.StatusHalted &&
		resumesHalt(st, req.OperatorResume) {
		if err := m.Resume(ctx, a.owner(), token); err != nil {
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

	proc, err := a.attachShim(ctx, m, token, req.RunID)
	if err != nil {
		return err
	}
	return a.supervise(ctx, m, token, req.RunID, proc,
		&premiseDelivery{text: req.Premise, frame: req.PremiseFrame},
		// No handshake: the adopted session is already open, and the frames
		// that open it belong to the client that ran before the restart.
		&handshake{dir: inheritedDir()}, ad)
}

// attachShim reconnects this agent to the run's live shim, records the process
// it adopted, and journals the road the run took.
func (a *Agent) attachShim(ctx context.Context, m *run.Machine, token int64,
	runID string) (Process, error) {
	ad, ok := a.runRunner(runID).(adopter)
	if !ok {
		return nil, fmt.Errorf("%w: the run's runner carries no shim reattach route",
			ErrNoRunnerSelected)
	}
	proc, err := ad.Adopt(runID)
	if err != nil {
		return nil, err
	}
	rec := pidRecord{RunnerPID: proc.PID(), SupervisorPID: os.Getpid(),
		StartedTS:  time.Now().Unix(),
		RunnerType: a.runRunner(runID).Name()}
	if socketed, ok := proc.(shimSocketed); ok {
		rec.ShimSocket = socketed.ShimSocket()
	}
	if err := writePIDRecord(runID, rec); err != nil {
		_ = proc.Stop(0)
		return nil, err
	}
	st, err := m.State(ctx)
	if err != nil {
		_ = proc.Stop(0)
		return nil, err
	}
	// The road the journal names (SPEC-044 CDT-829 AC5): the adoption reattached
	// to the attempt the run already had — the count of start intents is
	// unchanged — while the fallback row names a fresh one.
	label := fmt.Sprintf("adopted attempt %d", countEffects(st, EffectStart))
	if err := m.Stint(ctx, a.owner(), token, label); err != nil {
		_ = proc.Stop(0)
		return nil, err
	}
	return proc, nil
}
