package hostadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
		{HostGrok, CapResume, VerdictSupported, true, "P-GK-ACP-4"},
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

// AC4: resume rides the matrix named path of the host — for the headless
// hosts a distinct headless invocation, not their steerable launch (review B1)
// — with one spelling of the continue option (review B2). Grok is the host
// whose named path IS its steerable launch: the ACP transport (SPEC-044
// CDT-760 AC1), asserted in TestGrokResumeRidesTheACPTransport.
func TestResumeFollowsTheNamedPathPerHost(t *testing.T) {
	cases := []struct {
		name    string
		req     ResumeRequest
		wantCmd string
		wantSub []string
	}{
		{"claude code -p --resume (P-CC-A)", resumeReq(HostClaudeCode), "claude",
			[]string{"-p", "--resume", "sess-123"}},
		{"grok ACP load (CDT-760: the steerable launch argv)", resumeReq(HostGrok), "grok",
			[]string{"agent", "--always-approve", "stdio"}},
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
			// Review B1 regression, scoped by SPEC-044 CDT-760: a headless
			// resume never rides the steerable transport (grok agent stdio).
			// The host whose resume route is the ACP transport is the named
			// exception — its argv IS the steerable launch, and that is what
			// keeps the argv and the handshake on one transport.
			if specs[tc.req.Host].ACPResume == nil {
				for _, banned := range []string{"agent", "stdio"} {
					for _, arg := range got.Args {
						if arg == banned {
							t.Errorf("resume args %q carry the steerable launch token %q",
								got.Args, banned)
						}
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

	// SPEC-044 CDT-760: Grok's resume rides ACP by session id, so the two
	// headless variants (the newest-in-cwd continue, the fork into a new id)
	// refuse on their matrix cell — the ACP transport names no equivalent.
	// They never fall back to the headless argv that made the incident.
	for _, variant := range []ResumeRequest{
		{RunID: "run-1", Host: HostGrok, Continue: true},
		{RunID: "run-1", Host: HostGrok, SessionID: "sess-123", Fork: true},
	} {
		f := &fakeAgent{}
		_, err = newFakeAdapter(f).Resume(context.Background(), nil, variant)
		if !errors.As(err, &ref) {
			t.Fatalf("grok resume %+v err = %v, want a Refusal", variant, err)
		}
		if ref.Cell.Host != HostGrok || ref.Cell.Capability != CapResume {
			t.Errorf("grok variant refusal cell = %+v, want the grok × resume cell",
				ref.Cell)
		}
		if f.startCount() != 0 {
			t.Errorf("the grok resume variant %+v reached the node agent", variant)
		}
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
		{HostGrok, []string{`"method":"session/prompt"`, `"sessionId":"sess-123"`, `"id":3`}},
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
	// The steer id space starts above the handshake ids 0/1/2: the first
	// steer is id 3 and each later steer increments (SPEC-057 CDT-855-C1 AC2).
	for i, want := range []string{`"id":3`, `"id":4`} {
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
		// The premise here is plain text, so the namespace rewrites nothing — and
		// it stays pinned so an exported operator value cannot move the frame.
		t.Setenv(EnvGrokSkillNamespace, "dev-team-edge")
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

	t.Run("omp RPC prompt command", func(t *testing.T) {
		render, err := PremiseRoute(HostOmp)
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		frame, ok := render("", testPremise, 1)
		if !ok {
			t.Fatal(`the {"type":"prompt"} command names no session: it renders at once`)
		}
		var f struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal([]byte(frame), &f); err != nil {
			t.Fatalf("frame is not JSON: %v (%q)", err, frame)
		}
		if f.Type != "prompt" || f.Message != testPremise {
			t.Errorf("frame = %q, want the omp prompt frame carrying the premise", frame)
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

// SPEC-054 ### CDT-912 AC2 at the adapter seam: the premise a
// premise_undelivered resume re-sends travels to the node agent as the spawn's
// own premise, with the host's first-turn renderer gated exactly as a start's
// is, and no continue prompt rides it. The prompt leg is the other half: on the
// loaded-session route the prompt lands and no premise does, and on a route that
// loads no session (SPEC-054 AC8's gate) the prompt is dropped.
func TestTheResumeCarriesThePremiseOrThePromptNeverBoth(t *testing.T) {
	const prompt = "You are chiefd run run-1 working ticket CDT-648. Chief unloaded " +
		"and restarted your runner."

	// The premise leg on the Grok `session/load` route.
	f := &fakeAgent{}
	req := resumeReq(HostGrok)
	req.Premise = testPremise
	req.ContinuePrompt = prompt
	if _, err := newFakeAdapter(f).Resume(context.Background(), nil, req); err != nil {
		t.Fatalf("Resume(grok) with the premise: %v", err)
	}
	got := f.lastStart()
	if got.Premise != testPremise {
		t.Errorf("the load-route resume carried premise %q, want the journaled text: %q",
			got.Premise, testPremise)
	}
	if got.Continue != "" {
		t.Errorf("the premise resume carried the continue prompt %q; the session that "+
			"never took its premise is owed the premise (AC2)", got.Continue)
	}
	if got.PremiseFrame == nil {
		t.Error("the premise resume carries no first-turn renderer: its first turn " +
			"would be written by no frame")
	}
	if got.Handshake == nil {
		t.Fatal("the Grok load route carries no handshake")
	}
	frames := got.Handshake("/tmp/wt-912")
	if m := acpFrameMethod(t, frames[acpLoadClientFrames-1]); m != "session/load" {
		t.Fatalf("the route under proof writes %q, want session/load", m)
	}

	// The prompt leg on the same loaded-session route.
	fp := &fakeAgent{}
	pReq := resumeReq(HostGrok)
	pReq.ContinuePrompt = prompt
	if _, err := newFakeAdapter(fp).Resume(context.Background(), nil, pReq); err != nil {
		t.Fatalf("Resume(grok) with the prompt: %v", err)
	}
	pGot := fp.lastStart()
	if pGot.Continue != prompt {
		t.Errorf("the load-route resume carried prompt %q, want %q (AC8)",
			pGot.Continue, prompt)
	}
	if pGot.ContinueFrame == nil {
		t.Error("the load-route resume carries no prompt renderer")
	}
	if pGot.Premise != "" {
		t.Errorf("the prompt resume carried premise %q, want none", pGot.Premise)
	}

	// AC8's gate: a headless resume loads no session over the transport, so the
	// prompt rides none of it.
	fh := &fakeAgent{}
	hReq := resumeReq(HostClaudeCode)
	hReq.ContinuePrompt = prompt
	if _, err := newFakeAdapter(fh).Resume(context.Background(), nil, hReq); err != nil {
		t.Fatalf("Resume(claude-code): %v", err)
	}
	if got := fh.lastStart(); got.Continue != "" {
		t.Errorf("the headless resume carried the continue prompt %q; it rides the "+
			"loaded-session route alone (AC8)", got.Continue)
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
// CDT-665 and CDT-952 widened the child to the session's whole frame order: it
// discards the launch get_state, reads the work premise's prompt frame into
// $CDT648_TEST_PREMISE_OUT, then the correction's steer frame into
// $CDT648_TEST_STEER_OUT.
type shAgent struct {
	A *agent.Agent
}

func (s *shAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	// The child streams the omp boundary frame (SPEC-044 ### CDT-882 AC3, probe
	// P-OMP-HALT-1: `tool_execution_start` is this route's tool frame). With the
	// decoder wired, the CDT-828 AC1 queue gate is live on this transport — the
	// correction waits for the boundary instead of the fail-open write — so the
	// stream has to carry one, and it lands after the intent row's stamp.
	req.Command, req.Args = "sh", []string{"-c",
		`printf '%s\n' '{"type":"session","version":3,"id":"01a1ddda-7a27"}'; ` +
			`read -r l; read -r l; printf '%s\n' "$l" >> "$CDT648_TEST_PREMISE_OUT"; ` +
			`sleep 1; ` +
			`printf '%s\n' '{"type":"tool_execution_start","toolCallId":"c1","toolName":"bash"}'; ` +
			`read -r l; printf '%s' "$l" > "$CDT648_TEST_STEER_OUT"`}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

func (s *shAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return s.A.Stop(ctx, eng, runID, grace)
}

func (s *shAgent) Steer(ctx context.Context, eng *journal.Engine,
	runID, message string) error {
	return s.A.Steer(ctx, eng, runID, message)
}

// SteerFrame makes the seam a FrameSteerer, the way the real *agent.Agent is:
// the adapter hands the frame renderer down so the injected frame carries the
// seq of the intent row (SPEC-044 ### CDT-854 AC1).
func (s *shAgent) SteerFrame(ctx context.Context, eng *journal.Engine,
	runID, message string, render func(intentSeq int64) string) error {
	return s.A.SteerFrame(ctx, eng, runID, message, render)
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
	if decoded.Type != "steer" {
		t.Errorf("delivered frame = %q, want the omp steer frame", raw)
	}
	// The frame carries the steer text and the link the session needs: the
	// journal seq of this correction's own intent row, so a card the session
	// writes from it can name that seq and stand (SPEC-044 ### CDT-854 AC1).
	wantSeq := effectRow(t, eng, "run-steer", "agent:steer:run-steer#1").Seq
	wantText := steerReq(HostOmp, "").Message + correctionTag(wantSeq)
	if decoded.Message != wantText {
		t.Errorf("delivered frame message = %q, want %q", decoded.Message, wantText)
	}

	// CDT-665 and CDT-952: after the launch get_state, the start's premise rode
	// the prompt frame and the correction rode the following steer frame.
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
	if pframe.Type != "prompt" || pframe.Message != premiseText {
		t.Errorf("premise frame = %q, want the omp prompt carrying %q", praw, premiseText)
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
// re-spawn alike — because each spawn's child is a new ACP agent. The start
// opens its session with `session/new`; the resume loads the captured session
// with `session/load` (SPEC-044 CDT-760 AC1) — the same transport, the frame
// that answers the verb.
func TestHandshakeFramesRideEveryGrokSpawn(t *testing.T) {
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	eng := newEngine(t)
	if _, err := a.Start(context.Background(), eng, startReq(HostGrok)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	grokResume := resumeReq(HostGrok)
	grokResume.SessionID = acpLoadedSession // the id of the recorded load probe
	if _, err := a.Resume(context.Background(), eng, grokResume); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if len(f.starts) != 2 {
		t.Fatalf("starts = %d, want the start and the resume", len(f.starts))
	}
	wants := [][]string{
		acpProbeClientFrames(t, "/tmp/wt"),     // Start: session/new
		acpProbeLoadClientFrames(t, "/tmp/wt"), // Resume: session/load
	}
	for i, verb := range []string{"Start", "Resume"} {
		hs := f.starts[i].Handshake
		if hs == nil {
			t.Fatalf("%s carries no client handshake: the re-spawn's child is a new "+
				"ACP agent that answers nothing until its client speaks", verb)
		}
		got := hs("/tmp/wt")
		if len(got) != acpClientFrames {
			t.Fatalf("%s handshake = %d frames, want the three the probe sent: %v",
				verb, len(got), got)
		}
		for j, want := range wants[i] {
			if got[j] != want {
				t.Errorf("%s handshake frame %d = %s\n%s want %s",
					verb, j, got[j], strings.Repeat(" ", len(verb)+len(" handshake frame  = ")), want)
			}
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

// AC1 (CDT-807): the load route reads its own frame. The resume's handshake
// sends `session/load` under a request id of its own — the id is client-chosen
// JSON-RPC and the host's answer echoes it (P-GK-ACP-1 answered initialize id 0
// and session/new id 1; the recorded P-GK-ACP-4 answer echoed the id the probe
// sent) — so a refused load is read as the load frame's refusal and named for
// that frame, and a start keeps reading the refusal of `session/new`. The
// session-id reading of the load transport stays indifferent to the id: the
// recorded transcript answers under the probe's id and the route reads it.
func TestLoadRouteReadsItsOwnRequestID(t *testing.T) {
	refusal := `{"jsonrpc":"2.0","id":%d,"error":{"code":-32603,` +
		`"message":"session load was superseded"}}`
	if acpSessionLoadRequestID == acpSessionNewRequestID {
		t.Fatal("the load frame shares session/new's request id: a refusal " +
			"cannot name the frame the host refused")
	}

	// The load route reads the answer to the id it sent, and names that frame.
	load := NewCaptureRoute(HostGrok, acpLoadedSessionID(), acpLoadSessionFrame)
	writeLines(t, load,
		fmt.Sprintf(refusal, acpInitializeRequestID),
		fmt.Sprintf(refusal, acpSessionNewRequestID),
	)
	if got := load.HandshakeError(); got != "" {
		t.Errorf("HandshakeError = %q, want empty: the load route sent neither id", got)
	}
	writeLines(t, load, fmt.Sprintf(refusal, acpSessionLoadRequestID))
	if got := load.HandshakeError(); !strings.Contains(got, "session load was superseded") ||
		!strings.Contains(got, "-32603") {
		t.Errorf("HandshakeError = %q, want the code and message of the load refusal", got)
	}
	if got := load.HandshakeSessionFrame(); got != "session/load" {
		t.Errorf("HandshakeSessionFrame = %q, want the frame the load route sent", got)
	}

	// The start route stays keyed on session/new's id.
	start := NewCapture(HostGrok)
	writeLines(t, start,
		fmt.Sprintf(refusal, acpSessionLoadRequestID),
		fmt.Sprintf(refusal, acpSessionNewRequestID),
	)
	if got := start.HandshakeError(); !strings.Contains(got, "session load was superseded") {
		t.Errorf("the start capture read %q, want the refusal answering session/new's id", got)
	}
	if got := start.HandshakeSessionFrame(); got != "session/new" {
		t.Errorf("HandshakeSessionFrame = %q, want the start's frame", got)
	}

	// The load transport's session-id reading ignores the id: the frame that
	// names result._meta.sessionId is the load answer, whichever id it carries.
	for _, id := range []int{acpSessionLoadRequestID, acpSessionNewRequestID} {
		cap := NewCaptureRoute(HostGrok, acpLoadedSessionID(), acpLoadSessionFrame)
		writeLines(t, cap, fmt.Sprintf(
			`{"jsonrpc":"2.0","id":%d,"result":{"_meta":{"sessionId":%q}}}`,
			id, acpLoadedSession))
		if got := cap.SessionID(); got != acpLoadedSession {
			t.Errorf("the load capture read %q from an answer under id %d, want %q — "+
				"the id is the client's, the frame is the load answer",
				got, id, acpLoadedSession)
		}
	}
}

// acpShAgent is the CDT-679 integration seam: a real node agent over a real
// journal whose child stands in for `grok agent --always-approve stdio`. The
// child consumes the three client frames its stdin is fed, answers with the
// recorded probe transcript, and reads its next frame — the premise's
// session/prompt — into $CDT679_TEST_PROMPT_OUT. No test execs a host CLI.
type acpShAgent struct{ A *agent.Agent }

// The child answers the handshake from the CDT-679 recording, streams the MCP-init
// completion frame, reads the premise's session/prompt (which arm (a) writes on
// that frame), then streams the P-GK-PREMISE recording's turn-begin witness
// (SPEC-044 ### CDT-884 AC1/AC4): the frame write alone leaves the premise pair
// open, so the witness is what closes it delivered.
const acpShChild = `read a; read b; read c; ` +
	`printf '%s\n%s\n%s\n' "$a" "$b" "$c" > "$CDT679_TEST_HANDSHAKE_OUT"; ` +
	`sed -n '1p;4p' "$CDT679_TEST_TRANSCRIPT"; ` +
	`sed -n "${CDT884_TEST_MCP_LINE}p" "$CDT884_TEST_TRANSCRIPT"; ` +
	`read p; printf '%s\n' "$p" > "$CDT679_TEST_PROMPT_OUT"; ` +
	`sed -n "${CDT884_TEST_WITNESS_LINE}p" "$CDT884_TEST_TRANSCRIPT"; ` +
	`sleep 1`

func (s *acpShAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = "sh", []string{"-c", acpShChild}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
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

// startGrokACP is the Grok ACP integration seam every ACP proof here rides: the
// recorded session as the child, the transcripts and record paths it reads, the
// premise it is handed, and the skill namespace its prompt form resolves to (pinned
// per test — never resolved from the operator's own install). It answers the run's
// journal engine and the two files the child recorded: the three client handshake
// frames, and the session/prompt frame it consumed.
func startGrokACP(t *testing.T, runID, ticket, premise, namespace string) (
	eng *journal.Engine, handshakeOut, promptOut string) {
	t.Helper()
	eng = newEngine(t)
	dir := t.TempDir()
	handshakeOut = filepath.Join(dir, "handshake.txt")
	promptOut = filepath.Join(dir, "prompt.txt")
	t.Setenv("CDT679_TEST_HANDSHAKE_OUT", handshakeOut)
	t.Setenv("CDT679_TEST_PROMPT_OUT", promptOut)
	t.Setenv("CDT679_TEST_TRANSCRIPT", filepath.Join("testdata", "grok-acp-session-frames.jsonl"))
	t.Setenv("CDT884_TEST_TRANSCRIPT", filepath.Join("testdata", "grok-acp-premise-frames.jsonl"))
	t.Setenv("CDT884_TEST_MCP_LINE", premiseMCPInitLine(t))
	t.Setenv("CDT884_TEST_WITNESS_LINE", premiseWitnessLine(t))
	t.Setenv(EnvGrokSkillNamespace, namespace)
	a := &Adapter{Agent: &acpShAgent{A: agentNative(io.Discard)}}
	if _, err := a.Start(context.Background(), eng, StartRequest{
		RunID: runID, Host: HostGrok,
		Ticket: ticket, Workflow: "orchestrate", Model: "sonnet",
		Premise: premise,
	}); err != nil {
		t.Fatalf("start: %v", err)
	}
	return eng, handshakeOut, promptOut
}

// acpPromptFrame is the session/prompt frame an ACP child consumed.
type acpPromptFrame struct {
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

// text is the one prompt text the frame carries.
func (f acpPromptFrame) text(t *testing.T) string {
	t.Helper()
	if f.Method != "session/prompt" || len(f.Params.Prompt) != 1 {
		t.Fatalf("frame is not the one session/prompt: %+v", f)
	}
	return f.Params.Prompt[0].Text
}

// grokPromptFrameOf reads the session/prompt frame the child recorded in the file
// it was told to write — the exact bytes the production frame renderer put on the
// child's stdin (the premise frame, or a steer's).
func grokPromptFrameOf(t *testing.T, promptOut string) acpPromptFrame {
	t.Helper()
	raw, err := os.ReadFile(promptOut)
	if err != nil {
		t.Fatalf("the session recorded no premise frame: %v", err)
	}
	var f acpPromptFrame
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("premise frame is not JSON: %v (%q)", err, raw)
	}
	return f
}

// AC1/AC2/AC4 end to end on the real host spec: the node agent writes the
// probe's three frames in order, the capture reads result.sessionId off the
// session/new response of the recorded transcript, the premise renders as the
// first session/prompt naming that id, and the pair closes delivered.
func TestGrokACPSessionOpensThroughTheAgent(t *testing.T) {
	const runID = "run-acp"
	const wantSession = "01a20e68-d7e1-7bc0-9eb8-915deef0e64b"
	eng, handshakeOut, promptOut := startGrokACP(t, runID, "CDT-679", testPremise,
		"dev-team-edge")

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
	// the transcript's session/new response opened. A plain-text premise carries
	// no command word, so the namespace rewrites nothing of it.
	prompt := grokPromptFrameOf(t, promptOut)
	if prompt.Params.SessionID != wantSession {
		t.Errorf("premise frame names session %q, want %s", prompt.Params.SessionID,
			wantSession)
	}
	if got := prompt.text(t); got != testPremise {
		t.Errorf("premise frame carries %q, want the premise text", got)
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

// writeLinesErr feeds a capture a stream the way a runner drain does: every
// line carries its own newline. It returns the write error instead of failing
// the test, so a worker goroutine can report through t.Errorf.
func writeLinesErr(cap *Capture, lines ...string) error {
	for _, l := range lines {
		if _, err := io.WriteString(cap, l+"\n"); err != nil {
			return err
		}
	}
	return nil
}

func writeLines(t *testing.T, cap *Capture, lines ...string) {
	t.Helper()
	if err := writeLinesErr(cap, lines...); err != nil {
		t.Fatal(err)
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

// acpReplayFrame is one session/update frame the host marks replay. The probe
// recorded exactly one replay frame — a user_message_chunk carrying
// params._meta.isReplay: true (P-GK-ACP-4) — and the marker on an
// agent_message_chunk replay frame is unprobed live (SPEC-044 CDT-807 AC2), so
// the test composes the recorded envelope with the live chunk kind of the
// P-GK-CTR-3c steer record. The envelope, the marker, and the content shape
// stay the recorded bytes; only the kind and the text change.
func acpReplayFrame(t *testing.T, kind, text string) string {
	t.Helper()
	line := acpProbeLoadFrames(t)[1]
	var frame map[string]any
	if err := json.Unmarshal([]byte(line), &frame); err != nil {
		t.Fatalf("the recorded replay frame is not JSON: %v (%q)", err, line)
	}
	params, _ := frame["params"].(map[string]any)
	meta, _ := params["_meta"].(map[string]any)
	if meta["isReplay"] != true {
		t.Fatalf("the recorded frame carries no params._meta.isReplay marker, "+
			"want the P-GK-ACP-4 envelope: %q", line)
	}
	update, _ := params["update"].(map[string]any)
	content, _ := update["content"].(map[string]any)
	if update == nil || content == nil {
		t.Fatalf("the recorded frame carries no session/update content: %q", line)
	}
	update["sessionUpdate"] = kind
	content["text"] = text
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// AC2 (CDT-807): text the host replays out of the captured session is never
// this run's text. During a session/load the host replays the session it
// loaded as session/update frames it marks params._meta.isReplay: true (the
// marker the P-GK-ACP-4 record carries). None of it reaches the tail the node
// agent scans (agent.completionBanner reads this tail and nothing else), so a
// resumed run's tail carries only the resumed stint's own lines and a replayed
// banner line — the plugin's own success banner, whole — cannot complete the
// run. The live agent_message_chunk stream (the P-GK-CTR-3c steer record)
// lands unchanged: the suppression rides the host's marker, never a window of
// time, so a mid-work takeover whose premise pair is closed keeps its live
// text from the first frame.
func TestCaptureDropsReplayedText(t *testing.T) {
	cap := NewCapture(HostGrok)
	writeLines(t, cap,
		acpSessionNewResponse,
		acpReplayFrame(t, "agent_message_chunk", sessionBanner+"\n"),
		acpReplayFrame(t, "user_message_chunk", "the closed stint's premise\n"),
	)
	if got := cap.SessionTail(); len(got) != 0 {
		t.Fatalf("SessionTail = %q, want empty: replayed text is not this run's "+
			"text, and a replayed banner must never complete the run", got)
	}
	if got := cap.SessionID(); got != "01a20e68-d7e1-7bc0-9eb8-915deef0e64b" {
		t.Errorf("SessionID = %q, want the id the session/new response names: "+
			"dropping replay text costs no transport reading", got)
	}

	// The live stream lands, unchanged, after the replay.
	writeLines(t, cap, acpChunkFrame("Resumed. "+sessionBanner+"\n"))
	if got := cap.SessionTail(); len(got) != 1 || got[0] != "Resumed. "+sessionBanner {
		t.Errorf("SessionTail = %q, want the live line only", got)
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

// ---------------------------------------------------------------------------
// SPEC-044 CDT-760 — a Grok takeover resume rides one transport (ACP)
// ---------------------------------------------------------------------------

// The P-GK-ACP-4 record (grok 1.0.106, probed 2026-12-11): the three server
// frames the load transport answered — the initialize result (it names
// agentCapabilities.loadSession: true), the session replay, and the
// session/load answer — then the three client frames the probe sent.
const (
	acpLoadTranscriptFrames = 3
	acpLoadClientFrames     = 3
	// acpLoadedSession is the session id the probe captured and re-loaded.
	acpLoadedSession = "01a262c3-a548-7de1-99c1-c4d039515f9b"
)

// acpProbeLoadFrames reads the load probe's transcript: the recorded server
// frames, then the recorded client frames.
func acpProbeLoadFrames(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "grok-acp-session-load-frames.jsonl"))
	if err != nil {
		t.Fatalf("read the recorded load probe transcript: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) != acpLoadTranscriptFrames+acpLoadClientFrames {
		t.Fatalf("the transcript carries %d frames, want the %d recorded answers "+
			"and the %d client frames", len(lines), acpLoadTranscriptFrames, acpLoadClientFrames)
	}
	return lines
}

// acpProbeLoadClientFrames is the load probe's client half — initialize,
// notifications/initialized, and session/load naming the captured session and
// the cwd (the __CWD__ token of the transcript).
//
// The one byte the shipped route changes is the load frame's request id
// (SPEC-044 CDT-807 AC1). The id is client-chosen JSON-RPC and the host's
// answer echoes it — P-GK-ACP-1 answered initialize id 0 and session/new id 1,
// and the recorded load frame sent id 1 and its answer echoed id 1 — so the
// route sends the load under its own id, distinct from session/new. The
// recorded transcript keeps the probe's bytes byte-for-byte; the id delta lives
// here, in the test that pins the route.
func acpProbeLoadClientFrames(t *testing.T, cwd string) []string {
	t.Helper()
	lines := acpProbeLoadFrames(t)[acpLoadTranscriptFrames:]
	out := make([]string, len(lines))
	for i, l := range lines {
		l = strings.ReplaceAll(l, acpCWDToken, cwd)
		if i == acpLoadClientFrames-1 {
			want := fmt.Sprintf(`"id":%d,`, acpSessionLoadRequestID)
			if l = strings.Replace(l, acpProbeLoadIDToken, want, 1); !strings.Contains(l, want) {
				t.Fatalf("the recorded load frame carries no request id to rewrite: %q", l)
			}
		}
		out[i] = l
	}
	return out
}

// acpProbeLoadIDToken is the request-id field of the recorded load frame — the
// probe chose session/new's id, id 1.
const acpProbeLoadIDToken = `"id":1,`

// sameArgs reports whether two argv slices are equal, element by element.
func sameArgs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// hasArg reports whether an argv carries one token exactly.
func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

// AC1: the Grok takeover resume re-spawns on the ACP transport — the launch
// argv the start rides (--always-approve kept) and the handshake that argv
// answers, whose third frame loads the captured session id.
func TestGrokResumeRidesTheACPTransport(t *testing.T) {
	f := &fakeAgent{}
	a := newFakeAdapter(f)
	req := resumeReq(HostGrok)
	req.SessionID = acpLoadedSession // the id of the recorded load probe
	if _, err := a.Resume(context.Background(), nil, req); err != nil {
		t.Fatalf("resume: %v", err)
	}
	got := f.lastStart()
	sp := specs[HostGrok]
	if got.Command != sp.LaunchCommand || !sameArgs(got.Args, sp.LaunchArgs) {
		t.Errorf("resume argv = %s %q, want the ACP launch argv %q: the resume rides the "+
			"transport its handshake frames speak", got.Command, got.Args, sp.LaunchArgs)
	}
	if !hasArg(got.Args, "--always-approve") {
		t.Errorf("resume argv %q drops --always-approve: the resumed run idles on the "+
			"first approval prompt", got.Args)
	}
	for _, banned := range []string{"-p", "--resume", "--output-format"} {
		if hasArg(got.Args, banned) {
			t.Errorf("the ACP resume argv carries the headless transport token %q — the "+
				"incident shape: headless argv under an ACP handshake", banned)
		}
	}
	if got.Handshake == nil {
		t.Fatal("the Grok resume carries no client handshake: its child is a new ACP " +
			"agent that answers nothing until its client speaks")
	}
	want := acpProbeLoadClientFrames(t, "/tmp/wt-760")
	frames := got.Handshake("/tmp/wt-760")
	if len(frames) != len(want) {
		t.Fatalf("handshake = %d frames, want the %d the load probe sent: %v",
			len(frames), len(want), frames)
	}
	for i := range want {
		if frames[i] != want[i] {
			t.Errorf("handshake frame %d = %s\n%s want %s", i, frames[i],
				strings.Repeat(" ", len("handshake frame  = ")), want[i])
		}
	}
	var load struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  struct {
			SessionID  string   `json:"sessionId"`
			Cwd        string   `json:"cwd"`
			MCPServers []string `json:"mcpServers"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(frames[acpLoadClientFrames-1]), &load); err != nil {
		t.Fatalf("the load frame is not JSON: %v (%q)", err, frames[acpLoadClientFrames-1])
	}
	if load.JSONRPC != "2.0" || load.ID != acpSessionLoadRequestID ||
		load.Method != "session/load" || load.Params.SessionID != acpLoadedSession ||
		load.Params.Cwd != "/tmp/wt-760" || load.Params.MCPServers == nil {
		t.Errorf("load frame = %q, want the probe's session/load naming %s and the cwd",
			frames[acpLoadClientFrames-1], acpLoadedSession)
	}
}

// AC1 (the ruling's post-fix acceptance check): no hostadapter route produces
// a mixed-transport spawn. A spawn whose frames the client writes is an ACP
// spawn, so its argv must be the host's ACP launch argv; a spawn on the host's
// own transport writes no frames, so its argv must not be the ACP launch argv.
// On the pre-fix tree the Grok by-id resume fails this check with
// `grok -p --output-format json --resume <id>` under the ACP handshake.
func TestNoResumeRouteMixesTransports(t *testing.T) {
	shapes := []struct {
		name string
		req  func(h Host) ResumeRequest
	}{
		{"by id", func(h Host) ResumeRequest { return resumeReq(h) }},
		{"continue", func(h Host) ResumeRequest {
			return ResumeRequest{RunID: "run-1", Host: h, Continue: true}
		}},
		{"fork", func(h Host) ResumeRequest {
			return ResumeRequest{RunID: "run-1", Host: h, SessionID: "sess-123", Fork: true}
		}},
	}
	for _, h := range Hosts {
		sp := specs[h]
		for _, sh := range shapes {
			sh := sh
			t.Run(fmt.Sprintf("%s %s", h, sh.name), func(t *testing.T) {
				f := &fakeAgent{}
				if _, err := newFakeAdapter(f).Resume(context.Background(), nil,
					sh.req(h)); err != nil {
					// A refusal spawns nothing: the shape has no route on
					// this host, so it cannot mix transports.
					return
				}
				got := f.lastStart()
				acpArgv := got.Command == sp.LaunchCommand && sameArgs(got.Args, sp.LaunchArgs)
				clientFrames := got.Handshake != nil
				if clientFrames && sp.HandshakeFrames == nil {
					t.Errorf("%s names no client transport, yet its resume spawn carries "+
						"handshake frames: nothing on that transport answers them", h)
				}
				if clientFrames != acpArgv {
					t.Errorf("mixed transport: the resume argv is %s %q (ACP launch argv: "+
						"%v) while the spawn writes %v — the argv and the handshake frames "+
						"must speak one transport", got.Command, got.Args, acpArgv,
						clientFrames)
				}
				if clientFrames {
					for _, banned := range []string{"-p", "--resume", "-r", "--output-format"} {
						if hasArg(got.Args, banned) {
							t.Errorf("the ACP resume argv %q carries the headless resume "+
								"token %q", got.Args, banned)
						}
					}
				}
			})
		}
	}
}

// AC3: the shipped route follows the recorded matrix verdict — a confirmed
// load method rides session/load, and a verdict that is unconfirmed, negative,
// or missing lands the AC1 fallback (the start's session/new handshake, whose
// first prompt is the run's premise row), never an assumed handshake. The
// route reads the same table the Grok CapResume cell cites, so the two name
// one probe.
//
// AC4 (CDT-807): the verdict is an argument of the route, so the unconfirmed
// and negative cases hand `resumeSpawnOf` their own record and never write the
// package's verdict table — the table is read-only at test time and the suite
// holds under -race beside parallel tests.
func TestResumeRouteFollowsTheMatrixLoadVerdict(t *testing.T) {
	cell, err := cell(HostGrok, CapResume)
	if err != nil {
		t.Fatal(err)
	}
	probeID, date, confirmed := ACPLoadConfirmed(acpLoadVerdict(HostGrok))
	if !confirmed {
		t.Fatal("the Grok CapResume cell is supported, so its ACP load method must " +
			"carry a confirmed probe verdict — an unconfirmed verdict ships the fallback")
	}
	if !strings.Contains(cell.Citation, probeID) || !strings.Contains(cell.Citation, date) {
		t.Errorf("the Grok CapResume cell %q does not cite the verdict's probe (%s, %s)",
			cell.Citation, probeID, date)
	}

	last := func(req ResumeRequest, t *testing.T) agent.StartRequest {
		t.Helper()
		f := &fakeAgent{}
		if _, err := newFakeAdapter(f).Resume(context.Background(), nil, req); err != nil {
			t.Fatalf("resume: %v", err)
		}
		return f.lastStart()
	}
	// The recorded verdict: the load handshake.
	got := last(resumeReq(HostGrok), t)
	if got.Handshake == nil {
		t.Fatal("the confirmed route carries no handshake")
	}
	if m := acpFrameMethod(t, got.Handshake("/tmp/wt-760")[acpLoadClientFrames-1]); m != "session/load" {
		t.Errorf("the confirmed route writes %q, want session/load", m)
	}

	for _, tc := range []struct {
		name   string
		record ACPProbe
	}{
		{"probe says absent", ACPProbe{Confirmed: false, ProbeID: "P-GK-ACP-4", Date: "2026-12-11"}},
		{"no probe record", ACPProbe{}},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if _, _, confirmed := ACPLoadConfirmed(tc.record); confirmed {
				t.Fatal("ACPLoadConfirmed answers confirmed for a verdict that is not confirmed")
			}
			spawn, err := resumeSpawnOf(resumeReq(HostGrok), tc.record)
			if err != nil {
				t.Fatalf("resume: %v", err)
			}
			if spawn.Handshake == nil {
				t.Fatal("the fallback spawn carries no handshake: its child idles forever")
			}
			frames := spawn.Handshake("/tmp/wt-760")
			if m := acpFrameMethod(t, frames[len(frames)-1]); m != "session/new" {
				t.Errorf("the fallback route writes %q, want the start's session/new handshake "+
					"whose first prompt is the run's premise row", m)
			}
			// The capture of this spawn reads the refusal of the frame this
			// route sent, so the route names it (CDT-807 AC1).
			if spawn.SessionFrame != acpNewSessionFrame {
				t.Errorf("the fallback route names the %q frame, want the frame "+
					"its handshake writes", spawn.SessionFrame.method)
			}
		})
	}
}

// acpFrameMethod reads the JSON-RPC method of one frame, and "" when the frame
// names none (a response).
func acpFrameMethod(t *testing.T, frame string) string {
	t.Helper()
	var f struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal([]byte(frame), &f); err != nil {
		t.Fatalf("frame is not JSON: %v (%q)", err, frame)
	}
	return f.Method
}

// AC2: the capture reads the session id off the frame its own route answers.
// The load transport answers with result._meta.sessionId (the load probe's
// response carries no top-level result.sessionId) and the start transport
// answers with result.sessionId — each source reads its own frame and nothing
// on the other's.
func TestCaptureReadsTheRouteAnsweredFrame(t *testing.T) {
	lines := acpProbeLoadFrames(t)

	load := NewCaptureRoute(HostGrok, acpLoadedSessionID(), acpLoadSessionFrame)
	writeLines(t, load, lines[:acpLoadTranscriptFrames]...)
	if got := load.SessionID(); got != acpLoadedSession {
		t.Errorf("the load capture read %q, want the session/load response's id %q",
			got, acpLoadedSession)
	}
	if got := load.HandshakeError(); got != "" {
		t.Errorf("HandshakeError = %q, want empty: no response refused", got)
	}

	// The start transport reads no id out of the load response: the two
	// sources name the two frames their transports answer.
	start := NewCapture(HostGrok)
	writeLines(t, start, lines[:acpLoadTranscriptFrames]...)
	if got := start.SessionID(); got != "" {
		t.Errorf("the start capture read %q from the load transport, want nothing", got)
	}

	// The fallback route opens a new session, so its capture is the start's:
	// it reads the session/new response, and the id it captures is the one the
	// run journals as its host session id.
	fallback := NewCaptureRoute(HostGrok, specs[HostGrok].SessionIDFromLine, acpNewSessionFrame)
	writeLines(t, fallback, acpSessionNewResponse)
	if got := fallback.SessionID(); got != acpNewSession {
		t.Errorf("the fallback capture read %q, want the session/new response's id %q",
			got, acpNewSession)
	}

	// A route that names no source captures exactly like a start.
	noSource := NewCaptureRoute(HostGrok, nil, acpNewSessionFrame)
	writeLines(t, noSource, acpSessionNewResponse)
	if got := noSource.SessionID(); got != acpNewSession {
		t.Errorf("a route with no source read %q, want the host's start source to read %q",
			got, acpNewSession)
	}
}

// acpNewSession is the session id the recorded session/new response names.
const acpNewSession = "01a20e68-d7e1-7bc0-9eb8-915deef0e64b"

// acpResumeShAgent is the CDT-760 integration seam: a real node agent over a
// real journal whose child stands in for a resumed `grok agent
// --always-approve stdio`. The child consumes the load handshake its stdin is
// fed, answers with the recorded load transcript, then reads its next frame —
// the steer — and writes it out. No test execs a host CLI.
type acpResumeShAgent struct{ A *agent.Agent }

// acpResumeShChild is the load seam's child. Its emitter is the resumed
// session taking tools: SPEC-044 ### CDT-828 AC1 injects a correction at the
// next tool boundary, so a child that streams no tool frame is never handed
// one. The frames ride the ACP session/update shape the real stream carries.
const acpResumeShChild = `read -r a; read -r b; read -r c; ` +
	`printf '%s\n%s\n%s\n' "$a" "$b" "$c" > "$CDT760_TEST_HANDSHAKE_OUT"; ` +
	`sed -n '1,3p' "$CDT760_TEST_TRANSCRIPT"; ` +
	`( while :; do printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{` +
	`"sessionId":"` + acpLoadedSession + `","update":{"sessionUpdate":"tool_call"}}}'; ` +
	`sleep 0.2; done ) & ` +
	`read -r s; printf '%s\n' "$s" > "$CDT760_TEST_STEER_OUT"`

func (s *acpResumeShAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = "sh", []string{"-c", acpResumeShChild}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

func (s *acpResumeShAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return s.A.Stop(ctx, eng, runID, grace)
}

func (s *acpResumeShAgent) Steer(ctx context.Context, eng *journal.Engine,
	runID, message string) error {
	return s.A.Steer(ctx, eng, runID, message)
}

// SteerFrame makes the seam a FrameSteerer, the way the real *agent.Agent is
// (SPEC-044 ### CDT-854 AC1).
func (s *acpResumeShAgent) SteerFrame(ctx context.Context, eng *journal.Engine,
	runID, message string, render func(intentSeq int64) string) error {
	return s.A.SteerFrame(ctx, eng, runID, message, render)
}

func (s *acpResumeShAgent) Status(ctx context.Context, eng *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return s.A.Status(ctx, eng, runID)
}

// AC1/AC2 end to end on the real host spec: the takeover resume spawns the
// ACP launch argv, the agent writes the load handshake naming the captured
// session, the capture reads the id off the load response, that id is
// journaled as the run's host session id, and a steer into the resumed session
// rides session/prompt at the step boundary.
func TestGrokResumeThroughTheAgentLoadsTheSessionAndSteers(t *testing.T) {
	// The resumed session's frames are pinned by the recording; the namespace is
	// pinned too so the run never resolves from the operator's own install.
	t.Setenv(EnvGrokSkillNamespace, "dev-team-edge")
	eng := newEngine(t)
	dir := t.TempDir()
	handshakeOut := filepath.Join(dir, "handshake.txt")
	steerOut := filepath.Join(dir, "steer.txt")
	t.Setenv("CDT760_TEST_HANDSHAKE_OUT", handshakeOut)
	t.Setenv("CDT760_TEST_STEER_OUT", steerOut)
	t.Setenv("CDT760_TEST_TRANSCRIPT",
		filepath.Join("testdata", "grok-acp-session-load-frames.jsonl"))

	a := &Adapter{Agent: &acpResumeShAgent{A: agentNative(io.Discard)}}
	const runID = "run-resume-760"
	errc := make(chan error, 1)
	go func() {
		_, err := a.Resume(context.Background(), eng, ResumeRequest{
			RunID: runID, Host: HostGrok, SessionID: acpLoadedSession,
			Ticket: "CDT-760", Workflow: "orchestrate", Model: "sonnet",
		})
		errc <- err
	}()

	// The steer is handed over while the resumed run runs: the delivery waits
	// for the step boundary, it never interrupts a turn.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if runReady(runID) && isRunning(t, eng, runID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the resumed run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := a.Steer(context.Background(), eng, SteerRequest{
		RunID: runID, Host: HostGrok, SessionID: acpLoadedSession,
		Message: steerReq(HostGrok, acpLoadedSession).Message,
	}); err != nil {
		t.Fatalf("steer: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatalf("resume: %v", err)
	}

	raw, err := os.ReadFile(handshakeOut)
	if err != nil {
		t.Fatalf("handshake output: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := acpProbeLoadClientFrames(t, wd)
	if len(lines) != len(want) {
		t.Fatalf("the child read %d frames, want the %d the load probe sent: %q",
			len(lines), len(want), raw)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("frame %d = %s\nwant %s", i, lines[i], want[i])
		}
	}

	// The steer rode the ACP prompt frame naming the loaded session — the
	// resumed session is steerable, never refused for want of a route.
	prompt := grokPromptFrameOf(t, steerOut)
	if prompt.Method != "session/prompt" || prompt.Params.SessionID != acpLoadedSession {
		t.Errorf("delivered frame = %+v, want the session/prompt naming %s",
			prompt, acpLoadedSession)
	}
	wantSteer := steerReq(HostGrok, acpLoadedSession).Message +
		correctionTag(effectRow(t, eng, runID, "agent:steer:"+runID+"#1").Seq)
	if got := prompt.text(t); got != wantSteer {
		t.Errorf("delivered frame carries %q, want the steer text with its correction "+
			"link %q", got, wantSteer)
	}

	// The capture read the id off the load response, and the agent journaled
	// it as the run's host session id — the row the next takeover resumes.
	obs, err := a.Observe(context.Background(), eng, runID)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if obs.SessionID != acpLoadedSession {
		t.Errorf("Observe session id = %q, want the loaded id %q",
			obs.SessionID, acpLoadedSession)
	}
	sessionRow := effectRow(t, eng, runID, "agent:session:"+runID+"#1")
	if !strings.Contains(string(sessionRow.Outcome), `"session_id":"`+acpLoadedSession+`"`) {
		t.Errorf("session row outcome %s does not journal the loaded session id",
			sessionRow.Outcome)
	}
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "completed" {
		t.Errorf("state = %s, want completed", st.Name())
	}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-823 AC2 — the shipped close leg on the production decode
// ---------------------------------------------------------------------------

// The recorded CDT-819 session frames — the run chiefd 0.9.22 launched on
// 2026-12-13 and the shape its shipped close leg never closed. Read verbatim out
// of
// ~/.grok/sessions/%2Fhome%2Fmalcolm%2Fvibes%2Fclaude-dev-team/01a26d98-33e1-7761-b0a9-0eb6fc235a80/updates.jsonl
// (lines 1189 and 1204, captured 2026-12-13); SPEC-044 CDT-812 AC4 fixes the
// fixture's source and CDT-823 AC2 extends it to the session the defect names.
const (
	cdt819Session = "01a26d98-33e1-7761-b0a9-0eb6fc235a80"

	cdt819MessageChunkFrame = `{"timestamp":1797150223,"timestamp_us":1797150223283456,"method":"session/update","params":{"sessionId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Card written. Verifying the ledger sequence and that the earlier cards are untouched."}},"_meta":{"totalTokens":182162,"requestTrimmedTokens":60305,"eventId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80-37022","agentTimestampMs":1797150218059,"promptId":"6b330d95-4120-4324-ae5e-186f4f466853","streamStartMs":1797150214629,"turnStartMs":1797150016372,"updateType":"AgentMessageChunk","chunkId":23}}}`

	cdt819TurnEndFrame = `{"timestamp":1797150251,"timestamp_us":1797150251410946,"method":"_x.ai/session/update","params":{"sessionId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80","update":{"sessionUpdate":"turn_completed","prompt_id":"6b330d95-4120-4324-ae5e-186f4f466853","stop_reason":"end_turn","usage":{"inputTokens":729832,"outputTokens":1119,"totalTokens":730951,"cachedReadTokens":540672,"cacheCreationTokens":0,"reasoningTokens":191,"modelCalls":4,"apiDurationMs":232514,"modelUsage":{"glm5.3-flash-320b-a18b-8x512k-exl3-kv8-dflash2-tp2":{"inputTokens":729832,"outputTokens":1119,"totalTokens":730951,"cachedReadTokens":540672,"cacheCreationTokens":0,"reasoningTokens":191,"modelCalls":4,"apiDurationMs":232514}},"numTurns":4},"elapsed_ms":235038},"_meta":{"eventId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80-37171","agentTimestampMs":1797150251410}}}`
)

// The CDT-819 run's ACP wire frames — the bytes the run's stdout carried into
// its Capture. The recorder file names none of them: every recorder frame carries
// its own envelope (timestamp, timestamp_us, _meta.eventId) and no jsonrpc key,
// while the wire's frames are JSON-RPC (probe P-GK-ACP-1's transcript is all
// jsonrpc "2.0"). The session/new answer names the session the run journaled at
// 04:10:21Z (its agent.session row); the prompt answer is the response that ended
// the turn the 08:20:16Z steer opened, and that steer's request — id 4, naming
// session 01a26d98 — is the run's own agent.steer row. ACP v1 requires
// stopReason on that response.
const (
	cdt819SessionNewAnswer = `{"jsonrpc":"2.0","id":1,"result":{"sessionId":"` +
		cdt819Session + `"}}`
	cdt819PromptAnswer = `{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`
)

// AC1c, CDT-823: the capture is the shipped close leg's turn-end source for the
// frame the transport actually sends. A live ACP run ends its turn by answering
// the client's session/prompt request, so a stream of wire frames — the session/new
// answer, a text chunk, the prompt answer — names the ended turn. The CDT-812
// fixtures are the session recorder's frames, a stream the run's stdout never
// carries, so the live leg read no turn end on any run (CDT-819, CDT-814, CDT-822
// each ran to an operator stop with the leg silent). The guard this pins is
// Capture.turnEnd, which the agent's capturedTurnEnd reads on every poll tick.
func TestCaptureReadsTheTurnEndOffThePromptResponseOnTheWire(t *testing.T) {
	cap := NewCapture(HostGrok)
	writeLines(t, cap,
		cdt819SessionNewAnswer,
		cdt819MessageChunkFrame,
	)
	if cap.SessionID() != cdt819Session {
		t.Fatalf("SessionID = %q, want the session the answer names (%s) — the "+
			"id-source reading is the same seam", cap.SessionID(), cdt819Session)
	}
	if cap.TurnEnded() {
		t.Error("TurnEnded before the prompt answer = true, want false — the turn is " +
			"still open, so the shipped leg must not close on it")
	}
	writeLines(t, cap, cdt819PromptAnswer)
	if !cap.TurnEnded() {
		t.Error("Capture.turnEnd = false on the recorded CDT-819 wire stream: the " +
			"Grok turn-end source reads no ended turn off the session/prompt response, " +
			"so capturedTurnEnd refuses the shipped close leg on every live Grok run " +
			"(SPEC-044 CDT-823 AC1/AC2)")
	}
}

// cardLedgerLine is one decision-card line in SPEC-033 M13's frozen key order —
// the shape skills/autopilot/append-card.sh appends. bcRaw is the raw
// blocking_condition value (null, or a digit). decidedBy, actor, and csRaw are
// the SPEC-044 ### CDT-854 AC1 provenance fields: a plugin card carries
// ("auto", "orchestrator", "null"); an operator ruling carries
// ("operator", "claude-opus-driver", "<seq>") naming the journal seq of the
// `agent.steer` intent row that links it, and an unlinked one carries "null" —
// chiefd refuses that card.
func cardLedgerLine(ts, ticket, gate, decision, bcRaw, decidedBy, actor, csRaw string) string {
	return fmt.Sprintf(`{"schema_version":1,"type":"autopilot_decision","ts":%q,`+
		`"run_id":"CDT-819","workflow":"orchestrate","ticket_id":%q,"gate":%q,`+
		`"decision":%q,"decided_by":%q,"bump":"patch","confidence":100,`+
		`"blocking_condition":%s,"council_tier":null,"grading_reason":null,"max_loc":null,`+
		`"rationale":"the recorded CDT-819 card","budget":{"iteration":0,"iteration_cap":25,`+
		`"wall_clock_s":0,"wall_clock_cap_s":86400,"tier":null,"source":null,`+
		`"signals":null,"waited_s":null},"actor":%q,"advisor":null,"correction_seq":%s}`+"\n",
		ts, ticket, gate, decision, decidedBy, bcRaw, actor, csRaw)
}

// writeCardLedger lays down one ticket's decision-card ledger under the test's
// $MROOT.
func writeCardLedger(t *testing.T, ticket string, cards ...string) string {
	t.Helper()
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(mroot, ".claude", "autopilot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := strings.Join(cards, "")
	if err := os.WriteFile(filepath.Join(dir, ticket+".jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return body
}

// masterRepoWithFold makes the test's $MROOT a git repository whose master
// carries one commit — the release fold that names the ticket — pushed to an
// origin remote, so origin/master carries it: the shipped close leg reads the
// remote-tracking ref the push moves (SPEC-044 CDT-826 AC1).
func masterRepoWithFold(t *testing.T, subject string) string {
	t.Helper()
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		base := []string{"-C", mroot, "-c", "user.name=CDT-823",
			"-c", "user.email=cdt823@test.invalid", "-c", "commit.gpgsign=false"}
		out, err := exec.Command("git", append(base, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	remote := mroot + "-origin.git"
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", remote, "init", "-q", "--bare",
		"-b", "master").CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	git("init", "-q", "-b", "master")
	path := filepath.Join(mroot, "cdt823-fold")
	if err := os.WriteFile(path, []byte(subject+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "--", path)
	git("commit", "-q", "-m", subject)
	git("remote", "add", "origin", remote)
	git("push", "-q", "origin", "master")
	return git("rev-parse", "HEAD")
}

// AC2 (SPEC-044 CDT-823): the CDT-819 shape closes over the production decode.
// The suite's CDT-812 proofs rode a test mirror of the capture; this drives the
// real hostadapter.Capture — the writer the live run's stream landed on —
// through the shape the live run took: a gate halt card parks the run, the
// operator's correction answers it through the steer door, and the terminal card
// is the ship-choice merge over a master fold that names the ticket. The child
// streams the recorded CDT-819 frames, so the leg's turn-end signal is the
// production decoder's reading of the host's own bytes.
func TestShippedLegClosesTheCDT819ShapeOnTheProductionCapture(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-819"
	const ticket = "CDT-819"
	sha := masterRepoWithFold(t, "fix: v2.9.32 — Chief keeps a deep link's place "+
		"across a refresh ("+ticket+"). The fold the shipped close leg matches.")

	cap := NewCapture(HostGrok)
	a := &agent.Agent{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := []string{cdt819SessionNewAnswer, cdt819MessageChunkFrame, cdt819PromptAnswer}
	args := make([]string, 0, len(frames)+2)
	for _, f := range frames {
		if strings.ContainsRune(f, '\'') {
			t.Fatal("a frame argument carries a single quote")
		}
		args = append(args, "'"+f+"'")
	}
	req := agent.StartRequest{
		RunID: runID, Ticket: ticket, Workflow: "orchestrate", Model: "sonnet",
		Command: "sh",
		Args:    []string{"-c", "printf '%s\\n' " + strings.Join(args, " ") + "; sleep 30"},
	}
	done := make(chan error, 1)
	go func() {
		done <- a.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: cap, Stderr: io.Discard})
	}()

	waitForState(t, eng, runID, "running with a recorded runner", func(st *journal.State) bool {
		if st.Status != journal.StatusRunning {
			return false
		}
		mroot, err := journal.MROOT()
		if err != nil {
			t.Fatal(err)
		}
		// The agent's run-file directory (agent.agentRunsRelPath).
		_, err = os.Stat(filepath.Join(mroot, ".claude", "runs", "agent", runID+".pid"))
		return err == nil
	})
	if !cap.TurnEnded() {
		t.Fatalf("Capture.TurnEnded = false on the recorded CDT-819 frames: the "+
			"production decoder read no ended turn from %s (CDT-812 AC1c, CDT-823 AC2)",
			cdt819Session)
	}

	// The cards carry the wall clock, and the ledger lands after the run is
	// running: the shipped close leg orders the close on the card's stamp (the
	// ended turn must be at or after it), and a card of this attempt is one the
	// running run writes (SPEC-044 CDT-826 AC2).
	//
	// 1. The gate halt card parks the run.
	ts := journal.FormatTS(time.Now().UTC())
	ledger := writeCardLedger(t, ticket,
		cardLedgerLine(ts, ticket, "scope-confirm", "proceed", "null", "auto", "orchestrator", "null"),
		cardLedgerLine(ts, ticket, "plan-approve", "approve", "null", "auto", "orchestrator", "null"),
		cardLedgerLine(ts, ticket, "plan-approve", "halt", "1", "auto", "orchestrator", "null"))
	waitForState(t, eng, runID, "the halt card to park the run",
		func(st *journal.State) bool { return st.Name() == "halted:workflow_halt" })

	// 2. The operator's correction answers it through the steer door.
	if err := a.Steer(ctx, eng, runID, "driver review: ship as a patch"); err != nil {
		t.Fatalf("the correction's steer: %v", err)
	}
	// 3. The ship-choice card, the terminal card of the append-only ledger. It
	// is the operator's ruling, so it names the journal seq of the intent row
	// the steer verb journaled — that link is what makes it stand
	// (SPEC-044 ### CDT-854 AC1).
	correctionSeq := effectRow(t, eng, runID, "agent:steer:"+runID+"#1").Seq
	writeCardLedger(t, ticket, ledger+
		cardLedgerLine(journal.FormatTS(time.Now().UTC()), ticket,
			"ship-choice", "merge", "null",
			"operator", "claude-opus-driver", strconv.FormatInt(correctionSeq, 10)))
	// 4. The turn that shipped the ticket ends. The capture's ended-turn stamp
	// moves with this frame, at or after the card's stamp — the CDT-816 sticky
	// latch of the turn that streamed above closes nothing (CDT-826 AC2).
	writeLines(t, cap, cdt819PromptAnswer)

	// 5. The shipped leg closes the run, and names the guard that refused if it
	// does not.
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := eng.RunState(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		if st.Name() == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %s with the ship-choice merge card, the master fold "+
				"%s, and the recorded turn-end frame all standing (attempt boundary %q): "+
				"the shipped close leg refused on the production capture — "+
				"Capture.TurnEnded = %v, card read reached the leg, halt rows stand",
				st.Name(), sha[:8], st.AttemptTS, cap.TurnEnded())
		}
		time.Sleep(25 * time.Millisecond)
	}
	rows, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var payload string
	halted := 0
	for _, ev := range rows {
		switch ev.Kind {
		case journal.KindRunCompleted:
			payload = string(ev.Payload)
		case journal.KindRunHalted:
			halted++
		}
	}
	if !strings.Contains(payload, `"signal":"shipped"`) ||
		!strings.Contains(payload, sha) {
		t.Errorf("run_completed payload = %s, want signal shipped and commit %s",
			payload, sha)
	}
	if halted != 1 {
		t.Errorf("run_halted rows = %d, want the park's one — no operator stop closed it",
			halted)
	}
}

// waitForState polls a reading of the replayed state until it holds or the
// deadline passes.
func waitForState(t *testing.T, eng *journal.Engine, runID, what string,
	cond func(*journal.State) bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err := eng.RunState(context.Background(), runID)
		if err != nil {
			t.Fatal(err)
		}
		if cond(st) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s (state %s)", what, st.Name())
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-812 AC1c — the capture decodes the session's turn-end frame
// ---------------------------------------------------------------------------

// recordedGrokTurnEndFrame is one turn-end frame as the live Grok host streamed
// it: the sessionUpdate "turn_completed" frame of the CDT-810 Chief-routed run,
// read verbatim out of that session's recorded update stream
// (~/.grok/sessions/<cwd>/01a2680a-77f3-7db0-b89d-589e6d80f876/updates.jsonl,
// captured 2026-12-11). SPEC-044 CDT-812 AC4 fixes the fixture's source: the
// frame the host never produced is not a fixture, so this is the recorded
// bytes, the extension channel and all, not a shape written for the test.
const recordedGrokTurnEndFrame = `{"timestamp":1797042044,"timestamp_us":1797042044921303,"method":"_x.ai/session/update","params":{"sessionId":"01a2680a-77f3-7db0-b89d-589e6d80f876","update":{"sessionUpdate":"turn_completed","prompt_id":"01a2680a-7928-7550-9398-01be1065ce25","stop_reason":"end_turn","usage":{"inputTokens":179746,"outputTokens":5186,"totalTokens":184932,"cachedReadTokens":144294,"cacheCreationTokens":0,"reasoningTokens":1706,"modelCalls":6,"apiDurationMs":55189,"modelUsage":{"swift1.5-flash-next-125b-a6b-6x256k-oq4e-kv8-mtp":{"inputTokens":179746,"outputTokens":5186,"totalTokens":184932,"cachedReadTokens":144294,"cacheCreationTokens":0,"reasoningTokens":1706,"modelCalls":6,"apiDurationMs":55189}},"numTurns":6},"elapsed_ms":198351},"_meta":{"eventId":"01a2680a-77f3-7db0-b89d-589e6d80f876-35302","agentTimestampMs":1797042044921}}}`

// recordedGrokHookFrame is the other member of the same extension channel —
// a hook_execution frame from the same recorded stream. It names no ended
// turn, and it is the frame the reading must not claim.
const recordedGrokHookFrame = `{"timestamp":1797040490,"timestamp_us":1797040490945446,"method":"_x.ai/session/update","params":{"sessionId":"01a267f5-c7fb-7731-8498-82e8ec5a50dc","update":{"sessionUpdate":"hook_execution","event_name":"user_prompt_submit","prompt_id":"01a267f5-c933-7e90-8924-842c468bc520","runs":[{"name":"plugin/security-guidance/hooks:user_prompt_submit[0].hooks[0]","status":{"status":"success","elapsed_ms":98}}]},"_meta":{"eventId":"01a267f5-c7fb-7731-8498-82e8ec5a50dc-27422","agentTimestampMs":1797040490945}}}`

// AC1c: the capture is the shipped close leg's turn-end source — the agent
// asks through TurnEndSource and hostadapter owns the decoder. The assertion
// is the pin: a Capture that stops satisfying the seam reports no ended turn
// for every host and the leg goes silent with no failing test.
var _ agent.TurnEndSource = (*Capture)(nil)
var _ agent.TurnEndTSSource = (*Capture)(nil)

// AC1c: the Grok capture answers the ended turn off the frame the host
// streamed, and answers none for a stream that never named one. The frame
// carries no session text, so the reading costs the tail nothing.
func TestCaptureReadsTheRecordedTurnEndFrame(t *testing.T) {
	cap := NewCapture(HostGrok)
	writeLines(t, cap,
		acpSessionNewResponse,
		acpChunkFrame("Shipped as v2.9.24.\n"),
		recordedGrokHookFrame,
	)
	if cap.TurnEnded() {
		t.Error("TurnEnded on a stream that named no turn-end frame: the shipped " +
			"leg reads a turn the host never ended (CDT-812 AC1c)")
	}
	writeLines(t, cap, recordedGrokTurnEndFrame)
	if !cap.TurnEnded() {
		t.Error("TurnEnded on the recorded turn_completed frame = false, want true")
	}
	if got := cap.SessionTail(); len(got) != 1 || got[0] != "Shipped as v2.9.24." {
		t.Errorf("SessionTail = %q, want only the session's own text — the extension "+
			"frame carries no session text", got)
	}
}

// AC2 (SPEC-044 CDT-826): the capture stamps the LAST ended-turn frame it
// decoded. The shipped close leg orders the close on this stamp, so a latch from
// an earlier turn — the CDT-816 shape that closed a run mid-release — cannot
// stand in for the release's own turn end.
func TestCaptureStampsTheLastTurnEndFrame(t *testing.T) {
	cap := NewCapture(HostGrok)
	if got := cap.TurnEndTS(); got != "" {
		t.Errorf("TurnEndTS on an untouched capture = %q, want \"\" — no ended turn, "+
			"no stamp (CDT-826 AC2)", got)
	}
	writeLines(t, cap, cdt819SessionNewAnswer, cdt819MessageChunkFrame)
	if got := cap.TurnEndTS(); got != "" {
		t.Errorf("TurnEndTS on a stream that named no turn-end frame = %q, want \"\"", got)
	}

	before := time.Now().UTC().Add(-time.Second)
	writeLines(t, cap, cdt819PromptAnswer)
	first := cap.TurnEndTS()
	at, err := journal.ParseTS(first)
	if err != nil {
		t.Fatalf("TurnEndTS = %q, want the journal stamp of the frame the capture "+
			"decoded: %v", first, err)
	}
	if at.Before(before) {
		t.Errorf("TurnEndTS = %q, want the moment the frame landed (at or after %s)",
			first, journal.FormatTS(before))
	}

	// The reading is not sticky: the next ended turn restamps it. The proof
	// re-streams the frame until the second rolls over, on a deadline.
	deadline := time.Now().Add(5 * time.Second)
	for cap.TurnEndTS() == first {
		if time.Now().After(deadline) {
			t.Fatal("the wall clock never crossed the stamp's second — the proof " +
				"cannot show a stamp that moves")
		}
		time.Sleep(20 * time.Millisecond)
		writeLines(t, cap, cdt819PromptAnswer)
	}
	if !cap.TurnEnded() {
		t.Error("TurnEnded went false on a later turn-end frame")
	}
}

// AC1c, fail-closed: a host whose spec names no turn-end source reports none,
// whatever its stream carries. The shipped leg stays silent for it, the
// capture-less shape CDT-671 fixed.
func TestCaptureTurnEndIsSilentForAHostWithNoSource(t *testing.T) {
	for _, h := range []Host{HostClaudeCode, HostOmp, HostMiniSwe, Host("no-such-host")} {
		cap := NewCapture(h)
		writeLines(t, cap, recordedGrokTurnEndFrame)
		if cap.TurnEnded() {
			t.Errorf("TurnEnded on %s = true, want false — the host names no turn-end frame", h)
		}
		if got := cap.TurnEndTS(); got != "" {
			t.Errorf("TurnEndTS on %s = %q, want \"\" — no ended turn, no stamp "+
				"(CDT-826 AC2)", h, got)
		}
	}
}
