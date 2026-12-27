package chief

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-044 ### CDT-860 AC3: the nudge reaches a session the host stopped
// mid-turn — the S118 shape, a loaded session whose turn ended
// `turn_ended`/`cancelled` with `cancellation_category: mid_turn_abort` and
// `trigger: shutdown`, which starts no new turn on its own. The proofs run on
// the SPEC-057 fake Grok ACP child (a temp root, an executable named `grok`,
// scripted frames, an ephemeral httptest surface) and a fixture session tree:
// never a live chiefd, a live journal, or ~/.chiefd.
//
// The shape is written through the CDT-859 fixture tree helper, keyed on the
// seam's own session id, so the liveness reader resolves it exactly as it
// resolves a live run's session.

// cdtTestLoadBound scales fixture deadlines for host load and CPU-starved runtimes.
func cdtTestLoadBound(base time.Duration) time.Duration {
	load := 1.0
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) > 0 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil && v > load {
				load = v
			}
		}
	}
	cpus := runtime.GOMAXPROCS(0)
	if cpus < 1 {
		cpus = 1
	}
	scale := load
	if constrained := 16.0 / float64(cpus); constrained > scale {
		scale = constrained
	}
	if scale < 1 {
		scale = 1
	}
	if scale > 4 {
		scale = 4
	}
	return time.Duration(float64(base) * scale)
}

// cdt860MidTurnLine is the S118 event line, in the host's own shape.
func cdt860MidTurnLine(at time.Time) string {
	return fmt.Sprintf(`{"ts":%q,"type":"turn_ended","outcome":"cancelled",`+
		`"cancellation_category":"mid_turn_abort",`+
		`"cancellation_context":{"trigger":"shutdown"}}`, journal.FormatTS(at))
}

// cdt860MidTurnTree plants the S118 session tree for the seam's session id and
// answers its fixture.
func cdt860MidTurnTree(t *testing.T, at time.Time) *cdt859Session {
	t.Helper()
	f := cdt859FixSession(t, grokSeamSessionID)
	f.events(
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(at.Add(-time.Minute)), ""),
		cdt859EventLine(sessionEventToolCompleted, journal.FormatTS(at.Add(-30*time.Second)), "ok"),
		cdt860MidTurnLine(at),
	)
	return f
}

// cdt860Seam is the ACP client over the real node agent, spawning the fake
// `grok` host CLI, and it records each spawn's live capture so a test can read
// the idle reading a resume seeds (SPEC-044 ### CDT-860 AC3).
type cdt860Seam struct {
	hostadapter.Client
	hostCLI string
	mu      sync.Mutex
	caps    map[string]*hostadapter.Capture
	ended   map[string]chan struct{}
}

func (s *cdt860Seam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	ended := make(chan struct{})
	s.mu.Lock()
	if s.ended == nil {
		s.ended = map[string]chan struct{}{}
	}
	s.ended[req.RunID] = ended
	s.mu.Unlock()
	defer close(ended)
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		s.mu.Lock()
		if s.caps == nil {
			s.caps = map[string]*hostadapter.Capture{}
		}
		s.caps[req.RunID] = cap
		s.mu.Unlock()
	}
	req.Command, req.Args = s.hostCLI, nil
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

func (s *cdt860Seam) supervisionEnd(runID string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended[runID]
}

func (s *cdt860Seam) capture(runID string) *hostadapter.Capture {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.caps[runID]
}

// cdt860S118Files names the seam files the S118 scripts write.
type cdt860S118Files struct {
	frames, phase, spawns, steer string
}

func cdt860S118Env(t *testing.T) cdt860S118Files {
	t.Helper()
	dir := t.TempDir()
	f := cdt860S118Files{
		frames: filepath.Join(dir, "frames.txt"),
		phase:  filepath.Join(dir, "phase.txt"),
		spawns: filepath.Join(dir, "spawns.txt"),
		steer:  filepath.Join(dir, "steer.txt"),
	}
	t.Setenv("CDT860_FRAMES", f.frames)
	t.Setenv("CDT860_PHASE", f.phase)
	t.Setenv("CDT860_SPAWNS", f.spawns)
	t.Setenv("CDT860_STEER_OUT", f.steer)
	return f
}

// cdt860S118HostCLI writes the executable named grok whose body is the script.
func cdt860S118HostCLI(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "grok")
	body := "#!/bin/sh\nexec sh -c \"$CDT860_SCRIPT\"\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CDT860_SCRIPT", script)
	return path
}

