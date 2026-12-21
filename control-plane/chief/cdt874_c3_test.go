package chief

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-058 AC2 (CDT-874-C3): the takeover reattach carries the shim's sticky
// idle reading into the reattached capture. The cdt855 takeover seam is
// reused unchanged; this file adds a thin wrapper that keeps the capture the
// adapter hands each verb, and proves seeding and tick-1 survival only — no
// correction-delivery assertion (Q7: C2's gate owns delivery, C5 proves the
// end-to-end). All new symbols are cdt874C3*-prefixed.

// cdt874C3TurnEnd is the prompt-response turn-end frame: the answer to the
// premise's request id, which arms the capture's idle reading.
const cdt874C3TurnEnd = `{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`

// cdt874C3Script is the fake Grok ACP session of the takeover idle proof:
// handshake, session/new answer, the premise read, the turn-end frame, a
// marker, then NO boundary frame until the test creates the clear marker —
// at which point one tool_call frame lands. Every later stdin line is
// appended to the after-takeover file so the test names any frame the reattach
// wrote (a handshake, a premise re-delivery).
func cdt874C3Script() string {
	return acpHandshakeDrain +
		`printf '%s\n' '` + cdt855SessionResp + `'; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT874C3_PREMISE_OUT"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt874C3TurnEnd + `'; ` +
		`: > "$CDT874C3_TURNEND_OUT"; ` +
		`( while [ ! -f "$CDT874C3_CLEAR_OUT" ]; do sleep 0.05; done; ` +
		`printf '%s\n' '` + cdt855ToolOpen + `'; : > "$CDT874C3_CLEARED_OUT" ) & ` +
		`while IFS= read -r s; do printf '%s\n' "$s" >> "$CDT874C3_AFTER_OUT"; done; sleep 20`
}

// cdt874C3HostCLI writes the fake host executable that runs script.
func cdt874C3HostCLI(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "grok")
	body := "#!/bin/sh\nexec sh -c \"$CDT874C3_SCRIPT\"\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CDT874C3_SCRIPT", script)
	return path
}

// cdt874C3Seam wraps the cdt855 takeover seam and keeps the capture each verb
// was handed: the start's capture to poll the pre-takeover reading off, and
// the reattach's capture with its reading at AdoptSupervise entry.
type cdt874C3Seam struct {
	*cdt855TSeam
	c3mu       sync.Mutex
	supervised *hostadapter.Capture
	adoptedCap *hostadapter.Capture
	entryIdle  bool
	entryNamed bool
}

func (s *cdt874C3Seam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		s.c3mu.Lock()
		s.supervised = cap
		s.c3mu.Unlock()
	}
	return s.cdt855TSeam.Supervise(ctx, eng, req, sessionOut)
}

func (s *cdt874C3Seam) AdoptSupervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		idle, named := cap.Idle()
		s.c3mu.Lock()
		s.adoptedCap, s.entryIdle, s.entryNamed = cap, idle, named
		s.c3mu.Unlock()
	}
	return s.cdt855TSeam.AdoptSupervise(ctx, eng, req, sessionOut)
}

func (s *cdt874C3Seam) supervisedCap() *hostadapter.Capture {
	s.c3mu.Lock()
	defer s.c3mu.Unlock()
	return s.supervised
}

func (s *cdt874C3Seam) adoptedCapture() (*hostadapter.Capture, bool, bool) {
	s.c3mu.Lock()
	defer s.c3mu.Unlock()
	return s.adoptedCap, s.entryIdle, s.entryNamed
}

// cdt874C3Chief builds one chief over the cdt855 takeover transport, with the
// adapter's seam wrapped to keep the capture it hands each verb.
func cdt874C3Chief(t *testing.T, eng *journal.Engine, runID, hostCLI string,
	live *cdt855TLive) (*Chief, *cdt874C3Seam, context.CancelFunc) {
	t.Helper()
	c, base, cancel := cdt855TChief(t, eng, runID, hostCLI, live)
	seam := &cdt874C3Seam{cdt855TSeam: base}
	c.Adapter = &hostadapter.Adapter{Agent: seam}
	return c, seam, cancel
}

