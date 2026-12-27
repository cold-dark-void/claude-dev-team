package queue

import (
	"context"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// ReleaseHeldRaw is ReleaseHeld for a journal whose full replay fails. It
// writes the same release and wait-close rows with idempotent appends and no
// AppendChecked replay gate.
func (q *Queue) ReleaseHeldRaw(ctx context.Context, tx *journal.Tx, runID, cause string) (bool, error) {
	l, err := nodeLedger(ctx, tx)
	if err != nil {
		return false, err
	}
	return releaseHoldsRaw(ctx, tx, l, runID, cause)
}

// ReleaseSweptRaw is the no-replay backstop for a slot whose run cannot be
// replayed. It releases held and waiting rows in one transaction.
func (q *Queue) ReleaseSweptRaw(ctx context.Context, runID, cause string) (bool, error) {
	var released bool
	err := q.eng.Transact(ctx, func(tx *journal.Tx) error {
		l, err := nodeLedger(ctx, tx)
		if err != nil {
			return err
		}
		released, err = releaseHoldsRaw(ctx, tx, l, runID, cause)
		return err
	})
	return released, err
}

func releaseHoldsRaw(ctx context.Context, tx *journal.Tx, l map[string]*hold,
	runID, cause string) (bool, error) {
	return releaseHoldsMode(ctx, tx, l, runID, cause, true)
}

func appendOutcomeRaw(ctx context.Context, tx *journal.Tx, runID string,
	intentSeq int64, effect string, outcome any) error {
	return appendOutcomeMode(ctx, tx, runID, intentSeq, effect, outcome, true)
}
