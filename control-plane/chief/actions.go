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
)

// The three operator actions of SPEC-045 M4/M5/M6. Each rides a primitive that
// already exists — the node agent's stop verb, the takeover/resume seam, and
// the route's own start path — and journals only the closed event set:
// run_halted, run_resumed, and the new run's claim rows. No verb here adds an
// event kind, a halt reason, a retry budget, or a lifecycle-graph vertex.

// StopResult is what one stop did.
type StopResult struct {
	RunID  string `json:"run_id"`
	Halted string `json:"halted"`
}

// ResumeResult is what one resume did.
type ResumeResult struct {
	RunID   string `json:"run_id"`
	Resumed bool   `json:"resumed"`
}

// RetryResult names the run one retry started.
type RetryResult struct {
	RunID string `json:"run_id"`
}

// RetryRequest is one retry verb's body. Every field is optional.
type RetryRequest struct {
	// Host names the host the retried run rides. Empty derives it from the
	// old run's start record (SPEC-045 M6).
	Host hostadapter.Host `json:"host,omitempty"`
}

// Stop halts a run to halted:operator_halt (SPEC-045 M4, amended by CDT-920
// AC6). It is valid from every non-terminal state: new (the release-watch
// episode shape), claimed, running, suspended, and every named halt. Terminal
// states refuse with ErrNotStoppable; an existing operator halt is idempotent
// and writes no second row.
func (c *Chief) Stop(ctx context.Context, runID string) (StopResult, error) {
	st, replayErr, err := c.actionStateForRecovery(ctx, runID)
	if err != nil {
		return StopResult{}, err
	}
	if st.IsTerminal() {
		return StopResult{}, fmt.Errorf("%w: run %s is %s", ErrNotStoppable, runID, st.Name())
	}
	if st.Status == journal.StatusHalted && st.Halt != nil &&
		st.Halt.Reason == run.ReasonOperatorHalt {
		return StopResult{RunID: runID, Halted: run.ReasonOperatorHalt}, nil
	}
	if st.Status != journal.StatusNew && st.Status != journal.StatusRunning &&
		st.Status != journal.StatusClaimed && st.Status != journal.StatusHalted &&
		st.Status != journal.StatusSuspended {
		return StopResult{}, fmt.Errorf("%w: run %s is %s", ErrNotStoppable, runID, st.Name())
	}
	stopErr := c.Adapter.Stop(ctx, c.eng, runID, agent.DefaultGrace)
	if replayErr != nil {
		if stopErr != nil && !errors.Is(stopErr, journal.ErrReplayInconsistent) {
			return StopResult{}, stopErr
		}
		m := run.New(c.eng, runID)
		if c.Now != nil {
			m.Now = c.Now
		}
		m.Slots = c.Queue
		owner := run.RawRecoveryOwner(st, st.Owner, run.ReleaseWatchOwner)
		if err := m.HaltWithoutReplay(ctx, owner, st.Token, run.ReasonOperatorHalt,
			"stopped by the operator during replay recovery"); err != nil {
			return StopResult{}, err
		}
		return StopResult{RunID: runID, Halted: run.ReasonOperatorHalt}, nil
	}
	if stopErr != nil {
		return StopResult{}, stopErr
	}
	return StopResult{RunID: runID, Halted: run.ReasonOperatorHalt}, nil
}

// refuseResumeAttempt keeps the shipped live-sibling refusal ahead of the
// superseded-attempt refusal on every resume state arm.
func (c *Chief) refuseResumeAttempt(ctx context.Context, st *journal.State) error {
	if err := c.refuseIfLiveSibling(ctx, st, "resume"); err != nil {
		return err
	}
	return c.refuseIfSuperseded(ctx, st, "resume")
}

