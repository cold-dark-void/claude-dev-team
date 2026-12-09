package hostadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// fakeAgent is the NodeAgent seam: it records what the adapter routes and
// never touches a host CLI.
type fakeAgent struct {
	mu sync.Mutex

	// starts records every start the adapter handed over, in order.
	starts []agent.StartRequest
	// frames records every steer message the adapter handed over.
	frames []string
	// sessionOut is written into the session output of the next Supervise.
	sessionOut string
	// superviseErr is returned by Supervise after recording.
	superviseErr error
}

func (f *fakeAgent) Supervise(_ context.Context, _ *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	f.mu.Lock()
	f.starts = append(f.starts, req)
	msg := f.sessionOut
	f.mu.Unlock()
	if msg != "" {
		if _, err := io.WriteString(sessionOut, msg); err != nil {
			return err
		}
	}
	return f.superviseErr
}

func (f *fakeAgent) Stop(_ context.Context, _ *journal.Engine, _ string, _ time.Duration) error {
	return nil
}

func (f *fakeAgent) Steer(_ context.Context, _ *journal.Engine, _, message string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.frames = append(f.frames, message)
	return nil
}

func (f *fakeAgent) Status(_ context.Context, _ *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return agent.StatusReport{RunID: runID, State: "completed"}, nil
}

func (f *fakeAgent) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.starts)
}

func (f *fakeAgent) lastStart() agent.StartRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts[len(f.starts)-1]
}

// newFakeAdapter returns an adapter over the seam.
func newFakeAdapter(f *fakeAgent) *Adapter { return &Adapter{Agent: f} }

// startReq is one start request for a host.
func startReq(host Host) StartRequest {
	return StartRequest{RunID: "run-1", Ticket: "CDT-648", Workflow: "orchestrate",
		Model: "sonnet", Host: host}
}

// resumeReq is one resume request for a host.
func resumeReq(host Host) ResumeRequest {
	return ResumeRequest{RunID: "run-1", Ticket: "CDT-648", Workflow: "orchestrate",
		Model: "sonnet", Host: host, SessionID: "sess-123"}
}

// steerReq is one steer request for a host.
func steerReq(host Host, sessionID string) SteerRequest {
	return SteerRequest{RunID: "run-1", Host: host, SessionID: sessionID,
		Message: "Steer: include the exact token STEER-RECEIVED-47 in your final reply."}
}

// The matrix cells are the gate: every supported cell routes, every other
// verdict refuses with the cell it carries (AC6).
func TestMatrixCellsGateEveryRoute(t *testing.T) {
	cases := []struct {
		host     Host
		cap      Capability
		verdict  Verdict
		wantOK   bool
		citation string // substring the refusal must carry
	}{
		{HostClaudeCode, CapHeadlessStream, VerdictSupported, true, "P-CC-B"},
		{HostClaudeCode, CapResume, VerdictSupported, true, "P-CC-A"},
		{HostClaudeCode, CapSteer, VerdictSupported, true, "P-CC-C"},
		{HostGrok, CapHeadlessStream, VerdictSupported, true, "ACP"},
		{HostGrok, CapResume, VerdictSupported, true, "P-GK-CTR-2"},
		{HostGrok, CapSteer, VerdictSupported, true, "P-GK-CTR-3c"},
		{HostOmp, CapHeadlessStream, VerdictSupported, true, "text_delta"},
		{HostOmp, CapResume, VerdictSupported, true, "P-OMP-C-A"},
		{HostOmp, CapSteer, VerdictSupported, true, "P-OMP-C-C"},
		{HostMiniSwe, CapHeadlessStream, VerdictUnsupported, false, "mini-swe-agent.com/latest/usage/mini/"},
		{HostMiniSwe, CapResume, VerdictUnsupported, false, "no resume/continue flag"},
		{HostMiniSwe, CapSteer, VerdictUnsupported, false, "no steer or mid-run injection path"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(fmt.Sprintf("%s×%s", tc.host, tc.cap), func(t *testing.T) {
			cell, err := cell(tc.host, tc.cap)
			if err != nil {
				t.Fatalf("cell: %v", err)
			}
			if cell.Verdict != tc.verdict {
				t.Errorf("verdict = %q, want %q", cell.Verdict, tc.verdict)
			}
			if cell.Citation == "" {
				t.Error("cell carries no citation (AC-2)")
			}
			f := &fakeAgent{}
			a := newFakeAdapter(f)
			switch tc.cap {
			case CapResume:
				_, err = a.Resume(context.Background(), nil, resumeReq(tc.host))
			case CapSteer:
				err = a.Steer(context.Background(), nil, steerReq(tc.host, "sess-123"))
			default:
				_, err = a.Start(context.Background(), nil, startReq(tc.host))
			}
			if tc.wantOK {
				if err != nil {
					t.Fatalf("route refused: %v", err)
				}
				return
			}
			var ref Refusal
			if !errors.As(err, &ref) {
				t.Fatalf("err = %v, want a Refusal", err)
			}
			if !errors.Is(err, ErrUnsupportedCapability) {
				t.Errorf("refusal does not name ErrUnsupportedCapability")
			}
			if ref.Cell.Host != tc.host || ref.Cell.Capability != tc.cap ||
				ref.Cell.Verdict != tc.verdict {
				t.Errorf("refusal cell = %+v, want the matrix cell", ref.Cell)
			}
			if !strings.Contains(ref.Cell.Citation, tc.citation) {
				t.Errorf("citation %q lacks the doc source %q", ref.Cell.Citation, tc.citation)
			}
			if f.startCount() != 0 || len(f.frames) != 0 {
				t.Error("a refusal reached the node agent")
			}
		})
	}
}

// An unknown host is a named error, never a verdict.
func TestUnknownHostIsNamedError(t *testing.T) {
	a := newFakeAdapter(&fakeAgent{})
	_, err := a.Start(context.Background(), nil, StartRequest{RunID: "r", Host: "codex"})
	if !errors.Is(err, ErrUnknownHost) {
		t.Fatalf("err = %v, want ErrUnknownHost", err)
	}
}

// AC2: the session id is captured at start, from the matrix AC-4 source of
// the host, and a later frame never overwrites it.
func TestSessionIDCapturedAtStartPerHost(t *testing.T) {
	cases := []struct {
		name  string
		host  Host
		lines []string
		want  string
	}{
		{
			"claude code system/init event",
			HostClaudeCode,
			[]string{
				`{"type":"system","subtype":"init","cwd":"/tmp/x","session_id":"462ad42c-1750-4324-9bfa-15e5fcc3dc0f","tools":["Task","Bash"]}`,
				`{"type":"result","session_id":"00000000-0000-0000-0000-000000000000"}`,
			},
			"462ad42c-1750-4324-9bfa-15e5fcc3dc0f",
		},
		{
			"grok headless json result sessionId",
			HostGrok,
			[]string{`{"sessionId":"01a1dddd-7681-7242-961b-303ae89a105a","stopReason":"end_turn","text":"OK","isError":null}`},
			"01a1dddd-7681-7242-961b-303ae89a105a",
		},
		{
			"omp session frame id",
			HostOmp,
			[]string{
				`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"PONG"}}`,
				`{"type":"session","version":3,"id":"01a1ddda-7a27-760e-bd6c-a123b85f0b5e","timestamp":"2026-11-15T06:17:25.287Z","cwd":"/tmp/omp-probe-627"}`,
				`{"id":"p1","type":"response","command":"steer","success":true}`,
			},
			"01a1ddda-7a27-760e-bd6c-a123b85f0b5e",
		},
		{
			"grok ACP session/new response result.sessionId",
			HostGrok,
			[]string{
				// The initialize response names no session id: its result is
				// protocolVersion, agentCapabilities, authMethods, and
				// _meta.agentId (probe P-GK-ACP-1).
				`{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true},"authMethods":[{"id":"cached_token"}],"_meta":{"agentId":"a32eae6f-b14e-5efc-ab66-98d09818a14e","agentVersion":"1.0.92"}}}`,
				// A setup notification carries the id field before the
				// session exists: null is no id.
				`{"jsonrpc":"2.0","method":"_x.ai/session/setup","params":{"method":"session/new","phase":"auth","sessionId":null}}`,
				`{"jsonrpc":"2.0","id":1,"result":{"sessionId":"01a20e68-d7e1-7bc0-9eb8-915deef0e64b","models":{"currentModelId":"sonnet"}}}`,
			},
			"01a20e68-d7e1-7bc0-9eb8-915deef0e64b",
		},
		{
			"grok ACP frames before the response name no id",
			HostGrok,
			[]string{
				`{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"_meta":{"agentId":"a32eae6f-b14e-5efc-ab66-98d09818a14e"}}}`,
				`{"jsonrpc":"2.0","method":"_x.ai/session/setup","params":{"method":"session/new","phase":"auth","sessionId":null}}`,
				`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"01a20e68-d7e1-7bc0-9eb8-915deef0e64b","update":{"sessionUpdate":"agent_thought_chunk"}}}`,
			},
			// The response frame is the ACP source (launch.go § acpSessionID):
			// a notification's params.sessionId is not read.
			"",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			cap := NewCapture(tc.host)
			for _, l := range tc.lines {
				if _, err := io.WriteString(cap, l+"\n"); err != nil {
					t.Fatal(err)
				}
			}
			if got := cap.SessionID(); got != tc.want {
				t.Errorf("SessionID = %q, want %q", got, tc.want)
			}
		})
	}
}

