package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// cdt962SignalFile points the fake child's signal stamp at a per-test file and
// answers the stamp path.
func cdt962SignalFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "signal_ns")
	t.Setenv("CDT962_SIGNAL_TS", path)
	return path
}

// cdt962SignalAt reads the nanosecond stamp the fake child wrote when it
// signalled the halt (SPEC-080 CDT-962 AC2).
func cdt962SignalAt(t *testing.T, path string) time.Time {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read signal stamp: %v", err)
	}
	ns, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		t.Fatalf("signal stamp %q: %v", raw, err)
	}
	return time.Unix(0, ns).UTC()
}

// cdt962DiagObservation reads the single bounded handshake diagnostic repair
// row one failed attempt landed.
func cdt962DiagObservation(t *testing.T, eng *journal.Engine, runID string) handshakeDiagObservation {
	t.Helper()
	st := state(t, eng, runID)
	var rows []journal.Repair
	for _, r := range st.Repairs {
		if r.Target == handshakeDiagTarget {
			rows = append(rows, r)
		}
	}
	if len(rows) != 1 {
		t.Fatalf("handshake diagnostic repair rows = %d, want one: %+v", len(rows), st.Repairs)
	}
	var obs handshakeDiagObservation
	if err := json.Unmarshal([]byte(rows[0].Observation), &obs); err != nil {
		t.Fatalf("handshake diagnostic observation %q: %v", rows[0].Observation, err)
	}
	return obs
}

// MUST: SPEC-080 CDT-962 AC2/AC4 — a child that exits during the handshake
// ends the wait within 1 s of the exit (never at the 2-min bound), names the
// exit status in the halt detail, and leaves one bounded diagnostic row.
func TestCDT962HandshakeExitEndsWaitAndRecordsDiagnostics(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-962-EXIT"
	acpFiles(t)
	sigPath := cdt962SignalFile(t)
	cap := &acpCapture{}
	a := &Agent{
		Runner:             Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 2 * time.Minute,
	}
	req := startReq(runID,
		`read a; read b; read c; printf 'fatal startup line\n' >&2; `+
			`date +%s%N > "$CDT962_SIGNAL_TS"; exit 7`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	done := time.Now()
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	if elapsed := done.Sub(cdt962SignalAt(t, sigPath)); elapsed >= time.Second {
		t.Errorf("halt landed %s after the child exited, want under 1 s", elapsed)
	}
	if st := state(t, eng, runID); st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want halted:handshake_failed", st.Name())
	}
	h := haltedRow(t, eng, runID)
	if h.Reason != run.ReasonHandshakeFailed ||
		!strings.Contains(h.Detail, "process exited (7)") ||
		!strings.Contains(h.Detail, "session/new") {
		t.Errorf("halt detail = %q, want the exit status and the session frame", h.Detail)
	}
	obs := cdt962DiagObservation(t, eng, runID)
	if obs.Attempt != 1 || !obs.Exited || obs.ExitCode != 7 {
		t.Errorf("observation = %+v, want attempt 1 exited with code 7", obs)
	}
	if obs.StdoutBytes != 0 || obs.StdoutTail != "" {
		t.Errorf("stdout reading = (%d, %q), want no stdout bytes", obs.StdoutBytes, obs.StdoutTail)
	}
	if obs.StderrBytes == 0 {
		t.Errorf("stderr reading = %d bytes, want the child's stderr counted", obs.StderrBytes)
	}
	if !strings.Contains(obs.StderrTail, "fatal startup line") {
		t.Errorf("stderr tail = %q, want the child's bounded stderr", obs.StderrTail)
	}
}