// Resume continues a run in place (SPEC-045 M5, SPEC-054 AC2) through the chief's
// one resume seam — startSupervisedResume over Adapter.Resume, the takeover's own
// path. The Chief is the resume owner and derives both inputs from the journal:
// the host from the run's recorded start argv and the session id from its
// agent.session rows, never from the in-memory capture a restart loses.
//
// From a parked run (SPEC-054 AC2) it is the same attempt: the verb spends no
// retry budget (the machine's no-budget edge, D3), writes no claim row, and sends
// the AC8 continue prompt that names what the unload ended. From a named halt it
// keeps SPEC-045 M5's semantics unchanged, budget included.
//
// The refusals, in the order the checks fall: ErrNotResumable when the run is in
// neither a named halt nor the parked state, when its start record names no host
// the adapter can launch, and when the matrix denies that host's resume cell;
// ErrResumeSpent (the replay's journal.ErrBudgetExhausted) when the reason's
// budget is spent — halted:operator_halt is exempt, its budget is 0 by design
// and this verb is the reason's recovery path (SPEC-044 CDT-840 AC5), and
// halted:lease_lost is exempt whatever the remaining budget when the journaled
// session is intact (SPEC-080 CDT-962 AC7); and ErrNoJournaledSession when the
// journal names no session id to resume by.
func (c *Chief) Resume(ctx context.Context, runID string) (ResumeResult, error) {
	st, err := c.actionState(ctx, runID)
	if err != nil {
		return ResumeResult{}, err
	}
	if st.IsTerminal() {
		if err := c.refuseResumeAttempt(ctx, st); err != nil {
			return ResumeResult{}, err
		}
	}
	if st.IsSuspended() {
		if err := c.refuseResumeAttempt(ctx, st); err != nil {
			return ResumeResult{}, err
		}
		return c.resumeSuspended(ctx, st)
	}
	if st.Status != journal.StatusHalted || st.Halt == nil {
		return ResumeResult{}, fmt.Errorf(
			"%w: run %s is %s; resume is valid from a named halt state",
			ErrNotResumable, runID, st.Name())
	}
	if err := c.refuseResumeAttempt(ctx, st); err != nil {
		return ResumeResult{}, err
	}
	// halted:operator_halt carries budget 0 (run.RetryBudgets), so there is no
	// budget to spend and no budget that is spent: the operator's resume
	// continues the journaled host session and lands its run_resumed row
	// (SPEC-044 CDT-840 AC5). halted:lease_lost is the operator's recovery path
	// too (SPEC-080 CDT-962 AC7): when the journaled session is intact the
	// resume is allowed whatever the remaining budget. Every other spent budget
	// keeps the refusal.
	if st.Halt.Remaining < 1 && !haltResumeExemptReason(st.Halt.Reason) {
		return ResumeResult{}, fmt.Errorf(
			"%w: run %s is halted:%s with budget %d spent; retry it",
			ErrResumeSpent, runID, st.Halt.Reason, st.Halt.Budget)
	}
	host, sessionID, premise, err := c.resumeRoute(ctx, runID, haltedResumeWording)
	if err != nil {
		return ResumeResult{}, err
	}
	correctionResume := st.Halt.Remaining < 1 && haltCorrectionResumeReason(st.Halt.Reason)
	return c.spawnResume(ctx, st, host, sessionID, premise, correctionResume)
}

// haltResumeExemptReason reports the halt reasons whose spent retry budget
// never refuses an operator resume: halted:operator_halt (SPEC-044 CDT-840
// AC5) and the correction-resume reasons. Every other spent budget keeps the
// refusal.
func haltResumeExemptReason(reason string) bool {
	return reason == run.ReasonOperatorHalt || haltCorrectionResumeReason(reason)
}

// haltCorrectionResumeReason reports the halt reasons whose spent-budget
// operator resume rides the no-budget correction marker: halted:stalled
// (SPEC-044 CDT-840 AC5) and halted:lease_lost (SPEC-080 CDT-962 AC7).
func haltCorrectionResumeReason(reason string) bool {
	return reason == run.ReasonStalled || reason == run.ReasonLeaseLost
}

// resumeWording names the three refusals the resume preamble answers, in the
// words of the route that answers them: a halted run continues its host session,
// a parked run loads its session back.
type resumeWording struct {
	noHost  string // one %s: the run id
	noRoute string // one %s: the host
	noSess  string // one %s: the run id
}

