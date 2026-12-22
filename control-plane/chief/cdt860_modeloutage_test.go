package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-860 AC6: the model-outage ladder. The model server is a fake
// HTTP server on an ephemeral port, the model config is a fixture home the
// transcript seam points at, and the clock is injected — so the 60 s probe
// cadence and the 30-minute outage bound are pinned with no sleeping, no live
// chiefd, and no real model server.

// cdt860ModelHome plants a fixture host home whose model config maps one token
// to one base URL, and points the transcript seam at it.
func cdt860ModelHome(t *testing.T, token, base string) {
	t.Helper()
	home := t.TempDir()
	useTranscriptRoots(t, home, filepath.Join(home, "repo"))
	writeFile(t, filepath.Join(home, ".grok", "config.toml"),
		"[model.\""+token+"\"]\nmodel = \""+token+"\"\nbase_url = \""+base+"\"\n")
}

// cdt860OutageRun seeds one running run whose model token is the one the fixture
// home maps, on the test's clock.
func cdt860OutageRun(t *testing.T, eng *journal.Engine, runID, model string,
	at time.Time) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Now = func() time.Time { return at }
	token, err := m.Claim(ctx, "node-agent-1", runID, "orchestrate", model)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, "node-agent-1", token, model); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
}

// cdt860ProbeRecorder is a fake model server: it answers one scripted pair and
// records every request it receives.
type cdt860ProbeRecorder struct {
	mu       sync.Mutex
	requests []string
	listCode int
	listBody string
	health   string
}

func (r *cdt860ProbeRecorder) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests = append(r.requests, req.Method+" "+req.URL.Path)
		switch req.URL.Path {
		case "/v1/models":
			code := r.listCode
			if code == 0 {
				code = http.StatusOK
			}
			body := r.listBody
			if body == "" {
				body = `{"object":"list","data":[{"id":"test-slug"}]}`
			}
			w.WriteHeader(code)
			fmt.Fprint(w, body)
		case "/health":
			body := r.health
			if body == "" {
				body = `{"status":"ok","loaded":null,"locked":null,"crashes":0}`
			}
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, body)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (r *cdt860ProbeRecorder) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

// AC6: the probe is read-only — the model list and the health read, two GETs,
// nothing else. It never calls the route the outage text names.
func TestModelProbeSendsOnlyReadRequests(t *testing.T) {
	rec := &cdt860ProbeRecorder{}
	srv := rec.server(t)

	answer := httpModelProbe(context.Background(), srv.URL+"/v1")
	if !answer.Up {
		t.Fatalf("a server that answers the model list reads down: %s", answer.Detail)
	}
	for _, want := range []string{"GET /v1/models", "GET /health"} {
		if !strings.Contains(strings.Join(rec.seen(), ","), want) {
			t.Errorf("the probe sent no %q: %v", want, rec.seen())
		}
	}

	// The outage the live runs name: the model list refuses, and the health read
	// carries a locked pin.
	rec.mu.Lock()
	rec.listCode = http.StatusConflict
	rec.listBody = `{"error":{"message":"locked: no model may load (unloaded state pinned); ` +
		`POST /unlock to switch models"}}`
	rec.health = `{"status":"ok","loaded":null,"locked":"unloaded state pinned","crashes":0}`
	rec.mu.Unlock()

	down := httpModelProbe(context.Background(), srv.URL+"/v1")
	if down.Up {
		t.Error("a refused model list reads up: the outage ladder would never fire")
	}
	if !strings.Contains(down.Detail, "locked") {
		t.Errorf("the outage detail = %q, want the server's own locked text", down.Detail)
	}
	for _, r := range rec.seen() {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("the probe sent the write request %q: the probe is read-only (AC6)", r)
		}
		if strings.Contains(strings.ToUpper(r), "UNLOCK") {
			t.Errorf("the probe touched the unlock route: %q", r)
		}
	}
}

