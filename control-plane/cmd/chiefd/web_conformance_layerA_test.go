package main

// Layer A of the chief-ui conformance checker (SPEC-048 M7, AC3).
//
// The artboards (docs/mockups/chief-ui-canvas/<Screen>.dc.html) speak the
// Penpot export mini-language. Nothing here parses that language (M7), and
// nothing here re-implements the parser either: the rows come from the
// committed web/conformance/layerA.awk, exec'd with argv only over the
// flattened reference pages (M6) and the shipped files — the one parser,
// two callers, since check.sh execs the same file for its Layer A rows.
//
// Rows follow the checker's format (M1): screen, token, expected, actual,
// PASS/FAIL. layerABaselines records the drift transcript (AC2): the scope
// tokens landed with CDT-715-C2 and the data-conf markers with CDT-715-C8. An
// epic child that lands a token, a family, or a data-conf marker must update
// that table: the gate refuses to move in either direction.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The screen tokens M7 names, plus the element type properties.
const (
	layerABackground = "background"
	layerAAccent     = "accent"
	layerAText       = "text"
	layerAFamily     = "font-family"
	layerASize       = "font-size"
	layerAWeight     = "font-weight"
)

// layerAScreen names one artboard and the live scope the page's own mechanism
// gives that screen (SPEC-048 "Screen ↔ view mapping").
type layerAScreen struct {
	artboard string // committed reference page: reference/<artboard>.html
	scope    string // the live scope selector in style.css
}

var layerAScreens = []layerAScreen{
	{"Main", `body[data-view="board"]`},
	{"Console", `body[data-view="console"]`},
	{"Kanban", `body[data-view="kanban"]`},
	{"Timeline", `body[data-view="timeline"]`},
	{"ChatFirst", `body[data-view="chat"]`},
	{"RunDetail", `body[data-view="detail"]`},
	{"Palette", `.palette-backdrop`}, // the Ctrl+K overlay: no data-view value
	// Calm and Mobile are the same live view: the phone is the Summary view
	// at 390 px, and app.js narrows the scope with body[data-screen]
	// (CDT-715-C2). check.sh's scope_of carries the same string.
	{"Mobile", `body[data-view="summary"][data-screen="mobile"]`},
	{"Calm", `body[data-view="summary"]`},
	{"Triage", `body[data-view="triage"]`},
}

// layerABaseline is one screen's v2.7.1 conformance baseline (SPEC-048 AC2).
type layerABaseline struct {
	// roles is the role vocabulary the committed page carries. The generator's
	// role table owns it (M2); this pin is the consumer's copy, so a vocabulary
	// change surfaces as a failing row set.
	roles []string
	// failTokens lists the scope token rows the live UI fails. CDT-715-C2
	// landed every scope token, so the pin is empty: a token that regresses
	// out of its body[data-view] block surfaces here.
	failTokens []string
	// marked lists the roles the live templates mark with data-conf. Since
	// CDT-715-C8 every role is marked, so a role that unmarks regresses (AC2).
	marked []string
}

