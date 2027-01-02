package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
)

// cdt957Capture is the capture seam for the handshake verdict proofs. It
// carries no session id and stamps only the host output the test names.
type cdt957Capture struct {
	mu   sync.Mutex
	last string
}

func (c *cdt957Capture) Write(p []byte) (int, error)   { return len(p), nil }
func (c *cdt957Capture) SessionID() string             { return "" }
func (c *cdt957Capture) HandshakeError() string        { return "" }
func (c *cdt957Capture) HandshakeSessionFrame() string { return sessionNewFrameName }
func (c *cdt957Capture) LastOutputTS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}
func (c *cdt957Capture) setLast(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = journal.FormatTS(at)
}

func cdt957WriteModelMap(t *testing.T, root, body string) {
	t.Helper()
	path := filepath.Join(root, ".claude", "dev-team", "models.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// MUST: SPEC-070 CDT-957 AC1/AC2 — fresh starts use Grok's 120 s default,
// other hosts keep 30 s, an explicit test bound remains the default, and a
// session/load registration still wins over the fresh-start bound.
func TestCDT957FreshStartBoundsArePerHost(t *testing.T) {
	root := t.TempDir()
	t.Setenv(journal.EnvMROOT, root)
	t.Setenv("HOME", t.TempDir())
	a := &Agent{}
	if got := a.startSessionWait(StartRequest{Host: "grok"}); got != 120*time.Second {
		t.Errorf("grok fresh bound = %s, want 120s", got)
	}
	for _, host := range []string{"claude-code", "omp", "mini-swe", ""} {
		if got := a.startSessionWait(StartRequest{Host: host}); got != DefaultPremiseSessionWait {
			t.Errorf("%s fresh bound = %s, want %s", host, got, DefaultPremiseSessionWait)
		}
	}
	cdt957WriteModelMap(t, root, `{"host_session_wait_s":{"grok":90}}`)
	b := &Agent{PremiseSessionWait: 250 * time.Millisecond}
	if got := b.startSessionWait(StartRequest{Host: "grok"}); got != 250*time.Millisecond {
		t.Errorf("test-bound grok fresh bound = %s, want the test bound", got)
	}
	a.setReloadWait("reload", ReloadSessionWaitFloor)
	defer a.setReloadWait("reload", 0)
	a.setSessionWait("reload", 120*time.Second)
	defer a.setSessionWait("reload", 0)
	if got := a.sessionIDWait("reload"); got != ReloadSessionWaitFloor {
		t.Errorf("reload sessionIDWait = %s, want unchanged reload bound %s", got, ReloadSessionWaitFloor)
	}
}

// MUST: SPEC-070 CDT-957 AC3 — a valid Model-map row overrides the host
// default; an invalid row resolves the default and emits one diagnostic without
// refusing the start.
func TestCDT957ModelMapOverrideAndDiagnostic(t *testing.T) {
	root := t.TempDir()
	t.Setenv(journal.EnvMROOT, root)
	t.Setenv("HOME", t.TempDir())
	cdt957WriteModelMap(t, root, `{"host_session_wait_s":{"grok":90}}`)
	a := &Agent{}
	if got := a.startSessionWait(StartRequest{Host: "grok"}); got != 90*time.Second {
		t.Errorf("overridden grok bound = %s, want 90s", got)
	}

	cdt957WriteModelMap(t, root, `{"host_session_wait_s":{"grok":"slow"}}`)
	var notes strings.Builder
	b := &Agent{Diagnostics: &notes}
	if got := b.startSessionWait(StartRequest{Host: "grok"}); got != 120*time.Second {
		t.Errorf("invalid grok bound = %s, want default 120s", got)
	}
	_ = b.startSessionWait(StartRequest{Host: "grok"})
	if n := strings.Count(notes.String(), "host_session_wait_s"); n != 1 {
		t.Errorf("diagnostic count = %d, want one: %q", n, notes.String())
	}
}

// MUST: SPEC-070 CDT-957 AC2/AC4 — with no host output the handshake halts at
// the bound; a newer captured host byte moves the anchor, and a full bound of
// silence after that byte halts with the bound named in the detail.
func TestCDT957HandshakeWaitUsesCaptureLiveness(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	now := start
	cap := &cdt957Capture{}
	a := &Agent{Now: func() time.Time { return now }}
	a.setSessionWait("run", 120*time.Second)
	defer a.setSessionWait("run", 0)
	epoch := a.registerRunner("run", Native{Stdout: cap})
	defer a.releaseRunner("run", epoch)
	hs := &handshake{since: start, route: sessionNewFrameName}

	now = start.Add(119 * time.Second)
	if cause := a.handshakeHaltCause("run", hs, "", nil); cause != "" {
		t.Errorf("halt before the silent bound = %q", cause)
	}
	now = start.Add(120 * time.Second)
	cause := a.handshakeHaltCause("run", hs, "", nil)
	if cause == "" || !strings.Contains(cause, "2m0s") {
		t.Errorf("halt at the silent bound = %q, want the 2m0s bound", cause)
	}

	cap.setLast(start.Add(110 * time.Second))
	now = start.Add(229 * time.Second)
	if cause := a.handshakeHaltCause("run", hs, "", nil); cause != "" {
		t.Errorf("live host halted before last-write + bound: %q", cause)
	}
	now = start.Add(230 * time.Second)
	if cause := a.handshakeHaltCause("run", hs, "", nil); cause == "" || !strings.Contains(cause, "2m0s") {
		t.Errorf("halt after last-write + bound = %q, want the 2m0s bound", cause)
	}
}

// MUST: SPEC-070 CDT-957 AC1 — the session/load reload keeps its write-stamp
// timing even when its capture has output. The new liveness anchor belongs to
// fresh session/new starts; reload sizing and expiry stay unchanged.
func TestCDT957ReloadKeepsWriteAnchor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	now := start.Add(46 * time.Second)
	cap := &cdt957Capture{}
	cap.setLast(start.Add(100 * time.Second))
	a := &Agent{Now: func() time.Time { return now }}
	a.setReloadWait("run", ReloadSessionWaitFloor)
	defer a.setReloadWait("run", 0)
	epoch := a.registerRunner("run", Native{Stdout: cap})
	defer a.releaseRunner("run", epoch)
	hs := &handshake{since: start, route: sessionLoadFrameName}
	if cause := a.handshakeHaltCause("run", hs, "", nil); cause == "" ||
		!strings.Contains(cause, ReloadSessionWaitFloor.String()) {
		t.Errorf("reload halt = %q, want expiry at the unchanged %s write bound",
			cause, ReloadSessionWaitFloor)
	}
}

// cdt957DelayedRunner exposes a capture's session id only after the injected
// clock reaches the response delay. The process still speaks the real ACP
// handshake and premise frames; only the host answer is held back.
type cdt957DelayedRunner struct {
	Native
	now   func() time.Time
	since time.Time
	delay time.Duration
}

func (r *cdt957DelayedRunner) CapturedSessionID() string {
	if r.now().Sub(r.since) < r.delay {
		return ""
	}
	return r.Native.CapturedSessionID()
}

// MUST: SPEC-070 CDT-957 AC1 — a Grok session/new answer 45 s after the
// handshake write starts successfully on the 120 s bound, rather than taking
// the old 30 s halt. The child reads the premise only after that answer.
func TestCDT957DelayedGrokSessionStartsAfterFortyFiveSeconds(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	const runID = "CDT-957-DELAY"
	_, promptOut := acpFiles(t)
	cap := &acpCapture{}
	start := time.Now().UTC().Truncate(time.Second)
	var mu sync.Mutex
	now := start
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	setNow := func(at time.Time) {
		mu.Lock()
		now = at
		mu.Unlock()
	}
	r := &cdt957DelayedRunner{
		Native: Native{Stdout: cap, Stderr: io.Discard},
		now:    clock, since: start, delay: 45 * time.Second,
	}
	a := &Agent{Runner: r, Now: clock}
	req := startReq(runID,
		`read a; read b; read c; read p; printf '%s\n' "$p" > "$CDT679_TEST_PROMPT_OUT"`)
	req.Host = "grok"
	req.Premise = "The delayed Grok session still starts."
	req.PremiseFrame = premiseTestFrame
	req.Handshake = acpHandshakeFrames
	done := supervise(t, a, eng, req)
	waitRunner(t, eng, runID)
	waitFor(t, eng, runID, func(st *journal.State) bool {
		e, ok := st.EffectByKey("agent:handshake:" + runID + "#1")
		return ok && !e.Pending()
	}, "the handshake write")
	// The outcome is journaled just before hs.since is assigned; let the
	// supervision enter its poll loop before moving the injected clock.
	time.Sleep(2 * pollInterval)

	setNow(start.Add(44 * time.Second))
	time.Sleep(2 * pollInterval)
	if st := state(t, eng, runID); st.Name() == "halted:handshake_failed" {
		t.Fatalf("run halted before the 45 s response: %+v", st.Halt)
	}
	setNow(start.Add(45 * time.Second))
	time.Sleep(2 * pollInterval)
	if st := state(t, eng, runID); st.Name() == "halted:handshake_failed" {
		t.Fatalf("run halted at 45 s under the 120 s Grok bound: %+v", st.Halt)
	}

	lines := fixtureLines(t, "grok-acp-session-frames.jsonl")
	cap.feed(t, lines[3])
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("supervise after the delayed answer: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the delayed Grok start did not finish")
	}
	if got := state(t, eng, runID).Name(); got != "completed" {
		t.Errorf("state = %s, want completed", got)
	}
	if cap.SessionID() == "" {
		t.Error("the delayed session/new response captured no session id")
	}
	if _, err := os.Stat(promptOut); err != nil {
		t.Errorf("premise was not delivered after the delayed answer: %v", err)
	}
}

