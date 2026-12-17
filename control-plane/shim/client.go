package shim

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"
)

// Client is one connection pair's worth of shim verbs: the chiefd side of the
// socket. Every verb dials, speaks one request, and answers; the streaming
// verbs keep the connection for the caller to read.
type Client struct {
	path string
}

// DialRun connects to a run's shim socket once, with no retry: a probe of
// whether a shim is live (SPEC-044 CDT-829 AC2's scan, AC5's road test). The
// version pin is checked against the shim's own status answer.
func DialRun(runID string) (*Client, error) {
	path, err := SocketPath(runID)
	if err != nil {
		return nil, err
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		return nil, fmt.Errorf("shim: no shim socket for run %s: %w", runID, err)
	}
	return &Client{path: path}, conn.Close()
}

// DialBound connects to a run's freshly launched shim, retrying until the bound
// expires (the launch handshake).
func DialBound(runID string, bound time.Duration) (*Client, error) {
	path, err := SocketPath(runID)
	if err != nil {
		return nil, err
	}
	conn, err := dial(path, bound)
	if err != nil {
		return nil, err
	}
	_ = conn.Close()
	return &Client{path: path}, nil
}

// NewClient returns a client over a socket path the caller already resolved —
// the pid record's recorded socket, for a stop that must go through the shim
// (SPEC-044 CDT-829 AC5).
func NewClient(path string) *Client { return &Client{path: path} }

// Path is the socket this client speaks to.
func (c *Client) Path() string { return c.path }

// Close is a no-op kept for symmetry: every verb dials its own connection, so
// a Client holds nothing to release.
func (c *Client) Close() error { return nil }

// call speaks one request on a fresh connection and decodes the one-frame
// answer. A streaming verb never uses it.
func (c *Client) call(req Request) (Reply, error) {
	conn, err := net.Dial("unix", c.path)
	if err != nil {
		return Reply{}, fmt.Errorf("shim: dial %s: %w", c.path, err)
	}
	defer conn.Close()
	return exchange(conn, req)
}

// exchange speaks one request on an open connection and reads its reply frame.
// The reply is read with the byte-exact line reader: a buffering decoder would
// swallow the raw stream bytes that follow an attach reply.
func exchange(conn net.Conn, req Request) (Reply, error) {
	req.Version = ProtocolVersion
	enc := json.NewEncoder(conn)
	lr := NewLineReader(conn)
	if err := writeFrame(enc, req); err != nil {
		return Reply{}, err
	}
	var rep Reply
	if err := lr.decodeLine(&rep); err != nil {
		return Reply{}, err
	}
	if rep.Reason == ReasonVersion {
		return rep, fmt.Errorf("%w: %s", ErrVersion, rep.Error)
	}
	if !rep.OK {
		return rep, fmt.Errorf("shim: %s: %s", req.Op, rep.Error)
	}
	return rep, nil
}

// Status is the one-frame reading of the shim: version, pid, liveness, exit
// code, and the newest in-flight request id it was told about.
func (c *Client) Status() (Reply, error) { return c.call(Request{Op: OpStatus}) }

// Write delivers bytes to the runner's stdin. requestID names the ACP request
// the frame carries (0 for a frame that names none), so the shim can report the
// in-flight id after a chiefd restart (AC2).
func (c *Client) Write(data string, requestID int) (Reply, error) {
	return c.call(Request{Op: OpWrite, Data: data, RequestID: requestID})
}

// Steer delivers one control message, newline-terminated, as data.
func (c *Client) Steer(message string) (Reply, error) {
	return c.call(Request{Op: OpSteer, Data: message})
}

// Stop signals the runner and waits for its exit.
func (c *Client) Stop(grace time.Duration) (Reply, error) {
	return c.call(Request{Op: OpStop, GraceMS: int64(grace / time.Millisecond)})
}

// Signal sends one numbered signal, no stop sequence.
func (c *Client) Signal(sig syscall.Signal) (Reply, error) {
	return c.call(Request{Op: OpSignal, Signal: int(sig)})
}

// Blockers is the boundary report of SPEC-054 AC4: what the runner's session
// carries that the resume cannot restore, and whether this host exposes such a
// reading (Reply.Observed). A shim that speaks no blockers verb — an older
// build — answers the refusal this verb returns, and the caller takes the
// vacuous answer: the check is skipped, never guessed.
func (c *Client) Blockers() (Reply, error) {
	return c.call(Request{Op: OpBlockers})
}

// Stream is one open output stream: the gap buffer, then live bytes, then EOF
// when the runner exits and the shim drains the queue.
type Stream struct {
	Conn     net.Conn
	Replayed int
	PID      int
	// ReplayedBytes is the gap buffer the attach handed over, for a caller that
	// wants to read it out of order (it is already at the head of Conn).
	ReplayedBytes []byte

	dec *json.Decoder
}

// Attach opens the runner's stdout (name "stdout") or stderr (name "stderr")
// stream. The caller owns the returned connection and must Close it.
func (c *Client) Attach(name string) (*Stream, error) {
	conn, err := net.Dial("unix", c.path)
	if err != nil {
		return nil, fmt.Errorf("shim: dial %s: %w", c.path, err)
	}
	rep, err := exchange(conn, Request{Op: name})
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &Stream{Conn: conn, Replayed: rep.Replayed, PID: rep.PID,
		dec: json.NewDecoder(bufio.NewReader(conn))}, nil
}

// WatchExit opens the runner's exit stream: it blocks until the runner exits,
// then answers one ExitEvent.
func (c *Client) WatchExit() (ExitEvent, error) {
	conn, err := net.Dial("unix", c.path)
	if err != nil {
		return ExitEvent{}, fmt.Errorf("shim: dial %s: %w", c.path, err)
	}
	defer conn.Close()
	if _, err := exchange(conn, Request{Op: OpExit}); err != nil {
		return ExitEvent{}, err
	}
	var ev ExitEvent
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&ev); err != nil {
		if errors.Is(err, io.EOF) {
			return ExitEvent{}, fmt.Errorf("shim: %s: the exit stream closed", c.path)
		}
		return ExitEvent{}, fmt.Errorf("shim: exit frame: %w", err)
	}
	return ev, nil
}

// Drain copies one stream into w until the stream ends. It is the shape chiefd
// uses to feed the runner's output into the run's capture.
func (s *Stream) Drain(w io.Writer) (int64, error) {
	n, err := io.Copy(w, s.Conn)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, err
	}
	return n, nil
}

// Close releases the stream's connection.
func (s *Stream) Close() error { return s.Conn.Close() }