// layerABaselines is the drift transcript: each screen's scope carries its
// artboard's tokens (the token half landed in CDT-715-C2) and the live markup
// marks every role the artboard names (the marker half landed in CDT-715-C8).
var layerABaselines = map[string]layerABaseline{
	"Main": {
		roles: []string{"board-table", "primary-action", "run-log", "run-row", "selected-run", "sidebar", "sidebar-link", "status-pill", "view-root"},
		marked: []string{"board-table", "primary-action", "run-log", "run-row", "selected-run", "sidebar", "sidebar-link", "status-pill", "view-root"},
	},
	"Console": {
		roles: []string{"command-input", "console-header", "console-toggle", "console-toggles", "journal-row", "run-row", "selected-run", "view-root"},
		marked: []string{"command-input", "console-header", "console-toggle", "console-toggles", "journal-row", "run-row", "selected-run", "view-root"},
	},
	"Kanban": {
		roles: []string{"card-action", "card-progress", "kanban-card", "kanban-col", "kanban-toggle", "kanban-toggles", "view-root"},
		marked: []string{"card-action", "card-progress", "kanban-card", "kanban-col", "kanban-toggle", "kanban-toggles", "view-root"},
	},
	"Timeline": {
		roles: []string{"selected-run", "step-track", "timeline-bar", "timeline-table", "view-root"},
		marked: []string{"selected-run", "step-track", "timeline-bar", "timeline-table", "view-root"},
	},
	"ChatFirst": {
		roles: []string{"chat-input", "chat-message", "chat-thread", "notice-card", "run-list-item", "view-root"},
		marked: []string{"chat-input", "chat-message", "chat-thread", "notice-card", "run-list-item", "view-root"},
	},
	"RunDetail": {
		roles: []string{"detail-header", "fact-card", "journal-row", "session-input", "session-output", "view-root"},
		marked: []string{"detail-header", "fact-card", "journal-row", "session-input", "session-output", "view-root"},
	},
	"Palette": {
		roles: []string{"action-row", "palette-dialog", "palette-input", "palette-item", "view-root"},
		marked: []string{"action-row", "palette-dialog", "palette-input", "palette-item", "view-root"},
	},
	"Mobile": {
		roles: []string{"card", "primary-action", "run-status-dot", "view-root"},
		marked: []string{"card", "primary-action", "run-status-dot", "view-root"},
	},
	"Calm": {
		roles: []string{"done-chip", "run-action-row", "view-root"},
		marked: []string{"done-chip", "run-action-row", "view-root"},
	},
	"Triage": {
		roles: []string{"choice-card", "haltpanel-log", "inbox-item", "triage-question", "view-root"},
		marked: []string{"choice-card", "haltpanel-log", "inbox-item", "triage-question", "view-root"},
	},
}

// layerARow is one checker row (M1): numbers and strings only.
type layerARow struct {
	screen   string
	token    string
	expected string
	actual   string
	pass     bool
}

const layerARowFormat = "%-10s %-30s %-44s %-44s %s"

func layerARowText(screen, token, expected, actual string, pass bool) string {
	result := "FAIL"
	if pass {
		result = "PASS"
	}
	return fmt.Sprintf(layerARowFormat, screen, token, expected, actual, result)
}

var layerARowHeader = fmt.Sprintf(layerARowFormat, "screen", "token", "expected", "actual", "result")

// layerARepoPath resolves one file above this package by walking up from this
// source file and returns its path. The reference pages sit at the repo root
// while the test runs in the control-plane module, so the path cannot be
// relative to the cwd; the exec'd parser takes paths, not bytes.
func layerARepoPath(t *testing.T, rel string) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller found no path for this test file")
	}
	start := filepath.Dir(thisFile)
	for dir := start; ; {
		p := filepath.Join(dir, rel)
		if _, err := os.Stat(p); err == nil {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no %s above %s: the committed reference pages (SPEC-048 M6) are missing", rel, start)
		}
		dir = parent
	}
}

// layerAAwk execs the committed layerA.awk over one screen's files with argv
// only — no shell (M7): one canonical parser, two callers, and this argv
// shape mirrors check.sh's invocation exactly. The output is the checker's
// TSV rows.
func layerAAwk(t *testing.T, screen layerAScreen) []layerARow {
	t.Helper()
	page := layerARepoPath(t, filepath.Join("docs", "mockups", "chief-ui-canvas", "reference", screen.artboard+".html"))
	style := layerARepoPath(t, filepath.Join("web", "style.css"))
	index := layerARepoPath(t, filepath.Join("web", "index.html"))
	app := layerARepoPath(t, filepath.Join("web", "app.js"))
	awk := layerARepoPath(t, filepath.Join("web", "conformance", "layerA.awk"))
	cmd := exec.Command("awk",
		"-v", "screen="+screen.artboard,
		"-v", "scope="+screen.scope,
		"-v", "csspath="+style,
		"-v", "livepath1="+index,
		"-v", "livepath2="+app,
		"-f", awk, page, style, index, app)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("layerA.awk failed for %s: %v — %s", screen.artboard, err, strings.TrimSpace(stderr.String()))
	}
	var rows []layerARow
	for _, line := range strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 || (f[3] != "PASS" && f[3] != "FAIL") {
			t.Fatalf("%s: layerA.awk emitted a malformed row (token, expected, actual, PASS|FAIL): %q",
				screen.artboard, line)
		}
		rows = append(rows, layerARow{
			screen:   screen.artboard,
			token:    f[0],
			expected: f[1],
			actual:   f[2],
			pass:     f[3] == "PASS",
		})
	}
	if len(rows) == 0 {
		t.Fatalf("%s: layerA.awk produced no rows: the parser or its inputs are broken", screen.artboard)
	}
	return rows
}

