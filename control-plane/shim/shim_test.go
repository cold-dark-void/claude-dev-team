package shim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// shimBinPath is the chief-shim binary, built once per suite run: the launcher
// execs a real binary, so the launch path is proven against the artifact
// (control-plane/chief/title_e2e_test.go's shape — the build lives in TestMain).
var shimBinPath string

func TestMain(m *testing.M) {
	os.Exit(setupShimSuite(m))
}

func setupShimSuite(m *testing.M) int {
	dir, err := os.MkdirTemp("", "cdt829-shim-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "shim suite: temp dir:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	pkg, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "shim suite: work dir:", err)
		return 1
	}
	shimBinPath = filepath.Join(dir, "chief-shim")
	// The scope-end kill (SPEC-061 AC3) is inert for the suite's direct
	// serves: the shim binary built here runs as a child of the test binary,
	// so a real self-cgroup reading names the test session's cgroup, never a
	// run scope. The scope tests inject their own readings; the real launcher
	// tests are gated on the spec's scope name matching the self cgroup,
	// which it never does here.
	scopeSelfCgroup = func() (string, bool) { return "", false }
	cmd := exec.Command(goTool(), "build", "-o", shimBinPath,
		filepath.Join("..", "cmd", "chief-shim"))
	cmd.Dir = pkg
	cmd.Env = os.Environ()
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "shim suite: build ./cmd/chief-shim: %v\n%s\n", err, out)
		return 1
	}
	return m.Run()
}

func goTool() string {
	if root := os.Getenv("GOROOT"); root != "" {
		if p := filepath.Join(root, "bin", "go"); isExec(p) {
			return p
		}
	}
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	fmt.Fprintln(os.Stderr, "shim suite: no go tool")
	os.Exit(1)
	return ""
}

func isExec(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// waitForFile blocks until a runner-written marker appears, so a test reads the
// gap buffer of a run that really wrote while no client was attached.
func waitForFile(t *testing.T, path string, bound time.Duration) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no %s within %s", path, bound)
}

// startShim runs Serve in the background against a temp socket and returns the
// socket path plus a stopper.
func startShim(t *testing.T, spec Spec) string {
	t.Helper()
	return startShimLogged(t, spec, nil)
}

// startShimLogged is startShim with the shim's log sink: a test that proves what
// the shim says about a drop reads it here.
func startShimLogged(t *testing.T, spec Spec, logf func(string, ...any)) string {
	t.Helper()
	return startShimConfig(t, Config{Spec: spec, Logf: logf})
}

func dialPath(t *testing.T, path string) *Client {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial %s: %v", path, err)
	}
	_ = conn.Close()
	return &Client{path: path}
}

func readAllWithin(t *testing.T, r io.Reader, want string, bound time.Duration) string {
	t.Helper()
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		buf := make([]byte, 0, 4096)
		one := make([]byte, 1)
		deadline := time.NewTimer(bound)
		defer deadline.Stop()
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				n, err := r.Read(one)
				if n > 0 {
					buf = append(buf, one[0])
					if strings.Contains(string(buf), want) {
						ch <- res{s: string(buf)}
						return
					}
				}
				if err != nil {
					ch <- res{s: string(buf), err: err}
					return
				}
			}
		}()
		select {
		case <-done:
		case <-deadline.C:
			ch <- res{s: string(buf), err: fmt.Errorf("timeout reading %q", want)}
		}
	}()
	got := <-ch
	if !strings.Contains(got.s, want) {
		t.Fatalf("stream carried %q, want %q (err %v)", got.s, want, got.err)
	}
	return got.s
}

// CDT-829 AC1/AC7: the shim owns the runner and answers its pinned protocol on
// a private socket. The status frame carries the version, the runner pid, and
// the liveness; the socket and its directory keep their private modes.
func TestServeOwnsTheRunnerAndAnswersStatus(t *testing.T) {
	path := startShim(t, Spec{RunID: "run-status",
		Command: "/bin/sh", Args: []string{"-c", "echo hello-from-the-runner; sleep 30"}})
	c := dialPath(t, path)
	rep, err := c.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if rep.Version != ProtocolVersion || rep.RunID != "run-status" {
		t.Fatalf("status frame = %+v, want version %d run run-status", rep, ProtocolVersion)
	}
	if !rep.Running || rep.PID <= 0 {
		t.Fatalf("status frame = %+v, want a live runner pid", rep)
	}
	if _, err := os.Stat(fmt.Sprintf("/proc/%d", rep.PID)); err != nil {
		t.Fatalf("the runner pid %d is not a process: %v", rep.PID, err)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("socket stat: %v", err)
	} else if info.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %o, want 0600 (AC7: the socket stays private)", info.Mode().Perm())
	}

}

// CDT-829 AC1: the shim keeps reading the runner's stdout for the whole chiefd
// gap — nothing is attached here — and AC2: on reattach the buffer replays in
// order before live output.
func TestGapBufferReplaysBeforeLiveOutput(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "two")
	path := startShim(t, Spec{RunID: "run-gap",
		Command: "/bin/sh",
		Args: []string{"-c", `echo line-one; echo line-two; touch ` + marker +
			`; sleep 1; echo line-three; sleep 30`}})
	c := dialPath(t, path)
	// The runner wrote its first two lines while no client was attached: that is
	// the chiefd gap this AC is about.
	waitForFile(t, marker, 5*time.Second)
	s, err := c.Attach(streamStdout)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	defer s.Close()
	if s.Replayed == 0 {
		t.Fatalf("attach handed over %d buffered bytes, want the gap buffer", s.Replayed)
	}
	got := readAllWithin(t, s.Conn, "line-three", 5*time.Second)
	for _, want := range []string{"line-one", "line-two", "line-three"} {
		if !strings.Contains(got, want) {
			t.Errorf("the replayed stream lost %q: %q", want, got)
		}
	}
	if i, j := strings.Index(got, "line-one"), strings.Index(got, "line-two"); i > j {
		t.Errorf("the replay is out of order: %q", got)
	}
}

