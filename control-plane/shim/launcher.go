package shim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// UnitPrefixDefault is the systemd scope-name prefix: a live scope is
// greppable by run id (`systemctl --user list-units 'dev-team-shim-*'`).
const UnitPrefixDefault = "dev-team-shim"

// probeBound bounds the one availability probe of systemd-run.
const probeBound = 10 * time.Second

// ErrNoScope is the AC1 condition: this host answers no
// `systemd-run --user --scope`, so a run cannot leave chiefd's cgroup and the
// caller spawns the runner as its own child instead.
var ErrNoScope = errors.New("shim: systemd-run --user --scope is unavailable")

// Launcher starts one run's shim detached from this process, in its own
// transient systemd scope (SPEC-044 CDT-829 AC1). It is the shape containerd
// uses for containerd-shim: the launcher's child becomes the scope's process
// and outlives the launcher.
type Launcher struct {
	// Bin is the chief-shim binary. Empty selects the binary beside this
	// executable (the install layout: %h/.local/bin).
	Bin string
	// SystemdRun is the resolved systemd-run path. Empty resolves on PATH
	// through LookPath.
	SystemdRun string
	// UnitPrefix scopes the transient scope names.
	UnitPrefix string
	// Warn is where the AC1 fallback warning is written once; nil means
	// os.Stderr.
	Warn io.Writer
	// LookPath is the resolution seam, injected by tests.
	LookPath func(string) (string, error)
	// Dial is the handshake seam, injected by tests.
	Dial func(runID string, bound time.Duration) (*Client, error)

	probeOnce sync.Once
	probeOK   bool
	probeWhy  string
	warnOnce  sync.Once
}

// Available reports whether this host can run a shim at all, and why not
// (SPEC-044 CDT-829 AC1). The answer is probed once and cached: the probe execs
// a throwaway scope. A host that answers no runs today's child spawn and the
// AC5 fallback on the next restart.
func (l *Launcher) Available() (bool, string) {
	l.probeOnce.Do(func() {
		if _, err := l.shimBin(); err != nil {
			l.probeWhy = err.Error()
			return
		}
		sr, err := l.systemdRun()
		if err != nil {
			l.probeWhy = err.Error()
			return
		}
		unit := fmt.Sprintf("%s-probe-%d", l.prefix(), os.Getpid())
		ctx, cancel := context.WithTimeout(context.Background(), probeBound)
		defer cancel()
		cmd := exec.CommandContext(ctx, sr, "--user", "--scope", "--unit="+unit,
			"/bin/true")
		cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
		if err := cmd.Run(); err != nil {
			l.probeWhy = fmt.Sprintf("%s --user --scope failed: %v", sr, err)
			return
		}
		l.probeOK = true
	})
	return l.probeOK, l.probeWhy
}

// Launch starts one run's shim and returns its connected client.
//
// The launch argv is `systemd-run --user --scope --unit=<unit> -- <bin> serve`:
// systemd-run forks the shim into the new scope's cgroup, so a
// KillMode=control-group of chiefd's unit cannot reach it. The spec travels on
// the shim's stdin pipe — never argv, never a file — because it carries the
// run's environment (AC7).
func (l *Launcher) Launch(spec Spec) (*Client, error) {
	if spec.RunID == "" || spec.Command == "" {
		return nil, fmt.Errorf("%w: a launch needs a run id and a runner command", ErrInvalid)
	}
	if ok, why := l.Available(); !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoScope, why)
	}
	// The socket path limit is per run: a deep record root cannot bind a unix
	// socket, which is the same AC1 condition as a host with no scope.
	if fits, why := SocketPathFits(spec.RunID); !fits {
		return nil, fmt.Errorf("%w: %s", ErrNoScope, why)
	}
	sr, err := l.systemdRun()
	if err != nil {
		return nil, err
	}
	bin, err := l.shimBin()
	if err != nil {
		return nil, err
	}
	if _, err := MakeRunDir(spec.RunID); err != nil {
		return nil, err
	}
	spec.ScopeUnit = l.scopeName(spec.RunID)
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("shim: spec: %w", err)
	}
	cmd := exec.Command(sr, "--user", "--scope", "--unit="+spec.ScopeUnit, "--", bin, "serve")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// The shim logs to its stderr (cmd/chief-shim's serve), and Config.Logf
	// documents that writer as the shim's sink. Inheriting this process's
	// stderr is what makes it one: under a unit the lines land in journald, so
	// the shim's own exit line — "runner pid N exited (<cause>)" — is readable
	// after a run loses its runner. Discarding it leaves a lost runner with no
	// account of why (SPEC-044 CDT-840 AC1).
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		l.fail(spec.RunID)
		return nil, fmt.Errorf("shim: spec pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		l.fail(spec.RunID)
		return nil, fmt.Errorf("shim: launch %s: %w", bin, err)
	}
	// Check-then-act: the socket appears only if the shim came up, so a failed
	// handshake undoes the launch — the scope's process is killed, the run
	// directory and its socket are removed, and the caller gets the error.
	if _, err := stdin.Write(append(raw, '\n')); err != nil {
		_ = stdin.Close()
		l.kill(cmd)
		l.fail(spec.RunID)
		return nil, fmt.Errorf("shim: spec write: %w", err)
	}
	_ = stdin.Close()
	go func() { _, _ = cmd.Process.Wait() }()
	dial := l.Dial
	if dial == nil {
		dial = DialBound
	}
	client, err := dial(spec.RunID, dialBound)
	if err != nil {
		l.kill(cmd)
		l.fail(spec.RunID)
		return nil, err
	}
	if _, err := client.Status(); err != nil {
		_ = client.Close()
		l.kill(cmd)
		l.fail(spec.RunID)
		return nil, err
	}
	return client, nil
}

