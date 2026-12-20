package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-056 ### CDT-871: the Chief answers a halt in place. AC2 serves the
// halt's blocking condition beside its gate and rationale — parsed by the one
// workflowHaltQuestionRE detail reader, extended to capture the card's `bc=`
// token — and AC4 answers the card's ruling through the one new write,
// POST /v1/runs/{run}/answer: the answer is journaled as the run's correction
// and recorded as one decision card written through the plugin's own writer,
// linked to the correction by its journal seq (SPEC-044 ### CDT-854 AC1).

// cardHaltDetail is the terminal card's question the agent's park writes into
// the run_halted detail — the sentence the one detail reader parses.
func cardHaltDetail(ticket, bc, gate, rationale string) string {
	return "the last autopilot card of ticket " + ticket + " is a halt: bc=" + bc +
		" (terminal autopilot card) gate=" + gate + " rationale=" + rationale
}

// seedCardHalt leaves one run parked on a card question: a workflow_halt whose
// detail is the terminal card's sentence, on a run that recorded its host
// command and its host session — the shape a correction reaches.
func seedCardHalt(t *testing.T, eng *journal.Engine, runID, ticket, bc, gate,
	rationale string) {
	t.Helper()
	seedCardHaltWorkflow(t, eng, runID, ticket, bc, gate, rationale, "orchestrate")
}

// seedCardHaltWorkflow is seedCardHalt on a run claimed with the named workflow
// — the shape a run carries when a plugin gains a workflow the card writer has
// never heard of (SPEC-056 ### CDT-871 AC4's field law).
func seedCardHaltWorkflow(t *testing.T, eng *journal.Engine, runID, ticket, bc,
	gate, rationale, workflow string) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, takeoverOwner, ticket, workflow, takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.StartWithCaps(ctx, takeoverOwner, token, takeoverModel, 0, 0); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, "claude")
	seedSessionRow(t, eng, runID, "sess-"+runID, true)
	if err := m.Halt(ctx, takeoverOwner, token, run.ReasonWorkflowHalt,
		cardHaltDetail(ticket, bc, gate, rationale)); err != nil {
		t.Fatalf("park %s: %v", runID, err)
	}
}

// AC2: the blocking condition rides the halt report on both run surfaces, read
// off the same sentence that carries the gate and the rationale.
func TestRunSurfacesServeTheHaltBlockingCondition(t *testing.T) {
	eng := newEngine(t)
	seedCardHalt(t, eng, "cdt-871", "CDT-871", "BC5", "plan-approve",
		"the plan needs a decision on the schema")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt-871"},
		&fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	for _, path := range []string{"/v1/runs", "/v1/runs/cdt-871"} {
		status, raw := getStatus(t, srv, path)
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d %s, want 200", path, status, raw)
		}
		if !strings.Contains(string(raw), `"blocking_condition":"BC5"`) {
			t.Errorf("GET %s lacks the halt's blocking_condition\nbody: %s", path, raw)
		}
	}

	rs, err := c.Run(context.Background(), "cdt-871")
	if err != nil {
		t.Fatal(err)
	}
	if rs.Halt == nil {
		t.Fatal("run halt report is nil, want the card halt")
	}
	if rs.Halt.BlockingCondition != "BC5" || rs.Halt.Gate != "plan-approve" ||
		rs.Halt.Rationale != "the plan needs a decision on the schema" {
		t.Errorf("halt report = %+v, want the card's bc, gate, and rationale", rs.Halt)
	}
	if !rs.NeedsOperator {
		t.Error("the parked run reads needs_operator = false, want true")
	}
}

// seedHaltedRun leaves one run in the named halt with the named detail, on a
// run that recorded its host command and its host session.
func seedHaltedRun(t *testing.T, eng *journal.Engine, runID, ticket, reason, detail string) {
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
	seedStartIntent(t, eng, runID, "claude")
	seedSessionRow(t, eng, runID, "sess-"+runID, true)
	if err := m.Halt(ctx, takeoverOwner, token, reason, detail); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}
}