// layerACollect runs Layer A over all ten screens through the committed
// parser, prints the checker rows in the M1 format, and returns them by
// screen.
func layerACollect(t *testing.T) map[string][]layerARow {
	t.Helper()
	t.Log("Layer A (SPEC-048 M7): artboard tokens vs the live scope")
	t.Log(layerARowHeader)

	rows := map[string][]layerARow{}
	for _, screen := range layerAScreens {
		screenRows := layerAAwk(t, screen)
		for _, row := range screenRows {
			t.Log(layerARowText(row.screen, row.token, row.expected, row.actual, row.pass))
		}
		rows[screen.artboard] = screenRows
	}
	return rows
}

// layerATokenValue reads a token row's expected value: the source note in
// parentheses is provenance, not part of the assertion.
func layerATokenValue(expected string) string {
	if i := strings.LastIndex(expected, " ("); i >= 0 {
		return expected[:i]
	}
	return expected
}

// layerASorted returns a sorted copy, so a set comparison never moves its input.
func layerASorted(in []string) []string {
	return slices.Sorted(slices.Values(in))
}

// AC3 / M7: every committed reference page carries the tokens and the element
// types the checker consumes, and its role vocabulary matches the pin. The
// rows come from the committed layerA.awk — the one parser both callers exec —
// so a page that parses to nothing fails here, and no later test can pass by
// comparing nothing.
func TestLayerAArtboardsCarryTokens(t *testing.T) {
	rows := layerACollect(t)
	for _, screen := range layerAScreens {
		var vocabulary []string
		tokenValues := map[string]string{}
		for _, row := range rows[screen.artboard] {
			switch {
			case strings.HasSuffix(row.token, ":data-conf"):
				vocabulary = append(vocabulary, strings.TrimSuffix(row.token, ":data-conf"))
			default:
				tokenValues[row.token] = layerATokenValue(row.expected)
			}
		}
		for _, want := range []struct{ name, value string }{
			{layerABackground, tokenValues[layerABackground]},
			{layerAAccent, tokenValues[layerAAccent]},
			{layerAText, tokenValues[layerAText]},
			{layerAFamily, tokenValues[layerAFamily]},
		} {
			if want.value == "" {
				t.Errorf("%s: the reference page declares no %s: Layer A has nothing to check",
					screen.artboard, want.name)
			}
		}
		baseline := layerABaselines[screen.artboard]
		if got, want := layerASorted(vocabulary), layerASorted(baseline.roles); !slices.Equal(got, want) {
			t.Errorf("%s: the page's role vocabulary is %v, the pin says %v: the generator's role table (M2) moved",
				screen.artboard, got, want)
		}
		if len(vocabulary) == 0 {
			t.Errorf("%s: the reference page carries no data-conf elements: Layer A has nothing to type", screen.artboard)
		}
	}
}

// AC3 / M7: per screen, the live scope carries the artboard's background,
// accent, text colour, and font families, and the live markup carries the
// data-conf anchors for the named elements. The verdict per screen is pinned to
// the v2.7.1 baseline (AC2): a token that lands without a baseline update fails
// as loudly as a token that regresses.
func TestLayerALiveScopeCarriesArtboardTokens(t *testing.T) {
	rows := layerACollect(t)
	for _, screen := range layerAScreens {
		name := screen.artboard
		baseline := layerABaselines[name]
		var failedTokens, marked []string
		fails := 0
		for _, row := range rows[name] {
			if row.pass {
				if strings.HasSuffix(row.token, ":data-conf") {
					marked = append(marked, strings.TrimSuffix(row.token, ":data-conf"))
				}
				continue
			}
			fails++
			switch {
			case strings.HasSuffix(row.token, ":data-conf"):
				// an unmarked role, already listed in the anchor rows
			case strings.Count(row.token, ":") == 0:
				failedTokens = append(failedTokens, row.token)
			}
		}
		if got, want := layerASorted(failedTokens), layerASorted(baseline.failTokens); !slices.Equal(got, want) {
			t.Errorf("%s: scope token failures are %v, the baseline says %v: a token landed (epic child 2) or regressed — update layerABaselines",
				name, got, want)
		}
		if got, want := layerASorted(marked), layerASorted(baseline.marked); !slices.Equal(got, want) {
			t.Errorf("%s: live data-conf markers are %v, the baseline says %v: the live markup moved — update layerABaselines",
				name, got, want)
		}
		t.Logf("%s: %d rows, %d PASS, %d FAIL", name, len(rows[name]), len(rows[name])-fails, fails)
	}
}

