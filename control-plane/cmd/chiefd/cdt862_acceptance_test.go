package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/chief"
	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	runmachine "github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

const cdt862AcceptanceBound = 90 * time.Second

type cdt862Recovery struct {
	Ladder  string `json:"ladder"`
	Step    string `json:"step"`
	Episode string `json:"episode"`
	Outcome string `json:"outcome"`
	Detail  string `json:"detail"`
	Target  string `json:"-"`
}

type cdt862APIRun struct {
	RunID         string           `json:"run_id"`
	State         string           `json:"state"`
	Slot          string           `json:"slot"`
	NeedsOperator bool             `json:"needs_operator"`
	WaitingModel  bool             `json:"waiting_model"`
	Recovery      []cdt862Recovery `json:"recovery"`
}

type cdt862APICheck struct {
	RunID            string           `json:"run_id"`
	State            string           `json:"state"`
	IdleTurn         bool             `json:"idle_turn"`
	WaitingModel     bool             `json:"waiting_model"`
	NeedsOperator    bool             `json:"needs_operator"`
	OperatorQuestion string           `json:"operator_question"`
	Recovery         []cdt862Recovery `json:"recovery"`
}

type cdt862APISlot struct {
	RunID string `json:"run_id"`
	State string `json:"state"`
	Host  string `json:"host"`
}

func cdt862Write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func cdt862DeadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	return pid
}

func cdt862DeadOwner(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("node-agent-%d", cdt862DeadPID(t))
}

func cdt862SeedRun(t *testing.T, eng *journal.Engine, runID, ticket, owner, model,
	command, sessionID string, pendingStart bool) int64 {
	t.Helper()
	token := claimStartWithModel(t, eng, runID, ticket, owner, model)
	if command != "" {
		appendEffect(t, eng, runID, agent.EffectStart, map[string]any{
			"command": command, "args": []string{}, "attempt": 1,
		}, fmt.Sprintf("agent:start:%s#1", runID), !pendingStart)
	}
	if sessionID != "" {
		appendEffect(t, eng, runID, agent.EffectSession, map[string]any{
			"session_id": sessionID, "attempt": 1,
		}, fmt.Sprintf("agent:session:%s#1", runID), true)
	}
	return token
}

func cdt862Grant(t *testing.T, eng *journal.Engine, runID, owner string, token int64,
	host, model string) bool {
	t.Helper()
	granted, err := queue.New(eng).Grant(context.Background(), owner, token, queue.Request{
		RunID: runID, Runner: runID, Model: model, Host: host,
	})
	if err != nil {
		t.Fatalf("grant %s: %v", runID, err)
	}
	return granted
}

func cdt862WritePID(t *testing.T, root, runID string, runnerPID, supervisorPID int) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"runner_pid": runnerPID, "supervisor_pid": supervisorPID, "started_unix": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	cdt862Write(t, filepath.Join(root, ".claude", "runs", "agent", runID+".pid"), string(raw), 0o644)
}

func cdt862Events(eng *journal.Engine, runID string) []journal.Event {
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		return nil
	}
	return rows
}

func cdt862RecoverySteps(eng *journal.Engine, runID, ladder, step string) []cdt862Recovery {
	var out []cdt862Recovery
	for _, ev := range cdt862Events(eng, runID) {
		if ev.Kind != journal.KindRepair {
			continue
		}
		var repair journal.RepairPayload
		if json.Unmarshal(ev.Payload, &repair) != nil {
			continue
		}
		var rec cdt862Recovery
		if json.Unmarshal([]byte(repair.Observation), &rec) != nil ||
			rec.Ladder != ladder || (step != "" && rec.Step != step) {
			continue
		}
		rec.Target = repair.Target
		out = append(out, rec)
	}
	return out
}

func cdt862IdleFindings(eng *journal.Engine, runID string) int {
	n := 0
	for _, ev := range cdt862Events(eng, runID) {
		if ev.Kind != journal.KindRepair {
			continue
		}
		var repair journal.RepairPayload
		if json.Unmarshal(ev.Payload, &repair) == nil && repair.Target == "idle_turn" {
			n++
		}
	}
	return n
}

func cdt862HTTP(t *testing.T, addr, path string) []byte {
	t.Helper()
	client := &http.Client{Timeout: testutil.LoadBound(5 * time.Second)}
	res, err := client.Get("http://" + addr + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, res.StatusCode, raw)
	}
	return raw
}

