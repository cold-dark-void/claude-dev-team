// Command chiefd serves the Chief (CDT-650, CDT-628 C9): the single point of
// contact of control plane Option C+ (CDT-626). Its one interface is the
// HTTP API the web UI consumes (control-plane/chief.Handler) — there is no
// CLI verb and no second interface. Since CDT-652 (C10) the same process
// serves the web UI's static page on the same loopback port; the page gains
// no endpoint of its own, and the bind is loopback-only (remote access is
// CDT-630's phase-3 scope).
//
// The chief serves one project's journal ($DEVTEAM_RUN_DB, else
// $MROOT/.claude/runs/run.db), routes work to the plugin's existing Surfaces
// through files and CLI calls only (the ADR 0001 boundary), and pages the
// operator through the Intercom when a run halts.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/pprof"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/chief"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// Exit codes. 64 is EX_USAGE, the code ADR 0001 fixes for a usage error.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 64
)

// version and commit are the build stamp (SPEC-043 CDT-678 AC1): the M4 build
// (skills/control-plane/units.sh cp_build) sets them with -ldflags -X
// main.version=<control-plane/VERSION> -X main.commit=<short sha>.
// A binary built without the stamp keeps chief.DefaultVersion ("dev") and the
// empty commit, and GET /v1/version serves exactly that.
var (
	version = chief.DefaultVersion
	commit  = ""
)

const usage = `chiefd — the Chief of the control plane: one API, one web UI, no second interface.

Usage:
  chiefd [--addr ADDR] [--db PATH]

The API (the only interface; the web UI consumes it):
  POST /v1/route                      route work to a Surface
  POST /v1/runs/{run}/corrections     a correction at the next step boundary
  POST /v1/runs/{run}/stop            the operator halt
  POST /v1/runs/{run}/resume          the same-run continuation
  POST /v1/runs/{run}/retry           a new attempt of the ticket
  GET  /v1/runs, /v1/runs/{run}       run status, from the journal
  GET  /v1/runs/{run}/events          the run's journal rows
  GET  /v1/runs/{run}/output          the bounded transcript tail
  GET  /v1/stream                     the journal as one SSE feed (SPEC-047)
  GET  /v1/runs/{run}/output/stream   the run's transcript as one SSE feed
  GET  /v1/model?agent=<agent>        the Model map preflight
  GET  /v1/queue                      the slot ledger
  GET  /v1/checks                     the per-run integrity reading
  GET  /v1/standup                    the stand-up report
  GET  /v1/halts                      named halts, reason + retry budget
  GET  /v1/graph                      the C3 lifecycle graph
  GET  /v1/version                    the served build identity

The web UI (CDT-652) rides the same port: http://127.0.0.1:8090/ serves the
run board, the run detail pane with the operator actions (CDT-672), and the
chat with the Chief. The bind is loopback-only — a non-loopback address is
refused (remote access is CDT-630's phase-3 scope).

Flags:
  --addr ADDR    the loopback listen address (default 127.0.0.1:8090)
  --db PATH      the journal file (default $DEVTEAM_RUN_DB)
  --cpuprofile PATH
                 capture a 60 s CPU profile of this process to PATH, then keep
                 serving (off by default; the profile is a diagnostic file the
                 operator names, never a record)

Routing starts runs through the node agent's four-verb contract (the C6 host
adapter), writes ticket records through the plugin's own ticket verbs, and
resolves the model through the Model map (skills/model-map/resolve-model.sh;
an empty resolution is the Tier default — no flag exists for the model).
`

// errNotLoopback refuses a listen address that leaves the loopback
// interface: the web UI is loopback-only (CDT-652) — no exposed port, no
// access layer; remote access is CDT-630's phase-3 scope.
var errNotLoopback = errors.New("chiefd: the listen address must be loopback (127.0.0.1, ::1, or localhost)")

// loopbackOnly checks a listen address before the server binds it (AC6):
// the host must name a loopback interface. A bare port (":8090") binds
// every interface, so it is refused too.
func loopbackOnly(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%w: %s is not host:port", errNotLoopback, addr)
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%w: %s", errNotLoopback, addr)
	}
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// cpuProfileWindow is --cpuprofile's capture window (SPEC-062 ### CDT-897 AC5):
// long enough to hold a minute of the watch cadence and the serves over it,
// short enough to run against a live chief by hand. It is a var so the proof
// runs the same capture on a shorter window.
var cpuProfileWindow = 60 * time.Second