// wantMarkers is the marker inventory: the literal data-conf= occurrences
// across index.html and app.js. CDT-715-C8 landed 39 static attributes in
// index.html and 18 conf() call-site literals in app.js; CDT-715-C3 moved the
// Console's artboard onto the page: view-root on <main> (+1), and the
// console's selected-run and journal-row conf() call sites (+2), with
// command-input moving from #route-ticket to the console's input (net 0).
// CDT-715-C4 landed the Kanban and Timeline artboards: the timeline pane's
// selected-run card and step-track ol as static attributes (+2), and the
// timelineMarks step-track call site removed (−1), with the card-progress,
// card-action, and timeline-bar conf sites relocating inside their renderers
// (net 0). CDT-715-C5 landed the Main and Run detail artboards: the Summary
// verb's conf and the drawer facts dl's conf dropped (−2), the drawer's log box
// as a static attribute (+1), the renderFacts fact-card call site (+1), and the
// drawer's action row marked as a run-action row (+1). CDT-715-C6b landed
// the Calm and Mobile artboards: the static phone-home dot's conf dropped
// (−1, the dot stays as C9 chrome), and the summary hero's dot, the phone
// run-list card and its dot, and the phone-scoped primary-action stamp
// marked in the renderers (+4). CDT-715-C6c landed the Chat and Palette
// artboards: the composer pills' and the run picker's confs dropped (−2 —
// the seeded notice card and the runs aside own those roles) and the seed's
// notice-card stamp and the aside's card site were added (+2); the palette
// option's conf moved onto the chip/icon spans carrying the same two
// literals (net 0, r9). CDT-753-C6 (the R2 ruling) landed the Kanban toggle
// row: the row as a static attribute (+1) and the kanban-toggle chip call
// site (+1). CDT-753-C6 (the R4 ruling) landed the Console grouping toggle:
// the row as a static attribute (+1) and the console-toggle chip call site
// (+1). CDT-753-C6 (ruling 3e92aabf, class C1) landed the Console disclosure
// toggle the same way: the row as a static attribute (+1) and the chip call
// site (+1). A marker added or
// dropped without a matching layerABaselines
// update reds here; the landed diff is the truth (grep -o 'data-conf='
// web/index.html web/app.js | wc -l).
const wantMarkers = 70

// AC2: the checker bites on drift, in two halves. This is the Layer A half:
// every screen's Layer A rows pass. CDT-715-C2 landed the scope tokens and
// CDT-715-C8 the markers; C3 retired Console from the bites list, C4 Timeline,
// C5 Main and RunDetail, C6a Triage, C6b Calm and Mobile, and C6c ChatFirst and
// Palette — every screen's artboard markup has landed. C7's drift flip (r1
// item 6, ruling D4) reverses the old bites loop into this affirmative
// assert: a token, a face, a typography literal, or a marker that leaves any
// screen's Layer A rows red reds here, not only in check.sh (CDT-715-C5 P3-1).
// The Layer B half is the checker's own exit-code gate: check.sh's ratified
// roster and the per-screen live-only ceilings make every FAIL row a
// regression, and check-test.sh pins the ROSTER counts exactly per screen and
// per role. The marker inventory below is the source-side bite and stays: the
// landed diff is the truth (grep -o 'data-conf=' web/index.html web/app.js |
// wc -l).
func TestLayerABaselineBitesEveryUnconformedScreen(t *testing.T) {
	rows := layerACollect(t)
	for _, screen := range layerAScreens {
		name := screen.artboard
		fails := 0
		for _, row := range rows[name] {
			if !row.pass {
				fails++
			}
		}
		if fails != 0 {
			t.Errorf("%s: %d Layer A rows fail against the live UI: the artboard's tokens, face, typography, or markers moved (AC2)",
				name, fails)
		}
	}
	markers := strings.Count(webAsset(t, "index.html")+webAsset(t, "app.js"), "data-conf=")
	if markers != wantMarkers {
		t.Errorf("the live templates carry %d data-conf markers, the inventory says %d: update the markers or wantMarkers", markers, wantMarkers)
	}
}