func cdt862APIRunRow(t *testing.T, addr, runID string) cdt862APIRun {
	t.Helper()
	var doc struct {
		Runs []cdt862APIRun `json:"runs"`
	}
	if err := json.Unmarshal(cdt862HTTP(t, addr, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	for _, row := range doc.Runs {
		if row.RunID == runID {
			return row
		}
	}
	t.Fatalf("GET /v1/runs has no row for %s: %s", runID, cdt862HTTP(t, addr, "/v1/runs"))
	return cdt862APIRun{}
}

func cdt862APICheckRow(t *testing.T, addr, runID string) cdt862APICheck {
	t.Helper()
	var doc struct {
		Checks []cdt862APICheck `json:"checks"`
	}
	if err := json.Unmarshal(cdt862HTTP(t, addr, "/v1/checks"), &doc); err != nil {
		t.Fatal(err)
	}
	for _, row := range doc.Checks {
		if row.RunID == runID {
			return row
		}
	}
	t.Fatalf("GET /v1/checks has no row for %s", runID)
	return cdt862APICheck{}
}

func cdt862APISlots(t *testing.T, addr string) []cdt862APISlot {
	t.Helper()
	var doc struct {
		Slots []cdt862APISlot `json:"slots"`
	}
	if err := json.Unmarshal(cdt862HTTP(t, addr, "/v1/queue"), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Slots
}

func cdt862SlotState(eng *journal.Engine, runID string) string {
	slots, err := queue.New(eng).Slots(context.Background())
	if err != nil {
		return "error"
	}
	for _, slot := range slots {
		if slot.RunID == runID {
			return slot.State
		}
	}
	return ""
}

func cdt862Last(t *testing.T, eng *journal.Engine, addr, runID string) string {
	st := state(t, eng, runID)
	state, halt := "missing", "none"
	if st != nil {
		state = st.Name()
		if st.Halt != nil {
			halt = st.Halt.Reason
		}
	}
	api := ""
	if addr != "" {
		client := &http.Client{Timeout: testutil.LoadBound(5 * time.Second)}
		if res, err := client.Get("http://" + addr + "/v1/runs"); err == nil {
			raw, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			api = string(raw)
		}
	}
	return fmt.Sprintf("run=%s state=%s halt=%s slot=%s recovery=%+v api=%s",
		runID, state, halt, cdt862SlotState(eng, runID),
		cdt862RecoverySteps(eng, runID, "", ""), api)
}

func cdt862Wait(t *testing.T, what string, cond func() bool, last func() string) {
	t.Helper()
	testutil.WaitsForWithin(t, what, testutil.LoadBound(cdt862AcceptanceBound), cond, last)
}

func cdt862WaitState(t *testing.T, eng *journal.Engine, addr, runID, want string) {
	t.Helper()
	cdt862Wait(t, "run "+runID+" reaches "+want, func() bool {
		st := state(t, eng, runID)
		return st != nil && st.Name() == want
	}, func() string { return cdt862Last(t, eng, addr, runID) })
}

func cdt862KillChiefd(t *testing.T, p *chiefdProc, what string) {
	t.Helper()
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	cdt862Wait(t, what, func() bool {
		select {
		case <-p.done:
			return true
		default:
			return false
		}
	}, func() string { return "chiefd process has not exited" })
}

func cdt862StopChiefd(t *testing.T, p *chiefdProc, what string) {
	t.Helper()
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
	}
	cdt862Wait(t, what, func() bool {
		select {
		case <-p.done:
			return true
		default:
			return false
		}
	}, func() string { return "chiefd process has not exited after SIGTERM" })
}

func cdt862ProcessGone(pid int) bool {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return true
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return true
	}
	return fields[2] == "Z" || fields[2] == "X"
}

func cdt862KillPID(t *testing.T, pid int, what string) {
	t.Helper()
	if pid <= 0 {
		t.Fatalf("%s: invalid pid %d", what, pid)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	cdt862Wait(t, what, func() bool { return cdt862ProcessGone(pid) }, func() string {
		return fmt.Sprintf("pid %d still has /proc/%d/stat: %s", pid, pid, read(t, fmt.Sprintf("/proc/%d/stat", pid)))
	})
}

func cdt862WriteSession(t *testing.T, home, cwd, sessionID string, turnEnd time.Time, banner bool) string {
	t.Helper()
	dir := filepath.Join(home, ".grok", "sessions", sessiontree.URLPathEscape(cwd), sessionID)
	stamp := journal.FormatTS(turnEnd)
	events := fmt.Sprintf(`{"ts":%q,"type":"turn_started"}
{"ts":%q,"type":"tool_started"}
{"ts":%q,"type":"tool_completed","outcome":"ok"}
{"ts":%q,"type":"turn_ended","outcome":"completed"}
`, stamp, stamp, stamp, stamp)
	cdt862Write(t, filepath.Join(dir, "events.jsonl"), events, 0o644)
	content := "work in progress"
	if banner {
		content = "Orchestration complete for CDT-862\n"
	}
	record, err := json.Marshal(map[string]any{"type": "assistant", "content": content})
	if err != nil {
		t.Fatal(err)
	}
	cdt862Write(t, filepath.Join(dir, "chat_history.jsonl"), string(record)+"\n", 0o644)
	return dir
}

// cdt862StartLiveRunner keeps a fixture runner alive and turns each steer-control
// line into a new session turn without a supervisor or a polling sleep.
func cdt862StartLiveRunner(t *testing.T, dir, runID, sessionDir string) {
	t.Helper()
	// The fixture intentionally leaves the steer intent queued: no supervisor
	// exists to close it; delivery is asserted through the control file.
	steer := filepath.Join(dir, ".claude", "runs", "agent", runID+".steer")
	cdt862Write(t, steer, "", 0o644)
	host := writeFixtureHost(t, dir, "grok", fmt.Sprintf(`#!/bin/sh
exec tail -f '%s'
`, steer))
	record, err := json.Marshal(map[string]any{
		"type": "assistant", "content": "continued after nudge\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(host)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	appendLine := func(path, line string) error {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		if _, err := f.WriteString(line); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			if err := appendLine(filepath.Join(dir, "steer.log"), line+"\n"); err != nil {
				t.Errorf("record live runner steer: %v", err)
				continue
			}
			now := journal.FormatTS(time.Now())
			event := fmt.Sprintf("{\"ts\":%q,\"type\":\"turn_started\"}\n", now)
			if err := appendLine(filepath.Join(sessionDir, "events.jsonl"), event); err != nil {
				t.Errorf("record live runner turn: %v", err)
				continue
			}
			if err := appendLine(filepath.Join(sessionDir, "chat_history.jsonl"), string(record)+"\n"); err != nil {
				t.Errorf("record live runner progress: %v", err)
			}
		}
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
	})
	cdt862WritePID(t, dir, runID, cmd.Process.Pid, os.Getpid())
}

