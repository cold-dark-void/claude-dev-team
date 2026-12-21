package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The native runner is a process on the node's own OS: it spawns the host
// CLI, tracks the PID, steers through the child's stdin, and stops with
// SIGTERM then SIGKILL after the grace. No Docker anywhere — these tests run
// plain host-CLI children.
func TestNativeRunnerStartsTracksAndSteers(t *testing.T) {
	out := filepath.Join(t.TempDir(), "steered.txt")
	t.Setenv("CDT644_TEST_STEER_OUT", out)
	p, err := Native{Stdout: io.Discard, Stderr: io.Discard}.Start(Spec{
		Command: "sh",
		Args:    []string{"-c", `read l; printf '%s' "$l" > "$CDT644_TEST_STEER_OUT"`},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if p.PID() <= 0 {
		t.Fatalf("pid = %d, want a tracked process id", p.PID())
	}
	msg := "steer-me-at-the-boundary"
	if err := p.Steer(msg); err != nil {
		t.Fatalf("steer: %v", err)
	}
	// The child exits once it has read one line and written it out, so Done
	// is the delivery proof.
	select {
	case err := <-p.Done():
		if err != nil {
			t.Fatalf("child wait: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit")
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("steered output: %v", err)
	}
	if string(raw) != msg {
		t.Errorf("steered message = %q, want %q", raw, msg)
	}
}

// AC: stop is SIGTERM, then SIGKILL after a grace.
func TestNativeRunnerStopIsTermThenKill(t *testing.T) {
	cases := []struct {
		name  string
		grace time.Duration
		want  syscall.Signal
	}{
		{"grace gives SIGTERM room", 2 * time.Second, syscall.SIGTERM},
		{"zero grace escalates to SIGKILL", 0, syscall.SIGKILL},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			p, err := Native{Stdout: io.Discard, Stderr: io.Discard}.Start(Spec{
				Command: "sh",
				Args:    []string{"-c", "sleep 30"},
			})
			if err != nil {
				t.Fatalf("start: %v", err)
			}
			done := make(chan error, 1)
			go func() { done <- p.Stop(tc.grace) }()
			select {
			case err := <-done:
				var ee *exec.ExitError
				if err == nil || !errors.As(err, &ee) {
					t.Fatalf("Stop err = %v, want an exit-status error", err)
				}
				if got := exitSignal(err); got != tc.want {
					t.Errorf("died from signal %v, want %v", got, tc.want)
				}
			case <-time.After(tc.grace + 5*time.Second):
				t.Fatal("Stop did not return")
			}
		})
	}
}

// exitSignal reads the signal that ended a child, 0 when it exited by itself.
func exitSignal(err error) syscall.Signal {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return 0
	}
	status, ok := ee.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		return 0
	}
	return status.Signal()
}

// SPEC-061 AC1: a stop kills the runner's whole process group — the
// grandchild the host CLI spawned dies with it, not the direct child alone.
// Red on the pre-fix tree: Stop signalled only the direct child, so the
// `sleep` grandchild survived (the incident's 61 leaked chiefd servers and
// `sh -c read …` shells were exactly such survivors).
func TestNativeRunnerStopKillsTheProcessGroup(t *testing.T) {
	dir := t.TempDir()
	gc := filepath.Join(dir, "grandchild.pid")
	p, err := Native{Stdout: io.Discard, Stderr: io.Discard}.Start(Spec{
		Command: "sh",
		Args:    []string{"-c", "sleep 31 & printf '%s\\n' $! > " + gc + "; wait"},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	gpid := readRecordedPid(t, gc)
	if err := p.Stop(0); err != nil {
		// Stop's outcome is the child's wait result — the killed exit is the
		// success shape (TestNativeRunnerStopIsTermThenKill's contract).
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("stop: %v", err)
		}
	}
	assertPidDead(t, gpid, "the grandchild pid %d outlived Stop: the stop signalled the "+
		"direct child alone (SPEC-061 AC1)")
}

// SPEC-061 AC2 (TL note): the direct child's exit does not end the group.
// Stop of a child that exited by itself must still SIGKILL the surviving
// group: here the child records a grandchild's pid and exits 0, and only the
// group sweep reaches the orphaned grandchild. The grandchild ignores SIGTERM
// (the ignore disposition rides through exec), so Stop's SIGTERM cannot be
// what kills it — the test is red without the SIGKILL sweep.
func TestNativeRunnerStopSweepsTheGroupOfAnExitedChild(t *testing.T) {
	dir := t.TempDir()
	gc := filepath.Join(dir, "grandchild.pid")
	p, err := Native{Stdout: io.Discard, Stderr: io.Discard}.Start(Spec{
		Command: "sh",
		Args: []string{"-c", `sh -c 'trap "" TERM; printf "%s\n" $$ > "` + gc +
			`"; exec sleep 31' & exit 0`},
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	gpid := readRecordedPid(t, gc)
	// The child exits on its own; Stop answers its wait result (the clean
	// exit) — a signal-race variant answers the exit status. Both pass.
	if err := p.Stop(time.Second); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("stop: %v", err)
		}
	}
	assertPidDead(t, gpid, "the grandchild pid %d outlived Stop of its already-exited "+
		"parent: Stop returned on the child's exit without sweeping the group (SPEC-061 AC2)")
}

// readRecordedPid reads the one pid the fake host wrote to path, bounded.
func readRecordedPid(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if raw, err := os.ReadFile(path); err == nil {
			var pid int
			if _, err := fmt.Sscanf(strings.TrimSpace(string(raw)), "%d", &pid); err == nil && pid > 0 {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake host never recorded its grandchild pid")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// assertPidDead waits (bounded) for pid to die, killing it and failing on
// timeout. Every path out of the wait carries the deadline.
func assertPidDead(t *testing.T, pid int, failFormat string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf(failFormat, pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// AC: a spawn of nothing is refused, fail-closed.
func TestNativeRunnerRefusesEmptyCommand(t *testing.T) {
	var n Native
	if _, err := n.Start(Spec{}); err == nil {
		t.Fatal("start of an empty spec was accepted")
	}
}

// AC3 (SPEC-046): the budget-cap channel is per run, never process-wide. A
// parent that exported the caps — SPEC-033 exports them in the orchestrator's
// own environment — must not stamp a run that asked for none, while every
// other inherited entry keeps riding.
func TestChildEnvDropsInheritedCapKeysOnly(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"AUTOPILOT_WALLCLOCK_CAP=86400",
		"AUTOPILOT_ITERATION_CAP=99",
		"OPENAI_API_KEY=keep-me",
	}
	got := childEnv(base, []string{"AUTOPILOT_WALLCLOCK_CAP=7200"})

	want := []string{"PATH=/usr/bin", "OPENAI_API_KEY=keep-me", "AUTOPILOT_WALLCLOCK_CAP=7200"}
	if !slices.Equal(got, want) {
		t.Fatalf("child env = %q, want %q", got, want)
	}
}
