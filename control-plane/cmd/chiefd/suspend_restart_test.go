package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// AC3 (SPEC-054 CDT-834): the park survives a restart of the unit. A run rides
// a real shim under a real chiefd; the operator suspends it over the API; the
// runner and its shim end at the step boundary; the test unit is restarted with
// SIGTERM; the restarted chiefd reads the run back as suspended, spawns nothing
// for it (D6), and the operator's resume after the restart loads the SAME
// session back — the resumed child reads the `session/load` frame that names it.
//
// The process mechanism is the package's own (the CDT660_CHIEFD_ARGS sentinel
// turns this test binary into chiefd) and the fixture is the shim-ride shape of
// TestShimRunRidesTheChiefdUnitRestart: a fixture host CLI whose basename is the
// matrix host `grok`, so the resume takes the ACP load route the capability
// matrix confirms, and every frame the client writes is logged by the child
// that read it.

const parkSessionID = "sess-park-1"

func TestSuspendedRunSurvivesRestartAndResumes(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	const runID = "PARK1"
	const adoptedLabel = "adopted attempt 1"

	t.Setenv(journal.EnvMROOT, dir)
	// The takeover's clock: the seeded lease expires two seconds after its last
	// heartbeat, so the first chiefd adopts inside the fixture's turn.
	t.Setenv("DEVTEAM_STALL_LIMIT", "2")

	launcher := &shim.Launcher{Bin: shimBinary(t)}
	if ok, why := launcher.Available(); !ok {
		t.Skipf("SPEC-054 AC3: this host scopes no shim process, so the run has no "+
			"runner to park: %s", why)
	}

	hostCLI := writeParkHost(t, dir)
	frames := filepath.Join(dir, "frames")

	// The run: a real shim in its own scope, its runner holding an open session.
	conn, err := launcher.Launch(shim.Spec{
		RunID:   runID,
		Command: hostCLI,
		Dir:     dir,
		Env: []string{
			"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		},
	})
	if err != nil {
		t.Fatalf("launch the run's shim: %v", err)
	}
	t.Cleanup(func() {
		_, _ = shim.NewClient(conn.Path()).Stop(2 * time.Second)
		shim.RemoveRunDir(runID)
	})
	rep, err := conn.Status()
	if err != nil {
		t.Fatalf("status of the launched shim: %v", err)
	}
	if !rep.Running {
		t.Fatalf("the launched shim reports an exited runner (code %d)", rep.Code)
	}
	runnerPID := rep.PID

	// The journal record of a run this node spawned before the chiefd under
	// test, and the session its runner captured (SPEC-044 CDT-661 AC1: the id
	// the resume loads is the journal's, never an in-memory capture).
	eng := openStreamJournal(t, db)
	seedRideRun(t, eng, runID, "node-agent-4242", hostCLI)
	seedParkStartOutcome(t, eng, runID, runnerPID)
	seedParkSession(t, eng, runID, parkSessionID)

	// The host CLI resolves by basename, so the resumed spawn finds the fixture
	// host on the chiefd's PATH (the launch argv the matrix names is `grok`).
	rideEnv := []string{
		"DEVTEAM_RUNNER=native",
		"DEVTEAM_CHIEF_SHIM=" + shimBinary(t),
		"DEVTEAM_STALL_LIMIT=2",
		"PATH=" + filepath.Dir(hostCLI) + ":" + os.Getenv("PATH"),
	}
	addr := freeLoopbackAddr(t)
	first := startChiefdWithEnv(t, dir, db, addr, "first", rideEnv...)
	waitForStint(t, eng, runID, adoptedLabel, 1, 30*time.Second)
	assertStartIntents(t, eng, runID, 1)
	t.Logf("chiefd #1 adopted run %s through its shim (runner pid %d)", runID, runnerPID)

	// The operator's park, over the API.
	status, body := apiPost(t, addr, "/v1/runs/"+runID+"/suspend", "")
	if status != http.StatusAccepted || !strings.Contains(body, `"suspended":true`) {
		t.Fatalf("POST /v1/runs/%s/suspend = %d %s, want 202 with the park", runID, status, body)
	}
	waitForRunState(t, eng, runID, string(journal.StatusSuspended), 30*time.Second)

	// The unload is real, and it is the boundary's: the row lands first and the
	// step boundary ends the runner with its shim. The supervision's poll
	// cadence is the clock here, so the test waits for it.
	waitForParkUnload(t, conn, runnerPID, 30*time.Second)
	if n := countKind(t, eng, runID, journal.KindRunSuspended); n != 1 {
		t.Errorf("the park wrote %d run_suspended rows, want exactly one", n)
	}
	assertStartIntents(t, eng, runID, 1)
	if n := countKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("the park wrote %d run_halted rows, want none (SPEC-054 D1)", n)
	}

	// The restart of the unit: SIGTERM, the quiet shutdown of SPEC-044 M8.
	stopChiefd(t, first, chiefdWait)

	// AC3 across the restart, from the journal alone.
	second := startChiefdWithEnv(t, dir, db, addr, "second", rideEnv...)
	t.Logf("the restarted chiefd (pid %d) serves the same journal at %s",
		second.cmd.Process.Pid, addr)
	if st := replayRideState(t, eng, runID); st != string(journal.StatusSuspended) {
		t.Fatalf("after the restart the run reads %s, want suspended (AC3)", st)
	}
	// D6: the startup takeover leaves the park alone. The scan runs at startup
	// and again on its cadence, so the window is watched, not sampled: the
	// parked run gains no spawn, no adoption, and no claim in it.
	deadline := time.Now().Add(12 * time.Second)
	for {
		assertStartIntents(t, eng, runID, 1)
		if n := countStintLabel(t, eng, runID, adoptedLabel); n != 1 {
			t.Fatalf("the restarted chiefd wrote %d adoption stints for the park, want the "+
				"one the first chiefd wrote (D6)", n)
		}
		if n := countKind(t, eng, runID, journal.KindRunClaimed); n != 1 {
			t.Fatalf("the park carries %d run_claimed rows, want the run's one original (AC2)", n)
		}
		if st := replayRideState(t, eng, runID); st != string(journal.StatusSuspended) {
			t.Fatalf("the restarted chiefd moved the park: %s (D6)", st)
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}

	// The resume after the restart, over the API of the restarted unit: the same
	// run, the same attempt, the same session.
	status, body = apiPost(t, addr, "/v1/runs/"+runID+"/resume", "")
	if status != http.StatusAccepted || !strings.Contains(body, `"resumed":true`) {
		t.Fatalf("POST /v1/runs/%s/resume = %d %s, want 202 with the resume", runID, status, body)
	}
	waitForRunState(t, eng, runID, string(journal.StatusRunning), 60*time.Second)

	// AC2/AC3: the resumed child is a fresh process that loaded the recorded
	// session — its frame log names the `session/load` request with that id.
	// The verb's 202 and the state row are the resume's admission; the spawn is
	// the agent's async leg that follows the slot grant. Every proof of the
	// resumed session waits for that leg inside a bound.
	waitForParkStartIntents(t, eng, runID, 2, 60*time.Second)

	// AC2/AC3: the resumed child is a fresh process that loaded the recorded
	// session — its own frame log names the `session/load` request with that id.
	frame := awaitParkLog(t, frames, runnerPID, `"method":"session/load"`, 60*time.Second)
	if !strings.Contains(frame, parkSessionID) {
		t.Errorf("the resumed child's frames name no %s: the resume loaded a different "+
			"session:\n%s", parkSessionID, frame)
	}
	// The AC8 continue prompt rides the load: the resumed parent is told to
	// continue, so the S41 idle shape cannot recur.
	awaitParkLog(t, frames, 0, `"method":"session/prompt"`, 60*time.Second)

	// The same attempt: the resume spends no retry budget and writes no claim
	// row (AC2, D3).
	if n := countKind(t, eng, runID, journal.KindRunClaimed); n != 1 {
		t.Errorf("the resume wrote %d run_claimed rows beyond the run's own, want none (AC2)", n-1)
	}
	if p := newestResumePayload(t, eng, runID); !p.NoBudget {
		t.Errorf("the resume row = %+v, want the no-budget marker (AC2, D3)", p)
	}
}

// waitForParkUnload blocks until the parked run's runner is gone with its shim:
// the park's row lands at the verb, the process ends at the step boundary the
// supervision polls (SPEC-054 AC1).
func waitForParkUnload(t *testing.T, conn *shim.Client, pid int, bound time.Duration) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		running := true
		if rep, err := conn.Status(); err == nil {
			running = rep.Running
		} else {
			running = false
		}
		if !running && !probeRidePID(pid) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the parked run's runner pid %d is still alive %s after the park "+
				"(shim running %v): the boundary never unloaded it", pid, bound, running)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// writeParkHost writes the fixture host CLI the park rides, under the basename