// AC6: a server that refuses parks the run on the ladder with one waiting row —
// no halt, no state change, no budget — on the 60 s cadence, and a server that
// answers again lands the resumed row.
func TestModelOutageParksTheRunAndResumesWhenTheServerAnswers(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-860-OUTAGE"
	const model = "local-llama/test-slug"
	rec := &cdt860ProbeRecorder{
		listCode: http.StatusConflict,
		listBody: `{"error":{"message":"locked: no model may load (unloaded state pinned)"}}`,
		health:   `{"status":"ok","locked":"unloaded state pinned"}`,
	}
	srv := rec.server(t)
	cdt860ModelHome(t, model, srv.URL+"/v1")
	at := cdt859Stamp(0)
	cdt860OutageRun(t, eng, runID, model, at)

	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Now = func() time.Time { return at }
	probes := 0
	c.ModelProbe = func(ctx context.Context, base string) ModelAnswer {
		probes++
		return httpModelProbe(ctx, base)
	}
	ctx := context.Background()

	found, err := c.ScanModelOutage(ctx)
	if err != nil {
		t.Fatalf("ScanModelOutage: %v", err)
	}
	if len(found) != 1 || found[0].Step != stepWaitingModel {
		t.Fatalf("the outage pass = %+v, want the one waiting_model step", found)
	}
	if found[0].Base != srv.URL+"/v1" {
		t.Errorf("the probe rode base %q, want the fixture home's base_url", found[0].Base)
	}
	if probes != 1 {
		t.Errorf("the first pass made %d probes, want one", probes)
	}

	// The cadence: a tick inside the interval reuses the last answer.
	at = at.Add(time.Second)
	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatal(err)
	}
	if probes != 1 {
		t.Errorf("a tick inside the %s interval made %d probes", DefaultModelProbeInterval, probes)
	}
	at = at.Add(DefaultModelProbeInterval)
	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatal(err)
	}
	if probes != 2 {
		t.Errorf("a tick past the interval made %d probes, want the second", probes)
	}

	// The run took no halt, spent no budget, and is served waiting.
	st := stateOfRun(t, eng, runID)
	if st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want the run still running on the outage", st.Name())
	}
	if st.Halt != nil {
		t.Errorf("the outage landed a halt: %+v", st.Halt)
	}
	rows := recoveryRowsOf(t, eng, runID)
	if len(rows) != 1 || rows[0].Step != stepWaitingModel {
		t.Fatalf("the record carries %+v, want the one waiting row", rows)
	}
	srv2 := httptest.NewServer(c.Handler())
	t.Cleanup(srv2.Close)
	checks := string(get(t, srv2, "/v1/checks"))
	if !strings.Contains(checks, `"waiting_model":true`) {
		t.Errorf("GET /v1/checks carries no waiting_model: %s", checks)
	}
	body := string(get(t, srv2, "/v1/runs/"+runID))
	if !strings.Contains(body, `"waiting_model":true`) {
		t.Errorf("GET /v1/runs/{run} carries no waiting_model: %s", body)
	}

	// The server answers again: the ladder lands its resumed row and the waiting
	// reading clears.
	rec.mu.Lock()
	rec.listCode = http.StatusOK
	rec.listBody = `{"object":"list","data":[{"id":"test-slug"}]}`
	rec.health = `{"status":"ok","loaded":"test-slug","locked":null,"crashes":0}`
	rec.mu.Unlock()
	at = at.Add(DefaultModelProbeInterval)
	found, err = c.ScanModelOutage(ctx)
	if err != nil {
		t.Fatalf("the answer pass: %v", err)
	}
	if len(found) != 1 || found[0].Step != stepResumed || found[0].Waiting {
		t.Fatalf("the answer pass = %+v, want the resumed step and no wait", found)
	}
	rows = recoveryRowsOf(t, eng, runID)
	if len(rows) != 2 || rows[1].Step != stepResumed {
		t.Fatalf("the record carries %+v, want the waiting row and the resumed row", rows)
	}
	if got := string(get(t, srv2, "/v1/checks")); strings.Contains(got,
		`"waiting_model":true`) {
		t.Errorf("the answer left the waiting reading: %s", got)
	}
}

