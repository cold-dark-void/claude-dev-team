package chief

import (
	"context"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-860 AC1 and AC8: the recovery-ladder core. The fixtures are
// journal-only — the rows the run machine writes on a pinned clock in a temp
// record root, the chief's readings served through the shipped handler — and the
// clock is injected, so the 10-minute nudge gap, the 60 s probe, and the 30-minute
// outage bound are pinned without sleeping. Nothing here touches a live chiefd,
// a real journal, or a model server.

// cdt860Base is the pinned day every CDT-860 fixture stamps its rows on.
var cdt860Base = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// cdt860Fixture is one running run on its own ticket, on a clock the machine,
// the chief, and the test share.
type cdt860Fixture struct {
	t     *testing.T
	eng   *journal.Engine
	c     *Chief
	m     *run.Machine
	ctx   context.Context
	owner string
	token int64
	at    time.Time
}

// cdt860Run seeds one running run with a wide watchdog bound, so no quiet reading
// stands in the way of the reading a test is pinning.
func cdt860Run(t *testing.T, runID string) *cdt860Fixture {
	t.Helper()
	eng := newEngine(t)
	t.Setenv("DEVTEAM_STALL_LIMIT", strconv.Itoa(3600))
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	f := &cdt860Fixture{t: t, eng: eng, c: c, ctx: context.Background(),
		owner: "chief-cdt860", at: cdt860Base}
	m := run.New(eng, runID)
	m.Now = f.clock()
	c.Now = f.clock()
	token, err := m.Claim(f.ctx, f.owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(f.ctx, f.owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	f.token, f.m = token, m
	return f
}

func (f *cdt860Fixture) clock() func() time.Time { return func() time.Time { return f.at } }
func (f *cdt860Fixture) move(d time.Duration)    { f.at = f.at.Add(d) }

// state is the run's replayed journal state.
func (f *cdt860Fixture) state() *journal.State {
	f.t.Helper()
	st, err := f.eng.RunState(f.ctx, f.m.RunID())
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

// progress journals one run_progress row 30 s on — durable progress, the reading
// that clears a ladder question.
func (f *cdt860Fixture) progress() {
	f.t.Helper()
	f.move(30 * time.Second)
	if err := f.m.Progress(f.ctx, f.owner, f.token, journal.FormatTS(f.at)); err != nil {
		f.t.Fatal(err)
	}
}

// heartbeat journals one liveness row — the row that never clears a question.
func (f *cdt860Fixture) heartbeat() {
	f.t.Helper()
	f.move(30 * time.Second)
	if err := f.m.Heartbeat(f.ctx, f.owner, f.token); err != nil {
		f.t.Fatal(err)
	}
}

// repairRows folds the run's repair rows, oldest first.
func (f *cdt860Fixture) repairRows() []journal.Repair {
	f.t.Helper()
	return f.state().Repairs
}

// recoveryRows folds the run's ladder step rows out of the record.
func (f *cdt860Fixture) recoveryRows() []RecoveryStep {
	f.t.Helper()
	return recoveryStepsOf(f.state())
}

// step journals one ladder step through the engine's whole leg.
func (f *cdt860Fixture) step(req RecoveryStepRequest, act func() (string, string)) (
	int64, bool, string) {
	f.t.Helper()
	seq, landed, reason, err := f.c.advanceRecoveryStep(f.ctx, f.state(), req, act)
	if err != nil {
		f.t.Fatal(err)
	}
	return seq, landed, reason
}

// AC1: the ladder set is closed, every ladder is a finite ordered list that ends
// at its operator question, and every ladder names its ceiling, its question, and
// its step count in one voice.
func TestRecoveryLaddersAreClosedAndFinite(t *testing.T) {
	want := []string{LadderIdleTurn, LadderLeaseLost, LadderHandshakeFailed,
		LadderModelOutage, LadderTurnError, LadderPremiseUndelivered}
	if len(ladderSteps) != len(want) {
		t.Fatalf("the ladder set carries %d ladders, want the closed set of %d: %v",
			len(ladderSteps), len(want), ladderSteps)
	}
	for _, ladder := range want {
		steps, ok := ladderSteps[ladder]
		if !ok {
			t.Fatalf("the closed ladder set names no %s ladder", ladder)
		}
		if len(steps) < 2 {
			t.Errorf("the %s ladder has %d steps: a ladder is nudge/retry then ask",
				ladder, len(steps))
		}
		if steps[len(steps)-1] != stepQuestion {
			t.Errorf("the %s ladder ends at %q, want its operator question",
				ladder, steps[len(steps)-1])
		}
		if ceil := ladderCeilings[ladder]; ceil != len(steps) {
			t.Errorf("the %s ladder's named ceiling is %d, want its %d steps",
				ladder, ceil, len(steps))
		}
		if RecoveryQuestionText(ladder) == "" {
			t.Errorf("the %s ladder names no operator question", ladder)
		}
		for _, s := range steps {
			if s == "" {
				t.Errorf("the %s ladder carries an empty step name", ladder)
			}
		}
	}
	// The named time bounds the ticket fixes, and the seams that override them.
	if DefaultIdleTurnSecondNudge != 10*time.Minute {
		t.Errorf("the second nudge is due after %s, want the named 10m", DefaultIdleTurnSecondNudge)
	}
	if DefaultModelProbeInterval != 60*time.Second {
		t.Errorf("the model probe runs every %s, want the named 60s", DefaultModelProbeInterval)
	}
	if DefaultModelOutageAsk != 30*time.Minute {
		t.Errorf("the outage question fires at %s, want the named 30m", DefaultModelOutageAsk)
	}
	if DefaultHandshakeRetriesPerBoot != 3 {
		t.Errorf("the per-boot handshake allowance is %d, want the named 3 (SPEC-080 CDT-962 AC1)",
			DefaultHandshakeRetriesPerBoot)
	}
	f := cdt860Run(t, "CDT-860-SEAMS")
	if got := f.c.idleSecondNudgeBound(); got != DefaultIdleTurnSecondNudge {
		t.Errorf("the nudge seam answers %s, want the named default", got)
	}
	if got := f.c.modelProbeInterval(); got != DefaultModelProbeInterval {
		t.Errorf("the probe seam answers %s, want the named default", got)
	}
	if got := f.c.modelOutageAskBound(); got != DefaultModelOutageAsk {
		t.Errorf("the outage seam answers %s, want the named default", got)
	}
	if got := f.c.handshakeRetriesPerBoot(); got != DefaultHandshakeRetriesPerBoot {
		t.Errorf("the boot allowance seam answers %d, want the named default", got)
	}
	f.c.idleSecondNudge, f.c.modelProbeEvery = time.Second, 2*time.Second
	f.c.modelOutageAsk, f.c.handshakeBootAllowance = 3*time.Second, 2
	if f.c.idleSecondNudgeBound() != time.Second || f.c.modelProbeInterval() != 2*time.Second ||
		f.c.modelOutageAskBound() != 3*time.Second || f.c.handshakeRetriesPerBoot() != 2 {
		t.Error("the ladder seams do not override the named defaults")
	}
}

// AC1: every step is one `repair` row, idempotent per run, episode, and step
// across watch ticks and a chiefd restart, and no ladder re-enters a step the
// record already carries.
func TestRecoveryStepRowsAreIdempotentAcrossTicksAndRestart(t *testing.T) {
	f := cdt860Run(t, "CDT-860-IDEMPOTENT")
	req := RecoveryStepRequest{Ladder: LadderIdleTurn, Step: stepNudge,
		Episode: journal.FormatTS(cdt860Base)}
	acts := 0
	act := func() (string, string) { acts++; return "queued", "the nudge" }

	for i := 0; i < 3; i++ {
		seq, landed, reason := f.step(req, act)
		if i == 0 && (!landed || seq == 0) {
			t.Fatalf("the first pass refused the step: landed=%v reason=%q", landed, reason)
		}
		if i > 0 && landed {
			t.Errorf("tick %d re-ran a step the record already carries", i+1)
		}
	}
	if acts != 1 {
		t.Errorf("the step's action ran %d times, want once across three ticks", acts)
	}
	rows := f.recoveryRows()
	if len(rows) != 1 {
		t.Fatalf("the record carries %d ladder rows, want one: %+v", len(rows), rows)
	}
	if rows[0].Ladder != LadderIdleTurn || rows[0].Step != stepNudge {
		t.Errorf("the row names %s/%s, want %s/%s", rows[0].Ladder, rows[0].Step,
			LadderIdleTurn, stepNudge)
	}
	// The row is an existing kind on the record: the closed kind set is unchanged
	// and no halt row rides with it.
	st := f.state()
	kinds := map[journal.Kind]int{}
	events, err := f.eng.Events(f.ctx, "CDT-860-IDEMPOTENT")
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		kinds[ev.Kind]++
	}
	if kinds[journal.KindRepair] != 1 {
		t.Errorf("repair rows = %d, want the one step row", kinds[journal.KindRepair])
	}
	if kinds[journal.KindRunHalted] != 0 {
		t.Errorf("run_halted rows = %d, want none: a ladder step halts nothing",
			kinds[journal.KindRunHalted])
	}
	if st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want the run to stay running", st.Name())
	}

	// The restart arm: a fresh Chief over the same record refuses the step it
	// already journaled — the episode's identity is a stamped row, never memory.
	c2 := newTestChief(t, f.eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c2.Now = f.clock()
	if due, why := c2.recoveryStepDue(f.state(), req); due {
		t.Errorf("a restarted chief re-ran a journaled step (why=%q)", why)
	}
	// A newer episode is a new walk: the same step of a newer stamp is due.
	next := RecoveryStepRequest{Ladder: LadderIdleTurn, Step: stepNudge,
		Episode: journal.FormatTS(cdt860Base.Add(time.Hour))}
	if due, why := c2.recoveryStepDue(f.state(), next); !due {
		t.Errorf("a new episode was refused: %q", why)
	}
}

// AC1: the step ceiling is the ladder's named limit, the seam overrides it, and a
// ladder that reached it writes nothing more for the episode.
func TestRecoveryStepCeilingStopsTheLadder(t *testing.T) {
	f := cdt860Run(t, "CDT-860-CEILING")
	f.c.ladderCeilings = map[string]int{LadderIdleTurn: 2}
	episode := journal.FormatTS(cdt860Base)
	for i, step := range []string{stepNudge, stepSecondNudge, stepQuestion} {
		req := RecoveryStepRequest{Ladder: LadderIdleTurn, Step: step, Episode: episode}
		_, landed, reason := f.step(req, func() (string, string) { return "ok", "" })
		if i < 2 && !landed {
			t.Fatalf("step %d (%s) was refused inside the ceiling: %q", i+1, step, reason)
		}
		if i == 2 {
			if landed {
				t.Errorf("the ladder ran %s past its ceiling of 2", step)
			}
			if reason == "" {
				t.Error("the refused step names no reason")
			}
		}
	}
	if rows := f.recoveryRows(); len(rows) != 2 {
		t.Errorf("the record carries %d rows, want the ceiling's 2", len(rows))
	}
	// An unknown ladder and a step outside the ladder's list are both refused:
	// the closed set is closed from the outside too.
	if _, landed, reason := f.step(RecoveryStepRequest{Ladder: "brand_new",
		Step: stepNudge, Episode: episode}, nil); landed || reason == "" {
		t.Errorf("an unknown ladder ran a step (reason=%q)", reason)
	}
	if _, landed, reason := f.step(RecoveryStepRequest{Ladder: LadderTurnError,
		Step: stepWaitingModel, Episode: episode}, nil); landed || reason == "" {
		t.Errorf("a step outside the ladder's list ran (reason=%q)", reason)
	}
	if _, landed, reason := f.step(RecoveryStepRequest{Ladder: LadderIdleTurn,
		Step: stepNudge, Episode: ""}, nil); landed || reason == "" {
		t.Errorf("a step with no episode ran (reason=%q)", reason)
	}
}

// AC1 + SCOPE-Q-3: an operator question is one repair row, served on the run row
// as needs_operator with its own sentence, cleared only by durable progress
// newer than its stamp — a heartbeat never clears it.
func TestRecoveryQuestionServesNeedsOperatorAndClearsOnProgress(t *testing.T) {
	f := cdt860Run(t, "CDT-860-QUESTION")
	episode := journal.FormatTS(cdt860Base)
	req := RecoveryStepRequest{Ladder: LadderIdleTurn, Step: stepQuestion,
		Episode: episode, Outcome: "asked",
		Detail: RecoveryQuestionText(LadderIdleTurn)}
	if _, landed, reason := f.step(req, nil); !landed {
		t.Fatalf("the question step was refused: %q", reason)
	}

	rs := cdt860Served(t, f.c)["CDT-860-QUESTION"]
	if !rs.NeedsOperator {
		t.Error("the run with an open ladder question does not read needs_operator")
	}
	if rs.OperatorQuestion != RecoveryQuestionText(LadderIdleTurn) {
		t.Errorf("operator_question = %q, want the question the row carries",
			rs.OperatorQuestion)
	}
	if len(rs.Recovery) != 1 || rs.Recovery[0].Step != stepQuestion {
		t.Errorf("the run row serves %+v, want the one question step", rs.Recovery)
	}

	// The API serves the same fields the fold computed, while the question
	// stands: the run row names needs_operator with its sentence, and the
	// checks row names the ladder steps beside it.
	srv := httptest.NewServer(f.c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/runs/CDT-860-QUESTION"))
	for _, want := range []string{`"operator_question"`, `"recovery"`, `"needs_operator":true`} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /v1/runs/{run} carries no %s: %s", want, body)
		}
	}
	checks := string(get(t, srv, "/v1/checks"))
	for _, want := range []string{`"recovery"`, `"operator_question"`} {
		if !strings.Contains(checks, want) {
			t.Errorf("GET /v1/checks carries no %s: %s", want, checks)
		}
	}

	// A heartbeat is the row that never clears the reading.
	f.heartbeat()
	if rs = cdt860Served(t, f.c)["CDT-860-QUESTION"]; !rs.NeedsOperator {
		t.Error("a heartbeat cleared the ladder question")
	}

	// Durable progress strictly newer than the question's stamp ends the episode.
	f.progress()
	if rs = cdt860Served(t, f.c)["CDT-860-QUESTION"]; rs.NeedsOperator ||
		rs.OperatorQuestion != "" {
		t.Errorf("durable progress did not clear the question: %+v", rs)
	}
	// The record keeps the row: the clearing is a reading, never an edit.
	if rows := f.recoveryRows(); len(rows) != 1 {
		t.Errorf("the question row was rewritten: %+v", rows)
	}
}

// AC1: the checks reading names the ladder steps, the outage reading, and the
// question sentence beside the shipped flags.
func TestChecksServesTheLadderReadings(t *testing.T) {
	f := cdt860Run(t, "CDT-860-CHECKS")
	episode := journal.FormatTS(cdt860Base)
	outage := RecoveryStepRequest{Ladder: LadderModelOutage, Step: stepWaitingModel,
		Episode: episode, Outcome: "down", Detail: "GET /v1/models: 409 locked"}
	if _, landed, reason := f.step(outage, nil); !landed {
		t.Fatalf("the outage step was refused: %q", reason)
	}
	checks, err := f.c.Checks(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 {
		t.Fatalf("checks = %+v, want the one run", checks)
	}
	got := checks[0]
	if !got.WaitingModel {
		t.Error("the run on a model outage does not read waiting_model")
	}
	if len(got.Recovery) != 1 || got.Recovery[0].Ladder != LadderModelOutage {
		t.Errorf("the checks reading serves %+v, want the outage step", got.Recovery)
	}
	if got.State != "running" {
		t.Errorf("state = %q, want the outage to change no state", got.State)
	}
	// The outage's step row is the record: the run spent no budget and took no
	// halt on the way to waiting_model.
	st := f.state()
	if st.Halt != nil {
		t.Errorf("the outage landed a halt: %+v", st.Halt)
	}
}

// cdt860Served serves GET /v1/runs through the shipped handler and keys the rows
// by run id.
func cdt860Served(t *testing.T, c *Chief) map[string]RunStatus {
	t.Helper()
	rows, err := c.Runs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]RunStatus{}
	for _, rs := range rows {
		out[rs.RunID] = rs
	}
	return out
}
