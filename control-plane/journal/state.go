package journal

import (
	"encoding/json"
	"time"
)

// Status is the run position that replay derives. Named states, per CDT-643
// AC6: claimed, running, halted:<reason>, completed, failed. SPEC-054 AC1 adds
// the parked state `suspended` — a deliberate unload, never a halt (D1).
type Status string

const (
	StatusNew       Status = ""          // no events yet
	StatusClaimed   Status = "claimed"   // an owner holds the lease
	StatusRunning   Status = "running"   // work is in flight
	StatusHalted    Status = "halted"    // a named halt state; see HaltReasons
	StatusSuspended Status = "suspended" // the runner is unloaded; only a resume moves it
	StatusCompleted Status = "completed" // terminal success
	StatusFailed    Status = "failed"    // terminal failure
)

// ReasonWorkflowHalt is the parked halt (SPEC-044 CDT-731 AC1): the run's own
// workflow ended in a decision-card halt, and the session that asked the
// question stays alive beside the halted state until the operator answers.
// The reason's retry budget lives in the run package and stays 0.
const ReasonWorkflowHalt = "workflow_halt"

// ReasonOperatorHalt is the operator's close (SPEC-045 M4). The stop verb is
// its only producer, and from the parked halt the close lands on the parked
// state (SPEC-044 CDT-731 AC7) — the fold's one halt-to-halt edge.
const ReasonOperatorHalt = "operator_halt"

// ReasonOperatorAsk is the parked halt of a session that asked its operator a
// question (SPEC-059 ### CDT-883 AC1): the `ask_user_question` call the host
// left open, waiting on its client. Like workflow_halt it parks the run with the
// session alive and the slot held; unlike it, the row's detail is the question
// and its options, no decision-card stands behind it, and its close is the
// operator's answer injected as that tool call's result on the same session. The
// reason's retry budget lives in the run package and stays 0.
const ReasonOperatorAsk = "operator_ask"

// ReasonJournalInconsistent is the startup recovery halt for a journal that
// cannot be replayed. It is budgetless and is never a takeover candidate.
const ReasonJournalInconsistent = "journal_inconsistent"

// HaltReasons is the closed set of named halt states (AC6). Each one carries a
// reason and a retry budget in State.Halt; the budgets live in the run package.
var HaltReasons = []string{
	"stalled",                 // the watchdog saw no heartbeat inside the stall limit
	"lease_lost",              // the owner's fencing token stopped matching
	"reconcile_failed",        // the reconciler could not repair the difference
	"budget_exhausted",        // the run budget ran out
	"operator_halt",           // a human stopped it
	"handshake_failed",        // the host never opened the session the client asked for (CDT-679)
	"premise_undelivered",     // the session never took the work premise it started with (CDT-671)
	ReasonWorkflowHalt,        // the workflow's own last decision-card said halt (CDT-690)
	ReasonOperatorAsk,         // the session asked its operator a question (SPEC-059 CDT-883)
	ReasonJournalInconsistent, // startup could not replay the journal (CDT-921)
}

func ValidHaltReason(s string) bool {
	for _, r := range HaltReasons {
		if r == s {
			return true
		}
	}
	return false
}

// Halt is one named halt state with its reason and retry budget (AC6).
type Halt struct {
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	Budget int    `json:"retry_budget"`
	// Remaining is how many resumes this halt authorises. 0 means the budget is
	// spent: the only way out is run_failed.
	Remaining int    `json:"retry_remaining"`
	TS        string `json:"ts"`
	Seq       int64  `json:"seq"`
	// Resumed marks the halt a run_resumed left (SPEC-044 CDT-731 AC3): the
	// mark is the budget window's boundary, so the reason's remaining count
	// reads the halts since the last resume and a halt–resume–halt cycle
	// never exhausts a window the operator's correction never opened.
	Resumed bool `json:"resumed,omitempty"`
	// HostRestart marks the dead-runner halt a chiefd boot landed when every
	// recorded runner PID was dead at once (SPEC-080 CDT-962 AC6). It does not
	// count as a prior lease_lost halt, so the reason's budget stays 1 for the
	// next boot.
	HostRestart bool `json:"host_restart,omitempty"`
	// OperatorCorrection is the internal budget marker for a resume that
	// spends no automatic-retry budget. It is not a served API field.
	OperatorCorrection bool `json:"-"`
}

