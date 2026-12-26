package chief

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The four ladder passes the watch runs (SPEC-044 ### CDT-860 AC2, AC4, AC5,
// AC7). Each pass reads one finding the record or the host session already
// carries and advances that ladder by at most the steps the ladder allows,
// through the step engine in recovery.go. No pass adds a detector, a halt reason,
// an event kind, or a second path to the host session.

// IdleLadderStep is one idle-turn ladder action: the run, the episode's turn-end
// stamp, the step that ran, and what it answered.
type IdleLadderStep struct {
	RunID   string `json:"run_id"`
	Episode string `json:"episode"`
	Step    string `json:"step"`
	Outcome string `json:"outcome"`
	Seq     int64  `json:"seq"`
	Reason  string `json:"reason,omitempty"`
}

// RunIdleTurnLadder is the idle-turn ladder (SPEC-044 ### CDT-860 AC2), run on
// the CDT-859 findings of the pass that just ran — the same finding, the same
// bound, and the same episode key, never a second detector. For a run the record
// still calls running it walks, one step per tick:
//
//	step 1 nudge            — the exact AC2 sentence, through the correction path
//	step 2 second nudge     — once the first landed DefaultIdleTurnSecondNudge ago
//	step 3 question         — one repair row, served needs_operator, and it stops
//
// A run the CDT-859 close finished is named by its terminal state and receives
// no nudge; an episode durable progress moved past is a new episode, so the
// ladder starts over on the newer turn-end stamp.
func (c *Chief) RunIdleTurnLadder(ctx context.Context) ([]IdleLadderStep, error) {
	found := c.servedIdleTurnList()
	out := make([]IdleLadderStep, 0, len(found))
	now := c.now()
	for _, f := range found {
		st := c.stateOf(ctx, f.RunID)
		if st == nil || st.Status != journal.StatusRunning {
			continue
		}
		episode, _, ok := hostStamp(f.TurnEndTS)
		if !ok {
			continue
		}
		steps := recoveryStepsOf(st)
		nudge, hasNudge := recoveryStepAt(steps, LadderIdleTurn, episode, stepNudge)
		_, hasSecond := recoveryStepAt(steps, LadderIdleTurn, episode, stepSecondNudge)
		_, hasQuestion := recoveryStepAt(steps, LadderIdleTurn, episode, stepQuestion)
		if f.BrokenToolChain {
			// The same broken episode is idempotent. A later broken episode is
			// a halt only when its neutral continue had no healthy turn after it.
			if hasNudge || hasSecond || hasQuestion {
				continue
			}
			if prior, ok := latestBrokenChainNudge(steps, episode); ok &&
				!brokenChainHealthyAfter(prior.Episode, f.HealthyToolTurnEndTS) {
				out = append(out, c.haltBrokenToolChain(ctx, st, f, episode))
				continue
			}
			out = append(out, c.nudgeIdleTurn(ctx, st, f, stepNudge))
			continue
		}
		switch {
		case !hasNudge:
			out = append(out, c.nudgeIdleTurn(ctx, st, f, stepNudge))
		case hasNudge && !hasSecond && !hasQuestion && passedSince(nudge.TS, c.idleSecondNudgeBound(), now):
			out = append(out, c.nudgeIdleTurn(ctx, st, f, stepSecondNudge))
		case hasSecond && !hasQuestion:
			// The two nudges went out and the session stayed quiet: the episode
			// is the operator's. One row names it and the ladder stops.
			req := RecoveryStepRequest{Ladder: LadderIdleTurn, Step: stepQuestion,
				Episode: episode, Outcome: "asked",
				Detail: RecoveryQuestionText(LadderIdleTurn)}
			seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, nil)
			if err != nil {
				return out, err
			}
			if landed {
				out = append(out, IdleLadderStep{RunID: st.RunID, Episode: episode,
					Step: stepQuestion, Outcome: "asked", Seq: seq})
			}
		}
	}
	return out, nil
}

// latestBrokenChainNudge returns the newest neutral continue before this
// episode. Only a queued neutral continue starts the second-turn halt leg.
func latestBrokenChainNudge(steps []RecoveryStep, episode string) (RecoveryStep, bool) {
	_, currentAt, ok := hostStamp(episode)
	if !ok {
		return RecoveryStep{}, false
	}
	var best RecoveryStep
	var bestAt time.Time
	found := false
	for _, step := range steps {
		if step.Ladder != LadderIdleTurn || step.Step != stepNudge ||
			step.Outcome != "queued" || step.Detail != BrokenToolChainContinueMessage {
			continue
		}
		_, at, ok := hostStamp(step.Episode)
		if !ok || !at.Before(currentAt) {
			continue
		}
		if !found || at.After(bestAt) {
			best, bestAt, found = step, at, true
		}
	}
	return best, found
}

