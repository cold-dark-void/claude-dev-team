package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// Machine drives one run. It holds no state: the journal is the state
// (journal.Replay), so a restarted process picks the run up at the same
// position (AC1, AC7).
type Machine struct {
	eng   *journal.Engine
	runID string

	// Now is the clock, injectable so a test can move past a stall limit
	// instead of sleeping. UTC is applied at use.
	Now func() time.Time
	// Getenv resolves the run-budget env layer. Defaults to os.Getenv.
	Getenv func(string) string
	// Slots is the run queue's slot ledger seam (SPEC-044 CDT-838 AC1). When
	// it is set, the halt, complete, and fail verbs close the run's held slot
	// inside their own transaction, ahead of the state row, so no lost
	// best-effort release can leave a held slot on a run whose state moved on.
	// nil means this machine drives no host-admitted run and writes no slot
	// row. control-plane/queue.Queue satisfies it; the node agent wires it from
	// the admission the run carries.
	Slots SlotReleaser
	// LiveStamps is the in-memory liveness overlay (SPEC-062 AC3): the run's
	// last-output and last-heartbeat times as its resident supervisor holds
	// them, refreshed on every poll and beat tick. The journal's rows for those
	// readings are coalesced, so a journaled stamp lags the reading by up to one
	// coalescing window; every reading this machine takes — the watchdog's stall
	// verdict above all — judges the live stamp so the instants do not move.
	// nil is the whole reading being the journal's: every caller that drives no
	// resident supervisor.
	LiveStamps func() (heartbeatTS, progressTS string)
}

// SlotReleaser is the seam of the queue's slot ledger inside the machine's own
// write transaction (SPEC-044 CDT-838 AC1). It closes the slot of one run from
// the ledger's own rows — the release contract is what the grant recorded, so
// a caller carries nothing to rebuild it. It runs inside the machine's BEGIN
// IMMEDIATE transaction, so the release and the state row commit together or
// not at all.
//
// released reports whether a held row was closed; false with a nil error means
// the ledger carries nothing to release for the run.
type SlotReleaser interface {
	ReleaseHeld(ctx context.Context, tx *journal.Tx, runID, cause string) (released bool, err error)
}

// New returns a machine for runID.
func New(eng *journal.Engine, runID string) *Machine {
	return &Machine{eng: eng, runID: runID, Now: time.Now, Getenv: os.Getenv}
}

// RunID is the run this machine drives.
func (m *Machine) RunID() string { return m.runID }

func (m *Machine) now() time.Time {
	if m.Now == nil {
		return time.Now().UTC()
	}
	return m.Now().UTC()
}

func (m *Machine) getenv() func(string) string {
	if m.Getenv == nil {
		return os.Getenv
	}
	return m.Getenv
}

// stallLimit resolves the watchdog limit for a model: env > map > tier (AC6).
func (m *Machine) stallLimit(model string) (time.Duration, string, error) {
	return ResolveStallLimit(model, m.getenv())
}

// State replays the run's journal.
//
// The replay is the engine's cached one (SPEC-062 AC4): a run whose rows have
// not moved since the last read answers from memory, so a supervisor's poll
// loop costs no decode per tick. The supervisor's in-memory liveness stamps
// overlay the answer (SPEC-062 AC3) — the coalesced rows are not the live
// reading.
func (m *Machine) State(ctx context.Context) (*journal.State, error) {
	st, err := m.eng.RunState(ctx, m.runID)
	if err != nil {
		return nil, err
	}
	return m.liveState(st), nil
}

// liveState raises the replayed state's liveness stamps to the supervisor's
// in-memory readings (SPEC-062 AC3). A machine with no seam, and a state the
// stamps cannot move forward, answer the state itself.
func (m *Machine) liveState(st *journal.State) *journal.State {
	if m.LiveStamps == nil || st == nil {
		return st
	}
	hb, progress := m.LiveStamps()
	return st.WithLiveness(hb, progress)
}

// event builds an event timestamped by the machine clock.
func (m *Machine) event(kind journal.Kind, payload any) (journal.Event, error) {
	ev, err := journal.NewEvent(m.runID, kind, payload)
	if err != nil {
		return journal.Event{}, err
	}
	ev.TS = journal.FormatTS(m.now())
	return ev, nil
}

// transition is one state change: the event that records it, and an optional
// write that lands with it inside the same transaction (lease release, lease
// heartbeat).
type transition struct {
	event journal.Event
	after func(ctx context.Context, tx *journal.Tx, seq int64) error
}

func then(ev journal.Event) transition { return transition{event: ev} }

