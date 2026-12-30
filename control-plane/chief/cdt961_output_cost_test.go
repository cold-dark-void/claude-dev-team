package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// MUST: SPEC-074 AC5 — incremental reads preserve the full-scan timestamp
// answer across appends, partial lines, replacement, and shrink.
func TestCdt961IncrementalFullScanParity(t *testing.T) {
	dir := t.TempDir()
	transcript := filepath.Join(dir, "chat_history.jsonl")
	updatesPath := filepath.Join(dir, sessionUpdatesFile)
	lines := []string{
		timestampFixtureToolResult,
		`{"type":"reasoning","summary":[{"text":"think"}]}`,
		`{"type":"assistant","content":"hello"}`,
		`{"type":"assistant","content":"missing"}`,
	}
	ts := func(us int64) *int64 { return &us }
	initial := []string{
		cdt961Update(ts(100), "tool_call", "call-1", "", ""),
		cdt961Update(ts(200), "tool_call_update", "call-1", "completed", ""),
		cdt961Update(ts(300), "tool_call_update", "call-1", "running", ""),
		cdt961Update(ts(400), "agent_thought_chunk", "", "", "think"),
		cdt961Update(ts(500), "agent_message_chunk", "", "", "think"),
		cdt961Update(ts(600), "agent_message_chunk", "", "", "hello"),
	}
	writeFile(t, updatesPath, strings.Join(initial, "\n")+"\n")
	cdt961AssertFullScanParity(t, transcript, updatesPath, lines)

	// A valid final record can arrive without its newline; an incomplete JSON
	// prefix must remain unread until the rest of the line arrives.
	partial := cdt961Update(ts(700), "tool_call_update", "call-1", "completed", "")
	f, err := os.OpenFile(updatesPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	cut := len(partial) / 2
	if _, err := f.WriteString(partial[:cut]); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	cdt961AssertFullScanParity(t, transcript, updatesPath, lines)
	f, err = os.OpenFile(updatesPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(partial[cut:] + "\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	cdt961AssertFullScanParity(t, transcript, updatesPath, lines)

	// The last matching update wins even when its host timestamp is absent.
	f, err = os.OpenFile(updatesPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(cdt961Update(ts(800), "agent_message_chunk", "", "", "think") + "\n" +
		cdt961Update(nil, "tool_call_update", "call-1", "completed", "") + "\n")
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	cdt961AssertFullScanParity(t, transcript, updatesPath, lines)

	// Rename replacement and in-place shrink both invalidate the old offset
	// and its correlation keys.
	replacement := filepath.Join(dir, "updates.replace")
	writeFile(t, replacement, strings.Join([]string{
		cdt961Update(ts(900), "tool_call", "call-1", "", ""),
		cdt961Update(ts(1000), "tool_call_update", "call-1", "completed", ""),
		cdt961Update(ts(1100), "agent_message_chunk", "", "", "think"),
	}, "\n")+"\n")
	if err := os.Rename(replacement, updatesPath); err != nil {
		t.Fatal(err)
	}
	cdt961AssertFullScanParity(t, transcript, updatesPath, lines)
	writeFile(t, updatesPath, cdt961Update(ts(1200), "tool_call_update", "call-1", "completed", "")+"\n")
	cdt961AssertFullScanParity(t, transcript, updatesPath, lines)
	writeFile(t, updatesPath, cdt961Update(ts(1300), "tool_call_update", "call-1", "completed", ""))
	cdt961AssertFullScanParity(t, transcript, updatesPath, lines)
}

// MUST: SPEC-074 AC2/AC5 bounded-window resolution — a cold read or replacement
// larger than OutputByteCap indexes only the tail. The early record's full-scan
// stamp is accepted loss for that index lifetime; the tail record must retain
// full-scan parity.
func TestCdt961IncrementalLargeFileParity(t *testing.T) {
	dir := t.TempDir()
	transcript := filepath.Join(dir, "chat_history.jsonl")
	updatesPath := filepath.Join(dir, sessionUpdatesFile)
	lines := []string{
		`{"type":"tool_result","tool_call_id":"early"}`,
		`{"type":"tool_result","tool_call_id":"tail"}`,
	}
	ts := func(us int64) *int64 { return &us }
	early := cdt961Update(ts(100), "tool_call_update", "early", "completed", "")
	tail := cdt961Update(ts(200), "tool_call_update", "tail", "completed", "")
	padding := cdt961Update(nil, "agent_message_chunk", "", "", "padding")
	content := early + "\n" + strings.Repeat(padding+"\n", (2*OutputByteCap)/len(padding)+1) + tail + "\n"
	writeFile(t, updatesPath, content)
	cdt961AssertLargeFileTailWindow(t, transcript, updatesPath, lines)

	replacement := filepath.Join(dir, "updates.replace")
	writeFile(t, replacement, content)
	if err := os.Rename(replacement, updatesPath); err != nil {
		t.Fatal(err)
	}
	cdt961AssertLargeFileTailWindow(t, transcript, updatesPath, lines)
}

func cdt961AssertLargeFileTailWindow(t *testing.T, transcript, updatesPath string, lines []string) {
	t.Helper()
	want := cdt961StampAll(t, lines, cdt961FullUpdates(t, updatesPath))
	if want[0] == lines[0] {
		t.Fatal("large-file fixture did not stamp the early record in the full scan")
	}
	got := stampGrokOutputLines(transcript, append([]string(nil), lines...))
	if got[0] != lines[0] {
		t.Fatalf("early record gained an unexpected tail-window stamp: got %q, want %q", got[0], lines[0])
	}
	if got[1] != want[1] {
		t.Fatalf("tail record differs from full scan: got %q, want %q", got[1], want[1])
	}
	compatibleLines := cdt961CompatLines(t, transcript, lines)
	if !reflect.DeepEqual(compatibleLines, got) {
		t.Fatalf("compatibility slice differs from incremental tail window:\n got: %q\nwant: %q", compatibleLines, got)
	}
}

func cdt961StampAll(t *testing.T, lines []string, updates []grokOutputUpdate) []string {
	t.Helper()
	out := append([]string(nil), lines...)
	for i := range out {
		out[i] = stampGrokOutputLine(out[i], updates)
	}
	return out
}

func cdt961CompatLines(t *testing.T, transcript string, lines []string) []string {
	t.Helper()
	updates, err := readGrokOutputUpdates(transcript)
	if err != nil {
		t.Fatal(err)
	}
	return cdt961StampAll(t, lines, updates)
}

// MUST: SPEC-074 AC2 — a 500 MB updates file costs less than 1 MB on the
// first output request and zero bytes on an unchanged subsequent request.
func TestCdt961OutputRequestReadsLessThanOneMegabyte(t *testing.T) {
	home := useGrokRoots(t)
	transcript := grokTranscriptPath(home, outputSession)
	writeFile(t, transcript, timestampFixtureToolResult+"\n")
	updatesPath := filepath.Join(filepath.Dir(transcript), sessionUpdatesFile)
	const size = int64(500 << 20)
	cdt961WriteSparseUpdates(t, updatesPath, size)

	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedHostedRun(t, eng, "r-cdt961-byte", "r-cdt961-byte", "grok", outputSession, "the premise")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	oldReadAt := grokOutputReadAt
	var readBytes int64
	grokOutputReadAt = func(file *os.File, buf []byte, off int64) (int, error) {
		n, err := oldReadAt(file, buf, off)
		readBytes += int64(n)
		return n, err
	}
	t.Cleanup(func() { grokOutputReadAt = oldReadAt })

	tail := getTail(t, srv, "/v1/runs/r-cdt961-byte/output")
	if len(tail.Lines) != 1 || !strings.Contains(tail.Lines[0], `"timestamp":"2023-11-14T22:13:20.123Z"`) {
		t.Fatalf("tail = %+v, want the recorded timestamp", tail)
	}
	if readBytes >= 1<<20 {
		t.Fatalf("first output request read %d bytes from a 500 MB updates file", readBytes)
	}
	first := readBytes
	readBytes = 0
	_ = getTail(t, srv, "/v1/runs/r-cdt961-byte/output")
	if readBytes != 0 {
		t.Fatalf("unchanged second request read %d bytes, want zero (first request read %d)", readBytes, first)
	}
	frames := []outputEvent{{data: mustMarshalOutputLine(t, timestampFixtureToolResult)}}
	stampGrokOutputFrames(frames, transcript)
	if readBytes != 0 {
		t.Fatalf("unchanged stream stamp read %d updates bytes, want zero", readBytes)
	}
	var frame outputLineFrame
	if err := json.Unmarshal(frames[0].data, &frame); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(frame.Line, `"timestamp":"2023-11-14T22:13:20.123Z"`) {
		t.Fatalf("stream line = %q, want the recorded timestamp", frame.Line)
	}
}

// MUST: SPEC-074 AC3 — indexing visits each newly read update once and each
// output record once, rather than scanning updates once per record.
func TestCdt961IndexedCorrelationVisitsOnce(t *testing.T) {
	dir := t.TempDir()
	transcript := filepath.Join(dir, "chat_history.jsonl")
	updatesPath := filepath.Join(dir, sessionUpdatesFile)
	const updates = 200
	const records = 1000
	rows := make([]string, 0, updates)
	for i := 0; i < updates; i++ {
		rows = append(rows, cdt961Update(cdt961Int64Pointer(int64(1000+i)), "tool_call_update", "call-1", "completed", ""))
	}
	writeFile(t, updatesPath, strings.Join(rows, "\n")+"\n")

	grokOutputIndexMu.Lock()
	idx, err := readGrokOutputUpdateIndexLocked(transcript)
	if err != nil {
		grokOutputIndexMu.Unlock()
		t.Fatal(err)
	}
	record := grokOutputRecord{Type: "tool_result", ToolCallID: "call-1"}
	for i := 0; i < records; i++ {
		_ = grokOutputTimestampIndexed(record, idx)
	}
	visits, lookups := idx.updateVisits, idx.recordLookups
	grokOutputIndexMu.Unlock()
	if visits != updates {
		t.Fatalf("update visits = %d, want %d (records × updates would be %d)", visits, updates, records*updates)
	}
	if lookups != records {
		t.Fatalf("record lookups = %d, want %d", lookups, records)
	}
}

// MUST: SPEC-074 AC4 — the exported bound rejects an over-budget synthetic
// reading and scales when CI requests the documented load allowance.
func TestCdt961P95BoundRejectsOverBudget(t *testing.T) {
	t.Setenv("CI", "")
	samples := make([]time.Duration, 20)
	for i := range samples {
		samples[i] = 2 * RunsP95Budget
	}
	reading := p95(samples)
	if !P95OverBudget(reading, RunsP95Budget) {
		t.Fatalf("synthetic p95 = %s was not rejected by %s", reading, P95Bound(RunsP95Budget))
	}
	if P95OverBudget(RunsP95Budget/2, RunsP95Budget) {
		t.Fatal("an under-budget synthetic reading was rejected")
	}
	t.Setenv("CI", "1")
	if got := P95Bound(time.Second); got < time.Second {
		t.Fatalf("CI bound = %s, want at least the unscaled second", got)
	}
}

func cdt961WriteSparseUpdates(tb testing.TB, path string, size int64) {
	tb.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		tb.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		tb.Fatal(err)
	}
	line := "\n" + cdt961Update(cdt961Int64Pointer(1700000000123456), "tool_call_update", "call-1", "completed", "") + "\n"
	if _, err := f.WriteAt([]byte(line), size-int64(len(line))); err != nil {
		_ = f.Close()
		tb.Fatal(err)
	}
	if err := f.Close(); err != nil {
		tb.Fatal(err)
	}
}

func cdt961Update(us *int64, sessionUpdate, toolCallID, status, text string) string {
	raw, _ := json.Marshal(map[string]any{
		"timestamp_us": us,
		"params": map[string]any{"update": map[string]any{
			"sessionUpdate": sessionUpdate,
			"toolCallId":    toolCallID,
			"status":        status,
			"content":       map[string]any{"text": text},
		}},
	})
	return string(raw)
}

func cdt961Int64Pointer(v int64) *int64 { return &v }

func mustMarshalOutputLine(t *testing.T, line string) []byte {
	t.Helper()
	raw, err := json.Marshal(outputLineFrame{Line: line})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func cdt961FullUpdates(t *testing.T, path string) []grokOutputUpdate {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []grokOutputUpdate
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var update grokOutputUpdate
		if json.Unmarshal([]byte(line), &update) == nil {
			out = append(out, update)
		}
	}
	return out
}

func cdt961AssertFullScanParity(t *testing.T, transcript, updatesPath string, lines []string) {
	t.Helper()
	want := cdt961StampAll(t, lines, cdt961FullUpdates(t, updatesPath))
	got := stampGrokOutputLines(transcript, append([]string(nil), lines...))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("incremental lines differ from full scan:\n got: %q\nwant: %q", got, want)
	}
	compatibleLines := cdt961CompatLines(t, transcript, lines)
	if !reflect.DeepEqual(compatibleLines, want) {
		t.Fatalf("compatibility slice differs from full scan:\n got: %q\nwant: %q", compatibleLines, want)
	}
}

// MUST: SPEC-074 AC1/AC4 — the seeded 151-run, about-600k-event incident
// shape holds the exported p95 budgets under the simulated tab/output load.
func TestCdt961IncidentShapeP95(t *testing.T) {
	h := cdt961NewHarness(t)
	cdt961WarmHarness(t, h)
	cdt961AssertIncidentShape(t, h)
	cdt961AssertIncidentP95(t, h)
}

// MUST: SPEC-074 AC1/AC4 — BenchmarkCdt961IncidentShape runs the same seeded
// shape and p95 gate before timing the warm board read.
func BenchmarkCdt961IncidentShape(b *testing.B) {
	h := cdt961NewHarness(b)
	cdt961WarmHarness(b, h)
	cdt961AssertIncidentShape(b, h)
	cdt961AssertIncidentP95(b, h)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cdt961Get(b, h.srv.Client(), h.srv.URL, "/v1/runs")
	}
}

type cdt961Harness struct {
	eng   *journal.Engine
	chief *Chief
	srv   *httptest.Server
	home  string
}

func cdt961NewHarness(tb testing.TB) *cdt961Harness {
	tb.Helper()
	eng := newEngine(tb)
	home := tb.TempDir()
	useTranscriptRoots(tb, home, outputCwd)

	const runs = 151
	const bigRuns = 4
	const bigEvents = 100000
	const baseEvents = 1360
	total := 0
	for i := 0; i < runs; i++ {
		rows := baseEvents
		if i < bigRuns {
			rows = bigEvents
		}
		n, err := genRun(context.Background(), eng, genRunSpec{
			RunID: incidentRunID(i), Rows: rows, Active: i < bigRuns,
		})
		if err != nil {
			tb.Fatalf("generate %s: %v", incidentRunID(i), err)
		}
		total += n
	}
	if total < 590000 || total > 610000 {
		tb.Fatalf("generated %d events, want about 600000", total)
	}
	tb.Logf("CDT-961 fixture: %d runs, %d journal events, four live Grok sessions", runs, total)

	c := newTestChief(tb, eng, &fakeAgent{}, &fakeTickets{slug: "cdt961"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	tb.Cleanup(srv.Close)
	h := &cdt961Harness{eng: eng, chief: c, srv: srv, home: home}
	for i := 0; i < bigRuns; i++ {
		runID := incidentRunID(i)
		sessionID := fmt.Sprintf("01a1dead-0000-7000-8000-%012d", i+1)
		appendSeededEffect(tb, eng, runID, agent.EffectStart, map[string]any{
			"command": "/usr/local/bin/grok", "runner": "native", "attempt": 1,
		}, "cdt961:start:"+runID)
		appendSeededEffect(tb, eng, runID, agent.EffectSession, map[string]any{
			"session_id": sessionID, "attempt": 1,
		}, "cdt961:session:"+runID)
		cdt961WriteLiveGrok(tb, home, sessionID)
	}
	return h
}

func cdt961WriteLiveGrok(tb testing.TB, home, sessionID string) {
	tb.Helper()
	transcript := grokTranscriptPath(home, sessionID)
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte(timestampFixtureToolResult+"\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	updatesPath := filepath.Join(filepath.Dir(transcript), sessionUpdatesFile)
	cdt961WriteSparseUpdates(tb, updatesPath, 64<<20)
}

func cdt961GetContext(ctx context.Context, client *http.Client, base, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s answered %d: %s", path, resp.StatusCode, raw)
	}
	return raw, nil
}

func cdt961Get(tb testing.TB, client *http.Client, base, path string) []byte {
	tb.Helper()
	raw, err := cdt961GetContext(context.Background(), client, base, path)
	if err != nil {
		tb.Fatal(err)
	}
	return raw
}

func cdt961WarmHarness(tb testing.TB, h *cdt961Harness) {
	tb.Helper()
	for _, path := range []string{"/v1/runs", "/v1/checks"} {
		cdt961Get(tb, h.srv.Client(), h.srv.URL, path)
	}
	for i := 0; i < 4; i++ {
		cdt961Get(tb, h.srv.Client(), h.srv.URL, "/v1/runs/"+incidentRunID(i)+"/output")
	}
}

func cdt961AssertIncidentShape(tb testing.TB, h *cdt961Harness) {
	tb.Helper()
	var runs struct {
		Runs []json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(cdt961Get(tb, h.srv.Client(), h.srv.URL, "/v1/runs"), &runs); err != nil {
		tb.Fatal(err)
	}
	if len(runs.Runs) != 151 {
		tb.Fatalf("GET /v1/runs served %d rows, want 151", len(runs.Runs))
	}
	var checks struct {
		Checks []json.RawMessage `json:"checks"`
	}
	if err := json.Unmarshal(cdt961Get(tb, h.srv.Client(), h.srv.URL, "/v1/checks"), &checks); err != nil {
		tb.Fatal(err)
	}
	if len(checks.Checks) != 151 {
		tb.Fatalf("GET /v1/checks served %d rows, want 151", len(checks.Checks))
	}
}

type cdt961PollLoad struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
	errs   chan error
	h      *cdt961Harness
}

func cdt961StartPollLoad(h *cdt961Harness) *cdt961PollLoad {
	ctx, cancel := context.WithCancel(context.Background())
	load := &cdt961PollLoad{cancel: cancel, errs: make(chan error, 16), h: h}
	for tab := 0; tab < 2; tab++ {
		cdt961StartPollLoop(ctx, load, 5*time.Second, "/v1/runs", "/v1/checks")
	}
	for i := 0; i < 4; i++ {
		path := "/v1/runs/" + incidentRunID(i) + "/output"
		cdt961StartPollLoop(ctx, load, 2*time.Second, path)
	}
	return load
}

func cdt961StartPollLoop(ctx context.Context, load *cdt961PollLoad, interval time.Duration, paths ...string) {
	load.wg.Add(1)
	go func() {
		defer load.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for _, path := range paths {
					requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					_, err := cdt961GetContext(requestCtx, load.h.srv.Client(), load.h.srv.URL, path)
					cancel()
					if err != nil && ctx.Err() == nil {
						select {
						case load.errs <- err:
						default:
						}
						return
					}
				}
			}
		}
	}()
}

func (l *cdt961PollLoad) stop() error {
	l.cancel()
	l.wg.Wait()
	select {
	case err := <-l.errs:
		return err
	default:
		return nil
	}
}

type cdt961SampleResult struct {
	path    string
	samples []time.Duration
	err     error
}

func cdt961MeasureSeries(ctx context.Context, client *http.Client, base, path string) cdt961SampleResult {
	result := cdt961SampleResult{path: path, samples: make([]time.Duration, 0, 20)}
	for i := 0; i < 20; i++ {
		start := time.Now()
		_, err := cdt961GetContext(ctx, client, base, path)
		if err != nil {
			result.err = err
			return result
		}
		result.samples = append(result.samples, time.Since(start))
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			result.err = ctx.Err()
			return result
		case <-timer.C:
		}
	}
	return result
}