// CDT-829 AC2: the in-flight request id rides the restart through the shim —
// the write verb carries it, the status frame reports the newest one, and the
// bytes still land on the runner's stdin as data.
func TestWriteCarriesTheInflightRequestID(t *testing.T) {
	frame := `{"jsonrpc":"2.0","id":7,"method":"session/prompt"}`
	path := startShim(t, Spec{RunID: "run-id",
		Command: "/bin/sh", Args: []string{"-c", "read -r line; printf '%s' \"$line\"; sleep 30"}})
	c := dialPath(t, path)
	s, err := c.Attach(streamStdout)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	defer s.Close()
	if _, err := c.Write(frame+"\n", 7); err != nil {
		t.Fatalf("write: %v", err)
	}
	readAllWithin(t, s.Conn, "session/prompt", 5*time.Second)
	rep, err := c.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if rep.RequestID != 7 {
		t.Errorf("status request id = %d, want 7 (AC2: the in-flight id rides the restart)",
			rep.RequestID)
	}
}

// CDT-841 AC2/AC6: the shim carries the ownership record — the absolute path of
// the journal that spawned it — from its spec into every status frame. The
// record is additive: the version stays 1, and a spec that carries no owner
// answers none (the AC3 ownerless shape).
func TestStatusReportsTheOwnerJournal(t *testing.T) {
	owner := filepath.Join(t.TempDir(), ".claude", "runs", "run.db")
	path := startShim(t, Spec{RunID: "run-owner", Owner: owner,
		Command: "/bin/sh", Args: []string{"-c", "sleep 30"}})
	rep, err := dialPath(t, path).Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if rep.Owner != owner {
		t.Errorf("status owner = %q, want the spawning journal %q (AC2)", rep.Owner, owner)
	}
	if rep.Version != ProtocolVersion {
		t.Errorf("status version = %d, want %d (AC6: the record is additive)",
			rep.Version, ProtocolVersion)
	}

	// A pre-CDT-841 shim carries no owner: its status frame names none, which is
	// the shape the chief's sweep reads as AC3's ownerless shim.
	pathless := startShim(t, Spec{RunID: "run-no-owner",
		Command: "/bin/sh", Args: []string{"-c", "sleep 30"}})
	rep2, err := dialPath(t, pathless).Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if rep2.Owner != "" {
		t.Errorf("status owner = %q, want the empty ownerless shape (AC3/AC6)", rep2.Owner)
	}
}

// CDT-829 AC7: a socket version this build does not speak is refused in full.
func TestUnknownProtocolVersionIsRefused(t *testing.T) {
	path := startShim(t, Spec{RunID: "run-ver",
		Command: "/bin/sh", Args: []string{"-c", "sleep 30"}})
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(Request{Version: ProtocolVersion + 1, Op: OpStatus}); err != nil {
		t.Fatalf("write: %v", err)
	}
	var rep Reply
	if err := json.NewDecoder(conn).Decode(&rep); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if rep.OK || rep.Reason != ReasonVersion {
		t.Fatalf("version reply = %+v, want a %q refusal", rep, ReasonVersion)
	}
}

