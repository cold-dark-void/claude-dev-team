package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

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
		// The ordering reads journaled progress, not the live liveness overlay.
		// A replay failure is not a live attempt and is omitted here.
		if st, err := c.runState(ctx, id); err == nil && st != nil {
			states[id] = st
		}
	}
	return states, nil
}

// attemptRunStatus adapts a replayed attempt to the board's live-work view.
// The optional shipped reading is the serve-time signal, not a journal field.
func attemptRunStatus(st *journal.State, shipped ...bool) RunStatus {
	if st == nil {
		return RunStatus{}
	}
	rs := RunStatus{RunID: st.RunID, Ticket: st.Ticket, status: st.Status, newestTS: st.LastTS}
	if len(shipped) > 0 {
		rs.shippedNow = shipped[0]
	}
	if st.Halt != nil {
		rs.Halt = &HaltReport{Reason: st.Halt.Reason}
	}
	return rs
}

func attemptCarrier(st *journal.State, now time.Time, shipped ...bool) bool {
	return carrierAttempt(attemptRunStatus(st, shipped...), now)
}

func attemptRunStatuses(states map[string]*journal.State, ticket string, shipped map[string]bool) []RunStatus {
	out := make([]RunStatus, 0, len(states))
	for id, st := range states {
		if st == nil || st.Ticket != ticket {
			continue
		}
		if _, ok := attemptOf(ticket, id); !ok {
			continue
		}
		out = append(out, attemptRunStatus(st, shipped[id]))
	}
	return out
}

// attemptShipReadings supplies the same serve-time shipped signal the board
// cache uses, so a shipped operator halt is a carrier in the ladder as well.
// A nil source reads every ticket; otherwise only source's ticket is read.
func (c *Chief) attemptShipReadings(ctx context.Context, states map[string]*journal.State, source *journal.State) map[string]bool {
	shipped := map[string]bool{}
	for id, st := range states {
		if st == nil || st.Status != journal.StatusHalted ||
			(source != nil && st.Ticket != source.Ticket) {
			continue
		}
		if c.shippedAttemptReading(ctx, st) {
			shipped[id] = true
		}
	}
	return shipped
}

// supersededByAt applies the board's family winner to a replayed attempt. The
// source wins when it outranks the family winner; terminal history still asks
// for a skip, while a live source does not.
func supersededByAt(states map[string]*journal.State, st *journal.State, now time.Time,
	shipped ...map[string]bool) (string, bool) {
	if st == nil || st.Ticket == "" {
		return "", false
	}
	var readings map[string]bool
	if len(shipped) > 0 {
		readings = shipped[0]
	}
	if _, ok := attemptOf(st.Ticket, st.RunID); !ok {
		if attemptCarrier(st, now, readings[st.RunID]) {
			return "", false
		}
		return "", st.IsTerminal()
	}
	runs := attemptRunStatuses(states, st.Ticket, readings)
	found := false
	for _, rs := range runs {
		if rs.RunID == st.RunID {
			found = true
			break
		}
	}
	if !found {
		runs = append(runs, attemptRunStatus(st, readings[st.RunID]))
	}
	winner := liveWorkFamilyWinner(runs, now)
	if winner < 0 {
		return "", false
	}
	if runs[winner].RunID == st.RunID {
		if attemptCarrier(st, now, readings[st.RunID]) {
			return "", false
		}
		return "", st.IsTerminal()
	}
	return runs[winner].RunID, true
}

// sessionBearing reports whether an agent.session row carries a non-empty id.
func sessionBearing(st *journal.State) bool {
	if st == nil {
		return false
	}
	for _, effect := range st.Effects {
		if effect.Effect != "agent.session" {
			continue
		}
		for _, raw := range [][]byte{effect.Intent, effect.Outcome} {
			var p struct {
				SessionID      string `json:"session_id"`
				SessionIDCamel string `json:"sessionId"`
			}
			if json.Unmarshal(raw, &p) == nil && (p.SessionID != "" || p.SessionIDCamel != "") {
				return true
			}
		}
	}
	return false
}

