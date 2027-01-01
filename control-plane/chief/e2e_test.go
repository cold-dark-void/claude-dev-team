package chief

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// AC4: a routine run is started, steered, and closed from the UI with no
// terminal tab. Every step below rides the HTTP endpoints the web UI drives
// — route, run status, correction — over the C6 steer E2E seam: a real
// child of this node that prints the session frame and blocks on stdin,
// exactly the step boundary a steer delivers at. Nothing touches a
// terminal.
func TestABoardRunIsStartedSteeredAndClosedFromTheUI(t *testing.T) {
	// The steer seam supervises a real child, so it runs on the wide stall
	// limit (newEngineWideStall): a loaded runner must not race newEngine's
	// 1 s limit into a stall answer on the correction.
	eng := newEngineWideStall(t)
	out := filepath.Join(t.TempDir(), "steered.txt")
	premise := filepath.Join(t.TempDir(), "first-frame.txt")
	t.Setenv("CDT650_TEST_STEER_OUT", out)
	t.Setenv("CDT650_TEST_PREMISE_OUT", premise)

	ad := &hostadapter.Adapter{Agent: &shAgent{A: &agent.Agent{
		Runner: agent.Native{Stderr: io.Discard}}}}
	c := NewWithAdapter(eng, ad, WithTickets(&fakeTickets{slug: "ui-run"}),
		WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	// Start: the UI routes the work.
	var routed RouteResult
	if err := json.Unmarshal(post(t, srv, "/v1/route", `{"kind":"defect",
		"title":"Steer me","text":"the defect premise","host":"omp"}`),
		&routed); err != nil {
		t.Fatal(err)
	}
	if routed.RunID != "ui-run" {
		t.Fatalf("route = %s, want the ui-run run", routed.RunID)
	}

	// The run is in flight before the correction is handed over: the
	// delivery waits for the step boundary, it never interrupts a turn.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if apiState(t, srv, routed.RunID) == "running" && runReady(routed.RunID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Steer: the UI sends the correction.
	const message = "Steer: include the exact token UI-STEERED-10 in your final reply."
	post(t, srv, "/v1/runs/ui-run/corrections", `{"message":"`+message+`"}`)

	// Close: the steered child exits and the run reaches its terminal
	// state — the whole routine never left the UI's endpoints.
	deadline = time.Now().Add(10 * time.Second)
	for {
		if state := apiState(t, srv, routed.RunID); state == "completed" {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the run never closed, last state %q", state)
		}
		time.Sleep(25 * time.Millisecond)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("steered output: %v", err)
	}
	var frame struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatalf("delivered frame is not JSON: %v (%q)", err, raw)
	}
	if frame.Type != "steer" || frame.Message != message {
		t.Errorf("delivered frame = %q, want the steer frame", raw)
	}
	// CDT-665 and CDT-952: after the launch get_state, the route's premise rode
	// the prompt frame and the correction rode the following steer frame.
	praw, err := os.ReadFile(premise)
	if err != nil {
		t.Fatalf("premise output: %v", err)
	}
	if !strings.Contains(string(praw), "the defect premise") {
		t.Errorf("first frame = %q, want the route's premise", praw)
	}
	// The run closed through the machine's own states — the board reports
	// it without prose.
	if st, err := eng.RunState(context.Background(), routed.RunID); err != nil ||
		st.Status != journal.StatusCompleted {
		t.Errorf("final state = %v (%v), want completed", st.Name(), err)
	}
}

// CDT-665 AC1/AC2: the premise of a routed run reaches the spawned session's
// FIRST turn and carries the run to completed on its own. After the launch
// get_state, the seam's child reads the premise prompt and exits — no correction
// is ever sent — so the only state it can reach is the one the premise drove.
func TestAPremiseTurnCompletesARoutedRunWithNoSteer(t *testing.T) {
	eng := newEngineWideStall(t)
	premise := filepath.Join(t.TempDir(), "first-frame.txt")
	steer := filepath.Join(t.TempDir(), "steered.txt")
	t.Setenv("CDT650_TEST_PREMISE_OUT", premise)
	t.Setenv("CDT650_TEST_STEER_OUT", steer)

	ad := &hostadapter.Adapter{Agent: &premiseShAgent{A: &agent.Agent{
		Runner: agent.Native{Stderr: io.Discard}}}}
	c := NewWithAdapter(eng, ad, WithTickets(&fakeTickets{slug: "premise-run"}),
		WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	const premiseText = "The premise of CDT-665: the spawned session never sees its work."
	var routed RouteResult
	if err := json.Unmarshal(post(t, srv, "/v1/route", `{"kind":"defect",
		"title":"Deliver the premise","text":"`+premiseText+`","host":"omp"}`),
		&routed); err != nil {
		t.Fatal(err)
	}
	if routed.RunID != "premise-run" {
		t.Fatalf("route = %s, want the premise-run run", routed.RunID)
	}

	// Completed on the premise alone: after the launch probe, the child exits
	// when the premise lands, and nothing posts to /v1/runs/<run>/corrections.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if state := apiState(t, srv, routed.RunID); state == "completed" {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the run never closed on its premise, last state %q", state)
		}
		time.Sleep(25 * time.Millisecond)
	}

	raw, err := os.ReadFile(premise)
	if err != nil {
		t.Fatalf("premise output: %v", err)
	}
	var frame struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatalf("premise frame is not JSON: %v (%q)", err, raw)
	}
	if frame.Message != premiseText {
		t.Errorf("first frame = %q, want the route's premise %q", raw, premiseText)
	}

	// No steer happened: the steer file is the child's second read, which
	// this seam never reaches.
	if _, err := os.Stat(steer); !os.IsNotExist(err) {
		t.Errorf("the steer file exists (%v): the run was steered, not premised", err)
	}
	// The journal trail is intent-then-outcome, one closed pair for attempt 1.
	if n, o := premiseFrameRows(t, eng, routed.RunID); n != 1 || o != 1 {
		t.Errorf("agent.premise rows = %d intents, %d outcomes, want one closed pair", n, o)
	}
}

