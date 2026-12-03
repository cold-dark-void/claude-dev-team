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
// PASS/FAIL. layerABaselines records the v2.7.1 baseline (AC2), so the suite
// stays green on this branch while the printed rows show the drift the epic
// closes. An epic child that lands a token, a family, or a data-conf marker
// must update that table: the gate refuses to move in either direction.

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
	{"Mobile", `body[data-view="summary"]`},
	{"Calm", `body[data-view="summary"]`},
	{"Triage", `body[data-view="triage"]`},
}

// layerABaseline is one screen's v2.7.1 conformance baseline (SPEC-048 AC2).
type layerABaseline struct {
	// roles is the role vocabulary the committed page carries. The generator's
	// role table owns it (M2); this pin is the consumer's copy, so a vocabulary
	// change surfaces as a failing row set.
	roles []string
	// failTokens lists the scope token rows the live UI fails at the baseline.
	failTokens []string
	// marked lists the roles the live templates mark with data-conf. No role is
	// marked at the baseline, which is what makes the checker bite (AC2).
	marked []string
}

// layerABaselines is the baseline transcript: Calm, Kanban, and Timeline fail
// their scope tokens (AC2), Triage is the conformed home (CDT-697), and the
// live markup carries no data-conf marker.
var layerABaselines = map[string]layerABaseline{
	"Main": {
		roles:      []string{"board-table", "primary-action", "run-log", "run-row", "selected-run", "sidebar", "sidebar-link", "status-pill", "view-root"},
		failTokens: []string{layerABackground, layerAAccent, layerAText},
	},
	"Console": {
		roles:      []string{"command-input", "console-header", "journal-row", "run-row", "selected-run", "view-root"},
		failTokens: []string{layerABackground, layerAAccent, layerAText},
	},
	"Kanban": {
		roles:      []string{"card-action", "card-progress", "kanban-card", "kanban-col", "view-root"},
		failTokens: []string{layerABackground, layerAAccent, layerAText},
	},
	"Timeline": {
		roles:      []string{"selected-run", "step-track", "timeline-bar", "timeline-table", "view-root"},
		failTokens: []string{layerAAccent, layerAText},
	},
	"ChatFirst": {
		roles:      []string{"chat-input", "chat-message", "chat-thread", "notice-card", "run-list-item", "view-root"},
		failTokens: []string{layerABackground, layerAAccent, layerAText},
	},
	"RunDetail": {
		roles:      []string{"detail-header", "fact-card", "journal-row", "session-input", "session-output", "view-root"},
		failTokens: []string{layerABackground, layerAAccent},
	},
	"Palette": {
		roles:      []string{"action-row", "palette-dialog", "palette-input", "palette-item", "view-root"},
		failTokens: []string{layerABackground, layerAAccent, layerAText},
	},
	"Mobile": {
		roles:      []string{"card", "primary-action", "run-status-dot", "view-root"},
		failTokens: []string{layerABackground, layerAAccent, layerAText},
	},
	"Calm": {
		roles:      []string{"done-chip", "run-action-row", "view-root"},
		failTokens: []string{layerABackground, layerAAccent, layerAText},
	},
	"Triage": {
		roles: []string{"choice-card", "haltpanel-log", "inbox-item", "triage-question", "view-root"},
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

// AC2: the checker bites. At the baseline the Calm, Kanban, and Timeline scopes
// fail their artboard tokens, and no live template carries a marker.
func TestLayerABaselineBitesEveryUnconformedScreen(t *testing.T) {
	rows := layerACollect(t)
	for _, name := range []string{"Calm", "Kanban", "Timeline"} {
		fails := 0
		for _, row := range rows[name] {
			if !row.pass {
				fails++
			}
		}
		if fails == 0 {
			t.Errorf("%s: every Layer A row passes against the v2.7.1 live UI: the checker does not bite (AC2)", name)
		}
	}
	markers := strings.Count(webAsset(t, "index.html")+webAsset(t, "app.js"), "data-conf=")
	if markers != 0 {
		t.Errorf("the live templates carry %d data-conf markers: the AC2 baseline recorded none", markers)
	}
}