// brokenChainHealthyAfter reports whether the structured reader retained a
// healthy tool-completed turn after the neutral continue's broken episode. The
// reader attaches only turns since the previous broken turn, so equal stamps
// are ordered by the event sequence rather than guessed from the timestamp.
func brokenChainHealthyAfter(episode, healthy string) bool {
	if healthy == "" {
		return false
	}
	_, priorAt, ok := hostStamp(episode)
	if !ok {
		return false
	}
	_, nextAt, ok := hostStamp(healthy)
	if !ok {
		return false
	}
	return !nextAt.Before(priorAt)
}

// haltRun is the shared state-machine write for the two terminal halt legs.
func (c *Chief) haltRun(ctx context.Context, st *journal.State, reason, detail string) error {
	m := run.New(c.eng, st.RunID)
	m.Slots = c.Queue
	m.Now = c.now
	return m.Halt(ctx, st.Owner, st.Token, reason, detail)
}

// haltBrokenToolChain lands the existing stalled halt on a second broken turn.
// The halt row is the state transition; its companion repair row names the
// structured shape without adding a ladder kind or a new halt reason. That row
// is a terminal broken-chain record, not a generic idle-ladder step:
// ladderSteps[LadderIdleTurn] remains nudge, second_nudge, question (AC10).
func (c *Chief) haltBrokenToolChain(ctx context.Context, st *journal.State,
	f IdleTurn, episode string) IdleLadderStep {
	detail := fmt.Sprintf("broken tool chain: %s at %s; no healthy turn followed the neutral continue",
		f.BrokenToolShape, f.TurnEndTS)
	if err := c.haltRun(ctx, st, run.ReasonStalled, detail); err != nil {
		return IdleLadderStep{RunID: st.RunID, Episode: episode, Step: stepHalt,
			Outcome: "refused", Reason: err.Error()}
	}
	req := RecoveryStepRequest{Ladder: LadderIdleTurn, Step: stepHalt, Episode: episode,
		Outcome: "halted", Detail: detail}
	seq, _, err := c.journalStepRow(ctx, st.RunID, recoveryTarget(LadderIdleTurn),
		"the broken tool chain halted the run after its neutral continue",
		recoveryKey(LadderIdleTurn, st.RunID, episode, stepHalt), recoveryObservation{
			Ladder: req.Ladder, Step: req.Step, Episode: req.Episode,
			Outcome: req.Outcome, Detail: req.Detail,
		})
	if err != nil {
		return IdleLadderStep{RunID: st.RunID, Episode: episode, Step: stepHalt,
			Outcome: "journal_failed", Reason: err.Error()}
	}
	return IdleLadderStep{RunID: st.RunID, Episode: episode, Step: stepHalt,
		Outcome: "halted", Seq: seq, Reason: detail}
}

// nudgeIdleTurn sends one nudge of the idle ladder through the shipped
// correction path and journals the step with what the verb answered. The
// correction's queue, boundary, and witness rules are CDT-828's and CDT-888's —
// this leg adds the sentence and the row, no third path to the session.
func (c *Chief) nudgeIdleTurn(ctx context.Context, st *journal.State,
	f IdleTurn, step string) IdleLadderStep {
	episode := f.TurnEndTS
	if canonical, _, ok := hostStamp(f.TurnEndTS); ok {
		episode = canonical
	}
	req := RecoveryStepRequest{Ladder: LadderIdleTurn, Step: step, Episode: episode}
	message := IdleTurnNudgeMessage
	if f.BrokenToolChain {
		message = BrokenToolChainContinueMessage
	}
	outcome := "queued"
	detail := message
	seq, landed, reason, err := c.advanceRecoveryStep(ctx, st, req, func() (string, string) {
		if cerr := c.Correct(ctx, CorrectRequest{RunID: st.RunID,
			Message: message}); cerr != nil {
			outcome, detail = "refused", cerr.Error()
			return outcome, detail
		}
		return outcome, detail
	})
	if err != nil {
		return IdleLadderStep{RunID: st.RunID, Episode: episode, Step: step,
			Outcome: "journal_failed", Reason: err.Error()}
	}
	if !landed {
		return IdleLadderStep{RunID: st.RunID, Episode: episode, Step: step,
			Outcome: "skipped", Reason: reason}
	}
	return IdleLadderStep{RunID: st.RunID, Episode: episode, Step: step,
		Outcome: outcome, Seq: seq, Reason: detail}
}