// mutate is the transition primitive: one BEGIN IMMEDIATE transaction that
// checks the fencing token, replays the run, appends the transition event only
// if replay accepts it, and applies the after-write. Any error rolls the whole
// transaction back, so an invalid transition writes nothing (AC1) and a stale
// token writes nothing (AC4).
func (m *Machine) mutate(ctx context.Context, owner string, token int64,
	build func(ctx context.Context, tx *journal.Tx, st *journal.State) (transition, error)) (int64, bool, error) {
	var (
		seq     int64
		created bool
	)
	err := m.eng.Transact(ctx, func(tx *journal.Tx) error {
		st, err := m.replay(ctx, tx)
		if err != nil {
			return err
		}
		// A terminal run answers terminal, not "no lease": it released its
		// lease on the way out, and it accepts no further event (AC7).
		if st.IsTerminal() {
			return fmt.Errorf("%w: run %s is %s", journal.ErrTerminalState, m.runID, st.Name())
		}
		if _, err := verifyLease(ctx, tx, m.runID, owner, token); err != nil {
			return err
		}
		tr, err := build(ctx, tx, st)
		if err != nil {
			return err
		}
		seq, created, err = tx.AppendChecked(ctx, tr.event)
		if err != nil {
			return err
		}
		if tr.after == nil {
			return nil
		}
		return tr.after(ctx, tx, seq)
	})
	return seq, created, err
}

func (m *Machine) replay(ctx context.Context, tx *journal.Tx) (*journal.State, error) {
	events, err := tx.Events(ctx, m.runID)
	if err != nil {
		return nil, err
	}
	return journal.Replay(events)
}

// Claim takes the lease and journals it. It returns the fencing token the
// caller must present on every later call (AC4).
//
// A live lease owned by someone else is refused with journal.ErrLeaseHeld. An
// expired one is taken over at token+1, so every write the old owner attempts
// afterwards is refused as stale. Claiming a terminal run is refused.
func (m *Machine) Claim(ctx context.Context, owner, ticket, workflow, model string) (int64, error) {
	return m.ClaimWithPremise(ctx, owner, ticket, workflow, model, "")
}

// ClaimWithPremise is Claim with the optional composed route premise journaled
// on the run's original run_claimed payload (SPEC-067 ### CDT-918).
func (m *Machine) ClaimWithPremise(ctx context.Context, owner, ticket, workflow, model, premise string) (int64, error) {
	var token int64
	err := m.eng.Transact(ctx, func(tx *journal.Tx) error {
		st, err := m.replay(ctx, tx)
		if err != nil {
			return err
		}
		if st.IsTerminal() {
			return fmt.Errorf("%w: run %s is %s", journal.ErrTerminalState, m.runID, st.Name())
		}
		token, err = m.claimInTx(ctx, tx, st, journal.ClaimPayload{
			Owner: owner, Ticket: ticket, Workflow: workflow, Model: model, Premise: premise,
		}, model, true, func(ev journal.Event) error {
			_, _, err := tx.AppendChecked(ctx, ev)
			return err
		})
		return err
	})
	if err != nil {
		return 0, err
	}
	return token, nil
}

// claimInTx performs the lease and claim writes in the caller's transaction.
// appendEvent selects checked or idempotent recovery writes; takeoverReturns
// preserves ClaimWithPremise's return immediately after lease_acquire.
func (m *Machine) claimInTx(ctx context.Context, tx *journal.Tx, st *journal.State,
	claim journal.ClaimPayload, limitModel string, takeoverReturns bool,
	appendEvent func(journal.Event) error) (int64, error) {
	limit, _, err := m.stallLimit(limitModel)
	if err != nil {
		return 0, err
	}
	tok, how, err := acquireLease(ctx, tx, m.runID, claim.Owner, st, limit, m.now())
	if err != nil {
		return 0, err
	}
	claim.Token = tok
	if how == leaseTakeover {
		ev, err := m.event(journal.KindLeaseAcquire,
			journal.LeasePayload{Owner: claim.Owner, Token: tok, Reason: how})
		if err != nil {
			return 0, err
		}
		if err := appendEvent(ev); err != nil {
			return 0, err
		}
		if takeoverReturns {
			return tok, nil
		}
	} else if how != leaseNew && how != leaseSelf {
		return 0, fmt.Errorf("%w: unknown lease acquisition %q", journal.ErrInvalid, how)
	}
	if st.Status != journal.StatusNew {
		// Already claimed by this owner: a re-claim writes nothing.
		return tok, nil
	}
	ev, err := m.event(journal.KindRunClaimed, claim)
	if err != nil {
		return 0, err
	}
	if err := appendEvent(ev); err != nil {
		return 0, err
	}
	return tok, nil
}

// Start moves claimed → running and journals the stall limit the watchdog uses.
// The limit follows env > map > tier (AC6). CDT-610 gates any change to the
// numbers behind it: phase 1 tunes none of them (AC9).
func (m *Machine) Start(ctx context.Context, owner string, token int64, model string) error {
	return m.StartWithCaps(ctx, owner, token, model, 0, 0)
}