// of the matrix host `grok` — the host whose resume route the capability matrix
// confirms as an ACP `session/load`. It opens its session, answers nothing it is
// not asked, and logs every frame the client writes into a file of its own pid,
// so the proof names the process that read it. The paths are absolute in the
// script: a resumed child starts in a working directory of its own, so an
// environment the test sets for one process is no channel to the next.
func writeParkHost(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatalf("create %s: %v", bin, err)
	}
	path := filepath.Join(bin, "grok")
	script := fmt.Sprintf(`#!/bin/sh
# CDT-834 fixture host: the ACP session opens with its id on stdout, and every
# frame the client writes is logged in this process's own file.
printf '{"jsonrpc":"2.0","id":1,"result":{"_meta":{"sessionId":"%s"}}}\n'
// The loop's || [ -n "$line" ] keeps a final frame that arrives with no trailing
// newline — the client's last write is a frame, and the proof reads it.
while IFS= read -r line || [ -n "$line" ]; do
	printf '%%s\n' "$line" >> '%s'.$$
done
exit 0
`, parkSessionID, filepath.Join(dir, "frames"))
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write the fixture host: %v", err)
	}
	if _, err := exec.LookPath(path); err != nil {
		t.Fatalf("the fixture host is not executable: %v", err)
	}
	return path
}

