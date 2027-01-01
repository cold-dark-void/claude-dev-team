package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// The park's runner leg, the boundary report, and the resume's continue prompt
// (SPEC-054 CDT-834). The park's rows are the chief verb's own —
// run.Machine.SuspendClose folds the intent outcome, run_suspended, and the slot
// release under one write lock — so what is left for the supervision loop is the
// process work: end the runner at the boundary it delivers a correction on, and
// write nothing.

// deliverSuspend ends the supervision of a parked run (SPEC-054 AC1). It reads
// the state on the same tick the steers are read — the step boundary a
// correction rides — and unloads the runner there.
//
// It writes no row: the fold that moved the run to suspended carries the
// park's whole record, and a park names no failure (D1), so no halt, no
// completion, and no outcome lands here. The fold released the lease, so a
// supervision that never reaches this tick exits through the heartbeat leg on
// the same reading.
//
// spawnSeq is this spawn's journal position: the park unloads the runner only
// when its row landed after it. A resume of a parked run is that park's own
// spawn, and the park row it replays sits below the position the resume records
// — unloading on the bare state would kill the resumed runner at its first tick.
func (a *Agent) deliverSuspend(ctx context.Context, m *run.Machine, runID string,
	proc Process, spawnSeq int64) (bool, error) {
	st, err := m.State(ctx)
	if err != nil {
		return false, err
	}
	if !st.IsSuspended() || !parkedAfter(st, spawnSeq) {
		return false, nil
	}
	a.unloadParkedRunner(runID, proc)
	return true, nil
}

// parkedAfter reports whether the run's park row landed after the journal
// position spawnSeq. A suspended state that names no park row is read as the
// older park: nothing this spawn did is answered by unloading, and the beat leg
// is the safety net for a state the loop never reads.
func parkedAfter(st *journal.State, spawnSeq int64) bool {
	return st.Suspend != nil && st.Suspend.Seq > spawnSeq
}

// suspendedLeaseLoss reports whether the run is suspended under this token.
// A nil spawnSeq skips the park-position fence for runner exits. A replay
// failure falls back to RawState; a non-nil raw projection is usable beside
// its replay error.
func suspendedLeaseLoss(m *run.Machine, token int64, spawnSeq *int64) bool {
	st, err := m.State(context.Background())
	if err != nil {
		st, _ = m.RawState(context.Background())
	}
	if st == nil || !st.IsSuspended() || st.Token != token {
		return false
	}
	return spawnSeq == nil || parkedAfter(st, *spawnSeq)
}

// unloadParkedRunner ends a parked run's runner and drops its live-process
// records. The stop goes through the runner's own route: a shim-supervised run
// ends with its shim, so the transient scope ends and the socket file goes with
// it (SPEC-044 CDT-829 AC5) — the clean exit SPEC-054 AC1 names. The tripwire
// releases the session's in-flight subagent rows on the host ledger, the same
// release a stop makes (SPEC-044 CDT-721 AC1).
func (a *Agent) unloadParkedRunner(runID string, proc Process) {
	a.stopQuiet(runID, proc, DefaultGrace)
	a.removeRunFilesOwned(runID, proc)
}

// SuspendBlockers is the boundary report SPEC-054 AC4 asks for: what one run's
// session carries that `session/load` cannot restore, each item with its own
// name. The runner's shim is the process beside the runner, so the report is
// read there.
//
// The answers that name nothing observed are D4's vacuous check: no pid record,
// no shim socket, a socket that answers nothing, and a shim whose host exposes
// no boundary reading all answer (nil, false, nil). The caller skips the check
// on that answer — it never refuses on a host that cannot see its own boundary,
// and the per-host limitation is the capability matrix's record. An observed
// answer with no items is a host that read its boundary and found it clean.
func (a *Agent) SuspendBlockers(runID string) ([]journal.Blocker, bool, error) {
	if err := validRunID(runID); err != nil {
		return nil, false, err
	}
	rec, err := readPIDFile(runID)
	if err != nil {
		return nil, false, err
	}
	if rec.ShimSocket == "" {
		return nil, false, nil
	}
	rep, err := shim.NewClient(rec.ShimSocket).Blockers()
	if err != nil {
		// A shim that is gone, or one that speaks no blockers verb, carries no
		// reading: the vacuous answer, never a refusal of the suspend.
		return nil, false, nil
	}
	return rep.Blockers, rep.Observed, nil
}