func cdt862WriteSimpleHost(t *testing.T, dir, name, fifo, log string) string {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$$" >> '%s' || exit 1
IFS= read -r _ < '%s' || exit 1
printf 'finished\n'
exit 0
`, log, fifo)
	return writeFixtureHost(t, dir, name, script)
}

func cdt862WriteImmediateHost(t *testing.T, dir, name, log string) string {
	t.Helper()
	return writeFixtureHost(t, dir, name, fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$$" >> '%s' || exit 1
exit 0
`, log))
}

func TestCdt862HardReboot(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(journal.EnvMROOT, dir)
	const runID = "CDT-862-REBOOT"
	if shimBinPath == "" {
		t.Fatalf("chief-shim fixture unavailable: %s", shimBinWhy)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "release.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	hostLog := filepath.Join(dir, "host.pids")
	cdt862WriteSimpleHost(t, dir, "claude", fifo, hostLog)
	shimLog := filepath.Join(dir, "shim.pids")
	gate := filepath.Join(dir, "shim-gate.fifo")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(bin, "chief-shim-fixture")
	cdt862Write(t, wrapper, fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$$" >> '%s' || exit 1
if [ "${CDT862_SHIM_GATE:-0}" = 1 ]; then
  IFS= read -r _ < '%s' || exit 1
fi
exec '%s' "$@"
`, shimLog, gate, shimBinPath), 0o755)
	testutil.SystemdRun(t, bin, "", testutil.SystemdRunQuiet)
	eng := openStreamJournal(t, db)
	owner := cdt862DeadOwner(t)
	cdt862SeedRun(t, eng, runID, runID, owner, "sonnet", "claude", "", true)
	appendEffect(t, eng, runID, agent.EffectPremise, map[string]any{
		"premise": "continue the fixture run", "attempt": 1,
	}, fmt.Sprintf("agent:premise:%s#1", runID), true)
	addr := freeLoopbackAddr(t)
	env := []string{
		"DEVTEAM_RUNNER=native",
		"DEVTEAM_CHIEF_SHIM=" + wrapper,
		"DEVTEAM_STALL_LIMIT=1",
		"PATH=" + bin + ":" + os.Getenv("PATH"),
		"HOME=" + home,
	}
	firstEnv := append(append([]string{}, env...), "CDT862_SHIM_GATE=1")
	first := startChiefdWithEnv(t, dir, db, addr, "reboot-first", firstEnv...)
	cdt862Wait(t, "the first temporary shim to block in its launch handshake", func() bool {
		return len(rideLogLines(t, shimLog)) >= 1
	}, func() string {
		return fmt.Sprintf("shim log=%q state=%s", read(t, shimLog), cdt862Last(t, eng, addr, runID))
	})
	shimPID, err := strconv.Atoi(rideLogLines(t, shimLog)[0])
	if err != nil {
		t.Fatal(err)
	}
	// Pre-host-spawn reboot: the first shim is still in its launch gate.
	cdt862KillChiefd(t, first, "SIGKILL the first temporary chiefd")
	cdt862KillPID(t, shimPID, "SIGKILL the first temporary shim")
	t.Cleanup(func() {
		for _, line := range rideLogLines(t, shimLog) {
			if pid, err := strconv.Atoi(line); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		for _, line := range rideLogLines(t, hostLog) {
			if pid, err := strconv.Atoi(line); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		shim.RemoveRunDir(runID)
	})
	secondEnv := append(append([]string{}, env...), "CDT862_SHIM_GATE=0")
	second := startChiefdWithEnv(t, dir, db, addr, "reboot-second", secondEnv...)
	defer func() { cdt862StopChiefd(t, second, "stop the reboot chiefd") }()
	cdt862Wait(t, "the recovered run to spawn its one host", func() bool {
		return len(rideLogLines(t, hostLog)) == 1 && countEffectIntents(t, eng, runID, agent.EffectStart) == 1 &&
			countKind(t, eng, runID, journal.KindRunCompleted) == 0
	}, func() string { return cdt862Last(t, eng, addr, runID) })
	writeDone := make(chan error, 1)
	go func() {
		f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
		if err == nil {
			_, err = f.WriteString("continue\n")
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
		}
		writeDone <- err
	}()
	writerDone := false
	var writeErr error
	cdt862WaitState(t, eng, addr, runID, string(journal.StatusCompleted))
	select {
	case writeErr = <-writeDone:
		writerDone = true
	case <-time.After(testutil.LoadBound(cdt862AcceptanceBound)):
		t.Fatal("the fixture host was never released")
	}
	if !writerDone || writeErr != nil {
		t.Fatalf("release the fixture host: %v", writeErr)
	}
	if got := countEffectIntents(t, eng, runID, agent.EffectStart); got != 1 {
		t.Errorf("agent.start intents = %d, want one pending intent performed once", got)
	}
	if got := countKind(t, eng, runID, journal.KindRunCompleted); got != 1 {
		t.Errorf("run_completed rows = %d, want one", got)
	}
	if got := countKind(t, eng, runID, journal.KindRunClaimed); got != 1 {
		t.Errorf("run_claimed rows = %d, want the original claim only", got)
	}
	if got := len(rideLogLines(t, hostLog)); got != 1 {
		t.Errorf("host launches = %d, want one; the killed shim had not spawned a host", got)
	}
	if got := countStintLabel(t, eng, runID, "attempt 1"); got != 1 {
		t.Errorf("attempt-1 stints = %d, want the recovered attempt", got)
	}
	if got := countStintLabel(t, eng, runID, "attempt 2"); got != 0 {
		t.Errorf("attempt-2 stints = %d, want the same attempt after reboot", got)
	}
	row := cdt862APIRunRow(t, addr, runID)
	if row.State != string(journal.StatusCompleted) || row.Slot != queue.SlotReleased {
		t.Errorf("API run = %+v, want completed with a released slot", row)
	}
	for _, slot := range cdt862APISlots(t, addr) {
		if slot.RunID == runID && slot.State == queue.SlotHeld {
			t.Errorf("API queue still holds %s: %+v", runID, slot)
		}
	}
	check := cdt862APICheckRow(t, addr, runID)
	if check.State != string(journal.StatusCompleted) {
		t.Errorf("API check = %+v, want completed", check)
	}
	if row.NeedsOperator || check.NeedsOperator || check.OperatorQuestion != "" {
		t.Errorf("API operator readings = run %+v check %+v, want no question", row, check)
	}
}

func TestCdt862IdleTurn(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(journal.EnvMROOT, dir)
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	const runID = "CDT-862-IDLE"
	const sessionID = "sess-cdt862-idle"
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	turnEnd := time.Now().Add(-chief.DefaultIdleTurnBound - time.Minute)
	sessionDir := cdt862WriteSession(t, home, cwd, sessionID, turnEnd, false)
	eng := openStreamJournal(t, db)
	owner := fmt.Sprintf("node-agent-%d", os.Getpid())
	token := cdt862SeedRun(t, eng, runID, runID, owner, "sonnet", "grok", sessionID, false)
	if !cdt862Grant(t, eng, runID, owner, token, "grok", "sonnet") {
		t.Fatal("the idle run did not receive its held slot")
	}
	cdt862StartLiveRunner(t, dir, runID, sessionDir)
	addr := freeLoopbackAddr(t)
	env := []string{
		"DEVTEAM_RUNNER=native",
		"DEVTEAM_CHIEF_SHIM=off",
		"DEVTEAM_STALL_LIMIT=270",
		"PATH=" + filepath.Join(dir, "bin") + ":" + os.Getenv("PATH"),
		"HOME=" + home,
	}
	proc := startChiefdWithEnv(t, dir, db, addr, "idle", env...)
	defer func() { cdt862StopChiefd(t, proc, "stop the idle chiefd") }()
	cdt862Wait(t, "the exact idle nudge and its host delivery", func() bool {
		steps := cdt862RecoverySteps(eng, runID, "idle_turn", "nudge")
		return len(steps) == 1 && steps[0].Outcome == "queued" &&
			steps[0].Detail == chief.IdleTurnNudgeMessage &&
			strings.Contains(read(t, filepath.Join(dir, "steer.log")), chief.IdleTurnNudgeMessage)
	}, func() string { return cdt862Last(t, eng, addr, runID) })
	if got := cdt862IdleFindings(eng, runID); got != 1 {
		t.Errorf("idle_turn findings = %d, want one", got)
	}
	if got := cdt862RecoverySteps(eng, runID, "idle_turn", "question"); len(got) != 0 {
		t.Errorf("idle question rows = %+v, want none", got)
	}
	if got := countKind(t, eng, runID, journal.KindRunHalted); got != 0 {
		t.Errorf("run_halted rows = %d, want none", got)
	}
	st := state(t, eng, runID)
	if st == nil || st.Name() != string(journal.StatusRunning) {
		t.Fatalf("run state = %+v, want running after the nudge", st)
	}
	cdt862Wait(t, "the live host session to record the new turn", func() bool {
		return strings.Count(read(t, filepath.Join(sessionDir, "events.jsonl")), `"type":"turn_started"`) >= 2 &&
			strings.Contains(read(t, filepath.Join(sessionDir, "chat_history.jsonl")), "continued after nudge") &&
			strings.Contains(read(t, filepath.Join(dir, "steer.log")), chief.IdleTurnNudgeMessage)
	}, func() string { return cdt862Last(t, eng, addr, runID) })
	cdt862Wait(t, "the idle finding to clear after the new turn", func() bool {
		return !cdt862APICheckRow(t, addr, runID).IdleTurn
	}, func() string { return cdt862Last(t, eng, addr, runID) })
	row := cdt862APIRunRow(t, addr, runID)
	if row.State != string(journal.StatusRunning) || row.NeedsOperator {
		t.Errorf("API run = %+v, want running without an operator question", row)
	}
	check := cdt862APICheckRow(t, addr, runID)
	if check.IdleTurn || check.NeedsOperator || check.OperatorQuestion != "" {
		t.Errorf("API check after the new turn = %+v, want no idle or operator question", check)
	}
	for _, slot := range cdt862APISlots(t, addr) {
		if slot.RunID == runID && slot.State == queue.SlotWaiting {
			t.Errorf("API queue leaves %s waiting: %+v", runID, slot)
		}
	}
	if got := countTakeoverClaims(t, eng, runID); got != 0 {
		t.Errorf("takeover claims = %d, want the existing live runner to stay in place", got)
	}
	assertStartIntents(t, eng, runID, 1)
	if got := countKind(t, eng, runID, journal.KindStintStarted); got != 0 {
		t.Errorf("stint_started rows = %d, want no takeover spawn", got)
	}
	for _, ev := range cdt862Events(eng, runID) {
		if ev.Kind != journal.KindRepair {
			continue
		}
		var repair journal.RepairPayload
		if json.Unmarshal(ev.Payload, &repair) == nil && repair.Action == "replay_anomaly" {
			t.Errorf("replay anomaly = %+v, want none", repair)
		}
	}
}

func TestCdt862GhostSlot(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(journal.EnvMROOT, dir)
	const runID = "CDT-862-GHOST"
	eng := openStreamJournal(t, db)
	owner := cdt862DeadOwner(t)
	token := cdt862SeedRun(t, eng, runID, runID, owner, "sonnet", "grok", "", false)
	if !cdt862Grant(t, eng, runID, owner, token, "grok", "sonnet") {
		t.Fatal("the ghost run did not receive its held slot")
	}
	cdt862WritePID(t, dir, runID, cdt862DeadPID(t), os.Getpid())
	addr := freeLoopbackAddr(t)
	proc := startChiefdWithEnv(t, dir, db, addr, "ghost",
		"DEVTEAM_RUNNER=native", "DEVTEAM_CHIEF_SHIM=off", "DEVTEAM_STALL_LIMIT=270", "HOME="+home)
	defer func() { cdt862StopChiefd(t, proc, "stop the ghost chiefd") }()
	cdt862Wait(t, "one lease_lost question after the refused retry", func() bool {
		questions := cdt862RecoverySteps(eng, runID, "lease_lost", "question")
		retries := cdt862RecoverySteps(eng, runID, "lease_lost", "retry")
		return len(questions) == 1 && len(retries) == 1 && retries[0].Outcome == "refused"
	}, func() string { return cdt862Last(t, eng, addr, runID) })
	st := state(t, eng, runID)
	if st == nil || st.Name() != "halted:lease_lost" || st.Halt == nil {
		t.Fatalf("ghost run state = %+v, want halted:lease_lost", st)
	}
	if got := cdt862SlotState(eng, runID); got != queue.SlotReleased {
		t.Errorf("ghost slot = %s, want released", got)
	}
	if got := len(cdt862RecoverySteps(eng, runID, "lease_lost", "question")); got != 1 {
		t.Errorf("operator questions = %d, want exactly one", got)
	}
	row := cdt862APIRunRow(t, addr, runID)
	if !row.NeedsOperator || row.State != "halted:lease_lost" {
		t.Errorf("API run = %+v, want one needs_operator lease_lost halt", row)
	}
	check := cdt862APICheckRow(t, addr, runID)
	if check.OperatorQuestion == "" {
		t.Errorf("API check = %+v, want the operator question", check)
	}
	for _, slot := range cdt862APISlots(t, addr) {
		if slot.RunID == runID && slot.State == queue.SlotHeld {
			t.Errorf("API queue still holds the dead run: %+v", slot)
		}
	}
}

func TestCdt862HaltedSlot(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(journal.EnvMROOT, dir)
	const holder = "CDT-862-HOLDER"
	const waiter = "CDT-862-WAITER"
	eng := openStreamJournal(t, db)
	holderOwner := cdt862DeadOwner(t)
	holderToken := cdt862SeedRun(t, eng, holder, holder, holderOwner, "sonnet", "claude", "", false)
	if !cdt862Grant(t, eng, holder, holderOwner, holderToken, "claude-code", "sonnet") {
		t.Fatal("the halted holder did not receive its held slot")
	}
	m := runmachine.New(eng, holder)
	if err := m.Halt(context.Background(), holderOwner, holderToken, runmachine.ReasonOperatorHalt, "fixture halt"); err != nil {
		t.Fatal(err)
	}
	waiterOwner := cdt862DeadOwner(t)
	waiterToken := cdt862SeedRun(t, eng, waiter, waiter, waiterOwner, "sonnet", "claude", "", true)
	if cdt862Grant(t, eng, waiter, waiterOwner, waiterToken, "claude-code", "sonnet") {
		t.Fatal("the waiter received a slot behind the cap")
	}
	if got := cdt862SlotState(eng, waiter); got != queue.SlotWaiting {
		t.Fatalf("waiter slot = %s, want waiting", got)
	}
	cdt862WriteImmediateHost(t, dir, "claude", filepath.Join(dir, "host.pids"))
	addr := freeLoopbackAddr(t)
	proc := startChiefdWithEnv(t, dir, db, addr, "halted-slot",
		"DEVTEAM_RUNNER=native", "DEVTEAM_CHIEF_SHIM=off", "DEVTEAM_STALL_LIMIT=1",
		"PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"), "HOME="+home)
	defer func() { cdt862StopChiefd(t, proc, "stop the halted-slot chiefd") }()
	cdt862WaitState(t, eng, addr, waiter, string(journal.StatusCompleted))
	if got := countEffectIntents(t, eng, waiter, queue.EffectGrant); got != 1 {
		t.Errorf("waiter slot.grant intents = %d, want one admission", got)
	}
	if got := len(rideLogLines(t, filepath.Join(dir, "host.pids"))); got != 1 {
		t.Errorf("waiter host launches = %d, want one continued run", got)
	}
	if got := cdt862SlotState(eng, holder); got != queue.SlotReleased {
		t.Errorf("halted holder slot = %s, want released", got)
	}
	if got := cdt862SlotState(eng, waiter); got != queue.SlotReleased {
		t.Errorf("waiter slot = %s, want released after completion", got)
	}
	rows := cdt862Events(eng, holder)
	cause := ""
	for _, ev := range rows {
		if ev.Kind != journal.KindSideEffect || !ev.IntentRow() {
			continue
		}
		var effect journal.Effect
		if json.Unmarshal(ev.Payload, &effect) != nil || effect.Effect != queue.EffectRelease {
			continue
		}
		var intent struct {
			Cause string `json:"cause"`
		}
		if json.Unmarshal(effect.Intent, &intent) == nil {
			cause = intent.Cause
		}
	}
	if cause != "halted:operator_halt" {
		t.Errorf("slot release cause = %q, want halted:operator_halt", cause)
	}
	holderRow := cdt862APIRunRow(t, addr, holder)
	if holderRow.State != "halted:operator_halt" || holderRow.Slot != queue.SlotReleased {
		t.Errorf("API holder = %+v, want the fixture halt with a released slot", holderRow)
	}
	waiterRow := cdt862APIRunRow(t, addr, waiter)
	if waiterRow.State != string(journal.StatusCompleted) || waiterRow.Slot != queue.SlotReleased {
		t.Errorf("API waiter = %+v, want completed with a released slot", waiterRow)
	}
	check := cdt862APICheckRow(t, addr, waiter)
	if check.State != string(journal.StatusCompleted) {
		t.Errorf("API waiter check = %+v, want completed", check)
	}
	for _, slot := range cdt862APISlots(t, addr) {
		if (slot.RunID == holder || slot.RunID == waiter) &&
			(slot.State == queue.SlotHeld || slot.State == queue.SlotWaiting) {
			t.Errorf("API queue still occupies a slot: %+v", slot)
		}
	}
}

func TestCdt862ModelOutage(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(journal.EnvMROOT, dir)
	const runID = "CDT-862-OUTAGE"
	const model = "local-llama/test-slug"
	var mu sync.Mutex
	up := false
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		answer := up
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/models":
			if !answer {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":{"message":"locked"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"test-slug"}]}`))
		case "/health":
			if answer {
				_, _ = w.Write([]byte(`{"status":"ok","loaded":"test-slug","locked":null}`))
			} else {
				_, _ = w.Write([]byte(`{"status":"ok","locked":"pinned"}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cdt862Write(t, filepath.Join(home, ".grok", "config.toml"), fmt.Sprintf("[model.%q]\nmodel = %q\nbase_url = %q\n", model, model, server.URL+"/v1"), 0o644)
	eng := openStreamJournal(t, db)
	owner := fmt.Sprintf("node-agent-%d", os.Getpid())
	cdt862SeedRun(t, eng, runID, runID, owner, model, "", "", false)
	addr := freeLoopbackAddr(t)
	env := []string{"DEVTEAM_RUNNER=native", "DEVTEAM_CHIEF_SHIM=off", "DEVTEAM_STALL_LIMIT=270", "HOME=" + home}
	first := startChiefdWithEnv(t, dir, db, addr, "outage-first", env...)
	cdt862Wait(t, "waiting_model from the refused fake model server", func() bool {
		return len(cdt862RecoverySteps(eng, runID, "model_outage", "waiting_model")) == 1
	}, func() string { return cdt862Last(t, eng, addr, runID) })
	st := state(t, eng, runID)
	if st == nil || st.Name() != string(journal.StatusRunning) || st.Halt != nil {
		t.Fatalf("outage run = %+v, want running with no halt", st)
	}
	if got := countKind(t, eng, runID, journal.KindRunHalted); got != 0 {
		t.Errorf("outage spent a halt budget with %d halt rows", got)
	}
	row := cdt862APIRunRow(t, addr, runID)
	if !row.WaitingModel || row.NeedsOperator {
		t.Errorf("API run = %+v, want waiting_model without a question", row)
	}
	check := cdt862APICheckRow(t, addr, runID)
	if !check.WaitingModel {
		t.Errorf("API check = %+v, want waiting_model", check)
	}
	cdt862StopChiefd(t, first, "stop the outage chiefd before the probe-cache restart")
	mu.Lock()
	up = true
	mu.Unlock()
	second := startChiefdWithEnv(t, dir, db, addr, "outage-second", env...)
	defer func() { cdt862StopChiefd(t, second, "stop the recovered outage chiefd") }()
	cdt862Wait(t, "resumed after the fake model server answers", func() bool {
		steps := cdt862RecoverySteps(eng, runID, "model_outage", "resumed")
		return len(steps) == 1 && steps[0].Outcome == "answered"
	}, func() string { return cdt862Last(t, eng, addr, runID) })
	row = cdt862APIRunRow(t, addr, runID)
	if row.WaitingModel || row.NeedsOperator || row.State != string(journal.StatusRunning) {
		t.Errorf("API run after answer = %+v, want running with waiting cleared", row)
	}
	check = cdt862APICheckRow(t, addr, runID)
	if check.WaitingModel {
		t.Errorf("API check still waits after the answer: %+v", check)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, request := range requests {
		if !strings.HasPrefix(request, "GET ") {
			t.Errorf("model probe made a non-GET request: %s", request)
		}
	}
}

func TestCdt862FinishedRun(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(journal.EnvMROOT, dir)
	const runID = "CDT-862-FINISHED"
	const sessionID = "sess-cdt862-finished"
	addr := freeLoopbackAddr(t)
	env := []string{"DEVTEAM_RUNNER=native", "DEVTEAM_CHIEF_SHIM=off", "DEVTEAM_STALL_LIMIT=270", "HOME=" + home}
	proc := startChiefdWithEnv(t, dir, db, addr, "finished", env...)
	defer func() { cdt862StopChiefd(t, proc, "stop the finished chiefd") }()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	turnEnd := time.Now().Add(-chief.DefaultIdleTurnBound - time.Minute)
	cdt862WriteSession(t, home, cwd, sessionID, turnEnd, true)
	eng := openStreamJournal(t, db)
	owner := fmt.Sprintf("node-agent-%d", proc.cmd.Process.Pid)
	token := cdt862SeedRun(t, eng, runID, "CDT-862", owner, "opus", "grok", sessionID, false)
	if !cdt862Grant(t, eng, runID, owner, token, "grok", "opus") {
		t.Fatal("the finished run did not receive its held slot")
	}
	cdt862WaitState(t, eng, addr, runID, string(journal.StatusCompleted))
	st := state(t, eng, runID)
	if st == nil || len(st.Result) == 0 || !strings.Contains(string(st.Result), `"signal":"banner"`) {
		t.Fatalf("finished result = %s, want the banner close", st.Result)
	}
	if got := cdt862SlotState(eng, runID); got != queue.SlotReleased {
		t.Errorf("finished slot = %s, want released", got)
	}
	if got := cdt862RecoverySteps(eng, runID, "idle_turn", ""); len(got) != 0 {
		t.Errorf("finished run received idle ladder steps: %+v", got)
	}
	if got := countEffectIntents(t, eng, runID, agent.EffectSteer); got != 0 {
		t.Errorf("finished run received %d nudges/steers", got)
	}
	if got := countKind(t, eng, runID, journal.KindRunHalted); got != 0 {
		t.Errorf("finished run has %d halt rows", got)
	}
	row := cdt862APIRunRow(t, addr, runID)
	if row.State != string(journal.StatusCompleted) || row.Slot != queue.SlotReleased || row.NeedsOperator {
		t.Errorf("API run = %+v, want completed, released, and no operator question", row)
	}
	check := cdt862APICheckRow(t, addr, runID)
	if check.State != string(journal.StatusCompleted) || check.IdleTurn ||
		check.NeedsOperator || check.OperatorQuestion != "" {
		t.Errorf("API check = %+v, want completed without idle_turn or a question", check)
	}
	for _, slot := range cdt862APISlots(t, addr) {
		if slot.RunID == runID && (slot.State == queue.SlotHeld || slot.State == queue.SlotWaiting) {
			t.Errorf("API queue still occupies the finished run: %+v", slot)
		}
	}
}
