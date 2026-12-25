package chief

// SPEC-054 ### CDT-912: every continue prompt names the run, the ticket, and the
// journaled premise, and the resume of a run halted premise_undelivered re-sends
// that premise as the loaded session's first turn instead of the prompt.
//
// The proofs read the spawn the verbs hand the node agent, so the prompt text and
// the premise are asserted on the verb's own contract, and the fake host's own
// history is pinned in control-plane/agent (cdt912_premise_resume_test.go).

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// cdt912Premise is the run's journaled premise command: the exact operator text
// the agent.premise row carries.
const cdt912Premise = "/orchestrate CDT-911 --tier=light: the premise the resume re-sends"

// seedPremisePair records one closed agent.premise pair for a running run: the
// intent carries the text, the outcome closes it with the payload the proof
// names. The rows ride the agent's own effect name (the chief package names no
// agent effect of its own), as the CDT-661 seeding helper does.
func seedPremisePair(t *testing.T, eng *journal.Engine, runID, text string, outcome map[string]any) {
	t.Helper()
	ctx := context.Background()
	raw, err := json.Marshal(map[string]any{"premise": text, "attempt": 1})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: "agent.premise", Intent: raw})
	if err != nil {
		t.Fatal(err)
	}
	ev.IdempotencyKey = "agent:premise:" + runID + "#1"
	seq, _, err := eng.AppendChecked(ctx, ev)
	if err != nil {
		t.Fatalf("append %s premise intent: %v", runID, err)
	}
	body, err := json.Marshal(outcome)
	if err != nil {
		t.Fatal(err)
	}
	out, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: "agent.premise", Intent: raw, Outcome: body, IntentSeq: seq})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := eng.AppendChecked(ctx, out); err != nil {
		t.Fatalf("append %s premise outcome: %v", runID, err)
	}
}

// seedPremiseUndeliveredPair closes the run's premise pair the way the
// turn-begin bound leaves it: delivered:false with the no-turn reading.
func seedPremiseUndeliveredPair(t *testing.T, eng *journal.Engine, runID, text string) {
	t.Helper()
	seedPremisePair(t, eng, runID, text, map[string]any{
		"delivered":         false,
		"no_turn_begin":     true,
		"turn_begin_wait_s": int64(120),
		"error":             "no model turn began within 2m0s of the premise frame write",
	})
}

// seedPremiseSessionWaitPair closes the run's premise pair the way the bounded
// session-id settle leaves it: a bare delivered:false with its cause and no
// no-turn marker (the agent's prompt.go settlePrompt).
func seedPremiseSessionWaitPair(t *testing.T, eng *journal.Engine, runID, text string) {
	t.Helper()
	seedPremisePair(t, eng, runID, text, map[string]any{
		"delivered": false,
		"attempt":   int64(1),
		"error":     "no captured session id within 30s: the host's first-turn frame names the session",
	})
}

// seedResumableStallPremise is seedResumableStallReason with a closed premise
// pair: a running run with a journaled session, a journaled premise, and a halt
// the resume verb answers. The premise rows land before the halt, because the
// journal refuses a side effect from a halt state.
func seedResumableStallPremise(t *testing.T, eng *journal.Engine, runID, command,
	sessionID, reason, premise string) {
	t.Helper()
	seedTakeoverRunning(t, eng, runID, takeoverOwner, command)
	seedPremiseUndeliveredPair(t, eng, runID, premise)
	seedSessionRow(t, eng, runID, sessionID, true)
	m := run.New(eng, runID)
	if err := m.Halt(context.Background(), takeoverOwner, 1, reason, "watchdog"); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}
}

