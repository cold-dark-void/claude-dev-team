package chief

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

const (
	// repairRowsOf excludes its bare prefix, so the durable target lives one
	// component below this prefix.
	cdt958CorrectionRestartTarget = "correction_restart:runner/"
	cdt958CorrectionRestartDetail = "correction not delivered after runner restart"
	// DefaultCorrectionRestartBackoff is the CDT-967 correction-restart
	// ladder's backoff floor: the one further restart after an exit-at-once
	// waits 60 s from the exit row (SPEC-076 AC4, CDT-967), independent of the
	// handshake ladder's 30 s / 2 min / 5 min schedule (SPEC-080 CDT-962 AC1).
	DefaultCorrectionRestartBackoff = 60 * time.Second
)

type cdt958RestartObservation struct {
	CorrectionSeq  int64  `json:"correction_seq"`
	Message        string `json:"message"`
	Wire           string `json:"wire"`
	ExitCode       int    `json:"exit_code,omitempty"`
	StderrTail     string `json:"stderr_tail,omitempty"`
	ExitCause      string `json:"exit_cause,omitempty"`
	FurtherRestart bool   `json:"further_restart,omitempty"`
}

func cdt958RestartRecords(st *journal.State) []repairRowOf[cdt958RestartObservation] {
	return repairRowsOf[cdt958RestartObservation](st, cdt958CorrectionRestartTarget,
		func(obs cdt958RestartObservation) bool { return obs.CorrectionSeq != 0 && obs.ExitCause == "" })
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
	return correction.State == CorrectionFailed
}

func cdt967WorkingTurn(live Liveness) bool {
	return live.Working || live.SubagentRunning
}

func cdt967ExitRecords(st *journal.State) []repairRowOf[cdt958RestartObservation] {
	return repairRowsOf[cdt958RestartObservation](st, cdt958CorrectionRestartTarget,
		func(obs cdt958RestartObservation) bool { return obs.CorrectionSeq != 0 && obs.ExitCause != "" })
}

func cdt967ExitAfterRepair(st *journal.State, repairSeq, correctionSeq int64) bool {
	for _, exit := range cdt967ExitRecords(st) {
		if exit.Seq > repairSeq && exit.Observation.CorrectionSeq == correctionSeq {
			return true
		}
	}
	return false
}

func cdt967EpisodeRestartCount(st *journal.State, corrections []CorrectionReport,
	latest CorrectionReport, message string) int {
	records := cdt958RestartRecords(st)
	sharedRecords := make([]agent.CorrectionRestartRecord, 0, len(records))
	for _, record := range records {
		sharedRecords = append(sharedRecords, agent.CorrectionRestartRecord{
			CorrectionSeq: record.Observation.CorrectionSeq,
			Message:       record.Observation.Message,
			Wire:          record.Observation.Wire,
		})
	}
	deliveries := make([]agent.CorrectionRestartDelivery, 0, len(corrections))
	for _, correction := range corrections {
		deliveries = append(deliveries, agent.CorrectionRestartDelivery{
			Seq: correction.Seq, Message: correction.Message, Delivered: correction.State == CorrectionInjected,
		})
	}
	return agent.CorrectionRestartCount(sharedRecords, deliveries, latest.Seq, message)
}

func (c *Chief) cdt967ExitBackoffActive(stamp string) bool {
	at, err := journal.ParseTS(stamp)
	if err != nil {
		return false
	}
	wait := DefaultCorrectionRestartBackoff
	if c.handshakeBackoff != 0 {
		wait = c.handshakeBackoff
	}
	if wait <= 0 {
		return false
	}
	return c.now().Sub(at) < wait
}

func (c *Chief) cdt967HaltExit(ctx context.Context, st *journal.State, detail string) error {
	fresh, err := c.eng.RunState(ctx, st.RunID)
	if err != nil {
		return err
	}
	if fresh.Halt != nil && fresh.Halt.Reason == run.ReasonStalled && fresh.Halt.Detail == detail {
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
		return m.Halt(ctx, fresh.Owner, token, run.ReasonStalled, detail)
	}
	return c.haltRun(ctx, fresh, run.ReasonStalled, detail)
}

func cdt967FurtherRestartRecord(st *journal.State, latest CorrectionReport,
	message string) *repairRowOf[cdt958RestartObservation] {
	records := cdt958RestartRecords(st)
	for i := len(records) - 1; i >= 0; i-- {
		obs := records[i].Observation
		if !obs.FurtherRestart || obs.CorrectionSeq != latest.Seq {
			continue
		}
		raw := obs.Message
		if raw == "" {
			raw = obs.Wire
		}
		restartMessage, _ := cdt958CorrectionMessage(raw)
		if restartMessage == message {
			return &records[i]
		}
	}
	return nil
}