func cdt961AssertIncidentP95(tb testing.TB, h *cdt961Harness) {
	tb.Helper()
	load := cdt961StartPollLoad(h)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	results := make(chan cdt961SampleResult, 2)
	for _, path := range []string{"/v1/runs", "/v1/checks"} {
		go func(path string) {
			results <- cdt961MeasureSeries(ctx, h.srv.Client(), h.srv.URL, path)
		}(path)
	}
	byPath := map[string]cdt961SampleResult{}
	for i := 0; i < 2; i++ {
		result := <-results
		if result.err != nil {
			cancel()
			_ = load.stop()
			tb.Fatalf("measure %s: %v", result.path, result.err)
		}
		byPath[result.path] = result
	}
	if err := load.stop(); err != nil {
		tb.Fatalf("simulated poll load: %v", err)
	}
	for _, tc := range []struct {
		path  string
		bound time.Duration
	}{
		{path: "/v1/runs", bound: RunsP95Budget},
		{path: "/v1/checks", bound: ChecksP95Budget},
	} {
		result := byPath[tc.path]
		if len(result.samples) != 20 {
			tb.Fatalf("%s collected %d samples, want 20", tc.path, len(result.samples))
		}
		p := p95(result.samples)
		bound := P95Bound(tc.bound)
		tb.Logf("GET %s p95 = %s (bound %s)", tc.path, p.Round(time.Millisecond), bound)
		if P95OverBudget(p, tc.bound) {
			tb.Errorf("GET %s p95 = %s, want under %s — SPEC-074 AC1", tc.path, p, bound)
		}
	}
}
