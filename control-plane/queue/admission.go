package queue

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

type waitingCandidate struct {
	seq     int64
	runID   string
	runner  string
	intent  waitIntent
	pending *journal.RecordedEffect
}

// AdmitWaiting performs one admission tick. It closes waits whose run cannot
// run, then grants at most one oldest eligible waiter while the write lock and
// the cap check are held. The boolean reports whether a grant landed.
func (q *Queue) AdmitWaiting(ctx context.Context) (bool, error) {
	granted := false
	err := q.eng.Transact(ctx, func(tx *journal.Tx) error {
		l, err := nodeLedger(ctx, tx)
		if err != nil {
			return err
		}
		var candidates []waitingCandidate
		for _, id := range sortedHolds(l) {
			h := l[id]
			if h == nil || h.state != SlotWaiting {
				continue
			}
			runID, runner, ok := strings.Cut(id, "\x00")
			if !ok {
				continue
			}
			for i := range h.waits {
				if !h.waits[i].Pending() {
					continue
				}
				var wi waitIntent
				if jsonUnmarshalForAdmission(h.waits[i].Intent, &wi) != nil || wi.Runner == "" {
					break
				}
				candidates = append(candidates, waitingCandidate{
					seq: h.waits[i].Seq, runID: runID, runner: runner,
					intent: wi, pending: &h.waits[i],
				})
				break
			}
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].seq < candidates[j].seq })
		for _, candidate := range candidates {
			events, err := tx.Events(ctx, candidate.runID)
			if err != nil {
				return err
			}
			st, replayErr := journal.Replay(events)
			if replayErr != nil {
				if err := appendOutcomeRaw(ctx, tx, candidate.runID, candidate.pending.Seq,
					EffectWait, waitOutcome{Runner: candidate.runner, Released: true}); err != nil {
					return err
				}
				continue
			}
			if st.Status != journal.StatusClaimed && st.Status != journal.StatusRunning {
				if err := appendOutcome(ctx, tx, candidate.runID, candidate.pending.Seq,
					EffectWait, waitOutcome{Runner: candidate.runner, Released: true}); err != nil {
					if !errors.Is(err, journal.ErrReplayInconsistent) {
						return err
					}
					if rawErr := appendOutcomeRaw(ctx, tx, candidate.runID, candidate.pending.Seq,
						EffectWait, waitOutcome{Runner: candidate.runner, Released: true}); rawErr != nil {
						return rawErr
					}
				}
				continue
			}
			if granted {
				continue
			}
			req := Request{RunID: candidate.runID, Runner: candidate.runner,
				Model: candidate.intent.Model, Host: candidate.intent.Host}
			if err := req.validate(); err != nil {
				continue
			}
			caps, err := q.resolveCaps(req)
			if err != nil {
				return err
			}
			if !capsAdmit(l, req, caps) {
				continue
			}
			id := candidate.runID + "\x00" + candidate.runner
			releases := countIntents(l, id, EffectRelease)
			raw, err := jsonMarshal(makeGrantIntent(candidate.runner, req.Model,
				candidate.intent.GrantKey, req.Host, caps))
			if err != nil {
				return err
			}
			ev, err := journal.NewEvent(candidate.runID, journal.KindSideEffect,
				journal.Effect{Effect: EffectGrant, Intent: raw})
			if err != nil {
				return err
			}
			ev.IdempotencyKey = GrantKey(candidate.runID, candidate.runner, releases)
			seq, created, err := tx.AppendChecked(ctx, ev)
			if err != nil {
				if !errors.Is(err, journal.ErrReplayInconsistent) {
					return err
				}
				seq, created, err = tx.AppendIdempotent(ctx, ev)
				if err != nil {
					return err
				}
			}
			if err := appendGrantOutcomes(ctx, tx, candidate.runID, seq, created,
				candidate.runner, candidate.pending); err != nil {
				return err
			}
			granted = true
		}
		return nil
	})
	return granted, err
}

func jsonUnmarshalForAdmission(raw []byte, into any) error {
	return json.Unmarshal(raw, into)
}
