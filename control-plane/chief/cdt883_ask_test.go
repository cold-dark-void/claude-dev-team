package chief

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-059 ### CDT-883: the parked question on the Chief's surfaces. AC1 serves
// the halt with its question text and every option label on the run reads, with
// `needs_operator: true`; AC2 accepts an answer on the ask halt with no gate and
// no card, riding the correction path to the run's own session.

// probeAsk is the ask request of the pinned probe P-GK-ASK-2 recording, decoded
// by the one ask decoder: the chief test serves the question the host actually
// asked, never a made-up one.
func probeAsk(t *testing.T) acpwire.AskRequest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "hostadapter", "testdata",
		"grok-acp-ask-frames.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if ask, ok := acpwire.AskRequestFrame(line); ok {
			return ask
		}
	}
	t.Fatal("the pinned recording carries no ask request frame")
	return acpwire.AskRequest{}
}

// askHaltDetail is the run_halted detail the agent's ask park writes for one
// question: the encoded ask, and nothing else.
func askHaltDetail(t *testing.T, ask acpwire.AskRequest) string {
	t.Helper()
	detail, err := acpwire.EncodeAskHaltDetail(ask)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

// seedAskRun parks one Grok ACP run on its own question: the start record names
// grok, the session row names the session the answer must reach, and the halt
// row carries the ask.
func seedAskRun(t *testing.T, eng *journal.Engine, runID, ticket string,
	ask acpwire.AskRequest) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, takeoverOwner, ticket, "orchestrate", takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.StartWithCaps(ctx, takeoverOwner, token, takeoverModel, 0, 0); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, "grok")
	seedSessionRow(t, eng, runID, ask.SessionID, true)
	if err := m.Halt(ctx, takeoverOwner, token, run.ReasonOperatorAsk,
		askHaltDetail(t, ask)); err != nil {
		t.Fatalf("park %s on its ask: %v", runID, err)
	}
}

// AC1: a run parked on its operator's question is a Needs-you row that serves
// the question text, every option label, and the binding the answer echoes — on
// the list, the detail, and the halts surface.
func TestTheParkedAskIsANeedsYouRowThatServesItsQuestion(t *testing.T) {
	eng := newEngine(t)
	ask := probeAsk(t)
	if ask.Questions[0].Question != "Red or blue?" || len(ask.Questions[0].Options) != 2 {
		t.Fatalf("the pinned ask = %+v, want the probe's question with its two options",
			ask.Questions)
	}
	seedAskRun(t, eng, "cdt-883", "CDT-883", ask)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt-883"},
		&fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	for _, path := range []string{"/v1/runs", "/v1/runs/cdt-883"} {
		status, raw := getStatus(t, srv, path)
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d %s, want 200", path, status, raw)
		}
		body := string(raw)
		for _, want := range []string{`"needs_operator":true`,
			`"reason":"operator_ask"`, `"questions":[`,
			`"question":"Red or blue?"`, `"label":"Red"`, `"label":"Blue"`,
			`"tool_call_id":"` + ask.ToolCallID + `"`} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s lacks %s\nbody: %s", path, want, body)
			}
		}
	}

	rs, err := c.Run(context.Background(), "cdt-883")
	if err != nil {
		t.Fatal(err)
	}
	if rs.Halt == nil || rs.Halt.Reason != run.ReasonOperatorAsk || rs.Halt.Seq == 0 {
		t.Fatalf("halt report = %+v, want the operator_ask row with its seq", rs.Halt)
	}
	if rs.Halt.Gate != "" || rs.Halt.Rationale != "" || rs.Halt.BlockingCondition != "" {
		t.Errorf("halt report = %+v, want no card question on a halt no card wrote", rs.Halt)
	}
	if rs.Halt.Ask == nil || rs.Halt.Ask.RequestID != ask.RequestID ||
		rs.Halt.Ask.SessionID != ask.SessionID ||
		rs.Halt.Ask.ToolCallID != ask.ToolCallID {
		t.Fatalf("halt ask = %+v, want the ask's own request, session, and tool-call binding",
			rs.Halt.Ask)
	}
	if got := rs.Halt.Ask.Questions[0].Options; len(got) != 2 ||
		got[0].Label != "Red" || got[0].Description != "the warm color" ||
		got[1].Label != "Blue" {
		t.Errorf("options = %+v, want both labels and their descriptions, whole", got)
	}
	if !rs.NeedsOperator {
		t.Error("the parked ask reads needs_operator = false, want true")
	}
	if rs.Halt.Budget != 0 || rs.Halt.Remaining != 0 {
		t.Errorf("halt budget = %d/%d, want 0/0 — the ask parks, it never retries",
			rs.Halt.Budget, rs.Halt.Remaining)
	}

	status, raw := getStatus(t, srv, "/v1/halts")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/halts = %d %s, want 200", status, raw)
	}
	if !strings.Contains(string(raw), `"question":"Red or blue?"`) {
		t.Errorf("GET /v1/halts serves no question\nbody: %s", raw)
	}
}

// askAnswerFixture parks one run on its question and answers the chief over it,
// with the card writer planted at a fixture plugin root so every card the chief
// asks the plugin to write is recorded — and, for an ask, must stay unrecorded
// (SPEC-059 ### CDT-883 SCOPE-Q-3: no gate card for a question).
func askAnswerFixture(t *testing.T, runID, ticket string,
	ask acpwire.AskRequest) (*httptest.Server, *journal.Engine, *answerAgent, string) {
	t.Helper()
	eng := newEngine(t)
	seedAskRun(t, eng, runID, ticket, ask)
	ag := &answerAgent{}
	pluginRoot, cardLog := plantSeamScripts(t, nil)
	plantArgvSeam(t, pluginRoot, "skills/autopilot/append-card.sh", 0, cardLog)
	c := newAnswerChief(t, eng, ag, pluginRoot)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return srv, eng, ag, cardLog
}

