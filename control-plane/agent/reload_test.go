package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

// AC1: the reload bound is a named, monotone function of the resumed session's
// on-disk size — a floor above the plain start's 30 s, a ceiling, a named
// default above 30 s for an unreadable size, and a size past the ceiling that
// costs no arithmetic overflow.
func TestReloadBoundIsSizedFromTheSessionSize(t *testing.T) {
	if ReloadSessionWaitFloor <= DefaultPremiseSessionWait {
		t.Errorf("the reload floor %s is not above the plain start's %s (AC1)",
			ReloadSessionWaitFloor, DefaultPremiseSessionWait)
	}
	if DefaultReloadSessionWait <= DefaultPremiseSessionWait {
		t.Errorf("the unreadable-session default %s is not above %s (AC1)",
			DefaultReloadSessionWait, DefaultPremiseSessionWait)
	}
	if DefaultReloadSessionWait > ReloadSessionWaitCeiling {
		t.Errorf("the default %s is past the ceiling %s", DefaultReloadSessionWait,
			ReloadSessionWaitCeiling)
	}
	if got := reloadSessionBound(0, true); got != ReloadSessionWaitFloor {
		t.Errorf("an empty session's bound = %s, want the floor %s", got, ReloadSessionWaitFloor)
	}
	// Monotone: a bigger session never gets a shorter bound.
	prev := reloadSessionBound(1, true)
	for _, size := range []int64{1 << 20, 4 << 20, 8 << 20, 64 << 20, 512 << 20} {
		got := reloadSessionBound(size, true)
		if got < prev {
			t.Errorf("a %d-byte session's bound %s is below a smaller one's %s", size, got, prev)
		}
		prev = got
	}
	if got := reloadSessionBound(8<<20, true); got <= DefaultPremiseSessionWait {
		t.Errorf("an 8 MiB session's bound = %s, want above the plain start's %s (AC1)",
			got, DefaultPremiseSessionWait)
	}
	if got := reloadSessionBound(reloadSizedCeilingBytes, true); got != ReloadSessionWaitCeiling {
		t.Errorf("the ceiling size's bound = %s, want %s", got, ReloadSessionWaitCeiling)
	}
	if got := reloadSessionBound(int64(^uint64(0)>>1), true); got != ReloadSessionWaitCeiling {
		t.Errorf("the largest size's bound = %s, want the ceiling %s, not an overflow",
			got, ReloadSessionWaitCeiling)
	}
	if got := reloadSessionBound(8<<20, false); got != DefaultReloadSessionWait {
		t.Errorf("an unreadable size's bound = %s, want the named default %s",
			got, DefaultReloadSessionWait)
	}
}

// writeSessionTree lays out one fixture Grok session tree of `size` bytes and
// answers the agent whose roots read it. The directory comes from the shared
// resolver the bound rides — `sessiontree.GrokSessionDir` — so the fixture
// cannot drift from the layout the code reads (SPEC-003 copy-extract, the
// CDT-889 re-review).
func writeSessionTree(t *testing.T, home, cwd, sessionID string, size int) *Agent {
	t.Helper()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return cwd, nil },
	}
	dir, reason := sessiontree.GrokSessionDir(sessiontree.Grok, sessionID, roots)
	if dir == "" {
		t.Fatalf("the fixture session %q does not resolve: %s", sessionID, reason)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"),
		make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	return &Agent{SessionRoots: roots}
}

// AC1: the bound is sized from the resumed session's tree through the shared
// session-tree resolver — the same resolver the Chief's transcript, helper-agent,
// and session-directory reads ride — and every read failure takes the named
// default.
func TestReloadBoundReadsTheSessionTreeThroughTheSharedResolver(t *testing.T) {
	home, cwd := t.TempDir(), "/work/proj"
	a := writeSessionTree(t, home, cwd, "sess-big", 8<<20)
	writeSessionTree(t, home, cwd, "sess-small", 1<<10)

	got := a.reloadSessionWait("grok", "sess-big")
	if want := reloadSessionBound(8<<20, true); got != want {
		t.Errorf("the 8 MiB session's bound = %s, want the size's %s", got, want)
	}
	if got <= DefaultPremiseSessionWait {
		t.Errorf("the 8 MiB session's bound = %s, want above %s (AC1)",
			got, DefaultPremiseSessionWait)
	}
	if small := a.reloadSessionWait("grok", "sess-small"); got <= small {
		t.Errorf("the big session's bound %s does not exceed the small one's %s", got, small)
	}
	if missing := a.reloadSessionWait("grok", "sess-absent"); missing != DefaultReloadSessionWait {
		t.Errorf("a missing tree's bound = %s, want the named default %s",
			missing, DefaultReloadSessionWait)
	}
	if other := a.reloadSessionWait("claude", "sess-big"); other != DefaultReloadSessionWait {
		t.Errorf("a host with no such tree's bound = %s, want the named default %s",
			other, DefaultReloadSessionWait)
	}
	if bad := a.reloadSessionWait("grok", "../escape"); bad != DefaultReloadSessionWait {
		t.Errorf("an escaping session id's bound = %s, want the named default %s",
			bad, DefaultReloadSessionWait)
	}
}

