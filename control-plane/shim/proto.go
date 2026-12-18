package shim

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// ProtocolVersion is the pinned socket protocol version (SPEC-044 CDT-829
// AC7). Every request carries it and a shim answers nothing to a version it
// does not speak: a chiefd that meets an unknown version refuses that run and
// takes the CDT-660 fallback (AC5) — never a half-spoken socket. Bump it only
// with a change every side speaks at once.
const ProtocolVersion = 1

// The socket's verbs. The set is closed: the run's stdio stream and the
// stop/steer controls, nothing else (AC7).
const (
	// OpStatus is the one-frame reading: version, pid, liveness, exit code.
	OpStatus = "status"
	// OpStdout attaches to the runner's stdout stream: the gap buffer first,
	// then live bytes (AC2's replay).
	OpStdout = "stdout"
	// OpStderr attaches to the runner's stderr stream, the same shape.
	OpStderr = "stderr"
	// OpExit streams the runner's exit event, then closes.
	OpExit = "exit"
	// OpWrite writes Data to the runner's stdin. RequestID names the ACP
	// request the frame carries, so the shim can report the in-flight id
	// across a chiefd restart (AC2).
	OpWrite = "write"
	// OpSteer is the shorthand the supervision loop uses: Data plus its
	// newline, delivered as data, never as a command line.
	OpSteer = "steer"
	// OpStop signals the runner: SIGTERM, then SIGKILL after GraceMS.
	OpStop = "stop"
	// OpSignal sends one numbered signal, no stop sequence.
	OpSignal = "signal"
	// OpBlockers is the boundary report SPEC-054 AC4 asks for: what the runner's
	// session carries that a `session/load` cannot restore. The shim answers
	// with what its reader observes, and names the host that observes nothing
	// (Reply.Observed false, D4's vacuous check).
	OpBlockers = "blockers"
)

// ReasonVersion is the machine-readable reason of the AC7 refusal: a client
// that spoke a protocol version this shim does not speak.
const ReasonVersion = "version"

// ErrVersion is the refusal of a socket whose protocol version this build does
// not speak (AC7). The caller takes the AC5 fallback on it.
var ErrVersion = errors.New("shim: socket protocol version is not this version")

// Request is one client frame: one JSON line, terminated by a newline.
type Request struct {
	Version int    `json:"version"`
	Op      string `json:"op"`
	// Data is the write/steer payload. Untrusted text: it travels as data on
	// the runner's stdin, never as a command line.
	Data string `json:"data,omitempty"`
	// GraceMS is the stop grace in milliseconds; zero means SIGKILL now.
	GraceMS int64 `json:"grace_ms,omitempty"`
	// Signal is the numbered signal of OpSignal.
	Signal int `json:"signal,omitempty"`
	// RequestID is the in-flight ACP request id of a written frame (AC2). The
	// shim stores the newest one and reports it back; it never parses Data.
	RequestID int `json:"request_id,omitempty"`
}