// apiState reads one run's state the way the board does: over the HTTP API.
func apiState(t *testing.T, srv *httptest.Server, runID string) string {
	t.Helper()
	var rs RunStatus
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &rs); err != nil {
		t.Fatal(err)
	}
	return rs.State
}

// cdt672SeamCLI is the planted host CLI of the operator-action e2e. It prints
// the session frame, streams its tool boundary (SPEC-044 ### CDT-882 AC3: the
// RPC route's `tool_execution_start` — the frame the correction's queue gate
// and the halt's stop leg now read), then appends every operator stdin frame it
// reads (the launch get_state is setup) and blocks on the next read — the step
// boundary — so the run stays running
// until the operator stops it. The halt's stop frame is the halt's, not an
// operator frame: the loop answers it the way probe P-OMP-HALT-1 recorded and
// files it beside the operator frames, so the frames file stays the operator's
// frame order. The final `|| [ -n "$frame" ]` closes the loop on a last frame
// with no newline, and on EOF (the supervisor's pipe closing at shutdown) it
// ends the loop instead of spinning.
const cdt672SeamCLI = `#!/bin/sh
printf '%s\n' '{"type":"session","version":3,"id":"01a1ddda-7a27"}'
( while :; do printf '%s\n' '` + ompToolFrameLine + `'; sleep 0.2; done ) & omp_loop=$!
trap 'kill $omp_loop 2>/dev/null' EXIT INT TERM
# The launch get_state is transport setup, not an operator frame.
read frame || [ -n "$frame" ]
while read frame || [ -n "$frame" ]; do
	case "$frame" in *'"type":"abort"'*)
		: "${CDT672_TEST_STOP_FRAMES:=/dev/null}"
		printf '%s\n' "$frame" >> "$CDT672_TEST_STOP_FRAMES"
		printf '%s\n' '{"type":"tool_execution_end","toolCallId":"c1","isError":true}'
		printf '%s\n' '{"id":"chiefd-halt-abort","type":"response","command":"abort","success":true}'
		printf '%s\n' '{"type":"prompt_result","id":"p1","status":"aborted","sessionSettled":true}'
		;;
	*)
		printf '%s\n' "$frame" >> "$CDT672_TEST_FRAMES"
		;;
	esac
done
`

