package chief

import (
	"context"
	"fmt"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// stepSuperseded is a recovery record, not a new rung in a closed ladder.
const stepSuperseded = "superseded"

func liveAttemptState(st *journal.State) bool {
	if st == nil {
		return false
	}
	return st.Status == journal.StatusClaimed || st.Status == journal.StatusRunning ||
		st.Status == journal.StatusSuspended
}

// attemptStates reads the attempt family through the same read-model seam as
// the ladders. Warm scans therefore do not decode another copy of every run.
func (c *Chief) attemptStates(ctx context.Context) (map[string]*journal.State, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	return c.attemptStatesFrom(ctx, ids)
}

func (c *Chief) attemptStatesFrom(ctx context.Context, ids []string) (map[string]*journal.State, error) {
	states := make(map[string]*journal.State, len(ids))
	for _, id := range ids {
		if st := c.stateOf(ctx, id); st != nil {
			states[id] = st
		}
	}
	return states, nil
}

func higherAttempt(states map[string]*journal.State, st *journal.State) string {
	if st == nil || st.Ticket == "" {
		return ""
	}
	attempt, ok := attemptOf(st.Ticket, st.RunID)
	if !ok {
		return ""
	}
	best, bestAttempt := "", attempt
	for id, candidate := range states {
		if candidate == nil || id == st.RunID || candidate.Ticket != st.Ticket {
			continue
		}
		n, ok := attemptOf(st.Ticket, id)
		if !ok || n <= attempt {
			continue
		}
		if best == "" || n > bestAttempt || (n == bestAttempt && id < best) {
			best, bestAttempt = id, n
		}
	}
	return best
}

// supersededBy reports both terminal supersession and a strictly newer
// attempt. The returned id is the newest higher attempt when one exists.
func supersededBy(states map[string]*journal.State, st *journal.State) (string, bool) {
	if st == nil {
		return "", false
	}
	newer := higherAttempt(states, st)
	if st.IsTerminal() || newer != "" {
		return newer, true
	}
	return "", false
}

// liveSibling names the newest other live attempt of the ticket.
func liveSibling(states map[string]*journal.State, st *journal.State) string {
	if st == nil || st.Ticket == "" {
		return ""
	}
	_, attemptOK := attemptOf(st.Ticket, st.RunID)
	best, bestAttempt := "", 0
	for id, candidate := range states {
		if candidate == nil || id == st.RunID || candidate.Ticket != st.Ticket || !liveAttemptState(candidate) {
			continue
		}
		n, ok := attemptOf(st.Ticket, id)
		if !ok {
			continue
		}
		if best == "" || (attemptOK && n > bestAttempt) || (!attemptOK && id < best) ||
			(attemptOK && n == bestAttempt && id < best) {
			best, bestAttempt = id, n
		}
	}
	return best
}

func (c *Chief) nonterminalAttemptRun(ctx context.Context, ticket, prefer string) string {
	if prefer != "" {
		if st := c.stateOf(ctx, prefer); st != nil && !st.IsTerminal() && st.Ticket == ticket {
			return prefer
		}
	}
	ids, err := c.runIDs(ctx)
	if err != nil {
		return ""
	}
	for _, id := range ids {
		st := c.stateOf(ctx, id)
		if st != nil && st.Ticket == ticket && !st.IsTerminal() {
			return id
		}
	}
	return ""
}

// journalSupersededSkip records a skip without adding a rung to ladderSteps.
// Skipped rows are excluded from episode progress so a later healthy attempt
// can still take its shipped arm.
func (c *Chief) journalSupersededSkip(ctx context.Context, st *journal.State,
	ladder, episode, sibling string) error {
	if st == nil {
		return nil
	}
	if episode == "" {
		episode = "superseded:" + st.RunID
	}
	target := st.RunID
	if st.IsTerminal() {
		target = c.nonterminalAttemptRun(ctx, st.Ticket, sibling)
	}
	if target == "" {
		return nil
	}
	detail := "skipped; attempt " + sibling
	if sibling == "" {
		detail = "terminal run; no newer or live attempt"
	}
	obs := recoveryObservation{
		Ladder: ladder, Step: stepSuperseded, Episode: episode,
		Outcome: "skipped", Detail: detail,
	}
	key := recoveryKey(ladder, st.RunID, episode, stepSuperseded+":"+sibling)
	_, _, err := c.journalStepRow(ctx, target, recoveryTarget(ladder),
		"recovery skipped; attempt "+sibling, key, obs)
	return err
}

type liveAttemptObservation struct {
	Verb      string `json:"verb"`
	RunID     string `json:"run_id"`
	LiveRunID string `json:"live_run_id"`
}

// refuseLiveAttempt journals the reason on a non-terminal journal location.
// A failed terminal source cannot accept a repair row during replay.
func (c *Chief) refuseLiveAttempt(ctx context.Context, st *journal.State,
	verb, liveID string, sentinel error) error {
	err := fmt.Errorf("%w: run %s has live attempt %s for ticket %s", sentinel,
		st.RunID, liveID, st.Ticket)
	target := st.RunID
	if st.IsTerminal() {
		target = c.nonterminalAttemptRun(ctx, st.Ticket, liveID)
	}
	if target == "" {
		return err
	}
	obs := liveAttemptObservation{Verb: verb, RunID: st.RunID, LiveRunID: liveID}
	key := "cdt920:live-attempt:" + verb + ":" + st.RunID + ":" + liveID
	if _, _, jerr := c.journalStepRow(ctx, target, recoveryTarget(verb),
		"refused "+verb+"; live attempt "+liveID, key, obs); jerr != nil {
		return fmt.Errorf("%w (journal: %v)", err, jerr)
	}
	return err
}

func (c *Chief) liveAttemptSibling(ctx context.Context, st *journal.State) (string, error) {
	states, err := c.attemptStates(ctx)
	if err != nil {
		return "", err
	}
	return liveSibling(states, st), nil
}

func (c *Chief) skipSupersededOrLive(ctx context.Context, states map[string]*journal.State,
	st *journal.State, ladder, episode string) (bool, error) {
	newer, superseded := supersededBy(states, st)
	if newer == "" {
		newer = liveSibling(states, st)
	}
	if !superseded && newer == "" {
		return false, nil
	}
	return true, c.journalSupersededSkip(ctx, st, ladder, episode, newer)
}

func deploySuspendedSelection(states map[string]*journal.State, ids []string) (map[string]bool, map[string]string) {
	selected := map[string]bool{}
	skipped := map[string]string{}
	wanted := map[string]bool{}
	for _, id := range ids {
		if st := states[id]; st != nil && st.Ticket != "" {
			wanted[st.Ticket] = true
		}
	}
	for ticket := range wanted {
		var suspended []string
		live := ""
		liveAttempt := -1
		for id, st := range states {
			if st == nil || st.Ticket != ticket {
				continue
			}
			if st.IsSuspended() {
				suspended = append(suspended, id)
				continue
			}
			if st.Status != journal.StatusClaimed && st.Status != journal.StatusRunning {
				continue
			}
			n, ok := attemptOf(ticket, id)
			if !ok {
				n = 0
			}
			if live == "" || n > liveAttempt || (n == liveAttempt && id < live) {
				live, liveAttempt = id, n
			}
		}
		if len(suspended) == 0 {
			continue
		}
		if live != "" {
			for _, id := range suspended {
				skipped[id] = live
			}
			continue
		}
		winner := ""
		winnerAttempt := -1
		for _, id := range suspended {
			n, ok := attemptOf(ticket, id)
			if !ok {
				n = 0
			}
			if winner == "" || n > winnerAttempt || (n == winnerAttempt && id < winner) {
				winner, winnerAttempt = id, n
			}
		}
		selected[winner] = true
		for _, id := range suspended {
			if id != winner {
				skipped[id] = winner
			}
		}
	}
	return selected, skipped
}

func (c *Chief) refuseIfLiveSibling(ctx context.Context, st *journal.State, verb string) error {
	liveID, err := c.liveAttemptSibling(ctx, st)
	if err != nil {
		return err
	}
	if liveID == "" {
		return nil
	}
	return c.refuseLiveAttempt(ctx, st, verb, liveID, ErrLiveAttempt)
}