// StartWithCaps is Start with the operator's per-run budget caps journaled on
// the same run_started row (SPEC-046 M7): wall-clock seconds and an iteration
// count, 0 for a cap the operator left unset. They are the start's own
// parameters, like the stall limit, so they ride its payload — no new event
// kind. The record is what makes a re-spawn faithful: a retry and a startup
// takeover read the caps back from the replayed state and re-inject them, so
// a run that survives a crash keeps the budget its route asked for.
//
// A negative cap is a caller defect: the replay rule refuses the append inside
// the transaction, so the run stays claimed and writes nothing.
func (m *Machine) StartWithCaps(ctx context.Context, owner string, token int64, model string,
	wallclockCapS, iterationCapS int64) error {
	secs, _, err := StallLimitSeconds(model, m.getenv())
	if err != nil {
		return err
	}
	// The no-progress bound is the start's own knob, resolved the same way
	// (env over a default) and journaled on the same row, so a reading surface
	// flags from the journal and never from a constant it owns (SPEC-044
	// CDT-671 AC3).
	progressSecs, _, err := NoProgressSeconds(m.getenv())
	if err != nil {
		return err
	}
	_, _, err = m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, _ *journal.State) (transition, error) {
			ev, err := m.event(journal.KindRunStarted,
				journal.StartPayload{StallLimitS: secs, Model: model,
					WallclockCapS: wallclockCapS, IterationCapS: iterationCapS,
					ProgressLimitS: progressSecs})
			if err != nil {
				return transition{}, err
			}
			return then(ev), nil
		})
	return err
}

// Stint journals the start of the next stint. Progress counts as liveness: a
// stint refreshes the watchdog.
func (m *Machine) Stint(ctx context.Context, owner string, token int64, label string) error {
	_, _, err := m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, st *journal.State) (transition, error) {
			ev, err := m.event(journal.KindStintStarted,
				journal.StintPayload{Stint: st.Stint + 1, Label: label})
			if err != nil {
				return transition{}, err
			}
			return then(ev), nil
		})
	return err
}

// Heartbeat records that the owner is alive inside the stall limit (AC6). The
// lease write is a compare-and-set on (owner, token), so a run that was taken
// over answers journal.ErrStaleToken and writes nothing.
//
// This is the row-landing form: it journals the `heartbeat` row and beats the
// lease in one transaction. A supervisor that journals the row at a coalesced
// cadence (SPEC-062 AC3) beats the lease between the rows through Beat, so the
// lease keeps its per-tick liveness and the journal stops carrying one row per
// beat.
func (m *Machine) Heartbeat(ctx context.Context, owner string, token int64) error {
	_, _, err := m.mutate(ctx, owner, token,
		func(ctx context.Context, tx *journal.Tx, _ *journal.State) (transition, error) {
			ev, err := m.event(journal.KindHeartbeat,
				journal.HeartbeatPayload{Owner: owner, Token: token})
			if err != nil {
				return transition{}, err
			}
			return transition{
				event: ev,
				after: func(ctx context.Context, tx *journal.Tx, _ int64) error {
					return beatLease(ctx, tx, m.runID, owner, token, m.now())
				},
			}, nil
		})
	return err
}

// Beat refreshes the lease's liveness stamp and journals no row (SPEC-062 AC3).
// It is the lease half of Heartbeat: the same compare-and-set on (owner, token),
// the same ErrStaleToken / ErrNoLease refusals a supervisor acts on, and no
// replay of the run — a beat every poll tick costs one indexed write.
func (m *Machine) Beat(ctx context.Context, owner string, token int64) error {
	return m.eng.Transact(ctx, func(tx *journal.Tx) error {
		if _, err := verifyLease(ctx, tx, m.runID, owner, token); err != nil {
			return err
		}
		return beatLease(ctx, tx, m.runID, owner, token, m.now())
	})
}

// Progress journals the last session output time (SPEC-044 CDT-671 AC2) as its
// own run_progress row. It is a reading, not liveness: it never refreshes the
// heartbeat, so the watchdog keeps the stall limit as its only trigger for a
// silent session.
//
// lastOutputTS is the capture's reading in the canonical timestamp shape. The
// empty string — a runner with no output capture, the container runner — is
// refused: no row lands, so the journal never carries a guessed time and the
// caller treats the refusal as "nothing to record", not as a run failure.
func (m *Machine) Progress(ctx context.Context, owner string, token int64,
	lastOutputTS string) error {
	if _, err := journal.ParseTS(lastOutputTS); err != nil {
		return fmt.Errorf("%w: a progress row needs the capture's output time", journal.ErrInvalid)
	}
	_, _, err := m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, _ *journal.State) (transition, error) {
			ev, err := m.event(journal.KindRunProgress,
				journal.ProgressPayload{LastOutputTS: lastOutputTS})
			if err != nil {
				return transition{}, err
			}
			return then(ev), nil
		})
	return err
}

