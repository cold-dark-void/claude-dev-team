package chief

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// fakeShims is the scan's live-shim reading: the runs whose socket answers, the
// version each speaks, and the stops the chief asked for.
type fakeShims struct {
	mu      sync.Mutex
	live    map[string]ShimReport
	stopped []string
	stopErr map[string]error
}

func newFakeShims(live map[string]ShimReport) *fakeShims {
	return &fakeShims{live: live, stopErr: map[string]error{}}
}

func (f *fakeShims) Probe(runID string) (ShimReport, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rep, ok := f.live[runID]
	return rep, ok
}

func (f *fakeShims) Live() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for id := range f.live {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (f *fakeShims) Stop(runID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.stopErr[runID]; err != nil {
		return fmt.Errorf("stop the shim of run %s: %w", runID, err)
	}
	f.stopped = append(f.stopped, runID)
	delete(f.live, runID)
	return nil
}

func (f *fakeShims) stops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stopped...)
}

// adoptAgent is the takeover seam with the shim reattach verb (SPEC-044
// CDT-829 AC2): the reattach claims the lease and journals its stint, and
// writes no spawn intent — no new attempt.
type adoptAgent struct {
	*takeoverAgent
	mu       sync.Mutex
	adopts   []hostadapter.AdoptRequest
	inflight []int
}

func (f *adoptAgent) AdoptSupervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	if refusal := f.errs[req.RunID]; refusal != nil {
		return refusal
	}
	f.mu.Lock()
	f.adopts = append(f.adopts, hostadapter.AdoptRequest{
		RunID: req.RunID, Ticket: req.Ticket, Workflow: req.Workflow,
		Model: req.Model, Host: hostadapter.Host(req.Host)})
	// The capture the adapter handed the reattach is the run's session sink:
	// the in-flight id it carries is the one the shim reported.
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		f.inflight = append(f.inflight, cap.InflightRequestID())
	}
	f.mu.Unlock()

	m := run.New(eng, req.RunID)
	if clock := f.clock(); clock != nil {
		m.Now = clock
	}
	owner := takeoverOwnerOf()
	token, err := m.Claim(ctx, owner, req.Ticket, req.Workflow, req.Model)
	if err != nil {
		return err
	}
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	if st.Status == journal.StatusHalted {
		if err := m.Resume(ctx, owner, token); err != nil {
			return err
		}
	}
	prior, err := countStartIntents(eng, req.RunID)
	if err != nil {
		return err
	}
	return m.Stint(ctx, owner, token, "adopted attempt "+strconv.Itoa(prior))
}

func (f *adoptAgent) adopted() []hostadapter.AdoptRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hostadapter.AdoptRequest(nil), f.adopts...)
}

func (f *adoptAgent) inflightIDs() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.inflight...)
}

// newAdoptChief is newTakeoverChief over a node agent that carries the shim
// reattach verb.
func newAdoptChief(t *testing.T, eng *journal.Engine, ag *adoptAgent) *Chief {
	t.Helper()
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: ag},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 5 * time.Second
	c.baseCtx = context.WithValue(context.Background(), takeoverBaseKey, true)
	return c
}

// AC5: the sweep's decision is the journal's reading — a closed run's shim and
// a shim the journal knows no run for are stopped; a live, claimed, halted, or
// unreadable run stands.
func TestShimSweepVerdict(t *testing.T) {
	tests := []struct {
		name   string
		st     *journal.State
		err    error
		stop   bool
		reason string
	}{
		{"terminal run", &journal.State{Status: journal.StatusCompleted, Terminal: true},
			nil, true, "journal state completed"},
		{"unknown run", &journal.State{}, nil, true, "unknown to the journal"},
		{"nil state", nil, nil, true, "unknown to the journal"},
		{"running run", &journal.State{Status: journal.StatusRunning}, nil, false, ""},
		{"halted run", &journal.State{Status: journal.StatusHalted}, nil, false, ""},
		{"unreadable state", nil, context.DeadlineExceeded, false, ""},
	}
	for _, tc := range tests {
		stop, why := shimSweepVerdict(tc.st, tc.err)
		if stop != tc.stop || why != tc.reason {
			t.Errorf("%s: verdict = (%v, %q), want (%v, %q)",
				tc.name, stop, why, tc.stop, tc.reason)
		}
	}
}

