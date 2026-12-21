package shim

import (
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

// ErrScopeLoaded is the SPEC-061 AC3 refusal: the transient scope with the
// same unit name this launch is about to request is already loaded — a
// previous run's scope is still held by leftover processes — and systemd
// refuses a second unit of the same active name. The error names the unit and
// every leftover process (pid and argv), so the operator sees what holds the
// scope; the launch is refused, never re-attempted within the same call.
var ErrScopeLoaded = errors.New("shim: the run's scope unit is already loaded")

// ScopeProcess is one leftover process inside a loaded scope.
type ScopeProcess struct {
	PID  int
	Argv []string
}

// ScopeState is the pre-launch reading of a same-name scope: is the unit
// (without its `.scope` suffix) loaded at all, and which processes it holds.
// It is the seam the launcher checks before systemd-run; tests inject it,
// production reads the scope's own cgroup (scopeStateFromCgroup).
type ScopeState func(unit string) (procs []ScopeProcess, loaded bool)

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
	// ScopeState is the pre-launch reading of the same-name scope (SPEC-061
	// AC3), injected by tests. Nil is the production cgroup reading.
	ScopeState ScopeState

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
	// SPEC-061 AC3: a same-name scope still loaded is a named refusal, not a
	// silent loop. systemd refuses a second unit of the same active name; the
	// launcher reads the scope's own cgroup first and names the unit and each
	// leftover process, so the resume and the takeover report say what holds
	// the scope. The launch is not re-attempted within this call.
	if procs, loaded := l.scopeState(spec.ScopeUnit); loaded {
		// The refusal removes only a run dir this attempt owns. A live shim
		// of the same run answers on the socket — deleting its dir would
		// disconnect a running shim, so the dir stays (CDT-887 TL).
		if path, err := SocketPath(spec.RunID); err != nil || !socketLive(path) {
			l.fail(spec.RunID)
		}
		return nil, ScopeLoadedError(spec.ScopeUnit, procs)
	}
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

// scopeState answers the pre-launch reading of one unit: injected by the
// red/green pins, production is the scope's own cgroup.
func (l *Launcher) scopeState(unit string) ([]ScopeProcess, bool) {
	if l.ScopeState != nil {
		return l.ScopeState(unit)
	}
	return scopeStateFromCgroup(unit)
}

// ScopeLoadedError words the refusal: the unit and every leftover process
// (pid and argv), so the resume error and the takeover report line name what
// holds the scope (SPEC-061 AC3). Exported so the chief pins drive the real
// wording — a copy of the sentence here and a copy there drift apart.
// A scope torn down asynchronously (the AC3 scope-end kill, an orphan sweep)
// can still read loaded when the next launch lands: that launch is refused
// with this name, never re-attempted in the same call; systemd's teardown
// retires the unit and the next call launches.
func ScopeLoadedError(unit string, procs []ScopeProcess) error {
	var b strings.Builder
	for _, p := range procs {
		fmt.Fprintf(&b, "pid %d [%s]; ", p.PID, strings.Join(p.Argv, " "))
	}
	leftovers := strings.TrimSuffix(b.String(), " ")
	if leftovers == "" {
		leftovers = "the cgroup names no process"
	}
	return fmt.Errorf("%w: %s.scope is loaded with %d leftover process(es): %s "+
		"(SPEC-061 AC3) — the launch is refused, not re-attempted",
		ErrScopeLoaded, unit, len(procs), leftovers)
}

// scopeStateFromCgroup is the production ScopeState: the unit is loaded when
// its scope's cgroup exists on this host's cgroup v2 tree. A host with no v2
// reading, an unreadable tree, and a unit name that is not a plain unit all
// answer not-loaded — the pre-CDT-887 shape, never a false refusal.
func scopeStateFromCgroup(unit string) ([]ScopeProcess, bool) {
	if unit == "" || strings.ContainsAny(unit, `/\`) {
		return nil, false
	}
	scope := unit + ".scope"
	dir := ""
	for _, cand := range scopeCgroupCandidates(scope) {
		if _, err := os.Stat(filepath.Join(cand, "cgroup.procs")); err == nil {
			dir = cand
			break
		}
	}
	if dir == "" {
		return nil, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		// The unit unloaded between the stat and the read: not loaded.
		return nil, false
	}
	var out []ScopeProcess
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pid, err := strconv.Atoi(line)
		if err != nil {
			continue
		}
		out = append(out, ScopeProcess{PID: pid, Argv: procArgv(pid)})
	}
	return out, true
}

// scopeCgroupCandidates is where a `systemd-run --user --scope` unit's cgroup
// sits under the v2 tree. On this box the live layout is
// user.slice/user-<uid>.slice/user@<uid>.service/app.slice/<unit>.scope — the
// user manager files transient scopes under app.slice. The manager's own
// subdirs are globbed (the slice a scope lands in is the manager's business,
// systemd 254+ uses app.slice), then the manager's root and the mount root
// (a system-level launch) follow.
func scopeCgroupCandidates(scope string) []string {
	uid := strconv.Itoa(os.Getuid())
	user := filepath.Join(cgroupRoot, "user.slice", "user-"+uid+".slice",
		"user@"+uid+".service")
	cands := []string{filepath.Join(user, "app.slice", scope)}
	if subs, err := os.ReadDir(user); err == nil {
		for _, e := range subs {
			if e.IsDir() {
				cands = append(cands, filepath.Join(user, e.Name(), scope))
			}
		}
	}
	return append(cands,
		filepath.Join(user, "user.slice", scope),
		filepath.Join(user, scope),
		filepath.Join(cgroupRoot, scope))
}

// socketLive reports a listener answering on path: a shim of the same run is
// running and owns the run dir.
func socketLive(path string) bool {
	c, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// procArgv is one process's argv from procfs; a kernel thread and an empty
// cmdline answer the command name in place of argv.
func procArgv(pid int) []string {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return nil
	}
	var argv []string
	for _, part := range strings.Split(string(raw), "\x00") {
		if part != "" {
			argv = append(argv, part)
		}
	}
	if len(argv) > 0 {
		return argv
	}
	if comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)); err == nil {
		return []string{strings.TrimSpace(string(comm))}
	}
	return nil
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
