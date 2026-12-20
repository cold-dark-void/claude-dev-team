package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/chief"
	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// The SPEC-044 CDT-880 AC2 proof: the 2026-12-18 upgrade that rolled back over a
// run the ride check called damaged. CDT-874's shim was not spawned by the
// install's own path — the WSL distro restarted, chiefd reloaded the session over
// `session/load` (`lease_acquired reason=takeover`, `agent.start attempt 2`), and
// THAT spawn launched the shim through the same launcher
// (`dev-team-shim-<run>-<pid>.scope`). The next restart — the upgrade — adopted
// that recovery-started shim. This test walks the whole shape:
//
//	seed run (no live shim, journaled session) → chiefd #1 takes the run over,
//	resumes it over `session/load`, and spawns its shim (attempt 2) → chiefd #1
//	is stopped → chiefd #2 (the upgrade) adopts the SAME scope unit, the SAME
//	runner pid, and the SAME journaled session, with an `adopted attempt 2` stint
//	and no new agent.start.
//
// Hermetic by the CDT-832 AC2 rule: a test unit and a fixture run in a temp
// MROOT — never the live dev-team-chiefd unit, never the live run.db. systemd is
// the fixture's stand-in (the `systemd-run` script beside the fixture host CLI
// records the scope unit it was asked to create, then execs the command), so the
// proof scopes no process, needs no systemd user session, and skips nowhere. The
// lane is serial by construction, as SPEC-051 requires of the live-process tests.
func TestRecoveryStartedShimRidesTheUpgrade(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	const runID = "RECOV1"
	const adoptedLabel = "adopted attempt 2"

	// The test process is the seeding writer, so its MROOT is the run store the
	// child chiefds read: one root for the socket, the pidfile, and the lease.
	t.Setenv(journal.EnvMROOT, dir)
	// The takeover's clock: the seeded lease expires two seconds after its last
	// heartbeat, so chiefd #1 reaches the resume inside the fixture's turn.
	t.Setenv("DEVTEAM_STALL_LIMIT", "2")

	// The fixture host's basename is the matrix host `grok` — the host whose
	// resume route the capability matrix confirms as an ACP `session/load`, and
	// whose stream cell gates the shim reattach.
	hostCLI := writeParkHost(t, dir)
	// The systemd-run stand-in shares the fixture host's directory, which the
	// child chiefd's PATH carries first: the production launcher resolves
	// systemd-run on PATH, so this is the shim's scope route.
	units := writeRecordingSystemdRun(t, dir)
	frames := filepath.Join(dir, "frames")

	// The record of the run the crash left behind: the claim, the start, the
	// closed spawn intent, and the journaled host session. NO live shim — the
	// runner died with the old chiefd, which is the shape that sends the
	// takeover down the `session/load` resume road. The closed start's pid is a
	// reaped child: a runner that is provably gone.
	dead := exec.Command("/bin/true")
	if err := dead.Run(); err != nil {
		t.Fatalf("reap the fixture's dead runner: %v", err)
	}
	eng := openStreamJournal(t, db)
	seedRideRun(t, eng, runID, "node-agent-4242", hostCLI)
	seedParkStartOutcome(t, eng, runID, dead.Process.Pid)
	seedParkSession(t, eng, runID, parkSessionID)

	rideEnv := []string{
		"DEVTEAM_RUNNER=native",
		"DEVTEAM_CHIEF_SHIM=" + shimBinary(t),
		"DEVTEAM_STALL_LIMIT=2",
		"PATH=" + filepath.Dir(hostCLI) + ":" + os.Getenv("PATH"),
	}
	addr := freeLoopbackAddr(t)

	// Chief d #1: the crash recovery. The takeover claims the lease of the owner
	// process that is gone and resumes the journaled session — a fresh runner
	// whose first frame log names the `session/load` request with that id — and
	// that spawn goes through the shim launcher, so the scope unit is named
	// after THIS chiefd's pid (control-plane/shim's scopeName).
	first := startChiefdWithEnv(t, dir, db, addr, "recovery", rideEnv...)
	waitForParkStartIntents(t, eng, runID, 2, 60*time.Second)
	frame := awaitParkLog(t, frames, 0, `"method":"session/load"`, 60*time.Second)
	if !strings.Contains(frame, parkSessionID) {
		t.Fatalf("the recovery spawn's frames name no %s: the takeover resumed a "+
			"different session:\n%s", parkSessionID, frame)
	}
	unit := awaitScopeUnit(t, units, runID, first.cmd.Process.Pid, 60*time.Second)
	t.Logf("chiefd #1 (pid %d) resumed run %s over session/load and scoped its shim "+
		"as %s", first.cmd.Process.Pid, runID, unit)

	// The shim of the recovery-started runner answers for its own pid.
	sock, err := shim.SocketPath(runID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = shim.NewClient(sock).Stop(2 * time.Second)
		shim.RemoveRunDir(runID)
	})
	runnerPID := awaitShimPID(t, sock, 60*time.Second)
	// The recovery spawn journals its session pair on the poll loop's own tick,
	// so the proof waits for the attempt-2 pair before it reads the session rows:
	// the attempt-key set is the settled reading, a row count read mid-pair is
	// not (SPEC-044 CDT-661 AC1 keys one pair per attempt).
	keys := awaitSessionPair(t, eng, runID, 2, 60*time.Second)
	if id := newestJournaledSession(t, eng, runID); id != parkSessionID {
		t.Fatalf("the journal's newest %s row names %q, want the run's own session %s",
			agent.EffectSession, id, parkSessionID)
	}

	// The upgrade: SIGTERM is the unit's quiet shutdown (SPEC-044 M8), and the
	// second chiefd is the new binary the install just wrote.
	stopChiefd(t, first, chiefdWait)

	// The quiet shutdown left the recovery-started shim standing with its runner:
	// the scope the ride check must not call ended.
	rep, err := shim.NewClient(sock).Status()
	if err != nil {
		t.Fatalf("the recovery shim answered nothing after the restart: %v", err)
	}
	if !rep.Running || rep.PID != runnerPID {
		t.Fatalf("the restart moved the runner: pid %d (running %t), want its own pid %d",
			rep.PID, rep.Running, runnerPID)
	}

	second := startChiefdWithEnv(t, dir, db, addr, "build-b", rideEnv...)

	// AC2: the upgrade adopts the recovery-started shim — the second stint's
	// road is the adoption, the attempt count stays 2, and no new host session
	// opens. Pre-fix the ride check called this rider's scope ended (it read
	// systemd's full `list-units` row by words) and the install rolled back.
	waitForStint(t, eng, runID, adoptedLabel, 1, upgradeRideWindow)
	assertStartIntents(t, eng, runID, 2)
	if n := countEffect(t, eng, runID, agent.EffectKill); n != 0 {
		t.Errorf("run %s carries %d %s rows, want none: the upgrade stopped the runner "+
			"the recovery had just resumed", runID, n, agent.EffectKill)
	}
	if n := countKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("run %s carries %d run_halted rows, want none (SPEC-044 M8/AC15)",
			runID, n)
	}
	if after, _ := sessionPairs(t, eng, runID); !slices.Equal(keys, after) {
		t.Errorf("after the upgrade run %s opens host sessions under keys %v, %v before: the "+
			"upgrade opened a second host session and the run lost its context",
			runID, after, keys)
	}
	if id := newestJournaledSession(t, eng, runID); id != parkSessionID {
		t.Errorf("after the upgrade the journal's newest session row names %q, want the same "+
			"journaled session %s", id, parkSessionID)
	}

	// The same scope unit and the same runner pid: no second systemd-run call
	// landed (the adoption spawns nothing), so the ONE unit a chiefd ever scoped
	// for this run is the one chiefd #1's recovery spawn created.
	assertScopeUnits(t, units, []string{unit})
	after, err := shim.NewClient(sock).Status()
	if err != nil {
		t.Fatalf("the adopted shim answered nothing: %v", err)
	}
	if !after.Running || after.PID != runnerPID {
		t.Fatalf("run %s rides pid %d after the upgrade (running %t), want its own pid %d",
			runID, after.PID, after.Running, runnerPID)
	}
	t.Logf("run %s was adopted by the upgrade on scope %s, runner pid %d, session %s",
		runID, unit, runnerPID, parkSessionID)

	// The quiet shutdown of the adopted run: the upgrade chiefd detaches it
	// (SPEC-044 CDT-829 AC6), so it exits inside the harness's window and the
	// shim is still standing with its own runner when it does.
	stopChiefd(t, second, chiefdWait)
	if fin, err := shim.NewClient(sock).Status(); err != nil {
		t.Fatalf("the adopted shim answered nothing after the upgrade's shutdown: %v", err)
	} else if !fin.Running || fin.PID != runnerPID {
		t.Fatalf("the upgrade's shutdown left run %s on pid %d (running %t), want its own "+
			"pid %d", runID, fin.PID, fin.Running, runnerPID)
	}
}

