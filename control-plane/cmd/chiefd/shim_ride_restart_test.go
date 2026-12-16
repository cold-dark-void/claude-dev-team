package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	runmachine "github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// AC6 fixture 1 (SPEC-044 CDT-829): the operator's own proof, assembled from
// the real parts. A fixture run is mid-turn under a shim in its own transient
// scope; a real chiefd takes it over; the unit is restarted with SIGTERM; the
// restarted chiefd reattaches; the SAME turn continues — the mid-turn marker
// before the restart, the run's own markers after it, one process the whole way.
//
// Everything here is a test unit and a fixture: this test binary is chiefd (the
// CDT660_CHIEFD_ARGS sentinel), the journal and the run store are temp roots,
// and the live dev-team-chiefd unit is never touched. The shim launch rides the
// production launcher and the real chief-shim binary; the systemd manager is
// the one part the fixture stands in for (fixtureSystemdRun), so the proof is
// hermetic on every host — a host that scopes no process runs it unchanged,
// and the AC1 cgroup independence itself is proven in control-plane/shim's
// real-scope suite.
func TestShimRunRidesTheChiefdUnitRestart(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	const runID = "RIDE1"
	const marks = 60
	const adoptedLabel = "adopted attempt 1"

	// The test process is the launcher and the seeding writer, so its MROOT is
	// the run store the child chiefd reads: one root for the socket, the
	// pidfile, and the lease.
	t.Setenv(journal.EnvMROOT, dir)
	// A two-second stall limit is the takeover's clock: the seeded lease, and
	// each chiefd's lease, expires two seconds after its last heartbeat, so the
	// restarted unit adopts inside the fixture's turn.
	t.Setenv("DEVTEAM_STALL_LIMIT", "2")

	launcher := &shim.Launcher{Bin: shimBinary(t), SystemdRun: fixtureSystemdRun(t)}

	hostCLI := writeRideHost(t, dir)
	logPath := filepath.Join(dir, "turn.log")

	// The run: a real shim in its own scope, its real runner mid-turn.
	conn, err := launcher.Launch(shim.Spec{
		RunID:   runID,
		Command: hostCLI,
		Dir:     dir,
		Env: []string{
			"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
			fmt.Sprintf("RIDE_LOG=%s", logPath),
			fmt.Sprintf("RIDE_MARKS=%d", marks),
			"RIDE_DELAY=0.3",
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
	// test: the claim, the start, and the spawn intent that names the host CLI
	// (SPEC-044 M1, AC1). Its lease is the one the takeover takes.
	eng := openStreamJournal(t, db)
	seedRideRun(t, eng, runID, "node-agent-4242", hostCLI)

	// Chiefd #1 reattaches to the live shim: the adoption the run rides,
	// journaled on the kinds the closed set already has.
	addr := freeLoopbackAddr(t)
	rideEnv := []string{
		"DEVTEAM_RUNNER=native",
		"DEVTEAM_CHIEF_SHIM=" + shimBinary(t),
		"DEVTEAM_STALL_LIMIT=2",
	}
	first := startChiefdWithEnv(t, dir, db, addr, "first", rideEnv...)
	waitForStint(t, eng, runID, adoptedLabel, 1, 30*time.Second)
	assertStartIntents(t, eng, runID, 1)
	t.Logf("chiefd #1 adopted run %s through its shim (runner pid %d)", runID, runnerPID)

	// Mid-turn: the runner is working, and the log names the one pid that owns
	// the turn.
	waitForRideMarks(t, logPath, 1, 15*time.Second)
	before := countRideMarks(t, logPath)
	assertRidePID(t, logPath, runnerPID)

	// The restart of the unit: SIGTERM, the quiet shutdown of SPEC-044 M8.
	stopChiefd(t, first, chiefdWait)

	// AC1 across the restart: the run's host process is alive with its pid
	// unchanged, and its stdio peer is the same shim — the socket answers, and
	// it answers with the same runner.
	after, err := shim.NewClient(conn.Path()).Status()
	if err != nil {
		t.Fatalf("the shim answered nothing after the chiefd restart: %v", err)
	}
	if !after.Running {
		t.Fatalf("the quiet shutdown stopped the run: the shim reports an exited runner "+
			"(code %d) after SIGTERM, want the runner of pid %d alive", after.Code, runnerPID)
	}
	if after.PID != runnerPID {
		t.Fatalf("the runner pid moved across the restart: %d → %d", runnerPID, after.PID)
	}

	// AC2's replay: the bytes the runner wrote while no client was attached,
	// handed over in order before live output. The shim notices the departed
	// client on the byte it reads next, and that byte rides the queue of the
	// client that left — the marker after it is the first the gap buffer holds.
	// Two markers past the restart is where the replay is provably non-empty;
	// four is where it carries a run of markers long enough to prove the order,
	// since a byte boundary can cut the first and the last one.
	mid := countRideMarks(t, logPath)
	waitForRideMarks(t, logPath, mid+4, 15*time.Second)
	replay, replayed := attachRideReplay(t, conn, 15*time.Second)
	if !strings.Contains(replay, "MARK") {
		t.Fatalf("the replay of the chiefd gap carries no marker (%d bytes): %q", replayed, replay)
	}
	assertRideMarkerOrder(t, replay, countRideMarks(t, logPath))
	t.Logf("the shim replayed %d bytes of the chiefd gap: %s", replayed,
		strings.ReplaceAll(strings.TrimSpace(replay), "\n", " | "))

	// Chiefd #2: the restarted unit reattaches to the same shim. The proof is
	// the journal's own — a second adoption stint, and no second spawn intent.
	startChiefdWithEnv(t, dir, db, addr, "second", rideEnv...)
	waitForStint(t, eng, runID, adoptedLabel, 2, 30*time.Second)
	assertStartIntents(t, eng, runID, 1)
	if n := countKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("the restart wrote %d run_halted rows, want none (SPEC-044 M8/AC15)", n)
	}

	// The turn continued: the runner wrote on past the restart on the pid it
	// had before it, and the chiefd that adopted it closed the turn.
	after2, err := shim.NewClient(conn.Path()).Status()
	if err != nil {
		t.Fatalf("the shim answered nothing after the second chiefd: %v", err)
	}
	if after2.PID != runnerPID {
		t.Fatalf("the restarted chiefd supervises pid %d, want the run's own pid %d",
			after2.PID, runnerPID)
	}
	grew := countRideMarks(t, logPath)
	if grew <= before {
		t.Fatalf("the run's markers went %d → %d across the restart, want the same turn "+
			"to keep writing", before, grew)
	}
	assertRidePID(t, logPath, runnerPID)
	t.Logf("the turn continued across the restart: %d markers before, %d after, pid %d",
		before, grew, runnerPID)

	waitForRunState(t, eng, runID, string(journal.StatusCompleted), 60*time.Second)
	assertRidePID(t, logPath, runnerPID)
	if got := countRideMarks(t, logPath); got < marks {
		t.Errorf("the turn wrote %d markers, want its full %d — the turn lost its tail",
			got, marks)
	}
}

// rideRoot is a temp MROOT shallow enough to bind a unix socket: the shim's
// socket path carries the whole root, and sockaddr_un is 108 bytes.
func rideRoot(t *testing.T) string {
	t.Helper()
	root := os.TempDir()
	if i := strings.Index(root[1:], "/"); i >= 0 {
		root = root[:1+i]
	}
	dir, err := os.MkdirTemp(root, "dt")
	if err != nil {
		t.Fatalf("temp root %s: %v", root, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// fixtureSystemdRun writes the stand-in for systemd-run the ride fixture
// launches through: it records the argv it was given and execs the command
// after the `--` separator, so the launcher's launch path — the probe, the
// unit argv, the spec on the pipe — runs without a systemd manager. The scope
// itself is the shim: the runner's independence from a chiefd restart rides
// the shim's own socket and gap buffer, which the proof reads directly.
func fixtureSystemdRun(t *testing.T) string {
	t.Helper()
	script := filepath.Join(rideRoot(t), "systemd-run")
	const body = `#!/bin/sh
while [ $# -gt 0 ]; do
  if [ "$1" = "--" ]; then shift; break; fi
  shift
done
exec "$@"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write the fixture systemd-run: %v", err)
	}
	return script
}

// shimBinary is the chief-shim binary the launcher execs, built once per suite
// run in TestMain (control-plane/shim's shape: the build lives in TestMain,
// never in a test).
func shimBinary(t *testing.T) string {
	t.Helper()
	if shimBinPath == "" {
		t.Skipf("no chief-shim binary for this suite: %s", shimBinWhy)
	}
	return shimBinPath
}

// writeRideHost writes the fixture host CLI. Its basename is a host the adapter
// knows (chief.hostByCommand reads the basename of the run's spawn intent), and
// it streams one long turn: the pid that owns the turn, then one marker per
// step, in order, on stdout and in the run's own turn log.
func writeRideHost(t *testing.T, dir string) string {
	t.Helper()
	return writeRideHostNamed(t, dir, "claude")
}

// writeRideHostNamed is writeRideHost under one basename: the fixture runs a node
// whose Model map caps one host at one run, so a fixture that rides two runs at
// once names two hosts.
func writeRideHostNamed(t *testing.T, dir, name string) string {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatalf("create %s: %v", bin, err)
	}
	path := filepath.Join(bin, name)
	const script = `#!/bin/sh
# CDT-829 fixture host: one turn, its markers in order on stdout and in the log.
n=0
echo "PID $$"
echo "PID $$" >> "$RIDE_LOG"
while [ "$n" -lt "$RIDE_MARKS" ]; do
	n=$((n+1))
	echo "MARK $n"
	echo "MARK $n" >> "$RIDE_LOG"
	sleep "$RIDE_DELAY"
done
exit 0
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write the fixture host: %v", err)
	}
	if _, err := exec.LookPath(path); err != nil {
		t.Fatalf("the fixture host is not executable: %v", err)
	}
	return path
}

// seedRideRun writes the record of a run this node spawned before the chiefd
// under test: the claim, the start, and the newest spawn intent, which names
// the host CLI the takeover derives its host from (SPEC-044 M1, AC1).
func seedRideRun(t *testing.T, eng *journal.Engine, runID, owner, command string) {
	t.Helper()
	ctx := context.Background()
	m := runmachine.New(eng, runID)
	token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("seed the claim of %s: %v", runID, err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatalf("seed the start of %s: %v", runID, err)
	}
	key := fmt.Sprintf("agent:start:%s#1", runID)
	if _, _, err := m.Intent(ctx, owner, token, key, agent.EffectStart,
		map[string]any{"command": command, "attempt": 1}); err != nil {
		t.Fatalf("seed the spawn intent of %s: %v", runID, err)
	}
}

// waitForStint blocks until a run's journal carries n stint_started rows whose
// label is the adoption's road (SPEC-044 CDT-829 AC2/AC5). The deadline covers
// the takeover scan's cadence and the lease's own expiry.
func waitForStint(t *testing.T, eng *journal.Engine, runID, label string, n int,
	bound time.Duration) {
	t.Helper()
	deadline := time.Now().Add(bound)
	got := 0
	for {
		got = countStintLabel(t, eng, runID, label)
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s carries %d stint rows labelled %q, want %d, within %s",
				runID, got, label, n, bound)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// countStintLabel counts a run's stint_started rows with one label.
func countStintLabel(t *testing.T, eng *journal.Engine, runID, label string) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Kind == journal.KindStintStarted && stintLabel(r.Payload) == label {
			n++
		}
	}
	return n
}

// stintLabel reads one stint_started payload's label.
func stintLabel(raw json.RawMessage) string {
	var p journal.StintPayload
	if json.Unmarshal(raw, &p) != nil {
		return ""
	}
	return p.Label
}

// assertStartIntents pins the attempt count: the adoption writes no spawn
// intent, so a run that rode the restart carries the one its spawn wrote
// (SPEC-044 CDT-829 AC2).
func assertStartIntents(t *testing.T, eng *journal.Engine, runID string, want int) {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	got := 0
	for _, r := range rows {
		if r.Kind != journal.KindSideEffect || !r.IntentRow() {
			continue
		}
		if strings.Contains(string(r.Payload), `"`+agent.EffectStart+`"`) {
			got++
		}
	}
	if got != want {
		t.Fatalf("run %s carries %d %s intents, want %d — the attempt count moved "+
			"across the restart", runID, got, agent.EffectStart, want)
	}
}

// waitForRunState blocks until a run's replayed state name is want.
func waitForRunState(t *testing.T, eng *journal.Engine, runID, want string,
	bound time.Duration) {
	t.Helper()
	deadline := time.Now().Add(bound)
	name := ""
	for {
		if st, err := eng.RunState(context.Background(), runID); err == nil {
			name = st.Name()
			if name == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s is %s, want %s, within %s", runID, name, want, bound)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// attachRideReplay attaches the runner's stdout and hands back the bytes the
// shim replays from the chiefd gap, retrying until that buffer holds a byte.
// The shim frees a stream when its next write to the departed client fails, so
// an attach that lands inside that window answers with an empty gap. The bound
// is the retry's deadline: a gap that never fills is a failure, never a hang.
func attachRideReplay(t *testing.T, conn *shim.Client, bound time.Duration) (string, int) {
	t.Helper()
	deadline := time.Now().Add(bound)
	last, lastBytes := 0, ""
	var lastErr error
	for {
		stream, err := conn.Attach(shim.OpStdout)
		if err == nil {
			lastBytes = readRideReplay(t, stream)
			last = stream.Replayed
			_ = stream.Close()
			if last > 0 {
				return lastBytes, last
			}
		}
		lastErr = err
		if time.Now().After(deadline) {
			t.Fatalf("the reattach replays no byte of the chiefd gap (last gap %d bytes, "+
				"last attach error %v): the runner wrote %q", last, lastErr, lastBytes)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// readRideReplay reads the gap buffer's bytes: the reply says how many, and
// they arrive at the head of the stream before any live byte. The read deadline
// is the bound — a stream that stays quiet is a failure, never a hang.
func readRideReplay(t *testing.T, s *shim.Stream) string {
	t.Helper()
	if err := s.Conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("read deadline: %v", err)
	}
	raw := make([]byte, s.Replayed)
	if _, err := io.ReadFull(s.Conn, raw); err != nil {
		t.Fatalf("read the replay of %d bytes: %v", s.Replayed, err)
	}
	return string(raw)
}

// assertRideMarkerOrder pins the replay's order, not just its content: the
// markers it carries are a consecutive ascending run — MARK k+1 follows MARK k —
// and each is a line the runner wrote before the attach. A fold that drops a
// queued marker skips a number; a fold that appends the writer leg's chunk last
// inverts one (SPEC-044 CDT-829 AC2). written is the turn's own marker count,
// read after the attach: every replayed byte predates the attach, so no replayed
// marker can be one the runner wrote after it.
func assertRideMarkerOrder(t *testing.T, replay string, written int) {
	t.Helper()
	var nums []int
	lines := strings.Split(replay, "\n")
	// The gap is byte-buffered, so the boundary can cut a marker in half: the
	// first and the last fragment are the runner's, not the fold's. Every whole
	// marker line between them rides the replay in the runner's order.
	for _, l := range lines[:len(lines)-1] {
		if !strings.HasPrefix(l, "MARK ") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(l, "MARK ")))
		if err != nil {
			t.Fatalf("the replay carries the marker line %q: %v", l, err)
		}
		nums = append(nums, n)
	}
	if len(nums) < 2 {
		t.Fatalf("the replay carries %d whole markers, want at least 2 to prove the order: %q",
			len(nums), replay)
	}
	for i := 1; i < len(nums); i++ {
		if nums[i] != nums[i-1]+1 {
			t.Fatalf("the replay's markers are %v: MARK %d does not follow MARK %d — the "+
				"detach fold lost or reordered the bytes of a client that left (AC2)",
				nums, nums[i], nums[i-1]+1)
		}
	}
	// Every replayed byte predates the attach, so no replayed marker is one the
	// runner wrote after it (the log is the runner's own count of what it wrote).
	if nums[0] < 1 || nums[len(nums)-1] > written {
		t.Fatalf("the replay's markers %v reach past the %d markers the turn wrote before "+
			"the attach", nums, written)
	}
	t.Logf("the replay carries markers %d..%d in order", nums[0], nums[len(nums)-1])
}

// waitForRideMarks blocks until a run's turn log carries n markers.
func waitForRideMarks(t *testing.T, path string, n int, bound time.Duration) {
	t.Helper()
	deadline := time.Now().Add(bound)
	got := 0
	for {
		got = countRideMarks(t, path)
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the fixture run wrote %d markers to %s, want %d, within %s",
				got, filepath.Base(path), n, bound)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// countRideMarks is how many markers the turn has written.
func countRideMarks(t *testing.T, path string) int {
	t.Helper()
	n := 0
	for _, l := range rideLogLines(t, path) {
		if strings.HasPrefix(l, "MARK ") {
			n++
		}
	}
	return n
}

// assertRidePID pins the turn to one process: the log names the runner pid the
// shim reports and no other, so no second attempt ran the turn
// (SPEC-044 CDT-829 AC2).
func assertRidePID(t *testing.T, path string, want int) {
	t.Helper()
	seen := map[int]bool{}
	for _, l := range rideLogLines(t, path) {
		if !strings.HasPrefix(l, "PID ") {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(l, "PID ")))
		if err != nil {
			t.Fatalf("the turn log carries the pid line %q: %v", l, err)
		}
		seen[pid] = true
	}
	if len(seen) == 0 {
		t.Fatalf("the turn log %s names no pid", filepath.Base(path))
	}
	if len(seen) > 1 || !seen[want] {
		t.Fatalf("the turn log names pids %v, want the shim's runner %d alone — a second "+
			"process ran the turn", sortedKeys(seen), want)
	}
}

// rideLogLines reads the turn log, empty when the run has written nothing yet.
func rideLogLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read %s: %v", path, err)
	}
	var out []string
	for _, l := range strings.Split(string(raw), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// sortedKeys renders a pid set for a failure message.
func sortedKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