// AC6: an outage the bound passes asks the operator once, and the answer that
// comes late closes it.
func TestModelOutageAsksTheOperatorAtTheBound(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-860-ASK"
	const model = "local-llama/test-slug"
	rec := &cdt860ProbeRecorder{
		listCode: http.StatusConflict,
		listBody: `{"error":{"message":"locked: no model may load"}}`,
		health:   `{"status":"ok","locked":"unloaded state pinned"}`,
	}
	srv := rec.server(t)
	cdt860ModelHome(t, model, srv.URL+"/v1")
	at := cdt859Stamp(0)
	cdt860OutageRun(t, eng, runID, model, at)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Now = func() time.Time { return at }
	ctx := context.Background()

	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatal(err)
	}
	// Inside the bound: the wait continues and no question is asked.
	at = at.Add(DefaultModelOutageAsk - time.Minute)
	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatal(err)
	}
	if rows := recoveryRowsOf(t, eng, runID); len(rows) != 1 {
		t.Fatalf("the record carries %+v inside the bound, want the one waiting row", rows)
	}
	// Past the bound: one question row, served as the operator's.
	at = at.Add(2 * time.Minute)
	found, err := c.ScanModelOutage(ctx)
	if err != nil {
		t.Fatalf("the bound's pass: %v", err)
	}
	if len(found) != 1 || found[0].Step != stepQuestion {
		t.Fatalf("the bound's pass = %+v, want the question step", found)
	}
	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatal(err)
	}
	rows := recoveryRowsOf(t, eng, runID)
	questions := 0
	for _, r := range rows {
		if r.Step == stepQuestion {
			questions++
		}
	}
	if questions != 1 {
		t.Errorf("the outage asked %d questions, want one per outage", questions)
	}
	api := httptest.NewServer(c.Handler())
	t.Cleanup(api.Close)
	body := string(get(t, api, "/v1/runs/"+runID))
	for _, want := range []string{`"needs_operator":true`, `"operator_question"`,
		RecoveryQuestionText(LadderModelOutage)} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /v1/runs/{run} carries no %s: %s", want, body)
		}
	}

	// The answer arrives late: the ladder resumes and the question is over — the
	// resumed row is durable record progress newer than the ask.
	rec.mu.Lock()
	rec.listCode = http.StatusOK
	rec.listBody = `{"object":"list","data":[{"id":"test-slug"}]}`
	rec.health = `{"status":"ok","locked":null}`
	rec.mu.Unlock()
	at = at.Add(DefaultModelProbeInterval)
	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatalf("the late answer: %v", err)
	}
	body = string(get(t, api, "/v1/runs/"+runID))
	// needs_operator can stand on its own quiet clock; the ladder's own question
	// is what the resumed row retires.
	if strings.Contains(body, `"operator_question"`) {
		t.Errorf("the late answer left the operator question standing: %s", body)
	}
	if strings.Contains(body, `"waiting_model":true`) {
		t.Errorf("the late answer left the waiting reading: %s", body)
	}
}