// A capture survives writes split across Write calls: the runner's drain
// does not promise line boundaries.
func TestCaptureSurvivesSplitWrites(t *testing.T) {
	cap := NewCapture(HostGrok)
	line := []byte(`{"sessionId":"01a1de1d-bd76-7712-9628-d9aebeda8dc1","stopReason":"end_turn"}` + "\n")
	for _, chunk := range [][]byte{line[:7], line[7:40], line[40:]} {
		if _, err := cap.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	want := "01a1de1d-bd76-7712-9628-d9aebeda8dc1"
	if got := cap.SessionID(); got != want {
		t.Errorf("SessionID = %q, want %q", got, want)
	}
}

// SPEC-044 CDT-671 AC2: the capture carries the progress time — the moment the
// stream last landed — on the same seam the session id rides. An unseen stream
// answers the empty reading, never a guess, and an empty write does not move
// the clock.
func TestCaptureCarriesTheLastOutputTime(t *testing.T) {
	cap := NewCapture(HostGrok)
	if got := cap.LastOutputTS(); got != "" {
		t.Errorf("LastOutputTS before any write = %q, want the empty reading", got)
	}
	before := time.Now().UTC().Add(-time.Second)
	if _, err := cap.Write(nil); err != nil {
		t.Fatal(err)
	}
	if got := cap.LastOutputTS(); got != "" {
		t.Errorf("LastOutputTS after an empty write = %q, want the empty reading", got)
	}
	if _, err := io.WriteString(cap, "{}\n"); err != nil {
		t.Fatal(err)
	}
	got, err := journal.ParseTS(cap.LastOutputTS())
	if err != nil {
		t.Fatalf("LastOutputTS = %q: %v", cap.LastOutputTS(), err)
	}
	if got.Before(before) {
		t.Errorf("last output time = %s, want this write, not %s",
			journal.FormatTS(got), journal.FormatTS(before))
	}
	// The reading is a fact about the bytes: an unknown host parses nothing and
	// still stamps the stream.
	unknown := NewCapture(Host("no-such-host"))
	if _, err := io.WriteString(unknown, "{}\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.ParseTS(unknown.LastOutputTS()); err != nil {
		t.Errorf("an unknown host carries no progress time: %v", err)
	}
}

// AC2 + AC7: the Grok ACP capture is pinned to a live probe transcript.
// testdata/grok-acp-session-frames.jsonl is the recorded exchange of the ACP
// handshake run 2026-11-24 against grok 1.0.92 from a scratch working
// directory (probe P-GK-ACP-1, reproduced by probe P-GK-ACP-2 the same day):
//
//	printf '<initialize>\n<initialized>\n<session/new>\n' \
//	  | grok agent --always-approve stdio
//
// Its first four lines are the recorded stdout: the initialize response (no
// session id), two session/setup notifications, and the session/new response
// (id 1) that names the id as result.sessionId. Its last three lines are the
// client frames the probe sent — the canonical bytes of the handshake, read by
// both suites (acpProbeClientFrames). The reproduction's full 29-frame
// transcript shows the notifications naming the id as params.sessionId from
// frame 7 — ten frames before the response answers — and the capture reads none
// of them.
func TestGrokACPCaptureReadsTheProbeTranscript(t *testing.T) {
	const want = "01a20e68-d7e1-7bc0-9eb8-915deef0e64b"
	lines := acpProbeFrames(t)
	// The frame that opens the session is the response, not the initialize
	// answer: the probe's initialize result names no session id.
	if id := specs[HostGrok].SessionIDFromLine(lines[0]); id != "" {
		t.Errorf("the initialize response names %q, want no session id", id)
	}
	// The setup notifications carry params.sessionId; the matcher reads
	// response frames only, so a progress frame never stands in for the id.
	for i := 1; i <= 2; i++ {
		if id := specs[HostGrok].SessionIDFromLine(lines[i]); id != "" {
			t.Errorf("the session/setup notification %d names %q, want no session id", i, id)
		}
	}
	cap := NewCapture(HostGrok)
	for _, l := range lines[:acpTranscriptFrames] {
		if _, err := io.WriteString(cap, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if got := cap.SessionID(); got != want {
		t.Errorf("SessionID = %q, want the session/new response's id %q", got, want)
	}
	if cap.HandshakeError() != "" {
		t.Errorf("HandshakeError = %q, want empty: no response refused", cap.HandshakeError())
	}
	// The client's own frames are the only other JSON on the probe's wire, and
	// the capture must read no id and no refusal from them — in particular not
	// a refusal from the session/new request, which shares the response's id.
	for _, l := range lines[acpTranscriptFrames:] {
		if id := specs[HostGrok].SessionIDFromLine(l); id != "" {
			t.Errorf("the client's session/new request names %q, want no session id", id)
		}
		if _, err := io.WriteString(cap, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if got := cap.SessionID(); got != want {
		t.Errorf("SessionID after the client frames = %q, want %q", got, want)
	}
	if cap.HandshakeError() != "" {
		t.Errorf("HandshakeError = %q, want empty: the client's own request is not a refusal",
			cap.HandshakeError())
	}
}

// AC4 (CDT-661): the resume-route predicate is the matrix resume cell — the
// three hosts that name an AC-4 path route, the documentation-only mini-swe
// row does not, and an unknown host routes nowhere.
func TestResumeRoutePredicate(t *testing.T) {
	for _, h := range []Host{HostClaudeCode, HostGrok, HostOmp} {
		if !ResumeRoute(h) {
			t.Errorf("ResumeRoute(%s) = false, want the matrix's supported resume cell", h)
		}
	}
	for _, h := range []Host{HostMiniSwe, Host("codex")} {
		if ResumeRoute(h) {
			t.Errorf("ResumeRoute(%s) = true, want no route", h)
		}
	}
}

// AC4: resume rides the matrix named path of the host — a distinct headless
// invocation, not the steerable launch (review B1: `grok agent stdio`
// accepts no resume flags) — with one spelling of the continue option
// (review B2).
func TestResumeFollowsTheNamedPathPerHost(t *testing.T) {
	cases := []struct {
		name    string
		req     ResumeRequest
		wantCmd string
		wantSub []string
	}{
		{"claude code -p --resume (P-CC-A)", resumeReq(HostClaudeCode), "claude",
			[]string{"-p", "--resume", "sess-123"}},
		{"grok -p --output-format json --resume (P-GK)", resumeReq(HostGrok), "grok",
			[]string{"-p", "--output-format", "json", "--resume", "sess-123"}},
		{"grok --continue (newest in cwd)", ResumeRequest{
			RunID: "run-1", Host: HostGrok, Continue: true,
		}, "grok", []string{"-p", "--output-format", "json", "--continue"}},
		{"grok --fork-session", ResumeRequest{
			RunID: "run-1", Host: HostGrok, SessionID: "sess-123", Fork: true,
		}, "grok", []string{"-p", "--output-format", "json", "--resume", "sess-123", "--fork-session"}},
		{"omp -r (P-OMP-C-A invocation)", resumeReq(HostOmp), "omp",
			[]string{"-p", "--mode", "json", "-r", "sess-123"}},
		{"omp --continue (one spelling)", ResumeRequest{
			RunID: "run-1", Host: HostOmp, Continue: true,
		}, "omp", []string{"-p", "--mode", "json", "--continue"}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAgent{}
			a := newFakeAdapter(f)
			if _, err := a.Resume(context.Background(), nil, tc.req); err != nil {
				t.Fatalf("resume: %v", err)
			}
			if f.startCount() != 1 {
				t.Fatalf("starts = %d, want 1", f.startCount())
			}
			got := f.lastStart()
			if got.Command != tc.wantCmd {
				t.Errorf("command = %q, want %q", got.Command, tc.wantCmd)
			}
			if !hasSubseq(got.Args, tc.wantSub) {
				t.Errorf("args = %q, want the resume invocation %q", got.Args, tc.wantSub)
			}
			// Review B1 regression: a resume invocation never rides the
			// steerable transport (grok agent stdio).
			for _, banned := range []string{"agent", "stdio"} {
				for _, arg := range got.Args {
					if arg == banned {
						t.Errorf("resume args %q carry the steerable launch token %q",
							got.Args, banned)
					}
				}
			}
			// Review B2 regression: one spelling of the continue option —
			// the bare -c never appears beside --continue (or at all).
			for _, arg := range got.Args {
				if arg == "-c" {
					t.Errorf("resume args %q carry the bare -c beside --continue", got.Args)
				}
			}
		})
	}
}

// A resume request that sets both Continue and Fork is ambiguous: the two
// paths name different sessions (review N7).
func TestAmbiguousResumeRefuses(t *testing.T) {
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	_, err := a.Resume(context.Background(), nil,
		ResumeRequest{RunID: "run-1", Host: HostGrok, SessionID: "sess-123",
			Continue: true, Fork: true})
	if !errors.Is(err, ErrResumeAmbiguous) {
		t.Fatalf("err = %v, want ErrResumeAmbiguous", err)
	}
	if f.startCount() != 0 {
		t.Error("an ambiguous resume reached the node agent")
	}
}

// A resume by id without the session id captured at start refuses: nothing
// stands in for it.
func TestResumeWithoutSessionIDRefuses(t *testing.T) {
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	_, err := a.Resume(context.Background(), nil,
		ResumeRequest{RunID: "run-1", Host: HostClaudeCode})
	if !errors.Is(err, ErrNoSessionID) {
		t.Fatalf("err = %v, want ErrNoSessionID", err)
	}
	if f.startCount() != 0 {
		t.Error("a refused resume reached the node agent")
	}
}

// A host whose matrix row names no steerable continue or fork path refuses
// the variant, with the why-text naming the AC-4 wording (review N6: the
// Claude Code row mentions -c/--continue only parenthetically on its
// interactive route).
func TestResumeVariantWithoutNamedPathRefuses(t *testing.T) {
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	_, err := a.Resume(context.Background(), nil,
		ResumeRequest{RunID: "run-1", Host: HostClaudeCode, Continue: true})
	var ref Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("err = %v, want a Refusal", err)
	}
	if !strings.Contains(ref.Cell.Citation, "parenthetically") {
		t.Errorf("continue refusal why-text = %q, want the tightened AC-4 wording",
			ref.Cell.Citation)
	}
	_, err = a.Resume(context.Background(), nil,
		ResumeRequest{RunID: "run-1", Host: HostOmp, SessionID: "s", Fork: true})
	if !errors.As(err, &ref) {
		t.Fatalf("err = %v, want a Refusal", err)
	}
	_, err = a.Resume(context.Background(), nil,
		ResumeRequest{RunID: "run-1", Host: HostClaudeCode, SessionID: "s", Fork: true})
	if !errors.As(err, &ref) {
		t.Fatalf("err = %v, want a Refusal", err)
	}
}

// AC3: the steer frame rides the host's control-message format and carries
// the correction as data.
func TestSteerEncodesTheHostFrame(t *testing.T) {
	cases := []struct {
		host     Host
		contains []string
	}{
		{HostClaudeCode, []string{`"type":"user"`, `"text":"Steer: include the exact token STEER-RECEIVED-47 in your final reply."`}},
		{HostGrok, []string{`"method":"session/prompt"`, `"sessionId":"sess-123"`, `"id":1`}},
		{HostOmp, []string{`"type":"steer"`, `"message":"Steer: include the exact token STEER-RECEIVED-47 in your final reply."`}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(string(tc.host), func(t *testing.T) {
			f := &fakeAgent{}
			a := newFakeAdapter(f)
			if err := a.Steer(context.Background(), nil, steerReq(tc.host, "sess-123")); err != nil {
				t.Fatalf("steer: %v", err)
			}
			if len(f.frames) != 1 {
				t.Fatalf("steers = %d, want 1", len(f.frames))
			}
			for _, want := range tc.contains {
				if !strings.Contains(f.frames[0], want) {
					t.Errorf("frame %q lacks %q", f.frames[0], want)
				}
			}
		})
	}
}

// The ACP request id increments per steer of one run.
func TestSteerRequestIDsIncrement(t *testing.T) {
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	for i := 0; i < 2; i++ {
		if err := a.Steer(context.Background(), nil, steerReq(HostGrok, "sess-123")); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.frames) != 2 {
		t.Fatalf("steers = %d, want 2", len(f.frames))
	}
	for i, want := range []string{`"id":1`, `"id":2`} {
		if !strings.Contains(f.frames[i], want) {
			t.Errorf("frame %d = %q, want %q", i, f.frames[i], want)
		}
	}
}

// Untrusted steer text is marshalled as data: quotes, backslashes, and
// newlines survive as JSON string escapes and never break the frame.
func TestSteerMessageTravelsAsData(t *testing.T) {
	msg := `he said "run rm -rf /"; path C:\tmp; line1
line2`
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	if err := a.Steer(context.Background(), nil,
		SteerRequest{RunID: "run-1", Host: HostOmp, Message: msg}); err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(f.frames[0]), &frame); err != nil {
		t.Fatalf("frame is not JSON: %v", err)
	}
	if frame.Message != msg {
		t.Errorf("message = %q, want %q", frame.Message, msg)
	}
}

// AC5/B7: the proven-name table gates every injection. A proven name rides
// the run environment; an unproven name fails closed before the agent sees
// the start.
func TestCredentialInjectionIsGatedByProvenNames(t *testing.T) {
	cases := []struct {
		name    string
		creds   []InjectCredential
		wantEnv string // the env entry the runner must carry
		wantErr error
	}{
		{"openai proven name",
			[]InjectCredential{{ProviderOpenAI, "sk-test-value-not-a-secret"}},
			"OPENAI_API_KEY=sk-test-value-not-a-secret", nil},
		{"anthropic proven name",
			[]InjectCredential{{ProviderAnthropic, "sk-test-value-not-a-secret"}},
			"ANTHROPIC_API_KEY=sk-test-value-not-a-secret", nil},
		{"xai proven name",
			[]InjectCredential{{ProviderXAI, "sk-test-value-not-a-secret"}},
			"XAI_API_KEY=sk-test-value-not-a-secret", nil},
		{"google proven name is GEMINI_API_KEY",
			[]InjectCredential{{ProviderGoogle, "sk-test-value-not-a-secret"}},
			"GEMINI_API_KEY=sk-test-value-not-a-secret", nil},
		{"groq proven name",
			[]InjectCredential{{ProviderGroq, "sk-test-value-not-a-secret"}},
			"GROQ_API_KEY=sk-test-value-not-a-secret", nil},
		{"llama.cpp has no proven env name",
			[]InjectCredential{{ProviderLlamaCpp, "sk-test-value-not-a-secret"}},
			"", ErrCredentialNameUnproven},
		{"unproven provider name fails closed",
			[]InjectCredential{{Provider("perplexity"), "sk-test-value-not-a-secret"}},
			"", ErrCredentialNameUnproven},
		{"empty value fails closed",
			[]InjectCredential{{ProviderOpenAI, "  "}},
			"", ErrCredentialNameUnproven},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAgent{}
			a := newFakeAdapter(f)
			_, err := a.Start(context.Background(), nil, StartRequest{
				RunID: "run-1", Host: HostOmp, Credentials: tc.creds,
			})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if f.startCount() != 0 {
					t.Error("a refused start reached the node agent")
				}
				return
			}
			if err != nil {
				t.Fatalf("start: %v", err)
			}
			env := f.lastStart().Env
			// The run id rides the same channel beside the credential
			// (CDT-763-C3); the pinned credential entry is still first.
			if len(env) != 2 || env[0] != tc.wantEnv ||
				env[1] != EnvRunID+"=run-1" {
				t.Errorf("env = %q, want [%q %q]", env, tc.wantEnv, EnvRunID+"=run-1")
			}
		})
	}
}

