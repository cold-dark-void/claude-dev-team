package run

import (
	"context"
	"errors"
	"fmt"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// RawState returns the recovery projection and the current lease, if any.
// replayErr is returned beside the state: callers can inspect the last valid
// state without mistaking it for a successful full replay.
func (m *Machine) RawState(ctx context.Context) (*journal.State, error) {
	events, err := m.eng.Events(ctx, m.runID)
	if err != nil {
		return nil, err
	}
	st, replayErr := journal.ReplayRaw(events)
	if st == nil {
		st = &journal.State{RunID: m.runID}
	}
	lease, err := m.ReadLease(ctx)
	if err == nil {
		st.Owner, st.Token = lease.Owner, lease.Token
	} else if !errors.Is(err, journal.ErrNoLease) {
		return st, err
	}
	return st, replayErr
}

// ReleaseWatchOwner is the recovery identity for a release episode with no claim.
const ReleaseWatchOwner = "release-watch"

// RawRecoveryOwner supplies the fallback owner for a new run's raw recovery write.
func RawRecoveryOwner(st *journal.State, owner, fallback string) string {
	if st.Status == journal.StatusNew && owner == "" {
		return fallback
	}
	return owner
}

// rawRecoveryState reads the last valid projection inside the write fence.
func (m *Machine) rawRecoveryState(ctx context.Context, tx *journal.Tx) (*journal.State, error) {
	events, err := tx.Events(ctx, m.runID)
	if err != nil {
		return nil, err
	}
	st, _ := journal.ReplayRaw(events)
	if st == nil {
		return nil, fmt.Errorf("%w: no raw state for %s", journal.ErrReplayInconsistent, m.runID)
	}
	return st, nil
}

// rawRecoveryLeaseAndSlot shares the lease check and slot close used by both
// raw recovery transitions; the state row remains the caller's responsibility.
func (m *Machine) rawRecoveryLeaseAndSlot(ctx context.Context, tx *journal.Tx,
	owner *string, token *int64, st *journal.State, cause string) error {
	if err := m.rawLease(ctx, tx, owner, token, st); err != nil {
		return err
	}
	return m.releaseSlotRaw(ctx, tx, st, cause)
}

// HaltWithoutReplay is the recovery halt write. It uses the raw projection
// only for idempotence and terminal/lease checks; neither the state row nor
// the slot close requires a successful full replay.
func (m *Machine) HaltWithoutReplay(ctx context.Context, owner string, token int64,
	reason, detail string, options ...HaltOption) error {
	var opts haltOptions
	for _, option := range options {
		if option != nil {
			option(&opts)
		}
	}
	budget, err := RetryBudget(reason)
	if err != nil {
		return err
	}
	return m.eng.Transact(ctx, func(tx *journal.Tx) error {
		st, err := m.rawRecoveryState(ctx, tx)
		if err != nil {
			return err
		}
		if st.IsTerminal() && reason != ReasonJournalInconsistent {
			return fmt.Errorf("%w: run %s is %s", journal.ErrTerminalState, m.runID, st.Name())
		}
		if st.Status == journal.StatusHalted && st.Halt != nil &&
			(st.Halt.Reason == reason ||
				(reason == ReasonJournalInconsistent && st.Halt.Reason == ReasonOperatorHalt)) {
			return nil
		}
		// A release episode has repair rows but no claim. Claim before the raw
		// halt so ReplayRaw can fold the operator close (CDT-920 AC6).
		if st.Status == journal.StatusNew && reason == ReasonOperatorHalt {
			if owner == "" {
				return fmt.Errorf("%w: owner is required", journal.ErrInvalid)
			}
			tok, err := m.claimInTx(ctx, tx, st, journal.ClaimPayload{
				Owner: owner, Ticket: st.Ticket, Workflow: st.Workflow, Model: st.Model,
			}, st.Model, false, func(ev journal.Event) error {
				key := fmt.Sprintf("recovery:claim:%s:%d", m.runID, st.LastSeq)
				if ev.Kind == journal.KindLeaseAcquire {
					key += ":lease"
				}
				ev.IdempotencyKey = key
				_, _, err := tx.AppendIdempotent(ctx, ev)
				return err
			})
			if err != nil {
				return err
			}
			token = tok
		}
		if err := m.rawRecoveryLeaseAndSlot(ctx, tx, &owner, &token, st, haltStateName(reason)); err != nil {
			return err
		}
		prior := st.HaltPriorCount(reason)
		remaining := 0
		if budget > 0 {
			remaining = budget - prior
		}
		ev, err := m.event(journal.KindRunHalted, journal.HaltPayload{
			Reason: reason, Detail: detail, RetryBudget: budget, RetryRemaining: remaining,
			HostRestart: opts.hostRestart,
		})
		if err != nil {
			return err
		}
		ev.IdempotencyKey = fmt.Sprintf("recovery:halt:%s:%s:%d", m.runID, reason, st.LastSeq)
		_, _, err = tx.AppendIdempotent(ctx, ev)
		return err
	})
}

// SuspendWithoutReplay is the recovery park write: one run_suspended row,
// its slot close, and lease release in one transaction, without AppendChecked.
func (m *Machine) SuspendWithoutReplay(ctx context.Context, owner string, token int64,
	p journal.SuspendPayload) error {
	return m.eng.Transact(ctx, func(tx *journal.Tx) error {
		st, err := m.rawRecoveryState(ctx, tx)
		if err != nil {
			return err
		}
		if st.IsTerminal() {
			return fmt.Errorf("%w: run %s is %s", journal.ErrTerminalState, m.runID, st.Name())
		}
		if st.IsSuspended() {
			return nil
		}
		if st.Status != journal.StatusRunning {
			return fmt.Errorf("%w: run_suspended from %s", journal.ErrTransition, st.Name())
		}
		if err := m.rawRecoveryLeaseAndSlot(ctx, tx, &owner, &token, st, string(journal.StatusSuspended)); err != nil {
			return err
		}
		ev, err := m.event(journal.KindRunSuspended, p)
		if err != nil {
			return err
		}
		ev.IdempotencyKey = fmt.Sprintf("recovery:suspend:%s:%d", m.runID, st.LastSeq)
		if _, _, err := tx.AppendIdempotent(ctx, ev); err != nil {
			return err
		}
		return releaseLease(ctx, tx, m.runID)
	})
}

// rawLease fills missing recovery credentials from the lease row and checks
// them when a row exists. A missing lease is allowed for startup recovery.
func (m *Machine) rawLease(ctx context.Context, tx *journal.Tx,
	owner *string, token *int64, st *journal.State) error {
	lease, err := readLease(ctx, tx, m.runID)
	if errors.Is(err, journal.ErrNoLease) {
		if *owner == "" {
			*owner = st.Owner
			*token = st.Token
		}
		return nil
	}
	if err != nil {
		return err
	}
	if *owner == "" {
		*owner, *token = lease.Owner, lease.Token
		return nil
	}
	_, err = verifyLease(ctx, tx, m.runID, *owner, *token)
	return err
}

type rawSlotReleaser interface {
	ReleaseHeldRaw(ctx context.Context, tx *journal.Tx, runID, cause string) (bool, error)
}

func (m *Machine) releaseSlotRaw(ctx context.Context, tx *journal.Tx,
	st *journal.State, cause string) error {
	if m.Slots == nil || st.Status == journal.StatusNew {
		return nil
	}
	if releaser, ok := m.Slots.(rawSlotReleaser); ok {
		_, err := releaser.ReleaseHeldRaw(ctx, tx, m.runID, cause)
		return err
	}
	return m.releaseSlot(ctx, tx, st, cause)
}
