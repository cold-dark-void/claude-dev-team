package chief

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// apiCorrection is one entry of the served corrections queue — the reading
// surface SPEC-044 ### CDT-828 AC2 names: RunStatus.corrections on
// GET /v1/runs and GET /v1/runs/{runID}.
type apiCorrection struct {
	Seq      int64  `json:"seq"`
	Number   int    `json:"n"`
	Message  string `json:"message"`
	State    string `json:"state"`
	At       string `json:"at"`
	QueuedTS string `json:"queued_ts"`
	Error    string `json:"error"`
	// Acknowledged is the additive CDT-888 reading: the operator acknowledged
	// this correction (SPEC-045 ### CDT-888 AC4) while state keeps its value.
	Acknowledged bool `json:"acknowledged"`
	// Open is the additive CDT-888 cleared flag: the correction still asks the
	// operator (SPEC-045 ### CDT-888 AC2/AC4).
	Open bool `json:"open"`
}

// answerSeam is the Grok seam of the CDT-828 AC2 proof: a child that speaks the
// ACP client half, names no tool frame, and answers the correction's own request
// id after a pause — the pause is the window in which the queue reads queued.
type answerSeam struct {
	hostadapter.Client
	script string
}

func (s *answerSeam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = "sh", []string{"-c", s.script}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

// acpAnswerSeamScript is the answering child: the handshake, the session/new
// response, and a running turn that keeps taking tools — the boundary the
// correction waits for. The child reads the premise frame, then the correction,
// echoes the correction, waits answerPause, and answers the correction's own
// request id, the way the host answers a `session/prompt` with the turn's
// stopReason.
const acpToolFrameLine = `{"jsonrpc":"2.0","method":"session/update","params":{` +
	`"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"tool_call"}}}`

const acpAnswerSeamScript = acpHandshakeDrain +
	`printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"sessionId":"` + grokSeamSessionID + `"}}'; ` +
	acpMCPInitAnswer +
	`( while :; do printf '%s\n' '` + acpToolFrameLine + `'; sleep 0.2; done ) & ` +
	`read p; printf '%s\n' "$p" >> "$CDT650_TEST_PREMISE_OUT"; ` +
	acpTurnBeginAnswer +
	`read s; printf '%s' "$s" > "$CDT650_TEST_STEER_OUT"; ` +
	`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
	`sleep 4; ` +
	`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; sleep 20`

// answerPause is the seam child's delay before it answers the correction. The
// queued proof reads inside it: the write alone never closes the pair.
const answerPause = 4 * time.Second

// AC2 end to end: the corrections POST answers the state the verb reached
// (queued), and the detail surface reads the same correction through queued to
// injected with its landing timestamp. The pair closes on the host's answer to
// the frame's own request id — the child names no tool frame, so the write is
// the only other event, and it never closes the pair.
func TestCorrectionStateReadsQueuedThenInjected(t *testing.T) {
	const runID = "grok-cdt-828-state"
	eng := newEngineWideStall(t)
	steerOut := filepath.Join(t.TempDir(), "steered.txt")
	t.Setenv("CDT650_TEST_STEER_OUT", steerOut)
	t.Setenv("CDT650_TEST_PREMISE_OUT", filepath.Join(t.TempDir(), "first-frame.txt"))

	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &answerSeam{
		Client: hostadapter.Client{A: &agent.Agent{Runner: agent.Native{Stderr: io.Discard}}},
		script: acpAnswerSeamScript}},
		WithTickets(&fakeTickets{slug: runID}),
		WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "Queue the correction", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.RunID != runID {
		t.Fatalf("run id = %q, want %q", res.RunID, runID)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if isRunning(t, eng, runID) && runReady(runID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	awaitJournaledSession(t, c, runID)

	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	const message = "the ruling: ship the fix, CDT-828-STATE."
	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+message+`"}`)
	if status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	var posted struct {
		RunID string `json:"run_id"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(body, &posted); err != nil {
		t.Fatal(err)
	}
	if posted.State != CorrectionQueued {
		t.Errorf("POST corrections state = %q, want %q — the verb queues the "+
			"correction, it does not deliver it (SPEC-044 ### CDT-828 AC2)",
			posted.State, CorrectionQueued)
	}

	// Queued on the reading surface, inside the seam's answer pause.
	if got := correctionsOf(t, srv, runID); len(got) != 1 ||
		got[0].State != CorrectionQueued || got[0].At != "" {
		t.Fatalf("corrections right after the POST = %+v, want one queued entry with no landing stamp", got)
	}
	// The queue row carries the frame the adapter encoded for the host, so the
	// reading names the correction inside it.
	if got := correctionsOf(t, srv, runID)[0]; !strings.Contains(got.Message, message) {
		t.Errorf("correction message = %q, want the frame carrying %q", got.Message, message)
	}
	if got := correctionsOf(t, srv, runID)[0]; got.Number != 1 {
		t.Errorf("correction n = %d, want 1 — the run's first correction", got.Number)
	}

	// Injected once the host answers the frame's request id, with the landing
	// stamp of that answer.
	var injected apiCorrection
	by := time.Now().Add(answerPause + 10*time.Second)
	for {
		list := correctionsOf(t, srv, runID)
		if len(list) == 1 && list[0].State == CorrectionInjected {
			injected = list[0]
			break
		}
		if time.Now().After(by) {
			t.Fatalf("the correction never read injected: %+v", list)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if injected.At == "" {
		t.Errorf("injected correction = %+v, want a landing timestamp", injected)
	}
	if injected.QueuedTS == "" || injected.At < injected.QueuedTS {
		t.Errorf("injected correction = %+v, want the landing at or after the queue stamp", injected)
	}
	// The session consumed the frame: the seam child echoed what it read.
	raw, err := os.ReadFile(steerOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), message) {
		t.Errorf("the frame the session read = %q, want the correction %q", raw, message)
	}
}

// correctionsOf reads the served corrections queue of one run.
func correctionsOf(t *testing.T, srv *httptest.Server, runID string) []apiCorrection {
	t.Helper()
	var detail struct {
		Corrections []apiCorrection `json:"corrections"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &detail); err != nil {
		t.Fatal(err)
	}
	return detail.Corrections
}