// AC2 (SPEC-054 ### CDT-912): the resume of a run halted premise_undelivered
// re-sends the exact journaled premise as the loaded session's first turn and
// sends no continue prompt.
func TestThePremiseUndeliveredResumeCarriesThePremiseNotTheContinuePrompt(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedResumableStallPremise(t, eng, "CDT-911", "grok", "sess-9",
		run.ReasonPremiseUndelivered, cdt912Premise)

	if _, err := c.Resume(context.Background(), "CDT-911"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	call := callFor(t, ag, "CDT-911")
	if call.Request.Premise != cdt912Premise {
		t.Errorf("the resumed spawn carries premise %q, want the journaled text exactly: %q",
			call.Request.Premise, cdt912Premise)
	}
	if call.Request.Continue != "" {
		t.Errorf("the premise_undelivered resume carried a continue prompt %q; the session "+
			"that never took its premise is owed the premise, not the prompt (AC2)",
			call.Request.Continue)
	}
}

// AC2 with the other undelivered close: the pair the bounded session-id settle
// left bare `delivered: false` (no no-turn marker). The resume re-sends that
// premise too — an undelivered premise is owed to the session that never took it.
func TestThePremiseUndeliveredResumeReSendsThePremiseTheSessionWaitClosed(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const runID = "CDT-911-W"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedPremiseSessionWaitPair(t, eng, runID, cdt912Premise)
	seedSessionRow(t, eng, runID, "sess-9", true)
	m := run.New(eng, runID)
	if err := m.Halt(context.Background(), takeoverOwner, 1,
		run.ReasonPremiseUndelivered, "watchdog"); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}

	if _, err := c.Resume(context.Background(), runID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	call := callFor(t, ag, runID)
	if call.Request.Premise != cdt912Premise {
		t.Errorf("the resumed spawn carries premise %q, want the journaled text exactly: %q",
			call.Request.Premise, cdt912Premise)
	}
	if call.Request.Continue != "" {
		t.Errorf("the resume carried a continue prompt %q; a premise closed undelivered by "+
			"the session wait leaves the session owed the premise (AC2)",
			call.Request.Continue)
	}
}

// AC2's scope boundary: a run halted premise_undelivered whose journal records no
// premise falls back to the continue prompt — the prompt names the run and its
// ticket with no empty premise phrase.
func TestThePremiseUndeliveredResumeWithNoPremiseCarriesTheContinuePrompt(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedResumableStallReason(t, eng, "CDT-911-B", "grok", "sess-9",
		run.ReasonPremiseUndelivered)

	if _, err := c.Resume(context.Background(), "CDT-911-B"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	call := callFor(t, ag, "CDT-911-B")
	if call.Request.Premise != "" {
		t.Errorf("the resumed spawn carries premise %q, want none: the journal records none",
			call.Request.Premise)
	}
	if !strings.Contains(call.Request.Continue, "Chief unloaded and restarted your runner") {
		t.Errorf("the resume of a premise_undelivered run with no journaled premise carried %q, "+
			"want the continue prompt (the fallback)", call.Request.Continue)
	}
}

// AC3: a premise_undelivered run with no journaled session keeps refusing with
// ErrNoJournaledSession as shipped — the premise re-send opens no session.
func TestThePremiseUndeliveredResumeWithoutAJournaledSessionRefuses(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedTakeoverRunning(t, eng, "CDT-911-S", takeoverOwner, "grok")
	seedPremiseUndeliveredPair(t, eng, "CDT-911-S", cdt912Premise)
	m := run.New(eng, "CDT-911-S")
	if err := m.Halt(context.Background(), takeoverOwner, 1,
		run.ReasonPremiseUndelivered, "watchdog"); err != nil {
		t.Fatalf("halt: %v", err)
	}

	if _, err := c.Resume(context.Background(), "CDT-911-S"); !errors.Is(err, ErrNoJournaledSession) {
		t.Fatalf("resume with no journaled session: err = %v, want %v",
			err, ErrNoJournaledSession)
	}
	if n := len(ag.recorded()); n != 0 {
		t.Errorf("the refused resume spawned %d runs, want none", n)
	}
}

// AC1 (SPEC-054 ### CDT-912): the continue prompt opens by naming the run id, the
// ticket id, and the exact journaled premise command, and keeps the unload frame
// and the ended-items reading.
func TestTheContinuePromptNamesTheRunTheTicketAndThePremise(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedResumableStallPremise(t, eng, "CDT-911-P", "grok", "sess-9",
		run.ReasonStalled, cdt912Premise)

	if _, err := c.Resume(context.Background(), "CDT-911-P"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	prompt := callFor(t, ag, "CDT-911-P").Request.Continue
	want := "You are chiefd run CDT-911-P working ticket CDT-1 (`" + cdt912Premise + "`). "
	if !strings.HasPrefix(prompt, want) {
		t.Errorf("the continue prompt %q does not open with %q (AC1)", prompt, want)
	}
	// AC3's boundary: the premise names itself in the prompt only — the spawn of
	// a run halted for another reason carries no premise to re-send.
	if got := callFor(t, ag, "CDT-911-P").Request.Premise; got != "" {
		t.Errorf("the resume of a run halted %s carried premise %q, want none (AC3)",
			run.ReasonStalled, got)
	}
	for _, name := range []string{"Chief unloaded and restarted your runner",
		"session/load", "continue the ticket now"} {
		if !strings.Contains(prompt, name) {
			t.Errorf("the continue prompt %q dropped the AC8 reading %q", prompt, name)
		}
	}
}

// AC1's ticketless case: a run that claims no ticket names the run id and the
// premise and invents no ticket id.
func TestTheContinuePromptOfATicketlessRunInventsNoTicket(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedTicketlessResumableStall(t, eng, "free-run", "grok", "sess-9", cdt912Premise)

	if _, err := c.Resume(context.Background(), "free-run"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	prompt := callFor(t, ag, "free-run").Request.Continue
	want := "You are chiefd run free-run (`" + cdt912Premise + "`). "
	if !strings.HasPrefix(prompt, want) {
		t.Fatalf("the ticketless continue prompt %q does not open with %q (AC1)", prompt, want)
	}
	if strings.Contains(prompt, "working ticket") {
		t.Errorf("the ticketless continue prompt %q names a ticket the run does not have", prompt)
	}
}

// AC1's no-premise case: a run whose journal records no premise names the run id
// and the ticket with no empty premise phrase.
func TestTheContinuePromptOfARunWithNoPremiseNamesNoEmptyPremise(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	seedResumableStall(t, eng, "CDT-911-N", "grok", "sess-9")

	if _, err := c.Resume(context.Background(), "CDT-911-N"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	prompt := callFor(t, ag, "CDT-911-N").Request.Continue
	want := "You are chiefd run CDT-911-N working ticket CDT-1. "
	if !strings.HasPrefix(prompt, want) {
		t.Fatalf("the no-premise continue prompt %q does not open with %q (AC1)", prompt, want)
	}
	if strings.Contains(prompt, "(`") {
		t.Errorf("the no-premise continue prompt %q names an empty premise phrase", prompt)
	}
}

// AC1 on the parked path: the resume of a suspended run whose running stint
// journaled a premise names it in the prompt, beside the items that park ended.
func TestTheContinuePromptOfAParkedRunNamesTheJournaledPremise(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const runID = "CDT-911-PK"
	ctx := context.Background()
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedPremisePair(t, eng, runID, cdt912Premise, map[string]any{
		"delivered":     true,
		"attempt":       int64(1),
		"turn_begin_ts": journal.FormatTS(time.Now().UTC()),
	})
	seedSessionRow(t, eng, runID, "sess-9", true)
	m := run.New(eng, runID)
	if err := m.SuspendClose(ctx, takeoverOwner, 1, 0, "", nil,
		journal.SuspendPayload{Detail: "suspended by the operator",
			Lost: []journal.Blocker{{Kind: journal.BlockerSubagent, Name: "ic5-impl"}}}); err != nil {
		t.Fatalf("park %s: %v", runID, err)
	}

	if _, err := c.Resume(ctx, runID); err != nil {
		t.Fatalf("resume the parked run: %v", err)
	}
	call := callFor(t, ag, runID)
	want := "You are chiefd run " + runID + " working ticket " + takeoverTicket +
		" (`" + cdt912Premise + "`). "
	if !strings.HasPrefix(call.Request.Continue, want) {
		t.Errorf("the parked run's prompt %q does not open with %q (AC1)",
			call.Request.Continue, want)
	}
	if !strings.Contains(call.Request.Continue, "ic5-impl") {
		t.Errorf("the parked run's prompt %q dropped the ended-items list (AC8)",
			call.Request.Continue)
	}
	// AC3: the park's premise was delivered, so the prompt names it and the spawn
	// re-sends nothing.
	if call.Request.Premise != "" {
		t.Errorf("the parked run's resume carried premise %q, want none: its premise "+
			"was delivered (AC3)", call.Request.Premise)
	}
}

// seedTicketlessResumableStall is seedResumableStall for a run that claims no
// ticket: the claim, the start, the host command, the premise, and the session.
func seedTicketlessResumableStall(t *testing.T, eng *journal.Engine,
	runID, command, sessionID, premise string) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, takeoverOwner, "", takeoverWorkflow, takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.StartWithCaps(ctx, takeoverOwner, token, takeoverModel, 0, 0); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, command)
	seedPremiseUndeliveredPair(t, eng, runID, premise)
	seedSessionRow(t, eng, runID, sessionID, true)
	if err := m.Halt(ctx, takeoverOwner, token, run.ReasonStalled, "watchdog"); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}
}