// The proven table carries exactly the B7 result: five proven names and the
// llama.cpp negative result.
func TestProvenNameTableMatchesTheB7Probe(t *testing.T) {
	names := ProvenNames()
	if len(names) != 5 {
		t.Fatalf("proven names = %d, want 5", len(names))
	}
	want := map[Provider]string{
		ProviderOpenAI:    "OPENAI_API_KEY",
		ProviderAnthropic: "ANTHROPIC_API_KEY",
		ProviderXAI:       "XAI_API_KEY",
		ProviderGoogle:    "GEMINI_API_KEY",
		ProviderGroq:      "GROQ_API_KEY",
	}
	for _, p := range names {
		if want[p.Provider] != p.EnvVar {
			t.Errorf("%s → %q, want %q", p.Provider, p.EnvVar, want[p.Provider])
		}
		if p.Evidence == "" {
			t.Errorf("%s carries no probe evidence", p.Provider)
		}
	}
	if _, ok := ProvenName(ProviderLlamaCpp); ok {
		t.Error("llama.cpp must not carry a proven env name — its key lives in the auth store")
	}
}

// hasSubseq reports whether want appears in got in order, contiguously.
func hasSubseq(got, want []string) bool {
	for i := 0; i+len(want) <= len(got); i++ {
		ok := true
		for j := range want {
			if got[i+j] != want[j] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-665 — the premise frame of each host
// ---------------------------------------------------------------------------

const testPremise = "Fix the redirect: the premise is the session's first turn."

// AC1: every host with a steerable route renders the work premise as its
// first-turn frame. The Grok frame names the session, so it cannot render
// before the capture names the id (probe P-GK-ACP-1); the other two frames
// ignore the id and render on the first tick.
func TestPremiseFramePerHost(t *testing.T) {
	t.Run("claude code stream-json user message", func(t *testing.T) {
		render, err := PremiseRoute(HostClaudeCode)
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		frame, ok := render("", testPremise, 1)
		if !ok {
			t.Fatal("the stream-json user frame names no session: it renders at once")
		}
		var f struct {
			Type    string `json:"type"`
			Message struct {
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(frame), &f); err != nil {
			t.Fatalf("frame is not JSON: %v (%q)", err, frame)
		}
		if f.Type != "user" || f.Message.Role != "user" ||
			len(f.Message.Content) != 1 || f.Message.Content[0].Text != testPremise {
			t.Errorf("frame = %q, want the stream-json user frame carrying the premise", frame)
		}
	})

	t.Run("grok ACP session/prompt waits for the session id", func(t *testing.T) {
		render, err := PremiseRoute(HostGrok)
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if frame, ok := render("", testPremise, 1); ok {
			t.Errorf("frame %q rendered with no session id: the ACP frame names the "+
				"session, so the premise must wait for the capture", frame)
		}
		frame, ok := render("sess-acp-1", testPremise, 2)
		if !ok {
			t.Fatal("the frame must render once the capture names the id")
		}
		var f struct {
			JSONRPC string `json:"jsonrpc"`
			ID      int    `json:"id"`
			Method  string `json:"method"`
			Params  struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"prompt"`
			} `json:"params"`
		}
		if err := json.Unmarshal([]byte(frame), &f); err != nil {
			t.Fatalf("frame is not JSON: %v (%q)", err, frame)
		}
		if f.JSONRPC != "2.0" || f.Method != "session/prompt" || f.ID != 2 ||
			f.Params.SessionID != "sess-acp-1" ||
			len(f.Params.Prompt) != 1 || f.Params.Prompt[0].Text != testPremise {
			t.Errorf("frame = %q, want the ACP session/prompt frame naming the session", frame)
		}
	})

	t.Run("omp RPC steer command", func(t *testing.T) {
		render, err := PremiseRoute(HostOmp)
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		frame, ok := render("", testPremise, 1)
		if !ok {
			t.Fatal(`the {"type":"steer"} command names no session: it renders at once`)
		}
		var f struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal([]byte(frame), &f); err != nil {
			t.Fatalf("frame is not JSON: %v (%q)", err, frame)
		}
		if f.Type != "steer" || f.Message != testPremise {
			t.Errorf("frame = %q, want the omp steer frame carrying the premise", frame)
		}
	})

	if _, err := PremiseRoute(Host("codex")); !errors.Is(err, ErrUnknownHost) {
		t.Errorf("PremiseRoute(codex) err = %v, want ErrUnknownHost", err)
	}
}

// AC5: a host with no steerable route refuses the premise with its matrix
// cell (mini-swe, capability (c)), and the start verb carries that refusal.
func TestPremiseRouteRefusesAHostWithNoSteerableRoute(t *testing.T) {
	_, err := PremiseRoute(HostMiniSwe)
	if !errors.Is(err, ErrUnsupportedCapability) {
		t.Fatalf("PremiseRoute(mini-swe) err = %v, want the matrix refusal", err)
	}
	var ref Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("err = %T, want a Refusal", err)
	}
	if ref.Cell.Capability != CapSteer || ref.Cell.Verdict != VerdictUnsupported {
		t.Errorf("cell = %+v, want the mini-swe × steer unsupported cell", ref.Cell)
	}

	a := newFakeAdapter(&fakeAgent{})
	if _, err := a.Start(context.Background(), nil, StartRequest{
		RunID: "r-premise", Host: HostMiniSwe, Premise: testPremise,
	}); !errors.Is(err, ErrUnsupportedCapability) {
		t.Errorf("Start(mini-swe) err = %v, want the matrix refusal", err)
	}
}

// SPEC-044 M16/AC4: the renderer travels with the spawn on the host's SPEC,
// not on the caller's premise text. A takeover re-spawn carries no premise —
// the run's PENDING premise row carries the text, and the chief stores none —
// so a start or resume that hands over no premise must still carry the host's
// first-turn renderer, or the re-adoption closes the row undelivered. A host
// whose spec names no first-turn frame answers nil and is never refused here:
// a premise-less mini-swe re-spawn behaves as it did before CDT-665.
func TestStartAndResumeCarryTheRendererWithNoPremise(t *testing.T) {
	for _, h := range []Host{HostClaudeCode, HostGrok, HostOmp} {
		f := &fakeAgent{}
		a := newFakeAdapter(f)
		eng := newEngine(t)
		if _, err := a.Start(context.Background(), eng, startReq(h)); err != nil {
			t.Fatalf("Start(%s): %v", h, err)
		}
		if _, err := a.Resume(context.Background(), eng, resumeReq(h)); err != nil {
			t.Fatalf("Resume(%s): %v", h, err)
		}
		if len(f.starts) != 2 {
			t.Fatalf("starts = %d, want the start and the resume", len(f.starts))
		}
		for i, verb := range []string{"Start", "Resume"} {
			got := f.starts[i]
			if got.Premise != "" {
				t.Errorf("%s(%s) premise = %q, want empty (the premise row carries the text)",
					verb, h, got.Premise)
			}
			if got.PremiseFrame == nil {
				t.Errorf("%s(%s) carries no premise frame renderer: the re-adoption of a "+
					"pending premise row would close it undelivered", verb, h)
			}
		}
	}

	// The resolution never refuses a premise-less spawn.
	if pf, err := premiseFrameOf(HostMiniSwe, ""); err != nil || pf != nil {
		t.Errorf("premiseFrameOf(mini-swe, \"\") = (%v, %v), want nil and no refusal", pf, err)
	}
	if _, err := premiseFrameOf(Host("codex"), ""); !errors.Is(err, ErrUnknownHost) {
		t.Errorf("premiseFrameOf(codex, \"\") err = %v, want ErrUnknownHost", err)
	}
}

// The integration seam: a real node agent over a real journal, with the
// native runner's child standing in for the host CLI. The steer the adapter
// hands over lands in the child's stdin at the agent's step boundary — the
// never-interrupts mechanic the six probes hold (AC3) — and every journal
// row it wrote is a machine kind, so the adapter added no event kind.
//
// The seam rewrites the launch command to a shell child: the adapter's host
// argv is asserted in TestResumeFollowsTheNamedPathPerHost, and no test may
// exec a host CLI.
//
// CDT-665 widened the child to the session's whole frame order: it reads its
// FIRST stdin frame (the work premise's first-turn frame) into
// $CDT648_TEST_PREMISE_OUT, then the steer frame into
// $CDT648_TEST_STEER_OUT.
type shAgent struct {
	A *agent.Agent
}

func (s *shAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = "sh", []string{"-c",
		`printf '%s\n' '{"type":"session","version":3,"id":"01a1ddda-7a27"}'; ` +
			`read l; printf '%s\n' "$l" >> "$CDT648_TEST_PREMISE_OUT"; ` +
			`read l; printf '%s' "$l" > "$CDT648_TEST_STEER_OUT"`}
	s.A.Runner = agent.Native{Stdout: sessionOut}
	return s.A.Supervise(ctx, eng, req)
}

func (s *shAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return s.A.Stop(ctx, eng, runID, grace)
}

func (s *shAgent) Steer(ctx context.Context, eng *journal.Engine,
	runID, message string) error {
	return s.A.Steer(ctx, eng, runID, message)
}

func (s *shAgent) Status(ctx context.Context, eng *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return s.A.Status(ctx, eng, runID)
}

func TestSteerThroughTheAgentDeliversAtTheBoundary(t *testing.T) {
	eng := newEngine(t)
	out := filepath.Join(t.TempDir(), "steered.txt")
	premiseOut := filepath.Join(t.TempDir(), "first-frame.txt")
	t.Setenv("CDT648_TEST_STEER_OUT", out)
	t.Setenv("CDT648_TEST_PREMISE_OUT", premiseOut)
	const premiseText = "the run's work premise"
	a := &Adapter{Agent: &shAgent{A: agentNative(io.Discard)}}
	errc := make(chan error, 1)
	go func() {
		_, err := a.Start(context.Background(), eng, StartRequest{
			RunID: "run-steer", Host: HostOmp,
			Ticket: "CDT-648", Workflow: "orchestrate", Model: "sonnet",
			Premise: premiseText,
		})
		errc <- err
	}()
	// The steer is handed over while the run runs: the delivery waits for
	// the boundary, it never interrupts a turn.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if runReady("run-steer") && isRunning(t, eng, "run-steer") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := a.Steer(context.Background(), eng, SteerRequest{
		RunID: "run-steer", Host: HostOmp, SessionID: "01a1ddda-7a27",
		Message: steerReq(HostOmp, "").Message,
	}); err != nil {
		t.Fatalf("steer: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatalf("start: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("steered output: %v", err)
	}
	var decoded struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("delivered frame is not JSON: %v (%q)", err, raw)
	}
	if decoded.Type != "steer" ||
		decoded.Message != steerReq(HostOmp, "").Message {
		t.Errorf("delivered frame = %q, want the omp steer frame", raw)
	}

	// CDT-665: the steer rode the SECOND frame — the start's premise reached
	// the session as its first turn, in the host's steerable shape.
	praw, err := os.ReadFile(premiseOut)
	if err != nil {
		t.Fatalf("premise output: %v", err)
	}
	var pframe struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(praw, &pframe); err != nil {
		t.Fatalf("premise frame is not JSON: %v (%q)", err, praw)
	}
	if pframe.Message != premiseText {
		t.Errorf("first frame = %q, want the premise %q", praw, premiseText)
	}

	// The adapter added no event kind and no run state: every row the run
	// carries is one of the machine's closed kinds (CDT-642).
	rows, err := eng.Events(context.Background(), "run-steer")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("the run carried no journal rows")
	}
	known := map[journal.Kind]bool{}
	for _, k := range journal.AllKinds {
		known[k] = true
	}
	for _, e := range rows {
		if !known[e.Kind] {
			t.Errorf("row kind %q is not a machine event kind", e.Kind)
		}
	}

	// Observe surfaces the agent's status reading plus the session id
	// captured at start (AC1, AC2). The runner's output drain finishes
	// shortly after the child exits — the agent is supervisable the moment
	// its process exits — so the capture settles within the drain window.
	deadline = time.Now().Add(5 * time.Second)
	var obs Observation
	for {
		obs, err = a.Observe(context.Background(), eng, "run-steer")
		if err != nil {
			t.Fatalf("observe: %v", err)
		}
		if obs.SessionID == "01a1ddda-7a27" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session id = %q, want the id captured at start", obs.SessionID)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if obs.Report.RunID != "run-steer" || obs.Report.State != "completed" {
		t.Errorf("report = %+v, want the completed run", obs.Report)
	}
}

// runReady reports whether the run has a recorded runner process: the
// handover the steer verb needs before it can record an intent.
func runReady(runID string) bool {
	raw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "runs", "agent", runID+".pid"))
	if err != nil {
		return false
	}
	var rec struct {
		RunnerPID int `json:"runner_pid"`
	}
	return json.Unmarshal(raw, &rec) == nil && rec.RunnerPID > 0
}

// isRunning reports whether the run's replayed state is running.
func isRunning(t *testing.T, eng *journal.Engine, runID string) bool {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		return false
	}
	return st.Status == journal.StatusRunning
}

// newEngine opens one journal file in a private directory and points the
// agent's node state at it (the agent_test.go seam).
func newEngine(t *testing.T) *journal.Engine {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DEVTEAM_MROOT", dir)
	t.Setenv("DEVTEAM_RUN_DB", filepath.Join(dir, "run.db"))
	// CDT-669: a wide stall limit makes the steer clock-independent. The
	// watchdog beat is half the stall limit (clamped by heartbeatFloor), so the
	// 1 s default checks liveness every 500 ms against the journal's
	// second-granularity heartbeat TS, and a starved beat on a loaded runner
	// reads the live run as past its limit (ErrSteerLost). No test here needs
	// the limit to fire, so the fixture carries the wide window (CDT-656).
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	t.Setenv("DEVTEAM_RUNNER", "native")
	eng, err := journal.OpenPath(context.Background(), os.Getenv("DEVTEAM_RUN_DB"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

// agentNative is an agent whose runner children write nowhere the test
// output reads.
func agentNative(out io.Writer) *agent.Agent {
	return &agent.Agent{Runner: agent.Native{Stdout: out, Stderr: io.Discard}}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-679 — the ACP client handshake opens the Grok session
// ---------------------------------------------------------------------------

// The client frames of probe P-GK-ACP-1 (/tmp/cdt661-acp2-C1ruMk/req.jsonl,
// grok 1.0.92, 2026-11-24) — the P-GK-CTR-3c adapter constraint, client
// capabilities terminal: false — live in the probe transcript, not in a test
// const. Byte-exactness is the point: the host answers nothing before these
// bytes, so the encoding the spec owns is the contract, and the fixture is the
// one place those bytes are written down. The agent lane reads the same file
// (control-plane/agent/agent_test.go, acpHandshakeFrames).
const (
	// acpTranscriptFrames is the line count of the recorded server frames —
	// the transcript's first lines, the ones the probe's child answered with.
	acpTranscriptFrames = 4
	// acpClientFrames is the count of the client frames that follow them, and
	// acpCWDToken stands where the probe named its scratch directory.
	acpClientFrames = 3
	acpCWDToken     = "__CWD__"
)

// acpProbeFrames reads the probe transcript into its non-empty lines: the
// recorded server frames, then the recorded client frames.
func acpProbeFrames(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "grok-acp-session-frames.jsonl"))
	if err != nil {
		t.Fatalf("read the recorded probe transcript: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) != acpTranscriptFrames+acpClientFrames {
		t.Fatalf("the transcript carries %d frames, want the %d recorded answers "+
			"and the %d client frames", len(lines), acpTranscriptFrames, acpClientFrames)
	}
	return lines
}

// acpProbeClientFrames is the probe's client half — the three frames the host
// needed before it answered anything, naming cwd in its session/new request.
func acpProbeClientFrames(t *testing.T, cwd string) []string {
	t.Helper()
	lines := acpProbeFrames(t)[acpTranscriptFrames:]
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.ReplaceAll(l, acpCWDToken, cwd)
	}
	return out
}

// AC1: the Grok spec carries the handshake as data — the P-GK-ACP-1 shapes in
// order, naming the cwd the child inherited — and no other host names one.
func TestGrokHandshakeFramesAreTheProbeShapes(t *testing.T) {
	if specs[HostGrok].HandshakeFrames == nil {
		t.Fatal("the Grok spec names no client handshake: a Grok run spawns a child " +
			"that idles forever waiting for its client")
	}
	got := specs[HostGrok].HandshakeFrames("/tmp/cdt679-probe")
	want := acpProbeClientFrames(t, "/tmp/cdt679-probe")
	if len(got) != len(want) {
		t.Fatalf("handshake = %d frames, want the three the probe sent", len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("frame %d = %s\n            want %s", i, got[i], want[i])
		}
	}
	for _, h := range []Host{HostClaudeCode, HostOmp, HostMiniSwe} {
		if specs[h].HandshakeFrames != nil {
			t.Errorf("%s names a client handshake: its host opens the session on its "+
				"own transport, so its start must be unchanged", h)
		}
		if frames := handshakeFramesOf(h); frames != nil {
			t.Errorf("handshakeFramesOf(%s) answers frames, want nil", h)
		}
	}
}

// AC1: the handshake rides every Grok spawn — the start and the takeover
// re-spawn alike — because each spawn's child is a new ACP agent.
func TestHandshakeFramesRideEveryGrokSpawn(t *testing.T) {
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	eng := newEngine(t)
	if _, err := a.Start(context.Background(), eng, startReq(HostGrok)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := a.Resume(context.Background(), eng, resumeReq(HostGrok)); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if len(f.starts) != 2 {
		t.Fatalf("starts = %d, want the start and the resume", len(f.starts))
	}
	for i, verb := range []string{"Start", "Resume"} {
		hs := f.starts[i].Handshake
		if hs == nil {
			t.Fatalf("%s carries no client handshake: the re-spawn's child is a new "+
				"ACP agent that answers nothing until its client speaks", verb)
		}
		if got := hs("/tmp/wt"); len(got) != acpClientFrames ||
			got[acpClientFrames-1] != acpProbeClientFrames(t, "/tmp/wt")[acpClientFrames-1] {
			t.Errorf("%s handshake = %v, want the three probe frames naming the cwd", verb, got)
		}
	}
	for _, h := range []Host{HostClaudeCode, HostOmp} {
		ff := &fakeAgent{}
		if _, err := newFakeAdapter(ff).Start(context.Background(), eng, startReq(h)); err != nil {
			t.Fatalf("Start(%s): %v", h, err)
		}
		if ff.lastStart().Handshake != nil {
			t.Errorf("Start(%s) carries a handshake, want nil — its start is unchanged", h)
		}
	}
}

// AC3: the capture reads the JSON-RPC error off the session/new response, so
// the node agent can name the halt without parsing host output. A frame that
// answers with a result, a notification, and any answer after the session
// opened are not handshake failures.
func TestCaptureReportsTheSessionNewRefusal(t *testing.T) {
	const refusal = `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,` +
		`"message":"couldn't create session"}}`
	cap := NewCapture(HostGrok)
	for _, l := range []string{
		`{"jsonrpc":"2.0","method":"_x.ai/session/setup","params":{"sessionId":null}}`,
		`{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1}}`,
	} {
		if _, err := io.WriteString(cap, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if got := cap.HandshakeError(); got != "" {
		t.Errorf("HandshakeError = %q before the answer, want empty", got)
	}
	if _, err := io.WriteString(cap, refusal+"\n"); err != nil {
		t.Fatal(err)
	}
	got := cap.HandshakeError()
	if !strings.Contains(got, "couldn't create session") || !strings.Contains(got, "-32603") {
		t.Errorf("HandshakeError = %q, want the code and message of the refusal", got)
	}
	if cap.SessionID() != "" {
		t.Errorf("SessionID = %q, want empty: an error response names no session",
			cap.SessionID())
	}

	// After the session opens, the same id is a prompt answer: the premise
	// frame and the steer frame reuse the request-id space (the transport
	// echoes it and nothing correlates on it), so a late error never reopens
	// a completed handshake.
	opened := NewCapture(HostGrok)
	for _, l := range []string{
		`{"jsonrpc":"2.0","id":1,"result":{"sessionId":"sess-acp-1"}}`,
		refusal,
	} {
		if _, err := io.WriteString(opened, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if opened.SessionID() != "sess-acp-1" {
		t.Fatalf("SessionID = %q, want the captured id", opened.SessionID())
	}
	if got := opened.HandshakeError(); got != "" {
		t.Errorf("HandshakeError = %q after the session opened, want empty", got)
	}
	// A host with no client-opened transport carries no handshake reading.
	if NewCapture(HostClaudeCode).HandshakeError() != "" {
		t.Error("the Claude Code capture reports a handshake error")
	}
}

// acpShAgent is the CDT-679 integration seam: a real node agent over a real
// journal whose child stands in for `grok agent --always-approve stdio`. The
// child consumes the three client frames its stdin is fed, answers with the
// recorded probe transcript, and reads its next frame — the premise's
// session/prompt — into $CDT679_TEST_PROMPT_OUT. No test execs a host CLI.
type acpShAgent struct{ A *agent.Agent }

const acpShChild = `read a; read b; read c; ` +
	`printf '%s\n%s\n%s\n' "$a" "$b" "$c" > "$CDT679_TEST_HANDSHAKE_OUT"; ` +
	`sed -n '1p;4p' "$CDT679_TEST_TRANSCRIPT"; ` +
	`read p; printf '%s\n' "$p" > "$CDT679_TEST_PROMPT_OUT"`

func (s *acpShAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = "sh", []string{"-c", acpShChild}
	s.A.Runner = agent.Native{Stdout: sessionOut}
	return s.A.Supervise(ctx, eng, req)
}

func (s *acpShAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return s.A.Stop(ctx, eng, runID, grace)
}

func (s *acpShAgent) Steer(ctx context.Context, eng *journal.Engine,
	runID, message string) error {
	return s.A.Steer(ctx, eng, runID, message)
}

func (s *acpShAgent) Status(ctx context.Context, eng *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return s.A.Status(ctx, eng, runID)
}

// AC1/AC2/AC4 end to end on the real host spec: the node agent writes the
// probe's three frames in order, the capture reads result.sessionId off the
// session/new response of the recorded transcript, the premise renders as the
// first session/prompt naming that id, and the pair closes delivered.
func TestGrokACPSessionOpensThroughTheAgent(t *testing.T) {
	eng := newEngine(t)
	dir := t.TempDir()
	handshakeOut := filepath.Join(dir, "handshake.txt")
	promptOut := filepath.Join(dir, "prompt.txt")
	t.Setenv("CDT679_TEST_HANDSHAKE_OUT", handshakeOut)
	t.Setenv("CDT679_TEST_PROMPT_OUT", promptOut)
	t.Setenv("CDT679_TEST_TRANSCRIPT", filepath.Join("testdata", "grok-acp-session-frames.jsonl"))
	const wantSession = "01a20e68-d7e1-7bc0-9eb8-915deef0e64b"

	a := &Adapter{Agent: &acpShAgent{A: agentNative(io.Discard)}}
	runID := "run-acp"
	if _, err := a.Start(context.Background(), eng, StartRequest{
		RunID: runID, Host: HostGrok,
		Ticket: "CDT-679", Workflow: "orchestrate", Model: "sonnet",
		Premise: testPremise,
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	raw, err := os.ReadFile(handshakeOut)
	if err != nil {
		t.Fatalf("handshake output: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) != acpClientFrames {
		t.Fatalf("the child read %d frames, want the three the probe sent: %q", len(lines), raw)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	wantFrames := acpProbeClientFrames(t, wd)
	for i := range wantFrames {
		if lines[i] != wantFrames[i] {
			t.Errorf("frame %d = %s\n            want %s", i, lines[i], wantFrames[i])
		}
	}
	var sessionNew struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  struct {
			Cwd        string   `json:"cwd"`
			MCPServers []string `json:"mcpServers"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &sessionNew); err != nil {
		t.Fatalf("session/new frame is not JSON: %v (%q)", err, lines[2])
	}
	if sessionNew.JSONRPC != "2.0" || sessionNew.ID != 1 ||
		sessionNew.Method != "session/new" || sessionNew.Params.MCPServers == nil {
		t.Errorf("session/new frame = %q, want the probe's frame shape", lines[2])
	}
	if sessionNew.Params.Cwd != wd {
		t.Errorf("session/new names cwd %q, want the directory the child inherited %q",
			sessionNew.Params.Cwd, wd)
	}

	// The premise is the frame after the handshake, and it names the session
	// the transcript's session/new response opened.
	praw, err := os.ReadFile(promptOut)
	if err != nil {
		t.Fatalf("premise output: %v", err)
	}
	var prompt struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  struct {
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"prompt"`
		} `json:"params"`
	}
	if err := json.Unmarshal(praw, &prompt); err != nil {
		t.Fatalf("premise frame is not JSON: %v (%q)", err, praw)
	}
	if prompt.Method != "session/prompt" || prompt.Params.SessionID != wantSession {
		t.Errorf("premise frame = %q, want the session/prompt naming %s", praw, wantSession)
	}
	if len(prompt.Params.Prompt) != 1 || prompt.Params.Prompt[0].Text != testPremise {
		t.Errorf("premise frame carries %v, want the premise text", prompt.Params.Prompt)
	}

	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	handshakeRow := effectRow(t, eng, runID, "agent:handshake:"+runID+"#1")
	if handshakeRow.Pending() {
		t.Errorf("the handshake intent is pending: %+v", handshakeRow)
	}
	premiseRow := effectRow(t, eng, runID, "agent:premise:"+runID+"#1")
	if !strings.Contains(string(premiseRow.Outcome), `"delivered":true`) {
		t.Errorf("premise outcome %s, want delivered true", premiseRow.Outcome)
	}
	if !strings.Contains(string(premiseRow.Outcome), `"session_id":"`+wantSession+`"`) {
		t.Errorf("premise outcome %s does not name the captured session", premiseRow.Outcome)
	}
}

// effectRow is the record of one effect key on the replayed state.
func effectRow(t *testing.T, eng *journal.Engine, runID, key string) journal.RecordedEffect {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range st.Effects {
		if e.Key == key {
			return e
		}
	}
	t.Fatalf("run %s carries no effect keyed %s", runID, key)
	return journal.RecordedEffect{}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-690 AC2 — the capture retains the session's visible text
// ---------------------------------------------------------------------------

// The session banner is the line the node agent scans this tail for
// (skills/orchestrate/steps/12-wrap.md § Print).
const sessionBanner = "Orchestration complete for CDT-690"

// writeLines feeds a capture a stream the way a runner drain does: every line
// carries its own newline.
func writeLines(t *testing.T, cap *Capture, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if _, err := io.WriteString(cap, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
}

// acpChunkFrame is one Grok ACP agent_message_chunk notification carrying text
// — the frame of probe P-GK-ACP-1's session stream. The text is marshalled, so
// a payload quote or newline cannot break the frame.
func acpChunkFrame(text string) string {
	raw, err := json.Marshal(text)
	if err != nil {
		panic("marshal a chunk: " + err.Error())
	}
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":` +
		`"01a20e68-d7e1-7bc0-9eb8-915deef0e64b","update":{"sessionUpdate":` +
		`"agent_message_chunk","content":{"type":"text","text":` + string(raw) + `}}}}`
}

// acpUpdateFrame is a Grok ACP session/update notification of another kind:
// it carries no message text.
func acpUpdateFrame(kind string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":` +
		`"01a20e68-d7e1-7bc0-9eb8-915deef0e64b","update":{"sessionUpdate":"` + kind + `"}}}`
}

// ompDeltaFrame is one omp streamed text_delta event (matrix (b) P-OMP-C-B).
func ompDeltaFrame(text string) string {
	raw, err := json.Marshal(text)
	if err != nil {
		panic("marshal a delta: " + err.Error())
	}
	return `{"type":"message_update","assistantMessageEvent":{"type":"text_delta",` +
		`"contentIndex":0,"delta":` + string(raw) + `}}`
}

// acpSessionNewResponse is the ACP frame that opens the session (probe
// P-GK-ACP-1: the session/new answer, request id 1).
const acpSessionNewResponse = `{"jsonrpc":"2.0","id":1,"result":{"sessionId":` +
	`"01a20e68-d7e1-7bc0-9eb8-915deef0e64b","models":{"currentModelId":"sonnet"}}}`

// AC2: each host's session text comes out of its own frame shape, the streamed
// chunks are joined into lines, and a frame that carries no session text
// contributes nothing. This tail is what the node agent scans for the
// workflow's banner — the decode is the capture's, never the agent's.
func TestCaptureKeepsTheSessionTextTailPerHost(t *testing.T) {
	cases := []struct {
		name  string
		host  Host
		lines []string
		want  []string
	}{
		{
			"grok ACP chunks join into lines, other updates are silent",
			HostGrok,
			[]string{
				acpSessionNewResponse,
				acpUpdateFrame("agent_thought_chunk"),
				acpChunkFrame("Working on "),
				acpChunkFrame("CDT-690.\n"),
				acpChunkFrame(sessionBanner + "\n"),
				acpChunkFrame("Timeline:\n"),
				acpUpdateFrame("tool_call"),
			},
			[]string{"Working on CDT-690.", sessionBanner, "Timeline:"},
		},
		{
			"grok ACP: a chunk spells a line across frames",
			HostGrok,
			[]string{acpChunkFrame("Orches"), acpChunkFrame("tration complete "),
				acpChunkFrame("for CDT-690\n")},
			[]string{sessionBanner},
		},
		{
			"grok ACP: a non-frame line is not session text",
			HostGrok,
			[]string{acpChunkFrame("hello\n"), "grok: warning: legacy flag"},
			[]string{"hello"},
		},
		{
			"grok headless json result is not session text",
			HostGrok,
			[]string{`{"sessionId":"01a1dddd-7681-7242-961b-303ae89a105a",` +
				`"stopReason":"end_turn","text":"OK","isError":null}`},
			nil,
		},
		{
			"omp deltas are the text; the repeat frame and the session frame are silent",
			HostOmp,
			[]string{
				`{"type":"session","version":3,"id":"01a1ddda-7a27-760e-bd6c-a123b85f0b5e",` +
					`"timestamp":"2026-11-15T06:17:25.287Z","cwd":"/tmp/omp-probe-627"}`,
				ompDeltaFrame("PONG\n"),
				`{"type":"message_end","assistantMessageEvent":{"type":"message_end",` +
					`"text":"PONG\n"}}`,
				ompDeltaFrame(sessionBanner + "\n"),
				`{"id":"p1","type":"response","command":"steer","success":true}`,
			},
			[]string{"PONG", sessionBanner},
		},
		{
			"claude code stream-json assistant message, content blocks joined",
			HostClaudeCode,
			[]string{
				`{"type":"system","subtype":"init","cwd":"/tmp/x",` +
					`"session_id":"462ad42c-1750-4324-9bfa-15e5fcc3dc0f","tools":["Task"]}`,
				`{"type":"assistant","message":{"content":[{"type":"text","text":"First.\n"},` +
					`{"type":"tool_use","id":"t1","name":"Bash","input":{}},` +
					`{"type":"text","text":"` + sessionBanner + `\n"}]}}`,
				`{"type":"result","session_id":"462ad42c-1750-4324-9bfa-15e5fcc3dc0f"}`,
			},
			[]string{"First.", sessionBanner},
		},
		{
			"mini-swe names no framing, so its lines are the session text",
			HostMiniSwe,
			[]string{"$ ls", sessionBanner},
			[]string{"$ ls", sessionBanner},
		},
		{
			"a host outside the closed host set streams plain text too",
			Host("no-such-host"),
			[]string{sessionBanner},
			[]string{sessionBanner},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			cap := NewCapture(tc.host)
			writeLines(t, cap, tc.lines...)
			got := cap.SessionTail()
			if len(got) != len(tc.want) {
				t.Fatalf("SessionTail = %q, want %q", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("SessionTail = %q, want %q", got, tc.want)
				}
			}
		})
	}
}

// AC2: the scan is bounded. The capture keeps the newest sessionTailLines
// lines and drops the oldest, so a long session costs a fixed window.
func TestCaptureTailKeepsTheNewestLines(t *testing.T) {
	cap := NewCapture(HostMiniSwe)
	total := sessionTailLines + 72
	for i := 1; i <= total; i++ {
		writeLines(t, cap, fmt.Sprintf("line %d", i))
	}
	got := cap.SessionTail()
	if len(got) != sessionTailLines {
		t.Fatalf("tail length = %d, want the bound %d", len(got), sessionTailLines)
	}
	if want := fmt.Sprintf("line %d", total-sessionTailLines+1); got[0] != want {
		t.Errorf("oldest retained line = %q, want %q", got[0], want)
	}
	if want := fmt.Sprintf("line %d", total); got[len(got)-1] != want {
		t.Errorf("newest line = %q, want %q", got[len(got)-1], want)
	}
}

// The tail carries completed lines only: text that has not reached a line end
// is still growing. Decoded text that never ends a line is capped at
// sessionTailBytes, keeping the newest bytes — a chattering session cannot grow
// the retained text without bound.
func TestCaptureTailHoldsNoUnfinishedLine(t *testing.T) {
	cap := NewCapture(HostGrok)
	if _, err := io.WriteString(cap, acpChunkFrame(sessionBanner)); err != nil {
		t.Fatal(err)
	}
	if got := cap.SessionTail(); len(got) != 0 {
		t.Errorf("SessionTail = %q, want none — the line has no end yet", got)
	}

	chunk := acpChunkFrame(strings.Repeat("x", 4<<10))
	for i := 0; i < 20; i++ { // 80 KiB of session text, no line end
		if _, err := io.WriteString(cap, chunk+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := io.WriteString(cap, acpChunkFrame("\ny")+"\n"); err != nil {
		t.Fatal(err)
	}
	got := cap.SessionTail()
	if len(got) != 1 {
		t.Fatalf("SessionTail = %d lines, want the one completed line", len(got))
	}
	if len(got[0]) != sessionTailBytes {
		t.Errorf("completed line length = %d, want the newest %d bytes",
			len(got[0]), sessionTailBytes)
	}
	// The text after the cap point is what survives. The cap falls inside a
	// word, so the line it cut keeps the tail of the next one — "yz", not "z".
	writeLines(t, cap, acpChunkFrame("z\n"))
	if again := cap.SessionTail(); len(again) != 2 || again[1] != "yz" {
		t.Errorf("SessionTail = %d lines ending %q, want 2 lines ending in yz",
			len(again), again[max(0, len(again)-1)])
	}
}

// The tail reading is a copy: a caller cannot grow or reorder the capture's
// buffer through it.
func TestCaptureTailReturnsACopy(t *testing.T) {
	cap := NewCapture(HostMiniSwe)
	writeLines(t, cap, "one", "two")
	got := cap.SessionTail()
	got[0] = "tampered"
	if again := cap.SessionTail(); again[0] != "one" {
		t.Errorf("SessionTail after the caller wrote to it = %q, want %q", again, "one")
	}
}

// AC2: the tail rides beside the session id and the handshake refusal on the
// same stream — reading the text never costs a transport reading.
func TestCaptureTailCoexistsWithTheTransportReadings(t *testing.T) {
	cap := NewCapture(HostGrok)
	writeLines(t, cap,
		`{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{}}}`,
		acpSessionNewResponse,
		acpChunkFrame(sessionBanner+"\n"),
	)
	if got := cap.SessionID(); got != "01a20e68-d7e1-7bc0-9eb8-915deef0e64b" {
		t.Errorf("SessionID = %q, want the id the session/new response names", got)
	}
	if got := cap.HandshakeError(); got != "" {
		t.Errorf("HandshakeError = %q, want none", got)
	}
	if got := cap.SessionTail(); len(got) != 1 || got[0] != sessionBanner {
		t.Errorf("SessionTail = %q, want the banner line", got)
	}
	if _, err := journal.ParseTS(cap.LastOutputTS()); err != nil {
		t.Errorf("LastOutputTS = %q: %v", cap.LastOutputTS(), err)
	}
}

// CDT-695 AC2/AC3: the steer frame's need for a session id is spec-table data.
// Grok's ACP frame names the session it addresses; the Claude Code stream-json
// and omp RPC frames name none, so their corrections are ungated. mini-swe has
// no steerable route, and an unknown host has no spec to read — Adapter.Steer's
// route() and specOf refusals are that host's gate.
func TestSteerFrameNeedsSessionPredicate(t *testing.T) {
	cases := []struct {
		name string
		host Host
		want bool
	}{
		{"grok names params.sessionId", HostGrok, true},
		{"claude code user frame names no session", HostClaudeCode, false},
		{"omp steer frame names no session", HostOmp, false},
		{"mini-swe has no steer route", HostMiniSwe, false},
		{"unspecified host", Host(""), false},
		{"unknown host", Host("codex"), false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if got := SteerFrameNeedsSession(tc.host); got != tc.want {
				t.Errorf("SteerFrameNeedsSession(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}