// passedSince reports whether one journaled stamp is at least d old at now. An
// unreadable stamp never passes the bound: the ladder waits rather than racing
// ahead of a step whose record it cannot read.
func passedSince(ts string, d time.Duration, now time.Time) bool {
	at, err := journal.ParseTS(ts)
	if err != nil {
		return false
	}
	return !now.Before(at.Add(d))
}

// LeaseLostStep is one dead-runner ladder action: the run, the runner PID the
// probe read, the step, and what it answered.
type LeaseLostStep struct {
	RunID   string `json:"run_id"`
	PID     int    `json:"pid"`
	Episode string `json:"episode"`
	Step    string `json:"step"`
	Outcome string `json:"outcome"`
	Seq     int64  `json:"seq"`
	Reason  string `json:"reason,omitempty"`
}

// ScanRunners is the watch's dead-runner reconciliation (SPEC-044 ### CDT-860
// AC4), run on the watch cadence ahead of the takeover scan so a running run
// whose runner process is dead lands this ladder rather than a `stalled` halt or
// a silent re-spawn.
//
// The probe is the run's own recorded runner PID from its pidfile
// (agent.ProbeRunner) — never the supervisor heartbeat and never the lease
// owner's `node-agent-<pid>` that reconcile.Run's lease arm reads. Answers that
// halt nothing: a live PID, a PID this probe cannot see (unknown), a run with no
// pidfile, and a container run (whose container outlives its client process) all
// keep the run running.
//
// A dead runner halts `lease_lost` through the state machine, which releases the
// run's slot in the same transaction; the ladder then retries inside that
// reason's budget of 1 through the chief's own resume/re-spawn route — the
// premise carried by the resume, as shipped — and asks the operator when the
// budget is spent or the retry is refused.
func (c *Chief) ScanRunners(ctx context.Context) ([]LeaseLostStep, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]LeaseLostStep, 0, len(ids))
	for _, id := range ids {
		st := c.stateOf(ctx, id)
		if st == nil {
			continue
		}
		switch st.Status {
		case journal.StatusRunning:
			rec := agent.ProbeRunner(id)
			if rec.State != agent.ProcessDead || rec.Container != "" {
				continue
			}
			out = append(out, c.haltDeadRunner(ctx, st, rec))
			continue
		case journal.StatusHalted:
			if st.Halt == nil || st.Halt.Reason != run.ReasonLeaseLost {
				continue
			}
			steps, err := c.advanceLeaseLostLadder(ctx, st)
			out = append(out, steps...)
			if err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

// haltDeadRunner lands AC4's halt: the machine's own lease_lost halt, which
// closes the run's slot inside the same transaction, then the ladder's `halt`
// step row keyed on the halt row it landed. A machine that refuses the halt
// writes no step row: the record refused the halt, so the ladder records nothing
// the record did not.
func (c *Chief) haltDeadRunner(ctx context.Context, st *journal.State,
	rec agent.RunnerRecord) LeaseLostStep {
	detail := fmt.Sprintf("the run's recorded runner pid %d is dead: chiefd reconciled it on the "+
		"watch cadence (SPEC-044 ### CDT-860 AC4)", rec.PID)
	outcome, reason := "halted", detail
	if err := c.haltRun(ctx, st, run.ReasonLeaseLost, detail); err != nil {
		return LeaseLostStep{RunID: st.RunID, PID: rec.PID, Step: stepHalt,
			Outcome: "refused", Reason: err.Error()}
	}
	halted := c.stateOf(ctx, st.RunID)
	if halted == nil || halted.Halt == nil {
		return LeaseLostStep{RunID: st.RunID, PID: rec.PID, Step: stepHalt,
			Outcome: "unrecorded", Reason: "the halt landed with no halt row"}
	}
	episode := haltEpisode(halted.Halt.Seq)
	req := RecoveryStepRequest{Ladder: LadderLeaseLost, Step: stepHalt, Episode: episode}
	seq, landed, why, err := c.advanceRecoveryStep(ctx, halted, req, func() (string, string) {
		return outcome, reason
	})
	if err != nil {
		return LeaseLostStep{RunID: st.RunID, PID: rec.PID, Episode: episode,
			Step: stepHalt, Outcome: "journal_failed", Reason: err.Error()}
	}
	if !landed {
		return LeaseLostStep{RunID: st.RunID, PID: rec.PID, Episode: episode,
			Step: stepHalt, Outcome: "skipped", Reason: why}
	}
	return LeaseLostStep{RunID: st.RunID, PID: rec.PID, Episode: episode,
		Step: stepHalt, Outcome: outcome, Seq: seq}
}

// haltEpisode keys a lease_lost episode on the halt row that opened it: one halt
// is one episode, so a second dead runner on the same run is a second episode
// with its own steps, and the same halt writes its steps once across every tick.
func haltEpisode(seq int64) string {
	return fmt.Sprintf("halt:%d", seq)
}

// advanceLeaseLostLadder walks the retry and question steps of a lease_lost
// episode: the reason's budget of 1 buys one automatic retry through the chief's
// resume verb (the re-spawn that carries the journaled premise), and a spent
// budget or a refused retry is the operator's, once.
func (c *Chief) advanceLeaseLostLadder(ctx context.Context, st *journal.State) (
	[]LeaseLostStep, error) {
	episode := haltEpisode(st.Halt.Seq)
	steps := recoveryStepsOf(st)
	out := make([]LeaseLostStep, 0, 2)
	// The halt step row of an episode the record landed in an earlier boot: the
	// row rides the halt row the journal already carries.
	if _, ok := recoveryStepAt(steps, LadderLeaseLost, episode, stepHalt); !ok {
		req := RecoveryStepRequest{Ladder: LadderLeaseLost, Step: stepHalt, Episode: episode}
		seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, func() (string, string) {
			return "halted", st.Halt.Detail
		})
		if err != nil {
			return out, err
		}
		if landed {
			out = append(out, LeaseLostStep{RunID: st.RunID, Episode: episode,
				Step: stepHalt, Outcome: "halted", Seq: seq})
		}
	}
	retry, hasRetry := recoveryStepAt(steps, LadderLeaseLost, episode, stepRetry)
	_, hasQuestion := recoveryStepAt(steps, LadderLeaseLost, episode, stepQuestion)
	switch {
	case !hasRetry && !hasQuestion && st.Halt.Remaining >= 1:
		req := RecoveryStepRequest{Ladder: LadderLeaseLost, Step: stepRetry, Episode: episode}
		outcome, detail := "resumed", ""
		seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, func() (string, string) {
			if _, rerr := c.Resume(ctx, st.RunID); rerr != nil {
				outcome, detail = "refused", rerr.Error()
				return outcome, detail
			}
			detail = "the run's recorded runner was re-spawned with its premise"
			return outcome, detail
		})
		if err != nil {
			return out, err
		}
		if landed {
			out = append(out, LeaseLostStep{RunID: st.RunID, Episode: episode,
				Step: stepRetry, Outcome: outcome, Seq: seq})
		}
		return out, nil
	case hasRetry && !hasQuestion && !strings.HasPrefix(retry.Outcome, "resumed"):
		// The one automatic retry was refused: the episode is the operator's.
		return out, c.askOperator(ctx, st, LadderLeaseLost, episode, &out)
	case !hasRetry && !hasQuestion && st.Halt.Remaining < 1:
		// The budget is spent before the ladder ever reached for it.
		return out, c.askOperator(ctx, st, LadderLeaseLost, episode, &out)
	}
	return out, nil
}