// AC5: at startup the shims of runs the journal closed are stopped through
// their own sockets, and the scan says so on chiefd's stdout once. Every shim
// here carries this chief's journal as its owner (SPEC-052 CDT-841 AC2) — the
// owner gate is what makes the stop legal.
func TestSweepShimsStopsTheOrphans(t *testing.T) {
	log := captureTakeoverLog(t)
	eng := newEngine(t)
	seedCompleted(t, eng, "r-done")
	seedTakeoverRunning(t, eng, "r-live", takeoverOwner, "grok")
	own := eng.Path()
	shims := newFakeShims(map[string]ShimReport{
		"r-done":  {Version: ShimProtocolVersion, PID: 11, Owner: own},
		"r-live":  {Version: ShimProtocolVersion, PID: 22, Owner: own},
		"r-ghost": {Version: ShimProtocolVersion, PID: 33, Owner: own},
		"r-stuck": {Version: ShimProtocolVersion, PID: 44, Owner: own},
	})
	shims.stopErr["r-stuck"] = os.ErrPermission
	c := newTakeoverChief(t, eng, &takeoverAgent{}, &fakePhone{})
	c.Shims = shims

	c.sweepShims()
	got := strings.Join(shims.stops(), ",")
	if got != "r-done,r-ghost" {
		t.Errorf("stopped shims = %q, want the terminal run and the unknown run", got)
	}
	lines := log.String()
	if !strings.Contains(lines, "shim sweep: stopped the orphan shim of run r-done") {
		t.Errorf("the sweep named no line for the terminal run: %q", lines)
	}
	if !strings.Contains(lines, "r-ghost (unknown to the journal)") {
		t.Errorf("the sweep never named the unknown run: %q", lines)
	}
	if strings.Contains(lines, "r-live") {
		t.Errorf("the sweep touched a live run's shim: %q", lines)
	}
	if !strings.Contains(lines, "r-stuck") {
		t.Errorf("a failed stop was swallowed: %q", lines)
	}

	// The scan repeats: the same line lands on chiefd's stdout once.
	log.Reset()
	c.sweepShims()
	if strings.Contains(log.String(), "run r-done") {
		t.Errorf("the sweep repeated its line on the second pass: %q", log.String())
	}
}

// AC5: with no shim reading at all the sweep is silent and stops nothing — the
// pre-CDT-829 chief.
func TestSweepShimsWithNoShimReading(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	c := newTakeoverChief(t, eng, &takeoverAgent{}, &fakePhone{})
	c.Shims = nil
	c.sweepShims()
}