// AC2: a halt no card wrote answers the explicit absence reading — no blocking
// condition, no gate, no rationale, and the detail stays whole.
func TestHaltWithNoCardQuestionServesNoBlockingCondition(t *testing.T) {
	eng := newEngine(t)
	seedHaltedRun(t, eng, "cdt-871-quiet", "CDT-871", run.ReasonStalled,
		"no progress in 3600s")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt-871-quiet"},
		&fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	status, raw := getStatus(t, srv, "/v1/runs/cdt-871-quiet")
	if status != http.StatusOK {
		t.Fatalf("GET = %d %s, want 200", status, raw)
	}
	if strings.Contains(string(raw), "blocking_condition") {
		t.Errorf("a halt with no card question serves a blocking_condition\nbody: %s", raw)
	}
	rs, err := c.Run(context.Background(), "cdt-871-quiet")
	if err != nil {
		t.Fatal(err)
	}
	if rs.Halt == nil || rs.Halt.BlockingCondition != "" || rs.Halt.Gate != "" {
		t.Errorf("halt report = %+v, want no card question on a watchdog halt", rs.Halt)
	}
	if rs.Halt.Detail != "no progress in 3600s" {
		t.Errorf("detail = %q, want the row's own detail", rs.Halt.Detail)
	}
}

// answerAgent is the node agent's steer door, mirrored: a correction on the
// parked run resumes it and journals the agent.steer intent row the card links
// to (SPEC-044 CDT-731 AC3, CDT-854 AC1). The frames it delivered are recorded.
type answerAgent struct {
	fakeAgent
}

func (a *answerAgent) Steer(ctx context.Context, eng *journal.Engine,
	runID, message string) error {
	a.mu.Lock()
	a.frames = append(a.frames, message)
	a.mu.Unlock()
	m := run.New(eng, runID)
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	if st.Status != journal.StatusRunning {
		if !st.IsParked() {
			return agent.ErrNotRunning
		}
		if err := m.Resume(ctx, st.Owner, st.Token); err != nil {
			return err
		}
		if st, err = m.State(ctx); err != nil {
			return err
		}
	}
	n := 0
	for _, e := range st.Effects {
		if e.Effect == agent.EffectSteer {
			n++
		}
	}
	key := fmt.Sprintf("agent:steer:%s#%d", runID, n+1)
	_, _, err = m.Intent(ctx, st.Owner, st.Token, key, agent.EffectSteer,
		map[string]any{"message": message})
	return err
}

// newAnswerChief is the chief of the answer tests: the fakes of newTestChief,
// the steer seam that mirrors the door, and the fixture plugin root.
func newAnswerChief(t *testing.T, eng *journal.Engine, seam hostadapter.NodeAgent,
	pluginRoot string) *Chief {
	t.Helper()
	opts := []Option{WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{})}
	if pluginRoot != "" {
		opts = append(opts, WithPluginRoot(pluginRoot))
	}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam}, opts...)
	c.StartWait = 5 * time.Second
	return c
}

func (a *answerAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, _ time.Duration) error {
	m := run.New(eng, runID)
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	return m.Halt(ctx, st.Owner, st.Token, run.ReasonOperatorHalt,
		"stopped by the operator")
}

// answerFixture is one parked run, the server over the chief that serves it,
// the seam that mirrors the steer door, and the plugin root whose planted
// append-card.sh records every card the chief asks the plugin to write.
type answerFixture struct {
	srv     *httptest.Server
	eng     *journal.Engine
	agent   *answerAgent
	cardLog string
}

// answersFixture parks one run on a card question and answers the chief over
// it, with the card writer planted at a fixture plugin root. code is the
// writer's exit code: 0 appends, 64 is its hard refusal. The planted writer
// records one argument per line, so a rationale with spaces stays one field.
func answersFixture(t *testing.T, runID, ticket, bc, gate string,
	code int) *answerFixture {
	t.Helper()
	eng := newEngine(t)
	seedCardHalt(t, eng, runID, ticket, bc, gate, "the gate needs your ruling")
	ag := &answerAgent{}
	pluginRoot, cardLog := plantSeamScripts(t, nil)
	plantArgvSeam(t, pluginRoot, "skills/autopilot/append-card.sh", code, cardLog)
	c := newAnswerChief(t, eng, ag, pluginRoot)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return &answerFixture{srv: srv, eng: eng, agent: ag, cardLog: cardLog}
}