// HandshakeStep is one handshake ladder action.
type HandshakeStep struct {
	RunID   string `json:"run_id"`
	Boot    string `json:"boot"`
	Episode string `json:"episode"`
	Step    string `json:"step"`
	Outcome string `json:"outcome"`
	Seq     int64  `json:"seq"`
	Reason  string `json:"reason,omitempty"`
}

// ScanHandshakes is the per-boot handshake ladder (SPEC-044 ### CDT-860 AC5). A
// run the host handshake halted gets one automatic retry per chiefd boot,
// through the same resume/re-spawn route. The allowance is derived from this
// boot's start — the episode key every step rides opens with
// `boot:<boot stamp>` — and journaled with the row that spends it, so a chiefd
// restart grants a fresh allowance and the ladder never loops unbounded across
// boots. A second handshake failure in the same boot asks the operator once and
// stops.
//
// `RetryBudgets["handshake_failed"] = 1` stays what it was: the machine's
// lifetime budget for the operator's resume. The two readings are never
// conflated (SCOPE-Q-4) — this pass asks the machine for the resume and the
// machine answers with its own budget, and the per-boot count is the ladder's.
func (c *Chief) ScanHandshakes(ctx context.Context) ([]HandshakeStep, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	boot := c.bootStamp()
	out := make([]HandshakeStep, 0, len(ids))
	for _, id := range ids {
		st := c.stateOf(ctx, id)
		if st == nil || st.Status != journal.StatusHalted || st.Halt == nil ||
			st.Halt.Reason != run.ReasonHandshakeFailed {
			continue
		}
		episode := bootEpisode(boot, st.Halt.Seq)
		steps := recoveryStepsOf(st)
		_, hasQuestion := recoveryStepAt(steps, LadderHandshakeFailed, episode, stepQuestion)
		if hasQuestion {
			continue
		}
		if c.handshakeRestartsThisBoot(steps, boot) >= c.handshakeRetriesPerBoot() {
			// The boot already spent its allowance: the second failure is the
			// operator's, and it is named once for this halt.
			req := RecoveryStepRequest{Ladder: LadderHandshakeFailed, Step: stepQuestion,
				Episode: episode, Outcome: "asked",
				Detail: RecoveryQuestionText(LadderHandshakeFailed)}
			seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, nil)
			if err != nil {
				return out, err
			}
			if landed {
				out = append(out, HandshakeStep{RunID: id, Boot: boot, Episode: episode,
					Step: stepQuestion, Outcome: "asked", Seq: seq})
			}
			continue
		}
		req := RecoveryStepRequest{Ladder: LadderHandshakeFailed, Step: stepRetry,
			Episode: episode}
		outcome := "resumed"
		seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, func() (string, string) {
			if _, rerr := c.Resume(ctx, st.RunID); rerr != nil {
				outcome = "refused"
				return outcome, rerr.Error()
			}
			return outcome, "the boot's one automatic handshake retry re-spawned the run"
		})
		if err != nil {
			return out, err
		}
		if landed {
			out = append(out, HandshakeStep{RunID: id, Boot: boot, Episode: episode,
				Step: stepRetry, Outcome: outcome, Seq: seq})
		}
	}
	return out, nil
}

