package testutil

import (
	"context"
	"errors"
	"testing"
)

// theStartedLine is the started line a fixture's fake Serve logs when it is
// ready — shim.StartedLog's shape, standing in for it here (the shim suite
// imports this package, so this one cannot import the shim).
const theStartedLine = "shim %s: runner pid %d owns %s on %s (scope %s)"

// SPEC-060 CDT-891 AC3: readiness is the started line, the failure is Serve's
// own end, and the result answers every reader. A Serve that dies at the bind is
// named at once and its end stays readable, so the fixture's cleanup meets no
// channel with no sender and the package never hangs to its timeout.
func TestShimServeResultNamesAServeThatEndedBeforeReady(t *testing.T) {
	want := errors.New("bind: invalid argument")
	res := ServeShim(t, theStartedLine, nil,
		func(context.Context, func(string, ...any)) error { return want })
	if res.AwaitReady() {
		t.Fatal("a Serve that ended before the started line read as ready")
	}
	if res.Err != want {
		t.Fatalf("the Serve result = %v, want %v", res.Err, want)
	}
	<-res.Done
	<-res.Done // the cleanup's read of the same event, twice over
}

// SPEC-060 CDT-891 AC3: the readiness event is the started line, the wrapped
// sink keeps forwarding to the caller's sink (what a log-reading test depends
// on), and Serve's result reaches the fixture's cleanup.
func TestStartShimServeAnswersReadyAndCarriesTheServeResult(t *testing.T) {
	var logged []string
	end := make(chan struct{})
	res := StartShimServe(t, "/run/shim.sock", theStartedLine,
		func(format string, args ...any) { logged = append(logged, format) },
		func(_ context.Context, logf func(string, ...any)) error {
			// The shim's sink is the wrapped one: the started line is the ready
			// event, and the caller's sink stays the caller's, still.
			logf(theStartedLine, "run", 1, "sh", "/run/shim.sock", "")
			<-end
			return errors.New("the runner exited")
		})
	if len(logged) != 1 || logged[0] != theStartedLine {
		t.Fatalf("the caller's sink = %v, want the started line forwarded", logged)
	}
	close(end)
	<-res.Done
	if res.Err == nil {
		t.Error("the Serve result is empty while Serve reported an end")
	}
}
