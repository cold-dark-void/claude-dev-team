package chief

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-059 ### CDT-883 AC5: the one hermetic chain proof. A routed Grok run asks
// its operator a question, the Needs-you row serves it, the operator's answer
// rides POST /v1/runs/{id}/corrections through the real Chief, the real host
// adapter, and the real node agent into the pinned accepted-answer frame on the
// SAME session, and the correction closes `injected` — every link in one test,
// over the pinned probe P-GK-ASK-2 recording.
//
// cdt883ChainSeam is that run's session.
//
// The script is the divergence-expected copy the ticket's plan waives under
// ## Copy-extract: the ask session lives in the agent package's test binary
// (agent/cdt883_ask_test.go) and a package cannot import another package's
// tests, while this proof needs the session inside the Chief's own harness.
// Both halves read the one recording, hostadapter/testdata/
// grok-acp-ask-frames.jsonl.
type cdt883ChainSeam struct {
	hostadapter.Client
	script string
}

func (s *cdt883ChainSeam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = "sh", []string{"-c", s.script}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

// cdt883ChainScript is the fake ask session: the handshake, the route's premise,
// the recording's session answers, the ask tool call and the question, then the
// block on read until this client writes the answer — every frame it is handed
// recorded — then the host's own witness, tool result, and ended turn. Each
// frame leaves through its own sed process, whose exit flushes it: the question
// frame is 351 bytes and would sit in a shared buffer, and a question that never
// reaches the capture parks nothing. Every read ends the fake host on stdin EOF
// (`|| exit 0`, SPEC-061 AC1), and the test's t.Cleanup stops the run's whole
// process group on every exit path.
const cdt883ChainScript = acpHandshakeDrain +
	`sed -n '4p' "$CDT883_TEST_TRANSCRIPT"; sed -n '5p' "$CDT883_TEST_TRANSCRIPT"; ` +
	acpMCPInitAnswer +
	`read p || exit 0; printf '%s\n' "$p" >> "$CDT883_TEST_PREMISE_OUT"; ` +
	acpTurnBeginAnswer +
	`: > "$CDT883_TEST_READS"; ` +
	`sed -n '7p' "$CDT883_TEST_TRANSCRIPT"; sed -n '8p' "$CDT883_TEST_TRANSCRIPT"; ` +
	`sed -n '9p' "$CDT883_TEST_TRANSCRIPT"; sed -n '10p' "$CDT883_TEST_TRANSCRIPT"; ` +
	`read ans || exit 0; printf '%s\n' "$ans" >> "$CDT883_TEST_READS"; ` +
	`sed -n '12p' "$CDT883_TEST_TRANSCRIPT"; sed -n '13p' "$CDT883_TEST_TRANSCRIPT"; ` +
	`sed -n '14p' "$CDT883_TEST_TRANSCRIPT"; sleep 30`

// cdt883ChainFixture is the pinned recording, read across the package boundary
// the way the CDT-679 fixture is: hostadapter owns the file and imports nothing
// here, so the recording is the one home of the probe's bytes for every lane.
func cdt883ChainFixture(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "hostadapter", "testdata",
		"grok-acp-ask-frames.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, strings.TrimRight(l, "\r"))
		}
	}
	if len(lines) < 14 {
		t.Fatalf("the pinned recording carries %d frames, want the ask run's 14", len(lines))
	}
	return lines
}

// cdt883PinnedAnswer is the recording's own answer to the ask request: the
// response frame the probe P-GK-ASK-2 recorded the client writing, in the
// recording's bytes.
func cdt883PinnedAnswer(t *testing.T, lines []string) string {
	t.Helper()
	for i, l := range lines {
		if _, ok := acpwire.AskRequestFrame(l); !ok {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			var f struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
			}
			if json.Unmarshal([]byte(lines[j]), &f) != nil {
				continue
			}
			if f.ID != nil && f.Result != nil {
				return lines[j]
			}
		}
	}
	t.Fatal("the pinned recording carries no answer to its ask request")
	return ""
}