// bootEpisode keys a handshake_failed episode on this boot and the halt row that
// opened it: a new boot's stamp has never been written, so its allowance starts
// at zero (AC5, SCOPE-Q-4).
func bootEpisode(boot string, haltSeq int64) string {
	return fmt.Sprintf("boot:%s#halt:%d", boot, haltSeq)
}

// handshakeRestartsThisBoot counts the automatic handshake retries this boot has
// already journaled for the run.
func (c *Chief) handshakeRestartsThisBoot(steps []RecoveryStep, boot string) int {
	prefix := "boot:" + boot
	n := 0
	for _, s := range steps {
		if s.Ladder == LadderHandshakeFailed && s.Step == stepRetry &&
			strings.HasPrefix(s.Episode, prefix) {
			n++
		}
	}
	return n
}

// TurnErrorStep is one turn-error ladder action.
type TurnErrorStep struct {
	RunID   string `json:"run_id"`
	Episode string `json:"episode"`
	Kind    string `json:"kind,omitempty"`
	Step    string `json:"step"`
	Outcome string `json:"outcome"`
	Seq     int64  `json:"seq"`
	Reason  string `json:"reason,omitempty"`
}

// ScanTurnErrors is the turn-error ladder (SPEC-044 ### CDT-860 AC7). The
// evidence is the same host-session reader the idle finding rides, extended with
// the errored turn's kind: an errored turn end whose pinned kind qualifies gets
// one resume correction with the exact AC7 sentence per episode, and a second
// qualifying error with no durable progress between asks the operator and stops —
// no second correction, no halt, and no retry budget spent.
//
// A kind this reading does not list, an errored turn with no readable kind, and
// an ordinary completed turn all trigger nothing (AC7's fail-closed arms).
func (c *Chief) ScanTurnErrors(ctx context.Context) ([]TurnErrorStep, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TurnErrorStep, 0, len(ids))
	for _, id := range ids {
		st := c.stateOf(ctx, id)
		if st == nil || st.Status != journal.StatusRunning {
			continue
		}
		live, err := c.sessionLiveness().Liveness(ctx, st)
		if err != nil {
			continue
		}
		if live.BrokenToolChain {
			continue
		}
		episode, ok := live.turnErrorAt()
		if !ok {
			continue
		}
		steps := recoveryStepsOf(st)
		_, hasQuestion := recoveryStepAt(steps, LadderTurnError, episode, stepQuestion)
		_, hasCorrection := recoveryStepAt(steps, LadderTurnError, episode, stepResumeCorrection)
		if hasQuestion || hasCorrection {
			continue
		}
		prior, hasPrior := priorTurnErrorEpisode(steps, episode)
		if hasPrior && !turnErrorProgressAfter(live, st, prior) {
			// The resume correction of the previous error bought nothing: the
			// second qualifying error is the operator's, and it is asked once.
			req := RecoveryStepRequest{Ladder: LadderTurnError, Step: stepQuestion,
				Episode: episode, Outcome: "asked",
				Detail: RecoveryQuestionText(LadderTurnError)}
			seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, nil)
			if err != nil {
				return out, err
			}
			if landed {
				out = append(out, TurnErrorStep{RunID: id, Episode: episode,
					Kind: live.TurnErrorKind, Step: stepQuestion, Outcome: "asked", Seq: seq})
			}
			continue
		}
		req := RecoveryStepRequest{Ladder: LadderTurnError, Step: stepResumeCorrection,
			Episode: episode}
		outcome := "queued"
		seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, func() (string, string) {
			if cerr := c.Correct(ctx, CorrectRequest{RunID: id,
				Message: TurnErrorResumeMessage}); cerr != nil {
				outcome = "refused"
				return outcome, cerr.Error()
			}
			return outcome, TurnErrorResumeMessage
		})
		if err != nil {
			return out, err
		}
		if landed {
			out = append(out, TurnErrorStep{RunID: id, Episode: episode,
				Kind: live.TurnErrorKind, Step: stepResumeCorrection,
				Outcome: outcome, Seq: seq})
		}
	}
	return out, nil
}

