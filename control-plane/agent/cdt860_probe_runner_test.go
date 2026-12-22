package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// SPEC-044 ### CDT-860 AC4: the runner probe. chiefd's reconciliation asks one
// question of one run — is the runner the pidfile recorded still alive — and
// the answer is the closed three-state set: alive, dead, unknown. An unknown
// answer is never a dead one: the ladder acts only on a proven dead runner.
// The fixtures are a temp record root, one real dead pid, and one live child.

// cdt860ProbeRoot points the pidfile path at a temp root.
func cdt860ProbeRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("DEVTEAM_MROOT", root)
	return root
}

// cdt860PidFile writes one run's pidfile record in the agent package's own
// shape.
func cdt860PidFile(t *testing.T, root, runID string, body string) string {
	t.Helper()
	path := filepath.Join(root, ".claude", "runs", "agent", runID+".pid")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// cdt860DeadPID answers a pid this test started and waited for, so the kernel
// has reaped it and the probe's own liveness answer is the closed dead one.
func cdt860DeadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Skipf("no /bin/true to start: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Logf("the dead child exited with %v", err)
	}
	return cmd.Process.Pid
}

// The three answers, the container clause, and the unreadable record.
func TestProbeRunnerAnswersTheRecordedRunner(t *testing.T) {
	t.Run("a live runner is alive", func(t *testing.T) {
		root := cdt860ProbeRoot(t)
		cmd := exec.Command("sleep", "30")
		if err := cmd.Start(); err != nil {
			t.Skipf("no /bin/sleep to start: %v", err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		})
		cdt860PidFile(t, root, "CDT-860-ALIVE",
			`{"runner_pid":`+strconv.Itoa(cmd.Process.Pid)+
				`,"supervisor_pid":1,"started_unix":1766232000,"runner_type":"native"}`)
		rec := ProbeRunner("CDT-860-ALIVE")
		if rec.State != ProcessAlive || rec.PID != cmd.Process.Pid {
			t.Errorf("the probe = %+v, want the live runner", rec)
		}
		if rec.Reason != "" {
			t.Errorf("a live runner named a reason: %q", rec.Reason)
		}
	})

	t.Run("a dead runner is dead", func(t *testing.T) {
		root := cdt860ProbeRoot(t)
		dead := cdt860DeadPID(t)
		cdt860PidFile(t, root, "CDT-860-DEAD",
			`{"runner_pid":`+strconv.Itoa(dead)+
				`,"supervisor_pid":1,"started_unix":1766232000,"runner_type":"native"}`)
		rec := ProbeRunner("CDT-860-DEAD")
		if rec.State != ProcessDead || rec.PID != dead {
			t.Errorf("the probe = %+v, want the dead runner", rec)
		}
	})

	t.Run("a container run answers its container", func(t *testing.T) {
		root := cdt860ProbeRoot(t)
		dead := cdt860DeadPID(t)
		cdt860PidFile(t, root, "CDT-860-CONTAINER",
			`{"runner_pid":`+strconv.Itoa(dead)+
				`,"supervisor_pid":1,"started_unix":1766232000,`+
				`"runner_type":"container","container":"chiefd-run-42"}`)
		rec := ProbeRunner("CDT-860-CONTAINER")
		if rec.Container != "chiefd-run-42" {
			t.Errorf("the probe = %+v, want the container named", rec)
		}
	})

	t.Run("no pidfile is unknown", func(t *testing.T) {
		root := cdt860ProbeRoot(t)
		_ = root
		rec := ProbeRunner("CDT-860-NOPID")
		if rec.State != ProcessUnknown {
			t.Errorf("the probe = %+v, want the no-record answer", rec)
		}
		if rec.Reason == "" {
			t.Error("the no-record answer named no reason")
		}
	})

	t.Run("a record with no runner pid is unknown", func(t *testing.T) {
		root := cdt860ProbeRoot(t)
		cdt860PidFile(t, root, "CDT-860-NOPID2",
			`{"supervisor_pid":1,"started_unix":1766232000}`)
		rec := ProbeRunner("CDT-860-NOPID2")
		if rec.State != ProcessUnknown || rec.Reason == "" {
			t.Errorf("the probe = %+v, want the no-pid answer with its reason", rec)
		}
	})

	t.Run("an unreadable record is unknown", func(t *testing.T) {
		root := cdt860ProbeRoot(t)
		path := cdt860PidFile(t, root, "CDT-860-JUNK", "not json at all\n")
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
		rec := ProbeRunner("CDT-860-JUNK")
		if rec.State != ProcessUnknown || rec.Reason == "" {
			t.Errorf("the probe = %+v, want the unreadable answer with its reason", rec)
		}
	})

	t.Run("a dead supervisor with a live runner is alive", func(t *testing.T) {
		// The probe is the runner's liveness and nothing else: the supervisor
		// heartbeat and the lease owner name a process the reconciliation must
		// never probe (SPEC-044 ### CDT-860 AC4).
		root := cdt860ProbeRoot(t)
		cmd := exec.Command("sleep", "30")
		if err := cmd.Start(); err != nil {
			t.Skipf("no /bin/sleep to start: %v", err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		})
		cdt860PidFile(t, root, "CDT-860-SUP",
			`{"runner_pid":`+strconv.Itoa(cmd.Process.Pid)+
				`,"supervisor_pid":`+strconv.Itoa(cdt860DeadPID(t))+
				`,"started_unix":1766232000,"runner_type":"native"}`)
		if rec := ProbeRunner("CDT-860-SUP"); rec.State != ProcessAlive {
			t.Errorf("the probe = %+v, want the runner's own answer", rec)
		}
	})
}