// Named halt states (AC6).
const (
	ReasonStalled             = "stalled"
	ReasonLeaseLost           = "lease_lost"
	ReasonReconcileFailed     = "reconcile_failed"
	ReasonBudgetExhausted     = "budget_exhausted"
	ReasonOperatorHalt        = "operator_halt"
	ReasonJournalInconsistent = "journal_inconsistent"
	// ReasonHandshakeFailed is the named halt of a host session that never
	// opened: the client sent its handshake (SPEC-044 CDT-679) and the host
	// refused, died, or stayed silent past the bounded wait. The takeover
	// does not re-spawn it — the halt names the transport, not the owner.
	ReasonHandshakeFailed = "handshake_failed"
	// ReasonPremiseUndelivered is the named halt of a start that carried a work
	// premise and whose session never took it: the bounded session wait
	// (agent.DefaultPremiseSessionWait) expired with no delivered
	// agent.premise row. The closed undelivered pair stays the record; what
	// ends is the ride-on (SPEC-044 CDT-671 AC1). The takeover does not select
	// it — a silent host re-spawns on the operator's resume, not on a scan.
	ReasonPremiseUndelivered = "premise_undelivered"
	// ReasonWorkflowHalt is the named halt of a session whose own workflow
	// ended in a halt: the last decision-card of the run's ticket ledger
	// carries decision "halt" with a blocking condition (SPEC-033 M6/M13, read
	// by control-plane/agent for CDT-690 AC3). It names the workflow's verdict,
	// not a transport fault, so the takeover never re-spawns it and its budget
	// is 0 — the ticket needs a decision, not another attempt.
	ReasonWorkflowHalt = "workflow_halt"
	// ReasonOperatorAsk is the named halt of a session that asked its operator a
	// question and is waiting on the answer: the Grok ACP transport's
	// `_x.ai/ask_user_question` request, decoded by the host adapter from the
	// pinned probe recording (SPEC-059 ### CDT-883). It parks the run with the
	// session alive and the slot held, its budget is 0 — the ticket needs the
	// operator's answer, not another attempt — and the answer closes it as a
	// steer on the same session.
	ReasonOperatorAsk = "operator_ask"
)

// haltStateName is the reading a halt transition lands: halted:<reason>.
func haltStateName(reason string) string {
	return string(journal.StatusHalted) + ":" + reason
}

// errNotStalled cancels a watchdog halt inside the transaction. It is not a
// failure: the run proved alive between the liveness read and the halt, so the
// watchdog writes nothing and spends no retry budget.
var errNotStalled = errors.New("run: stall limit not passed")

// ErrHaltOwnsTheClose reports a completion close that a named halt in the run's
// own replayed state owns (SPEC-044 CDT-830 AC2). It is a fold, not a failure:
// the halt row is the record, the close wrote nothing, and the supervision that
// made the close ends quietly on it. A refusal that names no halt — a stale
// token, a terminal state — is a different error and surfaces unchanged.
var ErrHaltOwnsTheClose = errors.New("run: a halt owns the close")