// AC6's fail-closed arms: a model server chiefd cannot resolve, and a probe that
// answers nothing readable, name no outage — the run keeps every reading it had.
func TestModelOutageFailsClosedOnAnUnreadableProbe(t *testing.T) {
	// No host model config for the run's token.
	t.Run("no resolvable server", func(t *testing.T) {
		eng := newEngine(t)
		const runID = "CDT-860-NOBASE"
		home := t.TempDir()
		useTranscriptRoots(t, home, filepath.Join(home, "repo"))
		at := cdt859Stamp(0)
		cdt860OutageRun(t, eng, runID, "local-llama/absent-slug", at)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		c.Now = func() time.Time { return at }
		c.ModelProbe = func(context.Context, string) ModelAnswer {
			t.Error("the probe ran for a server chiefd cannot resolve")
			return ModelAnswer{Up: false, Detail: "unreachable"}
		}
		found, err := c.ScanModelOutage(context.Background())
		if err != nil {
			t.Fatalf("ScanModelOutage: %v", err)
		}
		if len(found) != 1 || found[0].Reason == "" || found[0].Step != "" {
			t.Fatalf("the unresolvable arm = %+v, want a reason and no step", found)
		}
		if rows := recoveryRowsOf(t, eng, runID); len(rows) != 0 {
			t.Errorf("the unresolvable arm journaled %+v, want no outage row", rows)
		}
	})

	// A server whose health read answers nothing readable is an unknown, and an
	// unknown is no outage.
	t.Run("an unresolvable base_url", func(t *testing.T) {
		eng := newEngine(t)
		const runID = "CDT-860-BADBASE"
		const model = "local-llama/test-slug"
		cdt860ModelHome(t, model, "not-a-url")
		at := cdt859Stamp(0)
		cdt860OutageRun(t, eng, runID, model, at)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		c.Now = func() time.Time { return at }
		found, err := c.ScanModelOutage(context.Background())
		if err != nil {
			t.Fatalf("ScanModelOutage: %v", err)
		}
		if len(found) != 1 || found[0].Step != "" {
			t.Fatalf("the unreadable base arm = %+v, want no step", found)
		}
		if rows := recoveryRowsOf(t, eng, runID); len(rows) != 0 {
			t.Errorf("the unreadable base journaled %+v, want no outage row", rows)
		}
	})
}

// SCOPE-Q-1: the model server the run rides is resolved from the host's own
// config — the token's base_url, then the provider half's — and nothing else.
func TestModelServerBaseReadsTheHostConfig(t *testing.T) {
	home := t.TempDir()
	useTranscriptRoots(t, home, filepath.Join(home, "repo"))
	writeFile(t, filepath.Join(home, ".grok", "config.toml"),
		`[model."other/slug"]
base_url = "http://127.0.0.1:9999/v1"

[model."local-llama/test-slug"]
model = "local-llama/test-slug"
base_url = "http://127.0.0.1:9234/v1"
`)
	writeFile(t, filepath.Join(home, ".grok", "providers.json"),
		`{"spark-tf":{"base_url":"http://127.0.0.1:9236/v1"}}`)

	for _, tc := range []struct{ model, want string }{
		{"local-llama/test-slug", "http://127.0.0.1:9234/v1"},
		{"spark-tf/other-slug", "http://127.0.0.1:9236/v1"},
	} {
		got, err := modelServerBase(tc.model)
		if err != nil || got != tc.want {
			t.Errorf("modelServerBase(%q) = %q (%v), want %q", tc.model, got, err, tc.want)
		}
	}
	for _, model := range []string{"", "unknown/slug", "no-provider"} {
		if got, err := modelServerBase(model); err == nil {
			t.Errorf("modelServerBase(%q) = %q, want the fail-closed error", model, got)
		}
	}
	// A non-http base_url is no model server.
	writeFile(t, filepath.Join(home, ".grok", "providers.json"),
		`{"unixprov":{"base_url":"unix:///run/sock"}}`)
	if got, err := modelServerBase("unixprov/slug"); err == nil {
		t.Errorf("modelServerBase resolved %q: only an http(s) server is probeable", got)
	}
}