// CDT-829 AC7: the gap buffer is bounded, so a run whose chiefd gap outlasts
// the buffer never blocks on a full pipe. The newest bytes survive.
func TestGapBufferIsBounded(t *testing.T) {
	path := startShim(t, Spec{RunID: "run-bound",
		Command: "/bin/sh",
		Args: []string{"-c", fmt.Sprintf(
			`dd if=/dev/zero bs=1024 count=%d 2>/dev/null | tr '\0' 'x'; echo TAIL; sleep 30`,
			gapCap/1024+256)}})
	c := dialPath(t, path)
	deadline := time.Now().Add(20 * time.Second)
	var s *Stream
	for time.Now().Before(deadline) {
		var err error
		s, err = c.Attach(streamStdout)
		if err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if s == nil {
		t.Fatalf("attach never succeeded")
	}
	defer s.Close()
	if s.Replayed > gapCap {
		t.Errorf("replayed %d bytes, want at most the %d-byte bound", s.Replayed, gapCap)
	}
	// The newest bytes survive: the tail the runner wrote last is what the
	// reattached client reads, not the bytes the bound dropped.
	buf := make([]byte, 8192)
	tail := ""
	readDeadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(tail, "TAIL") && time.Now().Before(readDeadline) {
		n, err := s.Conn.Read(buf)
		tail += string(buf[:n])
		if len(tail) > 1<<16 {
			tail = tail[len(tail)-1024:]
		}
		if err != nil {
			break
		}
	}
	if !strings.Contains(tail, "TAIL") {
		t.Errorf("the tail did not survive the bound: read %q", tail)
	}
}

// CDT-829 AC1: the bound carries the promise, so a drop past it is named on the
// shim's log — an operator can see what a long chiefd gap cost the run.
func TestGapBoundDropIsNamedOnTheLog(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	startShimLogged(t, Spec{RunID: "run-gaplog",
		Command: "/bin/sh",
		Args: []string{"-c", fmt.Sprintf(
			`dd if=/dev/zero bs=1024 count=%d 2>/dev/null | tr '\0' 'x'; echo TAIL; sleep 30`,
			gapCap/1024+256)}},
		func(format string, args ...any) {
			mu.Lock()
			defer mu.Unlock()
			lines = append(lines, fmt.Sprintf(format, args...))
		})
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		var named []string
		for _, l := range lines {
			if strings.Contains(l, "gap bound") {
				named = append(named, l)
			}
		}
		mu.Unlock()
		if len(named) > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the shim never named the gap-bound drop on its log: %v", lines)
}

// CDT-829 AC5: a stop goes through the shim, the runner dies with it, and the
// socket file is removed so a scan meets no stale shim twice.
func TestStopEndsTheRunnerAndRemovesTheSocket(t *testing.T) {
	path := startShim(t, Spec{RunID: "run-stop",
		Command: "/bin/sh", Args: []string{"-c", "sleep 30"}})
	c := dialPath(t, path)
	rep, err := c.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	pid := rep.PID
	if _, err := c.Stop(2 * time.Second); err != nil {
		t.Fatalf("stop: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); os.IsNotExist(err) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
		t.Fatalf("runner pid %d survived the stop through the shim", pid)
	}
	// The socket is removed on the shim's way out, after the bounded exit tail.
	deadline = time.Now().Add(exitTail + 3*time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("the socket file survived the shim's exit: %s", path)
}

// CDT-829 AC5: the runner's own exit is the exit event the watcher streams, so
// a supervising chiefd closes the turn on the same reading it had before the
// shim.
func TestExitEventReachesTheWatcher(t *testing.T) {
	path := startShim(t, Spec{RunID: "run-exit",
		Command: "/bin/sh", Args: []string{"-c", "sleep 0.3; exit 3"}})
	c := dialPath(t, path)
	ev, err := c.WatchExit()
	if err != nil {
		t.Fatalf("watch exit: %v", err)
	}
	if ev.Code != 3 {
		t.Errorf("exit code = %d, want 3", ev.Code)
	}
}

// CDT-829 AC5: a live run's numbered signal reaches the runner through the
// shim, never a direct signal past it.
func TestSignalReachesTheRunner(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "term")
	ready := filepath.Join(dir, "ready")
	path := startShim(t, Spec{RunID: "run-sig", Command: "/bin/sh",
		Args: []string{"-c", `trap 'touch ` + marker + `; exit 0' TERM; touch ` + ready + `; sleep 30 & wait`}})
	c := dialPath(t, path)
	// The shim answers before the shell has installed its trap; a signal in
	// that window kills the shell by default and proves nothing. Wait for the
	// trap before signalling.
	last := func() string {
		_, readyErr := os.Stat(ready)
		_, termErr := os.Stat(marker)
		rep, statusErr := c.Status()
		return fmt.Sprintf("ready=%t (%v) term=%t (%v) runner=%+v statusErr=%v",
			readyErr == nil, readyErr, termErr == nil, termErr, rep, statusErr)
	}
	testutil.WaitsForWithin(t, "the runner to install its SIGTERM trap",
		testutil.LoadBound(5*time.Second), func() bool {
			_, err := os.Stat(ready)
			return err == nil
		}, last)
	if _, err := os.Stat(ready); err != nil {
		t.Fatal("the runner never installed its SIGTERM trap")
	}
	if _, err := c.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signal: %v", err)
	}
	testutil.WaitsForWithin(t, "the runner to see SIGTERM",
		testutil.LoadBound(5*time.Second), func() bool {
			_, err := os.Stat(marker)
			return err == nil
		}, last)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the runner never saw SIGTERM (no %s)", marker)
	}
}

// fakeSystemdRun is the suite's view of the shared systemd-run stand-in
// (testutil.SystemdRun): the argv-recording shape, so a test drives the whole
// launch path and reads back the argv the launcher was given.
func fakeSystemdRun(t *testing.T) (script, argvFile string) {
	t.Helper()
	dir := t.TempDir()
	argvFile = filepath.Join(dir, "argv.txt")
	script = testutil.SystemdRun(t, dir, argvFile, testutil.SystemdRunRecordArgv)
	return script, argvFile
}

// CDT-829 AC1: chiefd launches the shim through `systemd-run --user --scope`
// with a unit named for the run, and the runner it owns answers on the
// versioned socket.
func TestLaunchSpawnsTheRunnerInItsTransientScope(t *testing.T) {
	sr, argvFile := fakeSystemdRun(t)
	// A short root: the shim socket carries the whole record root, and a deep
	// $TMPDIR (macos lanes) passes the unix socket limit — shortMROOT is the
	// same shallow root a real node binds under.
	t.Setenv("DEVTEAM_MROOT", shortMROOT(t))
	l := &Launcher{Bin: shimBinPath, SystemdRun: sr, Warn: io.Discard}
	c, err := l.Launch(Spec{RunID: "CDT-829.launch", Command: "/bin/sh",
		Args: []string{"-c", "echo scoped; sleep 30"}})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	defer func() { _, _ = c.Stop(time.Second) }()
	raw, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatalf("read the recorded argv: %v", err)
	}
	argv := string(raw)
	for _, want := range []string{"--user\n", "--scope\n", "--unit=dev-team-shim-CDT-829.launch-"} {
		if !strings.Contains(argv, want) {
			t.Errorf("the launch argv lacks %q:\n%s", want, argv)
		}
	}
	if !strings.Contains(argv, shimBinPath+"\n") || !strings.Contains(argv, "serve\n") {
		t.Errorf("the launch argv does not exec chief-shim serve:\n%s", argv)
	}
	rep, err := c.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if rep.Version != ProtocolVersion || !rep.Running {
		t.Fatalf("status = %+v, want a live shim on protocol %d", rep, ProtocolVersion)
	}
	s, err := c.Attach(streamStdout)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	defer s.Close()
	readAllWithin(t, s.Conn, "scoped", 5*time.Second)
}