// MUST: SPEC-080 CDT-962 AC2/AC4 — a session-frame JSON-RPC error ends the wait
// within 1 s of the frame, names the error frame in the halt detail, and
// records the bounded stdout reading with the process still alive.
func TestCDT962HandshakeErrorFrameEndsWaitAndRecordsDiagnostics(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-962-ERR"
	acpFiles(t)
	sigPath := cdt962SignalFile(t)
	cap := &acpCapture{}
	a := &Agent{
		Runner:             Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 2 * time.Minute,
	}
	req := startReq(runID,
		`read a; read b; read c; `+
			`printf '%s\n' '{"jsonrpc":"2.0","id":1,"error":{"code":-32603,`+
			`"message":"session refused by fake host"}}'; `+
			`date +%s%N > "$CDT962_SIGNAL_TS"; sleep 30`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	done := time.Now()
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	if elapsed := done.Sub(cdt962SignalAt(t, sigPath)); elapsed >= time.Second {
		t.Errorf("halt landed %s after the error frame, want under 1 s", elapsed)
	}
	if st := state(t, eng, runID); st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want halted:handshake_failed", st.Name())
	}
	h := haltedRow(t, eng, runID)
	if !strings.Contains(h.Detail, "session/new") ||
		strings.Contains(h.Detail, "session/load") ||
		!strings.Contains(h.Detail, "JSON-RPC error frame") ||
		!strings.Contains(h.Detail, "session refused by fake host") {
		t.Errorf("halt detail = %q, want the error frame of session/new", h.Detail)
	}
	obs := cdt962DiagObservation(t, eng, runID)
	if obs.Attempt != 1 || obs.Exited || obs.ExitCode != -1 {
		t.Errorf("observation = %+v, want attempt 1 alive (exit code -1)", obs)
	}
	if obs.StdoutBytes == 0 || !strings.Contains(obs.StdoutTail, "session refused by fake host") {
		t.Errorf("stdout reading = (%d, %q), want the error frame bytes in the tail",
			obs.StdoutBytes, obs.StdoutTail)
	}
	if obs.StderrTail != "" {
		t.Errorf("stderr tail = %q, want empty", obs.StderrTail)
	}
	if obs.StderrBytes != 0 {
		t.Errorf("stderr bytes = %d, want zero", obs.StderrBytes)
	}
}