// The outage question clears only on durable progress: the probe's cadence and a
// heartbeat never clear it (SCOPE-Q-3).
func TestModelOutageQuestionOutlivesAHeartbeat(t *testing.T) {
	eng := newEngineWideStall(t)
	const runID = "CDT-860-Q-HB"
	episode := journal.FormatTS(cdt859Stamp(0))
	m := run.New(eng, runID)
	m.Now = func() time.Time { return cdt859Stamp(0) }
	ctx := context.Background()
	token, err := m.Claim(ctx, "node-agent-1", runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "node-agent-1", token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Now = func() time.Time { return cdt859Stamp(0) }
	req := RecoveryStepRequest{Ladder: LadderModelOutage, Step: stepQuestion,
		Episode: episode, Outcome: "asked", Detail: RecoveryQuestionText(LadderModelOutage)}
	if _, landed, reason, err := c.advanceRecoveryStep(ctx, stateOfRun(t, eng, runID), req, nil); !landed {
		t.Fatalf("the outage question was refused: %q (err=%v)", reason, err)
	}
	rs := cdt860Served(t, c)[runID]
	if !rs.NeedsOperator || rs.OperatorQuestion == "" {
		t.Fatalf("the outage question serves %+v, want needs_operator with its sentence", rs)
	}
	if err := m.Heartbeat(ctx, "node-agent-1", token); err != nil {
		t.Fatal(err)
	}
	if rs = cdt860Served(t, c)[runID]; !rs.NeedsOperator {
		t.Error("a heartbeat cleared the outage question (SCOPE-Q-3)")
	}
	// The outage's own resumed row is the progress that ends it.
	resume := RecoveryStepRequest{Ladder: LadderModelOutage, Step: stepResumed,
		Episode: episode, Outcome: "answered", Detail: "GET /v1/models: 200"}
	if _, landed, reason, err := c.advanceRecoveryStep(ctx, stateOfRun(t, eng, runID), resume, nil); !landed {
		t.Fatalf("the resumed step was refused: %q (err=%v)", reason, err)
	}
	if rs = cdt860Served(t, c)[runID]; rs.NeedsOperator || rs.OperatorQuestion != "" {
		t.Errorf("the server's answer left the question standing: %+v", rs)
	}
	// The row the ladder wrote is the record: the outage's whole walk is readable.
	var kinds []string
	for _, r := range recoveryRowsOf(t, eng, runID) {
		kinds = append(kinds, r.Step)
	}
	raw, _ := json.Marshal(kinds)
	if string(raw) != `["question","resumed"]` {
		t.Errorf("the record carries %s, want the question then the answer", raw)
	}
}

// AC6's outage is one episode, not a window: the 30-minute bound is measured
// from the first `waiting_model` row, so a server that stays down for hours is
// waited out as one outage and the operator is asked once for it. A walk that
// re-keyed the episode when its newest step stopped being a wait — which is what
// the question step does — re-armed the bound every window and asked again.
func TestModelOutageAsksOnceOverContinuousOutage(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-860-ONCE"
	const model = "local-llama/test-slug"
	rec := &cdt860ProbeRecorder{
		listCode: http.StatusConflict,
		listBody: `{"error":{"message":"locked: no model may load"}}`,
		health:   `{"status":"ok","locked":"unloaded state pinned"}`,
	}
	srv := rec.server(t)
	cdt860ModelHome(t, model, srv.URL+"/v1")
	at := cdt859Stamp(0)
	cdt860OutageRun(t, eng, runID, model, at)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Now = func() time.Time { return at }
	ctx := context.Background()

	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatalf("the outage opens: %v", err)
	}
	opened := journal.FormatTS(at)
	// One continuous outage, walked minute by minute for 90 minutes: every tick
	// of the probe's cadence, across two full 30-minute bounds.
	for minute := 1; minute <= 90; minute++ {
		at = at.Add(time.Minute)
		if _, err := c.ScanModelOutage(ctx); err != nil {
			t.Fatalf("the outage at minute %d: %v", minute, err)
		}
	}

	var episodes []string
	asks, waits := 0, 0
	for _, r := range recoveryRowsOf(t, eng, runID) {
		episodes = append(episodes, r.Episode)
		switch r.Step {
		case stepQuestion:
			asks++
		case stepWaitingModel:
			waits++
		}
	}
	if asks != 1 {
		t.Errorf("a 90-minute outage asked %d operator questions, want one", asks)
	}
	if waits != 1 {
		t.Errorf("a 90-minute outage journalled %d waiting rows, want one", waits)
	}
	for _, e := range episodes {
		if e != opened {
			t.Fatalf("the outage re-keyed its episode to %s, want the stamp it "+
				"opened at (%s): %v", e, opened, episodes)
		}
	}
	if rs := cdt860Served(t, c)[runID]; !rs.NeedsOperator || rs.OperatorQuestion == "" {
		t.Errorf("the outage that asked serves %+v, wants the operator's question", rs)
	}
}