// liveAttemptNewer implements the CDT-921 ordering: session, progress, last
// event, attempt number, then the deterministic run-id tie break.
func liveAttemptNewer(candidate, best *journal.State, candidateID, bestID, ticket string) bool {
	if best == nil {
		return true
	}
	candidateSession, bestSession := sessionBearing(candidate), sessionBearing(best)
	if candidateSession != bestSession {
		return candidateSession
	}
	if candidate.ProgressTS != best.ProgressTS {
		return candidate.ProgressTS > best.ProgressTS
	}
	if candidate.LastTS != best.LastTS {
		return candidate.LastTS > best.LastTS
	}
	candidateAttempt, _ := attemptOf(ticket, candidateID)
	bestAttempt, _ := attemptOf(ticket, bestID)
	if candidateAttempt != bestAttempt {
		return candidateAttempt > bestAttempt
	}
	return candidateID < bestID
}

// liveSibling names the preferred other live attempt of the ticket. A
// session-bearing source is never displaced by a sessionless sibling.
func liveSibling(states map[string]*journal.State, st *journal.State) string {
	if st == nil || st.Ticket == "" {
		return ""
	}
	best := ""
	var bestState *journal.State
	for id, candidate := range states {
		if candidate == nil || id == st.RunID || candidate.Ticket != st.Ticket || !liveAttemptState(candidate) {
			continue
		}
		if _, ok := attemptOf(st.Ticket, id); !ok {
			continue
		}
		// Session presence is the first ordering key for every source state.
		if sessionBearing(st) && !sessionBearing(candidate) {
			continue
		}
		if liveAttemptNewer(candidate, bestState, id, best, st.Ticket) {
			best, bestState = id, candidate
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

// journalAttemptRefusal writes a refusal on a non-terminal journal location.
// A failed terminal source cannot accept a repair row during replay.
func (c *Chief) journalAttemptRefusal(ctx context.Context, st *journal.State,
	prefer, verb, key, action string, obs any, refusal error) error {
	target := st.RunID
	if st.IsTerminal() {
		target = c.nonterminalAttemptRun(ctx, st.Ticket, prefer)
	}
	if target == "" {
		return refusal
	}
	if _, _, jerr := c.journalStepRow(ctx, target, recoveryTarget(verb), action, key, obs); jerr != nil {
		return fmt.Errorf("%w (journal: %v)", refusal, jerr)
	}
	return refusal
}

// refuseLiveAttempt journals the reason on a non-terminal journal location.
// A failed terminal source cannot accept a repair row during replay.
func (c *Chief) refuseLiveAttempt(ctx context.Context, st *journal.State,
	verb, liveID string, sentinel error) error {
	err := fmt.Errorf("%w: run %s has live attempt %s for ticket %s", sentinel,
		st.RunID, liveID, st.Ticket)
	obs := liveAttemptObservation{Verb: verb, RunID: st.RunID, LiveRunID: liveID}
	key := "cdt920:live-attempt:" + verb + ":" + st.RunID + ":" + liveID
	return c.journalAttemptRefusal(ctx, st, liveID, verb, key,
		"refused "+verb+"; live attempt "+liveID, obs, err)
}

type supersededAttemptObservation struct {
	Verb       string `json:"verb"`
	RunID      string `json:"run_id"`
	NewerRunID string `json:"newer_run_id"`
}

// refuseSupersededAttempt journals the named recovery refusal once. The
// live-sibling check has already run; when it refused, this row is never
// reached and the shipped ErrLiveAttempt response stands.
func (c *Chief) refuseSupersededAttempt(ctx context.Context, st *journal.State,
	verb, newer string) error {
	err := fmt.Errorf("%w: run %s is superseded by attempt %s for ticket %s", ErrSupersededAttempt,
		st.RunID, newer, st.Ticket)
	obs := supersededAttemptObservation{Verb: verb, RunID: st.RunID, NewerRunID: newer}
	key := "cdt965:superseded:" + verb + ":" + st.RunID + ":" + newer
	return c.journalAttemptRefusal(ctx, st, newer, verb, key,
		"refused "+verb+"; superseded by attempt "+newer, obs, err)
}

func (c *Chief) refuseIfSuperseded(ctx context.Context, st *journal.State, verb string) error {
	states, err := c.attemptStates(ctx)
	if err != nil {
		return err
	}
	newer, superseded := supersededByAt(states, st, c.now(), c.attemptShipReadings(ctx, states, st))
	if !superseded {
		return nil
	}
	// CDT-921's session-bearing live sibling is a shipped exception: when
	// the live-sibling fold deliberately ignored that sibling, Resume keeps
	// its positive arm instead of adding a second refusal.
	if newer != "" && liveAttemptState(states[newer]) && liveSibling(states, st) == "" {
		return nil
	}
	if newer == "" {
		// A terminal run with no carrying sibling keeps its shipped
		// ErrNotResumable response; only a named newer attempt gets the new
		// superseded refusal.
		return nil
	}
	return c.refuseSupersededAttempt(ctx, st, verb, newer)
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
	newer, superseded := supersededByAt(states, st, c.now(), c.attemptShipReadings(ctx, states, st))
	if newer == "" && st != nil {
		// Valid attempt families already have the board winner above. Keep the
		// live-sibling guard only for legacy IDs outside that grammar.
		if _, ok := attemptOf(st.Ticket, st.RunID); !ok {
			newer = liveSibling(states, st)
		}
	}
	if !superseded && newer == "" {
		return false, nil
	}
	return true, c.journalSupersededSkip(ctx, st, ladder, episode, newer)
}

func deploySuspendedSelection(states map[string]*journal.State, ids []string) (map[string]bool, map[string]string) {
	return deploySuspendedSelectionAt(states, ids, time.Now().UTC(), nil)
}

// deploySuspendedSelectionAt applies the board family fold before choosing a
// suspended attempt. The wrapper keeps the existing pure selection seam for
// callers that do not have a chief clock; resumeDeployRuns uses the injected
// clock and shipped readings through this form.
func deploySuspendedSelectionAt(states map[string]*journal.State, ids []string,
	now time.Time, shipped map[string]bool) (map[string]bool, map[string]string) {
	selected := map[string]bool{}
	skipped := map[string]string{}
	wanted := map[string]bool{}
	for _, id := range ids {
		if st := states[id]; st != nil && st.Ticket != "" {
			wanted[st.Ticket] = true
		}
	}
	superseded := map[string]bool{}
	for id, st := range states {
		if st == nil || !wanted[st.Ticket] || !st.IsSuspended() {
			continue
		}
		newer, ok := supersededByAt(states, st, now, shipped)
		if ok && newer != "" && liveAttemptState(states[newer]) &&
			liveAttemptNewer(st, states[newer], id, newer, st.Ticket) {
			// Keep CDT-921's session/progress ordering for live siblings;
			// the shared fold still names terminal superseders.
			continue
		}
		if ok {
			superseded[id] = true
			skipped[id] = newer
		}
	}
	best := func(candidates []string, ticket string) string {
		winner := ""
		var winnerState *journal.State
		for _, id := range candidates {
			st := states[id]
			if liveAttemptNewer(st, winnerState, id, winner, ticket) {
				winner, winnerState = id, st
			}
		}
		return winner
	}
	for ticket := range wanted {
		var candidates []string
		for id, st := range states {
			if st == nil || st.Ticket != ticket || superseded[id] {
				continue
			}
			if st.IsSuspended() || st.Status == journal.StatusClaimed || st.Status == journal.StatusRunning {
				candidates = append(candidates, id)
			}
		}
		winner := best(candidates, ticket)
		if winner == "" {
			continue
		}
		if !states[winner].IsSuspended() {
			for id, st := range states {
				if st != nil && st.Ticket == ticket && st.IsSuspended() {
					if _, ok := skipped[id]; !ok {
						skipped[id] = winner
					}
				}
			}
			continue
		}
		selected[winner] = true
		for id, st := range states {
			if id != winner && st != nil && st.Ticket == ticket && st.IsSuspended() {
				if _, ok := skipped[id]; !ok {
					skipped[id] = winner
				}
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