// MUST: SPEC-070 CDT-957 AC2 — a silent admitted Grok start halts at the
// configured bound and returns its C5 slot to the queue.
func TestCDT957SilentGrokHaltReleasesSlot(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	const runID = "CDT-957-SILENT"
	acpFiles(t)
	cap := &acpCapture{}
	q := admissionQueue(t, eng)
	a := &Agent{
		Runner:             Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 50 * time.Millisecond,
		NewQueue:           func(*journal.Engine) Admitter { return q },
	}
	req := startReq(runID, `read a; read b; read c; sleep 30`)
	req.Host = "grok"
	req.Handshake = acpHandshakeFrames
	if err := a.Supervise(context.Background(), eng, req); !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	if st := state(t, eng, runID); st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want halted:handshake_failed", st.Name())
	}
	if detail := haltedRow(t, eng, runID).Detail; !strings.Contains(detail, "50ms") {
		t.Errorf("halt detail = %q, want the configured 50ms bound", detail)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotReleased {
		t.Errorf("slot state = %q, want %q", got, queue.SlotReleased)
	}
}

// MUST: SPEC-070 CDT-957 AC1/AC3 — both the start path and the version
// endpoint use one per-host default reader.
func TestCDT957HostSessionWaitDefaultIsShared(t *testing.T) {
	for _, tc := range []struct {
		host string
		want time.Duration
	}{
		{"grok", 120 * time.Second},
		{"claude-code", 30 * time.Second},
		{"omp", 30 * time.Second},
		{"mini-swe", 30 * time.Second},
		{"", 30 * time.Second},
	} {
		if got := HostSessionWaitDefault(tc.host); got != tc.want {
			t.Errorf("HostSessionWaitDefault(%q) = %s, want %s", tc.host, got, tc.want)
		}
	}
}