// answerRequest posts one answer and answers the status and the body.
func answerRequest(t *testing.T, srv *httptest.Server, runID, body string) (int, []byte) {
	t.Helper()
	res, err := http.Post(srv.URL+"/v1/runs/"+runID+"/answer",
		"application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, raw
}

// plantArgvSeam plants one seam script that records every argument on its own
// line — the shape a free-text field needs to stay one field.
func plantArgvSeam(t *testing.T, root, rel string, code int, log string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" >> \"$CHIEF_SEAM_LOG\"\nexit " +
		strconv.Itoa(code) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// cardArgv reads the arguments one call of the planted writer recorded, one per
// line. The recorder is the plugin's writer's standing: bash hands the script
// path in $0, so the lines are the writer's own fields.
func cardArgv(t *testing.T, log string) []string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// seamArgv reads the argv lines one planted seam recorded, one per call.
func seamArgv(t *testing.T, log string) []string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// rowCount names every row one run's journal carries.
func rowCount(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return len(events)
}

// AC4: a malformed ruling is a typed 400 that writes no card and no journal
// row — empty text, whitespace-only text, and a verb outside the closed set.
func TestAnswerRefusesMalformedRulingWithTypedFourHundred(t *testing.T) {
	for name, body := range map[string]string{
		"empty text":    `{"text":"","verb":"resume"}`,
		"blank text":    `{"text":"   ","verb":"resume"}`,
		"no verb":       `{"text":"go on"}`,
		"empty verb":    `{"text":"go on","verb":""}`,
		"verb outside":  `{"text":"go on","verb":"restart"}`,
		"no text":       `{"verb":"resume"}`,
		"not an object": `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			f := answersFixture(t, "cdt-871", "CDT-871", "BC5", "plan-approve", 0)
			before := rowCount(t, f.eng, "cdt-871")
			status, raw := answerRequest(t, f.srv, "cdt-871", body)
			if status != http.StatusBadRequest {
				t.Fatalf("POST answer %s = %d %s, want 400", body, status, raw)
			}
			if after := rowCount(t, f.eng, "cdt-871"); after != before {
				t.Errorf("the refusal journaled %d rows, want none", after-before)
			}
			if lines := seamArgv(t, f.cardLog); len(lines) != 0 {
				t.Errorf("the refusal wrote a card: %v", lines)
			}
			if frames := f.agent.steered(); len(frames) != 0 {
				t.Errorf("the refusal steered the run: %v", frames)
			}
		})
	}
}

// AC4: an unknown run is the typed 404 the other run verbs answer, writing no
// card and no journal row.
func TestAnswerRefusesUnknownRunWithTypedFourFour(t *testing.T) {
	f := answersFixture(t, "cdt-871", "CDT-871", "BC5", "plan-approve", 0)
	status, raw := answerRequest(t, f.srv, "ui-unknown", `{"text":"go on","verb":"resume"}`)
	if status != http.StatusNotFound {
		t.Fatalf("POST answer on an unknown run = %d %s, want 404", status, raw)
	}
	if !strings.Contains(string(raw), "chief: unknown run") {
		t.Errorf("the 404 body = %s, want the typed unknown-run refusal", raw)
	}
	if lines := seamArgv(t, f.cardLog); len(lines) != 0 {
		t.Errorf("the refusal wrote a card: %v", lines)
	}
	if n := rowCount(t, f.eng, "ui-unknown"); n != 0 {
		t.Errorf("the refusal journaled %d rows for the unknown run, want none", n)
	}
}

// AC4: a run that is not an open halt is a typed 409 — a running run, a
// completed run, and the halt the operator chose all answer it, and nothing is
// written.
func TestAnswerRefusesARunThatIsNotAnOpenHalt(t *testing.T) {
	eng := newEngine(t)
	phaseSeedRun(t, eng, "cdt-871-live", "CDT-871", "running")
	phaseSeedRun(t, eng, "cdt-871-done", "CDT-871", "completed")
	seedHaltedRun(t, eng, "cdt-871-stop", "CDT-871", run.ReasonOperatorHalt,
		"stopped by the operator")
	ag := &answerAgent{}
	c := newAnswerChief(t, eng, ag, "")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	for _, runID := range []string{"cdt-871-live", "cdt-871-done", "cdt-871-stop"} {
		before := rowCount(t, eng, runID)
		status, raw := answerRequest(t, srv, runID, `{"text":"go on","verb":"resume"}`)
		if status != http.StatusConflict {
			t.Errorf("POST answer on %s = %d %s, want 409", runID, status, raw)
		}
		if after := rowCount(t, eng, runID); after != before {
			t.Errorf("the refusal on %s journaled %d rows, want none", runID, after-before)
		}
	}
	if frames := ag.steered(); len(frames) != 0 {
		t.Errorf("the refused answers steered a run: %v", frames)
	}
}

// AC4: resume answers the open halt — 202, the answer journaled as the run's
// correction, the run resumed, and the card written through the plugin's writer
// with the gate's clean answer, decided_by operator, a null blocking condition,
// the ruling as the rationale, and the correction link.
func TestAnswerResumeJournalsTheCorrectionAndWritesTheGateCard(t *testing.T) {
	f := answersFixture(t, "cdt-871", "CDT-871", "BC5", "plan-approve", 0)
	status, raw := answerRequest(t, f.srv, "cdt-871",
		`{"text":"ship the schema as drafted","verb":"resume"}`)
	if status != http.StatusAccepted {
		t.Fatalf("POST answer = %d %s, want 202", status, raw)
	}
	var body struct {
		RunID         string `json:"run_id"`
		Seq           int64  `json:"seq"`
		CorrectionSeq int64  `json:"correction_seq"`
		Decision      string `json:"decision"`
		State         string `json:"state"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	if body.RunID != "cdt-871" {
		t.Errorf("run_id = %q, want the answered run", body.RunID)
	}
	if body.Decision != "approve" {
		t.Errorf("decision = %q, want the plan-approve gate's clean answer", body.Decision)
	}
	if body.Seq < 1 || body.CorrectionSeq != body.Seq {
		t.Errorf("body = %+v, want the answer's journal seq echoed as the card's link",
			body)
	}
	if body.State == "" {
		t.Error("state is empty, want the run's new state")
	}

	// The answer is the run's correction, and the parked run resumed.
	frames := f.agent.steered()
	if len(frames) != 1 {
		t.Fatalf("steer frames = %v, want the one answer", frames)
	}
	if !strings.Contains(frames[0], "ship the schema as drafted") {
		t.Errorf("the steer frame = %q, want the ruling text", frames[0])
	}
	deadline := time.Now().Add(5 * time.Second)
	for stateName(t, f.eng, "cdt-871") == "halted:workflow_halt" {
		if time.Now().After(deadline) {
			t.Fatalf("the answered run never resumed: %s", stateName(t, f.eng, "cdt-871"))
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The card went through the plugin's writer, in its own argv shape.
	pos := cardArgv(t, f.cardLog)
	if len(pos) == 0 {
		t.Fatal("the answer wrote no card")
	}
	want := []string{
		"orchestrate", "CDT-871", "plan-approve", "approve", "operator",
		"null", "100", "null", "cdt-871", "0", "0", "chief-ui",
		"ship the schema as drafted",
	}
	if len(pos) < len(want) {
		t.Fatalf("card argv = %v, want the 13 positional fields %v", pos, want)
	}
	for i, w := range want {
		if pos[i] != w {
			t.Errorf("card argv[%d] = %q, want %q", i, pos[i], w)
		}
	}
	rest := strings.Join(pos[len(want):], " ")
	if !strings.Contains(rest, "--correction-seq "+strconv.FormatInt(body.Seq, 10)) {
		t.Errorf("card argv carries no link to the answer row: %q, want --correction-seq %d",
			rest, body.Seq)
	}
}

// AC4: each verb maps to its card decision — resume answers the gate's clean
// answer, rework orders another pass, stop lands the halt.
func TestAnswerMapsEachVerbToItsCardDecision(t *testing.T) {
	cases := []struct{ gate, verb, want string }{
		{"scope-confirm", "resume", "proceed"},
		{"plan-approve", "resume", "approve"},
		{"ship-choice", "resume", "pr"},
		{"scope-confirm", "rework", "rework"},
		{"plan-approve", "rework", "rework"},
		{"ship-choice", "rework", "rework"},
		{"scope-confirm", "stop", "halt"},
		{"plan-approve", "stop", "halt"},
		{"ship-choice", "stop", "halt"},
	}
	for _, tc := range cases {
		t.Run(tc.gate+"/"+tc.verb, func(t *testing.T) {
			f := answersFixture(t, "cdt-871", "CDT-871", "BC6", tc.gate, 0)
			status, raw := answerRequest(t, f.srv, "cdt-871",
				`{"text":"the ruling","verb":"`+tc.verb+`"}`)
			if status != http.StatusAccepted {
				t.Fatalf("POST answer = %d %s, want 202", status, raw)
			}
			pos := cardArgv(t, f.cardLog)
			if pos[2] != tc.gate {
				t.Errorf("card gate = %q, want the halt's gate %q", pos[2], tc.gate)
			}
			if pos[3] != tc.want {
				t.Errorf("card decision = %q, want %q for verb %q", pos[3], tc.want, tc.verb)
			}
			if pos[4] != "operator" {
				t.Errorf("card decided_by = %q, want operator", pos[4])
			}
			if pos[11] != "chief-ui" {
				t.Errorf("card actor = %q, want the Chief component stamp", pos[11])
			}
		})
	}
}

// AC4: the ruling rides the answer verb — resume and rework move the parked
// run back to running, stop lands the operator halt.
func TestAnswerAppliesTheVerbToTheParkedRun(t *testing.T) {
	for _, tc := range []struct{ verb, want string }{
		{"resume", "running"},
		{"rework", "running"},
		{"stop", "halted:operator_halt"},
	} {
		t.Run(tc.verb, func(t *testing.T) {
			f := answersFixture(t, "cdt-871", "CDT-871", "BC6", "plan-approve", 0)
			status, raw := answerRequest(t, f.srv, "cdt-871",
				`{"text":"the ruling","verb":"`+tc.verb+`"}`)
			if status != http.StatusAccepted {
				t.Fatalf("POST answer = %d %s, want 202", status, raw)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				got := stateName(t, f.eng, "cdt-871")
				if got == tc.want {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("after the %s answer the run is %s, want %s",
						tc.verb, got, tc.want)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// AC4: a card the plugin's writer refuses is an honest failure, named: the
// answer keeps its journal row and the API says the card did not land.
func TestAnswerNamesARefusedCardWrite(t *testing.T) {
	f := answersFixture(t, "cdt-871", "CDT-871", "BC6", "plan-approve", 64)
	status, raw := answerRequest(t, f.srv, "cdt-871",
		`{"text":"the ruling","verb":"resume"}`)
	if status < 500 {
		t.Fatalf("POST answer with a refusing writer = %d %s, want a named server-side failure",
			status, raw)
	}
	if argv := cardArgv(t, f.cardLog); len(argv) == 0 {
		t.Error("the answer never reached the card writer")
	}
}

// AC4 (rework): the ruling is validated against the card writer's own input law
// BEFORE the run is steered. A multi-line ruling, a control character, and an
// oversize ruling are the writer's refusals (skills/autopilot/append-card.sh:
// "rationale must not contain newlines or control characters", "rationale
// exceeds 1000 characters"). chiefd answers each as its own typed 400 and writes
// nothing — no journal row, no card, and the run stays parked. Steering first
// and failing at the writer is the defect this closes: it left a journaled
// answer, a resumed run, and no card.
func TestAnswerRefusesARulingTheCardWriterWouldRefuse(t *testing.T) {
	oversize := `{"text":"` + strings.Repeat("a", 1001) + `","verb":"resume"}`
	for name, body := range map[string]string{
		"two lines":          `{"text":"ship it\nthen push","verb":"resume"}`,
		"a tab":              `{"text":"ship\tit","verb":"resume"}`,
		"a bell":             `{"text":"ship\u0007it","verb":"rework"}`,
		"an escape":          `{"text":"ship\u001b[31mit","verb":"stop"}`,
		"one over the bound": oversize,
	} {
		t.Run(name, func(t *testing.T) {
			f := answersFixture(t, "cdt-871", "CDT-871", "BC5", "plan-approve", 0)
			before := rowCount(t, f.eng, "cdt-871")
			status, raw := answerRequest(t, f.srv, "cdt-871", body)
			if status != http.StatusBadRequest {
				t.Fatalf("POST answer = %d %s, want the typed 400", status, raw)
			}
			if after := rowCount(t, f.eng, "cdt-871"); after != before {
				t.Errorf("the refusal journaled %d rows, want none", after-before)
			}
			if lines := seamArgv(t, f.cardLog); len(lines) != 0 {
				t.Errorf("the refusal wrote a card: %v", lines)
			}
			if frames := f.agent.steered(); len(frames) != 0 {
				t.Errorf("the refusal steered the run: %v", frames)
			}
			if got := stateName(t, f.eng, "cdt-871"); got != "halted:workflow_halt" {
				t.Errorf("after the refusal the run is %s, want the park it came in on", got)
			}
		})
	}
}

// AC4: the writer's bound is 1000 characters, and chiefd accepts exactly that
// many. The boundary answers 202 with the card, so the pre-check refuses the
// writer's refusals and nothing the writer takes.
func TestAnswerAcceptsARulingOfExactlyTheWritersBound(t *testing.T) {
	f := answersFixture(t, "cdt-871", "CDT-871", "BC5", "plan-approve", 0)
	status, raw := answerRequest(t, f.srv, "cdt-871",
		`{"text":"`+strings.Repeat("a", 1000)+`","verb":"resume"}`)
	if status != http.StatusAccepted {
		t.Fatalf("POST a 1000-character answer = %d %s, want 202", status, raw)
	}
	if lines := seamArgv(t, f.cardLog); len(lines) == 0 {
		t.Error("the accepted answer wrote no card")
	}
}

// writerGuard reads one guard off the card writer's shipped bytes and fails
// closed when it is gone: an absent guard leaves chief's copied constant
// unpinned, which is the divergence the pin exists to catch.
func writerGuard(t *testing.T, src, expr, what string) string {
	t.Helper()
	m := regexp.MustCompile(expr).FindStringSubmatch(src)
	if m == nil {
		t.Fatalf("the card writer ships no %s (skills/autopilot/append-card.sh): chief's copy is unpinned (CDT-871 AC4)",
			what)
	}
	return m[1]
}

// expandGuardChars expands the body of a shell `[!…]` guard — ranges included —
// into the set of characters it names. A `case` pattern `[!BODY]` matches any
// character OUTSIDE that set, so the set the body names is the admitted one.
func expandGuardChars(body string) map[rune]bool {
	set := map[rune]bool{}
	rs := []rune(body)
	for i := 0; i < len(rs); i++ {
		if i+2 < len(rs) && rs[i+1] == '-' {
			for r := rs[i]; r <= rs[i+2]; r++ {
				set[r] = true
			}
			i += 2
			continue
		}
		set[rs[i]] = true
	}
	return set
}

// AC4 (Copy-extract, SPEC-003): chief's answer law is a copy of the card
// writer's own input law, and the two runtimes share no code body a helper
// could own — the writer is bash (`case` arms, a glob guard, a `[ -le ]` test),
// this reader is Go. So the copy is pinned by test the way the halt sentence is
// (cmd/chiefd/web_test.go
// TestTheCardQuestionSentenceHasOneFormatReadByTwoRuntimes): the writer's shipped
// bytes are parsed and compared against cardWorkflows, cardGates,
// cardTicketIDPattern, and cardRationaleMaxChars. A writer change — a new
// workflow, a new gate, a wider ticket charset, a moved bound — fails here before
// chiefd answers with a law that would strand the card.
func TestTheAnswersInputLawIsTheCardWritersOwnInputLaw(t *testing.T) {
	path := filepath.Join("..", "..", "skills", "autopilot", "append-card.sh")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the card writer is unreadable at %s: %v", path, err)
	}
	src := string(raw)

	for name, set := range map[string][]string{
		"WORKFLOW": cardWorkflows,
		"GATE":     cardGates,
	} {
		arm := writerGuard(t, src,
			`(?m)^case "\$`+name+`" in\n[ \t]*([^()\n]+)\) ;;$`,
			strings.ToLower(name)+"'s accepted enum arm")
		if got := strings.Split(arm, "|"); strings.Join(got, "|") != strings.Join(set, "|") {
			t.Errorf("the %s enum diverged: the writer accepts %q, chief accepts %q (CDT-871 AC4)",
				name, arm, strings.Join(set, "|"))
		}
		// The writer's own refusal message names the same closed set, so the
		// enum cannot drift into an arm nobody reads.
		msg := writerGuard(t, src,
			`invalid `+strings.ToLower(name)+` '\$`+name+`' \(expected ([^)]+)\)`,
			strings.ToLower(name)+" enum's refusal message")
		if msg != strings.Join(set, "|") {
			t.Errorf("the writer's %s refusal message names %q, chief's enum is %q (CDT-871 AC4)",
				name, msg, strings.Join(set, "|"))
		}
	}

	// The ticket id: the writer's guard refuses a charset; chief's pattern admits
	// one. The two laws must admit exactly the same characters, and the writer's
	// own message states chief's pattern verbatim.
	guard := writerGuard(t, src, `case "\$TICKET_ID" in \*(\[[^]]*\])\*\)`,
		"ticket-id charset guard")
	if !strings.HasPrefix(guard, "[!") || !strings.HasSuffix(guard, "]") {
		t.Fatalf("the writer's ticket-id guard is not a refused-charset guard: %s", guard)
	}
	// `[!BODY]` matches any character OUTSIDE BODY, so BODY is the admitted set.
	admitted := expandGuardChars(strings.TrimSuffix(strings.TrimPrefix(guard, "[!"), "]"))
	for r := rune(0x20); r <= 0x7e; r++ {
		if writerAdmits := admitted[r]; writerAdmits != cardTicketIDPattern.MatchString(string(r)) {
			t.Errorf("the ticket-id law diverged at %q: the writer %s it, chief %s it (CDT-871 AC4)",
				string(r), map[bool]string{true: "admits", false: "refuses"}[writerAdmits],
				map[bool]string{true: "admits", false: "refuses"}[cardTicketIDPattern.MatchString(string(r))])
		}
	}
	if p := writerGuard(t, src, `ticket_id must match (\^\[[^]]*\]\+\$)`,
		"ticket-id pattern in the writer's message"); p != cardTicketIDPattern.String() {
		t.Errorf("the ticket-id pattern diverged: the writer states %q, chief matches %q (CDT-871 AC4)",
			p, cardTicketIDPattern.String())
	}
	if !strings.Contains(src, `[ -z "$TICKET_ID" ]`) {
		t.Error(`the writer ships no non-empty ticket_id guard: chief's pattern admits the empty id (CDT-871 AC4)`)
	}

	// The rationale: the writer's bound and chief's bound are one number, and the
	// writer's refusal message and one-line guard carry the same law chief's
	// validateAnswerRuling applies.
	bound := writerGuard(t, src, `\[ "\$\{#RATIONALE\}" -le ([0-9]+) \]`,
		"rationale length bound")
	if bound != strconv.Itoa(cardRationaleMaxChars) {
		t.Errorf("the rationale bound diverged: the writer refuses over %s, chief over %d (CDT-871 AC4)",
			bound, cardRationaleMaxChars)
	}
	if msg := writerGuard(t, src, `rationale exceeds ([0-9]+) characters`,
		"rationale bound in the writer's message"); msg != strconv.Itoa(cardRationaleMaxChars) {
		t.Errorf("the writer's rationale message names %s characters, chief's bound is %d (CDT-871 AC4)",
			msg, cardRationaleMaxChars)
	}
	if !strings.Contains(src, `[[ "$RATIONALE" =~ [[:cntrl:]] ]]`) {
		t.Error("the writer ships no one-line rationale guard: chief's one-line rule is unpinned (CDT-871 AC4)")
	}
}

// AC4 (rework): a halt whose own served fields the card writer would refuse is
// not answerable. The gate's closed enum rides EVERY verb (rework and stop ride
// a card too, so a gate outside it strands the answer at the writer), as do the
// workflow's enum and the ticket id's charset. Each answers the typed 409 with
// nothing written.
func TestAnswerRefusesAHaltTheCardWriterCannotCard(t *testing.T) {
	for name, seed := range map[string]func(*testing.T, *journal.Engine){
		"a gate outside the writer's enum": func(t *testing.T, eng *journal.Engine) {
			seedCardHalt(t, eng, "cdt-871", "CDT-871", "BC5", "standup",
				"the standup asks")
		},
		"a workflow outside the writer's enum": func(t *testing.T, eng *journal.Engine) {
			seedCardHaltWorkflow(t, eng, "cdt-871", "CDT-871", "BC5", "plan-approve",
				"the gate asks", "spike")
		},
		"a ticket outside the writer's id": func(t *testing.T, eng *journal.Engine) {
			seedCardHalt(t, eng, "cdt-871", "CDT/871", "BC5", "plan-approve",
				"the gate asks")
		},
	} {
		t.Run(name, func(t *testing.T) {
			eng := newEngine(t)
			seed(t, eng)
			ag := &answerAgent{}
			pluginRoot, cardLog := plantSeamScripts(t, nil)
			plantArgvSeam(t, pluginRoot, "skills/autopilot/append-card.sh", 0, cardLog)
			c := newAnswerChief(t, eng, ag, pluginRoot)
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)
			before := rowCount(t, eng, "cdt-871")
			for _, verb := range []string{"resume", "rework", "stop"} {
				status, raw := answerRequest(t, srv, "cdt-871",
					`{"text":"the ruling","verb":"`+verb+`"}`)
				if status != http.StatusConflict {
					t.Fatalf("POST the %s verb = %d %s, want the typed 409",
						verb, status, raw)
				}
			}
			if after := rowCount(t, eng, "cdt-871"); after != before {
				t.Errorf("the refusals journaled %d rows, want none", after-before)
			}
			if lines := seamArgv(t, cardLog); len(lines) != 0 {
				t.Errorf("the refusals wrote a card: %v", lines)
			}
			if frames := ag.steered(); len(frames) != 0 {
				t.Errorf("the refusals steered the run: %v", frames)
			}
		})
	}
}

// AC4 (rework): the refusal path writes NO journal row — not even the title row
// the board's own serve backfills. An untitled running run whose ticket resolves
// to a titled store item answers the typed 409 with the journal untouched; the
// page read that follows lands that one row, which proves the refusal read is the
// read that skipped the write.
func TestAnswerRefusalWritesNoTitleRowForAnUntitledRun(t *testing.T) {
	eng := newEngine(t)
	phaseSeedRun(t, eng, "cdt-871-untitled", "CDT-871", "running")
	plantTicketH1(t, "CDT-871", "", "Chief answers a halt in place")
	ag := &answerAgent{}
	c := newAnswerChief(t, eng, ag, "")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	before := rowCount(t, eng, "cdt-871-untitled")
	status, raw := answerRequest(t, srv, "cdt-871-untitled",
		`{"text":"go on","verb":"resume"}`)
	if status != http.StatusConflict {
		t.Fatalf("POST answer on the running run = %d %s, want the typed 409",
			status, raw)
	}
	if after := rowCount(t, eng, "cdt-871-untitled"); after != before {
		t.Errorf("the refusal journaled %d rows, want none — the title backfill "+
			"rode the refusal read", after-before)
	}
	if frames := ag.steered(); len(frames) != 0 {
		t.Errorf("the refusal steered the run: %v", frames)
	}
	// The non-writing read answers the identical row: it names the title the
	// store holds, with nothing appended.
	rs, err := c.runReadOnly(context.Background(), "cdt-871-untitled")
	if err != nil {
		t.Fatal(err)
	}
	if rs.Title != "Chief answers a halt in place" {
		t.Errorf("the non-writing read titles the run %q, want the store's H1", rs.Title)
	}
	if after := rowCount(t, eng, "cdt-871-untitled"); after != before {
		t.Errorf("the non-writing read journaled %d rows, want none", after-before)
	}
	// The page's own read is the writer: this serve lands the one title row.
	if _, body := getStatus(t, srv, "/v1/runs/cdt-871-untitled"); !strings.Contains(
		string(body), "Chief answers a halt in place") {
		t.Errorf("the page read serves no title from the store\nbody: %s", body)
	}
	if after := rowCount(t, eng, "cdt-871-untitled"); after != before+1 {
		t.Errorf("the page read landed %d rows, want exactly the one title row",
			after-before)
	}
}

// AC7: /v1/halts keeps its shipped shape. The only change this ticket makes to
// the halt report is the ADDITIVE blocking_condition key (omitempty), so every
// key the surface shipped stays with its name and its reading: a halt no card
// wrote answers the pre-CDT-871 key set exactly, and a card halt answers that set
// plus the three parsed fields — gate and rationale shipped, blocking_condition
// added. A watcher that decodes the shipped shape keeps decoding it; the card
// itself rides the two run reads (AC2), which is where the page reads it.
func TestHaltsSurfaceKeepsItsShapeWithTheAdditiveField(t *testing.T) {
	eng := newEngine(t)
	seedCardHalt(t, eng, "cdt-871", "CDT-871", "BC5", "plan-approve",
		"the gate needs your ruling")
	seedHaltedRun(t, eng, "cdt-871-quiet", "CDT-871", run.ReasonStalled,
		"no progress in 3600s")
	seedAskRun(t, eng, "cdt-883", "CDT-883", probeAsk(t))
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt-871"},
		&fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	status, raw := getStatus(t, srv, "/v1/halts")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/halts = %d %s, want 200", status, raw)
	}
	var doc struct {
		Halts []map[string]json.RawMessage `json:"halts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	keys := map[string][]string{}
	for _, h := range doc.Halts {
		var ids struct {
			RunID string `json:"run_id"`
		}
		_ = json.Unmarshal(h["run_id"], &ids.RunID)
		var out []string
		for k := range h {
			out = append(out, k)
		}
		sort.Strings(out)
		keys[ids.RunID] = out
	}
	shipped := []string{"detail", "notified", "reason", "retry_budget",
		"retry_remaining", "run_id", "seq", "ts"}
	card := append(append([]string{}, shipped...),
		"blocking_condition", "gate", "rationale")
	sort.Strings(card)
	// SPEC-059 ### CDT-883 AC1: a parked question adds exactly one key — the ask
	// payload the Needs-you card prints — and keeps every shipped one.
	askRow := append(append([]string{}, shipped...), "ask")
	sort.Strings(askRow)
	for name, want := range map[string][]string{
		"cdt-871-quiet": shipped,
		"cdt-871":       card,
		"cdt-883":       askRow,
	} {
		got, ok := keys[name]
		if !ok {
			t.Errorf("the halts list names no %s\nbody: %s", name, raw)
			continue
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("the halts row for %s answers keys %v, want %v", name, got, want)
		}
	}
}
