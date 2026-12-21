package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The SPEC-045 ### CDT-888 AC2/AC3 proof: a failed correction stops making a
// live run read needs_operator once the run makes progress past the failure,
// and every independent reading keeps its own arm. The fixtures are
// journal-only — the rows the run machine writes, on a pinned clock, in a temp
// record root.

// cdt888Failure is the closed pair's cause: the answer-wait bound, the shape the
// agent journals when the host never answers a steer frame's request id.
const cdt888Failure = "no host answer within 5m0s: the steer frame's request id 3 " +
	"was never answered"

// cdt888Base is the pinned day every CDT-888 fixture stamps its rows on.
var cdt888Base = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// cdt888Fixture is one running run on its own ticket that carries one failed
// correction at cdt888Base+10s. at is the clock the machine, the chief's
// readings, and the test share, so a fixture moves the journal and the serve
// time together.
type cdt888Fixture struct {
	t     *testing.T
	eng   *journal.Engine
	c     *Chief
	m     *run.Machine
	ctx   context.Context
	owner string
	token int64
	at    time.Time
}

// cdt888Run seeds the fixture. stallLimit is the watchdog bound the
// run_started row journals: the wide limit keeps the quiet reading out of the
// way, a 1 s limit is the quiet-run arm.
func cdt888Run(t *testing.T, runID string, stallLimit time.Duration) *cdt888Fixture {
	t.Helper()
	eng := newEngine(t)
	t.Setenv("DEVTEAM_STALL_LIMIT", strconv.Itoa(int(stallLimit.Seconds())))
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	f := &cdt888Fixture{t: t, eng: eng, c: c, ctx: context.Background(),
		owner: "chief-cdt888", at: cdt888Base}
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
	f.token = token
	f.m = m
	// The failed pair, closed on the answer-wait bound.
	f.move(10 * time.Second)
	seq, _, err := m.Intent(f.ctx, f.owner, token, "agent:steer:"+runID+"#1",
		agent.EffectSteer, map[string]any{"message": "the ruling the host never took"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(f.ctx, f.owner, token, seq, agent.EffectSteer,
		map[string]any{"delivered": false, "error": cdt888Failure}); err != nil {
		t.Fatal(err)
	}
	return f
}

// clock hands the fixture's pinned clock to the machine, the chief, and the
// seed helpers.
func (f *cdt888Fixture) clock() func() time.Time {
	return func() time.Time { return f.at }
}

// move advances the shared clock, and with it the machine's stamps and the
// chief's serve time.
func (f *cdt888Fixture) move(d time.Duration) { f.at = f.at.Add(d) }

// progress journals one run_progress row 30 s on — a run_progress output time,
// the first progress reading AC2 names.
func (f *cdt888Fixture) progress() {
	f.t.Helper()
	f.move(30 * time.Second)
	if err := f.m.Progress(f.ctx, f.owner, f.token, journal.FormatTS(f.at)); err != nil {
		f.t.Fatal(err)
	}
}

// heartbeat journals one liveness row — the row that never clears the reading.
func (f *cdt888Fixture) heartbeat() {
	f.t.Helper()
	f.move(30 * time.Second)
	if err := f.m.Heartbeat(f.ctx, f.owner, f.token); err != nil {
		f.t.Fatal(err)
	}
}

// newAttempt halts and resumes the run — the attempt boundary AC2 names: the
// run_resumed row the replay reads as the run's attempt stamp.
func (f *cdt888Fixture) newAttempt() {
	f.t.Helper()
	f.move(30 * time.Second)
	if err := f.m.Halt(f.ctx, f.owner, f.token, run.ReasonWorkflowHalt, "the test halt"); err != nil {
		f.t.Fatal(err)
	}
	if err := f.m.Resume(f.ctx, f.owner, f.token); err != nil {
		f.t.Fatal(err)
	}
}

// mappedCard appends one card to the ticket's own ledger — the phase-change
// progress reading AC2 names, written the way skills/autopilot/append-card.sh
// writes it. The stamp is the caller's, so a fixture can name the card the
// reading can and cannot parse.
func (f *cdt888Fixture) mappedCard(ticket, gate, decision, ts string) {
	f.t.Helper()
	dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude/autopilot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	line := `{"ts":"` + ts + `","decision":"` + decision + `","gate":"` + gate +
		`","run_id":"` + ticket + `","decided_by":"auto","blocking_condition":null,` +
		`"rationale":"the test card","actor":null,"correction_seq":null}` + "\n"
	path := filepath.Join(dir, ticket+".jsonl")
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, line...), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// cdt888Served serves GET /v1/runs through the shipped handler and keys the rows
// by run id — the surface AC3 counts Needs you from.
func cdt888Served(t *testing.T, c *Chief) map[string]RunStatus {
	t.Helper()
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	var doc struct {
		Runs []RunStatus `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	byID := map[string]RunStatus{}
	for _, rs := range doc.Runs {
		byID[rs.RunID] = rs
	}
	return byID
}

// cdt888Detail serves GET /v1/runs/{id} — the second run surface AC2 names.
func cdt888Detail(t *testing.T, c *Chief, runID string) RunStatus {
	t.Helper()
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	var rs RunStatus
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &rs); err != nil {
		t.Fatal(err)
	}
	return rs
}

// cdt888FailureAt is the failure stamp of the queue's failed correction — the
// stamp AC2 compares the progress readings against.
func cdt888FailureAt(t *testing.T, cs []apiCorrection) string {
	t.Helper()
	for _, c := range cs {
		if c.State == CorrectionFailed {
			return c.At
		}
	}
	t.Fatalf("the queue carries no failed correction: %+v", cs)
	return ""
}

// AC2: an undelivered correction pages, and a run_progress output time newer
// than the failure clears the reading on both run surfaces — the correction
// itself stays failed.
func TestAProgressRowNewerThanAFailedCorrectionClearsTheReading(t *testing.T) {
	const runID = "CDT-888-progress"
	f := cdt888Run(t, runID, 270*time.Second)

	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()
	at := cdt888FailureAt(t, correctionsOf(t, srv, runID))
	if want := journal.FormatTS(cdt888Base.Add(10 * time.Second)); at != want {
		t.Fatalf("the failure stamp reads %q, want %q", at, want)
	}

	// The fresh failure pages on both surfaces.
	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("a fresh failed correction reads needs_operator = false on GET /v1/runs: %+v", row)
	}
	if row := cdt888Detail(t, f.c, runID); !row.NeedsOperator {
		t.Errorf("a fresh failed correction reads needs_operator = false on GET /v1/runs/{id}: %+v", row)
	}

	f.progress()

	for _, row := range []RunStatus{cdt888Served(t, f.c)[runID], cdt888Detail(t, f.c, runID)} {
		if row.NeedsOperator {
			t.Errorf("needs_operator = true after a progress row newer than the failure: %+v", row)
		}
	}
	cs := correctionsOf(t, srv, runID)
	if len(cs) != 1 {
		t.Fatalf("the queue carries %d corrections, want the one failed pair: %+v", len(cs), cs)
	}
	if cs[0].State != CorrectionFailed || cs[0].Error != cdt888Failure {
		t.Errorf("the cleared correction reads %+v, want failed with its cause kept", cs[0])
	}
}

// AC2/AC4 on the served field: the corrections array carries the cleared flag
// the page reads — open while the failed pair stands, cleared once the run's
// progress moves past the failure, with the failed state kept.
func TestTheCorrectionsArrayServesTheClearedFlag(t *testing.T) {
	const runID = "CDT-888-open-flag"
	f := cdt888Run(t, runID, 270*time.Second)
	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()

	cs := correctionsOf(t, srv, runID)
	if len(cs) != 1 || !cs[0].Open || cs[0].State != CorrectionFailed {
		t.Fatalf("a fresh failure serves %+v, want the failed pair served open", cs)
	}
	f.progress()
	cs = correctionsOf(t, srv, runID)
	if len(cs) != 1 || cs[0].Open || cs[0].State != CorrectionFailed {
		t.Errorf("after a newer progress row the queue serves %+v, want state failed "+
			"served cleared (SPEC-045 ### CDT-888 AC2)", cs)
	}
}

// AC2: a new attempt boundary — the run_resumed row — clears the reading too.
func TestANewAttemptBoundaryClearsAFailedCorrection(t *testing.T) {
	const runID = "CDT-888-attempt"
	f := cdt888Run(t, runID, 270*time.Second)
	f.newAttempt()

	for _, row := range []RunStatus{cdt888Served(t, f.c)[runID], cdt888Detail(t, f.c, runID)} {
		if row.NeedsOperator {
			t.Errorf("needs_operator = true after a new attempt boundary: %+v", row)
		}
	}
	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()
	if cs := correctionsOf(t, srv, runID); len(cs) != 1 || cs[0].State != CorrectionFailed {
		t.Errorf("the queue reads %+v, want the failed pair kept", cs)
	}
}

// AC2: a phase change clears it — the newest mapped decision-card stamp the
// served phase fold accepts, so the card that clears is the card the phase
// reads.
func TestANewerMappedCardClearsAFailedCorrection(t *testing.T) {
	const runID = "CDT-888-card"
	f := cdt888Run(t, runID, 270*time.Second)
	f.move(40 * time.Second)
	f.mappedCard(runID, cardGatePlanApprove, cardDecisionApprove, journal.FormatTS(f.at))

	row := cdt888Served(t, f.c)[runID]
	if row.Phase != phaseImplement {
		t.Fatalf("the served phase reads %q, want %q — the card that clears is the card "+
			"the phase fold accepts", row.Phase, phaseImplement)
	}
	if row.NeedsOperator {
		t.Errorf("needs_operator = true with a mapped card newer than the failure: %+v", row)
	}
	if detail := cdt888Detail(t, f.c, runID); detail.NeedsOperator {
		t.Errorf("GET /v1/runs/{id} reads needs_operator = true: %+v", detail)
	}
}

// AC2: a card the mapping does not name is no progress reading — the run keeps
// paging.
func TestAnUnmappedCardKeepsAFailedCorrectionPaging(t *testing.T) {
	const runID = "CDT-888-unmapped"
	f := cdt888Run(t, runID, 270*time.Second)
	f.move(40 * time.Second)
	f.mappedCard(runID, "reroute-epic", "epic", journal.FormatTS(f.at))

	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("needs_operator = false on a card the phase mapping does not name: %+v", row)
	}
}

// AC2: a heartbeat alone is liveness, not progress — the run keeps paging.
func TestAHeartbeatAloneKeepsAFailedCorrectionPaging(t *testing.T) {
	const runID = "CDT-888-heartbeat"
	f := cdt888Run(t, runID, 270*time.Second)
	f.heartbeat()

	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("needs_operator = false on a heartbeat-only run: %+v", row)
	}
}

// AC2: a run with no progress reading at all keeps paging.
func TestARunWithNoProgressKeepsAFailedCorrectionPaging(t *testing.T) {
	const runID = "CDT-888-noprogress"
	f := cdt888Run(t, runID, 270*time.Second)

	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("needs_operator = false on a run with no progress: %+v", row)
	}
}

// AC2: a stamp in the failure's own second keeps paging — the reading is
// strictly newer, never equal.
func TestAnEqualStampKeepsAFailedCorrectionPaging(t *testing.T) {
	const runID = "CDT-888-equal"
	f := cdt888Run(t, runID, 270*time.Second)
	if err := f.m.Progress(f.ctx, f.owner, f.token, journal.FormatTS(f.at)); err != nil {
		t.Fatal(err)
	}
	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("needs_operator = false on an equal-second progress stamp: %+v", row)
	}
}

// AC2: an unparseable progress stamp never clears the reading.
func TestAnUnparseableProgressStampKeepsAFailedCorrectionPaging(t *testing.T) {
	const runID = "CDT-888-badstamp"
	f := cdt888Run(t, runID, 270*time.Second)
	f.move(40 * time.Second)
	// The ledger is the progress record a run can carry with a stamp the
	// reading cannot parse: the card is mapped, so the phase fold accepts it.
	f.mappedCard(runID, cardGatePlanApprove, cardDecisionApprove, "not-a-timestamp")

	row := cdt888Served(t, f.c)[runID]
	if row.Phase != phaseImplement {
		t.Fatalf("the served phase reads %q, want the mapped card's rung", row.Phase)
	}
	if !row.NeedsOperator {
		t.Errorf("needs_operator = false on a stamp the reading cannot parse: %+v", row)
	}
}

// AC2: clearing the failed-correction cause leaves the watchdog reading
// standing — a quiet running run still reads needs_operator.
func TestAQuietRunningRunKeepsItsReadingAfterProgress(t *testing.T) {
	const runID = "CDT-888-quiet"
	f := cdt888Run(t, runID, 1*time.Second)
	f.progress()
	f.move(5 * time.Minute) // the quiet reading: past the journaled bound

	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("a quiet running run reads needs_operator = false: %+v", row)
	}
}

// AC3's membership table: the served needs_operator reading is true for a
// non-terminal run only on an open halt, a quiet run, or an open failed
// correction. Every rule the fold already has stands.
func TestTheNeedsOperatorMembershipTable(t *testing.T) {
	cases := []struct {
		name string
		// limit is the watchdog bound the run_started row journals; runID is
		// the row the fixture seeds, extra the rows it seeds beside it, and
		// judge the row the case reads. move is how far the shared clock
		// travels before the serve.
		limit    time.Duration
		runID    string
		extra    func(t *testing.T, f *cdt888Fixture)
		judge    string
		want     bool
		progress bool
		quiet    bool
		move     time.Duration
	}{
		{name: "an open halt pages", runID: "CDT-888-m-plain",
			extra: func(t *testing.T, f *cdt888Fixture) {
				t.Helper()
				seedLiveWorkRun(t, f.eng, "CDT-888-m-halt", "CDT-888-m-halt", "halted",
					run.ReasonStalled, f.clock())
			},
			judge: "CDT-888-m-halt", want: true},
		{name: "a halt the operator chose does not", runID: "CDT-888-m-plain2",
			extra: func(t *testing.T, f *cdt888Fixture) {
				t.Helper()
				seedLiveWorkRun(t, f.eng, "CDT-888-m-stop", "CDT-888-m-stop", "halted",
					run.ReasonOperatorHalt, f.clock())
			},
			judge: "CDT-888-m-stop", want: false},
		{name: "an open ask pages", runID: "CDT-888-m-plain3",
			extra: func(t *testing.T, f *cdt888Fixture) {
				t.Helper()
				seedLiveWorkRun(t, f.eng, "CDT-888-m-ask", "CDT-888-m-ask", "halted",
					run.ReasonOperatorAsk, f.clock())
			},
			judge: "CDT-888-m-ask", want: true},
		{name: "a superseded attempt does not", runID: "CDT-888-m-plain4",
			extra: func(t *testing.T, f *cdt888Fixture) {
				t.Helper()
				seedLiveWorkRun(t, f.eng, "CDT-888-m-sup", "CDT-888-m-sup", "halted",
					run.ReasonStalled, f.clock())
				seedLiveWorkRun(t, f.eng, "CDT-888-m-sup-r2", "CDT-888-m-sup", "halted",
					run.ReasonStalled, f.clock())
			},
			judge: "CDT-888-m-sup", want: false},
		{name: "a resolved halt does not", runID: "CDT-888-m-plain5",
			extra: func(t *testing.T, f *cdt888Fixture) {
				t.Helper()
				seedLiveWorkRun(t, f.eng, "CDT-888-m-res", "CDT-888-m-res", "halted",
					run.ReasonStalled, f.clock())
				seedLiveWorkRun(t, f.eng, "CDT-888-m-res-r2", "CDT-888-m-res", "completed",
					"", f.clock())
			},
			judge: "CDT-888-m-res", want: false},
		{name: "an archived halt does not", runID: "CDT-888-m-plain6",
			extra: func(t *testing.T, f *cdt888Fixture) {
				t.Helper()
				old := cdt888Base.Add(-8 * 24 * time.Hour)
				seedLiveWorkRun(t, f.eng, "CDT-888-m-arch", "CDT-888-m-arch", "halted",
					run.ReasonStalled, func() time.Time { return old })
			},
			move: 8 * 24 * time.Hour, judge: "CDT-888-m-arch", want: false},
		{name: "a completed run does not", runID: "CDT-888-m-plain7",
			extra: func(t *testing.T, f *cdt888Fixture) {
				t.Helper()
				seedLiveWorkRun(t, f.eng, "CDT-888-m-done", "CDT-888-m-done", "completed",
					"", f.clock())
			},
			judge: "CDT-888-m-done", want: false},
		{name: "a failed run does not", runID: "CDT-888-m-plain8",
			extra: func(t *testing.T, f *cdt888Fixture) {
				t.Helper()
				seedLiveWorkRun(t, f.eng, "CDT-888-m-fail", "CDT-888-m-fail", "failed",
					run.ReasonBudgetExhausted, f.clock())
			},
			judge: "CDT-888-m-fail", want: false},
		{name: "a quiet run pages", limit: time.Second, runID: "CDT-888-m-quiet",
			judge: "CDT-888-m-quiet", want: true},
		{name: "a fresh failed correction pages", runID: "CDT-888-m-fresh",
			judge: "CDT-888-m-fresh", want: true},
		{name: "a progress-followed correction does not", runID: "CDT-888-m-cleared",
			progress: true, judge: "CDT-888-m-cleared", want: false},
		{name: "a cleared correction on a quiet run pages", limit: time.Second,
			runID: "CDT-888-m-clearquiet", progress: true, quiet: true,
			judge: "CDT-888-m-clearquiet", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			limit := tc.limit
			if limit == 0 {
				limit = 270 * time.Second
			}
			f := cdt888Run(t, tc.runID, limit)
			if tc.progress {
				f.progress()
			}
			if tc.quiet {
				f.move(5 * time.Minute)
			}
			if tc.extra != nil {
				tc.extra(t, f)
			}
			if tc.move > 0 {
				f.move(tc.move)
			}
			row, ok := cdt888Served(t, f.c)[tc.judge]
			if !ok {
				t.Fatalf("GET /v1/runs carries no row for %s", tc.judge)
			}
			if row.NeedsOperator != tc.want {
				t.Errorf("%s: needs_operator = %v, want %v (%+v)", tc.name,
					row.NeedsOperator, tc.want, row)
			}
		})
	}
}
