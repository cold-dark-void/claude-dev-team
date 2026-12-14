package chief

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// ShimProtocolVersion is the socket protocol version this chiefd speaks
// (SPEC-044 CDT-829 AC7). A shim that answers any other version is refused and
// takes the CDT-660 fallback — never a half-spoken socket. The pin lives in
// control-plane/shim; this is the name the takeover scan reads.
const ShimProtocolVersion = shim.ProtocolVersion

// shimStoreRelPath is the shim root under $MROOT: the run store's per-run
// directories, the same git-ignored tree the journal, the pidfiles, and the
// spool live in.
const shimStoreRelPath = ".claude/runs/shim"

// shimStopGrace is the chief's stop grace through the shim.
const shimStopGrace = 10 * time.Second

// ShimReport is one live shim's reading: the version it speaks, the pid of the
// runner it owns, and the newest in-flight request id it was told about.
type ShimReport struct {
	Version   int
	PID       int
	RequestID int
}

// Shims is the takeover scan's view of the live shim supervisors
// (SPEC-044 CDT-829 AC2/AC5). Tests inject a stand-in; production is the socket
// directory under the run store.
type Shims interface {
	// Probe answers the live shim of one run, ok=false when none answers — a
	// shim that crashed, a box that rebooted (a scope is not enabled at boot),
	// and a host that runs no shims at all all answer false, which is the AC5
	// road test.
	Probe(runID string) (ShimReport, bool)
	// Live lists the run ids whose shim socket answers.
	Live() []string
	// Stop ends one run's runner through its shim; the shim ends with it, so the
	// transient scope ends and the socket file is removed.
	Stop(runID string) error
}

// shimSockets is the production Shims: the run store's per-run shim sockets.
type shimSockets struct {
	// dir resolves the shim root, $MROOT/.claude/runs/shim.
	dir func() (string, error)
}

// newShimSockets returns the socket-directory reader over the chief's record
// root.
func newShimSockets(mroot func() (string, error)) *shimSockets {
	return &shimSockets{dir: func() (string, error) {
		root, err := mroot()
		if err != nil {
			return "", err
		}
		return filepath.Join(root, filepath.FromSlash(shimStoreRelPath)), nil
	}}
}

// socketPath is one run's socket path, resolved from the shim root so the scan
// reads the same file the shim bound.
func (s *shimSockets) socketPath(runID string) (string, error) {
	root, err := s.dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, runID, "shim.sock"), nil
}

// Probe reads one run's shim, answering false for a socket that is absent,
// stale, or silent.
func (s *shimSockets) Probe(runID string) (ShimReport, bool) {
	if runID == "" || strings.ContainsAny(runID, `/\`) {
		return ShimReport{}, false
	}
	path, err := s.socketPath(runID)
	if err != nil {
		return ShimReport{}, false
	}
	if _, err := os.Stat(path); err != nil {
		return ShimReport{}, false
	}
	rep, err := shim.NewClient(path).Status()
	if err != nil {
		return ShimReport{}, false
	}
	return ShimReport{Version: rep.Version, PID: rep.PID, RequestID: rep.RequestID}, true
}

// Live lists the runs a shim socket answers for. An unreadable root is no
// shims: the scan then reads exactly the pre-CDT-829 shape.
func (s *shimSockets) Live() []string {
	root, err := s.dir()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, ok := s.Probe(e.Name()); ok {
			out = append(out, e.Name())
		}
	}
	return out
}

// Stop ends one run's runner through its shim.
func (s *shimSockets) Stop(runID string) error {
	path, err := s.socketPath(runID)
	if err != nil {
		return err
	}
	rep, err := shim.NewClient(path).Status()
	if err != nil {
		// A socket file that answers nothing is the finished shape: the shim is
		// gone and its runner went with it. Remove the stale file so a later
		// scan meets no stale shim twice (AC5).
		_ = os.Remove(path)
		return nil
	}
	if rep.Version != ShimProtocolVersion {
		return fmt.Errorf("chief: the shim of run %s speaks protocol %d, this chiefd speaks %d "+
			"(SPEC-044 CDT-829 AC7)", runID, rep.Version, ShimProtocolVersion)
	}
	if _, err := shim.NewClient(path).Stop(shimStopGrace); err != nil {
		return fmt.Errorf("chief: stop the shim of run %s: %w", runID, err)
	}
	return nil
}

// sweepShims stops the orphan shims (SPEC-044 CDT-829 AC5): a shim whose run is
// terminal in the journal, or unknown to it, is stopped through its own socket,
// its runner dies with it, the scope ends, and the socket file goes — so a scan
// meets no stale shim twice. A shim whose run the scan has not ruled out is left
// standing: the takeover pass owns that decision, and this sweep never pages a
// live run.
func (c *Chief) sweepShims() {
	if c.Shims == nil {
		return
	}
	ctx := c.baseCtx
	if ctx == nil {
		ctx = context.Background()
	}
	var lines []string
	for _, runID := range c.Shims.Live() {
		st, err := c.eng.RunState(ctx, runID)
		stop, why := shimSweepVerdict(st, err)
		if !stop {
			continue
		}
		if err := c.Shims.Stop(runID); err != nil {
			lines = append(lines, err.Error())
			continue
		}
		lines = append(lines, fmt.Sprintf(
			"shim sweep: stopped the orphan shim of run %s (%s)", runID, why))
	}
	c.logShimSweep(lines)
}

// shimSweepVerdict is the sweep's decision for one live shim over its run's
// journal state: stop it when the run is terminal in the journal, or when the
// journal names no run at all — a run that died before its claim row, or one
// whose records were pruned (SPEC-044 CDT-829 AC5). A live, claimed, or halted
// run stands: the takeover pass owns that decision. An unreadable state proves
// nothing, so it stands too — the sweep never kills a live run over a read
// error.
func shimSweepVerdict(st *journal.State, err error) (bool, string) {
	if err != nil {
		return false, ""
	}
	if st == nil || st.Status == "" {
		return true, "unknown to the journal"
	}
	if st.IsTerminal() {
		return true, "journal state " + st.Name()
	}
	return false, ""
}

// logShimSweep writes the sweep's lines to chiefd's stdout, each one only the
// first time this process sees it — the scan repeats every tick.
func (c *Chief) logShimSweep(lines []string) {
	w := takeoverLog
	if w == nil || len(lines) == 0 {
		return
	}
	c.mu.Lock()
	if c.takeoverSeen == nil {
		c.takeoverSeen = map[string]bool{}
	}
	var fresh []string
	for _, line := range lines {
		if !c.takeoverSeen[line] {
			c.takeoverSeen[line] = true
			fresh = append(fresh, line)
		}
	}
	c.mu.Unlock()
	for _, line := range fresh {
		fmt.Fprintln(w, line)
	}
}