// AC6: the served `waiting_model` reading stands for as long as the run waits.
// The question is one step OF the outage, so the reading stays armed at the tick
// that asks and on every tick after it — the ladder's `resumed` row is what
// retires it, because asking the operator ends the ask and not the outage.
func TestWaitingModelServesThroughQuestion(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-860-ARMED"
	const model = "local-llama/test-slug"
	rec := &cdt860ProbeRecorder{
		listCode: http.StatusConflict,
		listBody: `{"error":{"message":"locked: no model may load"}}`,
		health:   `{"status":"ok","locked":"unloaded state pinned"}`,
	}
	srv := rec.server(t)
	cdt860ModelHome(t, model, srv.URL+"/v1")
	at := cdt859Stamp(0)
	cdt860OutageRun(t, eng, runID, model, at)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Now = func() time.Time { return at }
	ctx := context.Background()
	api := httptest.NewServer(c.Handler())
	t.Cleanup(api.Close)

	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatalf("the outage opens: %v", err)
	}
	at = at.Add(DefaultModelOutageAsk - time.Minute)
	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatalf("the outage inside its bound: %v", err)
	}
	if rs := cdt860Served(t, c)[runID]; !rs.WaitingModel {
		t.Fatalf("the run inside the bound serves %+v, wants waiting_model", rs)
	}

	// The bound's tick: the ladder asks the operator, and the run keeps waiting.
	at = at.Add(2 * time.Minute)
	found, err := c.ScanModelOutage(ctx)
	if err != nil {
		t.Fatalf("the bound's pass: %v", err)
	}
	if len(found) != 1 || found[0].Step != stepQuestion || !found[0].Waiting {
		t.Fatalf("the bound's pass = %+v, want the question step and the wait", found)
	}
	cdt860AssertWaiting(t, c, api, runID, "the tick that asked")

	// Every later tick of the same outage, with the server still down.
	for minute := 1; minute <= 20; minute++ {
		at = at.Add(time.Minute)
		if _, err := c.ScanModelOutage(ctx); err != nil {
			t.Fatalf("the outage %d minutes past the ask: %v", minute, err)
		}
	}
	cdt860AssertWaiting(t, c, api, runID, "20 minutes past the ask")

	// The probe answers: that is the reading's end.
	rec.mu.Lock()
	rec.listCode = http.StatusOK
	rec.listBody = `{"object":"list","data":[{"id":"test-slug"}]}`
	rec.health = `{"status":"ok","loaded":"test-slug","locked":null,"crashes":0}`
	rec.mu.Unlock()
	at = at.Add(DefaultModelProbeInterval)
	if _, err := c.ScanModelOutage(ctx); err != nil {
		t.Fatalf("the answer pass: %v", err)
	}
	if rs := cdt860Served(t, c)[runID]; rs.WaitingModel {
		t.Errorf("the server's answer left waiting_model standing: %+v", rs)
	}
	if got := string(get(t, api, "/v1/checks")); strings.Contains(got, `"waiting_model":true`) {
		t.Errorf("the server's answer left the board waiting: %s", got)
	}
}

// cdt860AssertWaiting pins the AC6 reading on both served surfaces: the run
// status the board rides, and GET /v1/checks.
func cdt860AssertWaiting(t *testing.T, c *Chief, api *httptest.Server, runID, at string) {
	t.Helper()
	if rs := cdt860Served(t, c)[runID]; !rs.WaitingModel {
		t.Errorf("the run %s serves %+v, wants waiting_model", at, rs)
	}
	if got := string(get(t, api, "/v1/checks")); !strings.Contains(got, `"waiting_model":true`) {
		t.Errorf("GET /v1/checks %s carries no waiting_model: %s", at, got)
	}
	if got := string(get(t, api, "/v1/runs/"+runID)); !strings.Contains(got, `"waiting_model":true`) {
		t.Errorf("GET /v1/runs/{run} %s carries no waiting_model: %s", at, got)
	}
}