var (
	haltedResumeWording = resumeWording{
		noHost: "run %s names no host the adapter can launch in its start record",
		noRoute: "%s has no resume route in the capability matrix, so the host session " +
			"cannot be continued; retry it",
		noSess: "%s journals no agent.session row, so the host session to continue is unknown",
	}
	parkedResumeWording = resumeWording{
		noHost: "run %s is suspended and names no host the adapter can launch in its start " +
			"record; retry it",
		noRoute: "%s has no resume route in the capability matrix, so the suspended session " +
			"cannot be loaded back; retry it",
		noSess: "%s journals no agent.session row, so the suspended session to load is unknown",
	}
)

// resumeRoute resolves the three inputs one resume spawn needs, all read from
// the journal and never from the in-memory capture a restart loses: the host the
// run's start record names (resumeWork), the session id its agent.session rows
// name (takeoverSessionID), and the premise its newest agent.premise row carries
// — the text every continue prompt names (SPEC-054 ### CDT-912 AC1). Every
// refusal is w's own, wrapped in the sentinel the surface answers with.
func (c *Chief) resumeRoute(ctx context.Context, runID string, w resumeWording) (
	host hostadapter.Host, sessionID, premise string, err error) {
	host, premise, err = c.resumeWork(ctx, runID)
	if err != nil {
		return "", "", "", err
	}
	if host == "" {
		return "", "", "", fmt.Errorf("%w: %s", ErrNotResumable, fmt.Sprintf(w.noHost, runID))
	}
	if !hostadapter.ResumeRoute(host) {
		return "", "", "", fmt.Errorf("%w: %s", ErrNotResumable, fmt.Sprintf(w.noRoute, host))
	}
	sessionID, err = c.takeoverSessionID(ctx, runID)
	if err != nil {
		return "", "", "", err
	}
	if sessionID == "" {
		return "", "", "", fmt.Errorf("%w: %s", ErrNoJournaledSession, fmt.Sprintf(w.noSess, runID))
	}
	return host, sessionID, premise, nil
}

// spawnResume is the resume's one spawn leg: the CDT-760 seam under
// startSupervisedResume, the AC8 continue prompt, and the watch that proves the
// spawn's road. The halted run's resume and the parked run's load share it
// (SPEC-045 M5, SPEC-054 AC2), prompt included: the runner ended on both routes,
// so the loaded session is owed the turn that names what the unload ended. A
// park that recorded its blockers names every item; a halt records none, so the
// prompt names the class, and the adapter gates the prompt on the
// loaded-session route alone.
//
// The one exception is the resume of a run halted premise_undelivered whose
// journal carries a premise (SPEC-054 ### CDT-912 AC2): the session that comes
// back never took its premise, so it is owed the premise frame as its first
// turn, not the continue prompt — the verb carries the journaled text and no
// prompt. A premise_undelivered run whose journal records no premise falls back
// to the prompt; every other resume carries it.
func (c *Chief) spawnResume(ctx context.Context, st *journal.State,
	host hostadapter.Host, sessionID, premise string, correctionResume bool) (ResumeResult, error) {
	runID := st.RunID
	since := st.LastSeq
	idle, completed := c.resumeIdleSeeds(ctx, st)
	req := hostadapter.ResumeRequest{
		RunID: runID, Ticket: st.Ticket, Workflow: st.Workflow, Model: st.Model,
		Host: host, SessionID: sessionID, OperatorResume: true, CorrectionResume: correctionResume,
		Idle: idle, CompletedIdle: completed,
	}
	if st.Halt != nil && st.Halt.Reason == run.ReasonPremiseUndelivered && premise != "" {
		req.Premise = resumePromptWithQueuedCorrections(premise, st)
	} else {
		req.ContinuePrompt = resumePromptWithQueuedCorrections(
			continuePrompt(st, runID, st.Ticket, premise), st)
	}
	errc := c.startSupervisedResume(runID, req)
	if err := c.resumeWatch(ctx, runID, since, errc); err != nil {
		return ResumeResult{}, err
	}
	return ResumeResult{RunID: runID, Resumed: true}, nil
}

