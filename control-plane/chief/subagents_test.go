package chief

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// SPEC-045 ### CDT-836 AC1 — the helper-agent read
//
// The reading is the run's own host session tree, served through chiefd: the
// Grok layout's subagents/<id>/meta.json rows. An absent tree, a host with no
// such tree, and an over-bound meta file are all explicit answers with their
// reason, never an error, and the page never reads the session directory.
// ---------------------------------------------------------------------------

// writeSubagentMeta plants one helper's meta.json in the Grok layout.
func writeSubagentMeta(t *testing.T, dir, subagentID, body string) string {
	t.Helper()
	path := filepath.Join(dir, subagentID, "meta.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o444); err != nil {
		t.Fatal(err)
	}
	return path
}

// grokSubagentsDir is the Grok session tree's subagent directory for one
// session — spelled out here so the test pins the layout, not the reader.
func grokSubagentsDir(t *testing.T, home, cwd, sessionID string) string {
	t.Helper()
	return filepath.Join(home, ".grok", "sessions",
		urlPathEscape(cwd), sessionID, "subagents")
}

// getSubagents reads one subagent document, failing the test on any non-200.
func getSubagents(t *testing.T, srv *httptest.Server, path string) SubagentSet {
	t.Helper()
	var set SubagentSet
	if err := json.Unmarshal(get(t, srv, path), &set); err != nil {
		t.Fatal(err)
	}
	return set
}