// priorTurnErrorEpisode answers the newest turn_error episode older than one
// episode, and whether the record carries one.
func priorTurnErrorEpisode(steps []RecoveryStep, episode string) (string, bool) {
	best, found := "", false
	for _, s := range steps {
		if s.Ladder != LadderTurnError || s.Episode == "" || s.Episode == episode {
			continue
		}
		if !found || s.Episode > best {
			best, found = s.Episode, true
		}
	}
	return best, found
}

// turnErrorProgressAfter reports durable progress strictly newer than one
// episode's turn-end stamp (SPEC-044 ### CDT-860 AC7): the journaled session
// output time, the attempt boundary, the session's own transcript time, and a
// worktree commit. A heartbeat is no progress reading and never reaches it, and
// an unreadable stamp moves nothing.
func turnErrorProgressAfter(live Liveness, st *journal.State, at string) bool {
	target, err := journal.ParseTS(at)
	if err != nil {
		return false
	}
	for _, ts := range []string{st.ProgressTS, st.AttemptTS, live.OutputTS, live.CommitTS} {
		next, err := journal.ParseTS(ts)
		if err != nil {
			continue
		}
		if next.After(target) {
			return true
		}
	}
	return false
}

// askOperator lands one ladder's question step (SCOPE-Q-3): the `repair` row
// whose detail is the sentence the operator reads. The served
// needs_operator reading, the run row, and the timeline all fold from this row.
func (c *Chief) askOperator(ctx context.Context, st *journal.State,
	ladder, episode string, out *[]LeaseLostStep) error {
	req := RecoveryStepRequest{Ladder: ladder, Step: stepQuestion,
		Episode: episode, Outcome: "asked", Detail: RecoveryQuestionText(ladder)}
	seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, nil)
	if err != nil {
		return err
	}
	if landed {
		*out = append(*out, LeaseLostStep{RunID: st.RunID, Episode: episode,
			Step: stepQuestion, Outcome: "asked", Seq: seq})
	}
	return nil
}

// recoveryStepAt answers one episode's step row, if the record carries it.
func recoveryStepAt(steps []RecoveryStep, ladder, episode, step string) (RecoveryStep, bool) {
	for _, s := range steps {
		if s.Ladder == ladder && s.Episode == episode && s.Step == step {
			return s, true
		}
	}
	return RecoveryStep{}, false
}

// servedIdleTurnList copies the last idle pass's findings, ordered by run id for
// a stable pass. The ladder acts on that snapshot: the finding the scan proved,
// with no second read of the session tree.
func (c *Chief) servedIdleTurnList() []IdleTurn {
	c.idleMu.RLock()
	defer c.idleMu.RUnlock()
	out := make([]IdleTurn, 0, len(c.idleServed))
	for _, f := range c.idleServed {
		out = append(out, f)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].RunID < out[j-1].RunID; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
