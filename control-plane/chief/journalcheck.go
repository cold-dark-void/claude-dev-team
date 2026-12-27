package chief

import (
	"context"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/reconcile"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// ScanJournalConsistency is the first-watch recovery self-check. Clean runs
// use the board's replay; only a raw or missing model takes a journal read.
func (c *Chief) ScanJournalConsistency(ctx context.Context) ([]string, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	var halted []string
	for _, id := range ids {
		if id == reconcile.JournalRun {
			continue
		}
		model, ok := c.modelState(ctx, id)
		if ok && !model.ReplayFailed {
			if len(model.ReplayAnomalies) > 0 {
				if _, err := c.eng.RunState(ctx, id); err != nil {
					return halted, err
				}
			}
			continue
		}
		if ok && model.ReplayFailed && model.Halt != nil && model.Halt.Reason == run.ReasonJournalInconsistent {
			max, err := journal.RunMaxSeq(ctx, c.eng, id)
			if err != nil {
				return halted, err
			}
			if max == model.LastSeq {
				continue
			}
		}
		events, err := c.eng.Events(ctx, id)
		if err != nil {
			return halted, err
		}
		_, replayErr := journal.Replay(events)
		if replayErr == nil {
			continue
		}
		raw := model
		if !ok || !raw.ReplayFailed {
			raw, _ = journal.ReplayRaw(events)
		}
		if raw == nil {
			continue
		}
		m := run.New(c.eng, id)
		if c.Now != nil {
			m.Now = c.Now
		}
		m.Slots = c.Queue
		if lease, leaseErr := m.ReadLease(ctx); leaseErr == nil {
			raw.Owner, raw.Token = lease.Owner, lease.Token
		}
		if err := m.HaltWithoutReplay(ctx, raw.Owner, raw.Token,
			run.ReasonJournalInconsistent, replayErr.Error()); err != nil {
			return halted, err
		}
		halted = append(halted, id)
	}
	return halted, nil
}