// plantHostCLI puts an executable of the host's own CLI name on $PATH, so the
// node agent's native runner spawns the seam child under that name. The start
// record then carries the host the way a real start does — the run detail's
// host fold (SPEC-045 M7) and the retry's host derivation both read it out of
// that row, and a seam that renamed the command to sh would leave the fold
// empty.
func plantHostCLI(t *testing.T, name, body string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// SPEC-045 AC1/AC2/AC3/AC7/AC8 as one operator journey, over the HTTP
// endpoints the web UI drives and nothing else: route an EXISTING ticket id,
// read the run detail, stop the run, take resume's spent-budget refusal
// (halted:operator_halt carries budget 0, so its recovery path is retry), then
// retry into the ticket's next attempt.
//
// The runner is a real child of this node on the adapter's own Client seam —
// the product's node-agent binding, not a test double — so the stop signals a
// live pid and the retried run spawns for real. Every journal row the journey
// writes stays in the closed event set.
func TestAOperatorRunsAnExistingTicketAndDrivesStopResumeRetryFromTheUI(t *testing.T) {
	// The steer seam supervises a real child, so it runs on the wide stall
	// limit (newEngineWideStall) — no beat races the action verbs.
	eng := newEngineWideStall(t)
	plantTicket(t, "CDT-672", "")
	root, argv := plantAutopilotParser(t, 0)
	frames := filepath.Join(t.TempDir(), "frames.txt")
	t.Setenv("CDT672_TEST_FRAMES", frames)
	plantHostCLI(t, "omp", cdt672SeamCLI)

	const command = "/orchestrate CDT-672 --autopilot=patch"
	tickets := &fakeTickets{slug: "CDT-672"}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: hostadapter.NewClient(
		&agent.Agent{Runner: agent.Native{Stderr: io.Discard}})},
		WithTickets(tickets), WithModelMap(&fakeModels{model: "opus", source: "map"}),
		WithPhone(&fakePhone{}), WithPluginRoot(root))
	c.StartWait = 10 * time.Second
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	// Route (AC1/AC8): the existing id names the run, the composed command is
	// the premise, and the ticket seam is never called — the store gains no
	// record, on this route or the retry below.
	var routed RouteResult
	if err := json.Unmarshal(post(t, srv, "/v1/route",
		`{"kind":"ticket","ticket_id":"CDT-672","host":"omp","autopilot":"patch"}`),
		&routed); err != nil {
		t.Fatal(err)
	}
	if routed.RunID != "CDT-672" || routed.Command != command {
		t.Fatalf("route = %+v, want run CDT-672 with command %q", routed, command)
	}
	if routed.Surface.Name != "orchestrate" {
		t.Errorf("route surface = %q, want orchestrate", routed.Surface.Name)
	}
	if routed.Model != "opus" || routed.ModelSource != "map" {
		t.Errorf("route model = %q/%q, want the Model map resolution",
			routed.Model, routed.ModelSource)
	}
	if calls := tickets.recorded(); len(calls) != 0 {
		t.Errorf("ticket seam calls = %+v, want none (AC8)", calls)
	}
	raw, err := os.ReadFile(argv)
	if err != nil {
		t.Fatalf("the autopilot seam never ran: %v", err)
	}
	if !strings.Contains(string(raw), "--autopilot=patch") {
		t.Errorf("parser argv = %q, want the token as one argv value", raw)
	}

	// The run is in flight on a real runner — the state the stop verb needs.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if apiState(t, srv, "CDT-672") == string(journal.StatusRunning) &&
			runReady("CDT-672") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the routed run never started on the planted host CLI")
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Detail (AC3): the pane's read of premise, host, model, state, attempt,
	// and the resume capability cell — all folded from the journal rows.
	deadline = time.Now().Add(10 * time.Second)
	var detail RunDetail
	for {
		detail = apiDetail(t, srv, "CDT-672")
		if detail.State == string(journal.StatusRunning) && detail.Premise == command {
			currentRows := apiClosedKinds(t, srv, "CDT-672")
			intents, outcomes := apiCountEffect(currentRows, "agent.premise")
			if intents == 1 && outcomes == 1 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("run detail = %+v, want the delivered premise pair %q", detail, command)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if detail.State != string(journal.StatusRunning) {
		t.Errorf("detail state = %q, want running", detail.State)
	}
	if detail.Host != "omp" || !detail.ResumeSupported {
		t.Errorf("detail host = %q (resume_supported %v), want omp with the matrix's resume cell",
			detail.Host, detail.ResumeSupported)
	}
	if detail.Model != "opus" {
		t.Errorf("detail model = %q, want the routed model", detail.Model)
	}
	if detail.Ticket != "CDT-672" || detail.Workflow != "orchestrate" {
		t.Errorf("detail ticket/workflow = %q/%q, want CDT-672/orchestrate",
			detail.Ticket, detail.Workflow)
	}
	if detail.Attempt != 1 {
		t.Errorf("detail attempt = %d, want 1 (the plain slug is the first attempt)", detail.Attempt)
	}

	// The board row carries the same fold the ticket grouping reads (AC5).
	var grouped bool
	for _, row := range apiBoard(t, srv) {
		if row.RunID == "CDT-672" && row.Ticket == "CDT-672" && row.Attempt == 1 {
			grouped = true
		}
	}
	if !grouped {
		t.Error("the board carries no CDT-672 row grouped by its ticket at attempt 1")
	}

	// The journal row list and the output tail the pane polls (AC3). The
	// transcript is absent on this node, so the tail is the explicit empty
	// answer — a 200 with its reason, named by the journaled session id.
	rows := apiClosedKinds(t, srv, "CDT-672")
	if n := apiKindCount(rows, journal.KindRunClaimed); n != 1 {
		t.Errorf("run_claimed rows = %d, want one", n)
	}
	if n := apiKindCount(rows, journal.KindRunStarted); n != 1 {
		t.Errorf("run_started rows = %d, want one", n)
	}
	if i, o := apiCountEffect(rows, "agent.premise"); i != 1 || o != 1 {
		t.Errorf("agent.premise rows = %d intents, %d outcomes, want one closed pair", i, o)
	}
	var tail OutputTail
	if err := json.Unmarshal(get(t, srv, "/v1/runs/CDT-672/output?lines=5"), &tail); err != nil {
		t.Fatal(err)
	}
	if tail.Host != "omp" || tail.SessionID != "01a1ddda-7a27" {
		t.Errorf("output tail = %q/%q, want the omp host read by the journaled session id",
			tail.Host, tail.SessionID)
	}
	if len(tail.Lines) != 0 || tail.Reason == "" {
		t.Errorf("output tail = %d lines (reason %q), want the explicit empty answer with its reason",
			len(tail.Lines), tail.Reason)
	}

	// Stop (AC2): the operator halt on the node agent's signal path — 202, the
	// named halt, one run_halted row, and the closed agent.stop pair.
	status, out := postStatus(t, srv, "/v1/runs/CDT-672/stop", "{}")
	if status != http.StatusAccepted {
		t.Fatalf("stop = %d %s, want 202", status, out)
	}
	var stopped StopResult
	if err := json.Unmarshal(out, &stopped); err != nil {
		t.Fatal(err)
	}
	if stopped.RunID != "CDT-672" || stopped.Halted != run.ReasonOperatorHalt {
		t.Errorf("stop = %+v, want the operator halt on CDT-672", stopped)
	}
	stoppedState := apiState(t, srv, "CDT-672")
	if stoppedState != "halted:"+run.ReasonOperatorHalt {
		t.Fatalf("state after the stop = %q, want halted:%s", stoppedState, run.ReasonOperatorHalt)
	}
	rows = apiClosedKinds(t, srv, "CDT-672")
	if n := apiKindCount(rows, journal.KindRunHalted); n != 1 {
		t.Fatalf("run_halted rows = %d, want exactly one", n)
	}
	var halt journal.HaltPayload
	if err := json.Unmarshal(haltedRowPayload(t, rows), &halt); err != nil {
		t.Fatal(err)
	}
	if halt.Reason != run.ReasonOperatorHalt || halt.RetryBudget != 0 || halt.RetryRemaining != 0 {
		t.Errorf("halt row = %+v, want operator_halt with budget 0 spent", halt)
	}
	if i, o := apiCountEffect(rows, "agent.stop"); i != 1 || o != 1 {
		t.Errorf("agent.stop rows = %d intents, %d outcomes, want the closed signal pair", i, o)
	}

	// Resume of a stopped run is the operator's verb, not this road's: it runs
	// at the end of the journey (SPEC-044 CDT-840 AC5), after the retry, so the
	// halted run is here for Retry to read.

	// Retry (AC2/AC6/M6): a NEW run at the ticket's next attempt, derived from
	// the old run's journal — the host from its start record, the premise from
	// its premise row — and the old run keeps its state and gains no row.
	before := lastSeqOf(t, srv, "CDT-672")
	status, out = postStatus(t, srv, "/v1/runs/CDT-672/retry", "{}")
	if status != http.StatusOK {
		t.Fatalf("retry = %d %s, want 200", status, out)
	}
	var retried RetryResult
	if err := json.Unmarshal(out, &retried); err != nil {
		t.Fatal(err)
	}
	if retried.RunID != "CDT-672-r2" {
		t.Fatalf("retry run id = %q, want the ticket's next attempt CDT-672-r2", retried.RunID)
	}
	deadline = time.Now().Add(10 * time.Second)
	var retryDetail RunDetail
	for {
		retryDetail = apiDetail(t, srv, "CDT-672-r2")
		if retryDetail.State == string(journal.StatusRunning) &&
			retryDetail.Premise == command {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("retried run detail = %+v, want running on the journaled premise %q",
				retryDetail, command)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if retryDetail.Ticket != "CDT-672" || retryDetail.Workflow != "orchestrate" {
		t.Errorf("retried ticket/workflow = %q/%q, want CDT-672/orchestrate",
			retryDetail.Ticket, retryDetail.Workflow)
	}
	if retryDetail.Attempt != 2 {
		t.Errorf("retried attempt = %d, want 2", retryDetail.Attempt)
	}
	if retryDetail.Host != "omp" {
		t.Errorf("retried host = %q, want the host the old start record names", retryDetail.Host)
	}
	if retryDetail.Model != "opus" {
		t.Errorf("retried model = %q, want the journaled model", retryDetail.Model)
	}
	if seq := lastSeqOf(t, srv, "CDT-672"); seq != before {
		t.Errorf("the stopped run gained journal rows (last seq %d, was %d)", seq, before)
	}
	if got := apiState(t, srv, "CDT-672"); got != stoppedState {
		t.Errorf("the stopped run is %q after the retry, want it unchanged at %q", got, stoppedState)
	}

	// Both children ran: the retried session was sent the journaled premise as
	// its first turn, which is the frame its stdin received.
	for _, line := range waitForFrames(t, frames, 2) {
		if !strings.Contains(line, command) {
			t.Errorf("session frame = %q, want the journaled premise %q", line, command)
		}
	}

	// CDT-920 AC3: the live r2 refuses a second live attempt of this ticket.
	// CDT-921 ranks only journaled sessions, so close r2's pre-capture window first.
	awaitJournaledSession(t, c, retried.RunID)
	status, out = postStatus(t, srv, "/v1/runs/CDT-672/resume", "{}")
	if status != http.StatusConflict || !strings.Contains(string(out), "live") {
		t.Fatalf("resume beside live r2 = %d %s, want a live-attempt conflict", status, out)
	}
	status, out = postStatus(t, srv, "/v1/runs/CDT-672-r2/stop", "{}")
	if status != http.StatusAccepted {
		t.Fatalf("stop of live r2 = %d %s, want 202", status, out)
	}
	waitForBoardState(t, srv, "CDT-672-r2", "halted:"+run.ReasonOperatorHalt)

	// The older operator halt is superseded by r2 and refuses resume (SPEC-077
	// AC3). The highest attempt keeps the shipped zero-budget resume arm.
	status, out = postStatus(t, srv, "/v1/runs/CDT-672/resume", "{}")
	if status != http.StatusConflict || !strings.Contains(string(out), "superseded") ||
		!strings.Contains(string(out), "CDT-672-r2") {
		t.Fatalf("resume of the superseded operator halt = %d %s, want 409 naming r2", status, out)
	}
	status, out = postStatus(t, srv, "/v1/runs/CDT-672-r2/resume", "{}")
	if status != http.StatusAccepted {
		t.Fatalf("resume of the highest operator halt = %d %s, want 202 — budget 0 is not a spent budget",
			status, out)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		if apiState(t, srv, "CDT-672-r2") == string(journal.StatusRunning) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the resumed run stayed %s, want running", apiState(t, srv, "CDT-672-r2"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	rows = apiClosedKinds(t, srv, "CDT-672-r2")
	if n := apiKindCount(rows, journal.KindRunResumed); n != 1 {
		t.Errorf("run_resumed rows = %d, want the one resume row", n)
	}
	// From running, the same verb is the state refusal.
	if status, out = postStatus(t, srv, "/v1/runs/CDT-672-r2/resume", "{}"); status != http.StatusConflict {
		t.Fatalf("resume from running = %d %s, want 409", status, out)
	}

	// The whole journey stayed on the closed event set, and the store still
	// holds exactly the one item the operator routed (AC8).
	apiClosedKinds(t, srv, "CDT-672-r2")
	if calls := tickets.recorded(); len(calls) != 0 {
		t.Errorf("ticket seam calls after the retry = %+v, want none (AC8)", calls)
	}
	items, err := filepath.Glob(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "backlog", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || filepath.Base(items[0]) != "CDT-672.md" {
		t.Errorf("store items = %v, want exactly CDT-672.md", items)
	}
}

// apiDetail reads one run's detail the way the detail pane does:
// GET /v1/runs/{run}.
func apiDetail(t *testing.T, srv *httptest.Server, runID string) RunDetail {
	t.Helper()
	var d RunDetail
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// apiBoard reads the board: GET /v1/runs.
func apiBoard(t *testing.T, srv *httptest.Server) []RunDetail {
	t.Helper()
	var out struct {
		Runs []RunDetail `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &out); err != nil {
		t.Fatal(err)
	}
	return out.Runs
}

// apiEvents reads a run's journal rows: GET /v1/runs/{run}/events.
func apiEvents(t *testing.T, srv *httptest.Server, runID string) []journal.Event {
	t.Helper()
	var out struct {
		Events []journal.Event `json:"events"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID+"/events"), &out); err != nil {
		t.Fatal(err)
	}
	return out.Events
}

// apiClosedKinds reads a run's rows from the API and fails when the list is
// empty or names a kind outside the machine's closed set (CDT-642).
func apiClosedKinds(t *testing.T, srv *httptest.Server, runID string) []journal.Event {
	t.Helper()
	rows := apiEvents(t, srv, runID)
	if len(rows) == 0 {
		t.Fatalf("%s carries no journal rows", runID)
	}
	known := map[journal.Kind]bool{}
	for _, k := range journal.AllKinds {
		known[k] = true
	}
	for _, e := range rows {
		if !known[e.Kind] {
			t.Errorf("%s row kind %q is not a machine event kind", runID, e.Kind)
		}
	}
	return rows
}

// apiKindCount counts the rows of one kind.
func apiKindCount(rows []journal.Event, kind journal.Kind) int {
	n := 0
	for _, e := range rows {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// apiCountEffect counts one effect's intent and outcome rows.
func apiCountEffect(rows []journal.Event, effect string) (intents, outcomes int) {
	for _, e := range rows {
		if e.Kind != journal.KindSideEffect {
			continue
		}
		var ef journal.Effect
		if json.Unmarshal(e.Payload, &ef) != nil || ef.Effect != effect {
			continue
		}
		if ef.IntentSeq != 0 {
			outcomes++
			continue
		}
		intents++
	}
	return intents, outcomes
}

// haltedRowPayload is the payload of the run's single run_halted row.
func haltedRowPayload(t *testing.T, rows []journal.Event) json.RawMessage {
	t.Helper()
	for _, e := range rows {
		if e.Kind == journal.KindRunHalted {
			return e.Payload
		}
	}
	t.Fatal("no run_halted row")
	return nil
}

// lastSeqOf is the newest seq the API reports for a run — the marker a verb
// must not move on a run it does not touch.
func lastSeqOf(t *testing.T, srv *httptest.Server, runID string) int64 {
	t.Helper()
	var last int64
	for _, e := range apiEvents(t, srv, runID) {
		if e.Seq > last {
			last = e.Seq
		}
	}
	return last
}

// waitForFrames reads the seam child's appended frames once n of them land.
func waitForFrames(t *testing.T, path string, n int) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if raw, err := os.ReadFile(path); err == nil {
			text := strings.TrimRight(string(raw), "\n")
			if text != "" {
				lines := strings.Split(text, "\n")
				if len(lines) >= n {
					return lines
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("frames file %s never carried %d frames", path, n)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// --- SPEC-044 CDT-731: the halt card parks the run the board shows ---------

// plantCardWriter copies the plugin's REAL card writer —
// skills/autopilot/append-card.sh, the ledger's only writer (SPEC-033 M13) —
// into the fixture plugin root, the same plant the autopilot parser seam
// uses. The e2e never hand-crafts a budget artifact (D6): the card the halt
// leg reads is one the plugin's own writer wrote.
func plantCardWriter(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, "skills", "autopilot", "append-card.sh")
	src, err := os.ReadFile(filepath.Join("..", "..", "skills", "autopilot",
		"append-card.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, src, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// haltCardArgs is the writer's argv for one decision-halt card: the writer's
// own vocabulary, its own stamp, and the bounded rationale the board words.
func haltCardArgs(ticket, gate, bc, rationale string) []string {
	return []string{"orchestrate", ticket, gate, "halt", "auto",
		"null", "90", bc, ticket, "1", "1", "qa-e2e", rationale}
}

// approvalWaitRationale is the D7 approval-wait card's rationale — the
// prefix the board reads as "waiting for your answer".
const approvalWaitRationale = "approval-wait: the plan gate needs the operator's answer before the run moves on"

// appendCard shells out to the planted writer with the fixture MROOT as its
// working directory: the script's MROOT rule follows `git rev-parse` from the
// process cwd, so the card lands beside the journal in the fixture, never in
// this checkout's store.
func appendCard(t *testing.T, writer, mroot string, args ...string) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{writer}, args...)...)
	cmd.Dir = mroot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("append-card.sh: %v (%s)", err, out)
	}
}

// waitForBoardState waits for one run's state the board reads. The card leg
// reads on the supervision poll tick, so the park lands well inside one
// heartbeat interval of the card — the deadline below is a junior of the
// 30 s beat the wide stall limit clamps to, so a later flip fails the bound.
func waitForBoardState(t *testing.T, srv *httptest.Server, runID, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := apiState(t, srv, runID)
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("state never reached %s, last state %q", want, got)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// waitForRunningHandover waits for the running state and the run's runner
// handover record together — the pair the route proofs at the top of this file
// poll as one condition. The board reads running off the journal rows and the
// handover record lands with the spawn, so a loaded runner shows the state
// before the record: a bare runReady check after the state read is a
// check-then-act race (SPEC-044 CDT-814 AC4).
func waitForRunningHandover(t *testing.T, srv *httptest.Server, runID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if apiState(t, srv, runID) == string(journal.StatusRunning) && runReady(runID) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s never reached running on a recorded runner handover, "+
				"last state %q", runID, apiState(t, srv, runID))
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// parkWindow is the never-parks proof window of this suite: ten of the
// supervisor's poll ticks (agent.pollInterval, the cadence the card leg reads
// on). The board's e2e sits outside that package, so the tick is spelled here.
// A window measured in ticks, not in a bare span, is the CDT-808 AC1 rule: the
// proof's absence assertion means "no tick of the leg that parks took the card",
// and the tick is the thing it reads.
const parkWindow = 10 * 100 * time.Millisecond

// parkedSessionPID is the host session pid the run's handover record carries
// — the process the CDT-660 signal path stops.
func parkedSessionPID(t *testing.T, runID string) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "runs", "agent", runID+".pid"))
	if err != nil {
		t.Fatalf("run handover record: %v", err)
	}
	var rec struct {
		RunnerPID int `json:"runner_pid"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil || rec.RunnerPID <= 0 {
		t.Fatalf("handover record = %q (%v), want a live pid", raw, err)
	}
	return rec.RunnerPID
}

// pidAlive reports whether a pid still names a live process.
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// haltRows are the payloads of every run_halted row the API reports, in
// journal order.
func haltRows(t *testing.T, srv *httptest.Server, runID string) []journal.HaltPayload {
	t.Helper()
	var out []journal.HaltPayload
	for _, e := range apiClosedKinds(t, srv, runID) {
		if e.Kind != journal.KindRunHalted {
			continue
		}
		var h journal.HaltPayload
		if err := json.Unmarshal(e.Payload, &h); err != nil {
			t.Fatal(err)
		}
		out = append(out, h)
	}
	if len(out) == 0 {
		t.Fatalf("%s carries no run_halted rows", runID)
	}
	return out
}

// pastCardSecond waits until the wall clock's SECOND has moved past the
// writer's stamp: journal stamps truncate to the second and the boundary rule
// is `card.Before(start)`, so a card appended in the boundary's own second
// reads as this attempt's — the pre-boundary fixture must never race that.
func pastCardSecond(t *testing.T, ledger string) {
	t.Helper()
	raw, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var card struct {
		TS string `json:"ts"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &card); err != nil {
		t.Fatalf("ledger tail is not a card: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if journal.FormatTS(time.Now()) > card.TS {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the wall clock never passed the card's stamp")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// SPEC-044 CDT-731 AC5 (with AC1, AC3, AC4, AC7): the integration proof. A
// run grown through the chief's own route path parks on a GENUINE halt card
// the plugin's own writer appended mid-run (D6 — never a hand-crafted budget
// artifact): the board reports halted:workflow_halt inside one heartbeat
// interval while the host session stays open, the halt report carries the
// card question (gate + rationale, the approval-wait reading's source), the
// operator's correction resumes before it steers, the halt–resume–halt cycle
// replays cleanly, and the operator closes the parked run.
func TestABoardRunParksOnAGenuineHaltCardAndTheCorrectionAnswersIt(t *testing.T) {
	// The steer seam supervises a real child, so it runs on the wide stall
	// limit (newEngineWideStall): a loaded runner must not race the stall
	// limit into a stall answer on the correction.
	eng := newEngineWideStall(t)
	frames := filepath.Join(t.TempDir(), "frames.txt")
	stopFrames := filepath.Join(t.TempDir(), "stop-frames.txt")
	t.Setenv("CDT672_TEST_FRAMES", frames)
	t.Setenv("CDT672_TEST_STOP_FRAMES", stopFrames)
	plantTicket(t, "CDT-731", "")
	root, _ := plantAutopilotParser(t, 0)
	writer := plantCardWriter(t, root)
	plantHostCLI(t, "omp", cdt672SeamCLI)
	mroot := os.Getenv("DEVTEAM_MROOT")

	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: hostadapter.NewClient(
		&agent.Agent{Runner: agent.Native{Stderr: io.Discard}})},
		WithTickets(&fakeTickets{slug: "CDT-731"}),
		WithModelMap(&fakeModels{model: "opus", source: "map"}),
		WithPhone(&fakePhone{}), WithPluginRoot(root))
	c.StartWait = 10 * time.Second
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	// Route: the board grows the run through the chief's own route path.
	var routed RouteResult
	if err := json.Unmarshal(post(t, srv, "/v1/route",
		`{"kind":"ticket","ticket_id":"CDT-731","host":"omp","autopilot":"patch"}`),
		&routed); err != nil {
		t.Fatal(err)
	}
	if routed.RunID != "CDT-731" {
		t.Fatalf("route = %s, want the CDT-731 run", routed.RunID)
	}
	waitForRunningHandover(t, srv, "CDT-731")

	// Mid-run: the plugin's own writer appends the halt card into the
	// run's ledger.
	appendCard(t, writer, mroot, haltCardArgs("CDT-731", "plan-approve", "1",
		approvalWaitRationale)...)

	// AC1: the board shows the park inside one heartbeat interval while
	// the session stays open.
	waitForBoardState(t, srv, "CDT-731", "halted:"+run.ReasonWorkflowHalt)
	pid := parkedSessionPID(t, "CDT-731")
	if !pidAlive(pid) {
		t.Error("the parked run's host session reads dead, want alive")
	}
	// SPEC-044 ### CDT-882 AC4: the park's stop leg reaches this transport. The
	// halt's RPC `abort` frame lands at the parked session (probe
	// P-OMP-HALT-1's frame) and the session stays open — the stop is the turn,
	// never the process.
	stopLines := waitForFrames(t, stopFrames, 1)
	if !strings.Contains(stopLines[0], `"type":"abort"`) {
		t.Errorf("the park wrote %q, want the omp RPC abort frame", stopLines[0])
	}

	// AC4: the halt report carries the card question — the gate and the
	// rationale the board words from, "waiting for your answer" for the
	// approval-wait prefix (the board's wording is the web fold's proof).
	detail := apiDetail(t, srv, "CDT-731")
	if detail.Halt == nil || detail.Halt.Reason != run.ReasonWorkflowHalt {
		t.Fatalf("halt report = %+v, want the workflow halt", detail.Halt)
	}
	if detail.Halt.Gate != "plan-approve" || detail.Halt.Rationale != approvalWaitRationale {
		t.Errorf("halt question = gate %q rationale %q, want the card's",
			detail.Halt.Gate, detail.Halt.Rationale)
	}
	if detail.Halt.Budget != 0 || detail.Halt.Remaining != 0 {
		t.Errorf("halt budget = %d/%d, want 0/0 — the park spends no retry",
			detail.Halt.Budget, detail.Halt.Remaining)
	}

	// AC3: the correction resumes before it steers, and the parked session
	// is the one that hears the answer.
	const answer = "the operator's answer to the plan gate"
	post(t, srv, "/v1/runs/CDT-731/corrections", `{"message":"`+answer+`"}`)
	waitForBoardState(t, srv, "CDT-731", string(journal.StatusRunning))
	var haltAt, resumedAt = -1, -1
	for i, e := range apiClosedKinds(t, srv, "CDT-731") {
		switch e.Kind {
		case journal.KindRunHalted:
			if haltAt < 0 {
				haltAt = i
			}
		case journal.KindRunResumed:
			if resumedAt < 0 {
				resumedAt = i
			}
		}
	}
	if haltAt < 0 || resumedAt < 0 || resumedAt < haltAt {
		t.Fatalf("row order = halt@%d resumed@%d, want the resume behind the halt",
			haltAt, resumedAt)
	}
	framesLines := waitForFrames(t, frames, 2)
	if !strings.Contains(framesLines[1], answer) {
		t.Errorf("second frame = %q, want the correction the parked session heard",
			framesLines[1])
	}

	// The halt–resume–halt cycle replays cleanly: a second genuine card
	// lands at the resumed attempt's boundary and parks the run again,
	// spending no retry budget the correction never had.
	appendCard(t, writer, mroot, haltCardArgs("CDT-731", "plan-approve", "1",
		approvalWaitRationale)...)
	waitForBoardState(t, srv, "CDT-731", "halted:"+run.ReasonWorkflowHalt)

	// AC7: the operator closes the parked run through the board's stop.
	status, out := postStatus(t, srv, "/v1/runs/CDT-731/stop", "{}")
	if status != http.StatusAccepted {
		t.Fatalf("stop of the parked run = %d %s, want 202", status, out)
	}
	var stopped StopResult
	if err := json.Unmarshal(out, &stopped); err != nil {
		t.Fatal(err)
	}
	if stopped.RunID != "CDT-731" || stopped.Halted != run.ReasonOperatorHalt {
		t.Errorf("stop = %+v, want the operator halt on CDT-731", stopped)
	}
	waitForBoardState(t, srv, "CDT-731", "halted:"+run.ReasonOperatorHalt)
	if pidAlive(pid) {
		t.Error("the closed run's host session reads alive, want dead — the CDT-660 signal path")
	}
	halts := haltRows(t, srv, "CDT-731")
	if len(halts) != 3 {
		t.Fatalf("run_halted rows = %d, want the park, the re-park, and the close",
			len(halts))
	}
	for _, h := range halts[:2] {
		if h.Reason != run.ReasonWorkflowHalt || h.Detail == "" ||
			h.RetryBudget != 0 || h.RetryRemaining != 0 {
			t.Errorf("park row = %+v, want the card's question at budget 0", h)
		}
	}
	if halts[2].Reason != run.ReasonOperatorHalt {
		t.Errorf("close row = %+v, want the operator halt", halts[2])
	}
	detail = apiDetail(t, srv, "CDT-731")
	if detail.Halt == nil || detail.Halt.Reason != run.ReasonOperatorHalt ||
		detail.Halt.Gate != "" || detail.Halt.Rationale != "" {
		t.Errorf("halt report after the close = %+v, want the operator close "+
			"with no card question", detail.Halt)
	}
}

// SPEC-044 CDT-731 AC6: the CDT-719 pre-boundary guard across the scoped set,
// end to end. A GENUINE halt card the plugin's writer appended to the run's
// NESTED CHILD ledger before the attempt boundary halts nothing: the run the
// board routed survives its first supervision ticks still running.
func TestABoardRunSurvivesAPreBoundaryHaltCardInANestedChildLedger(t *testing.T) {
	eng := newEngineWideStall(t)
	frames := filepath.Join(t.TempDir(), "frames.txt")
	t.Setenv("CDT672_TEST_FRAMES", frames)
	plantTicket(t, "CDT-731", "")
	root, _ := plantAutopilotParser(t, 0)
	writer := plantCardWriter(t, root)
	plantHostCLI(t, "omp", cdt672SeamCLI)
	mroot := os.Getenv("DEVTEAM_MROOT")

	// Before the run exists: the child ledger's halt card is pre-boundary
	// by construction — the writer stamps now, the attempt starts later —
	// and the card's ticket id names the nested child ledger, the
	// CDT-716-C3.jsonl-under-CDT-716 shape the union read must scope.
	appendCard(t, writer, mroot, haltCardArgs("CDT-731-C3", "ship-choice", "6",
		"the ship gate is blocked at the confidence floor")...)
	ledger := filepath.Join(mroot, ".claude", "autopilot", "CDT-731-C3.jsonl")
	if _, err := os.Stat(ledger); err != nil {
		t.Fatalf("the writer left no nested child ledger: %v", err)
	}
	pastCardSecond(t, ledger)

	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: hostadapter.NewClient(
		&agent.Agent{Runner: agent.Native{Stderr: io.Discard}})},
		WithTickets(&fakeTickets{slug: "CDT-731"}),
		WithModelMap(&fakeModels{model: "opus", source: "map"}),
		WithPhone(&fakePhone{}), WithPluginRoot(root))
	c.StartWait = 10 * time.Second
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	var routed RouteResult
	if err := json.Unmarshal(post(t, srv, "/v1/route",
		`{"kind":"ticket","ticket_id":"CDT-731","host":"omp","autopilot":"patch"}`),
		&routed); err != nil {
		t.Fatal(err)
	}
	if routed.RunID != "CDT-731" {
		t.Fatalf("route = %s, want the CDT-731 run", routed.RunID)
	}
	waitForRunningHandover(t, srv, "CDT-731")

	// The run survives its first supervision ticks: the premise frame the
	// poll tick delivered proves the loop is past the card read, and a window
	// of poll ticks past it the state still says running with no halt row.
	waitForFrames(t, frames, 1)
	time.Sleep(parkWindow)
	if got := apiState(t, srv, "CDT-731"); got != string(journal.StatusRunning) {
		d := apiDetail(t, srv, "CDT-731")
		haltDetail := ""
		if d.Halt != nil {
			haltDetail = d.Halt.Detail
		}
		t.Errorf("state = %s (halt detail %q; attempt boundary %q), want "+
			"running — a pre-boundary card in a child ledger halts nothing (AC6)",
			got, haltDetail, replayedState(t, eng, "CDT-731").AttemptTS)
	}
	if n := apiKindCount(apiClosedKinds(t, srv, "CDT-731"),
		journal.KindRunHalted); n != 0 {
		t.Errorf("run_halted rows = %d, want none (AC6)", n)
	}

	// Cleanup: close the run so no blocked seam child outlives the test.
	post(t, srv, "/v1/runs/CDT-731/stop", "{}")
	waitForBoardState(t, srv, "CDT-731", "halted:"+run.ReasonOperatorHalt)
	if st := replayedState(t, eng, "CDT-731"); st.Name() != "halted:operator_halt" {
		t.Errorf("replayed state = %s, want halted:operator_halt", st.Name())
	}
}
