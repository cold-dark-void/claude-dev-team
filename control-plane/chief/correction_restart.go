package chief

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

const (
	// repairRowsOf excludes its bare prefix, so the durable target lives one
	// component below this prefix.
	cdt958CorrectionRestartTarget = "correction_restart:runner/"
	cdt958CorrectionRestartDetail = "correction not delivered after runner restart"
)

type cdt958RestartObservation struct {
	CorrectionSeq int64  `json:"correction_seq"`
	Message       string `json:"message"`
	Wire          string `json:"wire"`
}

func cdt958RestartRecords(st *journal.State) []repairRowOf[cdt958RestartObservation] {
	return repairRowsOf[cdt958RestartObservation](st, cdt958CorrectionRestartTarget,
		func(obs cdt958RestartObservation) bool { return obs.CorrectionSeq != 0 })
}

func cdt958PriorRestart(records []repairRowOf[cdt958RestartObservation], latest CorrectionReport) *repairRowOf[cdt958RestartObservation] {
	latestMessage, _ := cdt958CorrectionMessage(latest.Message)
	var prior *repairRowOf[cdt958RestartObservation]
	for i := range records {
		record := &records[i]
		message := record.Observation.Message
		if message == "" && record.Observation.Wire != "" {
			message, _ = cdt958CorrectionMessage(record.Observation.Wire)
		}
		if message != latestMessage || record.Observation.CorrectionSeq > latest.Seq {
			continue
		}
		if prior == nil || record.Observation.CorrectionSeq > prior.Observation.CorrectionSeq {
			prior = record
		}
	}
	return prior
}

func cdt958InjectedBetween(corrections []CorrectionReport, prior repairRowOf[cdt958RestartObservation], latest CorrectionReport) bool {
	latestMessage, _ := cdt958CorrectionMessage(latest.Message)
	for _, correction := range corrections {
		message, ok := cdt958CorrectionMessage(correction.Message)
		if !ok {
			message = correction.Message
		}
		if correction.Seq > prior.Observation.CorrectionSeq && correction.Seq < latest.Seq &&
			message == latestMessage && correction.State == CorrectionInjected {
			return true
		}
	}
	return false
}

// cdt958CorrectionMessage uses the host adapter's one wire decoder. A
// FrameSteerer intent already carries plain text, which that decoder accepts.
func cdt958CorrectionMessage(frame string) (string, bool) {
	_, message, ok := hostadapter.DecodeSteerFrame(frame)
	return message, ok
}

func cdt958DeadlineFailure(correction CorrectionReport) bool {
	if correction.State != CorrectionFailed || correction.Error == "" {
		return false
	}
	return strings.HasPrefix(correction.Error, agent.SteerQueueBoundPrefix) ||
		strings.HasPrefix(correction.Error, agent.SteerAnswerBoundPrefix)
}

func cdt958CancelledSession(live Liveness) bool {
	return live.Readable && live.LastEventKind == sessionEventTurnEnded &&
		live.LastEventOutcome == sessionOutcomeCancelled
}

func (c *Chief) cdt958RestartEvidence(ctx context.Context, runID string, repairSeq int64) bool {
	if repairSeq == 0 {
		return false
	}
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return false
	}
	for _, event := range events {
		if event.Seq > repairSeq && (event.Kind == journal.KindRunSuspended ||
			event.Kind == journal.KindRunResumed) {
			return true
		}
	}
	return false
}

// cdt958WaitRunner polls one wanted runner state. An empty wanted state means
// any state other than alive (the unload leg); otherwise it names the exact
// process state (the ready leg).
func (c *Chief) cdt958WaitRunner(ctx context.Context, runID, wantedState, message string) error {
	timer := time.NewTimer(c.startWait())
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		state := agent.ProbeRunner(runID).State
		if (wantedState == "" && state != agent.ProcessAlive) || state == wantedState {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("runner %s %s within %s", runID, message, c.startWait())
		case <-ticker.C:
		}
	}
}

func (c *Chief) cdt958RestartRunner(ctx context.Context, runID string) error {
	st, err := c.eng.RunState(ctx, runID)
	if err != nil {
		return err
	}
	if st.IsSuspended() {
		if _, err = c.Resume(ctx, runID); err != nil {
			return err
		}
		return c.cdt958WaitRunner(ctx, runID, agent.ProcessAlive, "did not restart")
	}
	if st.Status != journal.StatusRunning {
		return fmt.Errorf("runner %s is %s, not running", runID, st.Name())
	}
	if _, err := c.Suspend(ctx, runID, false); err != nil {
		return err
	}
	if err := c.cdt958WaitRunner(ctx, runID, "", "did not unload"); err != nil {
		return err
	}
	if _, err = c.Resume(ctx, runID); err != nil {
		return err
	}
	return c.cdt958WaitRunner(ctx, runID, agent.ProcessAlive, "did not restart")
}