// MUST: SPEC-080 CDT-962 AC4 — a silent-alive child past the bound names
// `no output` in the halt detail and records the alive zero-byte reading.
func TestCDT962HandshakeSilentAliveNamesNoOutput(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-962-SILENT"
	acpFiles(t)
	cap := &acpCapture{}
	a := &Agent{
		Runner:             Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 250 * time.Millisecond,
	}
	req := startReq(runID, `read a; read b; read c; sleep 30`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	h := haltedRow(t, eng, runID)
	if !strings.Contains(h.Detail, "no captured session id within 250ms") ||
		!strings.Contains(h.Detail, "no output from the child") {
		t.Errorf("halt detail = %q, want the bound prefix and the no-output cause", h.Detail)
	}
	obs := cdt962DiagObservation(t, eng, runID)
	if obs.Exited || obs.ExitCode != -1 || obs.StdoutBytes != 0 || obs.StderrBytes != 0 ||
		obs.StdoutTail != "" || obs.StderrTail != "" {
		t.Errorf("observation = %+v, want an alive child with no output bytes", obs)
	}
}

// MUST: SPEC-080 CDT-962 AC4 — a silent-stdout alive child that writes only
// stderr has landed output: the halt detail names the output-but-no-session-id
// cause and the structured reading counts both streams.
func TestCDT962HandshakeStderrOnlyAliveNamesOutputCause(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-962-STDERR"
	acpFiles(t)
	cap := &acpCapture{}
	a := &Agent{
		Runner:             Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 250 * time.Millisecond,
	}
	req := startReq(runID, `read a; read b; read c; printf 'startup warning only\n' >&2; sleep 30`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	h := haltedRow(t, eng, runID)
	if !strings.Contains(h.Detail, "no captured session id within 250ms") ||
		!strings.Contains(h.Detail, "output landed but no session id was captured") {
		t.Errorf("halt detail = %q, want the bound prefix and the output-without-id cause", h.Detail)
	}
	obs := cdt962DiagObservation(t, eng, runID)
	if obs.Exited || obs.ExitCode != -1 || obs.StdoutBytes != 0 || obs.StderrBytes == 0 ||
		!strings.Contains(obs.StderrTail, "startup warning only") {
		t.Errorf("observation = %+v, want an alive child with stderr output only", obs)
	}
}

// MUST: SPEC-080 CDT-962 AC4 — a child that writes output but never names a
// session id names the output-but-no-session-id cause and records the bytes.
func TestCDT962HandshakeOutputWithoutSessionIdNamesOutputCause(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-962-OUTPUT"
	acpFiles(t)
	cap := &acpCapture{}
	a := &Agent{
		Runner:             Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 250 * time.Millisecond,
	}
	req := startReq(runID, `read a; read b; read c; printf 'setup frame only\n'; sleep 30`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	h := haltedRow(t, eng, runID)
	if !strings.Contains(h.Detail, "no captured session id within 250ms") ||
		!strings.Contains(h.Detail, "output landed but no session id was captured") {
		t.Errorf("halt detail = %q, want the bound prefix and the output-without-id cause", h.Detail)
	}
	obs := cdt962DiagObservation(t, eng, runID)
	if obs.Exited || obs.ExitCode != -1 || obs.StdoutBytes == 0 ||
		!strings.Contains(obs.StdoutTail, "setup frame only") {
		t.Errorf("observation = %+v, want the landed bytes in the bounded tail", obs)
	}
}

// MUST: SPEC-080 CDT-962 AC4 — readings are nil-safe, and a burst-then-exit
// child's pumps settle before the reading snapshots the tail so the newest
// bytes are never truncated.
func TestCDT962ReadingsNilSafeAndDrained(t *testing.T) {
	for _, proc := range []Process{
		nil,
		(*nativeProcess)(nil),
		(*shimProcess)(nil),
		(*containerProcess)(nil),
	} {
		r := readingsOf(proc)
		if r.Exited || r.ExitCode != -1 || r.StdoutBytes != 0 || r.StderrBytes != 0 ||
			r.StdoutTail != "" || r.StderrTail != "" {
			t.Errorf("readingsOf(%T) = %+v, want the alive-zero reading", proc, r)
		}
	}

	p, err := Native{Stdout: io.Discard, Stderr: io.Discard}.Start(Spec{
		Command: "sh",
		Args: []string{"-c",
			`i=0; while [ "$i" -lt 4000 ]; do printf 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx' >&2; i=$((i+1)); done; printf 'DRAIN-MARKER\n' >&2; exit 7`},
	})
	if err != nil {
		t.Fatalf("start the burst child: %v", err)
	}
	<-p.Done()
	r := readingsOf(p)
	if !r.Exited || r.ExitCode != 7 {
		t.Errorf("exit reading = (%v, %d), want exited with code 7", r.Exited, r.ExitCode)
	}
	if r.StderrBytes < 200000 {
		t.Errorf("stderr bytes = %d, want the full burst counted", r.StderrBytes)
	}
	if !strings.Contains(r.StderrTail, "DRAIN-MARKER") {
		t.Errorf("stderr tail = %q, want the newest marker after the burst", r.StderrTail)
	}
}

// MUST: SPEC-080 CDT-962 AC4 — the per-stream tails are bounded and the byte
// count is the structured reading's total.
func TestCDT962OutputTapKeepsBoundedTailAndTotal(t *testing.T) {
	var tap outputTap
	big := strings.Repeat("x", outputTailBytes+100) + "TAIL-MARKER"
	if n, err := tap.Write([]byte(big)); err != nil || n != len(big) {
		t.Fatalf("write = (%d, %v), want the full byte count and no error", n, err)
	}
	total, tail := tap.reading()
	if total != int64(len(big)) {
		t.Errorf("total = %d, want %d", total, len(big))
	}
	if len(tail) != outputTailBytes {
		t.Errorf("tail length = %d, want the bounded %d", len(tail), outputTailBytes)
	}
	if !strings.HasSuffix(tail, "TAIL-MARKER") {
		t.Errorf("tail = %q, want the newest bytes", tail)
	}
}