// WarnNoScope writes AC1's one warning: the host cannot scope a runner, so the
// run rides chiefd's cgroup and takes the AC5 fallback on the next restart. One
// line per process, never one per spawn.
func (l *Launcher) WarnNoScope(why string) {
	l.warnOnce.Do(func() {
		w := l.Warn
		if w == nil {
			w = os.Stderr
		}
		fmt.Fprintf(w, "warning: chief-shim is unavailable, so runs ride chiefd's cgroup "+
			"and take the takeover re-spawn on a restart (SPEC-044 CDT-829 AC1): %s\n", why)
	})
}

func (l *Launcher) fail(runID string) { RemoveRunDir(runID) }

func (l *Launcher) kill(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func (l *Launcher) prefix() string {
	if l.UnitPrefix == "" {
		return UnitPrefixDefault
	}
	return l.UnitPrefix
}

// scopeName is the transient scope unit of one run. The launcher pid keeps the
// name unique when a run is re-spawned: systemd refuses a second unit of the
// same active name.
func (l *Launcher) scopeName(runID string) string {
	return fmt.Sprintf("%s-%s-%d", l.prefix(), runID, os.Getpid())
}

func (l *Launcher) systemdRun() (string, error) {
	if l.SystemdRun != "" {
		if _, err := os.Stat(l.SystemdRun); err != nil {
			return "", fmt.Errorf("shim: no systemd-run at %s: %w", l.SystemdRun, err)
		}
		return l.SystemdRun, nil
	}
	look := l.LookPath
	if look == nil {
		look = exec.LookPath
	}
	p, err := look("systemd-run")
	if err != nil {
		return "", fmt.Errorf("shim: no systemd-run on PATH: %w", err)
	}
	return p, nil
}

// EnvShimBin overrides the chief-shim binary path, the $DEVTEAM_RUNNER
// per-invocation override shape.
const EnvShimBin = "DEVTEAM_CHIEF_SHIM"

// shimBin resolves the chief-shim binary: $DEVTEAM_CHIEF_SHIM, else the binary
// beside this executable (the install writes chiefd and chief-shim into the
// same directory, %h/.local/bin).
func (l *Launcher) shimBin() (string, error) {
	if l.Bin != "" {
		if _, err := os.Stat(l.Bin); err != nil {
			return "", fmt.Errorf("shim: no chief-shim at %s: %w", l.Bin, err)
		}
		return l.Bin, nil
	}
	if env := strings.TrimSpace(os.Getenv(EnvShimBin)); env != "" {
		if _, err := os.Stat(env); err != nil {
			return "", fmt.Errorf("shim: no chief-shim at $%s: %w", EnvShimBin, err)
		}
		return env, nil
	}
	exe, err := os.Executable()
	if err == nil {
		p := filepath.Join(filepath.Dir(exe), "chief-shim")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("shim: no chief-shim binary: set $%s or install chief-shim "+
		"beside chiefd (this executable is %q)", EnvShimBin, exe)
}