// resumePromptWithQueuedCorrections appends each pending ordinary correction
// in journal order. Ask answers keep their CDT-883 control-frame path; every
// other queued correction rides the one prompt that starts the resume turn.
func resumePromptWithQueuedCorrections(prompt string, st *journal.State) string {
	for _, correction := range agent.PendingResumeCorrections(st) {
		prompt += "\n\n" + agent.ResumeCorrectionPromptPrefix + correction.Message
	}
	return prompt
}

// resumeIdleSeeds returns the loaded session's legacy idle reading and, only
// when the tree proves it, its completed-turn half (SPEC-044 CDT-860 AC3 and
// CDT-885 AC4). A mid-turn shutdown and a completed turn both start no turn of
// their own, but only the latter proves the additive completed-turn gate.
func (c *Chief) resumeIdleSeeds(ctx context.Context, st *journal.State) (*bool, *bool) {
	live, err := c.sessionLiveness().Liveness(ctx, st)
	if err != nil {
		return nil, nil
	}
	if live.MidTurnHalted {
		idle := true
		return &idle, nil
	}
	if live.TurnEnded && !live.SubagentRunning {
		idle, completed := true, true
		return &idle, &completed
	}
	return nil, nil
}

// resumeSuspended is the parked run's resume (SPEC-054 AC2): the same run, the
// same attempt, and the same host session, re-spawned through the one CDT-760
// seam with the ACP `session/load` route the matrix names for the host.
//
// It spends nothing: no retry budget (the machine's no-budget edge), no claim
// row (the run is not new), and no new session. The parked run holds no slot, so
// this spawn is a run at the admission gate again — it asks for a slot and waits
// in the open, with the queue's slot.wait row on the board, and it starts when a
// slot frees (AC5).
//
// A load the host refuses is the run's own failure: the supervision lands it in
// halted:handshake_failed with the detail that names `session/load` (CDT-679,
// CDT-807), and this verb never opens a fresh session to cover for it (AC6). The
// ways forward after that halt are the resume of the same session and a retry.
func (c *Chief) resumeSuspended(ctx context.Context, st *journal.State) (ResumeResult, error) {
	runID := st.RunID
	host, sessionID, premise, err := c.resumeRoute(ctx, runID, parkedResumeWording)
	if err != nil {
		return ResumeResult{}, err
	}
	return c.spawnResume(ctx, st, host, sessionID, premise, false)
}

// continuePrompt words the one prompt a loaded session is owed (SPEC-054 AC8):
// the parent must learn that its runner was unloaded, because a session that
// comes back with no turn is the S41 idle shape — a run that reported progress
// for hours with nothing running behind it.
//
// The prompt opens by naming the session's own work (SPEC-054 ### CDT-912 AC1):
// the run id, the ticket id when the run claims one, and the exact journaled
// premise command when the journal records one. A ticketless run invents no
// ticket id, and a run whose journal records no premise names no empty premise
// phrase — the session is never told to look for a ticket it does not have.
//
// A park that recorded what its unload ended names every item by its own name
// (AC4's list). A park that recorded none, a resume whose record names none (the
// takeover's re-spawn, the upgrade fallback), and a nil state all name the class:
// `session/load` restores neither a subagent nor a background shell, so the
// parent checks what was in flight either way.
func continuePrompt(st *journal.State, runID, ticket, premise string) string {
	lead := "You are chiefd run " + runID
	if ticket != "" {
		lead += " working ticket " + ticket
	}
	if premise != "" {
		lead += " (`" + premise + "`)"
	}
	lead += ". "
	const frame = "Chief unloaded and restarted your runner, then loaded this session " +
		"back with session/load. "
	const tail = "Nothing of them is still running. Report what was in flight, restart " +
		"what the work still needs, and continue the ticket now — your turn starts here."
	prompt := lead + frame + "Any subagent and any background shell the session was running ended " +
		"with it, and session/load restores neither kind. " + tail
	if st != nil && st.Suspend != nil && len(st.Suspend.Lost) > 0 {
		prompt = lead + frame + "The unload ended these session items, which session/load cannot " +
			"restore: " + blockerList(st.Suspend.Lost) + ". " + tail
	}
	return prompt
}