// Watchdog compares the run's liveness with its stall limit and journals the
// named halt state when the limit is passed (AC6). It returns true when it
// halted the run.
//
// The read outside the transaction is a filter, not the decision. stallGate
// re-checks liveness inside the same BEGIN IMMEDIATE as the halt event, so a
// heartbeat that lands in between cancels the stall and costs no retry budget.
func (m *Machine) Watchdog(ctx context.Context, owner string, token int64) (bool, error) {
	st, err := m.State(ctx)
	if err != nil {
		return false, err
	}
	limit, quiet, stalled := stallReading(st, m.now())
	if !stalled {
		return false, nil
	}
	detail := fmt.Sprintf("no heartbeat for %s, stall limit %s (last liveness %s)",
		quiet, limit, st.HeartbeatTS)
	_, _, err = m.halt(ctx, owner, token, ReasonStalled, detail, m.stallGate(), haltOptions{})
	switch {
	case errors.Is(err, errNotStalled):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

// stallReading is the watchdog's reading of a replayed state: the limit, how
// long the run has been quiet, and whether that quiet period passes the limit.
// It is journal.State.StallReading, the one vocabulary every stall reader uses:
// the bound is the heartbeat stamp's own arrival window, so a liveness row that
// landed inside the limit's window by true elapsed time never reads stalled
// (SPEC-044 CDT-830 AC1).
func stallReading(st *journal.State, now time.Time) (limit, quiet time.Duration, stalled bool) {
	return st.StallReading(now)
}

// stallGate is the halt gate the watchdog passes: the liveness re-check that
// runs inside the halt transaction, over the replayed state and over the lease
// row. Both must say the owner is gone, on the one reading and its stamp-window
// bound (SPEC-044 CDT-830 AC1).
func (m *Machine) stallGate() haltGate {
	return func(ctx context.Context, tx *journal.Tx, st *journal.State) error {
		if _, _, stalled := stallReading(m.liveState(st), m.now()); !stalled {
			return errNotStalled
		}
		l, err := readLease(ctx, tx, m.runID)
		if errors.Is(err, journal.ErrNoLease) {
			return errNotStalled
		}
		if err != nil {
			return err
		}
		if !l.Expired(m.now()) {
			return errNotStalled
		}
		return nil
	}
}

// haltGate is an optional gate a caller adds to the halt transaction. It runs
// after the fencing check and before the halt event is appended: a gate error
// rolls the transaction back, so the run keeps its retry budget.
type haltGate func(ctx context.Context, tx *journal.Tx, st *journal.State) error

type haltOptions struct {
	deferSlotRelease bool
	hostRestart      bool
}

// HaltOption is one call-scoped halt setting.
type HaltOption func(*haltOptions)

// WithDeferSlotRelease keeps a workflow halt's held slot until turn_ended.
func WithDeferSlotRelease() HaltOption {
	return func(options *haltOptions) { options.deferSlotRelease = true }
}

// WithHostRestart marks the halt as a host-restart halt (SPEC-080 CDT-962
// AC6): the boot pass found every recorded runner PID dead at once, so the
// halt spends none of the reason's retry budget.
func WithHostRestart() HaltOption {
	return func(options *haltOptions) { options.hostRestart = true }
}

// releaseSlot closes the run's held slot inside the caller's state transaction
// (SPEC-044 CDT-838 AC1). The queue's rows are side-effect rows, so the fold is
// legal while the replayed state is running, and on a parked halt whose close
// releases the slot it held (SPEC-044 CDT-731 AC7, SPEC-059 ### CDT-883 AC1: the
// ask park holds the same slot and frees it at its close). Any other state
// carries no slot to close — a claimed run never reached the gate, and a halt
// landing on a park that keeps its session alive keeps its hold too. cause names
// the state the transition lands on, and the queue journals it on the release
// row.
func (m *Machine) releaseSlot(ctx context.Context, tx *journal.Tx,
	st *journal.State, cause string, deferSlotRelease ...bool) error {
	if m.Slots == nil {
		return nil
	}
	if len(deferSlotRelease) > 0 && deferSlotRelease[0] && cause == haltStateName(ReasonWorkflowHalt) {
		return nil
	}
	if st.Status == journal.StatusNew || st.Status == journal.StatusClaimed {
		return nil
	}
	_, err := m.Slots.ReleaseHeld(ctx, tx, m.runID, cause)
	return err
}

// Halt moves the run to halted:<reason> and journals the reason with its retry
// budget (AC6). When that reason's budget is already spent it refuses and
// writes nothing: the caller fails the run instead.
func (m *Machine) Halt(ctx context.Context, owner string, token int64, reason, detail string,
	options ...HaltOption) error {
	var opts haltOptions
	for _, option := range options {
		if option != nil {
			option(&opts)
		}
	}
	_, _, err := m.halt(ctx, owner, token, reason, detail, nil, opts)
	return err
}

// halt is the Halt primitive. gate, when non-nil, runs inside the same
// transaction as the halt event.
func (m *Machine) halt(ctx context.Context, owner string, token int64, reason, detail string,
	gate haltGate, opts haltOptions) (int64, bool, error) {
	budget, err := RetryBudget(reason)
	if err != nil {
		return 0, false, err
	}
	_, _, err = m.mutate(ctx, owner, token,
		func(ctx context.Context, tx *journal.Tx, st *journal.State) (transition, error) {
			if gate != nil {
				if err := gate(ctx, tx, st); err != nil {
					return transition{}, err
				}
			}
			prior := st.HaltPriorCount(reason)
			remaining := 0
			if budget > 0 {
				remaining = budget - prior
				if remaining < 0 {
					return transition{}, fmt.Errorf("%w: %s budget %d is spent (halt %d)",
						journal.ErrBudgetExhausted, reason, budget, prior+1)
				}
			}
			// Every halt closes the held slot or open wait in its own transaction.
			if err := m.releaseSlot(ctx, tx, st, haltStateName(reason), opts.deferSlotRelease); err != nil {
				return transition{}, err
			}
			ev, err := m.event(journal.KindRunHalted, journal.HaltPayload{
				Reason: reason, Detail: detail, RetryBudget: budget, RetryRemaining: remaining,
				HostRestart: opts.hostRestart,
			})
			if err != nil {
				return transition{}, err
			}
			return then(ev), nil
		})
	return 0, false, err
}

// Resume leaves a named halt state and spends one retry of that reason (AC6).
func (m *Machine) Resume(ctx context.Context, owner string, token int64) error {
	_, _, err := m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, st *journal.State) (transition, error) {
			if st.Halt == nil {
				return transition{}, fmt.Errorf("%w: resume from %s", journal.ErrTransition, st.Name())
			}
			ev, err := m.event(journal.KindRunResumed, journal.ResumePayload{Reason: st.Halt.Reason})
			if err != nil {
				return transition{}, err
			}
			return then(ev), nil
		})
	return err
}

// ResumeCorrection leaves a named halt for an operator's correction without
// spending the halt's automatic-resume retry budget.
func (m *Machine) ResumeCorrection(ctx context.Context, owner string, token int64) error {
	_, _, err := m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, st *journal.State) (transition, error) {
			if st.Halt == nil {
				return transition{}, fmt.Errorf("%w: resume from %s", journal.ErrTransition, st.Name())
			}
			ev, err := m.event(journal.KindRunResumed, journal.ResumePayload{
				Reason: st.Halt.Reason, OperatorCorrection: true,
			})
			if err != nil {
				return transition{}, err
			}
			return then(ev), nil
		})
	return err
}