// AC2 on the journal's own rows: the fold names all three states off the pairs
// the replay carries — an open pair is queued (never a dropped one), a pair the
// host answered is injected with the landing stamp, and a pair closed by a write
// failure is failed with its cause.
func TestCorrectionReportsNameTheThreeStates(t *testing.T) {
	eng := newEngineWideStall(t)
	ctx := context.Background()
	const runID = "CDT-828-fold"
	const owner = "chief-test"
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	key := func(n int) string { return "agent:steer:" + runID + "#" + strconv.Itoa(n) }
	if _, _, err := m.Intent(ctx, owner, token, key(1), agent.EffectSteer,
		map[string]any{"message": "queued, not dropped"}); err != nil {
		t.Fatal(err)
	}
	seq, _, err := m.Intent(ctx, owner, token, key(2), agent.EffectSteer,
		map[string]any{"message": "injected one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, agent.EffectSteer, map[string]any{
		"delivered": true, "injected": true, "at": "2026-12-13T18:59:10Z", "request_id": 7}); err != nil {
		t.Fatal(err)
	}
	seq, _, err = m.Intent(ctx, owner, token, key(3), agent.EffectSteer,
		map[string]any{"message": "failed one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, agent.EffectSteer, map[string]any{
		"delivered": false, "error": "write: broken pipe"}); err != nil {
		t.Fatal(err)
	}

	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: hostadapter.NewClient(
		&agent.Agent{Runner: agent.Native{Stderr: io.Discard}})})
	d, err := c.Detail(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		state, at, errText string
		atIsOutcomeTS      bool
	}{
		{CorrectionQueued, "", "", false},
		{CorrectionInjected, "2026-12-13T18:59:10Z", "", false},
		{CorrectionFailed, "", "write: broken pipe", true},
	}
	if len(d.Corrections) != len(want) {
		t.Fatalf("corrections = %+v, want the three pairs", d.Corrections)
	}
	for i, w := range want {
		got := d.Corrections[i]
		if got.State != w.state {
			t.Errorf("correction %d state = %q, want %q", i+1, got.State, w.state)
		}
		if w.atIsOutcomeTS {
			// A pair closed by a write failure reads the outcome row's stamp:
			// the reading names when the pair closed, never a guessed one.
			if got.At == "" {
				t.Errorf("correction %d names no failure stamp", i+1)
			}
		} else if got.At != w.at {
			t.Errorf("correction %d at = %q, want %q", i+1, got.At, w.at)
		}
		if got.Error != w.errText {
			t.Errorf("correction %d error = %q, want %q", i+1, got.Error, w.errText)
		}
		if got.QueuedTS == "" {
			t.Errorf("correction %d names no queue stamp", i+1)
		}
	}
}