// seedParkStartOutcome closes the seeded run's open spawn intent with the
// outcome row the real spawn wrote: the runner this test launched through the
// shim is the process that intent records. An open intent is the crash-recovery
// shape — the next supervision answers the intent it finds instead of writing a
// new one — and the park's resume is a new spawn, not a recovery.
func seedParkStartOutcome(t *testing.T, eng *journal.Engine, runID string, pid int) {
	t.Helper()
	ctx := context.Background()
	rows, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	var intent json.RawMessage
	for _, r := range rows {
		if r.Kind != journal.KindSideEffect || !r.IntentRow() {
			continue
		}
		if r.IdempotencyKey != fmt.Sprintf("agent:start:%s#1", runID) {
			continue
		}
		var eff journal.Effect
		if err := json.Unmarshal(r.Payload, &eff); err != nil {
			t.Fatalf("decode the seeded spawn intent: %v", err)
		}
		seq, intent = r.Seq, eff.Intent
	}
	if seq == 0 {
		t.Fatal("the seeded run carries no spawn intent to close")
	}
	out, err := json.Marshal(map[string]any{"attempt": 1, "pid": pid})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: agent.EffectStart, Intent: intent, Outcome: out, IntentSeq: seq})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := eng.AppendChecked(ctx, ev); err != nil {
		t.Fatalf("close the seeded spawn intent: %v", err)
	}
}