// ResumeSuspended leaves `suspended` (SPEC-054 AC2, D3): the same attempt
// continues, so the row carries the no-budget marker, spends no retry budget,
// and writes no run_claimed row. The attempt boundary moves to this row, so the
// time the run spent parked never counts against a cap.
func (m *Machine) ResumeSuspended(ctx context.Context, owner string, token int64) error {
	_, _, err := m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, st *journal.State) (transition, error) {
			if !st.IsSuspended() {
				return transition{}, fmt.Errorf("%w: resume from %s", journal.ErrTransition, st.Name())
			}
			ev, err := m.event(journal.KindRunResumed,
				journal.ResumePayload{NoBudget: true})
			if err != nil {
				return transition{}, err
			}
			return then(ev), nil
		})
	return err
}

// SuspendClose is the suspend fold (SPEC-054 AC1, D2): in one BEGIN IMMEDIATE
// transaction it closes the run's `agent.suspend` intent with its outcome,
// journals run_suspended, and releases the run's slot — the CDT-838 shape, so a
// suspended run can never hold a slot, and no crash lands between the row and
// the release. The lease goes with the runner: a parked run has no owner, which
// is what keeps the takeover scan and the reconciler off it (D6).
//
// intentSeq is the suspend intent the close closes; 0 means the caller carries
// no intent row and only the state row lands. effect names the intent's effect
// (the caller's own vocabulary — control-plane/agent's EffectSuspend) and must
// match the intent row. p is the row's record — the force flag and the items
// the unload ended (AC4).
func (m *Machine) SuspendClose(ctx context.Context, owner string, token int64,
	intentSeq int64, effect string, outcome any, p journal.SuspendPayload) error {
	raw, err := marshal(outcome)
	if err != nil {
		return err
	}
	return m.eng.Transact(ctx, func(tx *journal.Tx) error {
		st, err := m.replay(ctx, tx)
		if err != nil {
			return err
		}
		if st.IsTerminal() {
			return fmt.Errorf("%w: run %s is %s", journal.ErrTerminalState, m.runID, st.Name())
		}
		if _, err := verifyLease(ctx, tx, m.runID, owner, token); err != nil {
			return err
		}
		// The slot closes ahead of the state row, while the replayed state is
		// still running — the queue's rows are side-effect rows (SPEC-044
		// CDT-721-C4, CDT-838 AC1).
		if err := m.releaseSlot(ctx, tx, st, string(journal.StatusSuspended)); err != nil {
			return err
		}
		if intentSeq != 0 {
			ev, err := m.event(journal.KindSideEffect, journal.Effect{
				Effect: effect, Outcome: raw, IntentSeq: intentSeq})
			if err != nil {
				return err
			}
			if _, _, err := tx.AppendChecked(ctx, ev); err != nil {
				return err
			}
		}
		ev, err := m.event(journal.KindRunSuspended, p)
		if err != nil {
			return err
		}
		if _, _, err := tx.AppendChecked(ctx, ev); err != nil {
			return err
		}
		return releaseLease(ctx, tx, m.runID)
	})
}

// Intent records a side effect before performing it (AC3; the SPEC-040 AC11
// intent-then-outcome pattern). key is the idempotency key: a second call with
// the same key finds the recorded row and returns created=false, so a replay of
// a crashed run does not repeat a push, a PR, a ticket creation, or a release.
func (m *Machine) Intent(ctx context.Context, owner string, token int64,
	key, effect string, intent any) (int64, bool, error) {
	if key == "" {
		return 0, false, fmt.Errorf("%w: a side effect needs an idempotency key", journal.ErrInvalid)
	}
	raw, err := marshal(intent)
	if err != nil {
		return 0, false, err
	}
	return m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, _ *journal.State) (transition, error) {
			ev, err := m.event(journal.KindSideEffect,
				journal.Effect{Effect: effect, Intent: raw})
			if err != nil {
				return transition{}, err
			}
			ev.IdempotencyKey = key
			return then(ev), nil
		})
}

// Outcome closes a pending effect with what actually happened. An effect with no
// outcome row stays pending after replay, and the reconciler resolves it (AC5).
func (m *Machine) Outcome(ctx context.Context, owner string, token int64,
	intentSeq int64, effect string, outcome any) (int64, error) {
	raw, err := marshal(outcome)
	if err != nil {
		return 0, err
	}
	seq, _, err := m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, _ *journal.State) (transition, error) {
			ev, err := m.event(journal.KindSideEffect,
				journal.Effect{Effect: effect, Outcome: raw, IntentSeq: intentSeq})
			if err != nil {
				return transition{}, err
			}
			return then(ev), nil
		})
	return seq, err
}

// Repair journals one reconciler repair (AC5): the observation that started it
// and the action that closed it.
func (m *Machine) Repair(ctx context.Context, owner string, token int64,
	target, observation, action string) error {
	return m.repair(ctx, owner, token, target, observation, action, "")
}