// continueDelivery is one spawn's continue-prompt contract as the supervision
// loop holds it (SPEC-054 AC8): what to deliver, how to render it, and the
// loop's own bookkeeping for the bounded session-id poll. The zero value is
// inactive: it settles on the first tick and writes nothing.
type continueDelivery struct {
	text  string
	frame PremiseFrame

	// since stamps the first render attempt; done settles the effect for the
	// rest of this supervision.
	since time.Time
	done  bool
}

// deliverContinue delivers the resume's continue prompt (SPEC-054 AC8): the one
// turn that names every subagent and background shell the unload ended, so a
// session loaded back from a restart is never left with nothing to answer.
//
// It rides the journal-first prompt pipeline (Agent.deliverPrompt) on the
// prompt frame: render, journal the intent, write the frame, close the outcome.
// The pair is keyed per spawn ("agent:continue:<run>#<attempt>"), so the parent
// gets exactly one prompt per loaded session: a pair that closed means the turn
// landed, and a pending intent is the crash between the row and the frame,
// which this spawn's supervision performs once from the text the row carries.
//
// settled=true means this supervision has nothing left to deliver. A frame the
// host cannot render yet retries on the next tick until the same bound the
// premise poll rides (Agent.premiseSessionWait), and the pair then closes
// undelivered with the named cause: an unrenderable prompt is a record, never a
// hang, and the resumed run is never halted for it.
func (a *Agent) deliverContinue(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, cd *continueDelivery, sessionID string) (bool, error) {
	p := &promptDelivery{
		effect:     EffectContinue,
		keyKind:    "continue",
		text:       cd.text,
		frame:      cd.frame,
		since:      &cd.since,
		noRenderer: "the resume carries no continue frame renderer",
		noSession: "no captured session id within %s: the host's " +
			"prompt frame names the session",
		pending: func(st *journal.State, key string) *journal.RecordedEffect {
			row := continuePair(st, key)
			if row != nil && row.Pending() {
				return row
			}
			return nil
		},
		closed: func(st *journal.State, key string) bool {
			row := continuePair(st, key)
			return row != nil && !row.Pending()
		},
		rowParts: func(row *journal.RecordedEffect, text string, attempt int) (string, int) {
			return continueRowText(row.Intent), attempt
		},
		payload: continuePayload,
		undelivered: func(runID string, seq int64, cause string, _ bool) {
			a.noteContinue(runID, seq, cause)
		},
	}
	return a.deliverPrompt(ctx, m, token, runID, proc, p, sessionID)
}

// noteContinue puts the undelivered prompt on the agent's diagnostics channel:
// a parent that never got its turn is the S41 shape, so the reason it did not
// arrive is never silent (SPEC-044 CDT-824 AC3's reading of a refused record).
func (a *Agent) noteContinue(runID string, seq int64, cause string) {
	w := a.Diagnostics
	if w == nil {
		w = os.Stderr
	}
	fmt.Fprintf(w, "agent: run %s continue prompt (intent seq %d) undelivered: %s\n",
		runID, seq, cause)
}

// continuePair returns the state's effect keyed key, nil when the run carries
// none. One key names one spawn's prompt, so at most one row pair exists for it.
func continuePair(st *journal.State, key string) *journal.RecordedEffect {
	for i := range st.Effects {
		if st.Effects[i].Key == key {
			return &st.Effects[i]
		}
	}
	return nil
}

// continuePayload is the row's record: the prompt text, the spawn that sends it,
// and the session the frame names when the capture held one.
func continuePayload(text string, attempt int, sessionID string) map[string]any {
	payload := map[string]any{"prompt": text, "attempt": attempt}
	if sessionID != "" {
		payload["session_id"] = sessionID
	}
	return payload
}

// continueRowText reads the prompt text out of a continue row's payload, so a
// re-adoption performs the crash window from the text the row itself carries.
func continueRowText(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var p struct {
		Prompt string `json:"prompt"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return ""
	}
	return p.Prompt
}
