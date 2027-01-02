package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The recovery ladders (SPEC-044 ### CDT-860 AC1): the bounded way a stuck run
// is recovered by chiefd itself — nudge, retry, wait out a model outage, then
// ask the operator. Every ladder is a closed, finite, ordered step list over
// one episode, and every step is one `repair` journal row: the record's closed
// event-kind set is unchanged, no new halt reason rides here, and no schema
// bump is needed. The ladder acts; the row is the record of the act; the served
// reading is the fold of the rows.
//
// Nothing here invents a finding. The ladders act on readings the journal and
// the host session already carry: the CDT-859 `idle_turn` finding, the run's
// recorded runner PID, the halt reason the machine landed, the model server's
// read-only answer, and the host session's turn-error evidence.

// The closed ladder set. A ladder kind outside this set names nothing and is
// refused, so no caller can grow the set from the outside.
const (
	LadderIdleTurn           = "idle_turn"
	LadderLeaseLost          = "lease_lost"
	LadderHandshakeFailed    = "handshake_failed"
	LadderModelOutage        = "model_outage"
	LadderTurnError          = "turn_error"
	LadderPremiseUndelivered = "premise_undelivered"
)

// The step names, shared by every ladder: the verb of the step the row names.
const (
	stepNudge            = "nudge"
	stepSecondNudge      = "second_nudge"
	stepHalt             = "halt"
	stepRetry            = "retry"
	stepWaitingModel     = "waiting_model"
	stepResumed          = "resumed"
	stepResumeCorrection = "resume_correction"
	stepPremiseResend    = "premise_resend"
	stepQuestion         = "question"
)

// ladderSteps is the closed ladder set with its ordered steps. Every list is
// finite and every ladder ends at its question step: the walk has no branch, so
// one episode is one ordered prefix of one list.
var ladderSteps = map[string][]string{
	LadderIdleTurn:           {stepNudge, stepSecondNudge, stepQuestion},
	LadderLeaseLost:          {stepHalt, stepRetry, stepQuestion},
	LadderHandshakeFailed:    {stepRetry, stepQuestion},
	LadderModelOutage:        {stepWaitingModel, stepResumed, stepQuestion},
	LadderTurnError:          {stepResumeCorrection, stepQuestion},
	LadderPremiseUndelivered: {stepPremiseResend, stepQuestion},
}

// The named step ceilings (AC1): the most steps one episode of one ladder can
// journal. Each is the length of that ladder's step list, pinned by
// TestRecoveryLaddersAreClosedAndFinite, so a step added to a list moves its
// ceiling and its test together. Chief.ladderCeilings overrides a value for a
// test; a ceiling of 0 is no override.
const (
	DefaultIdleTurnLadderCeiling           = 3
	DefaultLeaseLostLadderCeiling          = 3
	DefaultHandshakeFailedLadderCeiling    = 2
	DefaultModelOutageLadderCeiling        = 3
	DefaultTurnErrorLadderCeiling          = 2
	DefaultPremiseUndeliveredLadderCeiling = 2
)

var ladderCeilings = map[string]int{
	LadderIdleTurn:           DefaultIdleTurnLadderCeiling,
	LadderLeaseLost:          DefaultLeaseLostLadderCeiling,
	LadderHandshakeFailed:    DefaultHandshakeFailedLadderCeiling,
	LadderModelOutage:        DefaultModelOutageLadderCeiling,
	LadderTurnError:          DefaultTurnErrorLadderCeiling,
	LadderPremiseUndelivered: DefaultPremiseUndeliveredLadderCeiling,
}

// The named time bounds of the ladders (AC2, AC5, AC6). Each has a Chief seam
// of the same name so a test pins the boundary without sleeping.
const (
	// DefaultIdleTurnSecondNudge is AC2's step 2: the second nudge goes out ten
	// minutes after the first one landed.
	DefaultIdleTurnSecondNudge = 10 * time.Minute
	// DefaultModelProbeInterval is AC6's cadence: one read-only health/models
	// request every 60 seconds while a model server is being waited out.
	DefaultModelProbeInterval = 60 * time.Second
	// DefaultModelOutageAsk is AC6's question bound: after 30 minutes
	// continuously down the outage is the operator's, not chiefd's.
	DefaultModelOutageAsk = 30 * time.Minute
	// DefaultHandshakeRetriesPerBoot is the per-boot handshake allowance
	// (SPEC-080 CDT-962 AC1): three automatic retries of a handshake_failed run
	// per chiefd boot before the operator question.
	DefaultHandshakeRetriesPerBoot = 3
	// DefaultHandshakeRetryBackoff is the first backoff of the schedule: the
	// minimum age of the halt row before the first automatic handshake retry
	// may be journaled. The CDT-967 correction-restart ladder keeps its own
	// DefaultCorrectionRestartBackoff (60 s).
	DefaultHandshakeRetryBackoff = 30 * time.Second

	// DefaultModelProbeWait bounds one probe request. The probe is a health
	// read: a server that answers nothing inside the bound is an outage, and a
	// probe that hangs never holds the watch.
	DefaultModelProbeWait = 10 * time.Second
)

// DefaultHandshakeRetryBackoffs is the growing schedule measured from the halt
// row for the automatic handshake retries (SPEC-080 CDT-962 AC1): retry 1
// waits 30 s, retry 2 waits 2 min, retry 3 waits 5 min; the operator question
// waits the last bound.
var DefaultHandshakeRetryBackoffs = []time.Duration{
	30 * time.Second, 2 * time.Minute, 5 * time.Minute,
}

// The exact correction texts of the ladders (SPEC-044 ### CDT-860 AC2, AC7).
// The words are the acceptance criterion, so they are constants and no ladder
// re-words them at runtime.
const (
	// IdleTurnNudgeMessage is AC2's step-1 nudge.
	IdleTurnNudgeMessage = "Your last turn ended without a tool call. " +
		"Continue your plan, or raise a halt card if you have a question."
	// BrokenToolChainContinueMessage is the one neutral continue for a broken
	// structured tool chain. It names no model, markup, or tool.
	BrokenToolChainContinueMessage = "Your last turn ended without finishing a tool call. " +
		"Continue from your last step using the tools."
	// TurnErrorResumeMessage is AC7's resume correction.
	TurnErrorResumeMessage = "Resume from your last step. Continue."
)

// recoveryTargetPrefix opens the `target` of every ladder step row, so a ladder
// row is one prefix test away from every other repair row the journal carries —
// the CDT-859 `idle_turn` finding's own row included.
const recoveryTargetPrefix = "recovery:"

// recoveryTarget names the ladder in the row's target field (AC1).
func recoveryTarget(ladder string) string {
	return recoveryTargetPrefix + ladder
}

// recoveryKey names one step of one episode of one ladder: the key AppendChecked
// makes idempotent. Run, episode, and step are AC1's three identities — the same
// step of the same episode writes one row across every watch tick, every serve,
// and every chiefd restart, because the episode's identity is a journaled stamp,
// never process memory.
func recoveryKey(ladder, runID, episode, step string) string {
	return recoveryTargetPrefix + ladder + ":" + runID + "#" + episode + "#" + step
}

// RecoveryStep is one journaled ladder step: the served reading of one `repair`
// row of the recovery family. It is what GET /v1/checks, the run row, and the
// run detail serve, and what the Chief UI timeline words.
type RecoveryStep struct {
	Ladder  string `json:"ladder"`
	Step    string `json:"step"`
	Episode string `json:"episode,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Detail  string `json:"detail,omitempty"`
	TS      string `json:"ts"`
	Seq     int64  `json:"seq"`
}

// recoveryObservation is the step inside the row's Observation field: the
// ladder, the step, the episode it belongs to, and what the step's action
// answered. The episode travels in the row so the record names the episode the
// step walked without a session read.
type recoveryObservation struct {
	Ladder  string `json:"ladder"`
	Step    string `json:"step"`
	Episode string `json:"episode"`
	Outcome string `json:"outcome,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// RecoveryStep is one step a ladder pass wants to take: the ladder, the step of
// its list, the episode's identity, and the outcome the pass will report.
type RecoveryStepRequest struct {
	Ladder  string
	Step    string
	Episode string
	Outcome string
	Detail  string
}

// recoveryQuestions are the operator questions the ladders ask (AC2, AC4, AC5,
// AC6, AC7, SCOPE-Q-3): one sentence naming what stopped and what the operator
// can do. The text rides the question row and the served reading.
var recoveryQuestions = map[string]string{
	LadderIdleTurn: "the run's session ended a turn and stayed quiet through two nudges: " +
		"answer it, resume it, or stop it",
	LadderLeaseLost: "the run's recorded host runner process died and its lease_lost retry " +
		"budget is spent: resume the run or retry the ticket",
	LadderHandshakeFailed: "the run's host handshake failed again in this chiefd boot, so the " +
		"boot's three automatic retries are spent: resume it or retry it",
	LadderModelOutage: "the run's model server has refused for over the outage bound; chiefd " +
		"never unlocks or restarts a model server, so the server is the operator's to fix",
	LadderTurnError: "the run's session ended a second turn in the same error with no progress " +
		"between, so the ladder's one resume correction is spent: answer it or resume it",
	LadderPremiseUndelivered: "the run's premise was not delivered and its one automatic resend is " +
		"spent: provide the premise, resume the run, or retry the ticket",
}

// RecoveryQuestionText is the question sentence one ladder asks. An unknown
// ladder names no question.
func RecoveryQuestionText(ladder string) string {
	return recoveryQuestions[ladder]
}

// bootStamp names this chiefd boot for a per-boot episode key (SPEC-044
// ### CDT-860 AC5, SCOPE-Q-4): the moment the Chief was built, in the record's
// canonical second form plus the sub-second component when it has one. Two
// chiefd boots inside the same second carry different nanosecond starts, so
// their episode keys differ and the allowance is fresh for each boot — the
// allowance is derived from the boot start and journaled with the row that
// spends it, never a lifetime counter.
func (c *Chief) bootStamp() string {
	stamp := journal.FormatTS(c.started)
	if ns := c.started.Nanosecond(); ns != 0 {
		return fmt.Sprintf("%s.%09d", stamp, ns)
	}
	return stamp
}

// ladderCeiling is one ladder's step ceiling: the named default, overridable
// for a test through Chief.ladderCeilings. An unknown ladder has no ceiling.
func (c *Chief) ladderCeiling(ladder string) int {
	if v, ok := c.ladderCeilings[ladder]; ok && v > 0 {
		return v
	}
	return ladderCeilings[ladder]
}

// idleSecondNudgeBound, modelProbeInterval, modelOutageAskBound, and
// handshakeRetriesPerBoot are the named bounds with their test seams: a
// non-positive override is no override.
func (c *Chief) idleSecondNudgeBound() time.Duration {
	if c.idleSecondNudge > 0 {
		return c.idleSecondNudge
	}
	return DefaultIdleTurnSecondNudge
}

func (c *Chief) modelProbeInterval() time.Duration {
	if c.modelProbeEvery > 0 {
		return c.modelProbeEvery
	}
	return DefaultModelProbeInterval
}

func (c *Chief) modelOutageAskBound() time.Duration {
	if c.modelOutageAsk > 0 {
		return c.modelOutageAsk
	}
	return DefaultModelOutageAsk
}

func (c *Chief) handshakeRetriesPerBoot() int {
	if c.handshakeBootAllowance > 0 {
		return c.handshakeBootAllowance
	}
	return DefaultHandshakeRetriesPerBoot
}

// handshakeRetryBackoff is the halt-row floor for one handshake step: the
// growing 30 s / 2 min / 5 min schedule indexed by the step's 1-based position
// (SPEC-080 CDT-962 AC1), saturating at the last bound for the operator
// question. A positive Chief.handshakeBackoff override replaces the schedule.
func (c *Chief) handshakeRetryBackoff(stepIndex int) time.Duration {
	if c.handshakeBackoff != 0 {
		return c.handshakeBackoff
	}
	sched := DefaultHandshakeRetryBackoffs
	if len(sched) == 0 {
		return DefaultHandshakeRetryBackoff
	}
	if stepIndex < 1 {
		stepIndex = 1
	}
	if stepIndex > len(sched) {
		stepIndex = len(sched)
	}
	return sched[stepIndex-1]
}

// premiseResendBound reads the same premise_turn_begin_wait_s setting as the
// agent. CDT-909's default and key stay in agent; the ladder only reuses them.
func (c *Chief) premiseResendBound() time.Duration {
	cfg, err := agent.Load(nil, c.mroot)
	if err == nil && cfg.PremiseTurnBeginWait > 0 {
		return cfg.PremiseTurnBeginWait
	}
	return agent.DefaultPremiseTurnBeginWait
}

// repairRowOf is one `repair` step row's replayed reading: the decoded
// observation beside the row's stamp and seq. The recovery ladders and the
// post-release watch share it, each with its own observation shape.
type repairRowOf[T any] struct {
	Observation T
	TS          string
	Seq         int64
}

// repairRowsOf folds the step rows of one target prefix out of a replayed
// state, oldest first, decoding each row's Observation into T. A row that does
// not decode, a row whose target is the bare prefix, and a row the ok predicate
// refuses are skipped — the fold fails closed and invents no step.
func repairRowsOf[T any](st *journal.State, prefix string,
	ok func(T) bool) []repairRowOf[T] {
	if st == nil {
		return nil
	}
	var out []repairRowOf[T]
	for _, r := range st.Repairs {
		if len(r.Target) <= len(prefix) || r.Target[:len(prefix)] != prefix {
			continue
		}
		var obs T
		if json.Unmarshal([]byte(r.Observation), &obs) != nil || !ok(obs) {
			continue
		}
		out = append(out, repairRowOf[T]{Observation: obs, TS: r.TS, Seq: r.Seq})
	}
	return out
}

// journalStepRow writes one `repair` step row — the shared journaling of the
// recovery ladders and the post-release watch (SPEC-044 ### CDT-860 AC1,
// SPEC-063 ### CDT-861 AC8): the closed `repair` kind, the caller's target,
// the decoded observation, the action sentence, and the caller's idempotency
// key through AppendChecked — the legality gate and the idempotency gate, so
// the same key answers the same seq on every later tick and every boot.
func (c *Chief) journalStepRow(ctx context.Context, runID, target, action,
	idempotencyKey string, observation any) (seq int64, created bool, err error) {
	payload, err := json.Marshal(journal.RepairPayload{
		Target:      target,
		Observation: string(jsonMust(observation)),
		Action:      action,
	})
	if err != nil {
		return 0, false, err
	}
	ev := journal.Event{
		TS:             journal.FormatTS(c.now()),
		RunID:          runID,
		Kind:           journal.KindRepair,
		Payload:        payload,
		IdempotencyKey: idempotencyKey,
	}
	seq, created, err = c.eng.AppendChecked(ctx, ev)
	if err != nil {
		return 0, false, fmt.Errorf("chief: journal %s on %s: %w",
			target, ev.RunID, err)
	}
	return seq, created, nil
}

// recoveryStepsOf folds one run's ladder step rows out of its replayed state,
// oldest first. A repair row whose observation is not the recovery shape is not
// a ladder step and is skipped — the fold fails closed and invents no step.
func recoveryStepsOf(st *journal.State) []RecoveryStep {
	rows := repairRowsOf(st, recoveryTargetPrefix,
		func(o recoveryObservation) bool { return o.Ladder != "" && o.Step != "" })
	out := make([]RecoveryStep, 0, len(rows))
	for _, r := range rows {
		obs := r.Observation
		out = append(out, RecoveryStep{
			Ladder:  obs.Ladder,
			Step:    obs.Step,
			Episode: obs.Episode,
			Outcome: obs.Outcome,
			Detail:  obs.Detail,
			TS:      r.TS,
			Seq:     r.Seq,
		})
	}
	return out
}

// recoveryEpisodeSteps answers one episode's steps, oldest first.
func recoveryEpisodeSteps(steps []RecoveryStep, ladder, episode string) []RecoveryStep {
	var out []RecoveryStep
	for _, s := range steps {
		if s.Ladder == ladder && s.Episode == episode && s.Outcome != "skipped" {
			out = append(out, s)
		}
	}
	return out
}

// recoveryHasStep reports whether the episode already ran one step.
func recoveryHasStep(steps []RecoveryStep, ladder, episode, step string) bool {
	for _, s := range steps {
		if s.Ladder == ladder && s.Episode == episode && s.Step == step {
			return true
		}
	}
	return false
}

// recoveryEpisodeAsked reports whether one episode already asked the operator:
// its question step landed. The question is where a ladder ends, so an episode
// that asked runs no further automatic step (AC1).
func recoveryEpisodeAsked(steps []RecoveryStep, ladder, episode string) bool {
	return recoveryHasStep(steps, ladder, episode, stepQuestion)
}

// recoveryStepDue reports whether a ladder step may run for one episode, and
// names the reason it may not. The refusals are AC1's four bounds: an unknown
// ladder, a step outside that ladder's ordered list, a step the episode already
// ran, and a ceiling the episode reached. The ceiling is counted over the
// episode's journaled rows, so a chiefd restart changes nothing.
func (c *Chief) recoveryStepDue(st *journal.State, req RecoveryStepRequest) (bool, string) {
	steps, known := ladderSteps[req.Ladder]
	if !known {
		return false, fmt.Sprintf("%q is not a recovery ladder", req.Ladder)
	}
	inList := false
	for _, s := range steps {
		if s == req.Step {
			inList = true
			break
		}
	}
	if !inList {
		return false, fmt.Sprintf("%s is not a step of the %s ladder", req.Step, req.Ladder)
	}
	if req.Episode == "" {
		return false, "a ladder step needs the episode it belongs to"
	}
	done := recoveryEpisodeSteps(recoveryStepsOf(st), req.Ladder, req.Episode)
	for _, s := range done {
		if s.Step == req.Step {
			return false, fmt.Sprintf("the %s ladder already ran %s for episode %s",
				req.Ladder, req.Step, req.Episode)
		}
	}
	if ceil := c.ladderCeiling(req.Ladder); ceil > 0 && len(done) >= ceil {
		return false, fmt.Sprintf("the %s ladder reached its ceiling of %d steps for episode %s",
			req.Ladder, ceil, req.Episode)
	}
	return true, ""
}

// journalRecoveryStep writes one ladder step row (AC1): the `repair` kind, the
// target naming the ladder, the observation naming the step, its episode, and
// its outcome. AppendChecked is the legality gate and the idempotency gate —
// the same key answers the same seq on every later tick.
func (c *Chief) journalRecoveryStep(ctx context.Context, runID string,
	req RecoveryStepRequest) (int64, error) {
	seq, _, err := c.journalStepRow(ctx, runID, recoveryTarget(req.Ladder),
		"the "+req.Ladder+" ladder ran "+req.Step+
			" (SPEC-044 ### CDT-860 AC1)",
		recoveryKey(req.Ladder, runID, req.Episode, req.Step),
		recoveryObservation{
			Ladder: req.Ladder, Step: req.Step, Episode: req.Episode,
			Outcome: req.Outcome, Detail: req.Detail,
		})
	if err != nil {
		return 0, err
	}
	return seq, nil
}

// foldStepAnswer answers a step row's words from its request and its act's
// answer: the act's outcome, and the act's detail when it carries one — a step
// that ran answers what it ran, and a step whose act stayed quiet keeps the
// request's own sentence. A request that names no outcome answers "ok". The
// recovery ladders and the post-release watch share the fold.
func foldStepAnswer(outcome, detail string, act func() (string, string)) (
	string, string) {
	if outcome == "" {
		outcome = "ok"
	}
	if act == nil {
		return outcome, detail
	}
	o, d := act()
	if d == "" {
		d = detail
	}
	return o, d
}

// advanceRecoveryStep is a pass's whole ladder leg: refuse the step the record
// already carries, perform the caller's action, and journal what it answered.
// The action runs between the two, so the row's outcome is the act's answer and
// a step that was refused costs no action.
func (c *Chief) advanceRecoveryStep(ctx context.Context, st *journal.State,
	req RecoveryStepRequest, act func() (outcome string, detail string)) (
	seq int64, landed bool, reason string, err error) {
	if due, why := c.recoveryStepDue(st, req); !due {
		return 0, false, why, nil
	}
	// A pass with no action names its own outcome and detail — the question
	// step carries its sentence that way, the record being the writing.
	req.Outcome, req.Detail = foldStepAnswer(req.Outcome, req.Detail, act)
	seq, err = c.journalRecoveryStep(ctx, st.RunID, req)
	if err != nil {
		return 0, false, "", err
	}
	return seq, true, "", nil
}

// recoveryProgressSteps are the steps that mean a ladder moved on past the
// question it asked: the walk resumed, retried, nudged, or sent a correction.
// A `waiting_model` row is a re-probe that records the outage still standing,
// so it clears nothing.
var recoveryProgressSteps = map[string]bool{
	stepNudge:            true,
	stepSecondNudge:      true,
	stepRetry:            true,
	stepResumed:          true,
	stepResumeCorrection: true,
	stepPremiseResend:    true,
}

// recoveryQuestionOf is the run's open operator question (SCOPE-Q-3): the newest
// question step the record carries. The clearing rule is AC2's and CDT-888's:
// durable progress strictly newer than the question's stamp ends it — a
// heartbeat never feeds the comparison — and an operator action moves the
// attempt boundary, which is one of the stamps the same predicate reads.
func recoveryQuestionOf(steps []RecoveryStep, rs RunStatus) (RecoveryStep, bool) {
	question, best := RecoveryStep{}, int64(0)
	for _, s := range steps {
		if s.Step != stepQuestion || s.Seq <= best {
			continue
		}
		question, best = s, s.Seq
	}
	if best == 0 {
		return RecoveryStep{}, false
	}
	// The ladder's own later word is durable record progress newer than the ask:
	// the model server that answered, the runner that came back, the new episode
	// the session started. The newest step of that ladder is no longer the
	// question, so the question it asked is over.
	newest, newestSeq := RecoveryStep{}, question.Seq
	for _, s := range steps {
		if s.Ladder == question.Ladder && s.Seq > newestSeq {
			newest, newestSeq = s, s.Seq
		}
	}
	if newestSeq > question.Seq && recoveryProgressSteps[newest.Step] {
		return RecoveryStep{}, false
	}
	if progressMovesOn(rs.progressTS, rs.attemptTS, rs.cardTS, question.TS) {
		return RecoveryStep{}, false
	}
	return question, true
}

// recoveryOutageEpisode answers the model-outage episode the record leaves open:
// the newest `waiting_model` row that no `resumed` row of the same episode has
// answered (SPEC-044 ### CDT-860 AC6). Its stamp is the moment the outage
// started being waited out, so the 30-minute bound and the served reading read
// the record, never process memory.
//
// The episode is opened and closed by that pair alone. The question step is one
// step OF the outage — the operator is asked once and the run keeps waiting —
// so it neither opens an episode nor closes one, and a continuous outage stays
// one episode across every window it lasts. The outage therefore stays armed for
// the served reading until the probe answers, because asking the operator ends
// the ask and not the outage.
func recoveryOutageEpisode(steps []RecoveryStep) (RecoveryStep, bool) {
	answered := map[string]bool{}
	open := map[string]RecoveryStep{}
	for _, s := range steps {
		if s.Ladder != LadderModelOutage || s.Episode == "" {
			continue
		}
		switch s.Step {
		case stepResumed:
			answered[s.Episode] = true
		case stepWaitingModel:
			if cur, ok := open[s.Episode]; !ok || s.Seq > cur.Seq {
				open[s.Episode] = s
			}
		}
	}
	best, bestSeq := RecoveryStep{}, int64(0)
	for _, s := range open {
		if answered[s.Episode] || s.Seq <= bestSeq {
			continue
		}
		best, bestSeq = s, s.Seq
	}
	if bestSeq == 0 {
		return RecoveryStep{}, false
	}
	return best, true
}

// recoveryReadings is the one fold every reader of the ladder readings calls —
// the board row, the run detail, the full-read fallback, and GET /v1/checks —
// so all four answer the same steps, question, and outage reading off the same
// replayed state. The three stamps are the durable-progress readings the open
// question is compared against.
func recoveryReadings(st *journal.State, progressTS, attemptTS, cardTS string) (
	steps []RecoveryStep, question, questionTS string, waiting bool) {
	steps = recoveryStepsOf(st)
	rs := RunStatus{progressTS: progressTS, attemptTS: attemptTS, cardTS: cardTS}
	if q, ok := recoveryQuestionOf(steps, rs); ok {
		question, questionTS = q.Detail, q.TS
	}
	_, waiting = recoveryOutageEpisode(steps)
	return steps, question, questionTS, waiting
}