// MUST: SPEC-070 CDT-957 AC2 — injected-clock halts land at an overridden
// Grok bound and at the unchanged non-Grok default, with the bound in the
// detail and no early halt.
func TestCDT957InjectedClockHaltsAtConfiguredBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		host string
		body string
		want time.Duration
	}{
		{name: "overridden Grok bound", host: "grok", body: `{"host_session_wait_s":{"grok":90}}`, want: 90 * time.Second},
		{name: "non-Grok default", host: "omp", want: 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv(journal.EnvMROOT, root)
			t.Setenv("HOME", t.TempDir())
			if tc.body != "" {
				cdt957WriteModelMap(t, root, tc.body)
			}
			start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
			now := start
			cap := &cdt957Capture{}
			a := &Agent{Now: func() time.Time { return now }}
			wait := a.startSessionWait(StartRequest{Host: tc.host})
			if wait != tc.want {
				t.Fatalf("start bound = %s, want %s", wait, tc.want)
			}
			a.setSessionWait("run", wait)
			defer a.setSessionWait("run", 0)
			epoch := a.registerRunner("run", Native{Stdout: cap})
			defer a.releaseRunner("run", epoch)
			hs := &handshake{since: start, route: sessionNewFrameName}

			now = start.Add(wait - time.Nanosecond)
			if cause := a.handshakeHaltCause("run", hs, "", nil); cause != "" {
				t.Fatalf("halt before %s = %q", tc.want, cause)
			}
			now = start.Add(wait)
			cause := a.handshakeHaltCause("run", hs, "", nil)
			if cause == "" || !strings.Contains(cause, tc.want.String()) {
				t.Errorf("halt at %s = %q, want the bound in the detail", tc.want, cause)
			}
		})
	}
}