// cdt874C3AwaitIdle polls a capture for one named idle reading.
func cdt874C3AwaitIdle(t *testing.T, get func() *hostadapter.Capture, want bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	idle, named := false, false
	for {
		if cap := get(); cap != nil {
			idle, named = cap.Idle()
			if named && idle == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("capture idle = (%v,%v), want named idle=%v", idle, named, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// cdt874C3LastStintLabel is the newest stint_started row's label.
func cdt874C3LastStintLabel(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	label := ""
	for _, ev := range events {
		if ev.Kind != journal.KindStintStarted {
			continue
		}
		var p journal.StintPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			label = p.Label
		}
	}
	return label
}

// TestCdt874C3TakeoverCarriesTheShimIdleReadingIntoTheReattachedCapture proves
// SPEC-058 AC2's seeding half: a run whose fake Grok session ended its turn
// and emits no boundary frame afterwards is taken over on the shim reattach
// road; the fake shim report carries Idle=true, the AdoptRequest carries it,
// and the reattached capture reads (true,true) at AdoptSupervise entry and
// still reads true through several supervision ticks with no premise pending
// and no frame arriving. The road spends no spawn intent and writes no
// handshake or premise to the session; a later decoded tool frame clears the
// seeded reading (C1's clear rule unchanged).
func TestCdt874C3TakeoverCarriesTheShimIdleReadingIntoTheReattachedCapture(t *testing.T) {
	const runID = "grok-cdt-874-c3-takeover"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	premiseOut := filepath.Join(dir, "premise.txt")
	turnEndOut := filepath.Join(dir, "turn_end.marker")
	afterOut := filepath.Join(dir, "after_takeover.txt")
	clearIn := filepath.Join(dir, "clear.marker")
	clearedOut := filepath.Join(dir, "cleared.marker")
	t.Setenv("CDT874C3_PREMISE_OUT", premiseOut)
	t.Setenv("CDT874C3_TURNEND_OUT", turnEndOut)
	t.Setenv("CDT874C3_AFTER_OUT", afterOut)
	t.Setenv("CDT874C3_CLEAR_OUT", clearIn)
	t.Setenv("CDT874C3_CLEARED_OUT", clearedOut)

	hostCLI := cdt874C3HostCLI(t, cdt874C3Script())
	live := &cdt855TLive{}
	t.Cleanup(live.kill)
	ctx := context.Background()

	// Chiefd #1 runs the session until its premise turn ends idle.
	old, oldSeam, cancelOld := cdt874C3Chief(t, eng, runID, hostCLI, live)
	res, err := old.Route(ctx, RouteRequest{
		Kind: "defect", Title: "CDT-874-C3 takeover idle", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.RunID != runID {
		t.Fatalf("run id = %q, want %q", res.RunID, runID)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		if isRunning(t, eng, runID) && runReady(runID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	awaitJournaledSession(t, old, runID)
	deadline = time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(turnEndOut); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake session never ended its turn")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cdt874C3AwaitIdle(t, oldSeam.supervisedCap, true)

	beforeIntents := startIntents(t, eng, runID)
	runnerPID := live.runnerPID()

	// Chiefd #1's process ends; the host process, owned by the shim, keeps
	// running and its session streams no boundary frame.
	cancelOld()
	deadline = time.Now().Add(20 * time.Second)
	for {
		if live.attached() == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first chiefd never released the session stream")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if live.exited() {
		t.Fatal("the host process died with the chiefd that spawned it: " +
			"the shim owns it, so a takeover has a live runner to reattach to")
	}
	cdt855TMarkSupervisorGone(t, runID)

	// Chiefd #2: a fresh Chief, adapter, and node agent over the same journal.
	// Its fake shim probe reports the sticky idle reading as true.
	next, seam, cancelNext := cdt874C3Chief(t, eng, runID, hostCLI, live)
	defer cancelNext()
	tr := true
	next.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion, PID: runnerPID, Owner: eng.Path(), Idle: &tr}})
	next.Now = takeoverClock(cdt855TScanClock)

	restore := cdt855TOwnerGone(t)
	rep, err := next.TakeoverScan(ctx)
	restore()
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}

	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != runID {
		t.Fatalf("taken = %v, want the run with the live shim (%s)", got, joinReport(rep))
	}
	if reason := rep.Taken[0].Reason; !strings.Contains(reason, "reattached to the live shim") {
		t.Errorf("the report line names no reattach to the live runner: %q", reason)
	}
	if got := seam.adopted(); len(got) != 1 || got[0].Host != string(hostadapter.HostGrok) {
		t.Fatalf("adopted requests = %+v, want the one Grok reattach", got)
	}
	if got := startIntents(t, eng, runID); got != beforeIntents {
		t.Errorf("spawn intents = %d, want %d: the reattach spends no attempt",
			got, beforeIntents)
	}
	if got := cdt855TRoadRows(t, eng, runID, "adopted attempt"); got != 1 {
		t.Errorf("adopted-attempt road rows = %d, want 1", got)
	}
	if got := cdt874C3LastStintLabel(t, eng, runID); got != "adopted attempt 1" {
		t.Errorf("the adoption's stint label = %q, want %q", got, "adopted attempt 1")
	}

	// The shim report's idle reading rode the AdoptRequest into the capture
	// the adapter handed AdoptSupervise.
	cap, entryIdle, entryNamed := seam.adoptedCapture()
	if cap == nil {
		t.Fatal("the reattach handed AdoptSupervise no capture")
	}
	if !entryIdle || !entryNamed {
		t.Errorf("reattached capture idle at AdoptSupervise entry = (%v,%v), want (true,true): "+
			"the shim report's idle reading was not seeded (SPEC-058 AC2)", entryIdle, entryNamed)
	}

	// Tick 1 (several 100 ms poll ticks) with no premise pending and no frame
	// arriving: the seeded reading stands and no frame was fabricated.
	time.Sleep(500 * time.Millisecond)
	if idle, named := cap.Idle(); !idle || !named {
		t.Errorf("reattached capture idle after several ticks = (%v,%v), want (true,true): "+
			"the seed did not survive the first tick with no frames", idle, named)
	}
	if ts := cap.TurnEndTS(); ts != "" {
		t.Errorf("reattached capture turn-end stamp = %q, want \"\" (no frame decoded: "+
			"the reading is the seed)", ts)
	}
	if raw, err := os.ReadFile(afterOut); err == nil && strings.TrimSpace(string(raw)) != "" {
		t.Errorf("the reattach wrote to the session: %q (want no handshake and no premise "+
			"re-delivery)", raw)
	}

	// C1's clear rule stands: a decoded tool frame clears the seeded reading
	// (the seed is a reading, never a latch).
	if err := os.WriteFile(clearIn, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(clearedOut); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake session never streamed the tool frame")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cdt874C3AwaitIdle(t, func() *hostadapter.Capture { return cap }, false)
}