// AC1: the served rows carry the type, description, state, start, end, and
// error the host's meta row carries, in start order. An unknown status word
// travels verbatim (the fail-closed rule), a directory with no meta row is not
// a helper, and the read leaves the tree untouched.
func TestRunSubagentsServesTheSessionHelperRows(t *testing.T) {
	const (
		cwd         = "/home/malcolm/proj"
		grokSession = "01a1dead-0000-7000-8000-000000000001"
	)
	home := t.TempDir()
	useTranscriptRoots(t, home, cwd)

	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedHostedRun(t, eng, "r-helpers", "r-helpers", "grok", grokSession, "the premise")

	dir := grokSubagentsDir(t, home, cwd, grokSession)
	long := strings.Repeat("d", 400)
	writeSubagentMeta(t, dir, "01a1b000-0000-0000-0000-000000000002", fmt.Sprintf(
		`{"subagent_id":"01a1b000-0000-0000-0000-000000000002",`+
			`"subagent_type":"ic5","description":"%s","status":"completed",`+
			`"started_at":"2026-12-14T20:00:00Z","completed_at":"2026-12-14T20:09:00Z",`+
			`"prompt":"%s"}`, long, long))
	cancelled := writeSubagentMeta(t, dir, "01a1b000-0000-0000-0000-000000000003",
		`{"subagent_id":"01a1b000-0000-0000-0000-000000000003",`+
			`"subagent_type":"ic4","description":"Implement the read",`+
			`"status":"cancelled","started_at":"2026-12-14T21:00:00Z",`+
			`"completed_at":"2026-12-14T21:29:00Z",`+
			`"error":"interrupted by process restart"}`)
	writeSubagentMeta(t, dir, "01a1b000-0000-0000-0000-000000000004",
		`{"subagent_id":"01a1b000-0000-0000-0000-000000000004",`+
			`"subagent_type":"qa","description":"Prove it","status":"running",`+
			`"started_at":"2026-12-14T21:30:00Z"}`)
	// A status word the state set does not name travels as its own word.
	writeSubagentMeta(t, dir, "01a1b000-0000-0000-0000-000000000005",
		`{"subagent_id":"01a1b000-0000-0000-0000-000000000005",`+
			`"subagent_type":"finder","description":"Look around","status":"pausing",`+
			`"started_at":"2026-12-14T21:31:00Z"}`)
	// A helper directory with no meta row is not a row; a side file is not one
	// either.
	if err := os.MkdirAll(filepath.Join(dir, "01a1b000-0000-0000-0000-000000000006"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "notes.txt"), "not a helper")
	// A meta row past the read bound is refused and named, not decoded.
	writeFile(t, filepath.Join(dir, "01a1b000-0000-0000-0000-000000000007", "meta.json"),
		`{"description":"`+strings.Repeat("x", SubagentMetaByteCap)+`"}`)

	before := statOf(t, cancelled)

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	set := getSubagents(t, srv, "/v1/runs/r-helpers/subagents")
	if set.Host != "grok" || set.SessionID != grokSession || set.Source != dir {
		t.Errorf("subagent set identity = %+v, want the grok session %s read from %s",
			set, grokSession, dir)
	}
	if !strings.Contains(set.Reason, "1 subagent meta row(s)") ||
		!strings.Contains(set.Reason, dir) {
		t.Errorf("subagent set reason = %q, want it to name the meta row the read refused under %s",
			set.Reason, dir)
	}
	if !set.Truncated {
		t.Error("subagent set truncated = false, want true: one meta row outran the bound")
	}
	if len(set.Subagents) != 4 {
		t.Fatalf("subagent rows = %d (%+v), want the four readable meta rows",
			len(set.Subagents), set.Subagents)
	}
	want := []SubagentRow{
		{SubagentID: "01a1b000-0000-0000-0000-000000000002", Type: "ic5",
			Description: strings.Repeat("d", SubagentDescRunes-1) + "…", State: "completed",
			StartTS: "2026-12-14T20:00:00Z", EndTS: "2026-12-14T20:09:00Z"},
		{SubagentID: "01a1b000-0000-0000-0000-000000000003", Type: "ic4",
			Description: "Implement the read", State: "cancelled",
			StartTS: "2026-12-14T21:00:00Z", EndTS: "2026-12-14T21:29:00Z",
			Error: "interrupted by process restart"},
		{SubagentID: "01a1b000-0000-0000-0000-000000000004", Type: "qa",
			Description: "Prove it", State: "running",
			StartTS: "2026-12-14T21:30:00Z"},
		{SubagentID: "01a1b000-0000-0000-0000-000000000005", Type: "finder",
			Description: "Look around", State: "pausing",
			StartTS: "2026-12-14T21:31:00Z"},
	}
	for i, w := range want {
		if set.Subagents[i] != w {
			t.Errorf("subagent row %d = %+v, want %+v", i, set.Subagents[i], w)
		}
	}
	// The read leaves the tree untouched.
	after := statOf(t, cancelled)
	if after.size != before.size || after.mode != before.mode || !after.mtime.Equal(before.mtime) {
		t.Errorf("meta file stat = %+v, want the read to leave %s untouched (%+v)",
			after, cancelled, before)
	}
}

// AC1: the empty answers. An absent tree, a session the journal never named, a
// host with no such tree, and an unknown run each answer their own reading —
// the first three as 200 with an explicit empty set and its reason, the last
// as the typed refusal.
func TestRunSubagentsAnswersTheEmptyResultWithItsReason(t *testing.T) {
	const (
		cwd = "/home/malcolm/proj"
	)
	home := t.TempDir()
	useTranscriptRoots(t, home, cwd)

	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedHostedRun(t, eng, "r-no-tree", "r-no-tree", "grok",
		"01a1dead-0000-7000-8000-0000000000aa", "the premise")
	seedHostedRun(t, eng, "r-claude", "r-claude", "claude",
		"01a1dead-0000-7000-8000-0000000000bb", "the premise")
	seedHostedRun(t, eng, "r-no-session", "r-no-session", "grok", "", "the premise")

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/v1/runs/r-no-tree/subagents", "no subagent tree at "},
		{"/v1/runs/r-claude/subagents", "claude-code carries no subagents/<id>/meta.json tree"},
		{"/v1/runs/r-no-session/subagents", "the journal names no host session id"},
	} {
		set := getSubagents(t, srv, tc.path)
		if len(set.Subagents) != 0 {
			t.Errorf("%s rows = %+v, want the empty set", tc.path, set.Subagents)
		}
		if !strings.Contains(set.Reason, tc.want) {
			t.Errorf("%s reason = %q, want it to name %q", tc.path, set.Reason, tc.want)
		}
		assertEmptySubagents(t, srv, tc.path)
	}

	status, body := getStatus(t, srv, "/v1/runs/r-unknown/subagents")
	if status != http.StatusNotFound || !strings.Contains(string(body), "chief: unknown run") {
		t.Errorf("GET /v1/runs/r-unknown/subagents = %d %s, want 404 with the typed refusal",
			status, body)
	}
}