// Retry starts a NEW run for a finished ticket (SPEC-045 M6): the next attempt
// of the same ticket (the M2 allocation a ticket route shares), carrying the
// same workflow and the journaled model, the premise from the old run's
// agent.premise row, and the host from its start record unless the request
// names one. It is valid from failed and from halted:<reason>; every other
// state refuses with ErrNotRetryable.
//
// The caps are part of that fidelity (SPEC-046 M10): the new attempt starts
// with the caps the old run's run_started row journaled, read from the
// replayed state — a run the operator capped stays capped across a retry, and
// a run that carried none retries with none. The request body names a host
// alone; it carries no option field to override what the journal records.
//
// The old run is never touched: failed stays terminal in the lifecycle graph,
// and the record of the retry is the new run's own claim row. The matrix gates
// the new start as it gates any start.
func (c *Chief) Retry(ctx context.Context, runID string, host hostadapter.Host) (RetryResult, error) {
	st, err := c.actionState(ctx, runID)
	if err != nil {
		return RetryResult{}, err
	}
	if st.Status != journal.StatusFailed && st.Status != journal.StatusHalted {
		return RetryResult{}, fmt.Errorf(
			"%w: run %s is %s; retry is valid from failed and from a named halt state",
			ErrNotRetryable, runID, st.Name())
	}
	if st.Ticket == "" {
		return RetryResult{}, fmt.Errorf(
			"%w: run %s claims no ticket, so there is no attempt to allocate",
			ErrNotRetryable, runID)
	}
	if err := c.refuseIfLiveSibling(ctx, st, "retry"); err != nil {
		return RetryResult{}, err
	}
	oldHost, premise, err := c.resumeWork(ctx, runID)
	if err != nil {
		return RetryResult{}, err
	}
	if host == "" {
		host = oldHost
	}
	if !hostadapter.ValidHost(host) {
		return RetryResult{}, fmt.Errorf("%w: %q is not one of %s", hostadapter.ErrUnknownHost,
			host, hostList())
	}
	newRunID, err := c.nextAttempt(ctx, st.Ticket)
	if err != nil {
		return RetryResult{}, err
	}

	// The title copy is read before the start (SPEC-045 ### CDT-809 AC1): the
	// ticket's newest titled attempt is what the new attempt keeps. A ticket
	// no attempt titled answers the empty string and the route's own precedence
	// stands, with the fold's backfill as the fallback.
	title := c.newestAttemptTitle(ctx, st.Ticket, newRunID)

	// The start rides the route's own path — the claim payload, the premise
	// frame, the caps the old run journaled, and the bounded wait for the
	// run's first row — so a retry is a start, never a second spawn path.
	res := &RouteResult{Kind: "ticket", Surface: Surface{Name: st.Workflow},
		RunID: newRunID, Model: st.Model}
	caps := hostadapter.RunCaps{WallclockCapS: st.WallclockCapS,
		IterationCapS: st.IterationCapS}
	if err := c.startRun(ctx, RouteRequest{Host: host}, res, st.Ticket, premise, caps); err != nil {
		return RetryResult{}, err
	}
	// The copy is the first title the new run carries (SPEC-045 ### CDT-809 AC1):
	// it journals under the new run's own key, so the keyed write is the
	// precedence and a store re-read on this path cannot displace it. This
	// amends CDT-806 AC1's store-first precedence on the retry path alone.
	c.journalTicketTitle(ctx, newRunID, title)
	return RetryResult{RunID: newRunID}, nil
}

// actionState replays one run for the action verbs and refuses a run the journal
// holds no row for — an id the actions never saw.
func (c *Chief) actionState(ctx context.Context, runID string) (*journal.State, error) {
	st, err := c.eng.RunState(ctx, runID)
	if err != nil {
		return nil, err
	}
	if st.EventCount == 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnknownRun, runID)
	}
	return st, nil
}