// AC1/AC2: two chiefds share one shim root over two journals. The second chief's
// sweep reads each shim's ownership record and stops nothing the first chief
// owns: the foreign shim stands and stays attached, and the log names the skip,
// never a stop. This is the CDT-834 incident at the sweep seam.
func TestSweepShimsSkipsAShimOfAnotherJournal(t *testing.T) {
	log := captureTakeoverLog(t)
	engA := newEngine(t)
	seedTakeoverRunning(t, engA, "r-a", takeoverOwner, "grok")
	// The second chiefd reads a different journal and knows no run r-a: the
	// journal reading alone rules it "unknown" and stops it.
	engB := newEngine(t)
	shims := newFakeShims(map[string]ShimReport{
		"r-a": {Version: ShimProtocolVersion, PID: 11, Owner: engA.Path()},
	})
	cA := newTakeoverChief(t, engA, &takeoverAgent{}, &fakePhone{})
	cA.Shims = shims
	cB := newTakeoverChief(t, engB, &takeoverAgent{}, &fakePhone{})
	cB.Shims = shims

	cB.sweepShims()

	if got := shims.stops(); len(got) != 0 {
		t.Errorf("the second chief stopped %v, want nothing: run r-a belongs to journal %s (AC1)",
			got, engA.Path())
	}
	want := fmt.Sprintf("shim sweep: skipped the shim of run r-a (owned by journal %s)",
		engA.Path())
	if lines := log.String(); !strings.Contains(lines, want) {
		t.Errorf("the sweep named no skip: %q, want %q", lines, want)
	}
	if strings.Contains(log.String(), "stopped") {
		t.Errorf("the sweep claims a stop of a foreign shim: %q", log.String())
	}

	// The first chief's sweep reads the record as its own and leaves its live
	// run standing: the shim is never stopped and the run keeps its attachment.
	cA.sweepShims()
	if _, ok := shims.Probe("r-a"); !ok {
		t.Error("the first chief's shim stopped answering")
	}
	if got := shims.stops(); len(got) != 0 {
		t.Errorf("the first chief stopped its own live run's shim: %v", got)
	}

	// The scan repeats every tick: the skip line lands once per process.
	log.Reset()
	cB.sweepShims()
	if strings.Contains(log.String(), "r-a") {
		t.Errorf("the sweep repeated its skip line: %q", log.String())
	}
}

// AC3: an ownerless shim — a shim a pre-CDT-841 chief spawned — is never
// stopped by the sweep, not even for a run this journal closed. Only the
// takeover pass of its own journal decides about it, so the sweep says nothing.
func TestSweepShimsNeverStopsAnOwnerlessShim(t *testing.T) {
	log := captureTakeoverLog(t)
	eng := newEngine(t)
	seedCompleted(t, eng, "r-old")
	shims := newFakeShims(map[string]ShimReport{
		"r-old": {Version: ShimProtocolVersion, PID: 11},
	})
	c := newTakeoverChief(t, eng, &takeoverAgent{}, &fakePhone{})
	c.Shims = shims

	c.sweepShims()

	if got := shims.stops(); len(got) != 0 {
		t.Errorf("the sweep stopped %v, want nothing: an ownerless shim stands (AC3)", got)
	}
	if lines := log.String(); lines != "" {
		t.Errorf("the sweep logged %q, want silence for an ownerless shim (AC3)", lines)
	}
}

// AC5: a shim another journal owns is never reattached. The run takes the
// CDT-660 road and the report names the foreign journal as the reason.
func TestTakeoverRefusesAShimOfAnotherJournal(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	runID := "r-grok"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	ag := &adoptAgent{takeoverAgent: &takeoverAgent{now: takeoverClock(30 * time.Second)}}
	c := newAdoptChief(t, eng, ag)
	foreign := filepath.Join(t.TempDir(), "run.db")
	c.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion, PID: 4242, Owner: foreign}})
	c.Now = takeoverClock(30 * time.Second)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != runID {
		t.Errorf("taken = %v, want the re-spawn of the refused run (%s)", got, joinReport(rep))
	}
	if reason := rep.Taken[0].Reason; !strings.Contains(reason, foreign) ||
		!strings.Contains(reason, "CDT-841 AC5") {
		t.Errorf("the report line names no ownership refusal: %q", reason)
	}
	if got := len(ag.adopted()); got != 0 {
		t.Errorf("adopts = %d, want none: the shim belongs to another journal (AC5)", got)
	}
	if got := len(ag.recorded()); got != 1 {
		t.Errorf("re-spawns = %d, want the CDT-660 road", got)
	}
}