// seedParkSession writes the agent.session row pair the resume reads its session
// id from (SPEC-044 CDT-661 AC1): a closed pair keyed for the run's first
// attempt, the shape journalSessionID writes.
func seedParkSession(t *testing.T, eng *journal.Engine, runID, id string) {
	t.Helper()
	ctx := context.Background()
	raw, err := json.Marshal(map[string]any{"session_id": id, "attempt": 1})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: agent.EffectSession, Intent: raw})
	if err != nil {
		t.Fatal(err)
	}
	ev.IdempotencyKey = fmt.Sprintf("agent:session:%s#1", runID)
	seq, _, err := eng.AppendChecked(ctx, ev)
	if err != nil {
		t.Fatalf("append the session intent: %v", err)
	}
	out, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: agent.EffectSession, Intent: raw, Outcome: raw, IntentSeq: seq})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := eng.AppendChecked(ctx, out); err != nil {
		t.Fatalf("append the session outcome: %v", err)
	}
}

// apiPost posts a body to the chiefd under test and answers the status and the
// body text.
func apiPost(t *testing.T, addr, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read the answer of POST %s: %v", path, err)
	}
	return res.StatusCode, string(raw)
}

// replayRideState is the replayed state name of one run, empty when the replay
// fails.
func replayRideState(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		return ""
	}
	return st.Name()
}

// awaitParkLog blocks until a frame log written by a fixture-host child carries
// want, and answers that log's text. excludePID drops one child's log (the
// park's own runner); zero drops none. The spawn the resume makes is the agent's
// async leg, so the proof is a bounded wait and not a sample.
func awaitParkLog(t *testing.T, prefix string, excludePID int, want string,
	bound time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		matches, err := filepath.Glob(prefix + ".*")
		if err != nil {
			t.Fatal(err)
		}
		var newest string
		var newestInfo os.FileInfo
		for _, m := range matches {
			if excludePID > 0 && strings.HasSuffix(m, fmt.Sprintf(".%d", excludePID)) {
				continue
			}
			info, err := os.Stat(m)
			if err != nil {
				continue
			}
			raw, err := os.ReadFile(m)
			if err != nil || !strings.Contains(string(raw), want) {
				continue
			}
			if newestInfo == nil || info.ModTime().After(newestInfo.ModTime()) {
				newest, newestInfo = m, info
			}
		}
		if newest != "" {
			raw, err := os.ReadFile(newest)
			if err != nil {
				t.Fatalf("read %s: %v", newest, err)
			}
			return string(raw)
		}
		if time.Now().After(deadline) {
			names, _ := filepath.Glob(prefix + ".*")
			t.Fatalf("no frame log of a fixture-host child carries %s within %s; logs: %v",
				want, bound, names)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// waitForParkStartIntents blocks until the run carries want agent.start intents:
// the resume's spawn is written by the agent's leg, after the verb answers.
func waitForParkStartIntents(t *testing.T, eng *journal.Engine, runID string,
	want int, bound time.Duration) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		if n := countParkStartIntents(t, eng, runID); n >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run carries %d %s intents, want %d within %s — the resume "+
				"never spawned", countParkStartIntents(t, eng, runID), agent.EffectStart,
				want, bound)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// countParkStartIntents counts a run's agent.start intent rows.
func countParkStartIntents(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Kind == journal.KindSideEffect && r.IntentRow() &&
			strings.Contains(string(r.Payload), `"`+agent.EffectStart+`"`) {
			n++
		}
	}
	return n
}

// newestResumePayload is the payload of the run's newest run_resumed row.
func newestResumePayload(t *testing.T, eng *journal.Engine, runID string) journal.ResumePayload {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out journal.ResumePayload
	found := false
	for _, r := range rows {
		if r.Kind != journal.KindRunResumed {
			continue
		}
		var p journal.ResumePayload
		if err := json.Unmarshal(r.Payload, &p); err != nil {
			t.Fatalf("decode the resume row: %v", err)
		}
		out, found = p, true
	}
	if !found {
		t.Fatal("the run carries no run_resumed row")
	}
	return out
}

// probeRidePID reports whether a pid is alive: signal 0 asks the kernel and
// answers nothing.
func probeRidePID(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}
