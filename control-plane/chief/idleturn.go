package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The idle-turn finding (SPEC-044 ### CDT-859 AC2): a run the journal calls
// running whose host session ended a clean turn and has written nothing since.
// The supervisor's heartbeat keeps beating through it, so the watchdog's stalled
// reading and the no-progress reading — both of which read the journal's own
// stamps — stay silent. This scan reads the session itself, through the
// liveness seam, on the watch cadence.
//
// The finding acts on nothing: no nudge, no retry, no question, no halt reason,
// no state transition, and no retry budget (CDT-860 owns the action). The one
// thing it does is name the run — once per episode on the run's record, and on
// the checks reading beside stalled and no_progress.

// idleTurnTarget is the `repair` row's target for the finding. SPEC-044's closed
// event-kind set carries no idle kind, so the finding rides the repair row, the
// CDT-854 `card_provenance_violation` precedent (the plan's scope answer 1: no
// schema bump, no new kind).
const idleTurnTarget = "idle_turn"

// DefaultIdleTurnBound is the named default of AC2: ten minutes of quiet after
// a completed turn. It is the run's own no-progress bound (run.DefaultNoProgressLimit)
// — the same ten minutes the checks reading already calls a quiet session — so
// the two readings cannot name two different clocks for one run.
const DefaultIdleTurnBound = run.DefaultNoProgressLimit

// DefaultBrokenToolChainIdleTurnBound is zero: a structured broken turn is
// eligible on the first scan at or after its turn-end stamp. Tests may override
// the Chief seam to prove a boundary without changing the generic idle bound.
const DefaultBrokenToolChainIdleTurnBound time.Duration = 0

// IdleTurn is one idle-turn finding: the run, the turn-end stamp the episode is
// keyed on, the journal row that carries it, and the close the finished-workflow
// check landed, if one stood (SPEC-044 ### CDT-859 AC3). Finished is empty for a
// finding that finished nothing.
type IdleTurn struct {
	RunID                string `json:"run_id"`
	SessionID            string `json:"session_id,omitempty"`
	TurnEndTS            string `json:"turn_end_ts"`
	QuietS               int64  `json:"quiet_s"`
	Seq                  int64  `json:"seq"`
	Finished             string `json:"finished,omitempty"`
	Evidence             string `json:"evidence,omitempty"`
	FinishError          string `json:"finish_error,omitempty"`
	BrokenToolChain      bool   `json:"broken_tool_chain,omitempty"`
	BrokenToolShape      string `json:"broken_tool_shape,omitempty"`
	HealthyToolTurnEndTS string `json:"-"`
}

// idleTurnObservation is the finding inside the row's Observation field: the
// stamp the episode is keyed on travels in it, so the record names the turn the
// finding counted from with no session read.
type idleTurnObservation struct {
	RunID           string `json:"run_id"`
	SessionID       string `json:"session_id,omitempty"`
	TurnEndTS       string `json:"turn_end_ts"`
	LastEventKind   string `json:"last_event_kind,omitempty"`
	Source          string `json:"source,omitempty"`
	QuietS          int64  `json:"quiet_s"`
	BrokenToolShape string `json:"broken_tool_shape,omitempty"`
}

// idleTurnKey names one idle episode for the journal: the run and the turn-end
// stamp. The stamp is the episode's identity — a newer session event moves it,
// which is what ends the episode — so the same quiet turn writes one row across
// every watch tick, and a run that starts working and goes quiet again writes
// the next one (SPEC-044 ### CDT-859 AC2's idempotency rule).
func idleTurnKey(runID, turnEndTS string) string {
	return idleTurnTarget + ":" + runID + "#" + turnEndTS
}

// ScanIdleTurns is the watch's idle-turn pass (SPEC-044 ### CDT-859 AC2/AC4),
// one per tick beside the provenance pass. For every run the journal calls
// running, it reads the host session through the liveness seam and raises the
// finding when all of AC2's three answers hold: the newest session event is a
// turn end with the completed outcome, no helper agent is running, and the
// bound has passed since that turn-end stamp.
//
// Every AC4 exclusion is a skip, never a finding: a halted, suspended, parked,
// claimed, or terminal run (only `running` is read at all), a run whose queue
// slot is waiting, a session with a running helper, a session whose newest event
// is a turn start or a tool call, a turn that ended inside the bound, a host
// with no wired reader, and a session tree that cannot be read.
//
// A run the finding lands on is then asked whether its workflow is finished
// (AC3, finish.go): a shipped release or the run's own completion banner closes
// it through the node agent's close order. Nothing stands: the finding is all
// that lands.
//
// A pass that fails on one run is a smaller pass: the failure is the report
// line, the loop continues, and the watch keeps its cadence.
func (c *Chief) ScanIdleTurns(ctx context.Context) ([]IdleTurn, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	bound := c.idleTurnBound()
	now := c.now()
	waiting := c.slotWaitingRuns(ctx)
	out := make([]IdleTurn, 0, len(ids))
	served := map[string]IdleTurn{}
	var firstEr error
	for _, id := range ids {
		st := c.stateOf(ctx, id)
		if st == nil || st.Status != journal.StatusRunning {
			continue
		}
		if waiting[id] {
			continue
		}
		live, err := c.sessionLiveness().Liveness(ctx, st)
		if err != nil {
			if firstEr == nil {
				firstEr = err
			}
			continue
		}
		turnBound := bound
		if live.BrokenToolChain {
			turnBound = c.brokenToolChainIdleTurnBound()
		}
		if !live.idleTurnAt(now, turnBound) {
			continue
		}
		if live.BrokenToolChain && c.brokenChainEndState(ctx, st, live) {
			// An end state suppresses the broken-chain finding. Run the
			// finished-close leg as well: a shipped or banner workflow must not
			// be left open, while a non-finished end state answers no close.
			_, _, finErr := c.finishIdleRun(ctx, st, live)
			if finErr != "" {
				c.reportIdleCloses([]IdleTurn{{
					RunID: st.RunID, TurnEndTS: live.turnEndStamp(), FinishError: finErr,
				}})
			}
			continue
		}
		turnStamp := live.turnEndStamp()
		turn, err := journal.ParseTS(turnStamp)
		if err != nil {
			continue
		}
		found := IdleTurn{
			RunID: st.RunID, SessionID: live.SessionID, TurnEndTS: turnStamp,
			QuietS: int64(now.Sub(turn).Seconds()), BrokenToolChain: live.BrokenToolChain,
			BrokenToolShape: live.BrokenToolShape, HealthyToolTurnEndTS: live.HealthyToolTurnEndTS,
		}
		seq, err := c.journalIdleTurn(ctx, st, found, live)
		if err != nil {
			// A row the journal refuses is a finding the record cannot carry:
			// the serve still names it, and the next tick re-tries the write.
			if firstEr == nil {
				firstEr = err
			}
		}
		found.Seq = seq
		signal, evidence, finErr := c.finishIdleRun(ctx, st, live)
		found.Finished, found.Evidence, found.FinishError = signal, evidence, finErr
		served[st.RunID] = found
		out = append(out, found)
	}
	c.setIdleServed(served)
	return out, firstEr
}

// idleBoundValue applies one bound axis's override, default, and optional cap.
func idleBoundValue(override, fallback, cap time.Duration) time.Duration {
	if override > 0 {
		if cap > 0 && override > cap {
			return cap
		}
		return override
	}
	return fallback
}

// idleTurnBound is the scan's bound: the named default, overridable for tests
// through Chief.idleBound (SPEC-044 ### CDT-859 AC2's test seam). A non-positive
// override is no override.
func (c *Chief) idleTurnBound() time.Duration {
	return idleBoundValue(c.idleBound, DefaultIdleTurnBound, 0)
}

// brokenToolChainIdleTurnBound is the named zero-default broken-chain bound.
// A positive test override delays the finding; zero means the turn-end scan.
func (c *Chief) brokenToolChainIdleTurnBound() time.Duration {
	if c.brokenToolChainIdleBound > 0 {
		return c.brokenToolChainIdleBound
	}
	return DefaultBrokenToolChainIdleTurnBound
}

// brokenChainEndState is the broken-shape guard. Terminal and parked runs are
// already outside the scan; an open ladder question, a halt, a shipped reading,
// or a completion banner also proves that a tool-less turn is not a stall.
func (c *Chief) brokenChainEndState(ctx context.Context, st *journal.State, live Liveness) bool {
	if st == nil || st.Status != journal.StatusRunning || st.Halt != nil {
		return true
	}
	steps := recoveryStepsOf(st)
	if _, open := recoveryQuestionOf(steps, RunStatus{
		progressTS: st.ProgressTS, attemptTS: st.AttemptTS,
	}); open {
		_, cardTS := c.currentPhase(ctx, boardEntry{st: st})
		if _, open := recoveryQuestionOf(steps, RunStatus{
			progressTS: st.ProgressTS, attemptTS: st.AttemptTS, cardTS: cardTS,
		}); open {
			return true
		}
	}
	_, finished := c.finishedWorkflow(ctx, st, live)
	return finished
}

// sessionLiveness is the liveness seam: the reader the Chief was built with,
// the Grok session tree by default.
func (c *Chief) sessionLiveness() SessionLiveness {
	if c.Liveness != nil {
		return c.Liveness
	}
	return grokLiveness{c: c}
}

// slotWaitingRuns is the AC4 slot guard: the runs whose queue ledger row says
// waiting — a live runner a cap refused, so the run works on nothing. A slot
// ledger this read cannot read answers the empty set and no error: the guard is a
// skip list, and a reading that fails fails open toward the finding, so one queue
// read never aborts the pass and leaves the last pass's serve standing.
func (c *Chief) slotWaitingRuns(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	slots, err := c.Queue.Slots(ctx)
	if err != nil {
		return out
	}
	for _, s := range slots {
		if s.State == queue.SlotWaiting {
			out[s.RunID] = true
		}
	}
	return out
}

// journalIdleTurn writes the finding on an existing kind — the `repair` row
// whose target names it (SPEC-044 ### CDT-859 AC2). AppendChecked is the legality
// gate and the idempotency gate: the key above answers the same seq on every tick
// of one episode, and a run at terminal state is refused, which is the record's
// own rule for a run that is no longer running.
func (c *Chief) journalIdleTurn(ctx context.Context, st *journal.State, found IdleTurn,
	live Liveness) (int64, error) {
	payload, err := json.Marshal(journal.RepairPayload{
		Target: idleTurnTarget,
		Observation: string(jsonMust(idleTurnObservation{
			RunID: found.RunID, SessionID: found.SessionID, TurnEndTS: found.TurnEndTS,
			LastEventKind: live.LastEventKind, Source: live.EventsSource,
			QuietS: found.QuietS, BrokenToolShape: live.BrokenToolShape,
		})),
		Action: "the run is named idle_turn on the checks reading; nothing is nudged, " +
			"retried, or asked (SPEC-044 ### CDT-859 AC2 — CDT-860 owns the action)",
	})
	if err != nil {
		return 0, err
	}
	ev := journal.Event{
		TS:             journal.FormatTS(c.now()),
		RunID:          st.RunID,
		Kind:           journal.KindRepair,
		Payload:        payload,
		IdempotencyKey: idleTurnKey(st.RunID, found.TurnEndTS),
	}
	seq, _, err := c.eng.AppendChecked(ctx, ev)
	if err != nil {
		return 0, fmt.Errorf("chief: journal idle_turn on %s: %w", st.RunID, err)
	}
	return seq, nil
}

// reportIdleCloses names the findings whose finished close was refused — the one
// part of this fold an operator must see and the journal records nothing: the
// finding is silent by design (AC2), a close that keeps failing is not (AC3). One
// line per run, episode, and refusal, on the chief's operator writer: the watch
// ticks every five seconds and a standing refusal is one reading, not a stream.
func (c *Chief) reportIdleCloses(found []IdleTurn) {
	if c.Report == nil {
		return
	}
	for _, line := range c.newIdleCloseLines(found) {
		fmt.Fprint(c.Report, line)
	}
}

// newIdleCloseLines answers the lines of the refusals no pass has named yet and
// marks them named, all under the mutex. The writer is reached outside it: an
// operator writer the process blocks on never holds the lock the checks reading
// takes for its serve snapshot.
func (c *Chief) newIdleCloseLines(found []IdleTurn) []string {
	c.idleMu.Lock()
	defer c.idleMu.Unlock()
	if c.idleReported == nil {
		c.idleReported = map[string]bool{}
	}
	var out []string
	for _, f := range found {
		if f.FinishError == "" {
			continue
		}
		key := f.RunID + "#" + f.TurnEndTS + "#" + f.FinishError
		if c.idleReported[key] {
			continue
		}
		c.idleReported[key] = true
		out = append(out, fmt.Sprintf(
			"chiefd: idle_turn on %s: the finished close was refused: %s\n",
			f.RunID, f.FinishError))
	}
	return out
}

// setIdleServed swaps in the findings of the pass that just ran, so the checks
// reading serves a whole snapshot: an episode the current pass did not re-prove
// is gone, which is what clears idle_turn when the session starts working again
// (the provenance pass's serve pattern, SPEC-044 ### CDT-854 AC3 review 5).
func (c *Chief) setIdleServed(served map[string]IdleTurn) {
	c.idleMu.Lock()
	defer c.idleMu.Unlock()
	c.idleServed = served
}

// servedIdleTurn is the checks reading of one run: the last pass's finding for
// it, if that pass proved one.
func (c *Chief) servedIdleTurn(runID string) bool {
	c.idleMu.RLock()
	defer c.idleMu.RUnlock()
	_, ok := c.idleServed[runID]
	return ok
}