// writeRecordingSystemdRun is the recovery proof's view of the shared
// systemd-run stand-in (testutil.SystemdRun, unit-recording shape): the script
// lands in the `bin` directory the child chiefd's PATH carries first, and the
// unit lines it appends are the record the proof reads. It answers the record
// file.
func writeRecordingSystemdRun(t *testing.T, dir string) string {
	t.Helper()
	record := filepath.Join(dir, "scopes.log")
	testutil.SystemdRun(t, filepath.Join(dir, "bin"), record, testutil.SystemdRunRecordUnit)
	return record
}

// awaitScopeUnit blocks until the fixture's record names the scope unit of one
// run's shim, and answers it. The unit is named after the launcher's pid
// (control-plane/shim's scopeName), so the pid this answers for is the pid of
// the chiefd that spawned the shim.
func awaitScopeUnit(t *testing.T, record, runID string, launcherPID int,
	bound time.Duration) string {
	t.Helper()
	want := fmt.Sprintf("dev-team-shim-%s-%d", runID, launcherPID)
	deadline := time.Now().Add(bound)
	for {
		for _, line := range scopeUnitLines(t, record) {
			if line == want {
				return line
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the fixture systemd-run recorded no scope unit %q within %s; log: %v",
				want, bound, scopeUnitLines(t, record))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// assertScopeUnits pins the exact scope units the fixture was asked to create:
// one adoption spawns nothing, so the set must not grow.
func assertScopeUnits(t *testing.T, record string, want []string) {
	t.Helper()
	got := scopeUnitLines(t, record)
	if len(got) != len(want) {
		t.Fatalf("the fixture systemd-run created %d scope units %v, want exactly %v: the "+
			"adoption spawns no shim, so it scopes no unit", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("scope unit %d = %q, want %q — the upgrade re-scoped a unit the run "+
				"already rode", i, got[i], want[i])
		}
	}
}

// scopeUnitLines answers the SCOPE lines of the fixture's record: the unit name
// of every shim it was asked to scope, in creation order.
func scopeUnitLines(t *testing.T, record string) []string {
	t.Helper()
	raw, err := os.ReadFile(record)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read %s: %v", record, err)
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "SCOPE ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			t.Fatalf("the fixture recorded a scope line with no unit: %q", line)
		}
		out = append(out, fields[1])
	}
	return out
}

// awaitShimPID blocks until the run's shim answers a live runner, and answers
// that runner's pid.
func awaitShimPID(t *testing.T, path string, bound time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		if rep, err := shim.NewClient(path).Status(); err == nil {
			if rep.Running {
				return rep.PID
			}
			t.Fatalf("the shim of the recovery-started runner reports an exited runner "+
				"(code %d)", rep.Code)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run's shim at %s answered nothing within %s: the recovery spawn "+
				"never scoped a shim", path, bound)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// awaitSessionPair blocks until the run's journal carries the closed
// agent.session pair of one attempt — the intent row keyed
// "agent:session:<run>#<attempt>" and the outcome row that closes it (SPEC-044
// CDT-661 AC1) — and answers the attempt keys the journal carries. The pair
// lands on the poll loop's own tick, so a proof that reads the session rows
// first waits for it: the key set is the settled reading, a row count read
// mid-pair is not.
func awaitSessionPair(t *testing.T, eng *journal.Engine, runID string, attempt int,
	bound time.Duration) []string {
	t.Helper()
	want := fmt.Sprintf("agent:session:%s#%d", runID, attempt)
	deadline := time.Now().Add(bound)
	for {
		keys, closed := sessionPairs(t, eng, runID)
		if closed[want] {
			return keys
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s carries no closed %s session pair within %s; keys: %v",
				runID, want, bound, keys)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// sessionPairs answers the distinct agent.session idempotency keys of the run in
// journal order, and the set of keys whose pair is closed. The writer keys the
// intent row "agent:session:<run>#<attempt>" and closes it with the outcome row
// that points back through intent_seq (SPEC-044 CDT-661 AC1: one pair per
// attempt), so one key is one attempt and the set names every host session the
// run ever opened.
func sessionPairs(t *testing.T, eng *journal.Engine, runID string) (
	[]string, map[string]bool) {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	seen := map[string]bool{}
	keyOfSeq := map[int64]string{}
	closed := map[string]bool{}
	for _, r := range rows {
		if r.Kind != journal.KindSideEffect {
			continue
		}
		var eff journal.Effect
		if json.Unmarshal(r.Payload, &eff) != nil || eff.Effect != agent.EffectSession {
			continue
		}
		if eff.IntentSeq > 0 {
			// The outcome row: it carries no key, only the pointer back.
			if k, ok := keyOfSeq[eff.IntentSeq]; ok {
				closed[k] = true
			}
			continue
		}
		if r.IdempotencyKey == "" || seen[r.IdempotencyKey] {
			continue
		}
		seen[r.IdempotencyKey] = true
		keyOfSeq[r.Seq] = r.IdempotencyKey
		keys = append(keys, r.IdempotencyKey)
	}
	return keys, closed
}

// newestJournaledSession answers the run's newest journaled session id through
// the product's own fold, chief.SessionIDFromEvents — the reading the takeover
// makes, run over the rows this test reads.
func newestJournaledSession(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return chief.SessionIDFromEvents(rows)
}