// AC2: a live shim answers for a selected run, so the scan reattaches. No
// spawn runs, the attempt count is unchanged, and the in-flight id the shim
// reports rides the reattach.
func TestTakeoverAdoptsARunWithALiveShim(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	runID := "r-grok"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	before := startIntents(t, eng, runID)
	ag := &adoptAgent{takeoverAgent: &takeoverAgent{now: takeoverClock(30 * time.Second)}}
	c := newAdoptChief(t, eng, ag)
	c.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion, PID: 4242, RequestID: 7}})
	c.Now = takeoverClock(30 * time.Second)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != runID {
		t.Errorf("taken = %v, want the run with the live shim (%s)", got, joinReport(rep))
	}
	line := rep.Taken[0]
	if !strings.Contains(line.Reason, "reattached to the live shim") ||
		!strings.Contains(line.Reason, "4242") {
		t.Errorf("the report line names no reattach: %q", line.Reason)
	}
	if got := ag.recorded(); len(got) != 0 {
		t.Errorf("re-spawns = %d, want none: the shim's runner is already working", len(got))
	}
	adopts := ag.adopted()
	if len(adopts) != 1 {
		t.Fatalf("adopts = %d, want 1", len(adopts))
	}
	if adopts[0].Host != hostadapter.HostGrok || adopts[0].Ticket != takeoverTicket {
		t.Errorf("the reattach carried %+v, want the journaled work", adopts[0])
	}
	if got := ag.inflightIDs(); len(got) != 1 || got[0] != 7 {
		t.Errorf("the reattach's capture holds in-flight id %v, want the shim's 7 (AC2)", got)
	}
	if got := startIntents(t, eng, runID); got != before {
		t.Errorf("spawn intents = %d, want %d: the reattach spends no attempt (AC2)",
			got, before)
	}
	if got := countRows(t, eng, runID, journal.KindLeaseAcquire, ""); got != 1 {
		t.Errorf("lease_acquired rows = %d, want the adoption's takeover row (AC2)", got)
	}
}

// AC7: a socket that speaks a version this chiefd does not speak is refused.
// The run takes the CDT-660 re-spawn and the report names why.
func TestTakeoverRefusesAShimVersionItDoesNotSpeak(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	runID := "r-grok"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	ag := &adoptAgent{takeoverAgent: &takeoverAgent{now: takeoverClock(30 * time.Second)}}
	c := newAdoptChief(t, eng, ag)
	c.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion + 1, PID: 4242}})
	c.Now = takeoverClock(30 * time.Second)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != runID {
		t.Errorf("taken = %v, want the re-spawn of the refused run (%s)", got, joinReport(rep))
	}
	if reason := rep.Taken[0].Reason; !strings.Contains(reason, "socket version 2") ||
		!strings.Contains(reason, "AC7") {
		t.Errorf("the report line names no version refusal: %q", reason)
	}
	if got := len(ag.adopted()); got != 0 {
		t.Errorf("adopts = %d, want none: the version pin refused the socket", got)
	}
	if got := len(ag.recorded()); got != 1 {
		t.Errorf("re-spawns = %d, want the AC5 fallback", got)
	}
	if got := startIntents(t, eng, runID); got != 2 {
		t.Errorf("spawn intents = %d, want the re-spawn's attempt 2", got)
	}
}

// AC2: the reattach rides the matrix's stream cell — a host whose
// headless-streaming row is documentation-only is never adopted, and the
// matrix gains no cell for the reattach.
func TestTakeoverAdoptIsGatedByTheStreamCapability(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	runID := "r-miniswe"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "mini-swe")
	ag := &adoptAgent{takeoverAgent: &takeoverAgent{now: takeoverClock(30 * time.Second)}}
	c := newAdoptChief(t, eng, ag)
	c.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion, PID: 4242}})
	c.Now = takeoverClock(30 * time.Second)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if len(ag.adopted()) != 0 {
		t.Errorf("adopts = %d, want none: mini-swe has no stream cell (AC2)", len(ag.adopted()))
	}
	if len(rep.Taken) != 0 {
		t.Errorf("taken = %v, want the matrix refusal the scan gave before CDT-829",
			runIDsOf(rep.Taken))
	}
	if reason := joinReport(rep); strings.Contains(reason, "reattached") {
		t.Errorf("the report claims a reattach the matrix refuses: %q", reason)
	}
	if !strings.Contains(joinReport(rep), "mini-swe") {
		t.Errorf("the report names no matrix refusal for the host: %q", joinReport(rep))
	}
}