// startCPUProfile captures this process's CPU profile for the window into path
// and returns the stop that flushes and closes it. The capture bounds itself by
// the window and by the process context, so no path waits on it forever: a
// shutdown ends the capture with the process and writes the shorter file. A
// file that cannot be created and a profile the runtime already owns are named
// on stderr beside a chief that keeps serving.
func startCPUProfile(ctx context.Context, path string, stdout, stderr io.Writer) func() {
	var once sync.Once
	done := make(chan struct{})
	quit := make(chan struct{})
	go func() {
		defer close(done)
		f, err := os.Create(path)
		if err != nil {
			fmt.Fprintf(stderr, "chiefd: --cpuprofile: %v\n", err)
			return
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			fmt.Fprintf(stderr, "chiefd: --cpuprofile: %v\n", err)
			_ = f.Close()
			return
		}
		fmt.Fprintf(stdout, "chief: capturing a %s CPU profile to %s\n", cpuProfileWindow, path)
		timer := time.NewTimer(cpuProfileWindow)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		case <-quit:
		}
		pprof.StopCPUProfile()
		if err := f.Close(); err != nil {
			fmt.Fprintf(stderr, "chiefd: --cpuprofile: close %s: %v\n", path, err)
			return
		}
		fmt.Fprintf(stdout, "chief: the CPU profile is at %s\n", path)
	}()
	return func() {
		once.Do(func() { close(quit) })
		<-done
	}
}

// chiefdFlags is run's flag set with its three values, in one place so the flag
// surface — and each flag's default — is one reading (SPEC-062 ### CDT-897 AC5:
// --cpuprofile is off by default).
func chiefdFlags(stderr io.Writer) (fs *flag.FlagSet, addr, db, profilePath *string) {
	fs = flag.NewFlagSet("chiefd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr = fs.String("addr", "127.0.0.1:8090", "loopback listen address of the API and the web UI")
	db = fs.String("db", "", "journal file (default $DEVTEAM_RUN_DB)")
	profilePath = fs.String("cpuprofile", "",
		"capture a 60 s CPU profile of this process to PATH, then keep serving (off by default)")
	return fs, addr, db, profilePath
}

func run(args []string, stdout, stderr io.Writer) int {
	fs, addr, db, profilePath := chiefdFlags(stderr)
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "chiefd: unexpected argument %q\n", fs.Arg(0))
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	if err := loopbackOnly(*addr); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitUsage
	}

	path := strings.TrimSpace(*db)
	if path == "" {
		resolved, err := journal.Resolve()
		if err != nil {
			fmt.Fprintf(stderr, "chiefd: %v\n", err)
			return exitFailure
		}
		path = resolved
	}
	eng, err := journal.OpenPath(context.Background(), path)
	if err != nil {
		fmt.Fprintf(stderr, "chiefd: %v\n", err)
		return exitFailure
	}
	defer func() { _ = eng.Close() }()

	a, err := agent.New()
	if err != nil {
		fmt.Fprintf(stderr, "chiefd: %v\n", err)
		return exitFailure
	}
	// The signal context is the chief's base context (SPEC-044 M8/AC15): a
	// shutdown cancels every supervised run's context, which is the quiet
	// path agent.Supervise takes — the runner child stops, the pidfile and
	// the lease stay, and the journal gains no halt row. chiefd registers no
	// stop intent of its own; the operator halt belongs to the stop verb.
	ctx, stop := signal.NotifyContext(context.Background(),
		syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ch := chief.New(eng, a, chief.WithBaseContext(ctx),
		chief.WithVersion(version, commit))
	// The suspend verb's boundary report (SPEC-054 AC4): the run's shim answers
	// what its session carries that the resume cannot restore. A run with no
	// shim, and a host whose shim exposes no such reading, answer the vacuous
	// check, which is the capability matrix's per-host limitation (D4).
	ch.SuspendReport = func(_ context.Context, runID string) ([]journal.Blocker, error) {
		items, _, err := a.SuspendBlockers(runID)
		return items, err
	}
	if err := ch.RepairReleaseEpisodes(ctx); err != nil {
		fmt.Fprintf(stderr, "chiefd: release-watch repair: %v\n", err)
		return exitFailure
	}
	go ch.Watch(ctx, chief.DefaultWatchInterval)

	// --cpuprofile is the live reading seam for the CPU question (SPEC-062
	// ### CDT-897 AC5): the running process profiles itself for the window and
	// keeps serving. The flag is off by default, and a path that cannot be
	// written is a named failure beside a chief that keeps serving — a
	// diagnostic never stops the service.
	stopProfile := func() {}
	if p := strings.TrimSpace(*profilePath); p != "" {
		stopProfile = startCPUProfile(ctx, p, stdout, stderr)
	}
	defer stopProfile()

	srv := &http.Server{Addr: *addr, Handler: withUI(ch.Handler())}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()

	fmt.Fprintf(stdout, "chief: serving the API and the web UI on http://%s (journal %s)\n", *addr, path)
	select {
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(stderr, "chiefd: %v\n", err)
			return exitFailure
		}
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	return exitOK
}