// CDT-829 AC1: the spawn spec travels on the shim's stdin pipe, never argv and
// never a file, because it carries the run's environment.
func TestLaunchCarriesTheEnvironmentOnThePipe(t *testing.T) {
	sr, _ := fakeSystemdRun(t)
	// The run store rides a short root (see the scope test above); the env file
	// itself stays in the test's own temp dir.
	t.Setenv("DEVTEAM_MROOT", shortMROOT(t))
	l := &Launcher{Bin: shimBinPath, SystemdRun: sr, Warn: io.Discard}
	out := filepath.Join(t.TempDir(), "env.txt")
	c, err := l.Launch(Spec{RunID: "CDT-829.env", Command: "/bin/sh",
		Args: []string{"-c", `printf '%s' "$CDT829_SECRET" > "` + out + `" && sleep 30`},
		Env:  []string{"PATH=/usr/bin:/bin", "CDT829_SECRET=from-the-pipe"}})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	defer func() { _, _ = c.Stop(time.Second) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(out); err == nil && len(raw) > 0 {
			if string(raw) != "from-the-pipe" {
				t.Fatalf("the runner read %q", raw)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the runner never read its environment from the pipe")
}

// CDT-829 AC1: a host without `systemd-run --user --scope` is a named refusal
// the caller degrades on, and the warning lands once.
// CDT-829 AC1 on a real host: the runner leaves the launcher's cgroup, so the
// chiefd unit's KillMode=control-group reaches neither the shim nor the runner.
// The scope is a real transient systemd scope; a host with no user manager
// skips, and the AC1 child-spawn fallback has its own case.
func TestLaunchPutsTheRunnerOutsideTheLaunchersCgroup(t *testing.T) {
	l := &Launcher{Bin: shimBinPath, Warn: io.Discard}
	if ok, why := l.Available(); !ok {
		t.Skipf("no transient systemd scope on this host (AC1 names the fallback): %s", why)
	}
	t.Setenv("DEVTEAM_MROOT", shortMROOT(t))
	c, err := l.Launch(Spec{RunID: "CDT-829.cgroup", Command: "/bin/sh",
		Args: []string{"-c", "echo scoped; sleep 30"}})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	defer func() { _, _ = c.Stop(2 * time.Second) }()
	rep, err := c.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	self, err := cgroupOf(os.Getpid())
	if err != nil {
		t.Skipf("no readable cgroup on this host: %v", err)
	}
	runner, err := cgroupOf(rep.PID)
	if err != nil {
		t.Fatalf("runner cgroup: %v", err)
	}
	if runner == self {
		t.Fatalf("runner pid %d rides the launcher cgroup %s: a unit restart kills the "+
			"run (AC1)", rep.PID, runner)
	}
	if !strings.Contains(runner, l.scopeName("CDT-829.cgroup")) {
		t.Errorf("runner cgroup = %s, want the run's own scope %s",
			runner, l.scopeName("CDT-829.cgroup"))
	}
}

// shortMROOT is a record root whose shim socket path fits the unix socket
// limit: the shortest writable temp root, which is where a real node's shallow
// $MROOT lives. The shared fixture is testutil.ShimRecordRoot
// (SPEC-060 CDT-866 AC2).
func shortMROOT(t *testing.T) string {
	t.Helper()
	return testutil.ShimRecordRoot(t)
}

// SPEC-060 CDT-866 AC2: the shared short-root fixture reserves the width of the
// path the shim really binds. testutil cannot import shim (the shim suite
// imports testutil), so this pins its mirror of the store shape to the
// production builder.
func TestShimSocketSuffixMatchesTheShimBuilder(t *testing.T) {
	for _, runID := range []string{"r", "CDT-829.launch"} {
		got, want := testutil.ShimSocketSuffix(runID), SocketInStore(StoreDir(""), runID)
		if got != want {
			t.Errorf("testutil.ShimSocketSuffix(%q) = %q, want the shim's %q", runID, got, want)
		}
	}
}

// cgroupOf is the cgroup path a process rides, read from /proc.
func cgroupOf(pid int) (string, error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(raw))
	if i := strings.LastIndex(line, "\n"); i >= 0 {
		line = strings.TrimSpace(line[i+1:])
	}
	// The v2 line is "0::<path>"; a v1 line carries a controller between the
	// colons. The path is what the assertion compares.
	if parts := strings.SplitN(line, ":", 3); len(parts) == 3 {
		line = strings.TrimSpace(parts[2])
	}
	if line == "" {
		return "", fmt.Errorf("no cgroup line for pid %d", pid)
	}
	return line, nil
}

// CDT-829 AC1: a record root so deep that the socket path passes the unix
// socket limit is the same refusal as a host with no scope — the caller runs
// the child-spawn shape. The refusal names the path it measured.
func TestLaunchRefusesAnUnbindableSocketPath(t *testing.T) {
	deep := strings.Repeat("d", 40) + "/" + strings.Repeat("e", 40)
	t.Setenv("DEVTEAM_MROOT", "/tmp/"+deep)
	l := &Launcher{Bin: shimBinPath, SystemdRun: "/bin/true", Warn: io.Discard}
	_, err := l.Launch(Spec{RunID: "CDT-829.deep", Command: "/bin/true"})
	if !errors.Is(err, ErrNoScope) {
		t.Fatalf("launch of an unbindable path = %v, want ErrNoScope", err)
	}
	if !strings.Contains(err.Error(), "unix socket limit") {
		t.Errorf("the refusal names no limit: %v", err)
	}
	if fits, _ := SocketPathFits("CDT-829.deep"); fits {
		t.Errorf("SocketPathFits answered a %d-byte root as bindable", len(deep))
	}
}

func TestLaunchRefusesAHostWithNoScope(t *testing.T) {
	t.Setenv("DEVTEAM_MROOT", t.TempDir())
	warn := &strings.Builder{}
	l := &Launcher{Bin: shimBinPath, Warn: warn,
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound }}
	ok, why := l.Available()
	if ok {
		t.Fatalf("Available() = true with no systemd-run on PATH")
	}
	if !strings.Contains(why, "systemd-run") {
		t.Errorf("the refusal names %q, want it to name systemd-run", why)
	}
	_, err := l.Launch(Spec{RunID: "CDT-829.noscope", Command: "/bin/true"})
	if !errors.Is(err, ErrNoScope) {
		t.Fatalf("Launch error = %v, want ErrNoScope", err)
	}
	l.WarnNoScope(why)
	l.WarnNoScope(why)
	if n := strings.Count(warn.String(), "chief-shim is unavailable"); n != 1 {
		t.Errorf("the AC1 warning landed %d times, want once", n)
	}
	if !strings.Contains(warn.String(), "SPEC-044 CDT-829 AC1") {
		t.Errorf("the warning does not cite the AC: %s", warn.String())
	}
}

// CDT-829 AC7: a launch that never answers undoes itself — no socket file and
// no run directory are left behind for a later scan to meet twice.
func TestLaunchFailureLeavesNoStaleShim(t *testing.T) {
	sr, _ := fakeSystemdRun(t)
	root := t.TempDir()
	t.Setenv("DEVTEAM_MROOT", root)
	l := &Launcher{Bin: shimBinPath, SystemdRun: sr, Warn: io.Discard,
		Dial: func(string, time.Duration) (*Client, error) {
			return nil, errors.New("the shim never answered")
		}}
	if _, err := l.Launch(Spec{RunID: "CDT-829.dead", Command: "/bin/true"}); err == nil {
		t.Fatalf("Launch answered no error")
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "runs", "shim", "CDT-829.dead")); !os.IsNotExist(err) {
		t.Errorf("the failed launch left its run directory behind: %v", err)
	}
}