// Reply is one answer frame: one JSON line. Streaming verbs (OpStdout,
// OpStderr, OpExit) answer with it and then write raw bytes or event lines.
type Reply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Reason names a machine-readable refusal. The only name today is
	// ReasonVersion, the AC7 pin.
	Reason  string `json:"reason,omitempty"`
	Version int    `json:"version,omitempty"`
	RunID   string `json:"run_id,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Running bool   `json:"running"`
	// Code is the runner's exit code, meaningful once Running is false.
	Code int `json:"code,omitempty"`
	// RequestID is the newest in-flight request id the shim was told about.
	RequestID int `json:"request_id,omitempty"`
	// Replayed counts the gap-buffer bytes the stream reply hands over.
	Replayed int `json:"replayed,omitempty"`
	// Owner is the absolute path of the journal that spawned this shim — its
	// ownership record (SPEC-052 CDT-841 AC2). The sweep and the takeover read
	// it before they act, so a chiefd never stops or reattaches a shim of
	// another journal. Empty is the pre-CDT-841 shape: an ownerless shim
	// (AC3), answered by a shim this build never spawned with a record.
	Owner string `json:"owner,omitempty"`
	// Blockers is the answer of OpBlockers: every session item the runner
	// carries that the resume cannot restore, each with its own name
	// (SPEC-054 AC4).
	Blockers []journal.Blocker `json:"blockers,omitempty"`
	// Observed reports that the shim's reader can read the runner's boundary at
	// all. False is the vacuous check SPEC-054 D4 records per host in the
	// capability matrix: nothing is observed, so nothing is named.
	Observed bool `json:"observed"`
	// Idle is the shim's sticky idle reading of the runner's session
	// (SPEC-058 AC1/AC2): nil when the shim has decoded no boundary frame yet
	// (the absent key a pre-C3 shim sends), true after a decoded turn-end
	// frame, false after a decoded tool frame or a successful stdin write. It
	// is additive on protocol version 1: an older client ignores the key and
	// an older shim sends none.
	Idle *bool `json:"idle,omitempty"`
}

// ExitEvent is the one line OpExit streams when the runner exits.
type ExitEvent struct {
	Event string `json:"event"`
	Code  int    `json:"code"`
	Err   string `json:"err,omitempty"`
}

// Spec is the spawn contract of one run's runner: the host CLI argv, the
// resolved environment, and the working directory. It is the only thing that
// carries the run's environment, so it travels on the shim's stdin pipe at
// launch and is never written to disk and never an argv entry (AC7: no
// credential passes the socket; the pipe is the one channel that can carry it).
type Spec struct {
	RunID   string   `json:"run_id"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Env     []string `json:"env,omitempty"`
	Dir     string   `json:"dir,omitempty"`
	// ScopeUnit names the transient systemd scope the shim was launched in,
	// for the status surface. Empty means no scope (the AC1 fallback shape).
	ScopeUnit string `json:"scope_unit,omitempty"`
	// Owner is the absolute path of the journal that spawns this shim — the
	// ownership record the spawner stamps and the shim echoes in Status
	// (SPEC-052 CDT-841 AC2). The spec rides the launch pipe, so the record
	// adds no channel. Empty means the shim records no owner: the pre-CDT-841
	// shape the sweep leaves alone (AC3).
	Owner string `json:"owner,omitempty"`
}

// storeRelPath is the shim root under a record root: the run store's per-run
// directories, the same git-ignored tree the journal, the pidfiles, and the
// spool live in (SPEC-044 CDT-829 AC7).
const storeRelPath = ".claude/runs/shim"

// StoreDir is the shim root under a record root the caller already resolved.
// RunDir answers it from $MROOT; a process that scans every run's shim — the
// restarted chiefd's sweep — reads the store through this, because the root it
// scans is its own record root, not the $MROOT lookup.
func StoreDir(root string) string {
	return filepath.Join(root, filepath.FromSlash(storeRelPath))
}

// SocketInStore is one run's socket inside a shim root the caller resolved with
// StoreDir — the sweep's reading of the path SocketPath binds.
func SocketInStore(store, runID string) string {
	return filepath.Join(store, runID, "shim.sock")
}

// RunDir is the run store's per-run directory for the shim socket, under the
// git-ignored run-state tree (.claude/runs/, the same root the journal, the
// pidfiles, and the spool live in).
func RunDir(runID string) (string, error) {
	mroot, err := journal.MROOT()
	if err != nil {
		return "", err
	}
	return filepath.Join(StoreDir(mroot), runID), nil
}

// SocketPath is the run's socket: one per run, under the per-run directory
// (AC7: local-only, no network listener).
func SocketPath(runID string) (string, error) {
	mroot, err := journal.MROOT()
	if err != nil {
		return "", err
	}
	return SocketInStore(StoreDir(mroot), runID), nil
}