// cdt957LiveCapture adds the host-output liveness stamp to the recorded ACP
// capture. The test feeds the recording through this write path so the
// supervision reads the same capture contract as a live Grok host.
type cdt957LiveCapture struct {
	*acpCapture
	now func() time.Time

	mu   sync.Mutex
	last time.Time
}

func (c *cdt957LiveCapture) Write(p []byte) (int, error) {
	n, err := c.acpCapture.Write(p)
	if len(p) > 0 {
		c.mu.Lock()
		c.last = c.now()
		c.mu.Unlock()
	}
	return n, err
}

func (c *cdt957LiveCapture) LastOutputTS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last.IsZero() {
		return ""
	}
	return journal.FormatTS(c.last)
}

func (c *cdt957LiveCapture) feed(t *testing.T, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if _, err := c.Write([]byte(line + "\n")); err != nil {
			t.Fatalf("feed %q: %v", line, err)
		}
	}
}

// MUST: SPEC-070 CDT-957 AC4 — setup-phase output moves the liveness anchor;
// a start past its original bound still succeeds when the host answers before
// a full bound of silence since the newest setup frame.
func TestCDT957SetupOutputKeepsStartAlivePastBound(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	const runID = "CDT-957-LIVE"
	_, promptOut := acpFiles(t)
	lines := fixtureLines(t, "grok-acp-session-frames.jsonl")
	start := time.Now().UTC().Truncate(time.Second)
	var mu sync.Mutex
	now := start
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	setNow := func(at time.Time) {
		mu.Lock()
		now = at
		mu.Unlock()
	}
	cap := &cdt957LiveCapture{acpCapture: &acpCapture{}, now: clock}
	a := &Agent{
		Runner:             Native{Stdout: cap, Stderr: io.Discard},
		Now:                clock,
		PremiseSessionWait: 10 * time.Second,
	}
	req := startReq(runID,
		`read a; read b; read c; read p; printf '%s\n' "$p" > "$CDT679_TEST_PROMPT_OUT"`)
	req.Host = "grok"
	req.Premise = "Setup output keeps this Grok start alive."
	req.PremiseFrame = premiseTestFrame
	req.Handshake = acpHandshakeFrames
	done := supervise(t, a, eng, req)
	waitRunner(t, eng, runID)
	waitFor(t, eng, runID, func(st *journal.State) bool {
		e, ok := st.EffectByKey("agent:handshake:" + runID + "#1")
		return ok && !e.Pending()
	}, "the handshake write")
	time.Sleep(2 * pollInterval)

	// The first setup frame is at the handshake stamp; the second arrives
	// before the ten-second bound. The injected clock then passes the original
	// bound while only nine seconds have elapsed since the newest host byte.
	cap.feed(t, lines[1])
	setNow(start.Add(6 * time.Second))
	cap.feed(t, lines[2])
	setNow(start.Add(15 * time.Second))
	if got, want := cap.LastOutputTS(), journal.FormatTS(start.Add(6*time.Second)); got != want {
		t.Fatalf("capture last output = %q, want %q", got, want)
	}
	if got := a.capturedOutputTS(runID); got == "" {
		t.Fatal("the supervised runner did not expose the capture output stamp")
	} else if anchor := a.sessionIDAnchor(runID, start); !anchor.Equal(start.Add(6 * time.Second)) {
		t.Fatalf("session anchor = %s, want the newest setup frame at %s (capture %q)", anchor, start.Add(6*time.Second), got)
	}
	time.Sleep(2 * pollInterval)
	if st := state(t, eng, runID); st.Name() == "halted:handshake_failed" {
		t.Fatalf("live setup output did not move the anchor: %+v", st.Halt)
	}

	cap.feed(t, lines[3])
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("supervise after setup output and session/new: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the live setup-phase start did not finish")
	}
	if got := state(t, eng, runID).Name(); got != "completed" {
		t.Errorf("state = %s, want completed", got)
	}
	if cap.SessionID() == "" {
		t.Error("the session/new response captured no session id")
	}
	if _, err := os.Stat(promptOut); err != nil {
		t.Errorf("premise was not delivered after the live setup frames: %v", err)
	}
}