// AC1: the read is bounded. More subagent directories than MaxSubagents answer
// the newest MaxSubagents rows in start order and say they are cut.
func TestRunSubagentsStaysBounded(t *testing.T) {
	const (
		cwd         = "/home/malcolm/proj"
		grokSession = "01a1dead-0000-7000-8000-00000000000c"
	)
	home := t.TempDir()
	useTranscriptRoots(t, home, cwd)

	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedHostedRun(t, eng, "r-many", "r-many", "grok", grokSession, "the premise")

	dir := grokSubagentsDir(t, home, cwd, grokSession)
	total := MaxSubagents + 5
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("helper-%03d", i)
		writeSubagentMeta(t, dir, id, fmt.Sprintf(
			`{"subagent_id":%q,"subagent_type":"ic4","description":"h%d",`+
				`"status":"completed","started_at":"2026-12-14T%02d:%02d:00Z"}`,
			id, i, i/60, i%60))
	}

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	set := getSubagents(t, srv, "/v1/runs/r-many/subagents")
	if len(set.Subagents) != MaxSubagents {
		t.Fatalf("subagent rows = %d, want the %d-row bound", len(set.Subagents), MaxSubagents)
	}
	if !set.Truncated {
		t.Error("subagent set truncated = false, want true: the row bound cut rows")
	}
	if set.Subagents[0].SubagentID != "helper-005" {
		t.Errorf("oldest served row = %q, want the newest %d helpers (helper-005 first)",
			set.Subagents[0].SubagentID, MaxSubagents)
	}
	if set.Subagents[MaxSubagents-1].SubagentID != fmt.Sprintf("helper-%03d", total-1) {
		t.Errorf("newest served row = %q, want helper-%03d",
			set.Subagents[MaxSubagents-1].SubagentID, total-1)
	}
	for i := 1; i < len(set.Subagents); i++ {
		if set.Subagents[i-1].StartTS > set.Subagents[i].StartTS {
			t.Fatalf("rows %d/%d are out of start order (%q after %q)",
				i-1, i, set.Subagents[i].StartTS, set.Subagents[i-1].StartTS)
		}
	}
}

// AC1: the read writes nothing. The tree's own bytes, modes, and times survive
// the answer, and the run's journal gains no row for it.
func TestRunSubagentsReadsTheSessionTreeReadOnly(t *testing.T) {
	const (
		cwd         = "/home/malcolm/proj"
		grokSession = "01a1dead-0000-7000-8000-00000000000d"
	)
	home := t.TempDir()
	useTranscriptRoots(t, home, cwd)

	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedHostedRun(t, eng, "r-quiet", "r-quiet", "grok", grokSession, "the premise")

	dir := grokSubagentsDir(t, home, cwd, grokSession)
	meta := writeSubagentMeta(t, dir, "helper-a",
		`{"subagent_id":"helper-a","subagent_type":"ic4","status":"completed",`+
			`"started_at":"2026-12-14T20:00:00Z"}`)
	before := statOf(t, meta)
	rows := allEventRows(t, eng)

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	if got := getSubagents(t, srv, "/v1/runs/r-quiet/subagents"); len(got.Subagents) != 1 {
		t.Fatalf("subagent rows = %+v, want the one seeded helper", got.Subagents)
	}

	if after := statOf(t, meta); after.size != before.size || after.mode != before.mode ||
		!after.mtime.Equal(before.mtime) {
		t.Errorf("meta file stat = %+v, want the read to leave %s untouched (%+v)",
			after, meta, before)
	}
	if got := allEventRows(t, eng); got != rows {
		t.Errorf("journal rows = %d after the read, want the %d the seed wrote", got, rows)
	}
}