// AC2: the stream-cell gate is the matrix reading, host by host.
func TestStreamRoutePredicate(t *testing.T) {
	tests := []struct {
		host hostadapter.Host
		want bool
	}{
		{hostadapter.HostClaudeCode, true},
		{hostadapter.HostGrok, true},
		{hostadapter.HostOmp, true},
		{hostadapter.HostMiniSwe, false},
		{hostadapter.Host("no-such-host"), false},
	}
	for _, tc := range tests {
		if got := hostadapter.StreamRoute(tc.host); got != tc.want {
			t.Errorf("StreamRoute(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

// AC2/AC7: the production shim reading is the run store's socket directory —
// the version, pid, and in-flight id it answers, the refusal of a version this
// chiefd does not speak, and the stale socket no shim serves.
func TestShimSocketsReadTheRunStore(t *testing.T) {
	dir := shortStoreRoot(t)
	t.Setenv("DEVTEAM_MROOT", dir)
	sock, err := shim.SocketPath("r-live")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shim.MakeRunDir("r-live"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	owner := filepath.Join(dir, ".claude", "runs", "run.db")
	done := make(chan error, 1)
	go func() {
		done <- shim.Serve(ctx, shim.Config{Spec: shim.Spec{
			RunID: "r-live", Command: "sh", Args: []string{"-c", "sleep 30"},
			Owner: owner,
		}, SocketPath: sock, Logf: func(string, ...any) {}})
	}()

	s := newShimSockets(journal.MROOT)
	deadline := time.Now().Add(10 * time.Second)
	var rep ShimReport
	var ok bool
	for {
		rep, ok = s.Probe("r-live")
		if ok && rep.PID > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shim socket never answered: %+v", rep)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rep.Version != ShimProtocolVersion {
		t.Errorf("the shim speaks version %d, want %d", rep.Version, ShimProtocolVersion)
	}
	if rep.Owner != owner {
		t.Errorf("the shim names owner %q, want the spawning journal %q (CDT-841 AC2)",
			rep.Owner, owner)
	}
	if got := s.Live(); strings.Join(got, ",") != "r-live" {
		t.Errorf("Live() = %v, want the one live shim", got)
	}
	if _, ok := s.Probe("r-absent"); ok {
		t.Error("a run with no socket answered a shim")
	}
	// A run id that names a path is never a socket lookup (AC7: local paths,
	// closed to traversal).
	if _, ok := s.Probe("../escape"); ok {
		t.Error("a path-shaped run id answered a shim")
	}

	if err := s.Stop("r-live"); err != nil {
		t.Fatalf("stop the shim: %v", err)
	}
	select {
	case err := <-done:
		if err != nil && !strings.Contains(err.Error(), "terminated") {
			t.Errorf("the shim ended in an unexpected error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the shim never ended with its runner")
	}
	if _, ok := s.Probe("r-live"); ok {
		t.Error("a stopped shim still answered the scan")
	}
}

// AC7: the socket pins its version on every frame, so a shim of another version
// answers nothing this chiefd can use — the scan reads it as no shim and the
// run takes the AC5 road.
func TestShimSocketOfAnotherVersionIsSilent(t *testing.T) {
	dir := shortStoreRoot(t)
	t.Setenv("DEVTEAM_MROOT", dir)
	if _, err := shim.MakeRunDir("r-old"); err != nil {
		t.Fatal(err)
	}
	path, err := shim.SocketPath("r-old")
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		// Speak the socket's shape: read the request, answer, then hold the
		// connection open until the client leaves. Closing with the request
		// still unread resets the peer and drops the answer.
		_, _ = shim.NewLineReader(conn).ReadLine()
		_, _ = conn.Write([]byte(`{"ok":true,"version":99,"pid":4242,"running":true}` + "\n"))
		_, _ = io.Copy(io.Discard, conn)
	}()
	if _, ok := newShimSockets(journal.MROOT).Probe("r-old"); !ok {
		t.Fatal("a shim socket that answered was read as no shim")
	}
}

// The socket directory resolves under the run store, the same git-ignored tree
// the journal and the pidfiles live in (AC7: local-only, private).
func TestShimSocketPathIsUnderTheRunStore(t *testing.T) {
	dir := t.TempDir()
	s := newShimSockets(func() (string, error) { return dir, nil })
	path, err := s.socketPath("CDT-829")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, ".claude", "runs", "shim", "CDT-829", "shim.sock")
	if path != want {
		t.Errorf("socket path = %q, want %q", path, want)
	}
	if _, err := s.socketPath("../escape"); err != nil {
		t.Errorf("a path-shaped run id resolved: %v", err)
	}
}

// shortStoreRoot is a record root shallow enough to bind a shim socket: the
// socket path carries the whole root, and a deep $TMPDIR (a macos lane, a
// nested checkout) passes the unix socket limit. The top of the temp tree is
// where a real node's shallow $MROOT lives — the ride tests' rideRoot shape.
func shortStoreRoot(t *testing.T) string {
	t.Helper()
	root := os.TempDir()
	if i := strings.Index(root[1:], "/"); i >= 0 {
		root = root[:1+i]
	}
	dir, err := os.MkdirTemp(root, "dt")
	if err != nil {
		t.Fatalf("temp root %s: %v", root, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// claimOnlyAgent is the swallow shape SPEC-044 CDT-840 AC1 names: the reattach
// claims the lease — the takeover's own first write — and the row that names the
// road never lands. This is the shape the 2026-12-15 upgrade left CDT-828 and
// CDT-742-r3 in: a claim row, and nothing after it.
type claimOnlyAgent struct{ *adoptAgent }

func (f *claimOnlyAgent) AdoptSupervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	m := run.New(eng, req.RunID)
	if clock := f.clock(); clock != nil {
		m.Now = clock
	}
	if _, err := m.Claim(ctx, takeoverOwnerOf(), req.Ticket, req.Workflow, req.Model); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

// AC1 (SPEC-044 CDT-840): a pass reports a run taken on the row its road writes,
// never on its own claim row. "Taken" is the bucket that writes no report line,
// so a claim counted as proof swallows the run (SPEC-044 S1).
func TestTakeoverNeverReportsTakenFromTheClaimRow(t *testing.T) {
	log := captureTakeoverLog(t)
	eng := newEngine(t)
	const runID = "r-grok"
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	ag := &claimOnlyAgent{adoptAgent: &adoptAgent{
		takeoverAgent: &takeoverAgent{now: takeoverClock(30 * time.Second)}}}
	base, cancelBase := context.WithCancel(context.Background())
	t.Cleanup(cancelBase)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: ag},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 200 * time.Millisecond
	c.baseCtx = context.WithValue(base, takeoverBaseKey, true)
	c.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion, PID: 4242}})
	c.Now = takeoverClock(30 * time.Second)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); len(got) != 0 {
		t.Errorf("taken = %v, want none: the takeover's own claim row is not the proof (%s)",
			got, joinReport(rep))
	}
	if got := runIDsOf(rep.Unconfirmed); strings.Join(got, ",") != runID {
		t.Errorf("unconfirmed = %v, want the run whose road row never landed (%s)",
			got, joinReport(rep))
	}
	if n := countRows(t, eng, runID, journal.KindLeaseAcquire, ""); n == 0 {
		t.Errorf("the pass wrote no claim row, so it never reached the run")
	}
	if line := log.String(); !strings.Contains(line, "takeover unconfirmed: run "+runID) {
		t.Errorf("the pass wrote no report line for the run: %q", line)
	}
}