// CDT-829 AC7: the run store's per-run directory keeps its private mode.
func TestRunDirIsPrivate(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DEVTEAM_MROOT", root)
	dir, err := MakeRunDir("CDT-829.mode")
	if err != nil {
		t.Fatalf("MakeRunDir: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("run dir mode = %o, want 0700", info.Mode().Perm())
	}
	RemoveRunDir("CDT-829.mode")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("RemoveRunDir left %s", dir)
	}
}

// CDT-829 AC2: a restarted chiefd reattaches every stream of the run. The shim
// learns that its client left by reading the stream connection — a client writes
// nothing on a stream, so the EOF of that read is the departure. A shim that
// learns only from a failed write keeps the slot of a stream that carries no
// traffic, and the new chiefd never gets that stream: the run cannot be adopted.
func TestStreamSlotFreesWhenTheClientLeaves(t *testing.T) {
	path := startShim(t, Spec{RunID: "run-quiet",
		Command: "/bin/sh", Args: []string{"-c", "echo out; sleep 6"}})
	c := dialPath(t, path)
	out, err := c.Attach(streamStdout)
	if err != nil {
		t.Fatalf("attach stdout: %v", err)
	}
	readAllWithin(t, out.Conn, "out", 5*time.Second)
	quiet, err := c.Attach(streamStderr)
	if err != nil {
		t.Fatalf("attach the runner's silent stderr: %v", err)
	}
	_ = out.Close()
	_ = quiet.Close()
	if rep, err := c.Status(); err != nil || !rep.Running {
		t.Fatalf("the runner exited early: %+v (err %v)", rep, err)
	}

	// Both slots are free again while the runner still lives, which is what the
	// reattach of a restarted chiefd needs: the runner's own exit closes every
	// stream, and a pass earned that way proves nothing. The bound is the
	// retry's deadline, kept inside the runner's life.
	for _, name := range []string{streamStdout, streamStderr} {
		deadline := time.Now().Add(2 * time.Second)
		for {
			s2, aerr := c.Attach(name)
			if aerr == nil {
				_ = s2.Close()
				if rep, serr := c.Status(); serr != nil || !rep.Running {
					t.Fatalf("the %s slot freed only with the runner: %+v (err %v)",
						name, rep, serr)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the %s stream stayed attached to the departed client: %v (AC2)",
					name, aerr)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// CDT-829 AC2: the detach re-arms the gap buffer at once. The line the runner
// writes after the client leaves is the head of the next replay — the shim must
// not lose it in the queue of the client that just went.
func TestStreamDetachRearmsTheGapAtOnce(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "gap")
	path := startShim(t, Spec{RunID: "run-detach", Command: "/bin/sh",
		Args: []string{"-c", "echo first; sleep 0.6; echo second; touch " + marker + "; sleep 3"}})
	c := dialPath(t, path)
	s, err := c.Attach(streamStdout)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	readAllWithin(t, s.Conn, "first", 5*time.Second)
	// The chiefd gap starts here. The marker is touched after the echo, so the
	// shim has read that line off the runner's pipe by the time it appears.
	_ = s.Close()
	waitForFile(t, marker, 5*time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for {
		s2, aerr := c.Attach(streamStdout)
		if aerr == nil {
			got := readAllWithin(t, s2.Conn, "second", 5*time.Second)
			replayed := s2.Replayed
			_ = s2.Close()
			if replayed == 0 {
				t.Fatalf("the reattach replays %d buffered bytes: the line the runner wrote "+
					"after the client left is lost (AC2)", replayed)
			}
			if !strings.Contains(got, "second") {
				t.Errorf("the reattached stream = %q, want the line written in the gap (AC2)", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reattach: %v", aerr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// foldConn is a stream connection a test owns: writes are recorded and reads
// answer EOF at once, so a stream leg runs to its end without a socket.
type foldConn struct {
	// The stream legs touch only Read, Write and Close; the rest of the
	// interface is here to satisfy net.Conn.
	net.Conn
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *foldConn) Read([]byte) (int, error) { return 0, io.EOF }

func (c *foldConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(b)
}

func (c *foldConn) Close() error { return nil }

func (c *foldConn) Bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.buf.Bytes()...)
}

// behindStream is the state of an attached client that fell behind: conn holds
// the slot, and the live queue holds the chunks published after the one the
// writer leg holds.
func behindStream(queued ...string) (*server, *stream, *foldConn) {
	s := &server{cfg: Config{Spec: Spec{RunID: "run-fold"}}}
	st := &stream{name: streamStdout, ch: make(chan []byte, liveQueue)}
	conn := &foldConn{}
	st.conn = conn
	for _, q := range queued {
		st.ch <- []byte(q)
	}
	s.streams = map[string]*stream{streamStdout: st}
	return s, st, conn
}

// splitStreamFrame reads the attach reply off a recorded stream and hands back
// the replay bytes that follow it.
func splitStreamFrame(t *testing.T, raw []byte) (Reply, string) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	var rep Reply
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("decode the attach reply of %q: %v", raw, err)
	}
	tail, err := io.ReadAll(dec.Buffered())
	if err != nil {
		t.Fatal(err)
	}
	// The decoder leaves the reply frame's terminating newline in its buffer;
	// everything after it is the replay.
	return rep, strings.TrimPrefix(string(tail), "\n")
}

// CDT-829 AC2: the fold of a detach. Whichever leg wins, the gap must hold every
// byte the client never got, in the runner's order, ahead of everything published
// after the detach: the reattach replays the gap, so a byte lost here is a byte
// lost from the turn, and an inverted pair is an out-of-order turn.
func TestDetachFoldsTheUndeliveredQueueIntoTheGap(t *testing.T) {
	const head = "HEAD\n"             // the chunk the writer leg holds
	const queued = "Q1\nQ2\n"         // published after it, never delivered
	const post = "POST\n"             // published after the detach
	const want = head + queued + post // the replay the next client must see
	for _, tc := range []struct {
		name string
		// detach runs the leg that wins the detach, holding head.
		detach func(st *stream, conn *foldConn, head []byte)
	}{
		// The write to the client failed: the write leg is the winner and folds
		// the chunk it holds ahead of the queue it drains.
		{"the write failure wins", func(st *stream, conn *foldConn, head []byte) {
			st.detachIntoGap(conn, head)
		}},
		// The client's connection reached EOF: the read leg clears the slot and
		// folds the queue; the writer leg wakes on the closed connection holding
		// its own chunk and folds it ahead of them.
		{"the client EOF wins", func(st *stream, conn *foldConn, head []byte) {
			st.detach(conn)
			st.detachIntoGap(conn, head)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, conn := behindStream("Q1\n", "Q2\n")
			tc.detach(st, conn, []byte(head))
			// The slot is free, so publishing buffers into the gap again.
			s.publish(streamStdout)([]byte(post))
			if got := string(st.gap); got != want {
				t.Fatalf("the gap after %s = %q, want %q: the detach lost or reordered "+
					"the bytes the client never got (AC2)", tc.name, got, want)
			}

			// The reattach replays exactly the gap: stream() answers with its
			// size and hands the bytes over before any live byte.
			reattached := &foldConn{}
			s.stream(reattached, json.NewEncoder(reattached), streamStdout)
			rep, replayed := splitStreamFrame(t, reattached.Bytes())
			if !rep.OK {
				t.Fatalf("the reattach refused: %+v", rep)
			}
			if rep.Replayed != len(want) {
				t.Fatalf("the reattach replays %d bytes, want %d (%q)",
					rep.Replayed, len(want), want)
			}
			if replayed != want {
				t.Fatalf("the reattach replays %q, want %q in the runner's order (AC2)",
					replayed, want)
			}
		})
	}
}

// startShimConfig serves one shim from a full Config and answers its socket
// path once the shim is ready: testutil.StartShimServe is the one shim-serve
// lifecycle of the socket fixtures, so the ready event is Serve's started line
// (the socket is bound, the runner is spawned, and the accept loop runs) and a
// Serve that dies on the way there is named, never polled to a deadline
// (SPEC-060 CDT-891 AC3). The verb tests that need a reader (SPEC-054 AC4's
// boundary report) ride it.
func startShimConfig(t *testing.T, cfg Config) string {
	t.Helper()
	path := filepath.Join(testutil.SocketRoot(t, "shim.sock"), "shim.sock")
	cfg.SocketPath = path
	res := testutil.StartShimServe(t, path, StartedLog, cfg.Logf,
		func(ctx context.Context, logf func(string, ...any)) error {
			cfg.Logf = logf
			return Serve(ctx, cfg)
		})
	t.Cleanup(func() {
		_ = os.RemoveAll(filepath.Dir(path))
		<-res.Done
		if err := res.Err; err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Logf("shim serve: %v", err)
		}
	})
	return path
}

// AC4 (SPEC-054): the boundary report. Suspend asks the runner what its session
// carries that `session/load` cannot restore, and the shim answers with every
// item by its own name.
func TestBlockersVerbReportsTheBoundaryItems(t *testing.T) {
	path := startShimConfig(t, Config{Spec: Spec{
		RunID: "CDT-834", Command: "sh", Args: []string{"-c", "sleep 30"},
	}, Logf: func(string, ...any) {}, Blockers: func() ([]journal.Blocker, bool) {
		return []journal.Blocker{
			{Kind: journal.BlockerSubagent, Name: "ic5-impl"},
			{Kind: journal.BlockerShell, Name: "npm test"},
		}, true
	}})
	rep, err := dialPath(t, path).Blockers()
	if err != nil {
		t.Fatalf("blockers: %v", err)
	}
	if !rep.Observed {
		t.Error("the report answers unobserved with a reader wired")
	}
	if len(rep.Blockers) != 2 {
		t.Fatalf("the report names %d items, want 2: %+v", len(rep.Blockers), rep.Blockers)
	}
	want := []journal.Blocker{
		{Kind: journal.BlockerSubagent, Name: "ic5-impl"},
		{Kind: journal.BlockerShell, Name: "npm test"},
	}
	for i := range want {
		if rep.Blockers[i] != want[i] {
			t.Errorf("blocker %d = %+v, want %+v", i, rep.Blockers[i], want[i])
		}
	}
}

// AC4/D4 (SPEC-054): a host whose boundary exposes no reading gets the vacuous
// answer — an observed report of nothing — never a refusal and never a guess.
func TestBlockersVerbIsVacuousWithNoReader(t *testing.T) {
	path := startShimConfig(t, Config{Spec: Spec{
		RunID: "CDT-834", Command: "sh", Args: []string{"-c", "sleep 30"},
	}, Logf: func(string, ...any) {}})
	rep, err := dialPath(t, path).Blockers()
	if err != nil {
		t.Fatalf("blockers: %v", err)
	}
	if rep.Observed {
		t.Error("a shim with no reader reports a boundary reading it cannot take (D4)")
	}
	if len(rep.Blockers) != 0 {
		t.Errorf("a shim with no reader names %d items, want none: %+v",
			len(rep.Blockers), rep.Blockers)
	}
}

// ---------------------------------------------------------------------------
// SPEC-061 AC3 — the scope ends with the run, and a loaded same-name scope is
// a named refusal. The pins ride injected scope readings (red/green on the
// pre-fix tree: the seams, the kill, and the refusal do not exist there) and
// need no systemd manager.

// scopeSeams is the trio of scope-reading seams; swapScopeSeams installs a
// replacement set for one test and restores the suite defaults on cleanup.
type scopeSeams struct {
	self  func() (string, bool)
	procs func(string) ([]int, error)
	kill  func(int, syscall.Signal) error
}

func swapScopeSeams(t *testing.T, replace func(*scopeSeams)) {
	t.Helper()
	saved := scopeSeams{scopeSelfCgroup, scopeProcsOf, scopeKillProcess}
	current := saved
	replace(&current)
	scopeSelfCgroup, scopeProcsOf, scopeKillProcess = current.self, current.procs, current.kill
	t.Cleanup(func() {
		scopeSelfCgroup, scopeProcsOf, scopeKillProcess = saved.self, saved.procs, saved.kill
	})
}

// injectScopeKill pins the three scope-end seams for one test: the self-cgroup
// reading answers rel, the cgroup's cgroup.procs answer pids, and the kill
// records the pids it receives. The suite default (an inert self reading) is
// restored on cleanup.
func injectScopeKill(t *testing.T, rel string, pids []int) *[]int {
	t.Helper()
	var killed []int
	swapScopeSeams(t, func(s *scopeSeams) {
		s.self = func() (string, bool) { return rel, rel != "" }
		s.procs = func(string) ([]int, error) { return pids, nil }
		s.kill = func(pid int, sig syscall.Signal) error {
			if sig == syscall.SIGKILL {
				killed = append(killed, pid)
			}
			return nil
		}
	})
	return &killed
}

// AC3: the shim's exit kills every process still in its own scope cgroup —
// including this process's own pid never (the shim exits by itself) — so the
// transient scope unloads with the run.
func TestShimExitKillsTheScopeLeftovers(t *testing.T) {
	sock := filepath.Join(testutil.SocketRoot(t, "shim.sock"), "shim.sock")
	const unit = "dev-team-shim-CDT-887.scopekill"
	rel := "/user.slice/user-2000.slice/user@2000.service/user.slice/" + unit + ".scope"
	killed := injectScopeKill(t, rel, []int{4242, os.Getpid(), 4343})
	if err := Serve(context.Background(), Config{Spec: Spec{
		RunID: "CDT-887.scopekill", ScopeUnit: unit,
		Command: "/bin/sh", Args: []string{"-c", "true"},
	}, SocketPath: sock, Logf: func(string, ...any) {}}); err != nil {
		t.Fatalf("serve: %v", err)
	}
	got := map[int]bool{}
	for _, p := range *killed {
		got[p] = true
	}
	if !got[4242] || !got[4343] {
		t.Fatalf("the scope exit killed %v, want the two leftovers 4242 and 4343 (AC3)",
			*killed)
	}
	if got[os.Getpid()] {
		t.Fatal("the scope-end kill signalled the shim's own pid")
	}
}

// AC3's gate: the kill reaches ONLY the shim's own scope. When the process's
// own cgroup is not the launch spec's scope — the direct-serve test shape, a
// shim exec'd by a test binary inside a session scope — nothing is killed.
func TestShimExitKillsNothingOutsideItsOwnScope(t *testing.T) {
	sock := filepath.Join(testutil.SocketRoot(t, "shim.sock"), "shim.sock")
	const unit = "dev-team-shim-CDT-887.foreign"
	killed := injectScopeKill(t,
		"/user.slice/user-2000.slice/user@2000.service/app.slice/app-org.kde.konsole.scope",
		[]int{9999})
	if err := Serve(context.Background(), Config{Spec: Spec{
		RunID: "CDT-887.foreign", ScopeUnit: unit,
		Command: "/bin/sh", Args: []string{"-c", "true"},
	}, SocketPath: sock, Logf: func(string, ...any) {}}); err != nil {
		t.Fatalf("serve: %v", err)
	}
	if len(*killed) != 0 {
		t.Fatalf("a shim outside its spec's scope killed %v, want nothing killed", *killed)
	}
}

// AC3's inert shapes: no scope unit (the AC1 child-spawn host) and no cgroup
// v2 reading (this suite's default) kill nothing and read nothing.
func TestScopeEndIsInertWithoutAScope(t *testing.T) {
	reads, killed := 0, 0
	swapScopeSeams(t, func(s *scopeSeams) {
		s.self = func() (string, bool) { reads++; return "", false }
		s.procs = func(string) ([]int, error) { reads++; return []int{9999}, nil }
		s.kill = func(int, syscall.Signal) error { killed++; return nil }
	})
	killScopeLeftovers("", func(string, ...any) {})
	if reads != 0 || killed != 0 {
		t.Fatalf("no scope unit read %d killed %d, want a no-op", reads, killed)
	}
	killScopeLeftovers("dev-team-shim-CDT-887.nocg", func(string, ...any) {})
	if reads != 1 || killed != 0 {
		t.Fatalf("no v2 reading read %d killed %d, want the self read only", reads, killed)
	}
}

// AC4 launcher half: a same-name scope still loaded before the launch is a
// named refusal — the unit and every leftover process (pid and argv) — and
// the launch is not re-attempted within the same call: one scope read, no
// systemd-run, and the run dir is undone.
func TestLaunchRefusesALoadedScopeNamingTheLeftovers(t *testing.T) {
	sr, argvFile := fakeSystemdRun(t)
	t.Setenv("DEVTEAM_MROOT", shortMROOT(t))
	calls := 0
	l := &Launcher{Bin: shimBinPath, SystemdRun: sr, Warn: io.Discard,
		ScopeState: func(string) ([]ScopeProcess, bool) {
			calls++
			return []ScopeProcess{
				{PID: 4242, Argv: []string{"/tmp/chief-needs.ABCD/chiefd",
					"-addr", "127.0.0.1:23000", "-db", "/tmp/chief-needs.ABCD/journal.db"}},
				{PID: 4343, Argv: []string{"sh", "-c", "read a; read b; sleep 30"}},
			}, true
		}}
	_, err := l.Launch(Spec{RunID: "CDT-887.loaded", Command: "/bin/sh",
		Args: []string{"-c", "sleep 30"}})
	if !errors.Is(err, ErrScopeLoaded) {
		t.Fatalf("launch err = %v, want ErrScopeLoaded (AC4)", err)
	}
	for _, want := range []string{"dev-team-shim-CDT-887.loaded-", "pid 4242",
		"chief-needs.ABCD/chiefd", "pid 4343", "read a; read b; sleep 30"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal names neither %q:\n%v", want, err)
		}
	}
	if calls != 1 {
		t.Errorf("the scope was read %d times, want the one refusal with no re-attempt", calls)
	}
	if raw, err := os.ReadFile(argvFile); err == nil &&
		strings.Contains(string(raw), "dev-team-shim-CDT-887.loaded") {
		t.Errorf("systemd-run ran for the refused launch:\n%s", raw)
	}
	if dir, err := RunDir("CDT-887.loaded"); err == nil {
		if _, statErr := os.Stat(dir); statErr == nil {
			t.Errorf("the refused launch left its run dir %s behind", dir)
		}
	}
}

// The refusal is not raised when the scope is not loaded: the launch runs
// with the reading answering not-loaded (the shape every host without the
// unit takes).
func TestLaunchRunsWhenTheScopeIsNotLoaded(t *testing.T) {
	sr, _ := fakeSystemdRun(t)
	t.Setenv("DEVTEAM_MROOT", shortMROOT(t))
	l := &Launcher{Bin: shimBinPath, SystemdRun: sr, Warn: io.Discard,
		ScopeState: func(string) ([]ScopeProcess, bool) { return nil, false }}
	c, err := l.Launch(Spec{RunID: "CDT-887.clean", Command: "/bin/sh",
		Args: []string{"-c", "echo clean; sleep 30"}})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	defer func() { _, _ = c.Stop(time.Second) }()
}

// The production reading (scopeStateFromCgroup, no injected ScopeState) finds
// the loaded scope at the live layout on this box:
// user.slice/user-<uid>.slice/user@<uid>.service/app.slice/<unit>.scope.
// cgroupRoot is redirected at a temp tree; no systemd manager is needed. The
// pre-fix tree has no scopeStateFromCgroup, so this is a red/green pin.
func TestScopeStateFromCgroupReadsTheLiveAppSliceLayout(t *testing.T) {
	root := t.TempDir()
	restore := cgroupRoot
	cgroupRoot = root
	t.Cleanup(func() { cgroupRoot = restore })

	unit := "dev-team-shim-CDT-887-live"
	uid := strconv.Itoa(os.Getuid())
	dir := filepath.Join(root, "user.slice", "user-"+uid+".slice",
		"user@"+uid+".service", "app.slice", unit+".scope")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	self := strconv.Itoa(os.Getpid())
	if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"),
		[]byte(self+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	procs, loaded := scopeStateFromCgroup(unit)
	if !loaded {
		t.Fatalf("the app.slice layout at %s read as not-loaded", dir)
	}
	if len(procs) != 1 || procs[0].PID != os.Getpid() {
		t.Fatalf("the reading answered %+v, want this pid alone", procs)
	}
	if _, loaded := scopeStateFromCgroup(unit + "-absent"); loaded {
		t.Fatal("a unit with no scope dir read as loaded")
	}
	if _, loaded := scopeStateFromCgroup("evil/../name"); loaded {
		t.Fatal("a unit name carrying a path separator read as loaded")
	}
}
