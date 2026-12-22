package testutil

import (
	"context"
	"sync"
	"testing"
)

// ShimServeResult is one fixture shim's Serve result, carried to the two readers
// it has: the readiness wait, which must name a Serve that died at the bind, and
// the cleanup, which must report how the shim ended. The write of Err happens
// before the close of Done, so a reader that observed the close reads it under
// the channel's own ordering — and both events are closes, so every reader is
// answered and no read can drain the event out from under the next one
// (SPEC-060 CDT-891 AC3).
type ShimServeResult struct {
	ready chan struct{}
	Done  chan struct{}
	Err   error
}

// AwaitReady answers true when the shim reported ready and false when Serve
// ended first. Both are closes, so the answer needs no poll, no deadline, and no
// drain: a fixture that reads it, and a cleanup that reads Done after it, meet
// the same event twice.
func (r *ShimServeResult) AwaitReady() bool {
	select {
	case <-r.ready:
		return true
	case <-r.Done:
		return false
	}
}

// ServeShim is the shim-serve half of the socket fixtures: the Serve goroutine
// over serve, with the shim's ready event wired onto its log sink. Serve ignores
// its context — the shim ends with its runner — so a Serve that dies at the bind
// is named by the result, never discarded (SPEC-060 CDT-866 AC2).
//
// The ready event is the shim's started line (startedLog), written once the
// socket is bound, the runner is spawned, and the accept loop runs. logf is the
// shim's own sink as the caller set it — nil meaning the sink that drops every
// line — and the wrapped sink is handed to serve, which installs it in the
// shim's Config, so a test that reads the shim's log keeps seeing every line.
//
// The shim's own shape (Config, Serve, StartedLog) stays on the caller's side:
// this package is imported by the shim suite, so it cannot import the shim.
func ServeShim(t *testing.T, startedLog string, logf func(format string, args ...any),
	serve func(ctx context.Context, logf func(format string, args ...any)) error) *ShimServeResult {
	t.Helper()
	next := logf
	if next == nil {
		next = func(string, ...any) {}
	}
	res := &ShimServeResult{ready: make(chan struct{}), Done: make(chan struct{})}
	var readyOnce sync.Once
	wrapped := func(format string, args ...any) {
		// The sink first, the event second: a test that reads what its own sink
		// collected stands behind the close of ready.
		next(format, args...)
		if format == startedLog {
			readyOnce.Do(func() { close(res.ready) })
		}
	}
	go func() {
		res.Err = serve(t.Context(), wrapped)
		close(res.Done)
	}()
	return res
}

// StartShimServe is ServeShim plus the readiness wait every socket fixture
// makes: it fails the test naming a Serve that ended before the shim was ready,
// with no poll and no deadline (SPEC-060 CDT-891 AC3).
func StartShimServe(t *testing.T, label, startedLog string,
	logf func(format string, args ...any),
	serve func(ctx context.Context, logf func(format string, args ...any)) error) *ShimServeResult {
	t.Helper()
	res := ServeShim(t, startedLog, logf, serve)
	if !res.AwaitReady() {
		t.Fatalf("the shim's Serve ended before it served %s: %v", label, res.Err)
	}
	return res
}
