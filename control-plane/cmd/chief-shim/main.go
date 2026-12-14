// Command chief-shim is the per-run process supervisor of SPEC-044 CDT-829:
// the containerd-shim shape. It is not a command stub — the glossary's avoided
// "shim" alias names a Deprecation stub command file, this is a process
// supervisor.
//
// chiefd launches it detached in its own transient systemd scope
// (`systemd-run --user --scope`), so the shim and the host-CLI runner it owns
// live outside the chiefd unit's KillMode=control-group cgroup. The shim owns
// the runner's stdio and serves one local, versioned Unix socket per run, which
// a restarted chiefd reconnects to and reattaches through as the session's
// client (SPEC-044 CDT-829 AC1/AC2).
//
// Usage:
//
//	chief-shim serve                      own the runner; the spawn spec is one
//	                                      JSON line on stdin, never argv
//	chief-shim status --run-id <id>       the shim's one-frame reading
//	chief-shim probe  --run-id <id>       is a live shim answering? (exit 0/1)
//	chief-shim stop   --run-id <id> [--grace 10s]
//
// Exit codes: 0 the verb succeeded · 1 the verb failed or no shim answered ·
// 64 a usage error.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "chief-shim:", err)
		os.Exit(exitCodeOf(err))
	}
}

// run is the CLI body: argv, the spec pipe, and the two output streams.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return usageErr("no verb; expected serve, status, probe, or stop")
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "serve":
		return serve(stdin, stderr)
	case "status", "probe", "stop":
		return client(verb, rest, stdout)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usageText)
		return nil
	}
	return usageErrf("unknown verb %q", verb)
}

const usageText = `Usage: chief-shim <verb>

  serve                     own one runner and serve its socket (spec on stdin)
  status --run-id <id>      the shim's reading: version, pid, liveness, exit
  probe  --run-id <id>      a live shim answers (exit 0) or none does (exit 1)
  stop   --run-id <id> [--grace 10s]   stop the runner through its shim

Exit: 0 the verb succeeded · 1 it failed or no shim answered · 64 usage error.
`

func usageErr(msg string) error { return fmt.Errorf("%w: %s", flag.ErrHelp, msg) }

func usageErrf(format string, args ...any) error {
	return usageErr(fmt.Sprintf(format, args...))
}

func exitCodeOf(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 64
	}
	return 1
}

// serve reads the spawn spec from stdin and supervises the runner until it
// exits. The spec is never argv and never a file: it carries the run's
// environment (SPEC-044 CDT-829 AC7).
func serve(stdin io.Reader, stderr io.Writer) error {
	raw, err := readLine(stdin)
	if err != nil {
		return fmt.Errorf("read the spawn spec on stdin: %w", err)
	}
	var spec shim.Spec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("spawn spec: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(),
		syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	cfg := shim.Config{Spec: spec,
		Logf: func(format string, args ...any) {
			fmt.Fprintf(stderr, "chief-shim %s: "+format+"\n",
				append([]any{spec.RunID}, args...)...)
		}}
	err = shim.Serve(ctx, cfg)
	if err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// readLine reads the first line of r, which may be longer than a scanner buffer.
func readLine(r io.Reader) ([]byte, error) {
	var out []byte
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			for i := 0; i < n; i++ {
				if buf[i] == '\n' {
					return append(out, buf[:i]...), nil
				}
			}
			out = append(out, buf[:n]...)
		}
		if err != nil {
			if len(out) == 0 {
				return nil, err
			}
			return out, nil
		}
	}
}

// client is the operator-facing half: status, probe, and stop.
func client(verb string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	runID := fs.String("run-id", "", "the run whose shim to speak to (required)")
	grace := fs.Duration("grace", 10*time.Second, "the stop grace (SIGKILL follows it)")
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *runID == "" {
		return usageErr("--run-id is required")
	}
	if verb == "probe" {
		c, err := shim.DialRun(*runID)
		if err != nil {
			return err
		}
		rep, err := c.Status()
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "shim %s: pid %d running=%t exit=%d protocol %d\n",
			rep.RunID, rep.PID, rep.Running, rep.Code, rep.Version)
		return nil
	}
	c, err := shim.DialRun(*runID)
	if err != nil {
		return err
	}
	switch verb {
	case "status":
		rep, err := c.Status()
		if err != nil {
			return err
		}
		raw, err := json.Marshal(rep)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, string(raw))
		return nil
	case "stop":
		rep, err := c.Stop(*grace)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "stopped run %s: pid %d running=%t exit=%d\n",
			rep.RunID, rep.PID, rep.Running, rep.Code)
		return nil
	}
	return usageErrf("unknown verb %q", verb)
}