// assertEmptySubagents proves the JSON carries "subagents":[] — an empty
// array, never null — so the page renders an empty set without a null check.
func assertEmptySubagents(t *testing.T, srv *httptest.Server, path string) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(get(t, srv, path), &doc); err != nil {
		t.Fatal(err)
	}
	rows, ok := doc["subagents"].([]any)
	if !ok {
		t.Fatalf("%s subagents = %#v, want a JSON array", path, doc["subagents"])
	}
	if len(rows) != 0 {
		t.Errorf("%s subagents = %d, want the empty array", path, len(rows))
	}
}

// The clip bound is the reader's own: a long description reaches the page cut
// at the cap, and a cut string says it was cut.
func TestClipRunesCutsTheHostsFreeText(t *testing.T) {
	if got := clipRunes("  short  ", 200); got != "short" {
		t.Errorf("clipRunes short = %q, want the trimmed text", got)
	}
	if got := clipRunes(strings.Repeat("é", 300), 200); len([]rune(got)) != 200 ||
		!strings.HasSuffix(got, "…") {
		t.Errorf("clipRunes long = %d runes, want 200 ending on the cut mark", len([]rune(got)))
	}
	if got := clipRunes(strings.Repeat("x", 50), 200); got != strings.Repeat("x", 50) {
		t.Error("clipRunes cut a string inside the bound")
	}
}

// The route is mounted on the same handler as the rest of the API: an unknown
// run answers the typed refusal, never the mux's page.
func TestSubagentsRouteServesJSON(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	res, err := http.Get(srv.URL + "/v1/runs/r-none/subagents")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("GET /v1/runs/r-none/subagents = %d %s, want a chief.Handler verb",
			res.StatusCode, ct)
	}
}

// The helper read rides the journaled session id of the newest agent.session
// row, the same fold the output tail reads — a takeover's new session is the
// tree the answer names.
func TestRunSubagentsReadsTheNewestJournaledSession(t *testing.T) {
	const cwd = "/home/malcolm/proj"
	home := t.TempDir()
	useTranscriptRoots(t, home, cwd)

	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	const first = "01a1dead-0000-7000-8000-0000000000e1"
	const second = "01a1dead-0000-7000-8000-0000000000e2"
	seedHostedRun(t, eng, "r-taken", "r-taken", "grok", first, "the premise")
	writeSubagentMeta(t, grokSubagentsDir(t, home, cwd, first), "helper-before",
		`{"subagent_id":"helper-before","subagent_type":"ic4","status":"completed",`+
			`"started_at":"2026-12-14T21:00:00Z"}`)
	appendSeededEffect(t, eng, "r-taken", "agent.session",
		map[string]any{"session_id": second, "attempt": 1}, "agent:session:r-taken#2")
	writeSubagentMeta(t, grokSubagentsDir(t, home, cwd, second), "helper-after",
		`{"subagent_id":"helper-after","subagent_type":"ic4","status":"running",`+
			`"started_at":"2026-12-14T22:00:00Z"}`)

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	set := getSubagents(t, srv, "/v1/runs/r-taken/subagents")
	if set.SessionID != second {
		t.Errorf("subagent set session = %q, want the newest journaled session %q",
			set.SessionID, second)
	}
	if len(set.Subagents) != 1 || set.Subagents[0].SubagentID != "helper-after" {
		t.Errorf("subagent rows = %+v, want the newest session's helper", set.Subagents)
	}
}