// cdt860S118Chief builds one chiefd over the seam, with the steer answer-wait
// the never-answering arm pins short.
func cdt860S118Chief(t *testing.T, eng *journal.Engine, runID, hostCLI string,
	answerWait time.Duration) (*Chief, *cdt860Seam) {
	t.Helper()
	a := &agent.Agent{Runner: agent.Native{Stderr: io.Discard}, SteerAnswerWait: answerWait}
	seam := &cdt860Seam{Client: hostadapter.Client{A: a}, hostCLI: hostCLI}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: runID}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = cdtTestLoadBound(20 * time.Second)
	return c, seam
}

// cdt860SpawnCount reads the seam's spawn counter.
func cdt860SpawnCount(t *testing.T, f cdt860S118Files) int {
	t.Helper()
	raw, err := os.ReadFile(f.spawns)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatalf("read %s: %v", f.spawns, err)
	}
	n := 0
	for _, l := range strings.Split(string(raw), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			n++
		}
	}
	return n
}

// cdt860AwaitPhase waits until the n-th spawn records its phase line.
func cdt860AwaitPhase(t *testing.T, f cdt860S118Files, n int) {
	t.Helper()
	deadline := time.Now().Add(cdtTestLoadBound(20 * time.Second))
	for {
		raw, err := os.ReadFile(f.phase)
		if err == nil && strings.Count(string(raw), "\n") >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("spawn %d never reached its phase line: %q", n, raw)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// cdt860AwaitCaptureIdle polls one capture's idle reading, naming the reading it
// last saw when the window ends.
func cdt860AwaitCaptureIdle(t *testing.T, cap *hostadapter.Capture, wantIdle bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	idle, named := false, false
	for {
		if cap != nil {
			idle, named = cap.Idle()
			if named && idle == wantIdle {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the capture never read idle=%v (last idle=%v named=%v)",
				wantIdle, idle, named)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// cdt860Nudge posts the ladder's nudge sentence through the ladder's own route.
func cdt860Nudge(t *testing.T, c *Chief, runID string) {
	t.Helper()
	if err := c.Correct(context.Background(), CorrectRequest{
		RunID: runID, Message: IdleTurnNudgeMessage}); err != nil {
		t.Fatalf("the ladder's nudge: %v", err)
	}
}

// cdt860AwaitSteerFile waits for the child to record the frame it took.
func cdt860AwaitSteerFile(t *testing.T, path string, label string) string {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(raw)) != "" {
			return string(raw)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s was never written to the session (read %s: %v)", label, path, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The session's answer tail: the frame it took, the user_message_chunk witness
// of its text (the frame the CDT-884 probe recorded as the session's own print
// of a prompt it took), and the answer to its request id.
const cdt860TakeAndEcho = `read s; printf '%s\n' "$s" >> "$CDT860_FRAMES"; ` +
	`printf '%s\n' "$s" > "$CDT860_STEER_OUT"; ` +
	`msg=$(printf '%s' "$s" | sed 's/.*"text":"\([^"]*\)".*/\1/'); ` +
	`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` +
	grokSeamSessionID + `","update":{"sessionUpdate":"user_message_chunk","content":` +
	`{"type":"text","text":"'"$msg"'"}}}}'; ` +
	`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
	`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; `

// cdt860S118Script is the two-spawn session: spawn 1 opens the session, takes
// the premise, and ends its turn with no tool frame — the idle, loaded session
// the S118 shape describes. Spawn 2 is the resume's: it loads the same session
// over `session/load`, takes the continue prompt, and then prints NOTHING —
// the loaded session starts no turn of its own — before it takes the next frame
// the client writes and bears witness to it.
func cdt860S118Script() string {
	return `n=0; if [ -f "$CDT860_SPAWNS" ]; then n=$(wc -l < "$CDT860_SPAWNS"); fi; ` +
		`n=$((n+1)); printf 'spawn %s\n' "$n" >> "$CDT860_SPAWNS"; ` +
		acpHandshakeDrain +
		`sid=1; if [ "$n" != 1 ]; then sid=2; fi; ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"` + grokSeamSessionID + `"}}\n' "$sid"; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT860_FRAMES"; ` +
		// The resume's spawn is handed two prompt frames — the rendered
		// premise row and the SPEC-054 AC8 continue prompt — before anything
		// the client steers.
		`if [ "$n" != 1 ]; then read q; printf '%s\n' "$q" >> "$CDT860_FRAMES"; fi; ` +
		// Spawn 1 answers its prompt with a turn end and no tool frame; spawn 2
		// answers with nothing at all.
		`if [ "$n" = 1 ]; then ` + acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt874IdleTurnEnd + `'; fi; ` +
		`printf 'ready %s\n' "$n" >> "$CDT860_PHASE"; ` +
		cdt860TakeAndEcho +
		`sleep 20`
}

// AC3 before a resume: the nudge reaches the session the host stopped mid-turn.
// The tree is the S118 shape, the reading names it, and the ladder's exact
// sentence lands in that session and closes `injected` — the pair never closes
// `failed`, and no `no delivery within` reason is ever written for it.
func TestTheNudgeReachesASessionHaltedMidTurn(t *testing.T) {
	const runID = "grok-cdt-860-s118"
	eng := newEngineWideStall(t)
	files := cdt860S118Env(t)
	cdt860MidTurnTree(t, time.Now().UTC())
	hostCLI := cdt860S118HostCLI(t, cdt860S118Script())
	ctx := context.Background()

	c, seam := cdt860S118Chief(t, eng, runID, hostCLI, 2*time.Second)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	res, err := c.Route(ctx, RouteRequest{
		Kind: "defect", Title: "CDT-860 mid-turn nudge", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	cdt860AwaitPhase(t, files, 1)
	awaitJournaledSession(t, c, res.RunID)
	cdt860AwaitCaptureIdle(t, seam.capture(res.RunID), true)

	// The shape the AC names, read through the shipped liveness seam.
	st := stateOfRun(t, eng, res.RunID)
	live, err := c.sessionLiveness().Liveness(ctx, st)
	if err != nil {
		t.Fatalf("the session liveness: %v", err)
	}
	if !live.Readable || !live.MidTurnHalted {
		t.Fatalf("the tree is not the S118 shape: %+v", live)
	}
	if live.TurnEnded {
		t.Errorf("the mid-turn abort reads as a completed turn: the idle finding's "+
			"own detector is the only one (AC2): %+v", live)
	}

	cdt860Nudge(t, c, res.RunID)
	raw := cdt860AwaitSteerFile(t, files.steer, "the nudge")
	if !strings.Contains(raw, IdleTurnNudgeMessage) {
		t.Errorf("the session took %q, want the exact AC2 sentence %q", raw, IdleTurnNudgeMessage)
	}
	got := cdt855WaitCorrections(t, srv, res.RunID, 1, CorrectionInjected)[0]
	payload, _, rawOut := cdt888SteerOutcome(t, eng, res.RunID)
	if payload.Delivered == nil || !*payload.Delivered || !payload.Injected {
		t.Errorf("the nudge closed %s, want delivered+injected", rawOut)
	}
	if strings.Contains(rawOut, agent.SteerQueueBoundPrefix) {
		t.Errorf("a loaded, reachable session closed on the delivery bound: %s", rawOut)
	}
	if strings.Contains(rawOut, "no host answer") {
		t.Errorf("the nudge closed on the answer bound: %s", rawOut)
	}
	if got.State != CorrectionInjected {
		t.Errorf("the served correction = %+v, want injected", got)
	}
}

// AC3 after a resume: the re-spawned client of a session the host stopped
// mid-turn starts no turn, so the fresh capture decodes no boundary frame. The
// reading the chief proved on the loaded session seeds that capture, and the
// nudge reaches the resumed session and closes `injected` — the correction is
// written to the child, never left queued to the delivery bound.
func TestTheNudgeReachesTheResumedSessionThatStartsNoTurn(t *testing.T) {
	const runID = "grok-cdt-860-s118-resume"
	eng := newEngineWideStall(t)
	files := cdt860S118Env(t)
	cdt860MidTurnTree(t, time.Now().UTC())
	hostCLI := cdt860S118HostCLI(t, cdt860S118Script())
	ctx := context.Background()

	c, seam := cdt860S118Chief(t, eng, runID, hostCLI, 2*time.Second)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	res, err := c.Route(ctx, RouteRequest{
		Kind: "defect", Title: "CDT-860 resumed nudge", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	cdt860AwaitPhase(t, files, 1)
	awaitJournaledSession(t, c, res.RunID)

	// The park and the resume: the same run, the same session, loaded back over
	// `session/load`, with its runner unloaded in between.
	if _, err := c.Suspend(ctx, res.RunID, false); err != nil {
		t.Fatalf("suspend the run: %v", err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		if st := stateOfRun(t, eng, res.RunID); st.Name() == "suspended" && !runReady(res.RunID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the parked run never unloaded its runner: state=%s ready=%v",
				stateOfRun(t, eng, res.RunID).Name(), runReady(res.RunID))
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := c.Resume(ctx, res.RunID); err != nil {
		t.Fatalf("resume the parked run: %v", err)
	}
	cdt860AwaitPhase(t, files, 2)
	if n := cdt860SpawnCount(t, files); n != 2 {
		t.Fatalf("spawns = %d, want the run and its resume", n)
	}

	// The fresh capture carries the reading the chief proved on the loaded
	// session: it names the session idle before it decodes any frame at all.
	next := seam.capture(res.RunID)
	if next == nil {
		t.Fatal("the resume's capture was never recorded")
	}
	cdt860AwaitCaptureIdle(t, next, true)

	cdt860Nudge(t, c, res.RunID)
	raw := cdt860AwaitSteerFile(t, files.steer, "the nudge after the resume")
	if !strings.Contains(raw, IdleTurnNudgeMessage) {
		t.Errorf("the resumed session took %q, want the exact AC2 sentence %q",
			raw, IdleTurnNudgeMessage)
	}
	got := cdt855WaitCorrections(t, srv, res.RunID, 1, CorrectionInjected)
	for i, cr := range got {
		if cr.State != CorrectionInjected {
			t.Errorf("correction %d = %+v, want injected", i+1, cr)
		}
	}
	payload, _, rawOut := cdt888SteerOutcome(t, eng, res.RunID)
	if payload.Delivered == nil || !*payload.Delivered || !payload.Injected {
		t.Errorf("the resumed nudge closed %s, want delivered+injected", rawOut)
	}
	if strings.Contains(rawOut, agent.SteerQueueBoundPrefix) {
		t.Errorf("the resumed session closed on the delivery bound: %s", rawOut)
	}
}

// AC3's negative arm: a session that takes the frame and answers nothing, and
// bears witness to nothing, still closes `failed`. A reachable session is a
// session that answers; the nudge never rewrites a silent one as delivered.
func TestTheNudgeOnASilentSessionStillClosesFailed(t *testing.T) {
	const runID = "grok-cdt-860-s118-silent"
	eng := newEngineWideStall(t)
	files := cdt860S118Env(t)
	cdt860MidTurnTree(t, time.Now().UTC())
	// The tail takes the frame and answers nothing, echoing no witness.
	script := `n=1; printf 'spawn 1\n' >> "$CDT860_SPAWNS"; ` +
		acpHandshakeDrain +
		`printf '%s\n' '` + cdt855SessionResp + `'; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT860_FRAMES"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt874IdleTurnEnd + `'; ` +
		`printf 'ready 1\n' >> "$CDT860_PHASE"; ` +
		`read s; printf '%s\n' "$s" > "$CDT860_STEER_OUT"; sleep 20`
	hostCLI := cdt860S118HostCLI(t, script)
	ctx := context.Background()

	c, seam := cdt860S118Chief(t, eng, runID, hostCLI, 700*time.Millisecond)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	res, err := c.Route(ctx, RouteRequest{
		Kind: "defect", Title: "CDT-860 silent session", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	cdt860AwaitPhase(t, files, 1)
	awaitJournaledSession(t, c, res.RunID)
	cdt860AwaitCaptureIdle(t, seam.capture(res.RunID), true)

	cdt860Nudge(t, c, res.RunID)
	got := cdt855WaitCorrections(t, srv, res.RunID, 1, CorrectionFailed)
	if got[0].State != CorrectionFailed {
		t.Fatalf("the silent session's correction = %+v, want failed", got[0])
	}
	if strings.Contains(got[0].Error, agent.SteerQueueBoundPrefix) {
		t.Errorf("a session that took the frame closed on the delivery bound: %+v", got[0])
	}
	payload, _, rawOut := cdt888SteerOutcome(t, eng, res.RunID)
	if payload.Injected {
		t.Errorf("a silent session closed the pair injected: %s", rawOut)
	}
}