func (c *Chief) cdt967ScanExit(ctx context.Context, st *journal.State,
	latest CorrectionReport, message string, corrections []CorrectionReport) (bool, error) {
	suspended := st.IsSuspended()
	exits := cdt967ExitRecords(st)
	var exit *repairRowOf[cdt958RestartObservation]
	for i := len(exits) - 1; i >= 0; i-- {
		if exits[i].Observation.CorrectionSeq == latest.Seq {
			exit = &exits[i]
			break
		}
	}
	if exit == nil {
		return false, nil
	}
	restarts := cdt967EpisodeRestartCount(st, corrections, latest, message)
	if restarts == 0 {
		return false, nil
	}
	further := cdt967FurtherRestartRecord(st, latest, message)
	if further != nil {
		if exit.Seq > further.Seq {
			return true, c.cdt967HaltExit(ctx, st, exit.Observation.ExitCause)
		}
		if !suspended {
			return true, nil
		}
		if c.cdt967ExitBackoffActive(further.TS) {
			return true, nil
		}
		if err := c.cdt958RestartRunner(ctx, st.RunID); err != nil {
			return true, err
		}
		if err := c.Correct(ctx, CorrectRequest{RunID: st.RunID, Message: message}); err != nil {
			return true, err
		}
		return true, nil
	}
	if restarts >= 2 {
		return true, c.cdt967HaltExit(ctx, st, exit.Observation.ExitCause)
	}
	if !suspended {
		return true, nil
	}
	if c.cdt967ExitBackoffActive(exit.TS) {
		return true, nil
	}
	_, created, err := c.journalStepRow(ctx, st.RunID, cdt958CorrectionRestartTarget+"restart",
		"one further restart after an immediate runner exit",
		fmt.Sprintf("cdt958:correction-restart:%s:%d:further:%d", st.RunID, latest.Seq, exit.Seq),
		cdt958RestartObservation{CorrectionSeq: latest.Seq, Message: message, Wire: latest.Message,
			FurtherRestart: true})
	if err != nil {
		return true, err
	}
	if !created {
		return true, nil
	}
	if err := c.cdt958RestartRunner(ctx, st.RunID); err != nil {
		return true, err
	}
	if err := c.Correct(ctx, CorrectRequest{RunID: st.RunID, Message: message}); err != nil {
		return true, err
	}
	return true, nil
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

func (c *Chief) cdt963CorrectionDeliveryWait() time.Duration {
	if c.CorrectionDeliveryWait > 0 {
		return c.CorrectionDeliveryWait
	}
	if c.Adapter != nil {
		if w, ok := c.Adapter.Agent.(interface{ CorrectionDeliveryWait() time.Duration }); ok {
			if wait := w.CorrectionDeliveryWait(); wait > 0 {
				return wait
			}
		}
	}
	return agent.DefaultSteerAnswerWait
}

func (c *Chief) cdt963RunnerReady(runID, expectedSession string) bool {
	if c.CorrectionReady != nil {
		return c.CorrectionReady(runID)
	}
	if agent.ProbeRunner(runID).State != agent.ProcessAlive {
		return false
	}
	if c.Adapter != nil {
		if ready, ok := c.Adapter.Agent.(interface {
			CorrectionRunnerReady(string, string) bool
		}); ok {
			return ready.CorrectionRunnerReady(runID, expectedSession)
		}
	}
	c.mu.Lock()
	rec := c.runs[runID]
	c.mu.Unlock()
	if rec == nil || rec.Cap == nil || rec.Cap.SessionID() == "" {
		return false
	}
	if expectedSession != "" && rec.Cap.SessionID() != expectedSession {
		return false
	}
	idle, named := rec.Cap.Idle()
	return named && idle
}

// cdt963WaitReady waits for the replacement runner's session-loaded + idle
// reading before a queued correction is delivered. Every path is bounded by
// the same correction-delivery deadline used by the steer answer wait.
func (c *Chief) cdt963WaitReady(ctx context.Context, runID string) error {
	expectedSession, err := c.takeoverSessionID(ctx, runID)
	if err != nil {
		return err
	}
	wait := c.cdt963CorrectionDeliveryWait()
	deadline := c.now().Add(wait)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if c.cdt963RunnerReady(runID, expectedSession) {
			return nil
		}
		if !c.now().Before(deadline) {
			return fmt.Errorf("runner %s did not become ready within %s", runID, wait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// cdt963WaitReadyDuringScan releases the scan mutex only while waiting. The
// waiting mark keeps another scan from claiming this run until the wait ends.
func (c *Chief) cdt963WaitReadyDuringScan(ctx context.Context, runID string) error {
	if c.correctionRestartWaiting == nil {
		c.correctionRestartWaiting = map[string]bool{}
	}
	c.correctionRestartWaiting[runID] = true
	c.correctionRestartMu.Unlock()
	defer func() {
		c.correctionRestartMu.Lock()
		delete(c.correctionRestartWaiting, runID)
	}()
	return c.cdt963WaitReady(ctx, runID)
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
		if err := c.cdt958WaitRunner(ctx, runID, agent.ProcessAlive, "did not restart"); err != nil {
			return err
		}
		return c.cdt963WaitReadyDuringScan(ctx, runID)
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
	if err := c.cdt958WaitRunner(ctx, runID, agent.ProcessAlive, "did not restart"); err != nil {
		return err
	}
	return c.cdt963WaitReadyDuringScan(ctx, runID)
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

func (c *Chief) cdt963SessionHoldsCorrection(ctx context.Context, st *journal.State, correction CorrectionReport) bool {
	events, err := c.eng.Events(ctx, st.RunID)
	if err != nil {
		return false
	}
	host, _, _ := detailFold(events)
	sessionID := SessionIDFromEvents(events)
	if host == "" || sessionID == "" {
		return false
	}
	tag := fmt.Sprintf("[correction_seq=%d]", correction.Seq)
	message, ok := cdt958CorrectionMessage(correction.Message)
	if !ok || message == "" {
		message = correction.Message
	}
	_, held := agent.SessionCorrectionHeld(string(host), sessionID,
		sessiontree.Roots{Home: outputRoots.home, Cwd: outputRoots.cwd}, tag, message)
	return held
}

func (c *Chief) cdt958LiveRestartAllowed(ctx context.Context, st *journal.State, latest CorrectionReport) (bool, error) {
	if c.cdt963SessionHoldsCorrection(ctx, st, latest) {
		return false, nil
	}
	return agent.ProbeRunner(st.RunID).State == agent.ProcessAlive, nil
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
	if c.cdt963SessionHoldsCorrection(ctx, st, latest) {
		return nil
	}
	message, ok := cdt958CorrectionMessage(latest.Message)
	if !ok {
		return nil
	}
	if handled, err := c.cdt967ScanExit(ctx, st, latest, message, corrections); handled {
		return err
	}
	if live, err := c.sessionLiveness().Liveness(ctx, st); err == nil && cdt967WorkingTurn(live) {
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
		allowed, err := c.cdt958LiveRestartAllowed(ctx, st, latest)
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
		allowed, err := c.cdt958LiveRestartAllowed(ctx, st, latest)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
	}

	if !restart && prior != nil {
		// An automatic resume of the earlier stalled halt reaches this leg with
		// the original repair row. Give its replacement runner the same ready
		// bound before queueing the redelivery.
		if err := c.cdt963WaitReadyDuringScan(ctx, st.RunID); err != nil {
			return c.cdt958FailRestart(ctx, st, err)
		}
	}
	if restart {
		if err := c.cdt958RestartRunner(ctx, st.RunID); err != nil {
			if fresh, stateErr := c.eng.RunState(ctx, st.RunID); stateErr == nil && prior != nil &&
				cdt967ExitAfterRepair(fresh, prior.Seq, latest.Seq) {
				return nil
			}
			// These refusals happen before a replacement runner exists. Leave the
			// durable episode claim in place and retry on the next tick; other
			// restart failures still land the AC3 halt.
			if errors.Is(err, ErrSuspendBlocked) || errors.Is(err, ErrLiveAttempt) {
				return err
			}
			return c.cdt958FailRestart(ctx, st, err)
		}
	}
	if prior != nil {
		if fresh, stateErr := c.eng.RunState(ctx, st.RunID); stateErr == nil &&
			cdt967ExitAfterRepair(fresh, prior.Seq, latest.Seq) {
			return nil
		}
	}
	if err := c.Correct(ctx, CorrectRequest{RunID: st.RunID, Message: message}); err != nil {
		if fresh, stateErr := c.eng.RunState(ctx, st.RunID); stateErr == nil && prior != nil &&
			cdt967ExitAfterRepair(fresh, prior.Seq, latest.Seq) {
			return nil
		}
		return c.cdt958FailRestart(ctx, st, err)
	}
	return nil
}

// ScanCorrectionRestarts restarts one runner for a deadline-closed correction
// whose session turn was cancelled, then re-delivers that correction. The
// repair row is the durable episode claim; a failed redelivery lands the one
// existing stalled halt instead of opening another ladder or retry budget.
func (c *Chief) ScanCorrectionRestarts(ctx context.Context) error {
	// Readiness waits release this mutex; the waiting mark prevents a second
	// scan from claiming the same run during that window.
	c.correctionRestartMu.Lock()
	defer c.correctionRestartMu.Unlock()
	ids, err := c.runIDs(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		if c.correctionRestartWaiting[id] {
			continue
		}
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