// AC5 chain: needs_operator true → POST /v1/runs/{id}/corrections → the real
// Adapter and Agent → the pinned answer frame on the run's own session →
// correction injected. The run resumes, the answered halt leaves the open set,
// and no session/cancel frame leaves the client.
func TestTheServedNeedsYouRowAnswersItsOwnAskOverHTTP(t *testing.T) {
	const runID = "CDT-883-chain"
	lines := cdt883ChainFixture(t)
	dir := t.TempDir()
	reads := filepath.Join(dir, "reads.txt")
	t.Setenv("CDT883_TEST_TRANSCRIPT", filepath.Join("..", "hostadapter", "testdata",
		"grok-acp-ask-frames.jsonl"))
	t.Setenv("CDT883_TEST_READS", reads)
	t.Setenv("CDT883_TEST_PREMISE_OUT", filepath.Join(dir, "premise.txt"))

	eng := newEngineWideStall(t)
	a := &agent.Agent{Runner: agent.Native{Stderr: io.Discard}}
	seam := &cdt883ChainSeam{Client: hostadapter.Client{A: a}, script: cdt883ChainScript}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: runID}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	// SPEC-061 AC1: every exit path stops the run — the fake session and its
	// grandchildren leave with it, so a failure between the start and the
	// in-test stop leaks no fake host.
	t.Cleanup(func() { _, _ = c.Stop(context.Background(), runID) })

	ctx := context.Background()
	res, err := c.Route(ctx, RouteRequest{Kind: "defect", Title: "CDT-883 ask chain",
		Text: "the defect premise", Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatal(err)
	}
	if res.RunID != runID {
		t.Fatalf("route = %s, want %s", res.RunID, runID)
	}

	// AC1: the question parks the routed run as its own halt.
	deadline := time.Now().Add(15 * time.Second)
	for apiState(t, srv, runID) != "halted:operator_ask" {
		if time.Now().After(deadline) {
			t.Fatalf("the ask never parked the run, last state %q", apiState(t, srv, runID))
		}
		time.Sleep(25 * time.Millisecond)
	}

	// AC1/AC2: the served row is a Needs-you row that carries the question,
	// every option label, and the binding the answer echoes.
	var rs RunStatus
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &rs); err != nil {
		t.Fatal(err)
	}
	if !rs.NeedsOperator {
		t.Error("the parked ask reads needs_operator = false, want true")
	}
	if rs.Halt == nil || rs.Halt.Reason != journal.ReasonOperatorAsk {
		t.Fatalf("halt = %+v, want the operator_ask park", rs.Halt)
	}
	if rs.Halt.Ask == nil || len(rs.Halt.Ask.Questions) != 1 ||
		rs.Halt.Ask.Questions[0].Question != "Red or blue?" {
		t.Fatalf("halt ask = %+v, want the pinned question", rs.Halt.Ask)
	}
	opts := rs.Halt.Ask.Questions[0].Options
	if len(opts) != 2 || opts[0].Label != "Red" || opts[1].Label != "Blue" {
		t.Errorf("options = %+v, want both pinned labels", opts)
	}
	session := awaitJournaledSession(t, c, runID)
	if rs.Halt.Ask.SessionID != session {
		t.Errorf("ask session = %q, want the run's own session %q", rs.Halt.Ask.SessionID, session)
	}

	// AC2: the operator's answer rides the one corrections write.
	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"Red"}`)
	if status != 202 {
		t.Fatalf("POST /v1/runs/%s/corrections = %d %s, want 202", runID, status, body)
	}

	// AC5: the frame that reaches the session is the recording's own accepted
	// answer, in the recording's bytes — the response to the ask's request id, on
	// the session that is still open. The child blocks on the read that opens its
	// tool result, so a `session/cancel` written instead is the frame recorded.
	var frames []string
	deadline = time.Now().Add(15 * time.Second)
	for {
		if raw, err := os.ReadFile(reads); err == nil {
			for _, l := range strings.Split(string(raw), "\n") {
				if strings.TrimSpace(l) != "" {
					frames = append(frames, strings.TrimRight(l, "\r"))
				}
			}
			if len(frames) > 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			if raw, err := os.ReadFile(reads); err == nil {
				t.Fatalf("the answer never reached the session, reads: %q", raw)
			}
			t.Fatal("the answer never reached the session")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if want := cdt883PinnedAnswer(t, lines); frames[0] != want {
		t.Errorf("answer frame\n got %s\nwant %s", frames[0], want)
	}
	for _, l := range frames {
		if strings.Contains(l, "session/cancel") {
			t.Errorf("the parked turn was cancelled: %s", l)
		}
	}

	// AC2: the host's witness closes the pair injected, and the run continues on
	// the session it asked on.
	cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)
	if got := apiState(t, srv, runID); got != "running" {
		t.Errorf("state after the answer = %q, want running", got)
	}

	// AC2: the answered halt leaves the open set — the resumed run stops reading
	// as Needs you.
	var after RunStatus
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &after); err != nil {
		t.Fatal(err)
	}
	if after.NeedsOperator {
		t.Error("the resumed run reads needs_operator = true, want false — the answered halt is open")
	}

	if _, err := c.Stop(ctx, runID); err != nil {
		t.Errorf("stop the run: %v", err)
	}
}