// Failure is the terminal failure record.
type Failure struct {
	Reason string `json:"reason"`
	TS     string `json:"ts"`
	Seq    int64  `json:"seq"`
}

// Blocker kinds: what the runner can observe at the step boundary and
// `session/load` cannot restore (SPEC-054 AC4, D4). The set is closed.
const (
	BlockerSubagent = "subagent" // a subagent the session started, with no matching stop
	BlockerShell    = "shell"    // a background shell the session spawned
)

// ValidBlockerKind reports whether k is one of the two kinds the boundary
// report can name.
func ValidBlockerKind(k string) bool {
	return k == BlockerSubagent || k == BlockerShell
}

// Blocker is one session item the unload ends: SPEC-054 AC4 names every one of
// them, each by its own name, in the refusal and (under force) in the
// run_suspended row.
type Blocker struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Suspension is the parked state's record: the row that put the run there,
// whether the operator forced past a blocker refusal, and what the unload ended
// (SPEC-054 AC4). It carries no failure and spends no budget (D1).
type Suspension struct {
	TS     string    `json:"ts"`
	Seq    int64     `json:"seq"`
	Forced bool      `json:"forced,omitempty"`
	Detail string    `json:"detail,omitempty"`
	Lost   []Blocker `json:"lost,omitempty"`
}

// Repair is one reconciler repair, journaled (AC5: every repair is a row).
type Repair struct {
	Seq         int64  `json:"seq"`
	TS          string `json:"ts"`
	Target      string `json:"target,omitempty"`
	Observation string `json:"observation"`
	Action      string `json:"action"`
}

// RecordedEffect is one side effect and, when it is resolved, its outcome.
// OutcomeSeq 0 means the effect is pending: an intent row exists and no outcome
// row closes it, so a crash may have landed between the intent and the effect.
// The run package's reconciler resolves it (AC5); replay only marks it.
type RecordedEffect struct {
	Seq        int64           `json:"seq"`
	TS         string          `json:"ts"`
	Effect     string          `json:"effect"`
	Key        string          `json:"key"`
	Intent     json.RawMessage `json:"intent,omitempty"`
	Outcome    json.RawMessage `json:"outcome,omitempty"`
	OutcomeSeq int64           `json:"outcome_seq,omitempty"`
	OutcomeTS  string          `json:"outcome_ts,omitempty"`
	Card       *CardRef        `json:"card,omitempty"`
}

// Pending reports whether the effect has no outcome row.
func (e RecordedEffect) Pending() bool { return e.OutcomeSeq == 0 }

// ReplayAnomaly records one duplicate outcome without replacing the first.
type ReplayAnomaly struct {
	IntentSeq           int64 `json:"intent_seq"`
	KeptOutcomeSeq      int64 `json:"kept_outcome_seq"`
	DuplicateOutcomeSeq int64 `json:"duplicate_outcome_seq"`
}

