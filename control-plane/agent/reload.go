package agent

import (
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

// sessionLoadFrameName is the resume route that reloads a journaled session
// instead of opening a new one (SPEC-044 CDT-679 AC1, CDT-807 AC1). The name is
// acpwire's — the wire method the adapter's load frame carries — so the route
// this bound applies to and the frame the host answers are one string, never two
// copies (SPEC-003 copy-extract, the CDT-889 re-review). It is the route the
// reload bound applies to, and the name the reload halt quotes.
const sessionLoadFrameName = acpwire.SessionLoadFrame

// The reload bound (SPEC-044 ### CDT-889 AC1): the named bound on the poll for
// the captured session id of a `session/load` reload. A reload replays a
// session the host already wrote to disk, so the host's answer is bounded by
// that session's size — the 30 s the plain `session/new` start gets
// (DefaultPremiseSessionWait, unchanged) is not a bound on a multi-megabyte
// replay. The bound is sized monotonically from the session's on-disk bytes
// between a named floor and a named ceiling; a session whose size cannot be
// read gets the named default. It is a wait bound only: it adds no retry, no
// halt reason, and no event kind, and a reload that expires it rides the
// shipped CDT-860 per-boot handshake ladder (AC2).
const (
	// ReloadSessionWaitFloor is the bound of the smallest readable session:
	// above the plain start's 30 s, because a load route is always a replay.
	ReloadSessionWaitFloor = 45 * time.Second

	// ReloadSessionWaitCeiling bounds the largest one: a bound that grows
	// without a ceiling is no bound at all.
	ReloadSessionWaitCeiling = 30 * time.Minute

	// DefaultReloadSessionWait is the named default for a session whose
	// on-disk size cannot be read — above the plain start's 30 s, and below
	// the ceiling.
	DefaultReloadSessionWait = 10 * time.Minute

	// ReloadSessionBytesPerSecond is the sizing rate: one second of bound per
	// this many bytes of session tree, above the floor. The rate is a named
	// constant, so the bound a session of a given size gets is computable
	// from the spec text alone.
	ReloadSessionBytesPerSecond = 512 * 1024
)

// reloadSizedCeilingBytes is the tree size at and above which the sizing
// formula reaches ReloadSessionWaitCeiling. Comparing the size to it before the
// multiply keeps the arithmetic inside int64 for every possible file size.
const reloadSizedCeilingBytes = int64((ReloadSessionWaitCeiling-ReloadSessionWaitFloor)/
	time.Second) * ReloadSessionBytesPerSecond

// reloadSessionBound sizes one reload bound from the resumed session's on-disk
// bytes: the floor plus one second per ReloadSessionBytesPerSecond, capped at
// the ceiling. The bound is monotone in the size — a bigger session never gets
// a shorter bound — and an unreadable size gets the named default.
func reloadSessionBound(treeBytes int64, readable bool) time.Duration {
	if !readable {
		return DefaultReloadSessionWait
	}
	if treeBytes <= 0 {
		return ReloadSessionWaitFloor
	}
	if treeBytes >= reloadSizedCeilingBytes {
		return ReloadSessionWaitCeiling
	}
	return ReloadSessionWaitFloor +
		time.Duration(treeBytes/ReloadSessionBytesPerSecond)*time.Second
}

// reloadBoundOf is this start's reload bound, 0 when it is no reload: the
// bound rides a `session/load` route alone (SPEC-044 ### CDT-889 AC1).
// Agent.ReloadSessionWait overrides the computed bound for a test.
func (a *Agent) reloadBoundOf(req StartRequest) time.Duration {
	if req.SessionRoute != sessionLoadFrameName {
		return 0
	}
	if a.ReloadSessionWait > 0 {
		return a.ReloadSessionWait
	}
	return a.reloadSessionWait(req.Host, req.ResumeSessionID)
}

// reloadSessionWait reads the resumed session's on-disk size through the shared
// session-tree resolver and sizes the bound from it. Every read failure — no
// such host layout, an unreadable home, a missing tree, an unreadable tree —
// takes the named default, so the bound is never the unreadable read's fault
// (SPEC-044 ### CDT-889 AC1).
func (a *Agent) reloadSessionWait(host, sessionID string) time.Duration {
	dir, reason := sessiontree.GrokSessionDir(host, sessionID, a.sessionTreeRoots())
	if reason != "" {
		return DefaultReloadSessionWait
	}
	if _, reason := sessiontree.TreeStat(dir, "session tree", "session path"); reason != "" {
		return DefaultReloadSessionWait
	}
	size, err := sessiontree.SessionDirBytes(dir)
	if err != nil {
		return DefaultReloadSessionWait
	}
	return reloadSessionBound(size, true)
}

// sessionTreeRoots is the pair the session-size read resolves through: the
// agent's own seam when it names one, the process home and cwd otherwise.
func (a *Agent) sessionTreeRoots() sessiontree.Roots {
	if a.SessionRoots.Home != nil && a.SessionRoots.Cwd != nil {
		return a.SessionRoots
	}
	return sessiontree.Default
}

// setReloadWait registers one supervised run's reload bound; 0 clears it when
// the supervision returns. The bound is per-run: two runs of one agent reload
// sessions of different sizes.
func (a *Agent) setReloadWait(runID string, wait time.Duration) {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	if wait <= 0 {
		delete(a.reloadWaits, runID)
		return
	}
	if a.reloadWaits == nil {
		a.reloadWaits = map[string]time.Duration{}
	}
	a.reloadWaits[runID] = wait
}

// reloadWaitOf is one run's reload bound, 0 when this run rides no reload.
func (a *Agent) reloadWaitOf(runID string) time.Duration {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	return a.reloadWaits[runID]
}

// setSessionWait registers one supervised fresh session/new start's bound; 0
// clears it when supervision returns. The reload map above remains authoritative
// for session/load, so the two routes never share a bound accidentally.
func (a *Agent) setSessionWait(runID string, wait time.Duration) {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	if wait <= 0 {
		delete(a.sessionWaits, runID)
		return
	}
	if a.sessionWaits == nil {
		a.sessionWaits = map[string]time.Duration{}
	}
	a.sessionWaits[runID] = wait
}

func (a *Agent) sessionWaitOf(runID string) time.Duration {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	return a.sessionWaits[runID]
}

// sessionIDWait is this run's bound on the poll for the captured session id:
// the AC1 reload bound for a `session/load` reload, the registered per-host
// fresh-start bound for session/new, and the legacy premise default only when
// no live registration exists (SPEC-070 CDT-957 AC1).
func (a *Agent) sessionIDWait(runID string) time.Duration {
	if w := a.reloadWaitOf(runID); w > 0 {
		return w
	}
	if w := a.sessionWaitOf(runID); w > 0 {
		return w
	}
	return a.premiseSessionWait()
}