// AC1: a plain start keeps the 30 s premise session wait, and a reload run
// rides its own bound — the two bounds never share a run.
func TestStartRidesThePremiseWaitAndAReloadRidesTheReloadBound(t *testing.T) {
	a := &Agent{}
	if got := a.reloadBoundOf(StartRequest{SessionRoute: sessionNewFrameName}); got != 0 {
		t.Errorf("a start's reload bound = %s, want 0 — the run rides %s (AC1)",
			got, DefaultPremiseSessionWait)
	}
	if got := a.sessionIDWait("no-such-run"); got != DefaultPremiseSessionWait {
		t.Errorf("an unregistered run's session-id bound = %s, want %s",
			got, DefaultPremiseSessionWait)
	}
	a.setReloadWait("CDT-889", ReloadSessionWaitFloor)
	defer a.setReloadWait("CDT-889", 0)
	if got := a.sessionIDWait("CDT-889"); got != ReloadSessionWaitFloor {
		t.Errorf("the reload run's session-id bound = %s, want the registered %s",
			got, ReloadSessionWaitFloor)
	}
	// The override seam is the test's knob, and it applies to the reload alone.
	b := &Agent{ReloadSessionWait: 2 * time.Second}
	if got := b.reloadBoundOf(StartRequest{SessionRoute: sessionLoadFrameName}); got != 2*time.Second {
		t.Errorf("the seam's reload bound = %s, want the override", got)
	}
	if got := b.reloadBoundOf(StartRequest{SessionRoute: sessionNewFrameName}); got != 0 {
		t.Errorf("the seam moved a start's bound: %s", got)
	}
}

// AC1: a large session whose `session/load` answer lands past the 30 s premise
// session wait and inside the reload bound captures the session id, journals the
// same session in `agent.session` and the `agent.continue` turn, and the run
// continues with no `handshake_failed` halt. The 250 ms premise wait stands in
// for the 30 s one on the wait clock; the 10 s reload bound stands in for the
// computed bound of a multi-megabyte session.
func TestReloadAnswersPastThePremiseWaitInsideTheBound(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-889-AC1"
	_, promptOut := acpFiles(t)
	const wantSession = "01a20e68-d7e1-7bc0-9eb8-915deef0e64b"

	cap := &acpCapture{sessionFrame: sessionLoadFrameName}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 250 * time.Millisecond,
		ReloadSessionWait:  10 * time.Second}
	// The child answers the load handshake a second in — past the premise
	// session wait, inside the reload bound — then takes the continue prompt.
	req := startReq(runID,
		`read a; read b; read c; sleep 1; `+
			`sed -n '4p' "$CDT679_TEST_TRANSCRIPT"; `+
			`read p; printf '%s\n' "$p" > "$CDT679_TEST_PROMPT_OUT"`)
	req.Handshake = acpHandshakeFrames
	req.SessionRoute = sessionLoadFrameName
	req.ResumeSessionID = wantSession
	req.Continue = "Carry on: the restart ended your subagents."
	req.ContinueFrame = premiseTestFrame

	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v (capture id %q, handshake error %q)",
			err, cap.SessionID(), cap.HandshakeError())
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Fatalf("state = %s, want the run to continue with no halt (AC1)", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("run_halted rows = %d, want none", n)
	}
	sess := effectByKey(t, eng, runID, "agent:session:"+runID+"#1")
	if !strings.Contains(string(sess.Outcome), `"session_id":"`+wantSession+`"`) {
		t.Errorf("session outcome %s, want the reloaded session id", sess.Outcome)
	}
	cont := effectByKey(t, eng, runID, "agent:continue:"+runID+"#1")
	if !strings.Contains(string(cont.Intent), `"session_id":"`+wantSession+`"`) {
		t.Errorf("continue intent %s, want the same session id the load captured", cont.Intent)
	}
	if !strings.Contains(string(cont.Outcome), `"delivered":true`) {
		t.Errorf("continue outcome %s, want the turn delivered on the capture tick", cont.Outcome)
	}
	gotSession, gotPrompt := readFirstFrame(t, promptOut)
	if gotSession != wantSession || gotPrompt != req.Continue {
		t.Errorf("continue frame = (%q, %q), want the reloaded id and the prompt",
			gotSession, gotPrompt)
	}
}

// AC1 + AC2: a `session/load` that answers past the reload bound halts
// `handshake_failed` with a cause naming the reload bound and the frame it
// waited on. The plain start's wording is untouched (the CDT-679/CDT-807 tests
// above pin it).
func TestReloadHaltsPastTheBoundNamingTheBound(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-889-BOUND"
	acpFiles(t)

	cap := &acpCapture{sessionFrame: sessionLoadFrameName}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 10 * time.Second,
		ReloadSessionWait:  250 * time.Millisecond}
	// The child answers `initialize` and never answers the load: a host
	// replaying a session too large to answer inside the bound.
	req := startReq(runID,
		`read a; read b; read c; sed -n '1p' "$CDT679_TEST_TRANSCRIPT"; sleep 30`)
	req.Handshake = acpHandshakeFrames
	req.SessionRoute = sessionLoadFrameName
	req.ResumeSessionID = "sess-889"

	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	st := state(t, eng, runID)
	if st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want the named halt the CDT-860 ladder reads (AC2)", st.Name())
	}
	h := haltedRow(t, eng, runID)
	if h.Reason != run.ReasonHandshakeFailed {
		t.Errorf("halt reason = %q, want %q", h.Reason, run.ReasonHandshakeFailed)
	}
	if !strings.Contains(h.Detail, "reload bound 250ms") ||
		!strings.Contains(h.Detail, sessionLoadFrameName) {
		t.Errorf("halt = %+v, want a detail naming the reload bound and the load frame (AC1)", h)
	}
	if strings.Contains(h.Detail, sessionNewFrameName) {
		t.Errorf("halt detail %q names the start's frame", h.Detail)
	}
}