// State is the projection of a run's event log. It is built only by Replay, so
// the same journal yields the same state (AC1). It carries no maps and no time
// values: every field is deterministic, comparable, and JSON-stable.
type State struct {
	RunID    string `json:"run_id"`
	Status   Status `json:"status"`
	Owner    string `json:"owner,omitempty"`
	Token    int64  `json:"token,omitempty"`
	Ticket   string `json:"ticket,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Model    string `json:"model,omitempty"`
	// Premise is the optional composed route command journaled on run_claimed.
	Premise string `json:"premise,omitempty"`

	// StallLimitS is the watchdog's stall limit in seconds, journaled at
	// run_started. It is a journaled number, never a tuned one (AC9: CDT-610 is
	// the precondition of any wall-clock tuning).
	StallLimitS int64 `json:"stall_limit_s,omitempty"`

	// WallclockCapS and IterationCapS are the operator's per-run budget caps
	// journaled at run_started (SPEC-046 M7): wall-clock seconds and an iteration
	// count. 0 means unset, so a caps-free run keeps the plugin's own budget.
	// chiefd relays them to that run's runner environment; the plugin never
	// writes them (SPEC-033 N12) and they carry no ceiling (N14).
	WallclockCapS int64  `json:"wallclock_cap_s,omitempty"`
	IterationCapS int64  `json:"iteration_cap_s,omitempty"`
	HeartbeatTS   string `json:"last_heartbeat_ts,omitempty"`
	Stint         int    `json:"stint"`

	// ProgressTS is the last session output time, journaled by the run's own
	// run_progress rows (SPEC-044 CDT-671 AC2): the time the runner's output
	// capture last saw the host's stream. Empty is a reading, not a gap — the
	// container runner and a capture-less start carry no output capture, so
	// they carry no progress time, and nothing here stands in for one.
	ProgressTS string `json:"last_progress_ts,omitempty"`

	// ProgressLimitS is the no-progress bound in seconds, journaled at
	// run_started (SPEC-044 CDT-671 AC3): the quiet window past which the
	// checks reading flags the session. 0 means the run carries no bound, so
	// nothing is flagged. It is a journaled number, never a tuned constant in
	// the reader, and it halts nothing — StallLimitS stays the watchdog's only
	// trigger.
	ProgressLimitS int64 `json:"progress_limit_s,omitempty"`

	// AttemptTS is the run's attempt boundary: the ts of the run_started row,
	// moved forward by every run_resumed row (SPEC-044 CDT-719 AC1). It is the
	// stamp the supervisor's halt-card leg scopes to — a plugin decision-card
	// written before it belongs to an earlier attempt and halts nothing. A run
	// that never started carries none.
	AttemptTS string `json:"attempt_ts,omitempty"`

	ClaimCount     int    `json:"claims"`
	LeaseTakeovers int    `json:"lease_takeovers"`
	EventCount     int64  `json:"events"`
	LastSeq        int64  `json:"last_seq"`
	LastTS         string `json:"last_ts,omitempty"`

	Terminal bool            `json:"terminal"`
	Halt     *Halt           `json:"halt,omitempty"`
	Failure  *Failure        `json:"failure,omitempty"`
	Suspend  *Suspension     `json:"suspension,omitempty"`
	Result   json.RawMessage `json:"result,omitempty"`

	Effects         []RecordedEffect `json:"effects,omitempty"`
	Repairs         []Repair         `json:"repairs,omitempty"`
	Halts           []Halt           `json:"halts,omitempty"`
	ReplayAnomalies []ReplayAnomaly  `json:"replay_anomalies,omitempty"`
	// ReplayFailed marks a raw recovery projection, not a successful Replay.
	// Read models use it to keep raw API rows without admitting the run to live
	// attempt or takeover folds.
	ReplayFailed bool `json:"-"`
}

// Name is the state name a status surface shows: "claimed", "running",
// "halted:<reason>", "completed", "failed", "new".
func (s *State) Name() string {
	if s == nil {
		return string(StatusNew)
	}
	if s.Status == StatusHalted && s.Halt != nil {
		return string(StatusHalted) + ":" + s.Halt.Reason
	}
	if s.Status == StatusNew {
		return "new"
	}
	return string(s.Status)
}

// IsTerminal reports whether the run is finished.
func (s *State) IsTerminal() bool { return s != nil && s.Terminal }

// IsParkedWorkflow reports whether the state is the parked halt whose session
// stays alive (SPEC-044 CDT-731 AC2). The fold tolerates the parked session's
// liveness and reading rows from this state alone; every other halt keeps the
// closed fold. The agent's verbs and the chief's stop read this one predicate.
func (s *State) IsParkedWorkflow() bool {
	return s != nil && s.Status == StatusHalted && s.Halt != nil &&
		s.Halt.Reason == ReasonWorkflowHalt
}

// IsParkedAsk reports whether the state is the parked halt of a session that
// asked its operator a question (SPEC-059 ### CDT-883 AC1). Its session stays
// alive beside the halt, so it shares every reading the workflow park tolerates;
// what sets it apart is the close — the operator's answer, not a card.
func (s *State) IsParkedAsk() bool {
	return s != nil && s.Status == StatusHalted && s.Halt != nil &&
		s.Halt.Reason == ReasonOperatorAsk
}

// IsParked reports the fold's parked states: the named halts whose session stays
// alive beside the halted state (SPEC-044 CDT-731 AC2, SPEC-059 ### CDT-883
// AC1). Liveness rows, reading rows, the slot hold, and the operator's close ride
// this predicate; the card-specific reads name their own park (IsParkedWorkflow,
// IsParkedAsk) because what closes each one differs.
func (s *State) IsParked() bool {
	return s.IsParkedWorkflow() || s.IsParkedAsk()
}

// IsSuspended reports the parked state SPEC-054 adds: the runner is unloaded,
// the slot is released, and only an operator resume moves the run (D6). Every
// liveness, watchdog, and takeover reading answers "nothing to read" from this
// predicate — the state carries no live session to judge.
func (s *State) IsSuspended() bool {
	return s != nil && s.Status == StatusSuspended
}

// isParkedReason reports the closed-set reasons that park a run: the named halts
// whose session stays alive and whose resume window re-opens at every
// run_resumed, because the operator's answer is the reason's only recovery path
// and it spends no retry budget (SPEC-044 CDT-731 AC3, SPEC-059 ### CDT-883 AC1).
func isParkedReason(reason string) bool {
	return reason == ReasonWorkflowHalt || reason == ReasonOperatorAsk
}

// HaltPriorCount is the halt count a reason's remaining retry budget derives
// from (AC6): every halt of the reason, except the parked halt's, whose
// window re-opens at every run_resumed (SPEC-044 CDT-731 AC3), and except a
// host-restart halt, which spends none of its lease_lost budget (SPEC-080
// CDT-962 AC6). The budget governs the automatic resume, never the operator's
// correction, so a halt–resume–halt cycle re-enters the same window and every
// landed halt row carries retry_remaining 0.
func (s *State) HaltPriorCount(reason string) int {
	n := 0
	for _, h := range s.Halts {
		if h.Reason != reason {
			continue
		}
		if h.OperatorCorrection || h.HostRestart || isParkedReason(reason) && h.Resumed {
			continue
		}
		n++
	}
	return n
}

// PendingEffects returns the side effects with no outcome row, in seq order
// (AC3 + AC5): the reconciler's work list.
func (s *State) PendingEffects() []RecordedEffect {
	if s == nil {
		return nil
	}
	var out []RecordedEffect
	for _, e := range s.Effects {
		if e.Pending() {
			out = append(out, e)
		}
	}
	return out
}

// EffectByKey returns the recorded effect for an idempotency key.
func (s *State) EffectByKey(key string) (RecordedEffect, bool) {
	if s == nil {
		return RecordedEffect{}, false
	}
	for _, e := range s.Effects {
		if e.Key == key {
			return e, true
		}
	}
	return RecordedEffect{}, false
}

// SinceHeartbeat is how long the run has gone without a heartbeat or a stint.
// It is the raw reading of the liveness stamp: an upper bound on the true quiet,
// widened by the stamp's own arrival window. A stall is judged with
// State.StallReading, which carries that bound (SPEC-044 CDT-830 AC1).
func (s *State) SinceHeartbeat(now time.Time) time.Duration {
	if s == nil {
		return 0
	}
	ts := s.HeartbeatTS
	if ts == "" {
		ts = s.LastTS
	}
	d, ok := elapsedSince(ts, now)
	if !ok {
		return 0
	}
	return d
}

// StampResolution is the arrival window one canonical stamp names. tsLayout
// carries no fractional field, so a row stamped at second X landed at a true
// time anywhere in [X, X+StampResolution): every elapsed reading built from a
// stamp is an upper bound on the true elapsed time, wider by at most this
// window. The bound is fixed by the journal format, never tuned
// (SPEC-044 CDT-830 AC1).
const StampResolution = time.Second

// elapsedSince measures from a canonical stamp. ok is false when the stamp does
// not parse, and a stamp ahead of now measures 0.
func elapsedSince(ts string, now time.Time) (d time.Duration, ok bool) {
	t, err := time.Parse(tsLayout, ts)
	if err != nil {
		return 0, false
	}
	d = now.UTC().Sub(t)
	if d < 0 {
		return 0, true
	}
	return d, true
}

// LivenessPastLimit is every stall reader's one verdict on a liveness stamp: the
// quiet the stamp measures at now, and whether that quiet passes limit by more
// than the stamp's own arrival window. A liveness row that landed inside the
// limit's window by true elapsed time never passes: the stamp's truncation
// cannot manufacture a stall. The bound costs a reader at most StampResolution
// of detection latency. ok is false when the stamp does not parse — the caller
// names what an unreadable stamp means for it (a run state reads not-stalled, a
// lease row reads expired).
func LivenessPastLimit(ts string, limit time.Duration, now time.Time) (quiet time.Duration, passed, ok bool) {
	quiet, ok = elapsedSince(ts, now)
	if !ok {
		return 0, false, false
	}
	return quiet, quiet > limit+StampResolution, true
}

// StallReading is the one stall reading for a replayed state (SPEC-044 CDT-830
// AC1): the journaled limit, the quiet the liveness stamp measures at now, and
// whether that quiet passes the limit by more than the stamp's arrival window. A
// run that is not running, or journals no limit, has no stall to read.
func (s *State) StallReading(now time.Time) (limit, quiet time.Duration, stalled bool) {
	if s == nil || s.Status != StatusRunning || s.StallLimitS <= 0 {
		return 0, 0, false
	}
	ts := s.HeartbeatTS
	if ts == "" {
		ts = s.LastTS
	}
	limit = time.Duration(s.StallLimitS) * time.Second
	quiet, stalled, _ = LivenessPastLimit(ts, limit, now)
	return limit, quiet, stalled
}

// SinceProgress is how long the run's session has gone with no output. A run
// that carries no progress time has no reading to judge, so the answer is 0
// (SPEC-044 CDT-671 AC2: never a guess). A stall is judged against
// State.StallLimitS; this is a separate signal and halts nothing.
func (s *State) SinceProgress(now time.Time) time.Duration {
	if s == nil || s.ProgressTS == "" {
		return 0
	}
	t, err := time.Parse(tsLayout, s.ProgressTS)
	if err != nil {
		return 0
	}
	d := now.UTC().Sub(t)
	if d < 0 {
		return 0
	}
	return d
}

// PremiseNoTurn is the run's no-turn premise reading (SPEC-044 ### CDT-884 AC9):
// the named cause an `agent.premise` outcome carries for a premise frame the
// session never took as a turn, and the witness bound in seconds that reading
// passed. A premise that began its turn, one that never reached the child, and one
// still open all answer ok=false — the reading names a missing turn-begin and
// nothing else. The reading is scoped to the run's newest `agent.premise` effect:
// the journal is append-only, so a no-turn row from an earlier attempt is history
// once a later premise row lands, and the newest row is the live reading. Effects
// are in journal order, so the scan runs backwards and the first premise row
// decides. The effect name is the node agent's own (agent.EffectPremise);
// journal is the imported side of that edge, so the literal is the shared name.
func (s *State) PremiseNoTurn() (cause string, waitS int64, ok bool) {
	if s == nil {
		return "", 0, false
	}
	for i := len(s.Effects) - 1; i >= 0; i-- {
		e := s.Effects[i]
		if e.Effect != "agent.premise" {
			continue
		}
		if e.Pending() || len(e.Outcome) == 0 {
			return "", 0, false
		}
		var o struct {
			NoTurnBegin bool   `json:"no_turn_begin"`
			Error       string `json:"error"`
			TurnBeginWS int64  `json:"turn_begin_wait_s"`
		}
		if json.Unmarshal(e.Outcome, &o) != nil || !o.NoTurnBegin {
			return "", 0, false
		}
		return o.Error, o.TurnBeginWS, true
	}
	return "", 0, false
}

// WithLiveness returns the state with its liveness stamps raised to live
// readings (SPEC-062 AC3): the in-memory last-output and last-heartbeat times a
// resident supervisor holds, refreshed on every poll and beat tick. A run whose
// rows are coalesced carries a journaled stamp that lags the reading by up to one
// coalescing window, and every reading here must fire at the instant it fired
// before coalescing — the live stamp is what keeps the instants.
//
// A stamp only ever moves forward: a live reading older than the journaled row
// is history, and an empty argument changes nothing. The receiver is untouched
// (a stored replay is shared), so the answer is a clone.
func (s *State) WithLiveness(heartbeatTS, progressTS string) *State {
	if s == nil {
		return nil
	}
	hb, pr := s.HeartbeatTS, s.ProgressTS
	if newerStamp(heartbeatTS, hb) {
		hb = heartbeatTS
	}
	if newerStamp(progressTS, pr) {
		pr = progressTS
	}
	if hb == s.HeartbeatTS && pr == s.ProgressTS {
		return s
	}
	out := s.clone()
	out.HeartbeatTS, out.ProgressTS = hb, pr
	return out
}

// newerStamp reports whether ts names a moment after cur. An unparseable stamp
// names no moment and is never newer; an empty cur is older than any readable
// stamp.
func newerStamp(ts, cur string) bool {
	if ts == "" {
		return false
	}
	next, err := ParseTS(ts)
	if err != nil {
		return false
	}
	if cur == "" {
		return true
	}
	prev, err := ParseTS(cur)
	if err != nil {
		return true
	}
	return next.After(prev)
}

// clone deep-copies the state so ReplayFrom never mutates a caller's snapshot.
func (s *State) clone() *State {
	if s == nil {
		return nil
	}
	out := *s
	if s.Halt != nil {
		h := *s.Halt
		out.Halt = &h
	}
	if s.Failure != nil {
		f := *s.Failure
		out.Failure = &f
	}
	if s.Suspend != nil {
		su := *s.Suspend
		su.Lost = cloneSlice(s.Suspend.Lost)
		out.Suspend = &su
	}
	out.Effects = cloneSlice(s.Effects)
	out.Repairs = cloneSlice(s.Repairs)
	out.Halts = cloneSlice(s.Halts)
	out.ReplayAnomalies = cloneSlice(s.ReplayAnomalies)
	if s.Result != nil {
		out.Result = append(json.RawMessage(nil), s.Result...)
	}
	for i := range out.Effects {
		out.Effects[i].Intent = append(json.RawMessage(nil), s.Effects[i].Intent...)
		out.Effects[i].Outcome = append(json.RawMessage(nil), s.Effects[i].Outcome...)
		if s.Effects[i].Card != nil {
			c := *s.Effects[i].Card
			out.Effects[i].Card = &c
		}
	}
	return &out
}

func cloneSlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	return append(make([]T, 0, len(in)), in...)
}