func (c *Chief) cdt958Halt(ctx context.Context, st *journal.State) error {
	fresh, err := c.eng.RunState(ctx, st.RunID)
	if err != nil {
		return err
	}
	if fresh.Halt != nil && fresh.Halt.Reason == run.ReasonStalled &&
		fresh.Halt.Detail == cdt958CorrectionRestartDetail {
		return nil
	}
	if fresh.IsSuspended() {
		m := run.New(c.eng, fresh.RunID)
		m.Slots = c.Queue
		m.Now = c.now
		token, err := m.Claim(ctx, fresh.Owner, fresh.Ticket, fresh.Workflow, fresh.Model)
		if err != nil {
			return err
		}
		return m.Halt(ctx, fresh.Owner, token, run.ReasonStalled, cdt958CorrectionRestartDetail)
	}
	return c.haltRun(ctx, fresh, run.ReasonStalled, cdt958CorrectionRestartDetail)
}

func (c *Chief) cdt958FailRestart(ctx context.Context, st *journal.State, cause error) error {
	if err := c.cdt958Halt(ctx, st); err != nil {
		return fmt.Errorf("%v; halt correction repair: %w", cause, err)
	}
	return nil
}

func (c *Chief) cdt958LiveRestartAllowed(ctx context.Context, st *journal.State) (bool, error) {
	live, err := c.sessionLiveness().Liveness(ctx, st)
	if err != nil {
		return false, err
	}
	return cdt958CancelledSession(live) && agent.ProbeRunner(st.RunID).State == agent.ProcessAlive, nil
}

func cdt958Restartable(st *journal.State) bool {
	return st != nil && (st.Status == journal.StatusRunning || st.IsSuspended())
}

func (c *Chief) cdt958ScanOne(ctx context.Context, st *journal.State) error {
	if !cdt958Restartable(st) {
		return nil
	}
	corrections := correctionReports(st, ackSet{}, "", "", "")
	if len(corrections) == 0 {
		return nil
	}
	latest := corrections[len(corrections)-1]
	if latest.State != CorrectionFailed {
		return nil
	}
	message, ok := cdt958CorrectionMessage(latest.Message)
	if !ok {
		return nil
	}
	prior := cdt958PriorRestart(cdt958RestartRecords(st), latest)
	if prior != nil && prior.Observation.CorrectionSeq < latest.Seq {
		if !cdt958InjectedBetween(corrections, *prior, latest) {
			return c.cdt958Halt(ctx, st)
		}
		prior = nil
	}

	evidence := false
	if prior != nil {
		evidence = c.cdt958RestartEvidence(ctx, st.RunID, prior.Seq)
	}
	restart := prior == nil || st.IsSuspended() || !evidence
	if prior == nil {
		if !cdt958DeadlineFailure(latest) {
			return nil
		}
		allowed, err := c.cdt958LiveRestartAllowed(ctx, st)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
		seq, _, err := c.journalStepRow(ctx, st.RunID, cdt958CorrectionRestartTarget+"restart",
			"automatic runner restart for an undelivered correction",
			fmt.Sprintf("cdt958:correction-restart:%s:%d", st.RunID, latest.Seq),
			cdt958RestartObservation{CorrectionSeq: latest.Seq, Message: message, Wire: latest.Message})
		if err != nil {
			return err
		}
		prior = &repairRowOf[cdt958RestartObservation]{Seq: seq, Observation: cdt958RestartObservation{
			CorrectionSeq: latest.Seq, Message: message, Wire: latest.Message}}
	} else if restart && !st.IsSuspended() {
		allowed, err := c.cdt958LiveRestartAllowed(ctx, st)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
	}

	if restart {
		if err := c.cdt958RestartRunner(ctx, st.RunID); err != nil {
			// These refusals happen before a replacement runner exists. Leave the
			// durable episode claim in place and retry on the next tick; other
			// restart failures still land the AC3 halt.
			if errors.Is(err, ErrSuspendBlocked) || errors.Is(err, ErrLiveAttempt) {
				return err
			}
			return c.cdt958FailRestart(ctx, st, err)
		}
	}
	if err := c.Correct(ctx, CorrectRequest{RunID: st.RunID, Message: message}); err != nil {
		return c.cdt958FailRestart(ctx, st, err)
	}
	return nil
}

// ScanCorrectionRestarts restarts one runner for a deadline-closed correction
// whose session turn was cancelled, then re-delivers that correction. The
// repair row is the durable episode claim; a failed redelivery lands the one
// existing stalled halt instead of opening another ladder or retry budget.
func (c *Chief) ScanCorrectionRestarts(ctx context.Context) error {
	c.correctionRestartMu.Lock()
	defer c.correctionRestartMu.Unlock()
	ids, err := c.runIDs(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		st, err := c.runState(ctx, id)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		if !cdt958Restartable(st) {
			continue
		}
		if err := c.cdt958ScanOne(ctx, st); err != nil && first == nil {
			first = err
		}
	}
	return first
}