// AC2/SCOPE-Q-3: an answer on a parked ask is accepted with no gate, rides the
// correction path to the run's session, resumes the parked run, and writes no
// decision card.
func TestTheAskAnswerNeedsNoGateAndWritesNoCard(t *testing.T) {
	ask := probeAsk(t)
	srv, eng, ag, cardLog := askAnswerFixture(t, "cdt-883", "CDT-883", ask)

	status, raw := answerRequest(t, srv, "cdt-883", `{"text":"Red","verb":"resume"}`)
	if status != http.StatusAccepted {
		t.Fatalf("POST /v1/runs/cdt-883/answer = %d %s, want 202", status, raw)
	}
	var res struct {
		RunID         string `json:"run_id"`
		Seq           int64  `json:"seq"`
		CorrectionSeq int64  `json:"correction_seq"`
		Gate          string `json:"gate"`
		Decision      string `json:"decision"`
		State         string `json:"state"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	if res.Decision != AnswerAskAnswered || res.Gate != "" {
		t.Errorf("answer = %+v, want decision %q with no gate", res, AnswerAskAnswered)
	}
	if res.Seq == 0 || res.CorrectionSeq != res.Seq {
		t.Errorf("answer = %+v, want the journal seq of its own agent.steer row", res)
	}
	if res.State != "running" {
		t.Errorf("state after the answer = %s, want the resumed run", res.State)
	}

	frames := ag.steered()
	if len(frames) != 1 || !strings.Contains(frames[0], "Red") {
		t.Fatalf("steer frames = %q, want the operator's answer to the ask", frames)
	}
	if argv := cardArgv(t, cardLog); len(argv) != 0 {
		t.Errorf("the ask answer wrote a card: %v, want none (SCOPE-Q-3)", argv)
	}
	// The ruling reads as the run's correction, and the halt left the open set.
	cs, err := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt-883"},
		&fakeModels{}, &fakePhone{}).Corrections(context.Background(), "cdt-883")
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || !strings.Contains(cs[0].Message, "Red") {
		t.Errorf("corrections = %+v, want the operator's answer", cs)
	}
}

// AC2: a rework ruling names a verdict no question has — an ask carries no gate
// card — so it is the typed refusal, and it writes nothing: no steer, no card,
// and the run stays parked on its question.
func TestTheAskAnswerRefusesReworkAndWritesNothing(t *testing.T) {
	ask := probeAsk(t)
	srv, eng, ag, cardLog := askAnswerFixture(t, "cdt-883", "CDT-883", ask)

	status, raw := answerRequest(t, srv, "cdt-883",
		`{"text":"do it again","verb":"rework"}`)
	if status != http.StatusBadRequest {
		t.Fatalf("POST answer (rework) = %d %s, want 400", status, raw)
	}
	if !strings.Contains(string(raw), "no gate") {
		t.Errorf("refusal %s names no gate", raw)
	}
	if frames := ag.steered(); len(frames) != 0 {
		t.Errorf("the refused answer steered the run: %q", frames)
	}
	if argv := cardArgv(t, cardLog); len(argv) != 0 {
		t.Errorf("the refused answer wrote a card: %v", argv)
	}
	st, err := eng.RunState(context.Background(), "cdt-883")
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "halted:operator_ask" {
		t.Errorf("state after the refusal = %s, want the run still parked on its question",
			st.Name())
	}
}

// AC4: the operator's stop on a parked ask closes the run through the shipped
// stop verb — the answer path's other verb, with no card and no new halt reason.
func TestTheAskStopClosesTheParkedRun(t *testing.T) {
	ask := probeAsk(t)
	srv, eng, ag, cardLog := askAnswerFixture(t, "cdt-883", "CDT-883", ask)

	status, raw := answerRequest(t, srv, "cdt-883",
		`{"text":"that session is done","verb":"stop"}`)
	if status != http.StatusAccepted {
		t.Fatalf("POST answer (stop) = %d %s, want 202", status, raw)
	}
	if !strings.Contains(string(raw), `"decision":"`+AnswerAskStopped+`"`) {
		t.Errorf("answer = %s, want decision %q", raw, AnswerAskStopped)
	}
	if frames := ag.steered(); len(frames) != 0 {
		t.Errorf("the stop sent an answer frame: %q, want none", frames)
	}
	if argv := cardArgv(t, cardLog); len(argv) != 0 {
		t.Errorf("the ask stop wrote a card: %v, want none", argv)
	}
	st, err := eng.RunState(context.Background(), "cdt-883")
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "halted:operator_halt" {
		t.Errorf("state after the stop = %s, want the operator's close", st.Name())
	}
}

// AC1 (additive-shape law): the halts surface keeps every key the shipped shape
// carries and gains exactly one on an ask row — see
// TestHaltsSurfaceKeepsItsShapeWithTheAdditiveField, which seeds this row.
func TestTheAskRowKeepsTheHaltsSurfaceShape(t *testing.T) {
	eng := newEngine(t)
	ask := probeAsk(t)
	seedAskRun(t, eng, "cdt-883", "CDT-883", ask)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt-883"},
		&fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	status, raw := getStatus(t, srv, "/v1/halts")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/halts = %d %s, want 200", status, raw)
	}
	var doc struct {
		Halts []struct {
			RunID string          `json:"run_id"`
			Ask   json.RawMessage `json:"ask"`
		} `json:"halts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	for _, h := range doc.Halts {
		if h.RunID == "cdt-883" && len(h.Ask) == 0 {
			t.Errorf("the ask row serves no ask payload\nbody: %s", raw)
		}
	}
}