// maxSocketPathLen is the sockaddr_un limit: a unix socket path at or past it
// cannot be bound or dialed.
const maxSocketPathLen = 108

// SocketPathFits reports whether a run's socket path is bindable, and the path
// it measured. A deep checkout root can pass the limit, and a shim that cannot
// bind is the AC1 condition: the caller runs the child-spawn shape instead.
func SocketPathFits(runID string) (bool, string) {
	path, err := SocketPath(runID)
	if err != nil {
		return false, err.Error()
	}
	if len(path) >= maxSocketPathLen {
		return false, fmt.Sprintf("the shim socket path is %d bytes, the unix socket limit "+
			"is %d: %s", len(path), maxSocketPathLen, path)
	}
	return true, path
}

// MakeRunDir creates the per-run directory with the private mode the socket
// needs: 0700 keeps the directory to the operator's user (AC7).
func MakeRunDir(runID string) (string, error) {
	dir, err := RunDir(runID)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("shim: create %s: %w", dir, err)
	}
	// MkdirAll applies the mode only to what it creates; a directory that
	// already exists is tightened here.
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("shim: mode %s: %w", dir, err)
	}
	return dir, nil
}

// RemoveRunDir removes a finished run's socket and its directory. It is
// best-effort: an absent directory is the finished shape.
func RemoveRunDir(runID string) {
	dir, err := RunDir(runID)
	if err != nil {
		return
	}
	_ = os.RemoveAll(dir)
}

// listen creates the socket with its private mode. The umask of the process
// applies to a unix socket, so the mode is set after the bind.
func listen(path string) (net.Listener, error) {
	if err := os.RemoveAll(path); err != nil {
		return nil, fmt.Errorf("shim: clear stale socket %s: %w", path, err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("shim: listen %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("shim: mode %s: %w", path, err)
	}
	return ln, nil
}

// writeFrame writes one JSON line.
func writeFrame(w *json.Encoder, v any) error {
	if err := w.Encode(v); err != nil {
		return fmt.Errorf("shim: frame: %w", err)
	}
	return nil
}

// readFrame decodes one JSON line.
func readFrame(r *json.Decoder, v any) error {
	if err := r.Decode(v); err != nil {
		return fmt.Errorf("shim: frame: %w", err)
	}
	return nil
}

// LineReader reads one newline-terminated frame at a time and never one byte
// past it. A buffering decoder would swallow the raw stream bytes that follow
// an attach reply, so the reply is read byte-wise and the stream keeps the
// connection's full position (AC2's replay must not lose a byte). It is the
// package's one line reader: the launch pipe's spec, every socket frame, and
// the shim's own stdin spec are read through it.
type LineReader struct {
	r io.Reader
}

// NewLineReader returns the frame reader over r.
func NewLineReader(r io.Reader) *LineReader { return &LineReader{r: r} }

// ReadLine returns the next frame's bytes, without the newline.
func (l *LineReader) ReadLine() ([]byte, error) {
	var out []byte
	one := make([]byte, 1)
	for {
		n, err := l.r.Read(one)
		if n > 0 {
			if one[0] == '\n' {
				if len(out) == 0 {
					continue
				}
				return out, nil
			}
			out = append(out, one[0])
			continue
		}
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
	}
}

// decodeLine reads and decodes one frame.
func (l *LineReader) decodeLine(v any) error {
	raw, err := l.ReadLine()
	if err != nil {
		return fmt.Errorf("shim: frame: %w", err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("shim: frame: %w", err)
	}
	return nil
}

// dialBound is how long a launch waits for a fresh shim socket to answer.
const dialBound = 5 * time.Second

// dial connects to the run's socket, retrying until the bound expires. A shim
// that never answers is the caller's refusal, not a hang.
func dial(path string, bound time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(bound)
	for {
		conn, err := net.Dial("unix", path)
		if err == nil {
			return conn, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("shim: dial %s: %w", path, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