// RepairKeyed journals one repair under a durable idempotency key.
func (m *Machine) RepairKeyed(ctx context.Context, owner string, token int64,
	target, observation, action, key string) error {
	if key == "" {
		return fmt.Errorf("%w: a repair needs an idempotency key", journal.ErrInvalid)
	}
	return m.repair(ctx, owner, token, target, observation, action, key)
}

func (m *Machine) repair(ctx context.Context, owner string, token int64,
	target, observation, action, key string) error {
	_, _, err := m.mutate(ctx, owner, token,
		func(_ context.Context, _ *journal.Tx, _ *journal.State) (transition, error) {
			ev, err := m.event(journal.KindRepair,
				journal.RepairPayload{Target: target, Observation: observation, Action: action})
			if err != nil {
				return transition{}, err
			}
			ev.IdempotencyKey = key
			return then(ev), nil
		})
	return err
}

// Complete moves running or suspended → completed, releases the lease, and carries a
// decision-card reference when the caller supplies one. A second Complete is
// refused: the run completes exactly once (AC7).
//
// A named halt in the state this transaction replays owns the close: the
// completion steps aside with ErrHaltOwnsTheClose and writes nothing, so a
// completion can never stand on a halt (SPEC-044 CDT-830 AC2). The refusals that
// name no halt — the terminal state, a fencing loss — are checked by mutate ahead
// of this builder and still surface, and Fail keeps CDT-675's fence untouched.
func (m *Machine) Complete(ctx context.Context, owner string, token int64,
	result any, card *journal.CardRef) error {
	raw, err := marshal(result)
	if err != nil {
		return err
	}
	_, _, err = m.mutate(ctx, owner, token,
		func(ctx context.Context, tx *journal.Tx, st *journal.State) (transition, error) {
			if st.Status == journal.StatusHalted {
				return transition{}, ErrHaltOwnsTheClose
			}
			// The slot closes with the completion (SPEC-044 CDT-838 AC1), in
			// the same fence as the state row.
			if err := m.releaseSlot(ctx, tx, st, string(journal.StatusCompleted)); err != nil {
				return transition{}, err
			}
			ev, err := m.event(journal.KindRunCompleted, journal.CompletePayload{Result: raw})
			if err != nil {
				return transition{}, err
			}
			ev.Card = card
			return transition{
				event: ev,
				// The lease is released in the same transaction, so a completed
				// run never leaves a live owner behind.
				after: func(ctx context.Context, tx *journal.Tx, _ int64) error {
					return releaseLease(ctx, tx, m.runID)
				},
			}, nil
		})
	return err
}

// Fail moves the run to failed and releases the lease. It is legal from
// claimed, running, suspended, and any halt state.
func (m *Machine) Fail(ctx context.Context, owner string, token int64, reason string) error {
	if reason == "" {
		return fmt.Errorf("%w: run_failed needs a reason", journal.ErrInvalid)
	}
	_, _, err := m.mutate(ctx, owner, token,
		func(ctx context.Context, tx *journal.Tx, st *journal.State) (transition, error) {
			// The slot closes with the failure (SPEC-044 CDT-838 AC1), ahead of
			// the state row in the same fence.
			if err := m.releaseSlot(ctx, tx, st, string(journal.StatusFailed)); err != nil {
				return transition{}, err
			}
			ev, err := m.event(journal.KindRunFailed, journal.FailPayload{Reason: reason})
			if err != nil {
				return transition{}, err
			}
			return transition{
				event: ev,
				after: func(ctx context.Context, tx *journal.Tx, _ int64) error {
					return releaseLease(ctx, tx, m.runID)
				},
			}, nil
		})
	return err
}

// RecoveryPlan is the read-only comparison the reconciler starts from (AC5;
// wave 2 owns the repair loop): where the journal says the run is, who owns it,
// and which side effects were recorded and never closed.
type RecoveryPlan struct {
	RunID          string                   `json:"run_id"`
	State          string                   `json:"state"`
	Owner          string                   `json:"owner,omitempty"`
	Token          int64                    `json:"token,omitempty"`
	LeaseLive      bool                     `json:"lease_live"`
	LeaseExpired   bool                     `json:"lease_expired"`
	Stalled        bool                     `json:"stalled"`
	PendingEffects []journal.RecordedEffect `json:"pending_effects,omitempty"`
	Actions        []string                 `json:"actions,omitempty"`
}