// actionStateForRecovery keeps the full-replay error beside a raw projection.
// Stop and Suspend use it only to select their no-replay write path; the other
// action verbs keep the fail-closed actionState behavior.
func (c *Chief) actionStateForRecovery(ctx context.Context, runID string) (*journal.State, error, error) {
	st, replayErr := c.eng.RunState(ctx, runID)
	if replayErr == nil {
		if st.EventCount == 0 {
			return nil, nil, fmt.Errorf("%w: %s", ErrUnknownRun, runID)
		}
		return st, nil, nil
	}
	raw, rawErr := run.New(c.eng, runID).RawState(ctx)
	if raw == nil {
		return nil, nil, rawErr
	}
	if raw.EventCount == 0 {
		return nil, nil, fmt.Errorf("%w: %s", ErrUnknownRun, runID)
	}
	return raw, replayErr, nil
}

// resumeWork folds a run's journal into the two inputs the actions share: the
// host its recorded start argv names and the premise its newest agent.premise
// row carries. Both are empty for a run that records neither — Resume refuses
// that as ErrNotResumable and Retry answers on the host it was given.
func (c *Chief) resumeWork(ctx context.Context, runID string) (hostadapter.Host, string, error) {
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return "", "", err
	}
	host, premise, _ := detailFold(events)
	return host, premise, nil
}

// resumeWatch is the resume's bounded proof loop, the shape takeoverWatch uses:
// the journal proves the resume, the verb's refusal answers on errc, and an
// answer the wait cannot prove says so — the resume rides the chief's base
// context and may still land. Every path is bounded by startWait.
func (c *Chief) resumeWatch(ctx context.Context, runID string, since int64,
	errc <-chan error) error {
	wait := c.startWait()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case err := <-errc:
			return err
		case <-ctx.Done():
			return fmt.Errorf("%w: run %s lost its caller while the resume started: %v",
				ErrStartUnconfirmed, runID, ctx.Err())
		case <-timer.C:
			return fmt.Errorf("%w: run %s recorded no resume row within %s",
				ErrStartUnconfirmed, runID, wait)
		default:
			done, err := c.resumeConfirmed(ctx, runID, since)
			if err != nil {
				return err
			}
			if done {
				return nil
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// resumeConfirmed reports the journal's proof of a resume: a row past the
// snapshot that only the resumed spawn writes — its spawn intent, its session
// record, its stint, or a fresh start. The resume's own state rows are no proof:
// run_resumed, run_claimed, and lease_acquired land from this verb, so a proof
// that reads them reports the verb's own act while the spawn is still loading
// the session (SPEC-044 CDT-840 AC1's shape, read on the resume seam: a failed
// `session/load` lands its named halt and the supervision answers its error, and
// the verb must answer that, not the resume row it wrote itself).
func (c *Chief) resumeConfirmed(ctx context.Context, runID string, since int64) (bool, error) {
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return false, err
	}
	return resumeRoadRow(events, since), nil
}

// spawnProved reports the road rows shared by resume and takeover. A start
// intent is not proof until a successful outcome closes: the pidfile and runner
// exist only after that outcome.
func spawnProved(events []journal.Event, since int64) bool {
	for _, ev := range events {
		if ev.Seq <= since {
			continue
		}
		switch ev.Kind {
		case journal.KindStintStarted, journal.KindRunStarted:
			return true
		case journal.KindSideEffect:
			var ef journal.Effect
			if err := jsonUnmarshal(ev.Payload, &ef); err != nil {
				continue
			}
			if ef.Effect == agent.EffectSession {
				return true
			}
			if ef.Effect == agent.EffectStart && len(ef.Outcome) > 0 && string(ef.Outcome) != "null" {
				var outcome struct {
					Error string `json:"error"`
					PID   int    `json:"pid"`
				}
				if jsonUnmarshal(ef.Outcome, &outcome) == nil && outcome.Error == "" && outcome.PID > 0 {
					return true
				}
			}
		}
	}
	return false
}

// resumeRoadRow excludes run_resumed, the resume verb's own write on this
// seam; takeoverRoadRow adds that row for its resume road.
func resumeRoadRow(events []journal.Event, since int64) bool {
	return spawnProved(events, since)
}
