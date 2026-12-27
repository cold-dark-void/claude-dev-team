package chief

import (
	"context"
	"fmt"
	"strings"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// Suspend parks a running run (SPEC-054 AC1): the suspend intent lands, the
// fold writes run_suspended and releases the run's slot in one transaction, and
// the lease goes with the runner. The park is not a halt (D1): it names no
// failure, spends no retry budget, and appears on no halt card. Only an
// operator resume moves the run (AC2), and the takeover scan and the
// reconciler stay off it because it carries no lease owner (D6).
//
// The fold is the run machine's own (run.Machine.SuspendClose), the CDT-838
// shape: intent outcome, state row, and slot release under one write lock, so
// a suspended run never holds a slot (AC5) and no crash lands between the row
// and the release.
//
// The unload itself is the runner's: the intent is the handover the run's
// supervision loop reads at the step boundary — the same boundary a correction
// rides — and the runner ends there with its shim (SPEC-054 AC1,
// control-plane/agent).
//
// The refusals, in the order the checks fall, each with the state it names
// (AC1): ErrAlreadySuspended for a run already parked; journal.ErrTerminalState
// for a completed or failed run; ErrNotSuspendable for a claimed run (it
// records no runner to unload) and for a run in a named halt (a halt is a
// failure reading this deliberate park is not). The `paused` source state
// SPEC-054 pre-authorizes for CDT-833 does not exist in this build, so it
// answers the same named refusal until it lands.
//
// The boundary report answers before the fold (AC4): when the runner names
// subagents or background shells the unload ends, a suspend without force
// refuses with ErrSuspendBlocked, which lists every one of them by its own
// name, and writes no row. force=true parks the run and records the lost items
// in the run_suspended payload. A host with no such reading is the vacuous
// check D4 records in the capability matrix: Chief.SuspendReport is nil.
func (c *Chief) Suspend(ctx context.Context, runID string, force bool) (SuspendResult, error) {
	st, replayErr, err := c.actionStateForRecovery(ctx, runID)
	if err != nil {
		return SuspendResult{}, err
	}
	switch {
	case st.IsSuspended():
		return SuspendResult{}, fmt.Errorf(
			"%w: run %s is suspended; resume it", ErrAlreadySuspended, runID)
	case st.IsTerminal():
		return SuspendResult{}, fmt.Errorf(
			"%w: run %s is %s; suspend is valid from a running run",
			journal.ErrTerminalState, runID, st.Name())
	case st.Status != journal.StatusRunning:
		return SuspendResult{}, fmt.Errorf(
			"%w: run %s is %s; suspend is valid from a running run",
			ErrNotSuspendable, runID, st.Name())
	}

	lost, err := c.suspendBlockers(ctx, runID)
	if err != nil {
		return SuspendResult{}, err
	}
	if replayErr != nil {
		if len(lost) > 0 && !force {
			return SuspendResult{}, fmt.Errorf("%w: %s ends %s; suspend refuses them by name, "+
				"and force=true records them and parks the run",
				ErrSuspendBlocked, runID, blockerList(lost))
		}
		m := run.New(c.eng, runID)
		if c.Now != nil {
			m.Now = c.Now
		}
		m.Slots = c.Queue
		payload := journal.SuspendPayload{Forced: len(lost) > 0,
			Detail: "suspended by the operator during replay recovery", Lost: lost}
		if err := m.SuspendWithoutReplay(ctx, st.Owner, st.Token, payload); err != nil {
			return SuspendResult{}, err
		}
		return SuspendResult{RunID: runID, Suspended: true, Forced: payload.Forced, Lost: lost}, nil
	}
	if len(lost) > 0 && !force {
		return SuspendResult{}, fmt.Errorf("%w: %s ends %s; suspend refuses them by name, "+
			"and force=true records them and parks the run",
			ErrSuspendBlocked, runID, blockerList(lost))
	}

	m := run.New(c.eng, runID)
	if c.Now != nil {
		m.Now = c.Now
	}
	// The release the C5 ledger is owed rides the fold: the queue's own row is
	// the slot's record, and the release names the state that closed it
	// (SPEC-044 CDT-838 AC1, SPEC-054 AC5).
	m.Slots = c.Queue

	// One intent pair per park: a run that suspends, resumes, and suspends
	// again carries one numbered pair each, the steer count's rule.
	n := 0
	for _, e := range st.Effects {
		if e.Effect == agent.EffectSuspend {
			n++
		}
	}
	key := fmt.Sprintf("agent:suspend:%s#%d", runID, n+1)
	seq, _, err := m.Intent(ctx, st.Owner, st.Token, key, agent.EffectSuspend,
		map[string]any{"force": force})
	if err != nil {
		return SuspendResult{}, err
	}

	outcome := map[string]any{"suspended": true}
	if len(lost) > 0 {
		outcome["lost"] = lost
	}
	payload := journal.SuspendPayload{
		Forced: len(lost) > 0,
		Detail: "suspended by the operator",
		Lost:   lost,
	}
	if err := m.SuspendClose(ctx, st.Owner, st.Token, seq, agent.EffectSuspend,
		outcome, payload); err != nil {
		return SuspendResult{}, err
	}
	return SuspendResult{RunID: runID, Suspended: true, Forced: payload.Forced, Lost: lost}, nil
}

// SuspendResult is what one suspend did: the park, whether the operator forced
// past the boundary report, and every session item the unload ended (AC4).
type SuspendResult struct {
	RunID     string            `json:"run_id"`
	Suspended bool              `json:"suspended"`
	Forced    bool              `json:"forced,omitempty"`
	Lost      []journal.Blocker `json:"lost,omitempty"`
}

// suspendBlockers reads the AC4 boundary report. The nil seam is the vacuous
// check: a host whose boundary exposes no reading of subagents and background
// shells ends nothing the resume cannot restore (D4).
func (c *Chief) suspendBlockers(ctx context.Context, runID string) ([]journal.Blocker, error) {
	if c.SuspendReport == nil {
		return nil, nil
	}
	return c.SuspendReport(ctx, runID)
}

// blockerList words the AC4 refusal: every item by its kind and its own name.
func blockerList(lost []journal.Blocker) string {
	parts := make([]string, 0, len(lost))
	for _, b := range lost {
		parts = append(parts, fmt.Sprintf("%s %s", b.Kind, b.Name))
	}
	return strings.Join(parts, ", ")
}