// RecoveryPlan compares the journal with the lease and the clock. It writes
// nothing, so it is safe to take on a live run.
func (m *Machine) RecoveryPlan(ctx context.Context) (RecoveryPlan, error) {
	st, err := m.State(ctx)
	if err != nil {
		return RecoveryPlan{}, err
	}
	plan := RecoveryPlan{
		RunID: m.runID,
		State: st.Name(),
		Owner: st.Owner,
		Token: st.Token,
	}
	lease, err := readLease(ctx, m.eng, m.runID)
	switch {
	case err == nil:
		plan.LeaseLive = true
		plan.LeaseExpired = lease.Expired(m.now())
		plan.Owner, plan.Token = lease.Owner, lease.Token
	case !errors.Is(err, journal.ErrNoLease):
		return RecoveryPlan{}, err
	}
	if st.Status == journal.StatusRunning && st.StallLimitS > 0 {
		_, _, plan.Stalled = stallReading(st, m.now())
	}
	plan.PendingEffects = st.PendingEffects()

	if !st.IsTerminal() {
		if plan.LeaseExpired {
			plan.Actions = append(plan.Actions, "take-over-lease")
		}
		for _, e := range plan.PendingEffects {
			plan.Actions = append(plan.Actions, "resolve-effect:"+e.Key)
		}
		if plan.Stalled {
			plan.Actions = append(plan.Actions, "halt:stalled")
		}
	}
	return plan, nil
}

// marshal renders a payload, with nil meaning an empty object.
func marshal(v any) (json.RawMessage, error) {
	if v == nil {
		return json.RawMessage(`{}`), nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", journal.ErrInvalid, err)
	}
	return raw, nil
}

// IntentWhenKeyed records a side effect only after a decision callback
// accepts it inside the write transaction (AC3; the SPEC-040 AC11
// intent-then-outcome pattern). It exists for a gate that must consult
// ledger state — its own run's replay and, through the transaction's Doer,
// the whole journal — before an intent commits: the control-plane queue
// reads the slot accounting with the ledger fold and appends the intent
// only when decide answers true.
//
// The contract:
//
//   - seq == 0 && created == false: no intent was recorded. The gate
//     refused (decide answered false before building a key), or the
//     caller's own state already accounts for the decision.
//   - seq != 0 && created == false: the intent was already recorded
//     (replay). The caller re-derives the same decision from the recorded
//     intent and the live state; an effect is never recorded twice.
//   - seq != 0 && created == true: the intent was recorded now.
//
// build runs after the fencing check, inside the same BEGIN IMMEDIATE
// transaction as the append. It reads the replayed state st and the
// transaction's Doer d (a cross-run ledger read lands inside the same
// write lock as the append), and returns the effect name, the idempotency
// key, and the payload of the intent it wants recorded — or ok=false to
// record nothing. Deriving the key inside the transaction is the point of
// the keyed form: an attempt number that comes from the ledger cannot race
// another writer the way a pre-read outside the transaction could, and
// naming the effect there lets one gate decide between two intents — the
// queue's grant either grants or waits, and the choice commits atomically
// with the decision. An error from build rolls
// the transaction back and writes nothing.
//
// after, when non-nil, runs after the append inside the same transaction —
// the pattern the machine's own transitions use for the lease release. It
// carries created: on a replay (created=false) the recorded rows already
// carry the follow-up writes, so the hook skips them. The queue's grant
// passes an after that closes the runner's open wait pair with its granted
// outcome, so the wait never dangles pending: the close and the grant
// commit together or not at all (AC6).
func (m *Machine) IntentWhenKeyed(ctx context.Context, owner string, token int64,
	build func(st *journal.State, d journal.Doer) (effect, key string, intent any, ok bool, err error),
	after func(ctx context.Context, tx *journal.Tx, seq int64, created bool) error) (int64, bool, error) {
	var (
		seq     int64
		created bool
	)
	err := m.eng.Transact(ctx, func(tx *journal.Tx) error {
		st, err := m.replay(ctx, tx)
		if err != nil {
			return err
		}
		if st.IsTerminal() {
			return fmt.Errorf("%w: run %s is %s", journal.ErrTerminalState, m.runID, st.Name())
		}
		if _, err := verifyLease(ctx, tx, m.runID, owner, token); err != nil {
			return err
		}
		effect, key, intent, ok, err := build(st, tx)
		if err != nil {
			return err
		}
		if !ok {
			seq, created = 0, false
			return nil
		}
		if key == "" {
			return fmt.Errorf("%w: a side effect needs an idempotency key", journal.ErrInvalid)
		}
		raw, err := marshal(intent)
		if err != nil {
			return err
		}
		ev, err := m.event(journal.KindSideEffect,
			journal.Effect{Effect: effect, Intent: raw})
		if err != nil {
			return err
		}
		ev.IdempotencyKey = key
		seq, created, err = tx.AppendChecked(ctx, ev)
		if err != nil {
			return err
		}
		if after == nil {
			return nil
		}
		return after(ctx, tx, seq, created)
	})
	return seq, created, err
}

// EffectRole names the caller that owns a control-plane side-effect record.
// The run machine itself journals no effect; the agents, the reconciler, and
// the queue set the prefix on their own keys.
const (
	// RoleAgent is the node agent (control-plane/agent). Its keys live in
	// control-plane/agent/agent.go.
	RoleAgent = "agent"
	// RoleQueue is the run queue (control-plane/queue, CDT-649). Its keys live
	// in control-plane/queue/queue.go.
	RoleQueue = "queue"
)
