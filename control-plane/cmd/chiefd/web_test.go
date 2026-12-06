package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/chief"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	runmachine "github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/spool"
)

// postBody posts one JSON body and returns the status and the body.
func postBody(t *testing.T, srv *httptest.Server, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(raw)
}

// The CDT-672 UI proofs (SPEC-045 AC4/AC5/AC6/AC9). The page is static
// HTML/CSS/JS served through go:embed — there is no build step and no JS
// runtime in the lane — so the board, the gating, and the read contract are
// proved against the shipped bytes, and the endpoints behind them are proved
// over real HTTP on the loopback handler.

// webAsset reads one embedded UI file.
func webAsset(t *testing.T, name string) string {
	t.Helper()
	raw, err := fs.ReadFile(webFS, "web/"+name)
	if err != nil {
		t.Fatalf("the embedded web UI lacks %s: %v", name, err)
	}
	return string(raw)
}

// webSourceFile reads one file that lives under web/ and is deliberately not
// embedded — the embed list carries the served assets, and provenance notes
// stay in the tree (SPEC-047 AC2).
func webSourceFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("web", name))
	if err != nil {
		t.Fatalf("web/%s: %v", name, err)
	}
	return string(raw)
}

// mustMatch fails when the shipped bytes lose a structure the AC pins. The
// patterns are whitespace-tolerant so the page can be reformatted.
func mustMatch(t *testing.T, name, text string, re *regexp.Regexp) {
	t.Helper()
	if !re.MatchString(text) {
		t.Errorf("%s lacks the structure %s", name, re)
	}
}

var (
	// The home view (CDT-697 AC1): the two-pane triage is the main view, and
	// the console carries the ticket-group container.
	boardMain = regexp.MustCompile(`(?s)<section id="board" class="main-view"[^>]*>.*?id="inbox-list"`)
	// The detail pane is the secondary pane: it ships closed and opens on
	// select (SPEC-045 AC5).
	detailPane = regexp.MustCompile(`<aside id="detail" class="detail"[^>]*hidden[^>]*>`)
	// The grouping key is the journal's ticket field; the group is ordered by
	// the attempt the run id names (SPEC-045 M2/AC5).
	groupByTicket = regexp.MustCompile(`(?s)function runsByTicket\(rows\) \{.*r\.ticket \|\| r\.run_id.*`)
	byAttempt     = regexp.MustCompile(`\(a\.attempt \|\| 1\) - \(b\.attempt \|\| 1\)`)
	attemptBadge  = regexp.MustCompile("attempt\", `#\\$\\{r\\.attempt \\|\\| 1\\}`")
)

// AC5: the board groups runs by ticket and shows each run's attempt number,
// the board is the main view with the detail as a secondary pane, and one
// status color is defined per state.
func TestTheBoardGroupsRunsByTicketWithAttempts(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	mustMatch(t, "index.html", page, boardMain)
	mustMatch(t, "index.html", page, detailPane)
	mustMatch(t, "app.js", js, groupByTicket)
	mustMatch(t, "app.js", js, byAttempt)
	mustMatch(t, "app.js", js, attemptBadge)
	if !strings.Contains(js, "function groupBlock(ticket, list)") {
		// Ruling R4 (CDT-753-C6) amends AC5: the flat urgency-order list is the
		// default and groupBlock is the "Group by ticket" toggle's ON state.
		t.Error("app.js renders no per-ticket group header for the grouping toggle")
	}
	if strings.Contains(page, `<table id="runs">`) {
		t.Error("the board is still a flat table: the ticket grouping did not land")
	}

	// One status color per state, defined once and read by the board, the
	// tally, and the detail badge through the --st token.
	for _, state := range []string{"claimed", "running", "halted", "completed", "failed", "waiting"} {
		pattern := `\[data-state="` + state + `"\] \{ --st: var\(--st-` + state + `\); \}`
		if !regexp.MustCompile(pattern).MatchString(css) {
			t.Errorf("style.css defines no status color for the %q state", state)
		}
	}
	// A named halt is one state color and prints its reason as text, so the
	// state name is never carried by color alone.
	mustMatch(t, "app.js", js, regexp.MustCompile(`state\.startsWith\("halted:"\) \? "halted" : state`))

	// Readable at 375 px with no horizontal scroll: a narrow-viewport rule,
	// long tokens wrapped, and no fixed-width content wider than the page.
	mustMatch(t, "style.css", css, regexp.MustCompile(`@media \(max-width: 620px\)`))
	mustMatch(t, "style.css", css, regexp.MustCompile(`overflow-wrap: anywhere`))
	mustMatch(t, "style.css", css, regexp.MustCompile(`html \{ -webkit-text-size-adjust: 100%`))
	if strings.Contains(css, "overflow-x: hidden") {
		t.Error("style.css hides page overflow instead of preventing it")
	}
}

// SPEC-044 CDT-671 AC2: the board's checks line renders the last session output
// time beside the stalled reading, and names the absence for a runner with no
// output capture.
func TestChecksLineRendersTheProgressTime(t *testing.T) {
	js := webAsset(t, "app.js")

	// The stalled reading keeps its place on the line, and the progress time
	// rides beside it.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function checkLine\(c\) \{.*c\.stalled.*STALLED.*last_progress_ts.*\}`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`progress \$\{c\.last_progress_ts\}`))
	if !strings.Contains(js, `"no progress time"`) {
		t.Error("the checks line guesses for a runner with no output capture: it must " +
			"name the absence")
	}
}

// SPEC-044 CDT-671 AC3: the board flags a run whose session stopped making
// progress, on the checks line, beside STALLED.
func TestChecksLineFlagsNoProgress(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function checkLine\(c\) \{.*c\.stalled.*STALLED.*c\.no_progress.*NO_PROGRESS`))
}

// AC7: Stop, Resume, and Retry are gated on the run's state, the Resume
// button is hidden entirely on a host with no resume route, and a refusal
// renders the API's verbatim typed message.
func TestActionButtonsGateOnStateAndCapability(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	for _, pattern := range []string{
		`<button id="action-stop" type="button" class="danger" hidden>`,
		`<button id="action-resume" type="button" class="primary" hidden>`,
		`<button id="action-retry" type="button" hidden>`,
	} {
		if !strings.Contains(page, pattern) {
			t.Errorf("index.html lacks the gated action button %q", pattern)
		}
	}

	// Stop is valid from running and claimed; Resume from a named halt and
	// only where the host has a resume route; Retry from failed and halted.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "stop", from: \["running", "claimed"\]`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "resume", from: \["halted"\], needsResumeRoute: true`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "retry", from: \["failed", "halted"\]`))

	// The capability verdict is the API's cell (the matrix's CapResume), never
	// a second copy in the page, and the gate hides the button on a host that
	// has no resume route.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`action\.needsResumeRoute && detail\.resume_supported !== true`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`btn\.hidden = !allowed`))
	// An unsettled state disables (never hides) the buttons.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)if \(!state\) \{.*btn\.hidden = false;.*btn\.disabled = true`))

	// The refusal is rendered verbatim in the detail pane.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`Refused \(\$\{res\.status\}\): \$\{res\.data\.error`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`function showRefusal\(message\)`))

	// The actions ride the API's verbs through one call site: the gate table's
	// verb names the endpoint, so a success and a refusal share one path.
	mustMatch(t, "app.js", js,
		regexp.MustCompile("postJSON\\(`/v1/runs/\\$\\{encodeURIComponent\\(runID\\)\\}/"+
			"\\$\\{action\\.verb\\}`"))
	for _, verb := range []string{"stop", "resume", "retry"} {
		if !regexp.MustCompile(`verb: "` + verb + `"`).MatchString(js) {
			t.Errorf("the action gate names no %q verb", verb)
		}
	}
}

var (
	// The route form's autopilot picker: a picker over the closed six-token
	// vocabulary of the plugin's flag parser (SPEC-045 AC4/M3).
	autopilotSelect = regexp.MustCompile(`(?s)<select id="route-autopilot">.*?</select>`)
	autopilotOption = regexp.MustCompile(`<option value="([a-z]+)"( selected)?>`)
	// The route form's model preview and the verb that fills it.
	modelPreview = regexp.MustCompile(`<p id="model-preview"[^>]*aria-live="polite"`)
	modelFetch   = regexp.MustCompile("getJSON\\(`/v1/model\\?agent=\\$\\{encodeURIComponent\\(agent\\)\\}`\\)")
	modelWiring  = regexp.MustCompile(`addEventListener\("change", showModelDefault\)`)
	modelFilled  = regexp.MustCompile(`\$\("model-preview"\)\.textContent`)
)

// AC4: the autopilot picker offers the plugin's closed six-token vocabulary,
// in the parser's order, and defaults to auto. The picker names the tokens
// the Chief's parser accepts — it adds no token of its own.
func TestTheRouteFormOffersTheAutopilotVocabulary(t *testing.T) {
	page := webAsset(t, "index.html")
	block := autopilotSelect.FindString(page)
	if block == "" {
		t.Fatal(`index.html ships no <select id="route-autopilot"> picker`)
	}
	want := []string{"bare", "auto", "patch", "minor", "major", "master"}
	var values []string
	selected := ""
	for _, m := range autopilotOption.FindAllStringSubmatch(block, -1) {
		values = append(values, m[1])
		if m[2] != "" {
			if selected != "" {
				t.Errorf("the autopilot picker marks both %q and %q selected", selected, m[1])
			}
			selected = m[1]
		}
	}
	if len(values) != len(want) {
		t.Fatalf("the autopilot picker offers %v, want %v", values, want)
	}
	for i, token := range want {
		if values[i] != token {
			t.Fatalf("the autopilot picker offers %v, want %v", values, want)
		}
	}
	if selected != "auto" {
		t.Errorf("the autopilot picker defaults to %q, want auto", selected)
	}
}

// AC4: the route form previews the Model map's default for the agent the form
// names. The preview element ships in the page and the script fills it from
// the /v1/model verb — never from a page-side copy of the Model map.
func TestTheRouteFormPreviewsTheModelMapDefault(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	mustMatch(t, "index.html", page, modelPreview)
	mustMatch(t, "app.js", js, modelFetch)
	mustMatch(t, "app.js", js, modelWiring)
	mustMatch(t, "app.js", js, modelFilled)
	for _, name := range []string{"sonnet", "opus", "haiku"} {
		if strings.Contains(js, name) {
			t.Errorf("app.js names the %q model: the Model map is the API's, not the page's", name)
		}
	}
}

// SPEC-045 M1: the command preview is a labeled approximation. The page cannot
// read a ticket record's kind, so the preview names both surfaces the ticket
// route can compose — /orchestrate and /epic — and the authoritative command
// is the route response's, shown in the route result.
// COPY-ACCEPTED: divergence-expected (the preview only).
func TestTheCommandPreviewIsALabeledApproximation(t *testing.T) {
	js := webAsset(t, "app.js")

	mustMatch(t, "app.js", js, regexp.MustCompile(`Preview \(approximate\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`/orchestrate \$\{id\} \$\{flag\}`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`/epic \$\{id\} \$\{flag\}`))
	if strings.Contains(js, "The Chief composes") {
		t.Error("the preview claims the Chief's authority: the route response names the command")
	}
	// The authoritative command is the prominent one: the route result prints
	// the command the route response names.
	mustMatch(t, "app.js", js,
		regexp.MustCompile("r\\.command \\? ` The Chief runs \\$\\{r\\.command\\}"))
}

// SPEC-046 AC4/AC6: the Advanced section of the ticket-route form, the
// composed-command preview it feeds, and the detail read that shows the
// options a run ran. The proofs are the shipped bytes again — the page has no
// build step and the lane has no JS runtime.
var (
	// The Advanced section: the run options of SPEC-046 M1, mounted on the
	// ticket route alone.
	advancedSection = regexp.MustCompile(`(?s)<details id="route-advanced".*?</details>`)
	inputTag        = regexp.MustCompile(`<input[^>]*id="([^"]+)"[^>]*>`)
)

// advancedFields maps every SPEC-046 M1 JSON name to the form control that
// carries it. The seven fields are six options: the two caps are one option
// (the run budget) carried by two inputs.
var advancedFields = map[string]string{
	"with_advisor":  "route-advisor",
	"tier":          "route-tier",
	"council_tier":  "route-council-tier",
	"max_loc":       "route-max-loc",
	"concurrency":   "route-concurrency",
	"wallclock_cap": "route-wallclock-cap",
	"iteration_cap": "route-iteration-cap",
}

// AC4: the ticket-route form gains an Advanced section that carries the six
// run options, every one empty by default, the caps numeric, the plugin
// vocabularies as client hints only, and the autopilot token outside it. The
// section rides the ticket route alone, and a retry still carries no options.
func TestTheAdvancedSectionCarriesTheSixOptions(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	section := advancedSection.FindString(page)
	if section == "" {
		t.Fatal(`index.html ships no <details id="route-advanced"> section`)
	}

	inputs := map[string]string{}
	for _, m := range inputTag.FindAllStringSubmatch(section, -1) {
		inputs[m[1]] = m[0]
	}
	for name, id := range advancedFields {
		tag, ok := inputs[id]
		if !ok {
			t.Errorf("the Advanced section ships no input %q for the %s field", id, name)
			continue
		}
		// Empty by default: an empty field composes nothing, so the shipped
		// control carries no value and asks for none.
		if strings.Contains(tag, "value=") {
			t.Errorf("%s ships a value: every Advanced field starts empty", id)
		}
		if strings.Contains(tag, "required") {
			t.Errorf("%s ships required: an empty option composes nothing", id)
		}
	}

	// The caps and the concurrency cap are numeric inputs.
	for _, id := range []string{"route-concurrency", "route-wallclock-cap", "route-iteration-cap"} {
		if !strings.Contains(inputs[id], `type="number"`) {
			t.Errorf("%s is not a numeric input", id)
		}
	}

	// The plugin vocabularies ride the section as hints: the words are there
	// for the operator to read, and the section validates nothing of its own —
	// SPEC-046 AC2 makes the Chief's seams the gate.
	for _, hint := range []string{"light", "standard", "full", "skip", "unbound"} {
		if !strings.Contains(section, hint) {
			t.Errorf("the Advanced section names no %q client hint", hint)
		}
	}
	for _, banned := range []string{`pattern="`, `min="`, `max="`, `step="`,
		`maxlength="`, "validity"} {
		if strings.Contains(section, banned) {
			t.Errorf("the Advanced section carries %q: the Chief's validation is the gate", banned)
		}
	}
	if strings.Contains(section, "required") {
		t.Error("the Advanced section marks a field required: an empty option composes nothing")
	}

	// The autopilot token stays a first-class field: its picker ships outside
	// the section, ahead of it.
	if strings.Contains(section, "route-autopilot") {
		t.Error("the autopilot picker moved inside the Advanced section")
	}
	if strings.Index(page, `id="route-autopilot"`) > strings.Index(page, `id="route-advanced"`) {
		t.Error("the autopilot picker no longer precedes the Advanced section")
	}

	// The section is mounted on the ticket route alone, and the route body
	// carries the seven M1 field names through the Advanced inputs.
	mustMatch(t, "app.js", js, regexp.MustCompile(`\$\("route-advanced"\)\.hidden = !ticket`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`function advancedOptions\(\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`opts\[name\] = advancedValue\(id\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`Object\.assign\(body, advancedOptions\(\)\)`))

	// AC5: the retry keeps taking no option inputs — chiefd recomposes the
	// original run's options from the journaled trail.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "retry", from: \["failed", "halted"\], body: \{\} \}`))

	// A folded box stays folded: the page's own display rules sit above the
	// user agent's [hidden] rule, so style.css states the fold after them.
	mustMatch(t, "style.css", css, regexp.MustCompile(`\[hidden\] \{ display: none; \}`))
	if strings.Index(css, ".row { display: flex") > strings.Index(css, "[hidden] { display: none; }") {
		t.Error("style.css states the hidden fold before the .row display rule, so it loses")
	}
}

var (
	advancedTable = regexp.MustCompile(`(?s)const ADVANCED_INPUTS = \[.*?\];`)
	advancedFlags = regexp.MustCompile(`(?s)function advancedFlags\(\) \{.*?\n\}`)
	composedBody  = regexp.MustCompile(`(?s)function composedCommands\(\) \{.*?\n\}`)
)

// AC4: the command preview covers the Advanced options in the SPEC-046 M2
// pinned order — --tier, --council-tier, --max-loc, --concurrency N,
// --with-advisor[=<model>] — with --autopilot[=<token>] last. An empty field
// composes nothing, and the caps never enter the command line (M5).
func TestComposedCommandsPreviewCoversTheAdvancedOptions(t *testing.T) {
	js := webAsset(t, "app.js")

	// One table names the Advanced controls: the input id, the JSON name it
	// posts, and whether the value composes into the command.
	table := advancedTable.FindString(js)
	if table == "" {
		t.Fatal("app.js names no ADVANCED_INPUTS table")
	}
	rows := [][3]string{
		{"route-tier", "tier", "true"}, {"route-council-tier", "council_tier", "true"},
		{"route-max-loc", "max_loc", "true"}, {"route-concurrency", "concurrency", "true"},
		{"route-advisor", "with_advisor", "true"},
		{"route-wallclock-cap", "wallclock_cap", "false"},
		{"route-iteration-cap", "iteration_cap", "false"},
	}
	last := -1
	for _, row := range rows {
		i := strings.Index(table, row[0])
		if i < 0 {
			t.Fatalf("ADVANCED_INPUTS names no %q row", row[0])
		}
		pattern := `\[\s*"` + row[0] + `",\s*"` + row[1] + `",\s*` + row[2] + `\s*\]`
		if !regexp.MustCompile(pattern).MatchString(table) {
			t.Errorf("ADVANCED_INPUTS lacks the row [%q, %q, %s]", row[0], row[1], row[2])
		}
		if i < last {
			t.Errorf("ADVANCED_INPUTS lists %q out of the M1 order", row[0])
		}
		last = i
	}

	flags := advancedFlags.FindString(js)
	if flags == "" {
		t.Fatal("app.js composes no advancedFlags() preview helper")
	}
	// The M2 pinned order, read off the order the flags are composed in.
	last = -1
	for _, token := range []string{`--tier=`, `--council-tier=`, `--max-loc=`,
		"--concurrency ", `--with-advisor`} {
		i := strings.Index(flags, token)
		if i < 0 {
			t.Fatalf("the preview composes no %q token", token)
		}
		if i < last {
			t.Fatalf("the preview composes %q out of the SPEC-046 M2 order", token)
		}
		last = i
	}
	// --concurrency is the plugin's two-token space form, never --concurrency=.
	if strings.Contains(flags, "--concurrency=") {
		t.Error("the preview composes --concurrency=N: the plugin's grammar is the space form")
	}
	// Every flag is guarded: an empty field composes nothing.
	if n := strings.Count(flags, "if ("); n < len(rows)-2 {
		t.Errorf("advancedFlags() guards %d fields, want one guard per command option", n)
	}
	// SPEC-046 M5: the caps ride the run's environment, never the command.
	for _, banned := range []string{"wallclock", "iteration", "AUTOPILOT_"} {
		if strings.Contains(flags, banned) {
			t.Errorf("the preview composes %q into the command line: the caps ride the environment", banned)
		}
	}

	body := composedBody.FindString(js)
	if body == "" {
		t.Fatal("app.js has no composedCommands() preview function")
	}
	// The Advanced flags compose after the id and before the autopilot token,
	// which stays last. The no-options form keeps today's exact preview.
	mustMatch(t, "app.js", body, regexp.MustCompile(`const flag = token === "bare"`))
	mustMatch(t, "app.js", body,
		regexp.MustCompile(`/orchestrate \$\{id\} \$\{advanced\.join\(" "\)\} \$\{flag\}`))
	mustMatch(t, "app.js", body, regexp.MustCompile(`/orchestrate \$\{id\} \$\{flag\}`))
	mustMatch(t, "app.js", body, regexp.MustCompile(`/epic \$\{id\} \$\{flag\}`))
	if strings.Index(body, `advanced.join(" ")`) > strings.Index(body, `/orchestrate ${id} ${flag}`) {
		t.Error("the preview composes the autopilot token before the Advanced options")
	}
	// SPEC-046 M4: an epic id applies none of the Advanced options, so the
	// preview names the refusal for it rather than an /epic command.
	mustMatch(t, "app.js", body, regexp.MustCompile(`epic: ""`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`Preview \(approximate\)`))
	// The preview follows the Advanced inputs as the operator types.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`if \(previews\) \$\(id\)\.addEventListener\("input", syncRouteForm\)`))
}

// AC6: the run detail shows the options the run used — the composed command
// the premise carries and the two caps in effect — read from the detail verb
// only. An unset cap renders the empty state, not a zero.
func TestTheDetailViewRendersTheComposedCommandAndCaps(t *testing.T) {
	js := webAsset(t, "app.js")

	mustMatch(t, "app.js", js, regexp.MustCompile(`\$\("detail-premise"\)\.textContent = d\.premise`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`pair\(fields, "Wallclock cap", d\.wallclock_cap_s \?`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`pair\(fields, "Iteration cap", d\.iteration_cap_s \?`))
	for _, id := range []string{"route-tier", "route-council-tier", "route-max-loc",
		"route-concurrency", "route-advisor", "route-wallclock-cap", "route-iteration-cap"} {
		if strings.Contains(js, `$("`+id+`").value = ""`) {
			t.Errorf("app.js clears %s after a route: an Advanced field keeps what the operator set", id)
		}
	}
}

// --- CDT-674: the web UI v2 design pass --------------------------------
// The Needs-you triage home, the run-detail page, the per-host readable
// session output, and the dark/light themes (SPEC-044 AC1–AC4). The proofs
// are the shipped bytes again — the page has no build step and the lane has
// no JS runtime.

// AC1: the home page leads with the Needs-you inbox — halted runs first,
// each row carrying the actions its state allows, Resume riding the API's
// resume_supported cell.
func TestTheHomeLeadsWithTheNeedsYouInbox(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	mustMatch(t, "index.html", page,
		regexp.MustCompile(`(?s)<section id="inbox".*?id="inbox-list"`))
	if strings.Index(page, `id="inbox"`) > strings.Index(page, `id="ticket-groups"`) {
		t.Error("the Needs-you inbox renders after the run board, not ahead of it")
	}

	// Halted and stalled runs lead: the inbox orders rows by the board's one
	// urgency rank, the stalled fold applied (CDT-697 AC5).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function inboxRows\(rows\) \{.*stateRank\(runStateKey\(a\)\) - stateRank\(runStateKey\(b\)\)`))

	// The card actions are the same gate table the detail header uses, and
	// Resume rides the run row's resume_supported cell.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function allowedActionsFor\(r\) \{.*a\.from\.includes\(state\).*a\.needsResumeRoute && r\.resume_supported !== true`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`function postChoiceAction\(r, action\)`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`\$\("inbox-list"\)\.addEventListener\("click"`))
}

// AC2: picking a run opens the run-detail page — a view swap with a
// breadcrumb back, a strip of four facts, and a steer note that rides the
// corrections verb.
func TestPickingARunOpensTheRunDetailPage(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	mustMatch(t, "app.js", js, regexp.MustCompile(`function showView\(view\) \{`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openDetail\(runID\) \{.*showView\("detail"\)`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function closeDetail\(\) \{.*showView\("triage"\)`))
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`body\[data-view="detail"\] #board[^{]*\{[^}]*display: none`))
	mustMatch(t, "index.html", page, regexp.MustCompile(`<button id="detail-back" type="button">Runs</button>`))

	// The page leads with the four facts; the last-output fact is the
	// CDT-671 progress reading from /v1/checks, never a client-side guess.
	mustMatch(t, "index.html", page, regexp.MustCompile(`<dl id="detail-facts"`))
	for _, fact := range []string{`"Host"`, `"Model"`, `"Workflow"`, `"Last output"`} {
		if !regexp.MustCompile(`pair\(facts, ` + fact).MatchString(js) {
			t.Errorf("the facts strip draws no %s fact", fact)
		}
	}
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`pair\(facts, "Last output", fmtAge\(progressTS\.get\(d\.run_id\)`))

	// The steer note is the corrections verb of the selected run.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`(?s)<form id="steer-form".*?id="steer-text"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("steer-form"\)\.addEventListener\("submit".*?/v1/runs/\$\{encodeURIComponent\(selectedRun\)\}/corrections`))
}

// AC4: the session-output panel renders readable lines per host — the
// agent's messages, a tool call as its name and a short argument, a tool
// result as its status and first line — and keeps a raw toggle.
func TestTheSessionOutputRendersReadableLinesPerHost(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	mustMatch(t, "app.js", js, regexp.MustCompile(`function decodeTranscript\(line, host\)`))
	for _, reading := range []string{`host === "grok"`, `host === "claude-code"`, `host === "omp"`} {
		if !strings.Contains(js, reading) {
			t.Errorf("the decoder names no reading for %s", reading)
		}
	}
	// The three line kinds the AC names.
	mustMatch(t, "app.js", js, regexp.MustCompile(`cls: "out-msg"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`function shortArgs\(obj\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`function firstLine\(text\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`→ \$\{status\}`))
	if strings.Contains(js, ".innerHTML") {
		t.Error("the output renderer assigns innerHTML: decoded text must land through textContent")
	}

	// The raw toggle: the bytes the host wrote stay one button away.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<button id="output-raw" type="button" aria-pressed="false"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`outputRaw = !outputRaw`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`(?s)if \(outputRaw\) \{.*lines\.join\("\\n"\)`))
}

// AC3 (CDT-674), re-anchored by CDT-697 AC4 and re-cut by CDT-698-C1: the
// canvas is light-first — the page ships light and opens light even on a
// system that prefers dark. Dark is an opt-in toggle whose choice the page
// keeps under one localStorage key of its own (the Chief's state never
// leaves the API), and the prefers-color-scheme auto-switch is gone.
func TestThePagesCarryTheLightFirstTheme(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	mustMatch(t, "index.html", page, regexp.MustCompile(`<button id="theme-toggle"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`document\.body\.classList\.toggle\("dark", dark\)`))
	mustMatch(t, "style.css", css, regexp.MustCompile(`body\.dark \{`))
	if strings.Contains(css, "body.light {") {
		t.Error("style.css still carries the light-by-class theme: the canvas is light-first")
	}
	if strings.Contains(js, "prefers-color-scheme") {
		t.Error("app.js keeps the prefers-color-scheme auto-switch: the page must open light by default")
	}
	// The dark choice is one page-owned key, read and written through the two
	// guarded theme helpers, and the page boots through them — nothing else
	// of the Chief's state touches the device.
	mustMatch(t, "app.js", js, regexp.MustCompile(`const THEME_KEY = "chief\.theme";`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function storedTheme\(\) \{.*?localStorage\.getItem\(THEME_KEY\)`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function rememberTheme\(dark\) \{.*?localStorage\.setItem\(THEME_KEY,`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`(?m)^applyTheme\(storedTheme\(\)\);$`))
	// The shipped markup opens with no theme class: light until asked.
	mustMatch(t, "index.html", page, regexp.MustCompile(`(?m)^<body data-view="triage">$`))

	// The narrow rules keep the single column at phone width: the facts
	// strip and the meta grid collapse, the inbox row wraps.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)@media \(max-width: 620px\) \{.*\.facts \{ grid-template-columns: repeat\(auto-fit, minmax\(8rem, 1fr\)\); \}`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)@media \(max-width: 620px\) \{.*\.inbox-pick \{ flex-basis: 100%; \}`))
}

// --- CDT-697: the artboard conformance pass (SPEC-045 AC1–AC5) ---------
// The proofs are the shipped bytes again — the page has no build step and
// the lane has no JS runtime — and each one names the structure the
// operator's acceptance lines pin.

// cssBlock returns the body of one selector rule from the shipped
// stylesheet, so a token pin reads the rule it belongs to.
func cssBlock(t *testing.T, css, selector string) string {
	t.Helper()
	re := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(selector) + ` \{([^}]*)\}`)
	m := re.FindStringSubmatch(css)
	if m == nil {
		t.Fatalf("style.css ships no %s rule", selector)
	}
	return m[1]
}

// AC1: the home is the two-pane triage and nothing else. The inbox list
// mounts left at 360–420 px and the decision pane right, per
// Triage.dc.html; the route form, the Halts/Queue/Checks panels, the
// chat, and the lifecycle graph ship outside the home section, behind
// the nav.
func TestTheHomeIsTheTwoPaneTriage(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	homeEnd := strings.Index(page, `<section id="route-view"`)
	if homeEnd < 0 {
		t.Fatal(`index.html ships no <section id="route-view"> — the home boundary is unpinned`)
	}
	home := page[:homeEnd]

	// Both panes mount inside the home, the inbox left of the decision.
	for _, want := range []string{
		`<section id="board" class="main-view" data-conf="view-root">`,
		`<section id="triage" class="triage">`,
		`<section id="inbox"`, `id="inbox-list"`,
		`<section id="decision"`,
	} {
		if !strings.Contains(home, want) {
			t.Errorf("the home view ships no %s", want)
		}
	}
	if strings.Index(home, `id="inbox-list"`) > strings.Index(home, `id="decision"`) {
		t.Error("the home mounts the decision pane before the inbox list: the panes are reversed")
	}

	// The inbox column is the artboard pair: flex 1 1 360px, max 420px.
	inbox := cssBlock(t, css, ".inbox")
	for _, want := range []string{"flex: 1 1 360px", "max-width: 420px"} {
		if !strings.Contains(inbox, want) {
			t.Errorf("style.css inbox pane lacks %q: the Triage artboard column did not land", want)
		}
	}

	// The home sections AC1 lifts out: absent from the home, shipped in
	// the page (the route form and the console carry them, and the chat
	// rides its own view since CDT-698-C7).
	for _, id := range []string{`id="route-form"`, `id="halts"`, `id="queue"`,
		`id="checks"`, `id="view-chat"`, `id="lifecycle"`, `id="ticket-groups"`} {
		if strings.Contains(home, id) {
			t.Errorf("the home view ships %s: AC1 moved it behind the nav", id)
		}
		if !strings.Contains(page, id) {
			t.Errorf("%s left the page entirely: it must ride behind the nav", id)
		}
	}

	// The exits ride the nav: "Run a ticket" and the console.
	for _, want := range []string{`id="nav-route"`, "Run a ticket", `id="nav-console"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page ships no nav exit %s", want)
		}
	}
}

// AC2: the decision pane is a plain-language headline question and three
// choice cards — a label, a one-line effect, and a tag, one marked
// "Recommended" — with the "Why it halted" block, the output tail, and a
// steer note. Not small buttons. The cards read the same gate table the
// detail header uses.
func TestTheDecisionPaneIsChoiceCards(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	for _, want := range []string{
		`id="decision-question"`,
		`<div id="decision-choices" class="choices" role="group"`,
		"Why it halted",
		`<pre id="decision-output"`,
		`<form id="decision-steer-form"`,
		`id="decision-steer-text"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the decision pane ships no %s", want)
		}
	}

	// The card grid is the artboard's three columns, and a card is a card:
	// rounded, padded — not a small button.
	if !strings.Contains(cssBlock(t, css, ".choices"), "grid-template-columns: repeat(3, minmax(0, 1fr))") {
		t.Error("style.css ships no repeat(3, minmax(0, 1fr)) choice grid")
	}
	card := cssBlock(t, css, ".choice-card")
	for _, want := range []string{"border-radius: 14px", "padding: 16px"} {
		if !strings.Contains(card, want) {
			t.Errorf("the choice card CSS lacks %q: the cards are shrinking to buttons", want)
		}
	}

	// The three cards, each with its label, effect line, and the
	// recommended marker on the first allowed choice.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const CHOICES = \[.*verb: "resume".*verb: "retry".*verb: "stop".*\];`))
	for _, want := range []string{
		`el("span", "choice-label"`, `el("span", "choice-effect"`, `el("span", "choice-tag"`,
		`Take over the same session and continue from its last step.`,
		`Start a fresh attempt from the ticket. Uses one retry.`,
		`Halt the run as stopped by you. Nothing is resumed later.`,
		`"Recommended"`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the decision pane renders no %s", want)
		}
	}

	// The cards read the same gate as the detail header: the gate table,
	// the resume_supported cell, and the no-resume-route tag.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`allowedActionsFor\(r\)\.some\(\(a\) => a\.verb === c\.verb\)`))
	if !strings.Contains(js, `"no resume route"`) {
		t.Error("a host with no resume route gets no card tag naming the gate")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(`btn\.dataset\.recommended = "true"`))
	if !strings.Contains(page, `id="decision-open"`) {
		t.Error("the decision pane ships no route to the full detail")
	}
}

// AC3: the run detail matches RunDetail.dc.html — the breadcrumb, the
// header action group, the four-fact strip, the journal timeline rows,
// and the dark session-output panel with its steer bar.
func TestTheRunDetailMatchesTheArtboard(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	for _, want := range []string{
		`<button id="detail-back" type="button">Runs</button>`,
		`id="detail-crumb"`,
		`role="group" aria-label="Operator actions"`,
		`<dl id="detail-facts" class="facts"`,
		`<ol id="detail-events" class="events">`,
		`class="detail-block output-panel"`,
		`<pre id="detail-output"`,
		`<form id="steer-form"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the run detail ships no %s", want)
		}
	}

	// The facts strip is the artboard's four columns; the output panel is
	// the dark panel on the light page (the rule anchored at line head).
	if !strings.Contains(cssBlock(t, css, ".facts"), "grid-template-columns: repeat(4, minmax(0, 1fr))") {
		t.Error("style.css ships no repeat(4, minmax(0, 1fr)) facts strip")
	}
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?m)^\.output-panel \{[^}]*background: var\(--out-panel\);`))

	// The artboard's palette is the view's own (CDT-715-C2, r8): the run
	// detail scope carries RunDetail.dc.html's near-white, ink, blue, cards,
	// rules, and greys.
	detailScope := cssBlock(t, css, `body[data-view="detail"]`)
	for _, want := range []string{"--bg: #FAFAFA", "--text: #18181B",
		"--accent: #0B63CE", "--accent-hover: #084C9E", "--panel: #FFFFFF",
		"--panel2: #F4F4F5", "--border: #E7E7EA", "--muted: #5E5E66",
		"--faint: #5E5E66"} {
		if !strings.Contains(detailScope, want) {
			t.Errorf("the run detail scope lacks %q: the RunDetail artboard did not land", want)
		}
	}

	// The timeline rows carry the artboard's parts: dot, time, kind, note.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderEvents\(events\) \{.*el\("span", "dot"\).*el\("span", "ts".*el\("strong", "kind".*el\("span", "note"`))
	// CDT-715-C5 P3-4: the window is the artboard's own — RunDetail.html
	// shows five journal rows, so the slice is five and no more.
	mustMatch(t, "app.js", js, regexp.MustCompile(`const DETAIL_JOURNAL_ROWS = 5;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`events\.slice\(-DETAIL_JOURNAL_ROWS\)`))
}

// AC4: the visual language is the canvas — light-first, the white/orange
// accent, Inter and JetBrains Mono. docs/mockups/cdt-672/design.css is
// dropped as a reference: no web asset names it.
func TestTheVisualLanguageIsTheCanvas(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// Light-first: the root theme is the white canvas, no class required.
	root := cssBlock(t, css, ":root")
	for _, want := range []string{"--bg: #FFFFFF", "--accent: #C2410C"} {
		if !strings.Contains(root, want) {
			t.Errorf("style.css :root lacks %q: the canvas light theme did not land", want)
		}
	}

	// The orange accent family and the dark output token, shipped verbatim.
	for _, token := range []string{"#C2410C", "#EA580C", "#FFF7ED", "#FFEDD5",
		"#9A3412", "#0C0C0E"} {
		if !strings.Contains(css, token) {
			t.Errorf("style.css carries no %s token", token)
		}
	}
	for _, font := range []string{"Inter", "JetBrains Mono"} {
		if !strings.Contains(css, font) {
			t.Errorf("style.css carries no %s stack", font)
		}
	}

	// design.css is dropped: it conflicts, and no shipped asset references it.
	for name, text := range map[string]string{"index.html": page, "app.js": js, "style.css": css} {
		if strings.Contains(text, "design.css") {
			t.Errorf("%s references design.css: the CDT-672 sheet is dropped as a reference", name)
		}
	}
}

// AC5 (absorbing CDT-694): a run that waits on the operator never shows as
// plain "running". The stalled/no_progress checks reading folds the run
// into Needs-you with its reason, the tally names the stalled state, and
// the detail badge reads the stalled reading.
func TestANeedsYouRunNeverShowsPlainRunning(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The fold reads the checks row, never a client-side guess.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function isStalled\(r\) \{.*stateKey\(r\.state\) !== "running".*checksById.*c\.stalled.*c\.no_progress`))
	// The C5 fold lands last: needs-you keeps precedence over the
	// spawn-slot wait by this fold order.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runStateKey\(r\) \{.*isStoppedByYou\(r\).*isStalled\(r\).*return stateKey\(r\.state\);`))

	// The stalled state ranks with the needs-you states, right below halted.
	mustMatch(t, "app.js", js, regexp.MustCompile(`STATE_ORDER = \["halted", "stalled",`))

	// The inbox names the reason, and the tally folds through runStateKey.
	if !strings.Contains(js, `"Stalled · no session progress"`) {
		t.Error("the inbox renders no stalled reason line")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTally\(rows\) \{.*runStateKey\(r\)`))

	// The badge reading: a stalled run's state text never reads as the bare
	// journal state, in the card, the inbox, or the detail header.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function badgeText\(r\) \{.*isStalled\(r\).*\$\{r\.state\} · stalled \(needs you\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`badge\.textContent = badgeText\(d\)`))

	// The stalled state carries its own color token.
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`\[data-state="stalled"\] \{ --st: var\(--st-stalled\); \}`))
}

// --- CDT-698-C1: the shell — one header, every view one click away -----

// AC1: the header navigates to every view in one click — the home (Needs
// you), and the Summary, Board, Kanban, Timeline, Chat, Console, and route
// sections, each built by its epic child.
func TestTheHeaderNavigatesEveryViewInOneClick(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	nav := regexp.MustCompile(`(?s)<nav class="viewnav"[^>]*>(.*?)</nav>`).FindStringSubmatch(page)
	if nav == nil {
		t.Fatal("index.html ships no header view nav")
	}
	for _, id := range []string{"nav-summary", "nav-triage", "nav-board",
		"nav-kanban", "nav-timeline", "nav-chat", "nav-console", "nav-route"} {
		if !strings.Contains(nav[1], `id="`+id+`"`) {
			t.Errorf("the header nav lacks the %s button", id)
		}
	}
	// Every view section ships closed (built since C7; the epic has no
	// placeholder left).
	for _, id := range []string{"view-summary", "view-board", "view-kanban",
		"view-timeline", "view-chat"} {
		mustMatch(t, "index.html", page,
			regexp.MustCompile(`<section id="`+id+`"[^>]*hidden[^>]*>`))
	}
	// One table drives the nav: every view names its button.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)const VIEWS = \[.*?"nav-summary".*"nav-triage".*`+
			`"nav-board".*"nav-kanban".*"nav-timeline".*"nav-chat".*\];`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function showView\(view\) \{.*?document\.body\.dataset\.view = view;`))
	// A view hides the home behind it, like detail and the console.
	for _, view := range []string{"summary", "board", "kanban", "timeline", "chat"} {
		mustMatch(t, "style.css", css,
			regexp.MustCompile(`body\[data-view="`+view+`"\] #board,`))
	}
}

// AC3: the dark theme is the Console artboard's — its colors read off
// docs/mockups/chief-ui-canvas/Console.dc.html (artboard 02), with the
// mono type for ids and output carried by the bundled JetBrains Mono.
func TestTheDarkThemeMatchesTheConsoleArtboard(t *testing.T) {
	css := webAsset(t, "style.css")
	dark := cssBlock(t, css, "body.dark")
	for _, token := range []string{
		"--bg: #0B0E14", "--panel: #131824", "--panel2: #0F131C",
		"--border: #1C2230", "--border2: #2A3142",
		"--text: #C8D0E0", "--muted: #7E879A", "--sub: #A9B3C6",
		"--accent: #7AA2F7", "--accent-hover: #A9C1FF",
		"--badge-bg: #1B2A55", "--badge-ink: #DCE4FF",
		"--st-running: #7AA2F7", "--st-halted: #F2B866",
		"--st-completed: #7DCFA0", "--st-failed: #FF9AA2",
		"--out-panel: #131824", "--out-ink: #A9B3C6",
	} {
		if !strings.Contains(dark, token) {
			t.Errorf("body.dark lacks the Console token %q", token)
		}
	}
	// The Console view is the artboard in its own scope (CDT-715-C2 r8): the
	// dark palette rides the view in the light theme too, so the view's ink
	// lands on the view's surfaces and never on a white panel.
	consoleScope := cssBlock(t, css, `body[data-view="console"]`)
	for _, token := range []string{
		"--bg: #0B0E14", "--panel: #131824", "--panel2: #0F131C",
		"--border: #1C2230", "--border2: #2A3142", "--border3: #141A26",
		"--text: #C8D0E0", "--muted: #7E879A", "--sub: #A9B3C6",
		"--faint: #7E879A", "--field: #0F131C",
		"--accent: #7AA2F7", "--accent-hover: #A9C1FF",
	} {
		if !strings.Contains(consoleScope, token) {
			t.Errorf("the console scope lacks the Console token %q: the view ships ink without its surfaces", token)
		}
	}
	// The output panel is the Console session tail: its line colors are the
	// artboard's in both themes.
	for _, token := range []string{"#EEF2FA", "#7AA2F7", "#7DCFA0", "#FF9AA2", "#A9C1FF"} {
		if !strings.Contains(css, token) {
			t.Errorf("style.css carries no %s output token", token)
		}
	}

	// CDT-715-C4 P2-1/P3-2: the Layer A typography literals are the artboard's
	// own, and the checker's measured font-size rides its ±2 px group, so the
	// sheet keeps them as literals: the command input at 12.5px, the picked
	// title at 700.
	if b := cssBlock(t, css, `body[data-view="console"] [data-conf="command-input"]`); !strings.Contains(b, "font-size: 12.5px") {
		t.Error("the console's command input lost the artboard's 12.5px")
	}
	if b := cssBlock(t, css, `body[data-view="console"] [data-conf="selected-run"]`); !strings.Contains(b, "font-weight: 700") {
		t.Error("the console's picked title lost the artboard's 700 weight")
	}

	// CDT-715-C5 P3-5: the console's run-row marker is dynamic — the strip
	// sheds it while another view is up, and every activation path calls it,
	// so the shared DOM never ships two run-row owners.
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function markConsoleRunRows\(\) \{.*document\.body\.dataset\.view === "console".*card\.removeAttribute\("data-conf"\)`))
	if n := strings.Count(js, "markConsoleRunRows("); n != 3 {
		t.Errorf("app.js names markConsoleRunRows %d times, want 3: the declaration and its two call sites", n)
	}
}

// AC4: the served page makes no request outside 127.0.0.1 — every asset
// names loopback-relative paths, and the bundled faces load from the
// binary's own /static/fonts route, never a font CDN.
func TestTheServedPageLeavesLoopbackForNothing(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// No absolute URL may serve or fetch: the one a page names that is not a
	// loopback-relative path is the SVG namespace identifier, an element
	// name the browser never requests (the lifecycle graph), so the ban is
	// every other absolute URL.
	external := regexp.MustCompile(`https?://[^\s"'<>)]+`)
	for name, text := range map[string]string{"index.html": page, "app.js": js, "style.css": css} {
		for _, u := range external.FindAllString(text, -1) {
			if u == "http://www.w3.org/2000/svg" {
				continue
			}
			t.Errorf("%s names %s: the served page must not leave loopback", name, u)
		}
	}
	for _, face := range []string{"inter-regular.woff2", "inter-bold.woff2",
		"jetbrains-mono-regular.woff2", "jetbrains-mono-bold.woff2",
		"fraunces-latin.woff2", "space-grotesk-latin.woff2",
		"ibm-plex-mono-regular.woff2", "ibm-plex-mono-medium.woff2"} {
		mustMatch(t, "style.css", css,
			regexp.MustCompile(regexp.QuoteMeta(`url("/static/fonts/`+face+`")`)))
	}
	mustMatch(t, "style.css", css, regexp.MustCompile(`font-display: swap`))
}

// The fonts bundle (CDT-698-C1): the binary serves the woff2 bytes with
// their content type, and the fonts directory's README is provenance, not
// served content.
func TestTheBundledFontsServeFromTheBinary(t *testing.T) {
	for _, name := range []string{"fonts/inter-regular.woff2", "fonts/inter-bold.woff2",
		"fonts/jetbrains-mono-regular.woff2", "fonts/jetbrains-mono-bold.woff2",
		"fonts/fraunces-latin.woff2", "fonts/space-grotesk-latin.woff2",
		"fonts/ibm-plex-mono-regular.woff2", "fonts/ibm-plex-mono-medium.woff2"} {
		if _, err := fs.Stat(webFS, "web/"+name); err != nil {
			t.Errorf("the embedded web UI lacks fonts/%s: %v", strings.TrimPrefix(name, "fonts/"), err)
		}
	}
	readme := webSourceFile(t, "fonts/README.md")
	for _, want := range []string{"Inter", "JetBrains Mono", "OFL",
		"https://github.com/rsms/inter/releases", "https://github.com/JetBrains/JetBrainsMono/releases",
		"Fraunces", "Space Grotesk", "IBM Plex Mono",
		"https://fonts.gstatic.com/s/fraunces", "https://fonts.gstatic.com/s/spacegrotesk",
		"https://fonts.gstatic.com/s/ibmplexmono"} {
		if !strings.Contains(readme, want) {
			t.Errorf("fonts/README.md does not record %q", want)
		}
	}

	_, c := fixtureChief(t)
	srv := httptest.NewServer(withUI(c.Handler()))
	t.Cleanup(srv.Close)

	for _, name := range []string{"inter-regular.woff2", "inter-bold.woff2",
		"jetbrains-mono-regular.woff2", "jetbrains-mono-bold.woff2",
		"fraunces-latin.woff2", "space-grotesk-latin.woff2",
		"ibm-plex-mono-regular.woff2", "ibm-plex-mono-medium.woff2"} {
		res, err := probe(srv, "GET", "/static/fonts/"+name)
		if err != nil {
			t.Fatalf("GET /static/fonts/%s: %v", name, err)
		}
		if res.StatusCode != http.StatusOK {
			t.Errorf("GET /static/fonts/%s = %d, want 200", name, res.StatusCode)
			res.Body.Close()
			continue
		}
		if ct := res.Header.Get("Content-Type"); ct != "font/woff2" {
			t.Errorf("GET /static/fonts/%s content type = %q, want font/woff2", name, ct)
		}
		var magic [4]byte
		if _, err := io.ReadFull(res.Body, magic[:]); err != nil || string(magic[:]) != "wOF2" {
			t.Errorf("GET /static/fonts/%s does not carry woff2 bytes", name)
		}
		res.Body.Close()
	}
	// The README never serves: the page's surface carries no provenance text.
	if status, _ := getStatus(t, srv, "/static/fonts/README.md"); status != http.StatusNotFound {
		t.Errorf("GET /static/fonts/README.md = %d, want 404", status)
	}
}

// --- CDT-698-C2: a run the operator stopped is not an alarm ----------

// runsFixtureJSON is the /v1/runs answer the CDT-698-C2 report ships with:
// the six Grok runs the operator stopped on purpose and the one run that
// finished. The bytes are the served shape —
// TestTheRunsFixtureIsTheServedRunShape replays the same runs through the
// journal and pins the served row's fields against them.
const runsFixtureJSON = `{
  "runs": [
    {"run_id": "cdt-691-progress-row", "state": "halted:operator_halt", "ticket": "CDT-691",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T08:41:02Z",
     "halt": {"run_id": "cdt-691-progress-row", "seq": 14, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418823)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T08:41:02Z", "notified": true},
     "slot": "released", "phase": "implement", "runner_type": "container",
     "premise": "/orchestrate CDT-691 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-693-session-beat", "state": "halted:operator_halt", "ticket": "CDT-693",
     "owner": "chiefd", "model": "sonnet", "stint": 2, "last_heartbeat_ts": "2026-11-29T08:33:47Z",
     "halt": {"run_id": "cdt-693-session-beat", "seq": 21, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418790)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T08:33:47Z", "notified": true},
     "slot": "released", "phase": "review", "runner_type": "container",
     "premise": "/orchestrate CDT-693 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-694-no-progress", "state": "halted:operator_halt", "ticket": "CDT-694",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T08:20:11Z",
     "halt": {"run_id": "cdt-694-no-progress", "seq": 9, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418712)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T08:20:11Z", "notified": true},
     "slot": "released", "phase": "implement", "runner_type": "container",
     "premise": "/orchestrate CDT-694",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-695-steer-note", "state": "halted:operator_halt", "ticket": "CDT-695",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T07:58:30Z",
     "halt": {"run_id": "cdt-695-steer-note", "seq": 17, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418601)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T07:58:30Z", "notified": true},
     "slot": "released", "phase": "implement", "runner_type": "container",
     "premise": "/orchestrate CDT-695 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-696-premise-delivery", "state": "halted:operator_halt", "ticket": "CDT-696",
     "owner": "chiefd", "model": "sonnet", "stint": 3, "last_heartbeat_ts": "2026-11-29T07:41:55Z",
     "halt": {"run_id": "cdt-696-premise-delivery", "seq": 33, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418544)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T07:41:55Z", "notified": true},
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-696 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-697-two-pane-triage", "state": "halted:operator_halt", "ticket": "CDT-697",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T07:12:09Z",
     "halt": {"run_id": "cdt-697-two-pane-triage", "seq": 12, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418402)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T07:12:09Z", "notified": true},
     "slot": "released", "phase": "review", "runner_type": "container",
     "premise": "/orchestrate CDT-697 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-690-web-ui-v2", "state": "completed", "ticket": "CDT-690",
     "owner": "chiefd", "model": "sonnet", "stint": 4, "last_heartbeat_ts": "2026-11-29T06:40:00Z",
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-690 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true}
  ]
}`

// fixtureRunsRows decodes the fixture. The strict decode is the first half of
// the AC4 proof: every key the fixture carries is a field chief encodes, so
// the fixture cannot invent a field the API does not serve.
func fixtureRunsRows(t *testing.T) []chief.RunDetail {
	t.Helper()
	var doc struct {
		Runs []chief.RunDetail `json:"runs"`
	}
	dec := json.NewDecoder(strings.NewReader(runsFixtureJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("the CDT-698-C2 fixture is not the served /v1/runs shape: %v", err)
	}
	return doc.Runs
}

// seedStoppedRunsChief is fixtureChief over a journal that carries one run per
// id: claimed, started, then halted with the reason the stop verb names
// (operator_halt) — the same rows the agent's stop path writes — plus one run
// that completed. The AC4 fixture is measured against what this chief serves.
func seedStoppedRunsChief(t *testing.T, stoppedIDs []string, completedID string) *chief.Chief {
	t.Helper()
	ctx := context.Background()
	eng, err := journal.OpenPath(ctx, filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	seed := func(runID, ticket string, complete bool) {
		m := runmachine.New(eng, runID)
		// The workflow is empty on purpose: the report's rows carry none, and
		// the inbox row is what shows that (the served key set must match the
		// fixture's, and the fixture names no workflow key).
		token, err := m.Claim(ctx, "ui-fixture", ticket, "", "sonnet")
		if err != nil {
			t.Fatalf("claim %s: %v", runID, err)
		}
		if err := m.Start(ctx, "ui-fixture", token, "sonnet"); err != nil {
			t.Fatalf("start %s: %v", runID, err)
		}
		if complete {
			if err := m.Complete(ctx, "ui-fixture", token, nil, nil); err != nil {
				t.Fatalf("complete %s: %v", runID, err)
			}
			return
		}
		if err := m.Halt(ctx, "ui-fixture", token, runmachine.ReasonOperatorHalt,
			"stopped by the operator (pid 418823)"); err != nil {
			t.Fatalf("operator halt %s: %v", runID, err)
		}
	}
	for _, id := range stoppedIDs {
		seed(id, ticketOfRunID(id), false)
	}
	seed(completedID, ticketOfRunID(completedID), true)

	return chief.NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		chief.WithModelMap(fixtureModels{}),
		chief.WithVersion(fixtureVersion, fixtureCommit),
		chief.WithPhaseEvents(func(context.Context, string) ([]spool.Record, error) {
			return nil, nil
		}))
}

// ticketOfRunID names the ticket a slug run id carries: the first two
// segments, upper-cased ("cdt-691-progress-row" is CDT-691's first attempt).
func ticketOfRunID(runID string) string {
	parts := strings.SplitN(runID, "-", 3)
	if len(parts) < 2 {
		return strings.ToUpper(runID)
	}
	return strings.ToUpper(parts[0] + "-" + parts[1])
}

// servedRuns reads GET /v1/runs off a live handler.
func servedRuns(t *testing.T, c *chief.Chief) []chief.RunDetail {
	t.Helper()
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	status, raw := getStatus(t, srv, "/v1/runs")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/runs = %d, want 200", status)
	}
	var doc struct {
		Runs []chief.RunDetail `json:"runs"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("GET /v1/runs is not the board document: %v (%s)", err, raw)
	}
	return doc.Runs
}

// jsonKeysOf lists the JSON keys one decoded document row carries.
func jsonKeysOf(t *testing.T, raw string) []string {
	t.Helper()
	var row map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(row))
	for k := range row {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// jsStringConst lifts one string constant out of the shipped script, so a
// test reads the page's own value instead of copying it.
func jsStringConst(t *testing.T, js, pattern string) string {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(js)
	if m == nil {
		t.Fatalf("app.js ships no string that matches %s", pattern)
	}
	return m[1]
}

// jsStringArray lifts one shipped array of string literals out of app.js.
func jsStringArray(t *testing.T, js, pattern string) []string {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(js)
	if m == nil {
		t.Fatalf("app.js ships no array that matches %s", pattern)
	}
	var out []string
	for _, s := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(m[1], -1) {
		out = append(out, s[1])
	}
	if len(out) == 0 {
		t.Fatalf("the array app.js ships for %s carries no entries", pattern)
	}
	return out
}

// jsStringMap lifts one shipped object of string values out of app.js.
func jsStringMap(t *testing.T, js, pattern string) map[string]string {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(js)
	if m == nil {
		t.Fatalf("app.js ships no object that matches %s", pattern)
	}
	out := map[string]string{}
	for _, kv := range regexp.MustCompile(`(\w+):\s*"([^"]*)"`).FindAllStringSubmatch(m[1], -1) {
		out[kv[1]] = kv[2]
	}
	if len(out) == 0 {
		t.Fatalf("the object app.js ships for %s carries no entries", pattern)
	}
	return out
}

// inboxRules is the inbox's own rule set, lifted from the shipped script: the
// halt reason the operator owns, the guard that keeps it out of the needs-you
// set, the urgency order, the needs-you state set, and the plain-language
// reading of each named halt.
type inboxRules struct {
	operatorReason string
	guard          string
	order          []string
	needStates     []string
	readings       map[string]string
}

func inboxRulesFor(t *testing.T, js string) inboxRules {
	t.Helper()
	body := regexp.MustCompile(`(?s)function waitsOnOperator\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no waitsOnOperator rule")
	}
	guard := regexp.MustCompile(`if \((isStoppedByYou\(r\))\) return false;`).
		FindStringSubmatch(body[1])
	if guard == nil {
		t.Fatal("waitsOnOperator carries no guard that sends the run you stopped out of the needs-you set")
	}
	return inboxRules{
		operatorReason: jsStringConst(t, js, `const OPERATOR_HALT = "([^"]+)"`),
		guard:          guard[1],
		order:          jsStringArray(t, js, `(?s)const STATE_ORDER = \[(.*?)\];`),
		needStates: jsStringArray(t, js,
			`(?s)function waitsOnOperator\(r\) \{.*?return \[(.*?)\]\.includes`),
		readings: jsStringMap(t, js, `(?s)const HALT_READINGS = \{(.*?)\};`),
	}
}

// inboxReading is one fixture row read through the tables the test lifted out
// of app.js. The lane ships no JS runtime (see the file header), so the page's
// own data tables are applied to the fixture rows here. The stalled fold is
// the one rule the fixture cannot reach: it reads GET /v1/checks, and this
// fixture carries no running row.
type inboxReading struct {
	row      chief.RunDetail
	key      string
	label    string
	needsYou bool
	rank     int
}

func readInbox(rules inboxRules, rows []chief.RunDetail) []inboxReading {
	out := make([]inboxReading, 0, len(rows))
	for _, r := range rows {
		state := r.State
		if state == "" {
			state = "new"
		}
		key := state
		if strings.HasPrefix(state, "halted:") {
			key = "halted"
		}
		label := ""
		if key == "halted" && r.Halt != nil && r.Halt.Reason == rules.operatorReason {
			// The page's guard is what folds the row: without it the row stays
			// a halt and the badge counts it.
			if rules.guard == "isStoppedByYou(r)" {
				key = "stopped"
				label = rules.readings[r.Halt.Reason]
			}
		}
		reading := inboxReading{row: r, key: key, label: label, rank: len(rules.order)}
		for i, s := range rules.order {
			if s == key {
				reading.rank = i
				break
			}
		}
		for _, s := range rules.needStates {
			if s == key {
				reading.needsYou = true
				break
			}
		}
		out = append(out, reading)
	}
	return out
}

// AC4: the fixture is the shape the API serves. The six stopped runs and the
// completed run replay through the journal, and the served row carries the
// same state string, the same halt reason, and a key set the fixture row
// already carries.
func TestTheRunsFixtureIsTheServedRunShape(t *testing.T) {
	rows := fixtureRunsRows(t)
	if len(rows) != 7 {
		t.Fatalf("the fixture carries %d runs, want 6 stopped and 1 completed", len(rows))
	}
	stopped := 0
	for _, r := range rows {
		switch r.State {
		case "halted:operator_halt":
			stopped++
			if r.Halt == nil || r.Halt.Reason != runmachine.ReasonOperatorHalt {
				t.Errorf("row %s carries no %s halt report", r.RunID, runmachine.ReasonOperatorHalt)
			}
			if r.Host != "grok" {
				t.Errorf("row %s host = %q, want grok", r.RunID, r.Host)
			}
		case "completed":
		default:
			t.Errorf("the fixture row %s carries the state %q, want the report's two states",
				r.RunID, r.State)
		}
	}
	if stopped != 6 {
		t.Errorf("the fixture carries %d operator-stopped runs, want 6", stopped)
	}

	c := seedStoppedRunsChief(t,
		[]string{"cdt-691-progress-row", "cdt-693-session-beat", "cdt-694-no-progress",
			"cdt-695-steer-note", "cdt-696-premise-delivery", "cdt-697-two-pane-triage"},
		"cdt-690-web-ui-v2")
	served := servedRuns(t, c)
	if len(served) != 7 {
		t.Fatalf("the journal serves %d runs, want the fixture's 7", len(served))
	}
	fixture := map[string]chief.RunDetail{}
	for _, r := range rows {
		fixture[r.RunID] = r
	}
	for _, s := range served {
		want, ok := fixture[s.RunID]
		if !ok {
			t.Fatalf("the served run %s is not in the fixture", s.RunID)
		}
		if s.State != want.State {
			t.Errorf("served %s state = %q, the fixture reads %q", s.RunID, s.State, want.State)
		}
		if s.Halt == nil {
			if want.Halt != nil {
				t.Errorf("served %s carries no halt report, the fixture carries one", s.RunID)
			}
			continue
		}
		if want.Halt == nil {
			t.Errorf("served %s carries halt %+v, the fixture carries none", s.RunID, *s.Halt)
			continue
		}
		if s.Halt.Reason != want.Halt.Reason || s.Halt.Budget != want.Halt.Budget ||
			s.Halt.Remaining != want.Halt.Remaining {
			t.Errorf("served %s halt = %s budget %d/%d, the fixture reads %s budget %d/%d",
				s.RunID, s.Halt.Reason, s.Halt.Remaining, s.Halt.Budget,
				want.Halt.Reason, want.Halt.Remaining, want.Halt.Budget)
		}
	}

	// Every key the served row carries is a key the fixture row carries: the
	// fixture copied the served shape, it did not invent one.
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	_, raw := getStatus(t, srv, "/v1/runs")
	var doc struct {
		Runs []json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	var first json.RawMessage
	for _, r := range doc.Runs {
		var row struct {
			RunID string `json:"run_id"`
		}
		if err := json.Unmarshal(r, &row); err != nil {
			t.Fatal(err)
		}
		if row.RunID != "cdt-691-progress-row" {
			continue
		}
		first = r
	}
	if first == nil {
		t.Fatal("the served document carries no cdt-691-progress-row row")
	}
	for _, k := range jsonKeysOf(t, string(first)) {
		if !strings.Contains(runsFixtureJSON, `"`+k+`":`) {
			t.Errorf("the served row key %q is absent from the fixture: the fixture is not the served shape", k)
		}
	}
}

// AC1: a run the operator stopped reads "Stopped · by you", carries no
// highlight bar, ranks below every run that waits on the operator, and is
// absent from the "Needs you" badge. Rendered from the AC4 fixture.
func TestARunYouStoppedIsAPlainStoppedRowBelowTheOnesThatNeedYou(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")
	rules := inboxRulesFor(t, js)
	rows := fixtureRunsRows(t)

	if got := rules.readings[rules.operatorReason]; got != "Stopped · by you" {
		t.Errorf("the operator halt reads %q, want %q", got, "Stopped · by you")
	}

	// The fold: the operator's own halt takes the stopped key, never halted.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function isStoppedByYou\(r\) \{.*stateKey\(r\.state\) === "halted".*r\.halt\.reason === OPERATOR_HALT`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runStateKey\(r\) \{.*isStoppedByYou\(r\).*"stopped"`))

	board := readInbox(rules, rows)
	if len(board) != 7 {
		t.Fatalf("the render read %d rows, want 7", len(board))
	}
	counted := 0
	stopped := 0
	for _, b := range board {
		if b.key != "stopped" {
			continue
		}
		stopped++
		if b.needsYou {
			t.Errorf("row %s: a run the operator stopped counts in the Needs-you badge", b.row.RunID)
		}
		if b.label != "Stopped · by you" {
			t.Errorf("row %s reads %q, want %q", b.row.RunID, b.label, "Stopped · by you")
		}
	}
	if stopped != 6 {
		t.Errorf("the inbox folded %d rows to stopped, want the fixture's 6", stopped)
	}
	for _, b := range board {
		if b.needsYou {
			counted++
		}
	}
	if counted != 0 {
		t.Errorf("the badge counts %d runs for the fixture, want 0", counted)
	}

	// The badge is the needs-you count and nothing else; the completed run is
	// not listed.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`\$\("inbox-count"\)\.textContent = String\([a-zA-Z]+\.length\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`rows\.filter\(\(r\) => runStateKey\(r\) !== "completed"\)`))

	// The order: stopped sits below every state that waits on the operator
	// and above the live ones (Triage.dc.html).
	rank := func(key string) int {
		for i, s := range rules.order {
			if s == key {
				return i
			}
		}
		t.Fatalf("STATE_ORDER names no %q position", key)
		return -1
	}
	for _, waiting := range []string{"halted", "stalled", "failed"} {
		if rank("stopped") <= rank(waiting) {
			t.Errorf("STATE_ORDER ranks stopped (%d) at or above %s (%d): the run you stopped leads the runs that need you",
				rank("stopped"), waiting, rank(waiting))
		}
	}
	for _, live := range []string{"running", "claimed", "new"} {
		if rank("stopped") >= rank(live) {
			t.Errorf("STATE_ORDER ranks stopped (%d) at or below %s (%d)",
				rank("stopped"), live, rank(live))
		}
	}

	// The row: the highlight bar belongs to a run that waits, so a stopped
	// row is plain.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`if \(waitsOnOperator\(r\)\) row\.dataset\.needs = "you";`))
	row := cssBlock(t, css, ".inbox-row")
	if !strings.Contains(row, "border-left: 3px solid transparent") {
		t.Error("style.css ships no plain inbox row: the highlight bar has no default to fall back to")
	}
	for _, hl := range regexp.MustCompile(`\.inbox-row\[[^\]]*\] \{[^}]*\}`).FindAllString(css, -1) {
		if strings.Contains(hl, "stopped") {
			t.Errorf("style.css highlights the stopped row: %s", hl)
		}
	}
}

// AC2: the decision pane opens only for a run that waits on the operator.
// The fixture's six stopped runs and one finished run ask nothing, so the pane
// keeps its calm empty state and a stopped row opens the run detail instead.
func TestTheDecisionPaneOpensOnlyForARunThatWaitsOnYou(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	rules := inboxRulesFor(t, js)

	// One rule for the badge, the row, and the pane: the pane's source list is
	// the needs-you filter, so the pane cannot open on a run you stopped.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDecision\(rows\) \{.*inboxRows\(rows\)\.filter\(waitsOnOperator\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*filter\(waitsOnOperator\)`))

	// A row that does not wait opens the run detail, where its verbs live.
	handler := regexp.MustCompile(`(?s)\$\("inbox-list"\)\.addEventListener\("click", \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no inbox-list click handler")
	}
	if !strings.Contains(handler[1], "waitsOnOperator") || !strings.Contains(handler[1], "openDetail") {
		t.Error("the inbox click handler sends a run that does not wait on you nowhere: it must open the run detail")
	}

	// The fixture asks for no decision: nothing waits, so the pane empties.
	board := readInbox(rules, fixtureRunsRows(t))
	waiting := 0
	for _, b := range board {
		if b.needsYou {
			waiting++
		}
	}
	if waiting != 0 {
		t.Fatalf("the fixture leaves %d runs waiting on the operator, want 0", waiting)
	}
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function renderDecision\(rows\) \{.*if \(!r\) \{\s*clearDecision\(\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function clearDecision\(\) \{.*\$\("decision-choices"\)\.replaceChildren\(\)`))

	// The calm empty state: one plain sentence, no halt code, no retry math,
	// mounted on the page and set by the script.
	calm := "Nothing needs you. No run waits on a decision."
	if !strings.Contains(js, `"`+calm+`"`) {
		t.Error("app.js empties the decision pane with no calm sentence")
	}
	if !strings.Contains(page, calm) {
		t.Errorf("index.html mounts no calm empty state %q in the decision pane", calm)
	}
	for _, banned := range []string{"operator_halt", "retry 0/0"} {
		if strings.Contains(page, banned) {
			t.Errorf("the page's empty state carries the machine text %q", banned)
		}
	}
}

// AC3: the row text is plain language — the ticket and the first line of the
// premise, the host, and the retry count only when a budget is above 0. No
// "?" placeholders and no raw reason codes.
func TestTheInboxRowSpeaksPlainLanguage(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := inboxRulesFor(t, js)
	rows := fixtureRunsRows(t)

	// The subject is the ticket plus the premise's first line, never a bare
	// run id and never a guess.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function inboxTitle\(r\) \{.*firstLine\(r\.premise`))
	// Host and phase ride the meta line, and each is pushed only when present.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function inboxMeta\(r\) \{.*if \(r\.host\) meta\.push.*if \(r\.phase\) meta\.push`))
	// The retry count is a fact about a budget: the operator halt has none, so
	// the row says nothing about retries.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`if \(r\.halt && r\.halt\.retry_budget > 0\) \{`))

	// No placeholder text and no machine text in the row.
	for _, banned := range []string{`"host?"`, `"workflow?"`, `"Halted · ${r.halt.reason}"`,
		"retry ${r.halt.retry_remaining}/${r.halt.retry_budget}"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js renders the inbox from the machine text %s", banned)
		}
	}

	// Every named halt the run machine can journal has a plain-language
	// reading; an unnamed reason falls back to prose, never to its code.
	for _, want := range []string{runmachine.ReasonStalled, runmachine.ReasonLeaseLost,
		runmachine.ReasonReconcileFailed, runmachine.ReasonBudgetExhausted,
		runmachine.ReasonOperatorHalt, runmachine.ReasonHandshakeFailed,
		runmachine.ReasonPremiseUndelivered, runmachine.ReasonWorkflowHalt} {
		if _, ok := rules.readings[want]; !ok {
			t.Errorf("the inbox has no plain-language reading for the %q halt", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`HALT_READINGS\[r\.halt\.reason\] \|\| HALT_FALLBACK_READING`))
	if rules.readings[rules.operatorReason] == rules.operatorReason {
		t.Error("the operator halt reads its own reason code")
	}

	// The fixture rows carry the facts the row prints, so a row is never an
	// empty shell of placeholders.
	for _, r := range rows {
		if r.Host == "" {
			t.Errorf("fixture row %s carries no host: the row would print nothing where the host goes", r.RunID)
		}
		if firstLine := strings.SplitN(r.Premise, "\n", 2)[0]; firstLine == "" {
			t.Errorf("fixture row %s carries no premise line: the row would print no subject", r.RunID)
		}
	}
}

// AC1 styling: the stopped row is the artboard's plain row in both themes —
// the red label rides a token that light and dark each define.
func TestTheStoppedRowCarriesTheArtboardPlainStyleInBothThemes(t *testing.T) {
	css := webAsset(t, "style.css")

	mustMatch(t, "style.css", css,
		regexp.MustCompile(`\[data-state="stopped"\] \{ --st: var\(--st-stopped\); \}`))
	for _, block := range []string{"root", "body.dark"} {
		body := cssBlock(t, css, block)
		if !strings.Contains(body, "--st-stopped:") {
			t.Errorf("%s defines no --st-stopped token: the stopped label is unreadable in that theme", block)
		}
	}
	// The label color is the artboard's Stopped red in light; dark takes the
	// Console's own red family.
	if !strings.Contains(cssBlock(t, css, "root"), "--st-stopped: #B91C1C") {
		t.Error("the light --st-stopped token is not the Triage artboard's Stopped red (#B91C1C)")
	}
	kind := cssBlock(t, css, ".inbox-kind")
	if !strings.Contains(kind, "var(--st") {
		t.Error(".inbox-kind takes no --st token: the row label cannot carry the state color")
	}
}

var (
	fetchCall  = regexp.MustCompile(`(getJSON|postJSON)\(\s*["\x60]([^"\x60]+)["\x60]`)
	templateIn = regexp.MustCompile(`\$\{[^}]*\}`)
	// The placeholders the script interpolates, with the value the probe
	// substitutes: the output bound is an integer and the action verb comes
	// from the gate table, so the probe names one legal verb — the other two
	// are proved mounted in TestNewEndpointsServeOnTheLoopbackHandler.
	placeholders = strings.NewReplacer("${action.verb}", "stop",
		"${OUTPUT_LINES}", "200", "${DECISION_OUTPUT_LINES}", "12")
)

// AC9: every read the UI makes is a /v1 endpoint of chief.Handler. The fetch
// targets are lifted out of the shipped script and each one is proved to be
// a verb the Chief's own handler answers — no UI-only endpoint, no private
// state source, and no second interface.
func TestTheUIReadsOnlyTheAPI(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	calls := fetchCall.FindAllStringSubmatch(js, -1)
	if len(calls) < 12 {
		t.Fatalf("the script makes %d API calls, want the board, detail, "+
			"events, output, model, route, correction, and the three actions", len(calls))
	}
	type target struct{ method, path string }
	seen := map[target]bool{}
	for _, m := range calls {
		method := "GET"
		if m[1] == "postJSON" {
			method = "POST"
		}
		// A template placeholder names a value the browser fills in; the
		// probe substitutes a run id the journal does not hold, so the verb
		// is proved with no side effect.
		path := templateIn.ReplaceAllString(placeholders.Replace(m[2]), "ui-probe")
		if !strings.HasPrefix(m[2], "/v1/") {
			t.Errorf("the UI fetches %s, which is not a /v1 endpoint", m[2])
		}
		if strings.HasPrefix(m[2], "//") || strings.Contains(m[2], "://") {
			t.Errorf("the UI fetches the absolute target %q, which leaves loopback", m[2])
		}
		seen[target{method: method, path: path}] = true
	}
	if len(seen) < 12 {
		t.Errorf("the UI reads %d endpoints, want the whole v2 surface", len(seen))
	}
	if !seen[target{method: "POST", path: "/v1/runs/ui-probe/stop"}] {
		t.Error("the action buttons post no /v1/runs/{run}/<verb> endpoint")
	}

	// No private state source: the page keeps the one read source (AC9) plus
	// the Chief's two live feeds (SPEC-047 M9). The one device-local surface
	// is the page's own theme key (CDT-698-C1, pinned in
	// TestThePagesCarryTheLightFirstTheme) — the Chief's state never lands
	// on the device.
	for _, banned := range []string{"sessionStorage", "document.cookie",
		"XMLHttpRequest", "WebSocket", "indexedDB"} {
		if strings.Contains(js, banned) || strings.Contains(page, banned) {
			t.Errorf("the UI uses %q: the state source must stay the API", banned)
		}
	}
	// SPEC-047 M9 replaced the blanket EventSource ban with a narrower rule: a
	// stream is an API read, so every stream target is a same-origin /v1 path
	// — never an absolute target, never a channel of its own.
	for _, m := range regexp.MustCompile(`new EventSource\(([^\n]*?)\);`).
		FindAllStringSubmatch(js, -1) {
		target := templateIn.ReplaceAllString(m[1], "ui-probe")
		if strings.Contains(m[1], "://") || strings.Contains(target, "//") {
			t.Errorf("the UI opens the stream to %q, which leaves loopback", m[1])
		}
		if path := strings.Trim(target, "\"'`"); !strings.HasPrefix(path, "/v1/") {
			t.Errorf("the UI opens a stream at %q: a stream is a /v1 read (SPEC-047 M9)", m[1])
		}
	}
	// Every localStorage touch names one of the page's four keys: the theme key
	// (CDT-698-C1), the kanban toggle set (the R2 ruling, CDT-753-C6), the
	// Console's grouping choice (the R4 ruling, same wave), and the Console's
	// disclosure (ruling 3e92aabf, class C1). Nothing else stores.
	for _, m := range regexp.MustCompile(`localStorage\.\w+\([^)]*\)`).FindAllString(js, -1) {
		if !strings.Contains(m, "THEME_KEY") && !strings.Contains(m, "KANBAN_TOGGLE_KEY") &&
			!strings.Contains(m, "CONSOLE_GROUP_KEY") &&
			!strings.Contains(m, "CONSOLE_DETAILS_KEY") {
			t.Errorf("the UI touches localStorage outside its theme and toggle keys: %q", m)
		}
	}
	if regexp.MustCompile(`\.innerHTML`).MatchString(js + page) {
		t.Error("the UI assigns to innerHTML: untrusted text must land through textContent")
	}

	_, c := fixtureChief(t)
	srv := httptest.NewServer(withUI(c.Handler()))
	t.Cleanup(srv.Close)

	for target := range seen {
		// CDT-753-C6 ruling (R5): the thread's rows arrive through
		// GET /v1/chat, which the conformance seam serves from the fixture's
		// chat record. chiefd proper records no thread — the journal carries
		// no chat kind — so the verb answers the mux's 404 and the page keeps
		// the seed the board rows give it (seedChatView's empty-read path,
		// pinned by TestTheChatThreadRendersTheJournaledRowsInTheirOrder). The
		// read stays same-origin /v1, and the probe below still bites on it.
		if target.method == "GET" && target.path == "/v1/chat" {
			res, err := probe(srv, target.method, target.path)
			if err != nil {
				t.Errorf("%s %s: %v", target.method, target.path, err)
				continue
			}
			if res.StatusCode != http.StatusNotFound {
				t.Errorf("GET /v1/chat = %d, want the 404 the page's seed fallback answers",
					res.StatusCode)
			}
			res.Body.Close()
			continue
		}
		res, err := probe(srv, target.method, target.path)
		if err != nil {
			t.Errorf("%s %s: %v", target.method, target.path, err)
			continue
		}
		// chief.Handler answers every verb with JSON; a path the handler does
		// not mount answers the mux's plain-text 404 page.
		if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Errorf("%s %s = %d %s, want a chief.Handler verb",
				target.method, target.path, res.StatusCode, ct)
		}
		res.Body.Close()
	}
}

// AC6: the new endpoints serve on the same loopback handler as the existing
// API and the page. The action verbs are probed on a run the journal does
// not hold, so the verbs are proved mounted with no run to act on.
func TestNewEndpointsServeOnTheLoopbackHandler(t *testing.T) {
	_, c := fixtureChief(t)
	srv := httptest.NewServer(withUI(c.Handler()))
	t.Cleanup(srv.Close)

	if err := loopbackOnly(strings.TrimPrefix(srv.URL, "http://")); err != nil {
		t.Fatalf("the fixture handler serves off loopback: %v", err)
	}

	// The page and the new reads ride the one port. The served page is the
	// triage home (CDT-697 AC1): its heading is the Needs-you inbox.
	page, body := getStatus(t, srv, "/")
	if page != http.StatusOK || !strings.Contains(body, "Needs you") {
		t.Fatalf("GET / = %d %s, want the triage home page", page, body)
	}
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"/v1/runs", []string{`"run_id":"CDT-672"`, `"ticket":"CDT-672"`, `"attempt":1`,
			`"resume_supported":`}},
		{"/v1/runs/CDT-672", []string{`"state":"running"`, `"attempt":1`}},
		{"/v1/runs/CDT-672/events", []string{`"events":`}},
		{"/v1/runs/CDT-672/output?lines=20", []string{`"lines":[]`, `"reason":`}},
		{"/v1/model?agent=ic5", []string{`"model":"sonnet"`, `"source":"map"`}},
		{"/v1/version", []string{`"version":"` + fixtureVersion + `"`,
			`"commit":"` + fixtureCommit + `"`}},
	} {
		status, got := getStatus(t, srv, tc.path)
		if status != http.StatusOK {
			t.Errorf("GET %s = %d %s, want 200", tc.path, status, got)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("GET %s = %s, want %s", tc.path, got, want)
			}
		}
	}

	// The three action verbs are mounted: an unknown run answers the Chief's
	// typed refusal, never a page and never a UI-only route.
	for _, verb := range []string{"stop", "resume", "retry"} {
		path := "/v1/runs/ui-unknown/" + verb
		status, got := probeStatus(t, srv, "POST", path)
		if status != http.StatusNotFound || !strings.Contains(got, "chief: unknown run") {
			t.Errorf("POST %s = %d %s, want 404 with the typed refusal", path, status, got)
		}
	}
}

// AC3 (CDT-678): the page names the build it is talking to. The version and
// commit come from GET /v1/version — the one API, no UI-only endpoint, no
// build step — read once at load, and they land through textContent. A failed
// read renders no version at all rather than one the binary did not serve.
func TestThePageShowsTheServedBuildIdentity(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	mustMatch(t, "index.html", page, regexp.MustCompile(`<span id="build-version" class="muted"></span>`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`getJSON\("/v1/version"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`\$\("build-version"\)\.textContent = `+"`chiefd"))
	// The failed read clears the line: the page renders no version, never a
	// guessed one.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)catch \(err\) \{.*\$\("build-version"\)\.textContent = "";`))
	// Read once at load — the identity is the binary's and cannot change under
	// a live board — so the page never polls it.
	mustMatch(t, "app.js", js, regexp.MustCompile(`(?m)^loadVersion\(\);$`))
	if strings.Contains(js, "setInterval(loadVersion") {
		t.Error("the page polls the version: the build identity is read once at load")
	}
	// The shipped markup carries no version of its own.
	if regexp.MustCompile(`<span id="build-version"[^>]*>[^<]+<`).MatchString(page) {
		t.Error("index.html ships a version: the page shows only what the API serves")
	}
}

// fixtureVersion and fixtureCommit stand in for the build stamp (SPEC-043
// CDT-678 AC1): the values -ldflags -X carries into a built chiefd. The
// fixture chief serves them, so the page's version line is proved against the
// API, never against a value the page carries.
const (
	fixtureVersion = "0.4.0-fixture"
	fixtureCommit  = "cafebabe"
)

// fixtureChief builds a Chief over a temp journal with one running run and a
// deterministic Model map, and never touches the host: the phase-event read is
// injected and no run is started, stopped, resumed, or retried.
// fixtureChief is the journal-backed chief the live proofs read, with the
// fixture's Model map. Extra options seat seams a proof needs — the palette
// proofs seat the parser seams at a fixture plugin root.
func fixtureChief(t *testing.T, opts ...chief.Option) (*journal.Engine, *chief.Chief) {
	t.Helper()
	eng, err := journal.OpenPath(context.Background(),
		filepath.Join(t.TempDir(), "run.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	m := runmachine.New(eng, "CDT-672")
	token, err := m.Claim(context.Background(), "ui-fixture", "CDT-672", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), "ui-fixture", token, "sonnet"); err != nil {
		t.Fatal(err)
	}

	c := chief.NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		append([]chief.Option{
			chief.WithModelMap(fixtureModels{}),
			chief.WithVersion(fixtureVersion, fixtureCommit),
			chief.WithPhaseEvents(func(context.Context, string) ([]spool.Record, error) {
				return nil, nil
			}),
		}, opts...)...)
	return eng, c
}

// fixtureModels is the Model map the UI reads through the preflight verb.
type fixtureModels struct{}

func (fixtureModels) Resolve(_ context.Context, agentName string) (string, string, error) {
	if agentName == "" {
		return "", "tier-default", nil
	}
	return "sonnet", "map", nil
}

// probe sends one request and returns the response; the caller closes it.
// A GET carries no body; a POST carries the empty object every verb accepts.
func probe(srv *httptest.Server, method, path string) (*http.Response, error) {
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader("{}")
	}
	req, err := http.NewRequest(method, srv.URL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return http.DefaultClient.Do(req)
}

func probeStatus(t *testing.T, srv *httptest.Server, method, path string) (int, string) {
	t.Helper()
	res, err := probe(srv, method, path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(raw)
}

// CDT-676 (SPEC-045): the output-tail poll keeps the ~2 s bound T4 shipped.
// The pin is a range, not an exact value: the const carries the bound and the
// detail pane's setInterval consumes the const, so a silent drift of the
// number and a timer that bypasses it both fail.
func TestTheOutputTailPollStaysBoundedAroundTwoSeconds(t *testing.T) {
	js := webAsset(t, "app.js")
	m := regexp.MustCompile(`(?m)^const OUTPUT_POLL_MS = (\d+);$`).FindStringSubmatch(js)
	if m == nil {
		t.Fatal("app.js ships no OUTPUT_POLL_MS const: the output-tail poll bound is unpinned")
	}
	ms, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("OUTPUT_POLL_MS is not a count of milliseconds: %q", m[1])
	}
	if ms < 1500 || ms > 2500 {
		t.Errorf("OUTPUT_POLL_MS = %d ms: the shipped ~2 s bound has drifted (allowed 1500..2500)", ms)
	}
	// The timer consumes the const: a dead const beside a raw millisecond
	// literal leaves the bound unpinned.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)setInterval\(async \(\) => \{.*\}, OUTPUT_POLL_MS\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`clearInterval\(outputTimer\)`))
}

func getStatus(t *testing.T, srv *httptest.Server, path string) (int, string) {
	t.Helper()
	res, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out bytes.Buffer
	if _, err := out.ReadFrom(res.Body); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, out.String()
}

// --- CDT-698-C3: the Summary view (artboard 09, Calm) ---------------
// The landing view's proofs. The layout is Calm.dc.html's; the type and
// colors are the epic's shipped tokens. Every count the headline speaks comes
// from the same rows and the same guards the inbox reads, so these proofs lift
// the shipped tables and apply them to a fixture the journal replays.

// summaryRefTS is the instant the Summary fixture is read at. Every fixture
// row is placed against it: the "today" rows sit inside the hour before it and
// the excluded row is a full day earlier, so the day fold is the same in every
// time zone the lane runs in.
const summaryRefTS = "2026-11-29T12:00:00Z"

// summaryFixtureJSON is the /v1/runs answer the Summary report ships with: the
// one live run, the two runs that wait on the operator, the run the operator
// stopped, the runs that finished today, and one that finished yesterday.
// TestTheSummaryFixtureIsTheServedRunShape replays every row through the
// journal, so the fixture is the served shape and not an invented one.
const summaryFixtureJSON = `{
  "runs": [
    {"run_id": "cdt-672-web-ui-v2", "state": "running", "ticket": "CDT-672",
     "owner": "chiefd", "model": "sonnet", "stint": 3, "last_heartbeat_ts": "2026-11-29T11:57:00Z",
     "slot": "held", "phase": "review", "runner_type": "container",
     "premise": "/orchestrate CDT-672 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-671-progress-row", "state": "halted:workflow_halt", "ticket": "CDT-671",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T11:40:00Z",
     "halt": {"run_id": "cdt-671-progress-row", "seq": 18, "reason": "workflow_halt",
              "detail": "the workflow asks for a ruling on the bump",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T11:40:00Z", "notified": true},
     "slot": "released", "phase": "review", "runner_type": "container",
     "premise": "/orchestrate CDT-671 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-674-readable-output", "state": "failed", "ticket": "CDT-674",
     "owner": "chiefd", "model": "sonnet", "stint": 2, "last_heartbeat_ts": "2026-11-29T11:20:00Z",
     "slot": "released", "phase": "verify", "runner_type": "container",
     "premise": "/orchestrate CDT-674 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-690-web-ui-v2", "state": "halted:operator_halt", "ticket": "CDT-690",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T11:05:00Z",
     "halt": {"run_id": "cdt-690-web-ui-v2", "seq": 11, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418901)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T11:05:00Z", "notified": true},
     "slot": "released", "phase": "implement", "runner_type": "container",
     "premise": "/orchestrate CDT-690 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-688-docs-sync", "state": "completed", "ticket": "CDT-688",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T11:30:00Z",
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-688 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-687-lane-fix", "state": "completed", "ticket": "CDT-687",
     "owner": "chiefd", "model": "sonnet", "stint": 2, "last_heartbeat_ts": "2026-11-29T10:15:00Z",
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-687 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true},
    {"run_id": "cdt-685-macos-lane", "state": "completed", "ticket": "CDT-685",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-28T11:15:00Z",
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-685 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true}
  ]
}`

// summaryFixtureRows decodes the fixture strictly: every key it carries is a
// field chief encodes.
func summaryFixtureRows(t *testing.T) []chief.RunDetail {
	t.Helper()
	var doc struct {
		Runs []chief.RunDetail `json:"runs"`
	}
	dec := json.NewDecoder(strings.NewReader(summaryFixtureJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("the CDT-698-C3 fixture is not the served /v1/runs shape: %v", err)
	}
	return doc.Runs
}

// seedSummaryChief replays the fixture through the journal. The row's state
// names the run-machine verb that writes it, so the served rows carry the
// journal's own states, halt reasons, and halt budgets.
func seedSummaryChief(t *testing.T, rows []chief.RunDetail) *chief.Chief {
	t.Helper()
	ctx := context.Background()
	eng, err := journal.OpenPath(ctx, filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	for _, row := range rows {
		m := runmachine.New(eng, row.RunID)
		token, err := m.Claim(ctx, "ui-fixture", ticketOfRunID(row.RunID), "", "sonnet")
		if err != nil {
			t.Fatalf("claim %s: %v", row.RunID, err)
		}
		if err := m.Start(ctx, "ui-fixture", token, "sonnet"); err != nil {
			t.Fatalf("start %s: %v", row.RunID, err)
		}
		switch {
		case row.State == "completed":
			if err := m.Complete(ctx, "ui-fixture", token, nil, nil); err != nil {
				t.Fatalf("complete %s: %v", row.RunID, err)
			}
		case row.State == "failed":
			if err := m.Fail(ctx, "ui-fixture", token, "the suite failed"); err != nil {
				t.Fatalf("fail %s: %v", row.RunID, err)
			}
		case strings.HasPrefix(row.State, "halted:"):
			reason := strings.TrimPrefix(row.State, "halted:")
			if err := m.Halt(ctx, "ui-fixture", token, reason,
				"the fixture's own detail line"); err != nil {
				t.Fatalf("halt %s (%s): %v", row.RunID, reason, err)
			}
		case row.State == "running":
		default:
			t.Fatalf("the fixture state %q has no run-machine verb", row.State)
		}
	}

	return chief.NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		chief.WithModelMap(fixtureModels{}),
		chief.WithVersion(fixtureVersion, fixtureCommit),
		chief.WithPhaseEvents(func(context.Context, string) ([]spool.Record, error) {
			return nil, nil
		}))
}

// jsGateActions lifts the shipped action gate: each verb, the states it is
// valid from, whether it needs the host's resume route, and whether the
// parked halt excepts it.
type jsGateAction struct {
	verb            string
	from            []string
	parkedHaltToo   bool
	needsResumeRout bool
	exceptParked    bool
}

func jsGateActions(t *testing.T, js string) []jsGateAction {
	t.Helper()
	block := regexp.MustCompile(`(?s)const ACTIONS = \[(.*?)\n\];`).FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no ACTIONS gate table")
	}
	var out []jsGateAction
	for _, line := range regexp.MustCompile(`(?m)^\s*\{.*\},?\s*$`).FindAllString(block[1], -1) {
		verb := regexp.MustCompile(`verb: "([^"]+)"`).FindStringSubmatch(line)
		if verb == nil {
			continue
		}
		var from []string
		if f := regexp.MustCompile(`from: \[([^\]]*)\]`).FindStringSubmatch(line); f != nil {
			for _, s := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(f[1], -1) {
				from = append(from, s[1])
			}
		}
		out = append(out, jsGateAction{
			verb:            verb[1],
			from:            from,
			parkedHaltToo:   strings.Contains(line, "parkedHaltToo: true"),
			needsResumeRout: strings.Contains(line, "needsResumeRoute: true"),
			exceptParked:    strings.Contains(line, "exceptParkedHalt: true"),
		})
	}
	if len(out) == 0 {
		t.Fatal("the ACTIONS gate table carries no verb")
	}
	return out
}

// jsChoiceLabels lifts the decision cards' verb-to-label table, so a proof
// reads the label the page prints instead of copying it.
func jsChoiceLabels(t *testing.T, js string) map[string]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const CHOICES = \[(.*?)\n\];`).FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no CHOICES table")
	}
	out := map[string]string{}
	for _, kv := range regexp.MustCompile(`verb: "(\w+)", label: "([^"]+)"`).
		FindAllStringSubmatch(block[1], -1) {
		out[kv[1]] = kv[2]
	}
	if len(out) == 0 {
		t.Fatal("the CHOICES table carries no verb and label pair")
	}
	return out
}

// summaryRules are the Summary view's shipped tables, lifted from app.js.
type summaryRules struct {
	working []string
	lines   map[string]string
	counts  []string
	inbox   inboxRules
}

func summaryRulesFor(t *testing.T, js string) summaryRules {
	t.Helper()
	return summaryRules{
		working: jsStringArray(t, js, `(?s)const WORKING_STATES = \[(.*?)\];`),
		lines:   jsStringMap(t, js, `(?s)const HEADLINE_LINES = \{(.*?)\};`),
		counts:  jsStringArray(t, js, `(?s)const COUNT_WORDS = \[(.*?)\];`),
		inbox:   inboxRulesFor(t, js),
	}
}

// dayKey is the page's day fold: the calendar day one instant falls on, read
// in the page's own zone.
func dayKey(t time.Time) string {
	return fmt.Sprintf("%d-%d-%d", t.Year(), int(t.Month()), t.Day())
}

func jsStateKey(state string) string {
	if state == "" {
		return "new"
	}
	if strings.HasPrefix(state, "halted:") {
		return "halted"
	}
	return state
}

// summaryReading is the fixture read through the shipped Summary tables. The
// stalled fold reads GET /v1/checks and is the one rule this fixture cannot
// reach: it carries no running row with a checks reading.
type summaryReading struct {
	working []chief.RunDetail
	needs   []chief.RunDetail
	earlier []chief.RunDetail
}

func readSummary(t *testing.T, rules summaryRules, rows []chief.RunDetail, now time.Time) summaryReading {
	t.Helper()
	var out summaryReading
	for _, b := range readInbox(rules.inbox, rows) {
		for _, s := range rules.working {
			if s == b.key {
				out.working = append(out.working, b.row)
				break
			}
		}
		if b.needsYou {
			out.needs = append(out.needs, b.row)
		}
	}
	today := dayKey(now)
	for _, r := range rows {
		if !isTerminalReading(r.State) {
			continue
		}
		if r.LastHeartbeatTS == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339, r.LastHeartbeatTS)
		if err != nil {
			t.Fatalf("the fixture row %s carries the time %q: %v", r.RunID, r.LastHeartbeatTS, err)
		}
		if dayKey(ts) == today {
			out.earlier = append(out.earlier, r)
		}
	}
	return out
}

// isTerminalReading is the shipped TERMINAL_STATES set: the two states the
// journal calls finished.
func isTerminalReading(state string) bool {
	k := jsStateKey(state)
	return k == "completed" || k == "failed"
}

// headlineFrom composes the page's sentence from the shipped tables, exactly
// as app.js composes it, so the proof reads the page's own words.
func headlineFrom(rules summaryRules, working, needs int) string {
	word := func(n int) string {
		if n < len(rules.counts) {
			return rules.counts[n]
		}
		return strconv.Itoa(n)
	}
	w := rules.lines["workingNone"]
	switch {
	case working == 1:
		w = rules.lines["workingOne"]
	case working > 1:
		w = word(working) + " " + rules.lines["workingMany"]
	}
	n := rules.lines["needsNone"]
	switch {
	case needs == 1:
		n = rules.lines["needsOne"]
	case needs > 1:
		n = word(needs) + " " + rules.lines["needsMany"]
	}
	return w + " " + n
}

func runIDsOf(rows []chief.RunDetail) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.RunID)
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func indexOfString(list []string, want string) int {
	for i, s := range list {
		if s == want {
			return i
		}
	}
	return -1
}

// AC1: the headline states the live situation in one sentence, built from the
// page's own tables over the fixture's rows: one run working, two needing a
// word. The counts are the inbox's own guards, not a second rule.
func TestTheSummaryHeadlineStatesTheLiveSituation(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := summaryRulesFor(t, js)
	rows := summaryFixtureRows(t)
	ref, err := time.Parse(time.RFC3339, summaryRefTS)
	if err != nil {
		t.Fatal(err)
	}
	reading := readSummary(t, rules, rows, ref)

	if len(reading.working) != 1 {
		t.Errorf("the fixture reads %d working runs (%v), want the one live run",
			len(reading.working), runIDsOf(reading.working))
	}
	if len(reading.needs) != 2 {
		t.Errorf("the fixture reads %d runs needing you (%v), want the two that wait",
			len(reading.needs), runIDsOf(reading.needs))
	}
	got := headlineFrom(rules, len(reading.working), len(reading.needs))
	want := "One run is working. Two need a word from you."
	if got != want {
		t.Errorf("the headline reads %q, want %q", got, want)
	}
	// The sentence covers the calm and the busy pages too.
	if calm := headlineFrom(rules, 0, 0); calm !=
		"No run is working. Nothing needs a word from you." {
		t.Errorf("the empty page reads %q", calm)
	}
	if busy := headlineFrom(rules, 3, 1); busy !=
		"Three runs are working. One run needs a word from you." {
		t.Errorf("the busy page reads %q", busy)
	}
	if many := headlineFrom(rules, 12, 11); many !=
		"Twelve runs are working. Eleven need a word from you." {
		t.Errorf("a counted page reads %q", many)
	}
	if past := headlineFrom(rules, 13, 14); past !=
		"13 runs are working. 14 need a word from you." {
		t.Errorf("a count past the word list reads %q", past)
	}

	// The sentence is mounted, live, and refreshed on the board's cadence.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<h2 id="summary-headline"[^>]*aria-live="polite"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("summary-headline"\)\.textContent = summaryHeadline\(`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function refreshBoard\(\) \{.*renderSummary\(runs\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderSummary\(rows\) \{.*summaryNeedsRows\(rows\).*summaryWorkingRows\(rows\)`))
}

// AC2 + AC3: the Needs-you cards each carry one primary action and Details.
// The card set is the inbox's own waitsOnOperator guard, so the run the
// operator stopped is absent, and each primary verb is the gate table's first
// allowed verb for that run.
func TestTheSummaryNeedsCardsCarryOneActionAndDetails(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := summaryRulesFor(t, js)
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	reading := readSummary(t, rules, summaryFixtureRows(t), ref)

	// One guard for the inbox, the badge, the pane, and the Summary card set.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryNeedsRows\(rows\) \{.*rows\.filter\(waitsOnOperator\)`))

	got := runIDsOf(reading.needs)
	want := []string{"cdt-671-progress-row", "cdt-674-readable-output"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the Summary needs set is %v, want %v", got, want)
	}
	for _, r := range reading.needs {
		if r.Halt != nil && r.Halt.Reason == rules.inbox.operatorReason {
			t.Errorf("AC3: the card set lists the run you stopped (%s)", r.RunID)
		}
	}

	// Each card's primary verb is the gate table's first allowed verb, and
	// its label is the decision card's own.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryPrimary\(r\) \{.*allowedActionsFor\(r\)\[0\].*CHOICES\.find`))
	gate := jsGateActions(t, js)
	labels := jsChoiceLabels(t, js)
	primaries := map[string]string{}
	for _, r := range reading.needs {
		primaries[r.RunID] = primaryLabelFor(gate, labels, r)
	}
	if primaries["cdt-671-progress-row"] != "Stop" {
		t.Errorf("the parked run's primary action is %q, want the gate's Stop — "+
			"the resume gate always refuses a parked run (the workflow_halt budget stays 0)",
			primaries["cdt-671-progress-row"])
	}
	if primaries["cdt-674-readable-output"] != "Retry" {
		t.Errorf("the failed run's primary action is %q, want the gate's Retry",
			primaries["cdt-674-readable-output"])
	}

	// The card: its kind, its subject, one verb button, and Details.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryNeedCard\(r\) \{.*summaryPrimary\(r\).*summaryDetails\(r`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryDetails\(r, className\) \{.*el\("button", className, "Details"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryNeedCard\(r\) \{.*inboxKind\(r\).*inboxTitle\(r\)`))

	// The verb posts through the shared action call site; Details opens the
	// run detail. No second call site is invented for the Summary.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("summary-needs"\)\.addEventListener\("click".*postChoiceAction`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("summary-needs"\)\.addEventListener\("click".*openDetail`))

	// The mount points.
	for _, id := range []string{"summary-headline", "summary-needs",
		"summary-working", "summary-earlier", "summary-run-ticket"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s in the Summary view", id)
		}
	}
	if !strings.Contains(page, `aria-label="Needs you"`) {
		t.Error("the Summary's needs panel carries no Needs you label")
	}
}

// primaryLabelFor applies the lifted gate table to one fixture row the way
// allowedActionsFor does: the first verb whose from list names the run's key,
// with the parked halt's exceptions and the resume route honored. The
// fixture carries no checks row, so the stalled fold leaves every key as the
// journal's.
func primaryLabelFor(gate []jsGateAction, labels map[string]string, r chief.RunDetail) string {
	key := jsStateKey(r.State)
	if r.Halt != nil && r.Halt.Reason == "operator_halt" {
		key = "stopped"
	}
	parked := key == "halted" && r.Halt != nil && r.Halt.Reason == "workflow_halt"
	for _, a := range gate {
		if !containsString(a.from, key) && !(a.parkedHaltToo && parked) {
			continue
		}
		if a.exceptParked && parked {
			continue
		}
		if a.needsResumeRout && !r.ResumeSupported {
			continue
		}
		return labels[a.verb]
	}
	return ""
}

// AC2: the Working now panel names the live run, the phase it reached, and
// the age of its last output — the checks reading, never a client-side guess.
// A queued run and a finished run are not "working".
func TestTheSummaryWorkingCardNamesThePhaseAndLastOutput(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := summaryRulesFor(t, js)
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	reading := readSummary(t, rules, summaryFixtureRows(t), ref)

	if got := runIDsOf(reading.working); strings.Join(got, ",") != "cdt-672-web-ui-v2" {
		t.Errorf("the Working now set is %v, want the one live run", got)
	}
	for _, banned := range []string{"new", "completed", "failed", "halted", "stopped", "stalled"} {
		if containsString(rules.working, banned) {
			t.Errorf("WORKING_STATES counts a %q run as working", banned)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryWorkingRows\(rows\) \{.*WORKING_STATES\.includes\(runStateKey\(r\)\)`))

	// Phase and the last output age, from the run row and the checks row.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"(?s)function summaryWorkingCard\\(r\\) \\{.*if \\(r\\.phase\\) bits\\.push\\(\x60The session is in \\$\\{r\\.phase\\}\\.\x60"))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryWorkingCard\(r\) \{.*progressTS\.get\(r\.run_id\).*fmtAge`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"(?s)function summaryWorkingCard\\(r\\) \\{.*Last output \\$\\{out\\}\\.\\`"))
	// The absence is named in words, and the subject is the ticket line.
	if !strings.Contains(js, `"The session carries no output time."`) {
		t.Error("the Working now card guesses for a session with no output time")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryWorkingCard\(r\) \{.*inboxTitle\(r\)`))
	for _, banned := range []string{`"phase?"`, `"host?"`, `"model?"`, `"last output?"`} {
		if strings.Contains(js, banned) {
			t.Errorf("the Summary renders the placeholder text %s", banned)
		}
	}
}

// AC2: Earlier today lists the runs that finished today. A run that finished
// on an earlier day is absent, a run that is not finished is absent, and the
// empty day says so in words.
func TestTheSummaryEarlierTodayListsTheRunsThatFinishedToday(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := summaryRulesFor(t, js)
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	reading := readSummary(t, rules, summaryFixtureRows(t), ref)

	got := strings.Join(runIDsOf(reading.earlier), ",")
	want := "cdt-674-readable-output,cdt-688-docs-sync,cdt-687-lane-fix"
	if got != want {
		t.Errorf("the Earlier today set is %s, want %s", got, want)
	}
	for _, r := range reading.earlier {
		if !isTerminalReading(r.State) {
			t.Errorf("the Earlier today set lists the unfinished run %s", r.RunID)
		}
	}

	// The rule: the shipped terminal set, folded on the page's own day.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryEarlier\(rows, now\) \{.*TERMINAL_STATES\.includes\(stateKey\(r\.state\)\).*dayStamp\(r\.last_heartbeat_ts\) === today`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function dayStamp\(value\) \{.*getFullYear\(\).*getMonth\(\).*getDate\(\)`))
	if !strings.Contains(js, `"Nothing has finished today."`) {
		t.Error("the Summary names no empty Earlier today set")
	}
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<section class="summary-earlier" aria-label="Earlier today"`))
	// A chip opens the run it names.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("summary-earlier"\)\.addEventListener\("click".*openDetail`))
}

// AC4: the Summary's "Run a ticket" button opens the route form, riding the
// nav's own path to it. The Console's route flow is unchanged: the form posts
// POST /v1/route.
func TestTheSummaryRunTicketButtonOpensTheRouteForm(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	if !strings.Contains(page,
		`<button id="summary-run-ticket" type="button" class="primary">Run a ticket</button>`) {
		t.Error(`index.html ships no "Run a ticket" button in the Summary view`)
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("summary-run-ticket"\)\.addEventListener\("click", \(\) => gotoView\("route"\)\);`))

	// One path to a view for the nav and the button alike, so the route form
	// opens the way it always has, with an open run detail closed first.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function gotoView\(view\) \{.*closeDetail\(\).*showView\(view\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\(id\)\.addEventListener\("click", \(\) => gotoView\(view\)\);`))

	// The form itself, and the verb it posts, are the C1 surface: unchanged.
	mustMatch(t, "index.html", page, regexp.MustCompile(`<section id="route-view"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`postJSON\("/v1/route", body\)`))
}

// The Summary view is built, not a placeholder: the section the nav's
// aria-controls names carries the artboard's panels, the stylesheet ships its
// rules for both themes, and Calm's serif and beige stay in the mockup.
func TestTheSummaryViewIsBuiltNotPlaceholder(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	summary := regexp.MustCompile(`(?s)<section id="view-summary".*?\n  </section>`).
		FindStringSubmatch(page)
	if summary == nil {
		t.Fatal("index.html ships no Summary view section")
	}
	if strings.Contains(summary[0], "Not built yet") {
		t.Error("the Summary view is still the C1 placeholder panel")
	}
	for _, panel := range []string{"Needs you", "Working now", "Earlier today"} {
		if !strings.Contains(summary[0], panel) {
			t.Errorf("the Summary view ships no %q panel", panel)
		}
	}
	// Every view is built now: Chat (C7) was the last placeholder, and the
	// page ships none.
	if n := strings.Count(page, `class="placeholder-view"`); n != 0 {
		t.Errorf("the page ships %d placeholder views, want none", n)
	}

	// The layout is the artboard's: the headline row with its verb, the needs
	// column beside the working panel, and the finished chips below.
	for _, sel := range []string{".summary-view", ".summary-head", "#summary-headline",
		".summary-grid", ".summary-needs", ".summary-working", ".summary-card",
		".summary-card-kind", ".summary-card-actions", ".summary-earlier", ".summary-chip"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E \{`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the Summary view", sel)
		}
	}
	if !strings.Contains(cssBlock(t, css, ".summary-card-kind"), "var(--st") {
		t.Error(".summary-card-kind takes no --st token: the card label cannot carry the state color")
	}
	if !strings.Contains(cssBlock(t, css, ".summary-grid"), "grid-template-columns") {
		t.Error(".summary-grid ships no column rule: the panels do not sit side by side")
	}
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".summary-grid") {
		t.Error("the narrow page leaves the Summary panels in two columns: 375 px overflows")
	}

	// The Calm artboard's palette is the Summary view's own (CDT-715-C2):
	// the scope carries its beige, ink, and teal, and the Fraunces face
	// CDT-715-C1 bundles rides the view's --serif token. r8: the block carries
	// the artboard's surfaces and secondary inks too — its muted grey IS the
	// view's --muted (Calm.html:25), so the ban on it is lifted and the value
	// is pinned here; TestEachViewStaysReadableOnItsOwnPalette keeps it at
	// WCAG AA on the view's own panel.
	calmScope := cssBlock(t, css, `body[data-view="summary"]`)
	for _, want := range []string{`--serif: "Fraunces"`, "--bg: #F7F5F0",
		"--accent: #2B5F75", "--text: #23211D", "--panel: #FFFFFF",
		"--muted: #6A6458", "--sub: #425157"} {
		if !strings.Contains(calmScope, want) {
			t.Errorf("the Summary scope lacks %q: the Calm artboard did not land", want)
		}
	}
	// The headline is the page's own type at the artboard's size, and the dark
	// theme needs no extra rule: every Summary rule reads the tokens.
	// The headline is the page's own type at the artboard's size (CDT-715-C6
	// r4: the Calm artboard's Fraunces 44px rides the view's --serif token),
	// and the dark theme needs no extra rule: every Summary rule reads the
	// tokens.
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`(?s)#summary-headline \{[^}]*font-family: var\(--serif\)[^}]*font-size: 44px[^}]*\}`))
	for _, sel := range []string{".summary-needs", ".summary-card", ".summary-chip"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "var(--panel") && !strings.Contains(block, "var(--accent-soft") {
			t.Errorf("%s names no panel token: the Summary panel is unreadable in the dark theme", sel)
		}
	}
}

// AC4 of the fixture contract: every row the Summary reads is a row the API
// serves. The seven rows replay through the journal, and the served rows carry
// the fixture's states, halt reasons, and halt budgets.
func TestTheSummaryFixtureIsTheServedRunShape(t *testing.T) {
	rows := summaryFixtureRows(t)
	if len(rows) != 7 {
		t.Fatalf("the fixture carries %d runs, want the report's 7", len(rows))
	}
	c := seedSummaryChief(t, rows)
	served := servedRuns(t, c)
	if len(served) != len(rows) {
		t.Fatalf("the journal serves %d runs, want the fixture's %d", len(served), len(rows))
	}
	fixture := map[string]chief.RunDetail{}
	for _, r := range rows {
		fixture[r.RunID] = r
	}
	for _, s := range served {
		want, ok := fixture[s.RunID]
		if !ok {
			t.Fatalf("the served run %s is not in the fixture", s.RunID)
		}
		if s.State != want.State {
			t.Errorf("served %s state = %q, the fixture reads %q", s.RunID, s.State, want.State)
		}
		if s.Halt == nil {
			if want.Halt != nil {
				t.Errorf("served %s carries no halt report, the fixture carries one", s.RunID)
			}
			continue
		}
		if want.Halt == nil {
			t.Errorf("served %s carries halt %+v, the fixture carries none", s.RunID, *s.Halt)
			continue
		}
		if s.Halt.Reason != want.Halt.Reason || s.Halt.Budget != want.Halt.Budget ||
			s.Halt.Remaining != want.Halt.Remaining {
			t.Errorf("served %s halt = %s budget %d/%d, the fixture reads %s budget %d/%d",
				s.RunID, s.Halt.Reason, s.Halt.Remaining, s.Halt.Budget,
				want.Halt.Reason, want.Halt.Remaining, want.Halt.Budget)
		}
	}

	// Every key the served row carries is a key the fixture row carries.
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	_, raw := getStatus(t, srv, "/v1/runs")
	var doc struct {
		Runs []json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	for _, row := range doc.Runs {
		for _, k := range jsonKeysOf(t, string(row)) {
			if !strings.Contains(summaryFixtureJSON, `"`+k+`":`) {
				t.Errorf("the served row key %q is absent from the fixture: the fixture is not the served shape", k)
			}
		}
	}
}

// --- CDT-698-C4: the Runs board with its detail drawer (artboard 01) ---
// The board lists every run the journal serves — the finished, failed, and
// stopped ones included — in Main.dc.html's columns, and the picked run is
// answered in the side drawer beside the table. The layout is the artboard's;
// the type, the colors, and the plain-language state readings are the epic's
// shipped ones. The proofs are the shipped bytes plus the C3 fixture read
// through the page's own tables.

// boardRules are the board view's shipped tables, lifted from app.js.
type boardRules struct {
	words    map[string]string
	fallback string
	none     string
	inbox    inboxRules
	gate     []jsGateAction
	labels   map[string]string
}

func boardRulesFor(t *testing.T, js string) boardRules {
	t.Helper()
	return boardRules{
		words:    jsStringMap(t, js, `(?s)const STATE_WORDS = \{(.*?)\};`),
		fallback: jsStringConst(t, js, `const BOARD_STATE_FALLBACK = "([^"]+)"`),
		none:     jsStringConst(t, js, `const BOARD_DRAWER_NONE = "([^"]+)"`),
		inbox:    inboxRulesFor(t, js),
		gate:     jsGateActions(t, js),
		labels:   jsChoiceLabels(t, js),
	}
}

// readBoard applies the shipped boardRows order to the fixture: the one
// urgency rank the inbox reads, with no state filtered out.
func readBoard(rules boardRules, rows []chief.RunDetail) []inboxReading {
	out := readInbox(rules.inbox, rows)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rank != out[j].rank {
			return out[i].rank < out[j].rank
		}
		return out[i].row.RunID < out[j].row.RunID
	})
	return out
}

// boardStateReading is app.js's boardStateText, read through the shipped
// tables: the halt's plain-language reading for a halt, HALT_READINGS' stall
// line for a stall, the spelled word for every other state, and the shipped
// fallback for a state the tables do not name.
func boardStateReading(rules boardRules, b inboxReading) string {
	switch b.key {
	case "halted", "stopped":
		if b.row.Halt != nil {
			if r, ok := rules.inbox.readings[b.row.Halt.Reason]; ok {
				return r
			}
		}
		return "Halted"
	case "stalled":
		return rules.inbox.readings["stalled"]
	}
	if w, ok := rules.words[b.key]; ok {
		return w
	}
	return rules.fallback
}

// boardDrawerVerbs is app.js's boardDrawerActions: the run page's own gate
// table (allowedActionsFor) read through the lifted ACTIONS rows, wearing the
// decision cards' labels.
func boardDrawerVerbs(rules boardRules, b inboxReading) []string {
	state := jsStateKey(b.row.State)
	var out []string
	for _, a := range rules.gate {
		// The parked-halt branch (SPEC-044 CDT-731 AC7): stop rides a run in
		// halted:workflow_halt beside its own from-list, and only that halt;
		// the actions the parked halt excepts (resume — the workflow_halt
		// budget stays 0, so the Chief's resume gate always refuses it) stay
		// hidden there.
		parked := state == "halted" && b.row.Halt != nil &&
			b.row.Halt.Reason == "workflow_halt"
		if !containsString(a.from, state) && !(a.parkedHaltToo && parked) {
			continue
		}
		if a.exceptParked && parked {
			continue
		}
		if a.needsResumeRout && !b.row.ResumeSupported {
			continue
		}
		label, ok := rules.labels[a.verb]
		if !ok {
			label = a.verb
		}
		out = append(out, label)
	}
	return out
}

// AC1: the board lists every run — the completed, failed, and stopped rows
// included — each with its plain-language state, its host, its ticket, and
// its age, in the artboard's five columns.
func TestTheBoardListsEveryRunByStateHostTicketAndAge(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := boardRulesFor(t, js)
	rows := summaryFixtureRows(t)

	// The row set is the whole journal: one urgency sort, no state filter,
	// and not the inbox's row set (which drops the finished runs).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardRows\(rows\) \{.*rows\.slice\(\)\.sort.*stateRank\(runStateKey\(a\)\) - stateRank\(runStateKey\(b\)\)`))
	body := regexp.MustCompile(`(?s)function boardRows\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no boardRows rule")
	}
	for _, banned := range []string{".filter(", "inboxRows("} {
		if strings.Contains(body[1], banned) {
			t.Errorf("boardRows drops runs through %s: the board lists every run", banned)
		}
	}

	board := readBoard(rules, rows)
	if len(board) != len(rows) {
		t.Fatalf("the board reads %d rows, want the fixture's %d", len(board), len(rows))
	}
	keys := map[string]int{}
	for _, b := range board {
		keys[b.key]++
	}
	for _, want := range []struct {
		key  string
		want int
	}{
		{"completed", 3}, {"failed", 1}, {"stopped", 1}, {"halted", 1}, {"running", 1},
	} {
		if keys[want.key] != want.want {
			t.Errorf("the board lists %d %s rows, want %d", keys[want.key], want.key, want.want)
		}
	}
	// The urgency rank is the inbox's own: a halt leads, a finished run falls.
	if board[0].key != "halted" {
		t.Errorf("the board leads with a %s row, want the run that needs a decision", board[0].key)
	}
	if board[len(board)-1].key != "completed" {
		t.Errorf("the board ends with a %s row, want a finished run", board[len(board)-1].key)
	}

	// The state text is plain language for every row: a spelled word, the
	// halt's reading, never a journal code and never a "?".
	for _, b := range board {
		text := boardStateReading(rules, b)
		if text == "" {
			t.Errorf("the %s row %s has no state reading", b.key, b.row.RunID)
		}
		if strings.Contains(text, "?") {
			t.Errorf("the %s row reads the placeholder %q", b.key, text)
		}
		if strings.Contains(text, "_") {
			t.Errorf("the %s row prints the journal code %q", b.key, text)
		}
	}
	for _, want := range []struct{ key, text string }{
		{"completed", "Completed"}, {"failed", "Failed"},
		{"stopped", "Stopped · by you"}, {"running", "Running"},
		{"halted", "Halted · the workflow asks for a decision"},
	} {
		found := ""
		for _, b := range board {
			if b.key == want.key {
				found = boardStateReading(rules, b)
				break
			}
		}
		if found != want.text {
			t.Errorf("the board reads a %s row %q, want %q", want.key, found, want.text)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardStateText\(r\) \{.*runStateKey\(r\).*HALT_READINGS\.stalled.*STATE_WORDS\[k\] \|\| BOARD_STATE_FALLBACK`))
	for _, banned := range []string{`r.host || "?"`, `r.workflow || "?"`, `r.state`} {
		row := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
		if row == nil {
			t.Fatal("app.js ships no boardRow renderer")
		}
		if strings.Contains(row[1], banned) {
			t.Errorf("the board row renders from the machine text %s", banned)
		}
	}

	// Every row carries the artboard's facts: the ticket line, the host, the
	// workflow, and the age — the age plain, the absence named in words.
	row := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)[1]
	for _, want := range []string{
		"inboxTitle(r)", "r.host", "r.workflow",
		`fmtAge(r.last_heartbeat_ts) || "no time"`,
	} {
		if !strings.Contains(row, want) {
			t.Errorf("the board row draws no %s", want)
		}
	}
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<div class="board-columns"[^>]*>.*<span>Run</span>.*<span>State</span>`+
			`.*<span>Host</span>.*<span>Workflow</span>.*<span>Age</span>`))

	// The mount points and the refresh: the rows land in the board view and
	// follow the board's cadence, and an empty journal says so in words.
	for _, id := range []string{"board-rows", "board-none", "board-count", "board-run-ticket"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s in the board view", id)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderBoard\(rows\) \{.*boardRows\(rows\).*boardRow\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function refreshBoard\(\) \{.*renderBoard\(runs\);`))
	if !strings.Contains(js, `"Nothing has run yet. Route work to start one."`) {
		t.Error("the board names no empty journal in words")
	}
}

// CDT-753-C6 H2: the Console's right pane answers the board's urgency head, so
// the highlighted row and the pane name one run. The default is the one order
// the view already prints (STATE_ORDER through boardRows, the run id as the
// tie-break); a run whose journal state is terminal sits at the tail of that
// order, so a pane that preferred the newest finished heartbeat highlighted a
// row below the run that needs you. The conformance run measured it:
// Console run-row[5]:backgroundColor carried the selection highlight on the
// shipped run while the artboard highlights the run the pane answers.
func TestTheConsolePaneDefaultsToTheBoardsUrgencyHead(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := boardRulesFor(t, js)
	rows := summaryFixtureRows(t)

	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function consolePickRun\(rows\) \{.*boardRows\(rows\).*ordered\[0\]\.run_id`))
	body := regexp.MustCompile(`(?s)function consolePickRun\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no consolePickRun rule")
	}
	// The pane has one order. A state filter or a heartbeat sort here re-opens
	// the divergence between the highlight and the pane.
	for _, banned := range []string{".filter(", "TERMINAL_STATES", "last_heartbeat_ts", "sort("} {
		if strings.Contains(body[1], banned) {
			t.Errorf("consolePickRun picks through %s: the pane answers the board's head, which is the whole order", banned)
		}
	}

	pick := readBoard(rules, rows)[0].row.RunID
	// The fixture carries a terminal run whose heartbeat is the newest in the
	// journal, so the head is not that run: the assertion bites on the rule H2
	// replaces, not on an empty set.
	head := readBoard(rules, rows)[0]
	if key := head.key; key == "completed" || key == "failed" {
		t.Fatalf("the fixture's urgency head is %q: the case needs a run that waits on the operator", key)
	}
	newest := ""
	var newestRun string
	for _, r := range rows {
		if jsStateKey(r.State) == "completed" && r.LastHeartbeatTS > newest {
			newest, newestRun = r.LastHeartbeatTS, r.RunID
		}
	}
	if newestRun == "" {
		t.Fatal("the fixture carries no completed run: the case needs a finished run to prefer")
	}
	if newestRun == pick {
		t.Fatalf("the fixture's newest completed run %q is also the urgency head: "+
			"the case cannot tell the two defaults apart", newestRun)
	}
	if pick == "" {
		t.Fatal("the board's urgency head is empty: the fixture answers no run")
	}
	if pick != "cdt-671-progress-row" {
		t.Errorf("the Console pane answers %q, want the halted run the board prints first", pick)
	}
}

// AC2: picking a row opens the artboard's side drawer beside the table, with
// no view change — the board stays on screen — and the drawer carries the
// run's facts, a link to the full run page, and a way to close it.
func TestPickingABoardRowOpensTheDrawerWithoutLeavingTheBoard(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	// The drawer ships in the board view, closed, on the artboard's label.
	board := regexp.MustCompile(`(?s)<section id="view-board".*?\n  </section>`).
		FindStringSubmatch(page)
	if board == nil {
		t.Fatal("index.html ships no board view section")
	}
	if strings.Contains(board[0], "Not built yet") {
		t.Error("the board view is still the C1 placeholder panel")
	}
	for _, want := range []string{
		`<aside id="board-drawer" class="board-drawer" aria-label="Selected run" hidden data-conf="selected-run">`,
		`id="board-drawer-slug"`, `id="board-drawer-title"`,
		`<dl id="board-drawer-facts"`, `id="board-drawer-actions"`,
		`id="board-drawer-refusal"`, `id="board-drawer-open"`, `id="board-drawer-close"`,
	} {
		if !strings.Contains(board[0], want) {
			t.Errorf("the board view ships no drawer part %s", want)
		}
	}

	// A row is the pick: a button that names the drawer it controls.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardRow\(r\) \{.*el\("button", "board-row"\).*row\.type = "button"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`row\.setAttribute\("aria-controls", "board-drawer"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("board-rows"\)\.addEventListener\("click".*closest\("button\.board-row"\).*openBoardDrawer`))

	// The drawer opens in place: it unhides, and it calls no view change —
	// the operator stays on the board (AC2).
	open := regexp.MustCompile(`(?s)function openBoardDrawer\(runID\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if open == nil {
		t.Fatal("app.js ships no openBoardDrawer")
	}
	if !strings.Contains(open[1], `$("board-drawer").hidden = false`) {
		t.Error("openBoardDrawer leaves the drawer hidden")
	}
	for _, banned := range []string{"showView(", "gotoView(", "closeDetail("} {
		if strings.Contains(open[1], banned) {
			t.Errorf("openBoardDrawer calls %s: opening the drawer leaves the board", banned)
		}
	}

	// The drawer answers the picked run: its id, its subject, the artboard's
	// four facts, and the run's verbs.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderBoardDrawer\(\) \{.*runs\.find.*boardPick`))
	for _, want := range []string{
		`$("board-drawer-slug").textContent`,
		`$("board-drawer-title").textContent`,
		`pair(facts, "Host"`, `pair(facts, "Model"`, `pair(facts, "Step"`,
		`pair(facts, "Last output", fmtAge(progressTS.get(`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the drawer draws no %s", want)
		}
	}

	// The full run page is one link away, and it rides the run detail's own
	// path (the Console detail pane is that surface).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("board-drawer-open"\)\.addEventListener\("click".*openDetail\(boardPick\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("board-drawer-close"\)\.addEventListener\("click", closeBoardDrawer\)`))
	close := regexp.MustCompile(`(?s)function closeBoardDrawer\(\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if close == nil {
		t.Fatal("app.js ships no closeBoardDrawer")
	}
	if !strings.Contains(close[1], `$("board-drawer").hidden = true`) {
		t.Error("closeBoardDrawer leaves the drawer open")
	}
	// Escape closes the drawer the way it closes the run detail.
	keys := regexp.MustCompile(`(?s)document\.addEventListener\("keydown", \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if keys == nil || !strings.Contains(keys[1], "closeBoardDrawer") {
		t.Error("Escape closes no board drawer")
	}
}

// CDT-753-C6 wave 6f (ruling 3e92aabf, class E5): the drawer carries the
// artboard's steer composer — the label, the field, and the send that rides the
// verb row beside the run's verbs (Main.dc.html:80-84) — and the note reaches
// the run through the corrections verb the page already posts. The composer is
// one line and pays no verb row of its own, so the drawer's box measures the
// artboard's 404.17 px (selected-run[0]:height).
func TestTheBoardDrawerShipsTheSteerComposer(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	board := regexp.MustCompile(`(?s)<section id="view-board".*?\n  </section>`).
		FindStringSubmatch(page)
	if board == nil {
		t.Fatal("index.html ships no board view section")
	}
	for _, want := range []string{
		`<form id="board-drawer-steer" class="board-drawer-steer">`,
		`<label for="board-drawer-steer-text">Steer at the next step boundary`,
		`id="board-drawer-steer-text"`, `rows="1"`,
	} {
		if !strings.Contains(board[0], want) {
			t.Errorf("the board drawer ships no composer part %s", want)
		}
	}

	// The composer rides between the log box and the verb row, as the artboard
	// draws them.
	logAt := strings.Index(board[0], `id="board-drawer-log"`)
	steerAt := strings.Index(board[0], `id="board-drawer-steer"`)
	verbAt := strings.Index(board[0], `id="board-drawer-actions"`)
	if !(logAt >= 0 && steerAt > logAt && verbAt > steerAt) {
		t.Errorf("the composer rides the order log(%d) composer(%d) verbs(%d), want between",
			logAt, steerAt, verbAt)
	}

	// Send steer is the composer's submit and rides the verb row with the run's
	// verbs: the form attribute reaches the field from outside the form.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardDrawerActions\(r\) \{.*el\("button", "board-act board-steer-send", "Send steer"\).*`+
			`send\.type = "submit".*send\.setAttribute\("form", "board-drawer-steer"\)`))

	// The submit posts the corrections verb for the picked run — the same call
	// the chat composer and the run page's steer note use.
	post := regexp.MustCompile(`(?s)\$\("board-drawer-steer"\)\.addEventListener\("submit", async \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if post == nil {
		t.Fatal("app.js ships no submit handler on the drawer composer")
	}
	for _, want := range []string{
		"ev.preventDefault()",
		"`/v1/runs/${encodeURIComponent(boardPick)}/corrections`",
		"{ message }",
		`$("board-drawer-steer-text").value = ""`,
	} {
		if !strings.Contains(post[1], want) {
			t.Errorf("the drawer composer posts no %s", want)
		}
	}
	// The refusal is the API's verbatim message on the drawer's own status line;
	// the field keeps its text so the note is retyped, not lost.
	if !strings.Contains(post[1], "showBoardRefusal(") {
		t.Error("the drawer composer shows no refusal")
	}
	for _, banned := range []string{"showView(", "gotoView(", "fetch(", "window.location"} {
		if strings.Contains(post[1], banned) {
			t.Errorf("the drawer composer calls %s", banned)
		}
	}

	// The composer row is one line: the label leads the field on it, and the
	// field carries the drawer's own lead, so the box pays 23 px.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)\.board-drawer-steer \{[^}]*display: flex;[^}]*align-items: center;[^}]*gap: 6px;[^}]*padding: 0;`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)\.board-drawer-steer label \{[^}]*margin: 0;[^}]*font-size: 12px;[^}]*white-space: nowrap;`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)\.board-drawer-steer textarea \{[^}]*font: 12px/normal var\(--sans\);[^}]*padding: 3px 8px;`))
}

// AC3: the drawer's verbs are the SAME gate the run page reads — the shipped
// ACTIONS table through allowedActionsFor, with the resume route honored —
// and they post through the Console's own action call site.
func TestTheBoardDrawerVerbsRideTheRunPageGate(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := boardRulesFor(t, js)

	// One gate table, one reader: the drawer reads allowedActionsFor, and the
	// file ships no second copy of the gate.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardDrawerActions\(r\) \{.*allowedActionsFor\(r\)`))
	if n := strings.Count(js, "ACTIONS.filter("); n != 1 {
		t.Errorf("app.js filters the gate table in %d places, want the one allowedActionsFor", n)
	}
	if n := strings.Count(js, "a.from.includes(state)"); n != 1 {
		t.Errorf("app.js reads the gate's from-list in %d places, want one", n)
	}
	// The verb labels are the decision cards' own words.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardDrawerActions\(r\) \{.*CHOICES\.find`))

	// The fixture's verbs are the gate's, per state: a finished run is left
	// with the none line, never an invented verb.
	want := map[string][]string{
		"cdt-672-web-ui-v2": {"Stop"},
		// A parked run can be closed now (SPEC-044 CDT-731 AC7): the drawer
		// offers Stop and Retry. Resume stays hidden there — the
		// workflow_halt budget stays 0, so the Chief's resume gate always
		// refuses it; the recovery path is the correction's resume (AC3).
		"cdt-671-progress-row":    {"Stop", "Retry"},
		"cdt-674-readable-output": {"Retry"},
		"cdt-690-web-ui-v2":       {"Resume", "Retry"},
		"cdt-688-docs-sync":       nil,
	}
	for _, b := range readBoard(rules, summaryFixtureRows(t)) {
		expect, pinned := want[b.row.RunID]
		if !pinned {
			continue
		}
		got := boardDrawerVerbs(rules, b)
		if strings.Join(got, ",") != strings.Join(expect, ",") {
			t.Errorf("the %s row's drawer verbs are %v, want %v (the run page's gate)",
				b.row.RunID, got, expect)
		}
	}
	// A run the gate leaves with nothing is named in words, not a code.
	if strings.Contains(rules.none, "?") || strings.Contains(rules.none, "_") {
		t.Errorf("the drawer's empty-verb line reads %q", rules.none)
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardDrawerActions\(r\) \{.*if \(!allowed\.length\) \{.*BOARD_DRAWER_NONE`))

	// The verbs post through the Console's action call site — one path for
	// every verb — and never a second endpoint.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("board-drawer-actions"\)\.addEventListener\("click".*postChoiceAction`))
	handler := regexp.MustCompile(`(?s)\$\("board-drawer-actions"\)\.addEventListener\("click", async \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no board-drawer-actions click handler")
	}
	if strings.Contains(handler[1], "postJSON(") {
		t.Error("the drawer posts a verb itself: the shared action call site is the one path")
	}
	// The Chief's verbatim typed refusal reaches the operator on the board.
	mustMatch(t, "app.js", js, regexp.MustCompile(`function showBoardRefusal\(message\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function postChoiceAction\(r, action\) \{.*showDecisionRefusal.*showBoardRefusal`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`Refused \(\$\{res\.status\}\): \$\{res\.data\.error`))
}

// The board view is built, not a placeholder: the artboard's layout rides the
// shipped tokens, so both themes follow, and Main.dc.html's own palette stays
// in the mockup.
func TestTheBoardViewIsBuiltNotPlaceholderInBothThemes(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	board := regexp.MustCompile(`(?s)<section id="view-board".*?\n  </section>`).
		FindStringSubmatch(page)
	if board == nil {
		t.Fatal("index.html ships no board view section")
	}
	if strings.Contains(board[0], "Not built yet") {
		t.Error("the board view is still the C1 placeholder panel")
	}
	// The nav's contract is C1's: the section the nav's aria-controls names,
	// shipped closed.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<section id="view-board"[^>]*hidden[^>]*>`))

	for _, sel := range []string{".board-view", ".board-head", "#board-count",
		".board-columns", ".board-rows", ".board-row", ".board-run", ".board-title",
		".board-id", ".board-state", ".board-drawer", ".board-drawer-facts",
		".board-drawer-actions", ".board-act", ".board-drawer-none"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the board view", sel)
		}
	}
	// The artboard's layout: five columns for the row, the drawer beside the
	// table, and the state label on the --st token (color never the signal).
	cols := cssBlock(t, css, ".board-row")
	if n := strings.Count(cols, "minmax(0,"); n < 5 {
		t.Errorf(".board-row sets %d minmax columns, want the artboard's five", n)
	}
	if !strings.Contains(cssBlock(t, css, ".board-layout"), "display: flex") {
		t.Error(".board-layout ships no flex rule: the drawer is not beside the table")
	}
	if !strings.Contains(cssBlock(t, css, ".board-state"), "var(--st") {
		t.Error(".board-state takes no --st token: the state label cannot carry the color")
	}
	for _, sel := range []string{".board-drawer", ".board-row", ".board-act"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "var(--panel") && !strings.Contains(block, "var(--border2") {
			t.Errorf("%s names no panel token: the board is unreadable in the dark theme", sel)
		}
	}
	// 375 px: the column strip and the drawer follow the narrow page.
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".board-row") {
		t.Error("the narrow page leaves the board rows in five columns: 375 px overflows")
	}
	// CDT-715-C5 P3-3: the nav column is the artboard's fluid rail. A flat
	// 220 px measures the root short of the artboard's 1265 at the wide
	// window, so the calc shape itself is the pin, and the two consumers pay
	// it back.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-view="board"\] \{ --rail: calc\(220px \+ \(100vw - 780px\) / 1000\); \}`))
	if n := strings.Count(css, "var(--rail)"); n != 2 {
		t.Errorf("style.css pays the rail back in %d rules, want 2 (the nav column and the board's margin)", n)
	}

	// The Main artboard's palette is the board view's own (CDT-715-C2): the
	// scope carries Main.dc.html's cool grey, ink, blue, cards, and greys.
	mainScope := cssBlock(t, css, `body[data-view="board"]`)
	for _, want := range []string{"--bg: #F6F7F9", "--text: #1B1F27",
		"--accent: #3451D1", "--accent-hover: #2238A8", "--panel: #FFFFFF",
		"--panel2: #F1F2F5", "--muted: #5B6372", "--sub: #4A5161",
		"--accent-soft: #EEF1FC", "--log-bg: #0F1420"} {
		if !strings.Contains(mainScope, want) {
			t.Errorf("the board scope lacks %q: the Main artboard did not land", want)
		}
	}
	// CDT-715-C5 P3-6: the artboard's log colour ships as the scope's own
	// --log-bg token, so it is named and no longer a bare mockup value.
	// CDT-753-C6 wave 6a: the rail's active row wears the artboard's own tint
	// (Main.html:31), so #EEF1FC joins the scope as --accent-soft and the ban
	// retires the same way --log-bg's did. The pin keeps the shape: the value
	// appears once, as the declaration, never as a bare rule value.
	if n := strings.Count(css, "#EEF1FC"); n != 1 {
		t.Errorf("style.css carries #EEF1FC %d times, want the one --accent-soft declaration", n)
	}
}

// --- CDT-698-C5: the Runs kanban by state (artboard 03, Kanban) -------
// The kanban gives every run state its own column, in the artboard's order,
// with the run the operator stopped in a column of its own (AC1). Every card
// carries the ticket, the host, and the age, and opens CDT-698-C4's board
// drawer with no view change (AC2). A column with no cards stays visible and
// says so in words (AC3). The columns are the shipped state model's
// (runStateKey), the words are the page's own, the layout is Kanban.dc.html's,
// and the tokens are the epic's shipped ones.

// kanbanRules are the kanban view's shipped tables, lifted from app.js.
// The R2 ruling (CDT-753-C6, operator, 2026-12-05, CDT-759 comment bcf737aa)
// adds the four default columns, the fold table, and the per-viewer toggle set
// to the shipped shape. It supersedes CDT-698-C5 AC1 (one column per run
// state), which is why the order alone no longer pins the board.
type kanbanRules struct {
	order         []string
	defaults      []string
	fold          map[string]string
	foldFallback  string
	toggles       []string
	toggleKey     string
	headers       map[string]string
	notes         map[string]string
	noteFallback  string
	boardWords    map[string]string
	stateFallback string
	inbox         inboxRules
}

func kanbanRulesFor(t *testing.T, js string) kanbanRules {
	t.Helper()
	return kanbanRules{
		order:   jsStringArray(t, js, `(?s)const KANBAN_ORDER = \[(.*?)\];`),
		headers: jsStringMap(t, js, `(?s)const KANBAN_WORDS = \{(.*?)\};`),
		notes:   jsStringMap(t, js, `(?s)const KANBAN_EMPTY = \{(.*?)\};`),
		noteFallback: jsStringConst(t, js,
			`const KANBAN_EMPTY_FALLBACK = "([^"]+)"`),
		defaults: jsStringArray(t, js, `(?s)const KANBAN_COLUMNS = \[(.*?)\];`),
		fold:     jsStringMap(t, js, `(?s)const KANBAN_FOLD = \{(.*?)\};`),
		foldFallback: jsStringConst(t, js,
			`const KANBAN_FOLD_FALLBACK = "([^"]+)"`),
		toggles:   jsStringArray(t, js, `(?s)const KANBAN_TOGGLES = \[(.*?)\];`),
		toggleKey: jsStringConst(t, js, `const KANBAN_TOGGLE_KEY = "([^"]+)"`),
		boardWords:    jsStringMap(t, js, `(?s)const STATE_WORDS = \{(.*?)\};`),
		stateFallback: jsStringConst(t, js, `const BOARD_STATE_FALLBACK = "([^"]+)"`),
		inbox:         inboxRulesFor(t, js),
	}
}

// kanbanColumnKeyOf is the shipped fold for one run state and one viewer: a
// state the viewer opened keeps its own column, every other state takes the
// column its default folds into, and a state the table does not name goes to
// the runs that need you.
func kanbanColumnKeyOf(rules kanbanRules, toggles []string, state string) string {
	if containsString(toggles, state) {
		return state
	}
	if col, ok := rules.fold[state]; ok {
		return col
	}
	return rules.foldFallback
}

// kanbanColumnReading is one shipped column: its state key, its header word,
// its cards in the board's own order, and the note an empty column carries.
type kanbanColumnReading struct {
	key    string
	header string
	rows   []inboxReading
	note   string
}

// readKanban applies the shipped column set to the fixture with every toggle
// off — the board a first-time viewer sees.
func readKanban(rules kanbanRules, rows []chief.RunDetail) []kanbanColumnReading {
	return readKanbanToggled(rules, rows, nil)
}

// readKanbanToggled applies the shipped column set to the fixture for one
// viewer's toggle set: the artboard's four columns (R2), every other state
// folded into one of them, and each toggled state opened into a column of its
// own, in KANBAN_ORDER's order. A state the fold table does not name lands in
// the needs-you column, so no run ever leaves the board.
func readKanbanToggled(rules kanbanRules, rows []chief.RunDetail,
	toggles []string) []kanbanColumnReading {
	cards := readInbox(rules.inbox, rows)
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].rank != cards[j].rank {
			return cards[i].rank < cards[j].rank
		}
		return cards[i].row.RunID < cards[j].row.RunID
	})
	columns := make([]string, 0, len(rules.order))
	for _, key := range rules.order {
		if containsString(rules.defaults, key) || containsString(toggles, key) {
			columns = append(columns, key)
		}
	}
	for _, c := range cards {
		col := kanbanColumnKeyOf(rules, toggles, c.key)
		if !containsString(columns, col) {
			columns = append(columns, col)
		}
	}
	out := make([]kanbanColumnReading, 0, len(columns))
	for _, key := range columns {
		col := kanbanColumnReading{key: key}
		if w, ok := rules.headers[key]; ok {
			col.header = w
		} else if w, ok := rules.boardWords[key]; ok {
			col.header = w
		} else {
			col.header = rules.stateFallback
		}
		for _, c := range cards {
			if kanbanColumnKeyOf(rules, toggles, c.key) == key {
				col.rows = append(col.rows, c)
			}
		}
		if len(col.rows) == 0 {
			if n, ok := rules.notes[key]; ok {
				col.note = n
			} else {
				col.note = rules.noteFallback
			}
		}
		out = append(out, col)
	}
	return out
}

func kanbanColumnOf(cols []kanbanColumnReading, key string) (kanbanColumnReading, bool) {
	for _, c := range cols {
		if c.key == key {
			return c, true
		}
	}
	return kanbanColumnReading{}, false
}

// R2 (CDT-753-C6, operator ruling, 2026-12-05): the board shows the artboard's
// four columns by default — Queued, Running, Needs you, Done — in the artboard's
// order. This replaces CDT-698-C5 AC1, which gave every run state its own
// column; the folding, the toggles, and the saved toggle set are proved in the
// tests that follow this one.
func TestTheKanbanShowsTheArtboardsFourColumnsByDefault(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := kanbanRulesFor(t, js)
	rows := summaryFixtureRows(t)

	// The default column set is the artboard's four (Kanban.dc.html:58-68),
	// named by the shipped state keys.
	if got := strings.Join(rules.defaults, ","); got != "new,running,halted,completed" {
		t.Errorf("the board's default columns are %q, want the artboard's four: new,running,halted,completed", got)
	}

	// The columns are the shipped state model's keys, in the artboard's
	// order: Queued, Running, the runs that need you, then Done.
	order := map[string]int{}
	for i, k := range rules.order {
		order[k] = i
	}
	for _, want := range []string{"new", "running", "halted", "completed"} {
		if _, ok := order[want]; !ok {
			t.Errorf("the kanban draws no column for the %s state", want)
		}
	}
	for _, pair := range [][2]string{{"new", "running"}, {"running", "halted"},
		{"halted", "completed"}} {
		if order[pair[0]] >= order[pair[1]] {
			t.Errorf("the kanban puts the %s column after %s: the artboard's order is Queued, Running, Needs you, Done",
				pair[0], pair[1])
		}
	}
	// The header is a plain word the page owns, in the artboard's naming.
	for _, want := range []struct{ key, word string }{
		{"new", "Queued"}, {"running", "Running"},
		{"halted", "Needs you"}, {"completed", "Done"},
	} {
		if rules.headers[want.key] != want.word {
			t.Errorf("the %s column is headed %q, want the artboard's word %q",
				want.key, rules.headers[want.key], want.word)
		}
	}

	cols := readKanban(rules, rows)
	seen := map[string]int{}
	for _, c := range cols {
		if n := seen[c.key]; n > 0 {
			t.Errorf("the kanban draws the %s state in %d columns, want one", c.key, n+1)
		}
		seen[c.key]++
	}
	// Every run lands in exactly one column, in the board's own order.
	cards := 0
	for _, c := range cols {
		cards += len(c.rows)
	}
	if cards != len(rows) {
		t.Errorf("the kanban draws %d cards for the fixture's %d runs", cards, len(rows))
	}
	for _, c := range cols {
		for i := 1; i < len(c.rows); i++ {
			if c.rows[i-1].rank > c.rows[i].rank {
				t.Errorf("the %s column is out of the board's urgency order", c.header)
			}
		}
	}
	// The R2 fold over the fixture's seven runs: the runs that need you carry
	// the failed run, and Done carries the run the operator stopped.
	for _, want := range []struct {
		key  string
		want int
	}{
		{"completed", 4}, {"halted", 2}, {"running", 1}, {"new", 0},
	} {
		col, ok := kanbanColumnOf(cols, want.key)
		if !ok {
			t.Errorf("the kanban draws no %s column", want.key)
			continue
		}
		if len(col.rows) != want.want {
			t.Errorf("the %s column holds %d cards, want %d", col.header, len(col.rows), want.want)
		}
	}
	// With every toggle off, a folded state draws no column of its own — the
	// board is the artboard's four.
	for _, folded := range []string{"claimed", "waiting", "stalled", "failed", "stopped"} {
		if _, ok := kanbanColumnOf(cols, folded); ok {
			t.Errorf("the kanban draws a %q column with every toggle off: the board shows the artboard's four",
				folded)
		}
	}

	// R2's fold, on the fixture's own rows: the run the operator stopped lands
	// in Done, and the runs that need you carry the failed run. CDT-698-C5 AC1
	// gave the stopped run a column of its own; the ruling folds it and keeps
	// its pill, proved on the card in AC2.
	done, ok := kanbanColumnOf(cols, rules.fold["stopped"])
	if !ok {
		t.Fatal("the kanban draws no column for a run the operator stopped")
	}
	stoppedRows := 0
	for _, c := range done.rows {
		if c.key != "stopped" {
			continue
		}
		stoppedRows++
		if c.row.RunID != "cdt-690-web-ui-v2" {
			t.Errorf("the fold lands run %s in the %q column, want the fixture's stopped run",
				c.key, done.header)
		}
	}
	if stoppedRows != 1 {
		t.Errorf("the %q column carries %d stopped runs, want the fixture's one",
			done.header, stoppedRows)
	}
	needs, ok := kanbanColumnOf(cols, "halted")
	if !ok {
		t.Fatal("the kanban draws no column for the runs that need you")
	}
	for _, c := range needs.rows {
		if c.row.Halt != nil && c.row.Halt.Reason == rules.inbox.operatorReason {
			t.Errorf("the run you stopped sits in the %q column: R2 folds it to %q",
				needs.header, rules.fold["stopped"])
		}
	}
	failedRows := 0
	for _, c := range needs.rows {
		if c.key == "failed" {
			failedRows++
		}
	}
	if failedRows != 1 {
		t.Errorf("the %q column carries %d failed runs, want the fixture's one",
			needs.header, failedRows)
	}
	if rules.fold["stopped"] == "halted" {
		t.Error("R2 folds a run you stopped into the needs-you column: stopped goes to Done")
	}

	// No header is a journal code, a placeholder, or blank.
	for _, c := range cols {
		if c.header == "" {
			t.Errorf("the %s column ships no header word", c.key)
		}
		for _, banned := range []string{"_", "?"} {
			if strings.Contains(c.header, banned) {
				t.Errorf("the %s column header reads the machine text %q", c.key, c.header)
			}
		}
	}

	// The columns derive from the shipped fold, over the board's row order,
	// and the view follows the board's cadence.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function kanbanColumns\(rows, toggles\) \{.*kanbanOpen\(toggles\).*kanbanColumnFor\(r, toggles\)`))
	// A state the fold table does not name still lands in a column that is on
	// the board, so no run is ever off it.
	colsBody := regexp.MustCompile(`(?s)function kanbanColumns\(rows, toggles\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if colsBody == nil {
		t.Fatal("app.js ships no kanbanColumns rule")
	}
	if !strings.Contains(colsBody[1], "keys.push(key)") {
		t.Error("kanbanColumns drops a column the artboard order does not name: the run leaves the board")
	}
	// The open set keeps KANBAN_ORDER's column order (R2's layout clause).
	open := regexp.MustCompile(`(?s)function kanbanOpen\(toggles\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if open == nil {
		t.Fatal("app.js ships no kanbanOpen rule")
	}
	if !strings.Contains(open[1], "KANBAN_ORDER.filter") {
		t.Error("kanbanOpen leaves KANBAN_ORDER's column order: the opened columns must keep it")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function kanbanColumnRows\(rows, key, toggles\) \{.*boardRows\(rows\).*kanbanColumnFor\(r, toggles\) === key`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function kanbanHeader\(key\) \{.*KANBAN_WORDS\[key\] \|\| STATE_WORDS\[key\] \|\| BOARD_STATE_FALLBACK`))
	// One column per open column, in the shipped code: a column's card set is
	// that column and nothing else, and the fold lives in the one rule
	// kanbanColumnFor, so a card is counted once.
	membership := regexp.MustCompile(`(?s)function kanbanColumnRows\(rows, key, toggles\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if membership == nil {
		t.Fatal("app.js ships no kanbanColumnRows rule")
	}
	if !strings.Contains(membership[1], "filter((r) => kanbanColumnFor(r, toggles) === key)") {
		t.Error("a column's card set is not the column the shipped fold names")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function kanbanColumn\(key, list\) \{.*kanban-column-count.*String\(list\.length\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function refreshBoard\(\) \{.*renderKanban\(runs\);`))
	for _, id := range []string{"kanban-columns", "kanban-run-ticket",
		"kanban-drawer-slot", "kanban-toggles"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s in the kanban view", id)
		}
	}
	// K1 (ruling 3e92aabf): the head draws no run-count line. The artboard's
	// head is the eyebrow over the heading (Kanban.dc.html:19-23), and the
	// count the board does draw rides the column heads (Kanban.dc.html:40).
	if strings.Contains(page, `id="kanban-count"`) {
		t.Error("the kanban head draws the #kanban-count line ruling 3e92aabf K1 removes")
	}
}

// R2's folding clause: every non-default state names the column it folds into,
// every fold lands on one of the artboard's four, and a state the table does
// not name goes to the runs that need you. CDT-698-C5 AC1 (one column per run
// state) is superseded by the operator's ruling of 2026-12-05.
func TestTheKanbanFoldsEveryOtherStateIntoADefaultColumn(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := kanbanRulesFor(t, js)

	for _, want := range [][2]string{
		{"claimed", "new"}, {"waiting", "new"},
		{"stalled", "running"},
		{"failed", "halted"},
		{"stopped", "completed"},
	} {
		if rules.fold[want[0]] != want[1] {
			t.Errorf("the kanban folds the %s state into %q, want %q (the R2 ruling)",
				want[0], rules.fold[want[0]], want[1])
		}
	}
	// The four defaults fold to themselves, and nothing folds off the board.
	for _, key := range rules.defaults {
		if rules.fold[key] != key {
			t.Errorf("the %s column folds into %q: a default column is its own", key, rules.fold[key])
		}
	}
	if !containsString(rules.defaults, rules.foldFallback) {
		t.Errorf("a state the table does not name goes to %q: an unknown state goes to Needs you",
			rules.foldFallback)
	}
	// The table covers the shipped state vocabulary, so a fold never depends on
	// a fallback the page did not name.
	for _, key := range append(append([]string{}, rules.order...), rules.inbox.order...) {
		if rules.fold[key] == "" {
			t.Errorf("the kanban ships no fold for the %s state: the run rides the fallback", key)
		}
	}
	fold := regexp.MustCompile(`(?s)function kanbanFoldOf\(key\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if fold == nil {
		t.Fatal("app.js ships no kanbanFoldOf rule")
	}
	if !strings.Contains(fold[1], "KANBAN_FOLD[key] || KANBAN_FOLD_FALLBACK") {
		t.Error("kanbanFoldOf leaves the shipped fallback: an unknown state must go to Needs you")
	}
	// Every folded state keeps a word of its own, so the card can wear its own
	// pill inside a column headed by another state.
	for _, key := range rules.toggles {
		if rules.headers[key] == "" {
			t.Errorf("the folded %s state ships no column word: the pill has nothing to read", key)
		}
	}
}

// R2's toggle clause: each extra state has a toggle, and a toggle on gives that
// state its own column — the column it folded out of.
func TestAKanbanStateToggleGivesThatStateItsOwnColumn(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := kanbanRulesFor(t, js)
	rows := summaryFixtureRows(t)

	// The five states the ruling names, in the board's own order, each with its
	// column word.
	if got := strings.Join(rules.toggles, ","); got != "claimed,waiting,stalled,failed,stopped" {
		t.Errorf("the toggle row names %q, want the ruling's five: claimed,waiting,stalled,failed,stopped", got)
	}

	// The fixture's two folded runs: the run you stopped (folded to Done) and
	// the failed run (folded to Needs you). Turning a state on splits it out.
	for _, want := range []struct {
		key    string
		from   string // the column it folds into with the toggle off
		split  int    // cards that leave that column
		moveTo int    // cards the new column carries
	}{
		{"stopped", "completed", 1, 1},
		{"failed", "halted", 1, 1},
	} {
		off, ok := kanbanColumnOf(readKanban(rules, rows), want.from)
		if !ok {
			t.Fatalf("the board draws no %s column", want.from)
		}
		all := readKanban(rules, rows)
		on := readKanbanToggled(rules, rows, []string{want.key})
		col, ok := kanbanColumnOf(on, want.key)
		if !ok {
			t.Fatalf("the %s toggle opens no column", want.key)
		}
		if len(col.rows) != want.moveTo {
			t.Errorf("the %s column carries %d cards, want %d", rules.headers[want.key], len(col.rows), want.moveTo)
		}
		base, ok := kanbanColumnOf(on, want.from)
		if !ok {
			t.Fatalf("the board draws no %s column with the toggle on", want.from)
		}
		if len(off.rows)-len(base.rows) != want.split {
			t.Errorf("the %s toggle moved %d cards out of %q, want %d", rules.headers[want.key],
				len(off.rows)-len(base.rows), rules.headers[want.from], want.split)
		}
		// The opened column keeps KANBAN_ORDER's place, not the click order.
		for i := 1; i < len(on); i++ {
			if indexOfString(rules.order, on[i-1].key) > indexOfString(rules.order, on[i].key) {
				t.Errorf("the columns leave KANBAN_ORDER's order: %s before %s",
					on[i-1].header, on[i].header)
			}
		}
		// The other columns keep their cards: the toggle splits one, it moves none.
		if len(on) != len(all)+1 {
			t.Errorf("the %s toggle draws %d columns, want the four plus one",
				rules.headers[want.key], len(on))
		}
	}

	// Every state on the toggle row can open: the shipped renderer draws one
	// chip per state, each answering with aria-pressed.
	toggles := regexp.MustCompile(`(?s)function renderKanbanToggles\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if toggles == nil {
		t.Fatal("app.js ships no renderKanbanToggles renderer")
	}
	for _, want := range []string{`for (const key of KANBAN_TOGGLES)`,
		`el("button", "kanban-toggle", kanbanHeader(key))`,
		`conf(chip, 'data-conf="kanban-toggle"')`,
		`chip.dataset.state = key`, `chip.setAttribute("aria-pressed"`} {
		if !strings.Contains(toggles[1], want) {
			t.Errorf("the toggle row draws no %s", want)
		}
	}
	// The click path re-renders the board from the same rows and stores the
	// set: it reads no endpoint and changes no view.
	handler := regexp.MustCompile(`(?s)\$\("kanban-toggles"\)\.addEventListener\("click", \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no kanban-toggles click handler")
	}
	for _, want := range []string{"rememberKanbanToggles(kanbanToggles)", "renderKanban(runs)"} {
		if !strings.Contains(handler[1], want) {
			t.Errorf("the toggle click path does no %s", want)
		}
	}
	for _, banned := range []string{"getJSON(", "fetch(", "showView(", "gotoView("} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the toggle click path calls %s: a toggle re-draws the board only", banned)
		}
	}
}

// R2's storage clause: the toggle set is per viewer, saved in localStorage
// under the page's own key, off by default, and a storage refusal is survived.
func TestTheKanbanToggleSetIsSavedAndOffByDefault(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := kanbanRulesFor(t, js)

	if rules.toggleKey != "chief.kanbanToggles" {
		t.Errorf("the toggle set is stored under %q, want the page's own namespaced key", rules.toggleKey)
	}
	// Read and write both sit in try/catch: storage refused is a page that
	// still answers, the shipped theme key's rule (CDT-698-C1).
	for _, fn := range []string{"storedKanbanToggles\\(\\)", "rememberKanbanToggles\\(toggles\\)"} {
		body := regexp.MustCompile(`(?s)function ` + fn + ` \{(.*?)\n\}`).FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s rule", fn)
		}
		if !strings.Contains(body[1], "try {") || !strings.Contains(body[1], "} catch") {
			t.Errorf("%s touches localStorage outside try/catch", fn)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`localStorage\.getItem\(KANBAN_TOGGLE_KEY\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`localStorage\.setItem\(KANBAN_TOGGLE_KEY, JSON\.stringify\(toggles\)\)`))
	// Off by default: a read that throws, and a read of nothing, both give the
	// empty set, and the set is filtered to the states the row can open.
	read := regexp.MustCompile(`(?s)function storedKanbanToggles\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if read == nil {
		t.Fatal("app.js ships no storedKanbanToggles rule")
	}
	for _, want := range []string{`|| "[]"`, "KANBAN_TOGGLES.filter", "return []"} {
		if !strings.Contains(read[1], want) {
			t.Errorf("the saved toggle set reads no %s: the toggles must be off by default", want)
		}
	}
	// The page's state starts from the saved set, so a reload keeps the view.
	if !strings.Contains(js, "let kanbanToggles = storedKanbanToggles();") {
		t.Error("the board does not open on the saved toggle set")
	}
	// No viewer's state reaches the device beyond the four keys the page owns.
	for _, m := range regexp.MustCompile(`localStorage\.\w+\([^)]*\)`).FindAllString(js, -1) {
		if !strings.Contains(m, "THEME_KEY") && !strings.Contains(m, "KANBAN_TOGGLE_KEY") &&
			!strings.Contains(m, "CONSOLE_GROUP_KEY") &&
			!strings.Contains(m, "CONSOLE_DETAILS_KEY") {
			t.Errorf("the UI touches localStorage outside the page's four keys: %q", m)
		}
	}
}

// R2's "no run disappears" clause: over every toggle set, the fixture's runs are
// on the board exactly once, each in one column.
func TestNoRunEverLeavesTheKanbanBoard(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := kanbanRulesFor(t, js)
	rows := summaryFixtureRows(t)

	for mask := 0; mask < 1<<len(rules.toggles); mask++ {
		set := []string{}
		for i, key := range rules.toggles {
			if mask&(1<<i) != 0 {
				set = append(set, key)
			}
		}
		cols := readKanbanToggled(rules, rows, set)
		seen := map[string]int{}
		for _, c := range cols {
			for _, r := range c.rows {
				seen[r.row.RunID]++
			}
		}
		for _, r := range rows {
			if seen[r.RunID] != 1 {
				t.Errorf("toggle set %v draws run %s %d times: every run rides the board once",
					set, r.RunID, seen[r.RunID])
			}
		}
		if len(seen) != len(rows) {
			t.Errorf("toggle set %v draws %d of the fixture's %d runs", set, len(seen), len(rows))
		}
		// A state with a column of its own is never folded, and a folded state
		// is never drawn twice.
		for _, c := range cols {
			for _, r := range c.rows {
				if want := kanbanColumnKeyOf(rules, set, r.key); want != c.key {
					t.Errorf("toggle set %v lands run %s in the %q column, want %q",
						set, r.row.RunID, c.header, want)
				}
			}
		}
	}

	// The FOLDED card keeps its own state pill, so a run that rides another
	// column never reads as that column (R2 clause 2, narrowed by ruling
	// 3e92aabf K4: a card in its own column draws no pill).
	card := regexp.MustCompile(`(?s)function kanbanCard\(r, columnKey\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no kanbanCard(r, columnKey) renderer")
	}
	pillRule := regexp.MustCompile(`(?s)if \(runStateKey\(r\) !== columnKey\) \{(.*?)\n  \}`).
		FindStringSubmatch(card[1])
	if pillRule == nil {
		t.Fatal("kanbanCard ships no folded-card guard for the state pill (K4)")
	}
	for _, want := range []string{`el("span", "kanban-card-state", kanbanHeader(runStateKey(r)))`,
		`pill.dataset.state = runStateKey(r)`, `top.appendChild(pill)`} {
		if !strings.Contains(pillRule[1], want) {
			t.Errorf("the folded kanban card draws no %s: a folded card keeps its own state pill", want)
		}
	}
	if n := strings.Count(card[1], `"kanban-card-state"`); n != 1 {
		t.Errorf("kanbanCard builds the state pill %d times, want the one guarded draw (K4)", n)
	}
	if !strings.Contains(js, `kanbanCard(r, key)`) {
		t.Error("kanbanColumn never tells the card which column it rides")
	}
	css := webAsset(t, "style.css")
	if !strings.Contains(css, ".kanban-card-state") {
		t.Error("style.css styles no .kanban-card-state pill")
	}
	// K4's size clause: the pill and the host chip wear the artboard's host box
	// (Kanban.dc.html:43 — 11 px, normal leading, no border), which fits the
	// board's 18 px card top line.
	pillBox := cssBlock(t, css, `body[data-view="kanban"] .kanban-card-state`)
	for _, want := range []string{"font-size: 11px", "line-height: normal", "border: 0"} {
		if !strings.Contains(pillBox, want) {
			t.Errorf("the kanban state pill ships no %s: the pill must fit the board's 18 px card top line", want)
		}
	}
}

// --- Ruling R4, the Console's run list (CDT-753-C6 wave 6d) ------------
// R4 (CDT-759 comment a0b50390, recorded bb2b4b89): the Console list shows the
// artboard's flat rows in the board's urgency order by default, and the
// per-ticket group heads are the "Group by ticket" toggle's ON state
// (SPEC-045 AC5 as amended).

// R4's list clause: flat rows in the board's urgency order are the default, and
// groupBlock answers only the toggle's ON state.
func TestTheConsoleListIsFlatRowsByDefault(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	list := regexp.MustCompile(`(?s)function renderGroups\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if list == nil {
		t.Fatal("app.js ships no renderGroups rule")
	}
	if !strings.Contains(list[1], "const ordered = boardRows(rows)") {
		t.Error("the Console list draws no boardRows(rows): the rows leave the board's urgency order")
	}
	on := regexp.MustCompile(`(?s)if \(consoleGroup\) \{(.*?)\} else \{`).FindStringSubmatch(list[1])
	if on == nil {
		t.Fatal("the Console list does not branch on consoleGroup: the flat artboard shape is not the default")
	}
	if !strings.Contains(on[1], "groupBlock(ticket, list)") {
		t.Error("the toggle's ON state draws no groupBlock: the per-ticket grouping left the page")
	}
	off := regexp.MustCompile("(?s)\\} else \\{\n(.*?)\n  \\}").FindStringSubmatch(list[1])
	if off == nil {
		t.Fatal("the Console list ships no default branch")
	}
	if !strings.Contains(off[1], "runCard(r)") {
		t.Error("the flat default draws no runCard(r): the artboard's rows did not land")
	}
	for _, banned := range []string{"groupBlock(", "group-head", "runsByTicket("} {
		if strings.Contains(off[1], banned) {
			t.Errorf("the flat default renders %s: a flat row wears no group head", banned)
		}
	}

	// The toggle row mounts in the runs pane, under the rows and over the
	// command row: the artboard's place for it.
	groups := strings.Index(page, `id="ticket-groups"`)
	toggles := strings.Index(page, `id="console-toggles"`)
	command := strings.Index(page, `id="console-command"`)
	if toggles < 0 {
		t.Fatal(`index.html ships no #console-toggles row`)
	}
	if groups < 0 || !(groups < toggles && toggles < command) {
		t.Error("the Console toggle row is not between the run rows and the command row")
	}
	if !strings.Contains(page, `data-conf="console-toggles"`) {
		t.Error("the Console toggle row carries no conformance marker")
	}
}

// R4's clause 3: a flat retry row still reads as a retry — its own run id and
// its own attempt number stay on the row, and no row is merged.
func TestAFlatConsoleRowKeepsItsRunIDAndAttempt(t *testing.T) {
	js := webAsset(t, "app.js")

	card := regexp.MustCompile(`(?s)function runCard\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no runCard renderer")
	}
	for _, want := range []string{
		`el("span", "attempt", ` + "`#${r.attempt || 1}`" + `)`,
		`el("button", "run-pick", r.run_id)`,
		`card.dataset.run = r.run_id`,
	} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the flat run row draws no %s: a retry row must read as a retry", want)
		}
	}
	// The flat path is one card per row: the list maps the rows themselves, so
	// two attempts of one ticket never fold into one row.
	list := regexp.MustCompile(`(?s)function renderGroups\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if list == nil || !strings.Contains(list[1], "for (const r of ordered)") {
		t.Error("the flat default draws no card per board row: the rows are merged")
	}
}

// R4's storage clause: the grouping choice is per viewer, saved in
// localStorage under the page's own key inside try/catch, and off by default.
func TestTheConsoleGroupToggleIsSavedAndOffByDefault(t *testing.T) {
	js := webAsset(t, "app.js")

	key := regexp.MustCompile(`(?s)const CONSOLE_GROUP_KEY = "([^"]*)"`).FindStringSubmatch(js)
	if key == nil {
		t.Fatal("app.js ships no CONSOLE_GROUP_KEY")
	}
	if key[1] != "chief.consoleGroup" {
		t.Errorf("the Console toggle is stored under %q, want the page's own namespaced key", key[1])
	}
	for _, fn := range []string{`storedConsoleGroup\(\)`, `rememberConsoleGroup\(on\)`} {
		body := regexp.MustCompile(`(?s)function ` + fn + ` \{(.*?)\n\}`).FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s rule", fn)
		}
		if !strings.Contains(body[1], "try {") || !strings.Contains(body[1], "} catch") {
			t.Errorf("%s touches localStorage outside try/catch", fn)
		}
	}
	// Off by default: the saved word must name the ON state exactly, and a
	// read that throws answers false.
	read := regexp.MustCompile(`(?s)function storedConsoleGroup\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if read == nil {
		t.Fatal("app.js ships no storedConsoleGroup rule")
	}
	if !strings.Contains(read[1], `localStorage.getItem(CONSOLE_GROUP_KEY) === "on"`) {
		t.Error(`the saved grouping does not read the ON word exactly: a junk value groups the list`)
	}
	if !strings.Contains(read[1], "return false") {
		t.Error("a storage refusal does not answer off: the list is not flat by default")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`localStorage\.setItem\(CONSOLE_GROUP_KEY, on \? "on" : "off"\)`))
	if !strings.Contains(js, "let consoleGroup = storedConsoleGroup();") {
		t.Error("the Console list does not open on the saved grouping")
	}

	// The row draws the one chip, pressed on the saved state, and the click
	// path re-draws the list from the rows the page already holds.
	row := regexp.MustCompile(`(?s)function renderConsoleToggles\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if row == nil {
		t.Fatal("app.js ships no renderConsoleToggles renderer")
	}
	for _, want := range []string{
		`el("button", "console-toggle", CONSOLE_GROUP_LABEL)`,
		`conf(chip, 'data-conf="console-toggle"')`,
		`chip.setAttribute("aria-pressed", consoleGroup ? "true" : "false")`} {
		if !strings.Contains(row[1], want) {
			t.Errorf("the Console toggle row draws no %s", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?m)^const CONSOLE_GROUP_LABEL = "Group by ticket";$`))
	handler := regexp.MustCompile(`(?s)\$\("console-toggles"\)\.addEventListener\("click", \(\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no console-toggles click handler")
	}
	for _, want := range []string{"consoleGroup = !consoleGroup", "rememberConsoleGroup(consoleGroup)",
		"renderConsoleToggles()", "renderGroups(runs)"} {
		if !strings.Contains(handler[1], want) {
			t.Errorf("the Console toggle click path does no %s", want)
		}
	}
	for _, banned := range []string{"getJSON(", "fetch(", "showView(", "gotoView("} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the Console toggle click path calls %s: a toggle re-draws the list only", banned)
		}
	}
}

// C1 (ruling 3e92aabf): the v1 Halts/Queue/Checks panels and the lifecycle
// graph stay shipped — they move behind ONE disclosure toggle, "Details",
// collapsed by default and saved per viewer, so the console measures the
// artboard's 820 px box.
func TestTheConsoleDetailsDisclosureIsSavedAndCollapsedByDefault(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	key := regexp.MustCompile(`(?s)const CONSOLE_DETAILS_KEY = "([^"]*)"`).FindStringSubmatch(js)
	if key == nil {
		t.Fatal("app.js ships no CONSOLE_DETAILS_KEY")
	}
	if key[1] != "chief.consoleDetails" {
		t.Errorf("the disclosure is stored under %q, want the page's own namespaced key", key[1])
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?m)^const CONSOLE_DETAILS_LABEL = "Details";$`))

	for _, fn := range []string{`storedConsoleDetails\(\)`, `rememberConsoleDetails\(on\)`} {
		body := regexp.MustCompile(`(?s)function ` + fn + ` \{(.*?)\n\}`).FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s rule", fn)
		}
		if !strings.Contains(body[1], "try {") || !strings.Contains(body[1], "} catch") {
			t.Errorf("%s touches localStorage outside try/catch", fn)
		}
	}
	// Collapsed by default: the saved word names the OPEN state exactly, and a
	// read that throws answers false.
	read := regexp.MustCompile(`(?s)function storedConsoleDetails\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if read == nil {
		t.Fatal("app.js ships no storedConsoleDetails rule")
	}
	if !strings.Contains(read[1], `localStorage.getItem(CONSOLE_DETAILS_KEY) === "on"`) {
		t.Error(`the saved disclosure does not read the ON word exactly: a junk value opens the panels`)
	}
	if !strings.Contains(read[1], "return false") {
		t.Error("a storage refusal does not answer collapsed: the panels are open by default")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`localStorage\.setItem\(CONSOLE_DETAILS_KEY, on \? "on" : "off"\)`))
	if !strings.Contains(js, "let consoleDetails = storedConsoleDetails();") {
		t.Error("the console does not open on the saved disclosure")
	}

	// The row draws the one chip, expanded on the saved state, and it owns the
	// detail body. The body is hidden when the flag is off.
	row := regexp.MustCompile(`(?s)function renderConsoleDetailsToggles\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if row == nil {
		t.Fatal("app.js ships no renderConsoleDetailsToggles renderer")
	}
	for _, want := range []string{
		`el("button", "console-toggle", CONSOLE_DETAILS_LABEL)`,
		`conf(chip, 'data-conf="console-toggle"')`,
		`chip.setAttribute("aria-pressed", consoleDetails ? "true" : "false")`,
		`chip.setAttribute("aria-controls", "console-details-body")`,
		`$("console-details-body").hidden = !consoleDetails`} {
		if !strings.Contains(row[1], want) {
			t.Errorf("the Console disclosure draws no %s", want)
		}
	}
	if !strings.Contains(js, "renderConsoleDetailsToggles();") {
		t.Error("renderConsole never draws the disclosure row")
	}

	handler := regexp.MustCompile(
		`(?s)\$\("console-details-toggles"\)\.addEventListener\("click", \(\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no console-details-toggles click handler")
	}
	for _, want := range []string{"consoleDetails = !consoleDetails",
		"rememberConsoleDetails(consoleDetails)", "renderConsoleDetailsToggles()"} {
		if !strings.Contains(handler[1], want) {
			t.Errorf("the Console disclosure click path does no %s", want)
		}
	}
	for _, banned := range []string{"getJSON(", "fetch(", "showView(", "gotoView("} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the Console disclosure click path calls %s: a toggle folds the panels only", banned)
		}
	}

	// The markup: the row is the view's second toggle row and the panels plus
	// the graph ride inside the body it controls — nothing shipped is dropped.
	rowAt := strings.Index(page, `id="console-details-toggles"`)
	bodyAt := strings.Index(page, `id="console-details-body"`)
	if rowAt < 0 || bodyAt < 0 {
		t.Fatal(`index.html ships no #console-details-toggles row or #console-details-body`)
	}
	if !(rowAt < bodyAt) {
		t.Error("the Console disclosure row is not above the body it controls")
	}
	if !strings.Contains(page[bodyAt:bodyAt+40], "hidden") {
		t.Error("#console-details-body ships open: the disclosure is not collapsed by default")
	}
	for _, id := range []string{`id="halts"`, `id="queue"`, `id="checks"`,
		`id="graph"`, `id="graph-run"`, `id="lifecycle"`} {
		at := strings.Index(page, id)
		if at < 0 {
			t.Errorf("index.html drops %s: the v1 panel left the page", id)
		}
		if at >= 0 && !(bodyAt < at) {
			t.Errorf("%s is outside the disclosure body", id)
		}
	}
	if !strings.Contains(page[:bodyAt], `data-conf="console-toggles"`) {
		t.Error("the Console disclosure row carries no conformance marker")
	}
}

// R4's geometry clause: the flat list's row line box, the journal's pitch, the
// command row's label, and the toggle chip are the artboard's, so no waiver
// covers them.
func TestTheConsoleFlatListKeepsTheArtboardPitch(t *testing.T) {
	css := webAsset(t, "style.css")

	for _, sel := range []string{
		`body[data-view="console"] .run-card .attempt`,
		`body[data-view="console"] .run-pick`,
		`body[data-view="console"] .run-card .badge`,
	} {
		if !strings.Contains(cssBlock(t, css, sel), "line-height: normal") {
			t.Errorf("%s leaves the cell's own leading: the flat row leaves the artboard's 36 px pitch", sel)
		}
	}
	journal := cssBlock(t, css, `body[data-view="console"] .console-journal`)
	for _, want := range []string{"display: flex", "flex-direction: column", "gap: 2px"} {
		if !strings.Contains(journal, want) {
			t.Errorf("the journal window lacks %q: the rows leave the artboard's 23.25 px pitch", want)
		}
	}
	// The command row's label states the artboard's box: the page's global
	// label margin would push the measured input off the artboard's line.
	field := cssBlock(t, css, `body[data-view="console"] .console-command-field`)
	for _, want := range []string{"margin: 0", "font-size: 12.5px"} {
		if !strings.Contains(field, want) {
			t.Errorf("the command row's label lacks %q: the measured input moves off the artboard's row", want)
		}
	}
	// The grouping toggle states the artboard's .k box on the selector the
	// checker reads, so its console-toggle role resolves against the live CSS.
	toggle := cssBlock(t, css, `body[data-view="console"] [data-conf="console-toggle"]`)
	for _, want := range []string{"font-size: 12px", "font-weight: 500", "height: 32px"} {
		if !strings.Contains(toggle, want) {
			t.Errorf("the Console toggle chip lacks %q: the artboard's .k box did not land", want)
		}
	}
}

// AC2: every card shows the ticket, the host, and the age, and a card opens
// CDT-698-C4's board drawer — the one drawer, answering in the kanban view,
// with no view change.
func TestAKanbanCardNamesTheTicketHostAndAgeAndOpensTheBoardDrawer(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := kanbanRulesFor(t, js)

	card := regexp.MustCompile(`(?s)function kanbanCard\(r, columnKey\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no kanbanCard renderer")
	}
	for _, want := range []string{
		`el("article", "kanban-card")`, `el("button", "kanban-card-pick")`,
		"r.ticket || r.run_id", "r.host || BOARD_NO_HOST",
		`fmtAge(r.last_heartbeat_ts) || "no time"`,
		`card.setAttribute("aria-controls", "board-drawer")`,
		"runStateKey(r)",
	} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the kanban card draws no %s", want)
		}
	}
	for _, banned := range []string{"r.state", `r.host || "?"`, "innerHTML"} {
		if strings.Contains(card[1], banned) {
			t.Errorf("the kanban card renders from the machine text %s", banned)
		}
	}

	// The title line follows the inbox subject pattern: the premise's first
	// line, clipped, with the attempt named when there is no premise.
	subject := regexp.MustCompile(`(?s)function kanbanSubject\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if subject == nil {
		t.Fatal("app.js ships no kanbanSubject rule")
	}
	for _, want := range []string{"clip(firstLine(r.premise)", "ROW_TITLE_CHARS", "r.attempt"} {
		if !strings.Contains(subject[1], want) {
			t.Errorf("the card's subject line carries no %s", want)
		}
	}

	// The card is the drawer's pick: the click path names the shipped opener
	// and changes no view, opens no page, and posts no verb (AC2).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("kanban-columns"\)\.addEventListener\("click".*closest\("button\.kanban-card-pick"\).*openBoardDrawer`))
	handler := regexp.MustCompile(
		`(?s)\$\("kanban-columns"\)\.addEventListener\("click", \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no kanban-columns click handler")
	}
	for _, banned := range []string{"showView(", "gotoView(", "openDetail(", "postJSON("} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the kanban card click path calls %s: the card leaves the kanban", banned)
		}
	}

	// The drawer is C4's, docked into the view the pick came from: no second
	// drawer, no second gate, and the pick answers in view.
	if n := strings.Count(page, `id="board-drawer"`); n != 1 {
		t.Errorf("the page mounts the board drawer %d times, want the one drawer", n)
	}
	for _, id := range []string{"board-drawer-slot", "kanban-drawer-slot"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s for the drawer to dock in", id)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function dockBoardDrawer\(\) \{.*kanban-drawer-slot.*board-drawer-slot`))
	// The dock runs on the way in and on the way out: opening a pick docks the
	// drawer to the view the pick came from, and a nav change re-docks it, so
	// the pick answers on screen (AC2).
	for _, fn := range []string{"openBoardDrawer\\(runID\\)", "showView\\(view\\)"} {
		body := regexp.MustCompile(`(?s)function ` + fn + ` \{(.*?)\n\}`).FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s", fn)
		}
		if !strings.Contains(body[1], "dockBoardDrawer()") {
			t.Errorf("%s never docks the board drawer: the pick answers off screen", fn)
		}
	}

	// The facts every card shows are the fixture's own: a ticket, a host, and
	// a heartbeat the age reads from.
	for _, r := range summaryFixtureRows(t) {
		if r.Ticket == "" {
			t.Fatalf("the fixture row %s carries no ticket to show", r.RunID)
		}
		if r.Host == "" {
			t.Fatalf("the fixture row %s carries no host to show", r.RunID)
		}
		if r.LastHeartbeatTS == "" {
			t.Fatalf("the fixture row %s carries no heartbeat to age", r.RunID)
		}
	}
	cards := 0
	for _, c := range readKanban(rules, summaryFixtureRows(t)) {
		cards += len(c.rows)
	}
	if cards != 7 {
		t.Errorf("the kanban draws %d cards, want the fixture's seven", cards)
	}
}

// AC3: a column the journal leaves empty stays on the board and says so in
// plain words.
func TestEveryKanbanColumnStaysVisibleWithAnEmptyNote(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := kanbanRulesFor(t, js)
	cols := readKanban(rules, summaryFixtureRows(t))

	for _, want := range rules.defaults {
		if _, ok := kanbanColumnOf(cols, want); !ok {
			t.Errorf("the kanban drops the %s column: every column stays visible", want)
		}
	}
	// A toggled state's column stays visible too: the split column keeps its
	// note when the journal leaves it empty.
	for _, want := range rules.toggles {
		if _, ok := kanbanColumnOf(readKanbanToggled(rules, summaryFixtureRows(t), []string{want}), want); !ok {
			t.Errorf("the %s toggle draws no column: an empty column stays visible", want)
		}
	}
	empties := 0
	for _, c := range cols {
		if len(c.rows) > 0 {
			continue
		}
		empties++
		if c.note == "" {
			t.Errorf("the empty %q column ships no note", c.header)
			continue
		}
		for _, banned := range []string{"_", "?", "null", "undefined"} {
			if strings.Contains(c.note, banned) {
				t.Errorf("the empty %q column's note reads the machine text %q", c.header, c.note)
			}
		}
	}
	if empties == 0 {
		t.Error("the fixture leaves no column empty: the empty note is unproved")
	}
	for _, want := range []struct {
		key     string
		toggles []string
	}{
		{"new", nil}, {"stalled", []string{"stalled"}}, {"claimed", []string{"claimed"}},
	} {
		col, ok := kanbanColumnOf(readKanbanToggled(rules, summaryFixtureRows(t), want.toggles), want.key)
		if !ok {
			t.Fatalf("the kanban draws no %s column", want.key)
		}
		if len(col.rows) != 0 {
			t.Errorf("the %q column holds %d cards, want the fixture's none", col.header, len(col.rows))
		}
		if rules.notes[want.key] == "" {
			t.Errorf("the %q column ships no note of its own", col.header)
		}
	}

	// The renderer draws one column per key and never hides one: the note is
	// a paragraph in the column, taken from the shipped table.
	render := regexp.MustCompile(`(?s)function renderKanban\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if render == nil {
		t.Fatal("app.js ships no renderKanban renderer")
	}
	for _, want := range []string{"replaceChildren()", "kanbanColumns(list, kanbanToggles)",
		"kanbanColumn(key", "renderKanbanToggles()"} {
		if !strings.Contains(render[1], want) {
			t.Errorf("renderKanban does no %s", want)
		}
	}
	// K1 (ruling 3e92aabf): the head carries no count line, so the renderer
	// writes none. The count the board draws is the column head's (AC:
	// kanbanColumn prints String(list.length) into .kanban-column-count).
	if strings.Contains(render[1], `$("kanban-count")`) {
		t.Error("renderKanban still writes the #kanban-count line ruling 3e92aabf K1 removes")
	}
	col := regexp.MustCompile(`(?s)function kanbanColumn\(key, list\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if col == nil {
		t.Fatal("app.js ships no kanbanColumn renderer")
	}
	for _, want := range []string{"if (!list.length)", "kanbanEmptyNote(key)",
		`el("p", "kanban-empty"`} {
		if !strings.Contains(col[1], want) {
			t.Errorf("kanbanColumn draws no %s", want)
		}
	}
	if strings.Contains(col[1], ".hidden") {
		t.Error("kanbanColumn hides a column: an empty column stays visible")
	}
	if !strings.Contains(js, `const KANBAN_EMPTY = {`) {
		t.Error("app.js ships no KANBAN_EMPTY table of empty-column notes")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function kanbanEmptyNote\(key\) \{.*KANBAN_EMPTY\[key\] \|\| KANBAN_EMPTY_FALLBACK`))
}

// The kanban view is built, not a placeholder: the artboard's layout rides the
// shipped tokens, so both themes follow, and Kanban.dc.html's own palette
// stays in the mockup.
func TestTheKanbanViewIsBuiltNotPlaceholderInBothThemes(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	kanban := regexp.MustCompile(`(?s)<section id="view-kanban".*?\n  </section>`).
		FindStringSubmatch(page)
	if kanban == nil {
		t.Fatal("index.html ships no kanban view section")
	}
	if strings.Contains(kanban[0], "Not built yet") {
		t.Error("the kanban view is still the C1 placeholder panel")
	}
	// The nav's contract is C1's: the section the nav's aria-controls names,
	// shipped closed.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<section id="view-kanban"[^>]*hidden[^>]*>`))
	// No placeholder remains anywhere: Chat (C7) was the last, and the
	// kanban view itself rides none.
	if strings.Contains(kanban[0], "placeholder-view") {
		t.Error("the kanban view still rides the placeholder class")
	}
	if n := len(regexp.MustCompile(`class="[^"]*\bplaceholder-view\b[^"]*"`).
		FindAllString(page, -1)); n != 0 {
		t.Errorf("the page ships %d placeholder views, want none", n)
	}

	for _, sel := range []string{".kanban-view", ".kanban-head",
		".kanban-layout", ".kanban-columns", ".kanban-column", ".kanban-column-head",
		".kanban-column-count", ".kanban-cards", ".kanban-card", ".kanban-card-top",
		".kanban-ticket", ".kanban-host", ".kanban-title", ".kanban-age",
		".kanban-empty", ".drawer-slot"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the kanban view", sel)
		}
	}
	for _, id := range []string{"board-drawer-slot", "kanban-drawer-slot"} {
		if !strings.Contains(page, `id="`+id+`" class="drawer-slot"`) {
			t.Errorf("the %s slot is not a drawer-slot: the docked drawer leaves the view's layout", id)
		}
	}
	// The artboard's layout: columns of the artboard's 240 px width, the
	// drawer beside them, and the state color carried by the --st token.
	if !strings.Contains(cssBlock(t, css, ".kanban-columns"), "minmax(240px,") {
		t.Error(".kanban-columns ships no 240 px column: the artboard's layout is absent")
	}
	// CDT-715-C4 P2-1/P3-2: the card's face is the artboard's own literal
	// (Kanban.html's 16px), and the checker measures font-size inside its
	// ±2 px group, so the sheet keeps it as a literal.
	if !strings.Contains(cssBlock(t, css, ".kanban-card"), "font-size: 16px") {
		t.Error(".kanban-card lost the artboard's 16px face")
	}
	if !strings.Contains(cssBlock(t, css, ".kanban-layout"), "display: flex") {
		t.Error(".kanban-layout ships no flex rule: the drawer is not beside the columns")
	}
	if !strings.Contains(cssBlock(t, css, ".kanban-column-head"), "var(--st") {
		t.Error(".kanban-column-head takes no --st token: the header cannot carry the color")
	}
	if !strings.Contains(cssBlock(t, css, ".drawer-slot"), "display: contents") {
		t.Error(".drawer-slot ships no display: contents rule: a docked drawer leaves the layout")
	}
	// K2 (ruling 3e92aabf): the column box is the artboard's borderless tinted
	// section (Kanban.dc.html:39), so the state colour rides the head's ink and
	// the head's dot — the two carriers the board draws.
	for _, sel := range []string{".kanban-column-head", ".kanban-column-head::before", ".kanban-card"} {
		if !strings.Contains(cssBlock(t, css, sel), "var(--st") {
			t.Errorf("%s takes no --st token: the column's color signal is absent", sel)
		}
	}
	for _, sel := range []string{".kanban-column", ".kanban-card", ".kanban-empty"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "var(--panel") && !strings.Contains(block, "var(--muted") {
			t.Errorf("%s names no token: the kanban is unreadable in the dark theme", sel)
		}
	}
	// 375 px: the columns follow the narrow page.
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".kanban-columns") {
		t.Error("the narrow page leaves the kanban in its wide columns: 375 px overflows")
	}

	// The Kanban artboard's palette is the view's own (CDT-715-C2): the scope
	// carries Kanban.dc.html's beige, ink, green, cards, and greys. The
	// column tints and the track landed as the view's own per-state tokens
	// with CDT-715-C4; the state dots stay var(--st), so their mockup colors
	// stay out.
	kanbanScope := cssBlock(t, css, `body[data-view="kanban"]`)
	for _, want := range []string{"--bg: #EFEDE8", "--text: #22201C",
		"--accent: #2F5D50", "--accent-hover: #1E3F36", "--panel: #FFFFFF",
		"--panel2: #F2F0EB", "--border: #CFCBC2", "--muted: #5E5A52",
		"--faint: #5E5A52"} {
		if !strings.Contains(kanbanScope, want) {
			t.Errorf("the kanban scope lacks %q: the Kanban artboard did not land", want)
		}
	}
	for _, banned := range []string{"#B5532A", "#3D5A8C"} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css carries the Kanban mockup value %s: no shipped token names it", banned)
		}
	}
}

// The board view adds a run table and a drawer to a page that already owns a
// board, and the lane ships no JS runtime to catch the fallout: an id the page
// mounts twice resolves to the first element, so the second box never renders
// and a script reference to a missing id throws at load. Every id is mounted
// once, and every id the script reaches for is mounted.
func TestTheServedPageMountsEveryIdTheScriptReachesFor(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	mounted := map[string]int{}
	for _, m := range regexp.MustCompile(`\bid="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		mounted[m[1]]++
	}
	if len(mounted) < 40 {
		t.Fatalf("the page mounts %d ids, want the whole surface", len(mounted))
	}
	var dupes []string
	for id, n := range mounted {
		if n > 1 {
			dupes = append(dupes, fmt.Sprintf("%s (%d)", id, n))
		}
	}
	sort.Strings(dupes)
	if len(dupes) > 0 {
		t.Errorf("the page mounts these ids more than once: %v", dupes)
	}

	var missing []string
	for _, m := range regexp.MustCompile(`\$\("([^"]+)"\)`).FindAllStringSubmatch(js, -1) {
		if _, ok := mounted[m[1]]; !ok {
			missing = append(missing, m[1])
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("app.js reaches for $() ids the page mounts nowhere: %v", missing)
	}
}

// --- CDT-698-C6: the Runs timeline (artboard 04, Timeline) -----------
// The timeline gives every run one bar on one shared time axis, drawn from
// the run's own journal rows: the bar spans the run's first journal row to
// the row that ended it — or to now while the run is live — and the halts
// and the decisions that lifted them sit on the bar as marks. The proofs
// are the shipped bytes plus the C3/C5 fixture pattern: one fixture set
// replayed through the journal, so the bars and the marks come from real
// event timestamps, read off the same /v1/runs/{run}/events verb the run
// detail reads.

// timelineRules are the timeline view's shipped tables, lifted from app.js:
// the journal rows a bar ends on, the rows that carry a mark, the decision
// word a resume wears, the board's live set, and the inbox's own halt
// readings the marks speak.
type timelineRules struct {
	endKinds   []string
	markKinds  []string
	resumeWord string
	working    []string
	inbox      inboxRules
}

func timelineRulesFor(t *testing.T, js string) timelineRules {
	t.Helper()
	return timelineRules{
		endKinds:   jsStringArray(t, js, `(?s)const TIMELINE_END_KINDS = \[(.*?)\];`),
		markKinds:  jsStringArray(t, js, `(?s)const TIMELINE_MARK_KINDS = \[(.*?)\];`),
		resumeWord: jsStringConst(t, js, `const TIMELINE_RESUME_WORD = "([^"]+)"`),
		working:    jsStringArray(t, js, `(?s)const WORKING_STATES = \[(.*?)\];`),
		inbox:      inboxRulesFor(t, js),
	}
}

// timelineStateKey is the page's own runStateKey over a fixture row: the
// operator-halt fold and the journal's halt fold. The stalled fold reads
// GET /v1/checks and this fixture carries no checks row, so it never fires.
func timelineStateKey(rules timelineRules, r chief.RunDetail) string {
	if r.Halt != nil && r.Halt.Reason == rules.inbox.operatorReason {
		return "stopped"
	}
	return jsStateKey(r.State)
}

// seedTimelineChief replays the timeline fixture through the journal: one
// live run, one run the stall gate halted and the operator's decision
// lifted, one run the operator stopped, one finished run, and one failed
// run — every state the timeline draws a bar for, at real event timestamps.
func seedTimelineChief(t *testing.T) *chief.Chief {
	t.Helper()
	ctx := context.Background()
	eng, err := journal.OpenPath(ctx, filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	run := func(runID string, after func(m *runmachine.Machine, token int64)) {
		m := runmachine.New(eng, runID)
		token, err := m.Claim(ctx, "ui-fixture", ticketOfRunID(runID), "", "sonnet")
		if err != nil {
			t.Fatalf("claim %s: %v", runID, err)
		}
		if err := m.Start(ctx, "ui-fixture", token, "sonnet"); err != nil {
			t.Fatalf("start %s: %v", runID, err)
		}
		if after != nil {
			after(m, token)
		}
	}
	run("cdt-704-live-run", nil)
	run("cdt-704-gate-run", func(m *runmachine.Machine, token int64) {
		if err := m.Halt(ctx, "ui-fixture", token, runmachine.ReasonStalled,
			"the watchdog's stall limit passed"); err != nil {
			t.Fatalf("stall halt cdt-704-gate-run: %v", err)
		}
		if err := m.Resume(ctx, "ui-fixture", token); err != nil {
			t.Fatalf("resume cdt-704-gate-run: %v", err)
		}
		if err := m.Complete(ctx, "ui-fixture", token, nil, nil); err != nil {
			t.Fatalf("complete cdt-704-gate-run: %v", err)
		}
	})
	run("cdt-704-stopped-run", func(m *runmachine.Machine, token int64) {
		if err := m.Halt(ctx, "ui-fixture", token, runmachine.ReasonOperatorHalt,
			"stopped by the operator (pid 418823)"); err != nil {
			t.Fatalf("operator halt cdt-704-stopped-run: %v", err)
		}
	})
	run("cdt-704-done-run", func(m *runmachine.Machine, token int64) {
		if err := m.Complete(ctx, "ui-fixture", token, nil, nil); err != nil {
			t.Fatalf("complete cdt-704-done-run: %v", err)
		}
	})
	run("cdt-704-failed-run", func(m *runmachine.Machine, token int64) {
		if err := m.Fail(ctx, "ui-fixture", token, "the suite failed"); err != nil {
			t.Fatalf("fail cdt-704-failed-run: %v", err)
		}
	})

	return chief.NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		chief.WithModelMap(fixtureModels{}),
		chief.WithVersion(fixtureVersion, fixtureCommit),
		chief.WithPhaseEvents(func(context.Context, string) ([]spool.Record, error) {
			return nil, nil
		}))
}

// servedEvents reads one run's journal rows off a live handler — the same
// verb the timeline fetches while it is the view.
func servedEvents(t *testing.T, srv *httptest.Server, runID string) []journal.Event {
	t.Helper()
	status, raw := getStatus(t, srv, "/v1/runs/"+runID+"/events")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/runs/%s/events = %d, want 200", runID, status)
	}
	var doc struct {
		Events []journal.Event `json:"events"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("GET /v1/runs/%s/events is not the journal document: %v", runID, err)
	}
	return doc.Events
}

// timelineReading is one run read through the page's own timeline rules over
// the rows the journal serves: the bar's span and the marks with their own
// instants and their plain-language words.
type timelineReading struct {
	row       chief.RunDetail
	evs       []journal.Event
	start     time.Time
	end       time.Time
	live      bool
	markTS    []time.Time
	markWords []string
}

func readTimeline(t *testing.T, rules timelineRules, c *chief.Chief, now time.Time) []timelineReading {
	t.Helper()
	rows := servedRuns(t, c)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	out := make([]timelineReading, 0, len(rows))
	for _, r := range rows {
		evs := servedEvents(t, srv, r.RunID)
		if len(evs) == 0 {
			t.Fatalf("the journal serves no rows for %s: the timeline draws no bar", r.RunID)
		}
		rd := timelineReading{row: r, evs: evs}
		for _, ev := range evs {
			ts, err := time.Parse(time.RFC3339, ev.TS)
			if err != nil {
				t.Fatalf("the journal row %s/%d carries the time %q: %v",
					r.RunID, ev.Seq, ev.TS, err)
			}
			if rd.start.IsZero() || ts.Before(rd.start) {
				rd.start = ts
			}
			if containsString(rules.working, timelineStateKey(rules, r)) {
				rd.live = true
				continue
			}
			if !containsString(rules.endKinds, string(ev.Kind)) {
				continue
			}
			if ts.After(rd.end) {
				rd.end = ts
			}
		}
		if rd.live {
			rd.end = now
		}
		for _, ev := range evs {
			if !containsString(rules.markKinds, string(ev.Kind)) {
				continue
			}
			ts, err := time.Parse(time.RFC3339, ev.TS)
			if err != nil {
				t.Fatalf("the journal row %s/%d carries the time %q: %v",
					r.RunID, ev.Seq, ev.TS, err)
			}
			rd.markTS = append(rd.markTS, ts)
			if ev.Kind == journal.KindRunResumed {
				rd.markWords = append(rd.markWords, rules.resumeWord)
				continue
			}
			var payload struct {
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(ev.Payload, &payload); err != nil {
				t.Fatalf("the %s row of %s carries no halt reason: %v", ev.Kind, r.RunID, err)
			}
			word, ok := rules.inbox.readings[payload.Reason]
			if !ok {
				word = "Halted · it needs your decision"
			}
			rd.markWords = append(rd.markWords, word)
		}
		out = append(out, rd)
	}
	return out
}

func lastEventTS(t *testing.T, evs []journal.Event) time.Time {
	t.Helper()
	last, err := time.Parse(time.RFC3339, evs[len(evs)-1].TS)
	if err != nil {
		t.Fatalf("the newest journal row carries the time %q: %v", evs[len(evs)-1].TS, err)
	}
	return last
}

// AC1 + AC2: every bar is drawn from the run's own journal rows — it starts
// at the run's first row, ends at the row that ended it (or reaches now for
// a live run), and the halts and the decisions that lifted them sit on it as
// marks at their own instants, wearing the page's plain-language words.
func TestTheTimelineDrawsBarsFromTheJournalEvents(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := timelineRulesFor(t, js)
	c := seedTimelineChief(t)
	ref := time.Now()
	readings := readTimeline(t, rules, c, ref)
	if len(readings) != 5 {
		t.Fatalf("the timeline reads %d lanes, want the fixture's 5 runs", len(readings))
	}
	byID := map[string]timelineReading{}
	for _, rd := range readings {
		byID[rd.row.RunID] = rd
	}

	// The bar's span: live runs reach now, past their newest row; the ended
	// runs end on their own end-kind row, never on now.
	for _, check := range []struct {
		runID string
		live  bool
	}{
		{"cdt-704-live-run", true},
		{"cdt-704-gate-run", false},
		{"cdt-704-stopped-run", false},
		{"cdt-704-done-run", false},
		{"cdt-704-failed-run", false},
	} {
		rd, ok := byID[check.runID]
		if !ok {
			t.Fatalf("the board serves no %s lane", check.runID)
		}
		if rd.live != check.live {
			t.Errorf("the %s lane reads live=%v, want %v (the board's own working set)",
				check.runID, rd.live, check.live)
		}
		if rd.end.Before(rd.start) {
			t.Errorf("the %s bar ends before it starts", check.runID)
		}
		last := lastEventTS(t, rd.evs)
		if check.live {
			if !rd.end.After(last) {
				t.Errorf("the live %s bar ends at %s, want it drawn to now (past %s)",
					check.runID, rd.end.Format(time.RFC3339), last.Format(time.RFC3339))
			}
			continue
		}
		if !rd.end.Equal(last) {
			t.Errorf("the %s bar ends at %s, want the run's own end row at %s",
				check.runID, rd.end.Format(time.RFC3339), last.Format(time.RFC3339))
		}
	}

	// AC2: the gate run carries its halt and the decision that lifted it, as
	// marks at their own journal instants.
	gate := byID["cdt-704-gate-run"]
	var haltTS, resumeTS time.Time
	for _, ev := range gate.evs {
		switch ev.Kind {
		case journal.KindRunHalted:
			haltTS, _ = time.Parse(time.RFC3339, ev.TS)
		case journal.KindRunResumed:
			resumeTS, _ = time.Parse(time.RFC3339, ev.TS)
		}
	}
	if len(gate.markTS) != 2 {
		t.Fatalf("the gate run carries %d marks, want its halt and the decision that lifted it",
			len(gate.markTS))
	}
	if !gate.markTS[0].Equal(haltTS) || !gate.markTS[1].Equal(resumeTS) {
		t.Errorf("the gate run's marks sit at (%s, %s), want its halt and resume rows (%s, %s)",
			gate.markTS[0].Format(time.RFC3339), gate.markTS[1].Format(time.RFC3339),
			haltTS.Format(time.RFC3339), resumeTS.Format(time.RFC3339))
	}
	if gate.markWords[0] != rules.inbox.readings[runmachine.ReasonStalled] {
		t.Errorf("the halt mark reads %q, want the page's own stall reading",
			gate.markWords[0])
	}
	if gate.markWords[1] != rules.resumeWord {
		t.Errorf("the decision mark reads %q, want the page's own resume word",
			gate.markWords[1])
	}
	// A run the operator stopped carries its halt as a mark; a plain live run
	// carries none.
	stopped := byID["cdt-704-stopped-run"]
	if len(stopped.markTS) != 1 || !stopped.markTS[0].Equal(lastEventTS(t, stopped.evs)) {
		t.Errorf("the stopped run carries %d marks, want its halt row's one", len(stopped.markTS))
	}
	if stopped.markWords[0] != rules.inbox.readings[runmachine.ReasonOperatorHalt] {
		t.Errorf("the stopped mark reads %q, want the page's own stopped reading",
			stopped.markWords[0])
	}
	if len(byID["cdt-704-live-run"].markTS) != 0 {
		t.Error("a plain live run carries a mark: the marks are the halts and the decisions")
	}
	// No mark wears a reason code or a placeholder (the C2 rule).
	for _, rd := range readings {
		for _, w := range rd.markWords {
			if strings.ContainsAny(w, "_?") {
				t.Errorf("the %s lane marks a mark with the machine text %q", rd.row.RunID, w)
			}
		}
	}

	// The bars ride the page's own rules: one shared window, the board's
	// plain-language state word on the bar, and no second live rule.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTimeline\(rows\) \{.*timelineWindow\(.*timelineLane\(`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineBar\(r, evs, win, now\) \{.*timelinePct\(end, win\) - left`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineLane\(r, evs, win, now\) \{.*boardStateText\(r\).*timelineMarks\(evs, win\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineStartEnd\(r, evs, now\) \{.*WORKING_STATES\.includes\(runStateKey\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineMarks\(evs, win\) \{.*HALT_READINGS\[.*\|\| HALT_FALLBACK_READING`))
	// The marks and the bar ends are the journal's own instants: the timeline
	// reads the run's own events verb, the one the run detail reads.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"getJSON\\(`/v1/runs/\\$\\{encodeURIComponent\\(id\\)\\}/events\\`\\)"))
	// The lane's label facts are the run row's own: the subject line, the
	// host, the workflow — never a bare id and never a placeholder.
	lane := regexp.MustCompile(`(?s)function timelineLane\(r, evs, win, now\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if lane == nil {
		t.Fatal("app.js ships no timelineLane renderer")
	}
	for _, want := range []string{"inboxTitle(r)", `r.host || BOARD_NO_HOST`,
		`r.workflow || BOARD_NO_WORKFLOW`} {
		if !strings.Contains(lane[1], want) {
			t.Errorf("the lane draws no %s", want)
		}
	}
}

// The timeline view is built, not a placeholder: the artboard's layout — the
// label column shared by the axis and the lanes, the bars and their marks as
// pure CSS percentages of one shared window, the axis labels the page's own
// clock words — riding the shipped tokens, so both themes follow, and
// Timeline.dc.html's own purples stay in the mockup.
func TestTheTimelineIsBuiltOnTheArtboardLayout(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	timeline := regexp.MustCompile(`(?s)<section id="view-timeline".*?\n  </section>`).
		FindStringSubmatch(page)
	if timeline == nil {
		t.Fatal("index.html ships no timeline view section")
	}
	if strings.Contains(timeline[0], "Not built yet") {
		t.Error("the timeline view is still the C1 placeholder panel")
	}
	// The nav's contract is C1's: the section the nav's aria-controls names,
	// shipped closed.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<section id="view-timeline"[^>]*hidden[^>]*>`))
	if strings.Contains(timeline[0], "placeholder-view") {
		t.Error("the timeline view still rides the placeholder class")
	}
	// No placeholder remains anywhere: Chat (C7) was the last, and the
	// timeline view itself rides none.
	if n := strings.Count(page, `class="placeholder-view"`); n != 0 {
		t.Errorf("the page ships %d placeholder views, want none", n)
	}

	for _, sel := range []string{".timeline-view", ".timeline-head", "#timeline-count",
		".timeline-layout", ".timeline-frame", ".timeline-grid", ".timeline-axis",
		".timeline-lane", ".timeline-run", ".timeline-track", ".timeline-strip",
		".timeline-bar", ".timeline-mark", ".timeline-quiet"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the timeline view", sel)
		}
	}
	// The artboard's layout: the axis and the lanes share one label column,
	// and the bar and its marks are positioned on the track.
	for _, sel := range []string{".timeline-axis", ".timeline-lane"} {
		if !strings.Contains(cssBlock(t, css, sel), "grid-template-columns") {
			t.Errorf("%s ships no two-column grid: the artboard's label column is absent", sel)
		}
	}
	if !strings.Contains(cssBlock(t, css, ".timeline-track"), "position: relative") {
		t.Error(".timeline-track is not the positioning box the bar and marks ride")
	}
	if !strings.Contains(cssBlock(t, css, ".timeline-mark"), "position: absolute") {
		t.Error(".timeline-mark is not positioned at its own journal instant")
	}
	if !strings.Contains(cssBlock(t, css, ".timeline-strip"), "var(--st") {
		t.Error(".timeline-strip takes no --st token: the bar cannot carry the state color")
	}
	for _, sel := range []string{".timeline-frame", ".timeline-axis", ".timeline-strip"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "var(--panel") && !strings.Contains(block, "var(--border") {
			t.Errorf("%s names no panel token: the timeline is unreadable in the dark theme", sel)
		}
	}
	// The frame scrolls the artboard's wide window; the page hides no overflow.
	if !strings.Contains(cssBlock(t, css, ".timeline-frame"), "overflow-x: auto") {
		t.Error(".timeline-frame does not scroll the artboard's wide window")
	}
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".timeline-frame") {
		t.Error("the narrow page leaves the timeline frame no room of its own")
	}
	// The axis labels are the page's own clock words, composed from the
	// date's own parts — no cell prints the journal's raw ISO row (the C2
	// rule), and the axis is the artboard's six hour lines.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineMoment\(ms, withDay\) \{.*getHours\(\).*getMinutes\(\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineMoment\(ms, withDay\) \{.*MONTH_WORDS\[d\.getMonth\(\)\]`))
	if strings.Contains(js, "toISOString(") {
		t.Error("app.js composes an ISO string: the axis cells speak the page's own clock words")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(`const TIMELINE_TICKS = 6;`))

	// CDT-715-C4 P2-1/P3-2: the bar's type is the artboard's literal pair —
	// 11.5px/500 — pinned on the rule the checker reads (the data-conf
	// selector), because the measured font-size rides the ±2 px group.
	barType := cssBlock(t, css, `body[data-view="timeline"] [data-conf="timeline-bar"]`)
	if !strings.Contains(barType, "font-size: 11.5px") || !strings.Contains(barType, "font-weight: 500") {
		t.Error("the timeline bar lost the artboard's 11.5px/500 type")
	}

	// The Timeline artboard's palette is the view's own (CDT-715-C2): the
	// scope carries Timeline.dc.html's white, ink, purple, rules, and greys.
	// The running bar's tint landed as a --bar-* token with CDT-715-C4; the
	// axis borders and the step fills name shipped tokens, so their mockup
	// literals stay out of the sheet.
	timelineScope := cssBlock(t, css, `body[data-view="timeline"]`)
	for _, want := range []string{"--bg: #FFFFFF", "--text: #1D1A2B",
		"--accent: #5B3FD6", "--accent-hover: #3F27A8", "--panel: #FFFFFF",
		"--panel2: #F3F1F9", "--border: #ECEAF3", "--muted: #5F5A74",
		"--sub: #475467", "--faint: #5F5A74"} {
		if !strings.Contains(timelineScope, want) {
			t.Errorf("the timeline scope lacks %q: the Timeline artboard did not land", want)
		}
	}
	for _, banned := range []string{"#F1EFF6", "#7C5CF0"} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css carries the Timeline mockup value %s: no shipped token names it", banned)
		}
	}
}

// CDT-753-C6 ruling (1335dbf0, E2): the lane column starts where the artboard
// draws it, and the picked pane's verb row is the artboard's one row. The
// lane's 3 px transparent left rule pushed the whole lane column 3 px right
// (every bar's x with it), and the verb buttons rode the page's global button
// margin, which made the pane's head 38 px against the artboard's 34 and
// carried the step track 4 px down with it.
func TestTheTimelineLaneStartsWhereTheArtboardDrawsIt(t *testing.T) {
	css := webAsset(t, "style.css")

	lane := regexp.MustCompile(`(?s)body\[data-view="timeline"\] \.timeline-lane \{(.*?)\}`).
		FindStringSubmatch(css)
	if lane == nil {
		t.Fatal(`style.css ships no body[data-view="timeline"] .timeline-lane rule`)
	}
	if !strings.Contains(lane[1], "border-left: 0") {
		t.Error("the timeline lane keeps its 3 px left rule: the lane column starts right of the artboard's")
	}

	// The artboard's verb row is one 34 px row with no margin above it
	// (Timeline.dc.html:78-82): the pane's head is 34 px and the step track
	// starts at the artboard's y.
	act := regexp.MustCompile(`(?s)body\[data-view="timeline"\] \.timeline-pane-act \{(.*?)\}`).
		FindStringSubmatch(css)
	if act == nil {
		t.Fatal(`style.css ships no body[data-view="timeline"] .timeline-pane-act rule`)
	}
	for _, want := range []string{"height: 34px", "margin: 0"} {
		if !strings.Contains(act[1], want) {
			t.Errorf("the picked pane's verb button lacks %q: the head row leaves the artboard's 34 px", want)
		}
	}
}

// CDT-753-C6 (ruling 1335dbf0, class E3): the decision column's lines ride the
// artboard's own line boxes. The page's leading stretches the choice card's
// label and tag, the meta row's age, and the halt panel's label, and the whole
// stack lands 2.09 px low with a 2.39 px taller log box; an inbox row whose run
// carries no fact line loses the line's box entirely (69 px against the
// artboard's 84).
func TestTheTriageColumnRidesTheArtboardsLineBoxes(t *testing.T) {
	css := webAsset(t, "style.css")

	// A fact the run does not carry stays absent, and the line's box stays:
	// the row measures the artboard's 84 px either way (Triage.html:35).
	meta := cssBlock(t, css, `body[data-view="triage"] .inbox-meta`)
	if !strings.Contains(meta, "min-height: 15px") {
		t.Error(`style.css "body[data-view=\"triage\"] .inbox-meta" lacks "min-height: 15px": an empty fact line drops the row's box`)
	}

	// The meta row is the artboard's 12 px pair (Triage.html:65-67).
	age := cssBlock(t, css, `body[data-view="triage"] .decision-meta .muted`)
	if !strings.Contains(age, "font-size: 12px") {
		t.Error(`the decision meta row's age lacks "font-size: 12px": the row measures 17 px against the artboard's 16`)
	}

	// The choice card's label and tag take their own normal line box
	// (Triage.html:70-72) — the card is the artboard's 117.69 px.
	for _, sel := range []string{
		`body[data-view="triage"] .choice-label`,
		`body[data-view="triage"] .choice-tag`,
		`body[data-view="triage"] .why-label`,
	} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "line-height: normal") {
			t.Errorf("%s lacks \"line-height: normal\": the page's 1.3 leading stretches the artboard's line box", sel)
		}
	}
}

// CDT-753-C6 (ruling 1335dbf0, class E4): the Calm chip row sits on the
// artboard's own rhythm. The board's "Earlier today" head is a 13 px label at
// its own line box, its chip row gaps 12 px, and its chips carry no top margin;
// the page's .8rem label leading, 10 px row gap, and global button margin moved
// the row 9.69 px up over what the board's flow measures.
func TestTheCalmChipRowRidesTheArtboardsRhythm(t *testing.T) {
	css := webAsset(t, "style.css")

	head := cssBlock(t, css, `body[data-view="summary"] .summary-earlier h2`)
	for _, want := range []string{"font-size: 13px", "line-height: normal"} {
		if !strings.Contains(head, want) {
			t.Errorf(`the "Earlier today" head lacks %q: the artboard's 13 px label measures 16 px, not 18.55`, want)
		}
	}

	chips := cssBlock(t, css, `body[data-view="summary"] .summary-chips`)
	if !strings.Contains(chips, "gap: 12px") {
		t.Error(`the chip row lacks "gap: 12px": the artboard's chip rhythm is 12 px, so the second chip starts left`)
	}

	chip := cssBlock(t, css, `body[data-view="summary"] .summary-chip`)
	if !strings.Contains(chip, "margin-top: 0") {
		t.Error(`the chip keeps the page's global button margin-top: the artboard's chip sits flush under the head's 10 px gap`)
	}
}

// Ruling 1335dbf0 E6: the palette's foot is the artboard's last record — it
// follows the list's own 8 px pad with no margin of its own, on its own line
// box (Palette.dc.html's footer sits at margin 0, and the list's last row ends
// at the same y on both sides).
func TestThePaletteFootRidesTheArtboardsEdge(t *testing.T) {
	css := webAsset(t, "style.css")

	foot := cssBlock(t, css, `.palette-foot`)
	if !strings.Contains(foot, "margin-top: 0") {
		t.Error(`the palette foot keeps the page's global 2rem footer margin: the artboard's foot starts on the list's own pad (Palette.dc.html:66)`)
	}
	if !strings.Contains(foot, "line-height: normal") {
		t.Error(`the palette foot keeps the page's 1.45 leading: the artboard's 12 px hint line measures 15 px`)
	}
}

// Ruling 1335dbf0 E5: the drawer's column rides the artboard's stack
// (Main.dc.html:67-70) — a 16 px rhythm, the slug and title as one grouped
// head with the title's 4 px lead, and the fact grid at the artboard's
// 13 px/12 px lines. That lands the log box at y 247 (Main.html:113).
func TestTheBoardDrawerRidesTheArtboardsColumn(t *testing.T) {
	css := webAsset(t, "style.css")
	page := webAsset(t, "index.html")

	drawer := cssBlock(t, css, `body[data-view="board"] [data-conf="selected-run"]`)
	if !strings.Contains(drawer, "gap: 16px") {
		t.Error(`the drawer lacks "gap: 16px": the artboard's drawer column is a 16 px rhythm (Main.dc.html:67)`)
	}

	head := cssBlock(t, css, `.board-drawer-head`)
	for _, want := range []string{"display: flex", "flex-direction: column"} {
		if !strings.Contains(head, want) {
			t.Errorf(`the drawer head group lacks %q: the artboard draws the slug and the title as one record, so the column pays 2 gaps above the log, not 3`, want)
		}
	}
	if !strings.Contains(page, `<div class="board-drawer-head">`) {
		t.Error(`index.html keeps the slug and the title as two drawer records: the artboard wraps them in one head (Main.dc.html:68-71)`)
	}

	blead := cssBlock(t, css, `body[data-view="board"] .board-drawer-head`)
	if !strings.Contains(blead, "gap: 4px") {
		t.Error(`the drawer head lacks "gap: 4px": the artboard's head leads its title by 4 px (Main.dc.html:70)`)
	}

	slug := cssBlock(t, css, `body[data-view="board"] #board-drawer-slug`)
	if !strings.Contains(slug, "line-height: normal") {
		t.Error(`the drawer slug keeps the page's 1.45 leading: the artboard's 12 px mono line measures 16 px`)
	}

	title := cssBlock(t, css, `body[data-view="board"] #board-drawer-title`)
	if !strings.Contains(title, "line-height: normal") {
		t.Error(`the drawer title keeps the page's 1.3 leading: the artboard's 17 px title measures 20 px`)
	}

	facts := cssBlock(t, css, `body[data-view="board"] .board-drawer-facts`)
	for _, want := range []string{"font-size: 13px", "line-height: normal"} {
		if !strings.Contains(facts, want) {
			t.Errorf(`the fact grid lacks %q: the artboard's grid is 13 px on normal lines (Main.dc.html:72)`, want)
		}
	}

	fact := cssBlock(t, css, `body[data-view="board"] .board-drawer-facts dd`)
	if !strings.Contains(fact, "margin: 0") {
		t.Error(`the fact value keeps its 2 px lead: the artboard's value line sits flush under its label (Main.dc.html:73-76)`)
	}
	if !strings.Contains(fact, "font: 600 13px/normal") {
		t.Error(`the fact value is not the artboard's 13 px/normal semibold line`)
	}
}

// Ruling 1335dbf0 E7: the drawer answers the run the board highlights, and the
// highlighted row wears the artboard's own wash (#F5F7FF, Main.dc.html:110).
func TestTheHighlightedBoardRowWearsTheArtboardsWash(t *testing.T) {
	css := webAsset(t, "style.css")

	row := cssBlock(t, css, `body[data-view="board"] .board-row[data-selected="true"]`)
	if !strings.Contains(row, "background: #F5F7FF") {
		t.Error(`the highlighted board row wears the page's --accent-soft: the artboard's selected row is #F5F7FF (Main.dc.html:110)`)
	}
}

// AC3: a bar is the pick — it opens CDT-698-C4's board drawer in place, with
// no view change, docked into the timeline the pick came from.
func TestAClickOnTheTimelineOpensTheBoardDrawer(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	// The lane is the pick: a button that names the drawer it controls.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineLane\(r, evs, win, now\) \{.*el\("button", "timeline-lane"\).*lane\.type = "button"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineLane\(r, evs, win, now\) \{.*lane\.setAttribute\("aria-controls", "board-drawer"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("timeline-lanes"\)\.addEventListener\("click".*closest\("button\.timeline-lane"\).*openBoardDrawer`))
	handler := regexp.MustCompile(
		`(?s)\$\("timeline-lanes"\)\.addEventListener\("click", \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no timeline-lanes click handler")
	}
	for _, banned := range []string{"showView(", "gotoView(", "openDetail(", "postJSON("} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the timeline lane click path calls %s: the lane leaves the timeline", banned)
		}
	}

	// The drawer is C4's, docked into the view the pick came from (the C5
	// dock, re-read for the timeline): no second drawer, no second gate.
	if n := strings.Count(page, `id="board-drawer"`); n != 1 {
		t.Errorf("the page mounts the board drawer %d times, want the one drawer", n)
	}
	if !strings.Contains(page, `id="timeline-drawer-slot" class="drawer-slot"`) {
		t.Error("index.html mounts no drawer slot for the timeline")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function dockBoardDrawer\(\) \{.*timeline-drawer-slot.*kanban-drawer-slot.*board-drawer-slot`))
	for _, fn := range []string{"openBoardDrawer\\(runID\\)", "showView\\(view\\)"} {
		body := regexp.MustCompile(`(?s)function ` + fn + ` \{(.*?)\n\}`).FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s", fn)
		}
		if !strings.Contains(body[1], "dockBoardDrawer()") {
			t.Errorf("%s never docks the board drawer: the pick answers off screen", fn)
		}
	}

	// The view's verb opens the route form on the nav's own path.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("timeline-run-ticket"\)\.addEventListener\("click", \(\) => gotoView\("route"\)\);`))

	// The empty journal says so in words, on the board's own line.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTimeline\(rows\) \{.*BOARD_EMPTY`))
	for _, id := range []string{"timeline-count", "timeline-none", "timeline-run-ticket",
		"timeline-lanes", "timeline-axis"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s in the timeline view", id)
		}
	}
}

// --- CDT-698-C7: the Chat view (artboard 05, ChatFirst) --------------
// The chat is the page's one conversation: the thread every verb reports
// into, a composer whose message reaches a run through the corrections
// verb, and run cards that answer where the run lives. The proofs are the
// shipped bytes plus live corrections over the loopback handler — the
// thread quotes the Chief's own delivery answer or the Chief's verbatim
// refusal (C4's pattern).

// AC1: the thread and the composer follow ChatFirst.dc.html — the Chief's
// head over the page's one thread, and a composer whose run picker, message
// input, and Send row carry the artboard's pills. The Console's old chat
// section and its correction form are gone: the chat view is the page's
// chat surface, and no placeholder view remains.
func TestTheChatThreadAndComposerFollowTheArtboard(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	chat := regexp.MustCompile(`(?s)<section id="view-chat".*?\n  </section>`).
		FindStringSubmatch(page)
	if chat == nil {
		t.Fatal("index.html ships no chat view section")
	}
	if strings.Contains(chat[0], "Not built yet") {
		t.Error("the chat view is still the C1 placeholder panel")
	}
	if strings.Contains(chat[0], "placeholder-view") {
		t.Error("the chat view still rides the placeholder class")
	}
	// The nav's contract is C1's: the section the nav's aria-controls names,
	// shipped closed.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<section id="view-chat"[^>]*hidden[^>]*>`))

	// The artboard's head: the Chief's avatar over its name and the
	// one-line brief.
	for _, want := range []string{
		`class="chat-avatar"`, `<h2>Chief</h2>`, `class="chat-sub"`,
		`<ol id="thread" class="chat-thread"`,
	} {
		if !strings.Contains(chat[0], want) {
			t.Errorf("the chat view ships no %s", want)
		}
	}
	// The composer: the artboard's four starts, the run picker, the message
	// input, and Send. The picker keeps its id and its picker role; the
	// aside's cards own the run-list-item role (CDT-715-C6c r6/r11).
	for _, want := range []string{
		`<form id="chat-composer"`, `<select id="chat-run">`,
		`id="chat-message"`, `type="submit"`, `Run a ticket`,
		`Report a defect`, `New idea`, `Plan an epic`,
	} {
		if !strings.Contains(chat[0], want) {
			t.Errorf("the chat composer ships no %s", want)
		}
	}

	// The composer posts the page's one corrections verb, and its pills
	// open the route form on the nav's own path.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("chat-composer"\)\.addEventListener\("submit", async \(ev\) => \{(.*?)\n\}\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("chat-pills"\)\.addEventListener\("click".*gotoView\("route"\)`))

	// The composer's run picker wears the page's own words — the board's
	// plain-language reading, never a journal token (the C2 rule).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatPickerLabel\(r\) \{.*boardStateText\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function syncRunPickers\(rows\) \{.*"chat-run"`))

	// The old surface is gone from the page and the script.
	if strings.Contains(page, `<section id="chat">`) {
		t.Error("the Console still ships the old chat section")
	}
	for _, gone := range []string{"correction-form", "correction-run",
		"correction-message"} {
		if strings.Contains(page, gone) || strings.Contains(js, gone) {
			t.Errorf("the page or the script still carries the old correction surface %s", gone)
		}
	}
	if n := strings.Count(page, `class="placeholder-view"`); n != 0 {
		t.Errorf("the page ships %d placeholder views, want none", n)
	}

	for _, sel := range []string{".chat-view", ".chat-head", ".chat-avatar",
		".chat-thread", ".chat-composer", ".chat-pills", ".chat-pill",
		".chat-entry", ".chat-run-card", ".chat-card-open"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the chat view", sel)
		}
	}
	// The artboard's bubbles: the operator's words right-aligned in the dark
	// ink bubble, the Chief's left-aligned on the panel, each wearing the
	// artboard's asymmetric radius, every color a shipped token so both
	// themes follow.
	if !strings.Contains(cssBlock(t, css, ".chat-thread li.you"), "var(--out-bg") {
		t.Error(".chat-thread li.you takes no --out token: the dark ink bubble is absent")
	}
	if !strings.Contains(cssBlock(t, css, ".chat-thread li.you"), "16px 16px 4px 16px") {
		t.Error("the you bubble lacks the artboard's radius")
	}
	if !strings.Contains(cssBlock(t, css, ".chat-thread li.chief"), "var(--panel") {
		t.Error(".chat-thread li.chief takes no panel token: unreadable in the dark theme")
	}
	if !strings.Contains(cssBlock(t, css, ".chat-thread li"), "16px 16px 16px 4px") {
		t.Error("the thread bubble lacks the artboard's radius")
	}
	if !strings.Contains(cssBlock(t, css, ".chat-avatar"), "var(--") {
		t.Error(".chat-avatar names no token: the head cannot follow the themes")
	}
	// 375 px: the bubbles follow the narrow page.
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".chat-thread") {
		t.Error("the narrow page leaves the thread bubbles wide: 375 px overflows")
	}

	// The ChatFirst artboard's palette is the view's own (CDT-715-C2): the
	// scope carries its whole sheet — pale green, ink, blue, rules, and the
	// two secondary inks — so no ChatFirst value stays banned (r8).
	chatScope := cssBlock(t, css, `body[data-view="chat"]`)
	for _, want := range []string{"--bg: #F4F5F2", "--text: #1F2420",
		"--accent: #2563A8", "--accent-hover: #174A80", "--panel: #FFFFFF",
		"--panel2: #EEF0EB", "--border: #E3E5DF", "--border2: #D7DAD2",
		"--muted: #5D635B", "--sub: #3A4038"} {
		if !strings.Contains(chatScope, want) {
			t.Errorf("the chat scope lacks %q: the ChatFirst artboard did not land", want)
		}
	}
}

// CDT-753-C6 ruling (R5, CDT-759 comment 89ce7d3b): the thread's rows are the
// journal's. The page reads GET /v1/chat — the rows the operator's screen
// shows, in that order — and renders every row through its own say() path, so
// the seeded notice lands at its chronological position among them. chiefd
// proper serves no /v1/chat (the thread is the page's own session), so a page
// against the real server keeps the seed the board rows give it. No word of
// the thread lives in the page's code.
func TestTheChatThreadRendersTheJournaledRowsInTheirOrder(t *testing.T) {
	js := webAsset(t, "app.js")

	seed := regexp.MustCompile(`(?s)async function seedChatView\(\) \{(.*?)\n\}\n`).
		FindStringSubmatch(js)
	if seed == nil {
		t.Fatal("app.js ships no async seedChatView() that reads the journal thread")
	}
	body := seed[1]

	// The rows are a journal read, and the seed runs once per page load. The
	// read carries its own fallback: chiefd proper serves no /v1/chat.
	mustMatch(t, "app.js", body, regexp.MustCompile(`getJSON\("/v1/chat"\)`))
	if !strings.Contains(body, `getJSON("/v1/chat").catch(() => null)`) {
		t.Error("the thread read carries no fallback: chiefd proper serves no /v1/chat")
	}
	if !strings.Contains(body, "if (chatSeeded || !runs.length) return;") {
		t.Error("the chat seed no longer runs once per page load")
	}

	// Every row renders through say(): the operator's words in the operator's
	// bubble, the Chief's in the Chief's. The notice row is the urgency head,
	// built from the board's own rows, and it lands at its own position.
	mustMatch(t, "app.js", body, regexp.MustCompile(
		`say\(m\.author === "operator" \? "you" : "chief", m\.text\)`))
	mustMatch(t, "app.js", body, regexp.MustCompile(
		`if \(m\.kind === "notice"\) \{ sayNotice\(\); continue; \}`))
	mustMatch(t, "app.js", body, regexp.MustCompile(
		`const sayNotice = \(\) => noticeCard\(head\);`))

	// The real server serves no /v1/chat: the page keeps the board's seed —
	// the urgency head's notice, then the newest terminal reading.
	mustMatch(t, "app.js", body, regexp.MustCompile(
		`(?s)if \(!rows\.length\) \{\s*sayNotice\(\);.*boardStateText\(done\).*\n  \}`))

	// Fabrication guard: the thread's words are the journal's, never the
	// page's.
	for _, words := range []string{"Queued CDT-670", "shipped as v2.2.4",
		"Ship as a patch", "One retry is left"} {
		if strings.Contains(js, words) {
			t.Errorf("app.js quotes the fixture's thread text %q", words)
		}
	}
}

// CDT-753-C6 ruling (1335dbf0, E1 + E8): the artboard's bubbles are
// label-less boxes (ChatFirst.html:27 — a right-aligned dark box over a
// left-aligned pale one, no author row inside either). The page carries the
// author the way the artboard does: the bubble's own alignment, plus an
// aria-label that names the author for the reader that cannot see it. E8: the
// operator's bubble wears the artboard's #fff ink on its own token, and its
// leading is the artboard's normal — the box measures the artboard's 37 px.
func TestTheChatBubbleCarriesItsAuthorByAlignmentAndLabel(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	say := regexp.MustCompile(`(?s)function say\(who, text\) \{(.*?)\n\}\n`).
		FindStringSubmatch(js)
	if say == nil {
		t.Fatal("app.js ships no say() that builds a thread bubble")
	}
	body := say[1]

	// The author reaches the bubble two ways: the alignment class and the
	// a11y label. A label line inside the box is neither.
	mustMatch(t, "app.js", body, regexp.MustCompile(
		`el\("li", who === "you" \? "you" : "chief"\)`))
	mustMatch(t, "app.js", body, regexp.MustCompile(
		`setAttribute\("aria-label", who === "you" \? "You" : "Chief"\)`))
	if strings.Contains(body, `"who"`) {
		t.Error(`say() writes the author-label line the artboard draws no box for`)
	}
	if regexp.MustCompile(`\.chat-thread li \.who`).MatchString(css) {
		t.Error("style.css still styles the author-label line the bubbles no longer carry")
	}

	// Alignment is the author's only visible mark, so the pair is pinned:
	// the operator's box sits at the line's end, the Chief's owns the line.
	if !strings.Contains(cssBlock(t, css, ".chat-thread li.you"), "align-self: flex-end") {
		t.Error("the operator's bubble is not right-aligned: the author has no visible mark")
	}
	if !strings.Contains(cssBlock(t, css, ".chat-thread li.chief"), "align-self: stretch") {
		t.Error("the Chief's bubble does not own the thread's line")
	}

	// The ChatFirst scope's own boxes: the artboard's white ink on its own
	// token (the C2 fallback-chain pattern), and the artboard's leading.
	scope := regexp.MustCompile(
		`(?s)body\[data-view="chat"\] \.chat-thread li\.you \{(.*?)\}`).FindStringSubmatch(css)
	if scope == nil {
		t.Fatal(`style.css ships no body[data-view="chat"] .chat-thread li.you rule`)
	}
	for _, want := range []string{
		"color: var(--bubble-you-ink, var(--out-ink))",
		"line-height: normal",
	} {
		if !strings.Contains(scope[1], want) {
			t.Errorf("the chat view's operator bubble lacks %q", want)
		}
	}
	tok := regexp.MustCompile(`(?s)body\[data-view="chat"\] \{\s*--bubble-you: #1F2420;(.*?)\}`).
		FindStringSubmatch(css)
	if tok == nil || !strings.Contains(tok[1], "--bubble-you-ink: #fff") {
		t.Error("the chat scope declares no --bubble-you-ink: #fff token")
	}
	// The artboard's Chief bubble is a fill, not a box with a rule. The
	// notice card keeps its own rule: it is the artboard's bordered card.
	chief := regexp.MustCompile(
		`(?s)body\[data-view="chat"\] \.chat-thread li\.chief\[data-conf="chat-message"\] \{(.*?)\}`).
		FindStringSubmatch(css)
	if chief == nil || !strings.Contains(chief[1], "border: 0") {
		t.Error(`the Chief's bubble keeps the border the artboard does not draw`)
	}
}

// CDT-753-C6 ruling 3e92aabf, class E1: the notice is the artboard's 3-part
// card (ChatFirst.dc.html:26-31) — the head (state dot, title, age), the
// narrative, and the verb row — on the artboard's unfilled bordered box. Every
// word is a reading the page already prints, and the card reads no new API.
func TestTheChatNoticeIsTheBoardsThreePartCard(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	card := regexp.MustCompile(`(?s)function noticeCard\(r\) \{(.*?)\n\}\n`).FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no noticeCard() renderer")
	}
	for _, want := range []string{
		`el("li", "chief notice-card")`,
		`setAttribute("aria-label", "Chief")`,
		`conf(card, 'data-conf="notice-card"')`,
		`el("div", "notice-head")`,
		`dot.dataset.state = runStateKey(r)`,
		`el("strong", "notice-title", inboxTitle(r))`,
		`el("span", "notice-age", fmtAge(r.last_heartbeat_ts) || "no time")`,
		`el("p", "notice-why", noticeNarrative(r))`,
		`el("div", "notice-verbs")`,
		`for (const a of allowedActionsFor(r))`,
		`chip.dataset.verb = a.verb`,
		`el("button", "notice-verb notice-open", "Open")`,
		`$("thread").appendChild(card)`,
	} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the notice card draws no %s", want)
		}
	}
	for _, banned := range []string{"getJSON(", "fetch(", "postJSON(", "postAction("} {
		if strings.Contains(card[1], banned) {
			t.Errorf("the notice card calls %s: the card renders the rows the page already holds", banned)
		}
	}

	narr := regexp.MustCompile(`(?s)function noticeNarrative\(r\) \{(.*?)\n\}\n`).
		FindStringSubmatch(js)
	if narr == nil {
		t.Fatal("app.js ships no noticeNarrative() rule")
	}
	for _, want := range []string{
		"decisionQuestion(r)",
		"retries left",
		"fmtAge(r.last_heartbeat_ts)",
		"runStateKey(r)"} {
		if !strings.Contains(narr[1], want) {
			t.Errorf("the notice narrative words no %s: the ask left the run's own reading", want)
		}
	}

	// The verbs ride the page's one verb path: an allowed action posts through
	// the shared call site and Open opens the run the card names.
	handler := regexp.MustCompile(
		`(?s)\$\("thread"\)\.addEventListener\("click", async \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal(`app.js ships no $("thread") click handler for the notice verbs`)
	}
	for _, want := range []string{
		`closest("button.notice-open")`,
		"openDetail(open.dataset.run)",
		`closest("button.notice-verb")`,
		"allowedActionsFor(r).find",
		"postChoiceAction(r, action)"} {
		if !strings.Contains(handler[1], want) {
			t.Errorf("the thread verb path does no %s", want)
		}
	}

	// The artboard's box: no fill, the head's 8 px row, the narrative on
	// 13.5px/1.5, the verbs on the artboard's 30 px pills.
	notice := cssBlock(t, css, `body[data-view="chat"] [data-conf="notice-card"]`)
	if !strings.Contains(notice, "background: transparent") {
		t.Error("the notice card keeps the bubble's fill: the artboard's card is an unfilled box")
	}
	head := cssBlock(t, css, `body[data-view="chat"] .notice-head`)
	for _, want := range []string{"display: flex", "gap: 8px", "align-items: center"} {
		if !strings.Contains(head, want) {
			t.Errorf("the notice head lacks %s", want)
		}
	}
	why := cssBlock(t, css, `body[data-view="chat"] .notice-why`)
	for _, want := range []string{"font-size: 13.5px", "line-height: 1.5", "margin: 0"} {
		if !strings.Contains(why, want) {
			t.Errorf("the notice narrative lacks %s: the card's second part leaves the artboard's line", want)
		}
	}
	verb := cssBlock(t, css, `body[data-view="chat"] .notice-verb`)
	for _, want := range []string{"height: 30px", "padding: 0 12px", "border-radius: 999px"} {
		if !strings.Contains(verb, want) {
			t.Errorf("the notice verb lacks %s", want)
		}
	}
}

// AC2: a message sent to a run rides POST /v1/runs/{run}/corrections, and
// the thread quotes the Chief's own answer — the delivery the verb queued,
// or the verbatim typed refusal. The composer posts the page's own body (a
// message, no host): the Chief derives the host itself, so a run whose
// start record names none is refused — the CDT-695 surface, shown and not
// fixed here.
func TestAChatCorrectionShowsDeliveredOrRefusedInTheThread(t *testing.T) {
	js := webAsset(t, "app.js")

	handler := regexp.MustCompile(
		`(?s)\$\("chat-composer"\)\.addEventListener\("submit", async \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no chat-composer submit handler")
	}
	// The page's one body: a message. The host is the Chief's derivation.
	mustMatch(t, "app.js", handler[1], regexp.MustCompile(
		"`/v1/runs/\\$\\{encodeURIComponent\\(runID\\)\\}/corrections`,\\s*\\{ message \\}\\)"))
	if strings.Contains(handler[1], "host") {
		t.Error("the composer posts a host: the Chief derives the host itself")
	}
	// The thread's delivered line quotes the API's own answer field.
	mustMatch(t, "app.js", handler[1], regexp.MustCompile(
		`Delivered for \$\{runID\} — \$\{res\.data\.delivered\}\.`))
	// The thread's refusal line is C4's verbatim pattern.
	mustMatch(t, "app.js", handler[1], regexp.MustCompile(
		`Refused \(\$\{res\.status\}\): \$\{res\.data\.error \|\|`))

	// Live: the Chief answers a correction on the one endpoint — a run whose
	// host it holds records the delivery, and a run without one is refused
	// with its typed reason for the thread to quote.
	t.Setenv(journal.EnvMROOT, t.TempDir())
	c := seedTimelineChief(t)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	// The agent's steer verb queues a delivery against the run's recorded
	// runner process, so the live run carries a pid record under the test's
	// own MROOT.
	pidDir := filepath.Join(os.Getenv(journal.EnvMROOT), ".claude", "runs", "agent")
	if err := os.MkdirAll(pidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pid := filepath.Join(pidDir, "cdt-704-live-run.pid")
	rec := fmt.Sprintf(`{"runner_pid":%d,"supervisor_pid":%d,"started_unix":%d}`,
		os.Getpid()+7, os.Getpid(), time.Now().Unix())
	if err := os.WriteFile(pid, []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}

	status, raw := postBody(t, srv, "/v1/runs/cdt-704-live-run/corrections",
		`{"message":"the tail says the suite failed — retry from the green step","host":"claude-code"}`)
	if status != http.StatusAccepted {
		t.Fatalf("POST corrections = %d %s, want 202 delivered", status, raw)
	}
	var reply struct {
		RunID     string `json:"run_id"`
		Delivered string `json:"delivered"`
	}
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.RunID != "cdt-704-live-run" || reply.Delivered == "" {
		t.Fatalf("the delivery answer carries run_id=%q delivered=%q, want both: the thread quotes them",
			reply.RunID, reply.Delivered)
	}
	steer, err := os.ReadFile(filepath.Join(pidDir, "cdt-704-live-run.steer"))
	if err != nil {
		t.Fatalf("the delivered correction queued no steer line: %v", err)
	}
	if !strings.Contains(string(steer), "retry from the green step") {
		t.Errorf("the steer line lost the message: %s", steer)
	}

	// The page's own body — a message, no host — on a run whose start record
	// names no host command: the Chief refuses, and the refusal carries its
	// typed reason verbatim.
	status, raw = postBody(t, srv, "/v1/runs/cdt-704-stopped-run/corrections",
		`{"message":"the tail says the suite failed"}`)
	if status != http.StatusNotFound {
		t.Fatalf("POST corrections on a run with no host record = %d %s, want 404", status, raw)
	}
	var refusal struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Error == "" {
		t.Error("the refusal carries no error text: the thread would quote nothing")
	}

	// An unknown run refuses by name.
	status, raw = postBody(t, srv, "/v1/runs/chat-nope/corrections", `{"message":"hello"}`)
	if status != http.StatusNotFound || !strings.Contains(raw, "chief: unknown run") {
		t.Errorf("POST corrections on an unknown run = %d %s, want 404 with the typed refusal",
			status, raw)
	}
}

// AC3: a run named in the thread answers where the run lives — its card
// opens C4's shared board drawer in the chat view's own slot, and the run
// page is one click beside it. One drawer, one gate: the file ships one
// openBoardDrawer, and the card adds none.
func TestAChatRunCardLinksTheDrawerAndTheRunPage(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	// The card is the thread's run answer: the ticket line over the run's
	// state in the page's own words (the C2 rule), opening the shared
	// drawer, with the run page one click beside it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatRunCard\(runID\) \{.*runs\.find.*boardStateText\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatRunCard\(runID\) \{.*aria-controls", "board-drawer"\).*openBoardDrawer\(r\.run_id\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatRunCard\(runID\) \{.*openDetail\(r\.run_id\)`))
	// The card rides the Chief's reply, never a bare message: the composer's
	// handler attaches it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("chat-composer"\)\.addEventListener\("submit".*chatRunCard\(runID\)`))

	// The drawer is C4's: the file ships one openBoardDrawer, and the chat
	// view gives it a slot of its own.
	if n := strings.Count(js, "function openBoardDrawer"); n != 1 {
		t.Errorf("app.js ships %d openBoardDrawer functions, want the one C4 drawer", n)
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function dockBoardDrawer\(\) \{.*"chat" \? \$\("chat-drawer-slot"\)`))
	if !strings.Contains(page, `id="chat-drawer-slot" class="drawer-slot"`) {
		t.Error("index.html mounts no drawer slot for the chat view")
	}
}

// --- CDT-698-C8: the command palette (artboard 07, Palette) ----------
// The palette is the page's one overlay, not a view: Ctrl+K (Cmd+K on a Mac
// keyboard) opens it over whatever view is up and Esc closes it (AC1).
// Typing filters its two groups — the tickets the journal serves (run a
// ticket) and the selected run's actions (AC2) — and the run verbs ride the
// board drawer's gate, never a second one. Enter on a ticket composes the
// route form's own POST /v1/route body with autopilot auto, and Shift+Enter
// opens the form with the ticket id filled in, so the operator chooses the
// host (AC3). Arrows move the selection and Tab stays trapped, so the
// palette is usable with the keyboard alone (AC4). The verb's full live
// cycle — route, start, stop, resume, retry — is the chief package's own
// e2e journey proof; this lane pins the body the page composes and the
// Chief's typed refusals over the loopback handler, with the parser seams
// planted at a fixture root so no run spawns.

// paletteParsers plants the two parser seams the ticket route execs —
// skills/autopilot/parse-flags.sh and skills/advisor/parse-flags.sh — at a
// fixture plugin root, both exiting code. The chief package's
// plantAutopilotParser is the pattern; the web lane plants its own because
// that helper is test-scoped to the chief package.
func paletteParsers(t *testing.T, code int) string {
	t.Helper()
	root := t.TempDir()
	for _, rel := range []string{"skills/autopilot/parse-flags.sh",
		"skills/advisor/parse-flags.sh"} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf("#!/usr/bin/env bash\nexit %d\n", code)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// AC1: the palette is an overlay over every view — shipped closed, opened
// by the shortcut with no view guard, closed by Esc before the run page or
// the drawer beneath it answer — and the nav gains no view for it.
func TestTheCommandPaletteIsAnOverlayNotAView(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The overlay ships closed and carries the artboard's dialog: the
	// search line with its esc key, the list, and the key footer.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<div id="palette-backdrop"[^>]*hidden[^>]*>`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<section id="palette"[^>]*role="dialog"[^>]*aria-modal="true"[^>]*aria-label="Command palette"`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<input id="palette-input".*?</label>\s*<div id="palette-list"`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<footer class="palette-foot">.*?<kbd>⏎</kbd> run with autopilot auto.*?<kbd>⇧</kbd><kbd>⏎</kbd> choose host`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<kbd>esc</kbd>.*?palette-foot.*?<kbd>↑</kbd> <kbd>↓</kbd> move`))

	// Not a view: no nav button, no VIEWS row, no showView touch. The
	// palette is C7's leftover surface — an overlay — and nothing more.
	if strings.Contains(page, `id="nav-palette"`) {
		t.Error("the nav ships a palette button: the palette is an overlay, not a view")
	}
	for _, name := range jsStringArray(t, js, `(?s)const VIEWS = \[(.*?)\];`) {
		if strings.Contains(name, "palette") {
			t.Errorf("the VIEWS table carries %q: the palette is an overlay, not a view", name)
		}
	}
	if show := regexp.MustCompile(`(?s)function showView\(view\) \{(.*?)\n\}`).
		FindStringSubmatch(js); show == nil || strings.Contains(show[1], "palette") {
		t.Error("showView touches the palette: the overlay must not ride the view switch")
	}

	// The shortcut opens it from every view: the keydown carries the Ctrl
	// and Cmd fold and no view guard.
	open := regexp.MustCompile(`(?s)document\.addEventListener\("keydown", \(ev\) => \{(.*?)\}\);`).
		FindAllStringSubmatch(js, -1)
	var shortcut string
	for _, h := range open {
		if strings.Contains(h[1], "openPalette()") {
			shortcut = h[1]
		}
	}
	if shortcut == "" {
		t.Fatal("app.js ships no keydown handler that opens the palette")
	}
	if !strings.Contains(shortcut, "ev.ctrlKey || ev.metaKey") ||
		!strings.Contains(shortcut, `ev.key !== "k"`) {
		t.Error("the palette shortcut does not fold Ctrl and Cmd (the Mac keyboard)")
	}
	if strings.Contains(shortcut, "dataset.view") {
		t.Error("the palette shortcut carries a view guard: it must open from every view")
	}
	// Esc closes the palette first, so the run page and the drawer beneath
	// it stay as they were.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(ev\.key !== "Escape"\) return;.*?if \(!\$\("palette-backdrop"\)\.hidden\) \{\s*closePalette\(\);.*?closeDetail\(\)`))

	// The stylesheet ships the overlay for both themes: the tokens own the
	// panel, the border, the ink, and the active entry.
	for _, sel := range []string{".palette-backdrop", ".palette-backdrop[hidden]",
		".palette", ".palette-search", ".palette-list", ".palette-group",
		".palette-group-head", ".palette-option", ".palette-active",
		".palette-hint", ".palette-foot", ".palette kbd"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the palette", sel)
		}
	}
	if block := cssBlock(t, css, ".palette"); !strings.Contains(block, "var(--panel)") ||
		!strings.Contains(block, "var(--border2)") {
		t.Error(".palette names no panel and border token: the overlay is unreadable in the dark theme")
	}
	if block := cssBlock(t, css, ".palette-option"); !strings.Contains(block, "var(--text)") {
		t.Error(".palette-option names no ink token")
	}
	if block := cssBlock(t, css, ".palette-active"); !strings.Contains(block, "var(--") {
		t.Error(".palette-active names no token: the selection cannot follow the themes")
	}
	if block := cssBlock(t, css, ".palette kbd"); !strings.Contains(block, "var(--mono)") {
		t.Error(".palette kbd names no mono token: the artboard's key chips ride the page's faces")
	}

	// The Palette artboard's palette is the overlay's own (CDT-715-C2, r8):
	// the backdrop scope carries the artboard's dark surfaces too, so the
	// dialog, its search field, and its key chips stay readable in the light
	// theme as well as the dark one. Its action-row chips and key-bg values
	// name no shipped token, so they stay out of the sheet, and the scrim's
	// own translucent background is untouched.
	paletteScope := cssBlock(t, css, `.palette-backdrop`)
	for _, want := range []string{"--bg: #16161A", "--text: #E4E4EA",
		"--accent: #A5B4FC", "--accent-hover: #C7D2FE", "--panel: #1E1E24",
		"--panel2: #2B2B45", "--border: #33333C", "--muted: #9C9CA8",
		"--sub: #D4D4DC", "--field: #1E1E24"} {
		if !strings.Contains(paletteScope, want) {
			t.Errorf("the palette scope lacks %q: the Palette artboard did not land", want)
		}
	}
	if !strings.Contains(css, "rgba(10, 10, 14, .55)") {
		t.Error("the palette scrim lost its translucent background: the overlay is opaque")
	}
	// CDT-715-C6 QA P3: the four action colours are out of this list — the
	// shipped --act-* tokens carry them in rgb() form, so a hex ban guarded
	// nothing. #8B8B96 returns: the artboard's group-head grey reads 4.06:1 on
	// the highlighted option row and no shipped token names it.
	for _, banned := range []string{"#2C2C34", "#2A2A31", "#202027", "#8B8B96"} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css carries the Palette mockup value %s: no shipped token names it", banned)
		}
	}
}

// AC2: typing filters the two groups, and both speak the page's own words —
// the tickets carry the board's plain-language state, the actions are the
// board drawer's gate plus the run page's two handoffs. The palette adds no
// gate and invents no verb.
func TestThePaletteFiltersTicketsAndTheGatedActions(t *testing.T) {
	js := webAsset(t, "app.js")

	// The tickets: one entry per ticket the journal serves — the freshest
	// attempt's facts — wearing the inbox's title and the board's
	// plain-language state. A run with no ticket rides its own run id.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function paletteTickets\(rows\) \{.*?r\.ticket \|\| r\.run_id.*?inboxTitle\(r\).*?boardStateText\(r\)`))
	// The actions: the gate's verbs first — allowedActionsFor, wearing the
	// decision cards' labels, the board drawer's own fold — then Steer and
	// the session output.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function paletteActions\(r\) \{.*?allowedActionsFor\(r\).*?CHOICES\.find\(\(x\) => x\.verb === a\.verb\)`))
	if steer := jsStringConst(t, js, `const PALETTE_STEER = "([^"]+)"`); steer != "Steer the session" {
		t.Errorf("the palette's steer entry reads %q, want the run page's own words", steer)
	}
	if out := jsStringConst(t, js, `const PALETTE_OUTPUT = "([^"]+)"`); out != "Open session output" {
		t.Errorf("the palette's output entry reads %q, want the output panel's own words", out)
	}
	// The actions' target is the page's own pick — the run page's, the
	// inbox's, the board drawer's — never a fourth selection.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function paletteRun\(\) \{.*?\[selectedRun, selectedDecision, boardPick\]`))
	// The filter reads the entry's own words, case-insensitively.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function paletteMatches\(entries, q\) \{.*?toLowerCase\(\)\.includes\(q\)`))
	// A highlighted entry runs through the shipped call sites: the gate's
	// verbs through postChoiceAction, the handoffs through the run page.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runPaletteEntry\(entry, shift\) \{.*?ACTIONS\.find\(\(a\) => a\.verb === entry\.kind\).*?postChoiceAction\(r, action\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runPaletteEntry\(entry, shift\) \{.*?openDetail\(r\.run_id\)`))
	// The gate's verbs wear the decision cards' labels — the same table the
	// C4 drawer reads, so no raw verb token reaches the list.
	gate := jsGateActions(t, js)
	labels := jsChoiceLabels(t, js)
	for _, a := range gate {
		if _, ok := labels[a.verb]; !ok {
			t.Errorf("the gate's %q verb carries no plain-language label", a.verb)
		}
	}
}

// AC3: Enter on a ticket composes the route form's own POST /v1/route body —
// kind ticket, autopilot auto, the host the form's select carries — and
// Shift+Enter opens the form with the ticket id filled in, so the operator
// chooses the host. Live: the Chief answers the composed body over the
// loopback handler, and every refusal it types (the flag parser's, the host
// matrix's, the id grammar's) lands before any run spawns, so the page can
// quote it verbatim.
func TestThePaletteEnterRunsTheTicketWithAutopilotAuto(t *testing.T) {
	js := webAsset(t, "app.js")

	// The body is the route form's own: the same endpoint and field names,
	// the autopilot token auto, and the host the form's select carries.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function routeFromPalette\(ticket\) \{.*?kind: TICKET_KIND, ticket_id: ticket,\s*autopilot: "auto", host: \$\("route-host"\)\.value`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function routeFromPalette\(ticket\) \{.*?postJSON\("/v1/route", body\)`))
	// The answer reports into the thread — the page's one conversation —
	// with the refusal verbatim, the C4 pattern.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function routeFromPalette\(ticket\) \{.*?Refused \(\$\{res\.status\}\): \$\{res\.data\.error \|\|`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function routeFromPalette\(ticket\) \{.*?refreshBoard\(\).*?openDetail\(r\.run_id\)`))
	// Shift+Enter hands the ticket to the route form: the id filled in, the
	// kind pinned to ticket, the host picker focused.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runPaletteEntry\(entry, shift\) \{.*?\$\("route-ticket"\)\.value = entry\.ticket.*?gotoView\("route"\).*?syncRouteForm\(\).*?\$\("route-host"\)\.focus\(\)`))

	// Live: the composed body reaches POST /v1/route and every refusal the
	// Chief types on it lands before any run spawns — no process, no store
	// write. The success path's full cycle (route, start, stop, resume,
	// retry) is the chief package's e2e journey proof.
	for _, tc := range []struct {
		name    string
		parsers int
		body    string
		wantIn  string
	}{
		{"the autopilot token rides the plugin's flag parser", 64,
			`{"kind":"ticket","ticket_id":"cdt-9999","autopilot":"nope","host":"claude-code"}`,
			"is not one of bare, auto, patch, minor, major, master"},
		{"the host rides the matrix", 0,
			`{"kind":"ticket","ticket_id":"cdt-9999","autopilot":"auto","host":"not-a-host"}`,
			"not-a-host"},
		{"the ticket id rides the grammar", 0,
			`{"kind":"ticket","ticket_id":"../escape","autopilot":"auto","host":"claude-code"}`,
			"must match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, c := fixtureChief(t, chief.WithPluginRoot(paletteParsers(t, tc.parsers)))
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)
			status, raw := postBody(t, srv, "/v1/route", tc.body)
			if status != http.StatusBadRequest {
				t.Fatalf("POST /v1/route = %d %s, want the typed 400 refusal", status, raw)
			}
			if !strings.Contains(raw, tc.wantIn) {
				t.Errorf("the refusal lost its typed reason: %s", raw)
			}
		})
	}
}

// AC4: the palette is usable with the keyboard alone — the arrows move the
// selection through both groups, Enter and Shift+Enter run it, Tab stays
// trapped on the palette's one tab stop, and focus returns where it came
// from when the palette closes.
func TestThePaletteIsKeyboardOnly(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The listbox wiring: the input owns the focus and names the active
	// option; the entries are options, not tab stops.
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<input id="palette-input"[^>]*role="combobox".*?aria-controls="palette-list"`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`<div id="palette-list"[^>]*role="listbox"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderPalette\(\) \{.*?aria-activedescendant`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function paletteOption\(entry, index\) \{.*?"role", "option".*?"aria-selected"`))
	// The arrows move the selection and wrap; Enter and Shift+Enter run it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)ArrowDown.*?movePaletteSelection\(1\).*?ArrowUp.*?movePaletteSelection\(-1\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function movePaletteSelection\(delta\) \{.*?\(paletteIndex \+ delta \+ paletteShown\.length\) % paletteShown\.length`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`runPaletteEntry\(paletteShown\[paletteIndex\], ev\.shiftKey\)`))
	// The trap: the palette's one tab stop is its input, so Tab stays put.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(\$\("palette-backdrop"\)\.hidden\) return;\s*if \(ev\.key === "Tab"\) \{\s*ev\.preventDefault\(\);`))
	// Focus: opening records where it came from and moves to the input;
	// closing hands it back.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function openPalette\(\) \{.*?paletteReturnFocus = document\.activeElement.*?\$\("palette-input"\)\.focus\(\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function closePalette\(\) \{.*?paletteReturnFocus\.focus\(\)`))

	// 375 px: the overlay follows the narrow page.
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".palette") {
		t.Error("the narrow page leaves the palette unstyled: 375 px overflows")
	}
}

// --- CDT-698-C9: the phone layout (artboard 08, Mobile) --------------
// At 390 px the home follows Mobile.dc.html: the "N need you" badge, the one
// run the operator owes a decision as a dark card carrying its two main
// actions, the run list, and the full-width Run-a-ticket verb. The lane ships
// no browser, so these proofs pin the shipped bytes: the markup order the
// artboard draws, the gate the card's verbs ride, and the CSS rules the phone
// applies. The page-level widths are proved structurally — every fixed width
// at or above the phone width sits inside a scroll container, so no view can
// push the page sideways. The operator's check on a real phone (AC3) is the
// browser pass over these pins, not a gate.

// phoneWidthPx is the artboard's phone: Mobile.dc.html draws at 390 px.
const phoneWidthPx = 390

// cssMediaBlock returns the body of one @media block from the shipped
// stylesheet, so a phone-width pin reads the rules the phone applies.
func cssMediaBlock(t *testing.T, css, query string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)@media ` + regexp.QuoteMeta(query) + ` \{(.*?)\n\}`).
		FindStringSubmatch(css)
	if m == nil {
		t.Fatalf("style.css ships no @media %s block", query)
	}
	return m[1]
}

// fixedWidth names one fixed CSS width the page ships: the selector, the
// property, and the value in px.
type fixedWidth struct {
	selector string
	property string
	px       float64
}

// cssFixedWidths returns every min-width and width declaration the stylesheet
// states in px or rem. Percentage, auto, and min()/calc() values are fluid
// and never match; max-width and border-width are not widths.
func cssFixedWidths(css string) []fixedWidth {
	var out []fixedWidth
	rule := regexp.MustCompile(`(?m)^([^\n{}]+) \{([^}]*)\}`)
	decl := regexp.MustCompile(`(^|[\s;])((?:min-)?width): *([0-9.]+)(px|rem)`)
	for _, r := range rule.FindAllStringSubmatch(css, -1) {
		for _, d := range decl.FindAllStringSubmatch(r[2], -1) {
			px, err := strconv.ParseFloat(d[3], 64)
			if err != nil {
				continue
			}
			if d[4] == "rem" {
				px *= 16
			}
			out = append(out, fixedWidth{
				selector: strings.TrimSpace(r[1]),
				property: d[2],
				px:       px,
			})
		}
	}
	return out
}

// cssRules returns every rule of a flat CSS block as a selector list and a
// declaration body, so a pin can name the exact selector a rule states.
func cssRules(block string) [][2]string {
	var out [][2]string
	for _, m := range regexp.MustCompile(`(?s)([^{}]+) \{([^}]*)\}`).FindAllStringSubmatch(block, -1) {
		out = append(out, [2]string{strings.Join(strings.Fields(m[1]), " "), m[2]})
	}
	return out
}

// cssRulesState reports whether a rule whose selector list names this exact
// selector states this declaration.
func cssRulesState(rules [][2]string, selector, decl string) bool {
	for _, r := range rules {
		for _, sel := range strings.Split(r[0], ",") {
			if strings.TrimSpace(sel) == selector && strings.Contains(r[1], decl) {
				return true
			}
		}
	}
	return false
}

// AC1: at 390 px the home is the artboard — the badge, the top run the
// operator owes as a dark card with its two main actions, the run list, and
// the full-width Run-a-ticket verb. The card's verbs ride the shipped gate
// (allowedActionsFor) and the shared post (postChoiceAction): the phone
// layout adds no gate and invents no verb.
func TestTheHomeAtPhoneWidthIsTheMobileArtboard(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The artboard's order in the home, in this order: the badge in the
	// header, the dark card above the list, the list, the run verb.
	homeEnd := strings.Index(page, `<section id="route-view"`)
	if homeEnd < 0 {
		t.Fatal(`index.html ships no <section id="route-view"> — the home boundary is unpinned`)
	}
	home := page[:homeEnd]
	for _, want := range []string{
		`id="mobile-badge"`, `id="mobile-top"`, `id="mobile-refusal"`,
		`id="inbox-list"`, `<button id="mobile-run-ticket" type="button"`,
	} {
		if !strings.Contains(home, want) {
			t.Errorf("the home view ships no %s: the phone layout did not land", want)
		}
	}
	order := []string{`id="mobile-badge"`, `id="mobile-top"`, `id="inbox-list"`,
		`id="mobile-run-ticket"`}
	for i := 1; i < len(order); i++ {
		if strings.Index(home, order[i-1]) > strings.Index(home, order[i]) {
			t.Errorf("the phone home mounts %s after %s: Mobile.dc.html draws badge, card, list, verb",
				order[i], order[i-1])
		}
	}
	mustMatch(t, "index.html", home, regexp.MustCompile(
		`(?s)<header class="inbox-head">.*?id="mobile-badge".*?id="inbox-note"`))
	mustMatch(t, "index.html", home, regexp.MustCompile(
		`(?s)<div id="mobile-top"[^>]*hidden[^>]*>.*id="mobile-top-state".*id="mobile-top-title".*id="mobile-top-why".*id="mobile-top-actions".*id="mobile-top-more".*</div>\s*<p id="mobile-refusal"[^>]*role="status"[^>]*hidden[^>]*></p>\s*<div id="inbox-list"`))
	mustMatch(t, "index.html", home, regexp.MustCompile(
		`<button id="mobile-run-ticket" type="button" class="primary mobile-only">Run a ticket</button>`))

	// The badge counts the runs the inbox marks: the one needs-you guard,
	// spoken in the artboard's form.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"(?s)function mobileBadgeText\\(n\\) \\{.*return `\\$\\{n\\} need you`;"))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*\$\("mobile-badge"\)\.textContent = mobileBadgeText\(waiting\.length\);`))

	// The card answers the run the decision pane answers: the inbox's own
	// order, the inbox's own needs-you guard, the operator's pick first.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function mobileTopRun\(rows\) \{.*inboxRows\(rows\)\.filter\(waitsOnOperator\).*selectedDecision`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`const MOBILE_TOP_ACTIONS = 2;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function mobileTopActions\(r\) \{.*allowedActionsFor\(r\)\.slice\(0, MOBILE_TOP_ACTIONS\).*CHOICES\.find`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderMobileTop\(rows\) \{.*mobileTopRun\(rows\).*\$\("mobile-top"\)\.hidden = true`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDecision\(rows\) \{.*renderMobileTop\(rows\);`))
	// The card's plain words are the pane's own, not a second copy.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function mobileTopCard\(r\) \{.*inboxTitle\(r\).*decisionQuestion\(r\).*fmtAge\(`))

	// The two verbs post through the shared call site, and the card opens the
	// run page for everything the phone layout folds away. No new gate, no
	// new endpoint, no second verb table.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("mobile-top"\)\.addEventListener\("click", async \(ev\) => \{.*allowedActionsFor\(r\).*postChoiceAction\(r, action\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("mobile-top-more"\)\.addEventListener\("click", \(\) => \{.*mobileTopRun\(runs\).*openDetail\(r\.run_id\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function showMobileRefusal\(message\) \{.*\$\("mobile-refusal"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function postChoiceAction\(r, action\) \{.*hideMobileRefusal\(\);.*showMobileRefusal\(message\)`))
	for _, name := range []string{"mobileTopCard", "mobileTopActions", "renderMobileTop"} {
		body := regexp.MustCompile(`(?s)function ` + name + `\(r?o?w?s?\) \{(.*?)\n\}`).
			FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s function", name)
		}
		for _, banned := range []string{"postJSON(", "ACTIONS.filter", "fetch("} {
			if strings.Contains(body[1], banned) {
				t.Errorf("%s carries %s: the phone card must reuse the shipped gate and post", name, banned)
			}
		}
	}

	// The view's verb opens the route form on the nav's own path.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?m)^\$\("mobile-run-ticket"\)\.addEventListener\("click", \(\) => gotoView\("route"\)\);$`))

	// The phone parts ride the page's own fold: hidden on every wider page,
	// shown only at the artboard's width, and a closed box stays closed.
	mustMatch(t, "style.css", css, regexp.MustCompile(`(?m)^\.mobile-only \{ display: none; \}$`))
	mustMatch(t, "style.css", css, regexp.MustCompile(`(?m)^\.mobile-only\[hidden\] \{ display: none; \}$`))
	if strings.Index(css, ".mobile-only[hidden] { display: none; }") <
		strings.Index(css, "[hidden] { display: none; }") {
		t.Error("the mobile fold sits before the page's [hidden] rule: the box can open itself")
	}
	phone := cssMediaBlock(t, css, "(max-width: 390px)")
	for _, want := range []string{".mobile-only { display: flex; }",
		"#inbox-count, #inbox-note { display: none; }",
		".decision { display: none; }",
		"#mobile-run-ticket { width: 100%; min-height: 48px; margin: 0; }"} {
		if !strings.Contains(phone, want) {
			t.Errorf("the 390 px block lacks %s: the artboard home did not land", want)
		}
	}

	// The shipped tokens own the card and the badge: the page stays light by
	// default, the card is the shipped dark panel, and its two actions are
	// the artboard's pair — the first filled, the second on the panel.
	badge := cssBlock(t, css, ".mobile-badge")
	for _, want := range []string{"var(--badge-bg)", "var(--badge-ink)", "border-radius: 999px"} {
		if !strings.Contains(badge, want) {
			t.Errorf(".mobile-badge lacks %s: the badge cannot follow the shipped themes", want)
		}
	}
	card := cssBlock(t, css, ".mobile-top")
	for _, want := range []string{"background: var(--out-bg)", "color: var(--out-ink)",
		"border-radius: 20px", "flex-direction: column"} {
		if !strings.Contains(card, want) {
			t.Errorf(".mobile-top lacks %s: the artboard's dark card is not the shipped dark panel", want)
		}
	}
	actions := cssBlock(t, css, ".mobile-top-actions")
	for _, want := range []string{"display: grid", "grid-template-columns: repeat(2, minmax(0, 1fr))"} {
		if !strings.Contains(actions, want) {
			t.Errorf(".mobile-top-actions lacks %s: the two main actions are not the artboard's pair", want)
		}
	}
	if filled := cssBlock(t, css, ".mobile-top-act.primary"); !strings.Contains(filled, "var(--panel)") ||
		!strings.Contains(filled, "var(--text)") {
		t.Error(".mobile-top-act.primary names no panel and ink token: the first verb is unreadable on the dark card")
	}

	// The Mobile artboard's palette is the phone's own (CDT-715-C2, r8): the
	// summary scope narrowed by data-screen carries its cool grey, ink,
	// indigo, cards, and greys. The screen rides the body from app.js on the
	// sheet's own 620 px boundary, which is what separates it from the Calm
	// scope. Its badge and state colours name no shipped token, so they stay
	// out of the sheet.
	mobileScope := cssBlock(t, css, `body[data-view="summary"][data-screen="mobile"]`)
	for _, want := range []string{"--bg: #F5F5F7", "--text: #111114",
		"--accent: #4F46E5", "--accent-hover: #3730A3", "--panel: #FFFFFF",
		"--panel2: #F5F5F7", "--border: #D4D4D8", "--muted: #6B6B76"} {
		if !strings.Contains(mobileScope, want) {
			t.Errorf("the mobile summary scope lacks %q: the Mobile artboard did not land", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function syncScreen\(\) \{.*document\.body\.dataset\.screen.*`+
			`window\.matchMedia\("\(\s*max-width: 620px\)"\)\.matches \? "mobile" : "desktop"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`syncScreen\(\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`window\.addEventListener\("resize", syncScreen\);`))
	// CDT-715-C6 lands the artboard's dot palette as mobile-scope --dot-*
	// tokens, so its amber, red, and green are token-named and off the ban
	// list. The badge's and the hero stop verb's mockup values stay banned:
	// no shipped token names them.
	for _, banned := range []string{"#FEE2E2", "#991B1B", "#27272A"} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css carries the Mobile mockup value %s: no shipped token names it", banned)
		}
	}
}

// AC2: every view works at 390 px. Tap targets reach 44 px, and no view can
// force the page to scroll sideways — the fixed widths the sheet states are
// proved one by one: the two wider than the phone live inside their own scroll
// container, and the one equal to the phone is the phone's own artboard frame.
func TestEveryViewFitsThePhoneWidth(t *testing.T) {
	css := webAsset(t, "style.css")

	if strings.Index(css, "@media (max-width: 390px)") < strings.Index(css, "@media (max-width: 620px)") {
		t.Error("the 390 px block sits before the 620 px block: the phone rules lose the cascade")
	}
	phone := cssMediaBlock(t, css, "(max-width: 390px)")

	// Every control the views ship reaches 44 px on the phone: the nav, the
	// inbox row, the board row, the kanban card, the timeline lane, the
	// summary chip, the palette option, the chat pill and composer, the
	// decision cards, the drawer verbs, and the console's run picker.
	rules := cssRules(phone)
	for _, sel := range []string{"button", ".inbox-row", ".board-row", ".kanban-card",
		".timeline-lane", ".summary-chip", ".palette-option", ".chat-pill",
		".chat-entry .primary", ".choice-card", ".board-act", ".run-pick",
		"input[type=\"text\"]", "input[type=\"number\"]", "select", "textarea"} {
		if !cssRulesState(rules, sel, "min-height: 44px") {
			t.Errorf("the 390 px block gives %s no 44 px tap target", sel)
		}
	}
	if !strings.Contains(phone, ".chat-entry input { height: 44px; }") {
		t.Error("the 390 px block leaves the chat entry under the tap-target bound")
	}

	// No view forces the page sideways. Every fixed width the sheet states is
	// listed; the only ones wider than the phone must be scroll-contained, and
	// the one width equal to the phone must be the phone's own frame.
	var wide []fixedWidth
	for _, w := range cssFixedWidths(css) {
		if w.px >= phoneWidthPx {
			wide = append(wide, w)
		}
	}
	if len(wide) != 3 {
		var got []string
		for _, w := range wide {
			got = append(got, fmt.Sprintf("%s %s %.0fpx", w.selector, w.property, w.px))
		}
		sort.Strings(got)
		t.Fatalf("the sheet states these fixed widths at or above the phone width: %v, want the two scroll-contained panels and the phone frame", got)
	}
	for _, w := range wide {
		switch w.selector {
		case `body[data-view="summary"][data-screen="mobile"] main`:
			// The Calm rule centring main at max-width 1280 px sets no width, so
			// the phone's main stretches to the layout viewport. The artboard
			// draws a 390 px root, so the phone scope states that frame
			// (CDT-753-C6). It is border-box (style.css:335) and the scope sets
			// no page padding, so the frame is the page: it cannot overflow.
			if w.property != "width" || w.px != phoneWidthPx {
				t.Errorf("the phone frame states %s %.0fpx: the artboard's root is %d px wide",
					w.property, w.px, phoneWidthPx)
			}
			frame := cssBlock(t, css, `body[data-view="summary"][data-screen="mobile"] main`)
			if !strings.Contains(frame, "margin: 0;") {
				t.Error("the phone frame keeps a centring margin: it leaves the artboard's x = 0")
			}
		case ".timeline-grid":
			frame := cssBlock(t, css, ".timeline-frame")
			if !strings.Contains(frame, "overflow-x: auto") {
				t.Error(".timeline-frame does not scroll: the 900 px timeline grid pushes the page sideways")
			}
		case "svg#lifecycle":
			graph := cssBlock(t, css, "#graph")
			if !strings.Contains(graph, "overflow-x: auto") {
				t.Error("#graph does not scroll: the lifecycle graph pushes the page sideways")
			}
		default:
			t.Errorf("%s states %s %.0fpx: wider than the phone and outside a scroll container",
				w.selector, w.property, w.px)
		}
	}

	// The narrow page owns the fluid parts: the inbox column is full width,
	// the flex rows fit the phone, and the palette stays inside it.
	narrow := cssMediaBlock(t, css, "(max-width: 620px)")
	for _, want := range []string{".inbox { max-width: none; border-right: 0; }",
		".row label, .row label.grow { min-width: 0; flex-basis: 100%; }",
		".summary-grid { grid-template-columns: minmax(0, 1fr); }",
		".board-columns { display: none; }",
		".kanban-columns { grid-template-columns: minmax(0, 1fr); }",
		".chat-entry label, .chat-entry label.grow { min-width: 0; flex-basis: 100%; }"} {
		if !strings.Contains(narrow, want) {
			t.Errorf("the narrow block lacks %s: the view has no single column at phone width", want)
		}
	}
	for _, want := range []string{".summary-chip { min-width: 0; }", ".palette { margin-top: 24px; }"} {
		if !strings.Contains(phone, want) {
			t.Errorf("the 390 px block lacks %s", want)
		}
	}
}

// --- CDT-716-C4: the streams ride the served binary (SPEC-047 AC1/AC2) ----

// AC1: both stream endpoints serve through the UI mount — the one loopback
// handler the binary runs — so the page reaches each feed on its own origin,
// with the API's refusals intact.
func TestTheStreamEndpointsServeOnTheLoopbackHandler(t *testing.T) {
	_, c := fixtureChief(t)
	srv := httptest.NewServer(withUI(c.Handler()))
	t.Cleanup(srv.Close)
	if err := loopbackOnly(strings.TrimPrefix(srv.URL, "http://")); err != nil {
		t.Fatalf("the fixture handler serves off loopback: %v", err)
	}

	for _, path := range []string{"/v1/stream", "/v1/runs/CDT-672/output/stream"} {
		res, err := probe(srv, "GET", path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		status, ct, cc := res.StatusCode, res.Header.Get("Content-Type"),
			res.Header.Get("Cache-Control")
		res.Body.Close()
		if status != http.StatusOK {
			t.Errorf("GET %s = %d, want 200 — the endpoint is not mounted on the "+
				"served handler", path, status)
			continue
		}
		if ct != "text/event-stream" {
			t.Errorf("GET %s Content-Type = %q, want text/event-stream", path, ct)
		}
		if cc != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", path, cc)
		}
	}

	// The output stream's typed refusal rides the mount too: an unknown run is
	// the Chief's 404, never the page.
	status, body := probeStatus(t, srv, "GET", "/v1/runs/ui-unknown/output/stream")
	if status != http.StatusNotFound || !strings.Contains(body, "chief: unknown run") {
		t.Errorf("GET /v1/runs/ui-unknown/output/stream = %d %s, want 404 with the "+
			"typed refusal", status, body)
	}
}

// The usage text names both feeds (AC1's surface): an operator reading the
// flags learns the streams exist, on the port the process already binds.
func TestTheUsageTextNamesTheStreamVerbs(t *testing.T) {
	for _, want := range []string{"/v1/stream", "/v1/runs/{run}/output/stream"} {
		if !strings.Contains(usage, want) {
			t.Errorf("chiefd's usage text omits %s: the served feeds are unpinned", want)
		}
	}
}

// AC2: the binary embeds exactly the served asset list. `go:embed web` carries
// every file under web/ into the binary, so a harness or a note added there
// (CDT-716-C6 puts the Chromium conformance suite under web/conformance/)
// rides the release; the explicit list cannot match it.
func TestTheEmbeddedWebUIIsExactlyTheServedAssetList(t *testing.T) {
	want := []string{"app.js",
		"fonts/fraunces-latin.woff2",
		"fonts/ibm-plex-mono-medium.woff2", "fonts/ibm-plex-mono-regular.woff2",
		"fonts/inter-bold.woff2", "fonts/inter-regular.woff2",
		"fonts/jetbrains-mono-bold.woff2", "fonts/jetbrains-mono-regular.woff2",
		"fonts/space-grotesk-latin.woff2",
		"index.html", "style.css"}
	var got []string
	err := fs.WalkDir(webFS, "web", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		got = append(got, strings.TrimPrefix(path, "web/"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the binary embeds %v, want exactly %v — the embed list is a file "+
			"list, so a file outside it stays out of the release", got, want)
	}
}

// AC2 (PM b4): every asset the shipped page references serves, and nothing
// outside the embed list does. A dropped asset 404s the page silently.
func TestEveryAssetThePageReferencesServes(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	refs := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?:href|src)="/static/([^"]+)"`).FindAllStringSubmatch(page, -1) {
		refs[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`url\("(/static/[^"]+)"\)`).FindAllStringSubmatch(css, -1) {
		refs[strings.TrimPrefix(m[1], "/static/")] = true
	}
	if len(refs) != 10 {
		t.Fatalf("the page references %d assets, want the sheet, the script and the "+
			"eight faces: %v", len(refs), refs)
	}
	for _, want := range []string{"style.css", "app.js", "fonts/inter-regular.woff2",
		"fonts/inter-bold.woff2", "fonts/jetbrains-mono-regular.woff2",
		"fonts/jetbrains-mono-bold.woff2"} {
		if !refs[want] {
			t.Errorf("the shipped page references no %s: the asset list and the page "+
				"have parted", want)
		}
	}

	_, c := fixtureChief(t)
	srv := httptest.NewServer(withUI(c.Handler()))
	t.Cleanup(srv.Close)

	for ref := range refs {
		status, body := getStatus(t, srv, "/static/"+ref)
		if status != http.StatusOK {
			t.Errorf("GET /static/%s = %s, want 200 — the page references an asset the "+
				"binary does not serve", ref, body)
			continue
		}
		if strings.TrimSpace(body) == "" {
			t.Errorf("GET /static/%s serves no bytes", ref)
		}
	}

	// The harness and the provenance note are not served content: no path form
	// reaches them.
	for _, path := range []string{
		"/conformance/stream/test.sh",
		"/static/../conformance/stream/test.sh",
		"/static/conformance/stream/test.sh",
		"/static/../conformance/stream/probe.txt",
		"/static/fonts/README.md",
	} {
		status, body := probeStatus(t, srv, "GET", path)
		if status == http.StatusOK || strings.Contains(body, "#!/") {
			t.Errorf("GET %s = %d %s, want the 404 outside the embed list", path, status, body)
		}
	}
}

// --- CDT-716-C5: the page consumes the streams (SPEC-047 AC10/AC11) ----
// The pins read the served app.js bytes: the stream client's shape is the
// contract C6's stub-EventSource conformance harness runs against, so the
// names (journalES, journalStreamUp, scheduleRefresh, armBoardPoll,
// armOutputPoll, pollsArm, pollsDisarm) and the two gates are pinned here.

// jsFuncBody returns one function's body from app.js, the shape used by the
// body-scoped assertions.
func jsFuncBody(t *testing.T, js, header string) string {
	t.Helper()
	body := regexp.MustCompile(`(?s)function ` + header + ` \{(.*?)\n\}`).FindStringSubmatch(js)
	if body == nil {
		t.Fatalf("app.js ships no %s function", header)
	}
	return body[1]
}

// AC10/M9: the page opens exactly one EventSource to /v1/stream, built in the
// init-time stream client and in no view render, and the init order is
// poll-first, stream-takes-over.
func TestThePageOpensOneJournalStream(t *testing.T) {
	js := webAsset(t, "app.js")
	if n := strings.Count(js, `new EventSource("/v1/stream")`); n != 1 {
		t.Errorf("app.js opens %d journal streams, want the page's one (SPEC-047 M9)", n)
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function openJournalStream\(\) \{.*new EventSource\("/v1/stream"\)`))

	// No view render constructs a stream: the singleton is page-level, so a
	// per-view stream cannot multiply across the six views.
	for _, header := range []string{`renderBoard\(rows\)`, `renderKanban\(rows\)`,
		`renderSummary\(rows\)`, `showView\(view\)`, `openDetail\(runID\)`} {
		if body := jsFuncBody(t, js, header); strings.Contains(body, "new EventSource(") {
			t.Errorf("%s constructs a stream: the journal feed is the page's one", header)
		}
	}

	// Poll-first, then the stream takes over: the unconditional first board
	// read, then the arming poll, then the stream.
	tail := js[strings.LastIndex(js, "syncRouteForm();"):]
	for _, line := range []string{"refreshBoard();", "armBoardPoll();", "openJournalStream();"} {
		at := strings.Index(tail, "\n"+line)
		if at < 0 {
			t.Fatalf("the init block never runs %s", line)
		}
		if line == "refreshBoard();" {
			continue
		}
		want := "refreshBoard();"
		if line == "openJournalStream();" {
			want = "armBoardPoll();"
		}
		if strings.Index(tail, "\n"+want) > at {
			t.Errorf("%s runs before %s: the page must poll first and let the stream take over",
				line, want)
		}
	}
}

// AC10/M9: the open pane streams its own transcript, a run switch closes the
// previous stream before it reopens, and every streamed line rides the pane's
// existing renderer.
func TestTheOutputPaneStreamsTheTranscript(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"new EventSource\\(`/v1/runs/\\$\\{encodeURIComponent\\(runID\\)\\}/output/stream`\\)"))

	closeBody := jsFuncBody(t, js, `closeDetail\(\)`)
	if !strings.Contains(closeBody, "outputES.close()") {
		t.Error("closeDetail leaves the transcript stream open: the pane's stream outlives the pane")
	}
	openBody := jsFuncBody(t, js, `openDetail\(runID\)`)
	closeAt, openAt := strings.Index(openBody, "outputES.close()"),
		strings.Index(openBody, "openOutputStream(")
	if closeAt < 0 || openAt < 0 || closeAt > openAt {
		t.Error("openDetail reopens the transcript stream without closing the previous run's: " +
			"a reused connection carries the old run's byte offset (SPEC-047 ruling 1)")
	}

	appendBody := jsFuncBody(t, js, `appendStreamedLine\(data, runID\)`)
	if !strings.Contains(appendBody, "decodeTranscript(") {
		t.Error("a streamed line bypasses the per-host decoder (CDT-674 AC4)")
	}
	if !strings.Contains(appendBody, "OUTPUT_LINES") {
		t.Error("the streamed pane is unbounded: a long transcript grows the page forever")
	}

	// Ruling 6: a terminal run's stream is closed by chiefd, so the page closes
	// it — an open EventSource reconnects forever.
	stream := jsFuncBody(t, js, `openOutputStream\(runID\)`)
	m := regexp.MustCompile(`(?s)onerror = \(\) => \{(.*?)\n  \};`).FindStringSubmatch(stream)
	if m == nil {
		t.Fatal("the transcript stream ships no onerror handler")
	}
	if !strings.Contains(m[1], "TERMINAL_STATES.includes(stateKey(detailRun.state))") ||
		!strings.Contains(m[1], "close()") {
		t.Error("the transcript stream reconnects against a terminal run: the browser retries a " +
			"stream that is finished (SPEC-047 ruling 6)")
	}
}

// AC11/M10: while the journal stream is open, neither poll is armed.
func TestThePollsYieldToTheStreamWhileConnected(t *testing.T) {
	js := webAsset(t, "app.js")
	disarm := jsFuncBody(t, js, `pollsDisarm\(\)`)
	for _, want := range []string{"clearInterval(boardTimer)", "stopOutputPoll()"} {
		if !strings.Contains(disarm, want) {
			t.Errorf("pollsDisarm never runs %s: the poll doubles the stream's work (M10)", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)journalES\.onopen = \(\) => \{.*pollsDisarm\(\);`))

	// The 5 s board cadence exists inside the gate alone: an interval outside
	// armBoardPoll is a poll the stream cannot suspend.
	body := jsFuncBody(t, js, `armBoardPoll\(\)`)
	if !strings.Contains(body, "setInterval(refreshBoard, 5000)") {
		t.Error("armBoardPoll starts no 5 s cadence")
	}
	outside := strings.Replace(js, body, "", 1)
	if strings.Contains(outside, "setInterval(refreshBoard, 5000)") {
		t.Error("a second 5 s board interval lives outside armBoardPoll: it never stands down")
	}
}

// AC11/M10: a stream error returns both polls, and the page never reads
// readyState — the two handlers are the only writers of the up flag.
func TestThePollsReturnOnStreamError(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)journalES\.onerror = \(\) => \{.*pollsArm\(\);`))
	arm := jsFuncBody(t, js, `pollsArm\(\)`)
	for _, want := range []string{"armBoardPoll();", "armOutputPoll();"} {
		if !strings.Contains(arm, want) {
			t.Errorf("pollsArm never runs %s: a stream drop leaves the page with no cadence", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function armOutputPoll\(\) \{.*\$\("detail"\)\.hidden.*`+
			`TERMINAL_STATES\.includes\(stateKey\(detailRun\.state\)\).*\}, OUTPUT_POLL_MS\);`))

	for _, want := range []string{"journalStreamUp = true;", "journalStreamUp = false;"} {
		n := strings.Count(js, want)
		if want == "journalStreamUp = false;" {
			n-- // the module's `let journalStreamUp = false;` seed
		}
		if n != 1 {
			t.Errorf("app.js writes %s %d times, want the one handler that owns it (M10)", want, n)
		}
	}
	if strings.Contains(js, "readyState") {
		t.Error("the page polls EventSource.readyState: a third cadence the spec does not allow")
	}
}

// The CDT-676 pin, re-run here over the gate refactor: the bound, the interval
// that consumes it, and the timer it clears all ride armOutputPoll.
func TestTheOutputPollKeepsItsBoundedInterval(t *testing.T) {
	js := webAsset(t, "app.js")
	m := regexp.MustCompile(`(?m)^const OUTPUT_POLL_MS = (\d+);$`).FindStringSubmatch(js)
	if m == nil {
		t.Fatal("app.js ships no OUTPUT_POLL_MS const: the output-tail poll bound is unpinned")
	}
	ms, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("OUTPUT_POLL_MS is not a count of milliseconds: %q", m[1])
	}
	if ms < 1500 || ms > 2500 {
		t.Errorf("OUTPUT_POLL_MS = %d ms: the shipped ~2 s bound has drifted (allowed 1500..2500)", ms)
	}
	body := jsFuncBody(t, js, `armOutputPoll\(\)`)
	mustMatch(t, "app.js", body, regexp.MustCompile(
		`(?s)setInterval\(async \(\) => \{.*\}, OUTPUT_POLL_MS\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`clearInterval\(outputTimer\)`))
}

// M9: the session boundary resets the byte-offset space, so the pane refetches
// the bounded tail instead of appending across the boundary.
func TestTheSessionBoundaryRefetchesTheTail(t *testing.T) {
	js := webAsset(t, "app.js")
	body := jsFuncBody(t, js, `openOutputStream\(runID\)`)
	m := regexp.MustCompile(`(?s)addEventListener\("session",.*?\}\);`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("the transcript stream ships no session listener")
	}
	if !strings.Contains(m[0], "pollOutput(") {
		t.Error("the session boundary appends across the offset reset: the pane shows the old transcript")
	}
}

// The stream client stays in the one served file, and the page opens exactly
// two streams: the journal's and the open pane's.
func TestThePageStaysOneFile(t *testing.T) {
	js := webAsset(t, "app.js")
	for _, banned := range []string{"\nimport ", "\nexport ", "require("} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js carries %q: the page ships as one file with no module loader", banned)
		}
	}
	if n := strings.Count(js, "new EventSource("); n != 2 {
		t.Errorf("app.js opens %d streams, want the journal's one and the open pane's one", n)
	}
}

// AC12 (CDT-716-C6, ruling r9): the conformance harness stays out of the
// binary. The embed directive is a file list, so web/conformance/ cannot enter
// it today; this pin catches a future widening that swallows the harness,
// which would ship stubs, fixtures, and a shell script to the browser.
func TestTheConformanceFilesStayOutOfTheBinary(t *testing.T) {
	matches, err := fs.Glob(webFS, "web/conformance/*")
	if err != nil {
		t.Fatalf("globbing the embedded web UI: %v", err)
	}
	if len(matches) != 0 {
		t.Errorf("the embedded web UI carries %v: web/conformance/ is the suite's own tree, "+
			"never release content", matches)
	}
}

// --- SPEC-044 CDT-721-C5: the spawn-slot wait is its own board state ---

// AC1/AC2/AC3 (the render leg, proved headlessly): the page folds the
// payload's waiting marker (slot "waiting" + slot_host) into its own
// "waiting" state — its own color token in both themes, its own kanban
// column, and its own inbox reading "Waiting · spawn slot on <host>" —
// and the state never enters the needs-you set. The payload legs are
// proved in chief/board_test.go
// (TestTheBoardPayloadNamesTheWaitingSpawnSlot). Headlessly verifiable
// here: the shipped source vocabulary (the CDT-697 evidence shape). NOT
// verifiable without a browser: pixel contrast, hover/focus behavior, and
// the fold executing in a real DOM.
func TestTheBoardShowsTheWaitingForASpawnSlotState(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The fold: a run whose payload says slot "waiting" is the waiting
	// state. It rides after the stopped and stalled folds and outranks
	// the journal state, which calls the run running while it waits
	// (C4 AC2), so a limit-blocked run never reads as plain "running".
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runStateKey\(r\) \{.*isStoppedByYou\(r\).*isStalled\(r\).*r\.slot === "waiting".*return "waiting";.*return stateKey\(r\.state\);`))

	// The inbox order: waiting ranks below the runs you stopped and
	// above the live runs.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const STATE_ORDER = \["halted", "stalled", "failed", "stopped", "waiting", "running",`))

	// The kanban: its place in the column order, its own word, and its own calm
	// note. Under the R2 ruling (CDT-753-C6) it folds into Queued by default and
	// opens a column of its own under its toggle; CDT-698-C5 AC1's standing
	// column is superseded.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const KANBAN_ORDER = \["new", "claimed", "waiting",`))
	rules := kanbanRulesFor(t, js)
	if rules.fold["waiting"] != "new" {
		t.Errorf("the kanban folds a waiting run into %q, want the Queued column (R2)",
			rules.fold["waiting"])
	}
	if !containsString(rules.toggles, "waiting") {
		t.Error("the toggle row names no waiting toggle: the state cannot open its own column")
	}
	waiting, ok := kanbanColumnOf(readKanbanToggled(rules, summaryFixtureRows(t),
		[]string{"waiting"}), "waiting")
	if !ok {
		t.Fatal("the waiting toggle draws no column")
	}
	if waiting.header != "Waiting" {
		t.Errorf("the opened waiting column is headed %q, want %q", waiting.header, "Waiting")
	}
	if rules.headers["waiting"] != "Waiting" {
		t.Errorf("the waiting column is headed %q, want the board's own word %q",
			rules.headers["waiting"], "Waiting")
	}
	if rules.notes["waiting"] == "" {
		t.Error("the empty waiting column ships no note of its own")
	}
	if rules.boardWords["waiting"] != "Waiting" {
		t.Errorf("STATE_WORDS spells the waiting state %q, want %q",
			rules.boardWords["waiting"], "Waiting")
	}

	// The AC1 reading, one named const, host-absent falls closed to the
	// host-less form (the page's no-guess rule).
	if got := jsStringConst(t, js, `const SPAWN_SLOT_WAITING = "([^"]+)"`); got != "Waiting · spawn slot" {
		t.Errorf("the spawn-slot reading is %q, want %q", got, "Waiting · spawn slot")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"r\\.slot_host \\? `\\$\\{SPAWN_SLOT_WAITING\\} on \\$\\{r\\.slot_host\\}` : SPAWN_SLOT_WAITING"))

	// The same sentence is read by the card badge, the inbox kind, and the
	// run card's Queue fact.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function badgeText\(r\) \{.*r\.slot === "waiting".*spawnSlotReading\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function inboxKind\(r\) \{.*k === "waiting".*return spawnSlotReading\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"(?s)queue_position.*`#\\$\\{r\\.queue_position\\} waiting · slot on \\$\\{r\\.slot_host\\}`"))

	// AC2: a starved run needs nothing but time — the needs-you set keeps
	// its closed set, so waiting never pages the operator.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\["halted", "stalled", "failed"\]\.includes\(runStateKey\(r\)\)`))

	// AC2: one color of its own in both themes — amber, distinct from the
	// stalled orange (#C2410C / #F2B866), the queued gray, and the running
	// blue — read through the shared --st token.
	for _, want := range []struct{ block, name string }{
		{":root", "light"}, {"body.dark", "dark"}} {
		block := cssBlock(t, css, want.block)
		if !strings.Contains(block, "--st-waiting:") {
			t.Errorf("style.css %s carries no --st-waiting token", want.name)
		}
	}
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`\[data-state="waiting"\] \{ --st: var\(--st-waiting\); \}`))
}

// --- SPEC-044 CDT-731 AC4: the board asks the question the card wrote -----

// AC4: a parked run (halted:workflow_halt) words its needs-you reading and
// its decision-pane question from the halt card — the gate the operator must
// answer and the rationale the session waits on — instead of the static
// sentence. An approval-wait card (rationale prefix `approval-wait:`, D7)
// reads as "waiting for your answer". The parked state stays in the
// needs-you set, so the question renders through the same folds as every
// other needs-you run (inbox, summary card, board row, pane). Headlessly
// verifiable here: the shipped source vocabulary and the fold order. NOT
// verifiable without a browser: the pixels.
func TestTheBoardAsksTheWorkflowHaltsQuestion(t *testing.T) {
	js := webAsset(t, "app.js")

	// The card question is read from the served halt report — the gate and
	// rationale fields when the payload carries them, the pinned run_halted
	// detail format otherwise — and never guessed when neither is present.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function workflowHaltCard\(r\) \{`+
			`.*r\.halt\.reason !== WORKFLOW_HALT.*r\.halt\.gate.*r\.halt\.rationale`+
			`.*WORKFLOW_HALT_DETAIL_RE\.exec\(r\.halt\.detail`+
			`.*return \{ gate: gate, rationale: rationale \};`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const WORKFLOW_HALT_DETAIL_RE =\s*\n\s*/\^the last autopilot card of ticket`))

	// The parked run's reading words itself from the card; every other halt
	// keeps its static reading, and a card-less row falls closed to it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function haltReading\(r\) \{.*r\.halt\.reason === WORKFLOW_HALT.*`+
			`workflowHaltReading\(card\).*HALT_READINGS\[r\.halt\.reason\]`))
	if !strings.Contains(js, "Halted · waiting for your answer at the ${card.gate} gate") {
		t.Error("an approval-wait card reads as no waiting-for-your-answer line")
	}
	if !strings.Contains(js, "Halted · the ${card.gate} gate asks: ${card.rationale}") {
		t.Error("a non-approval-wait card reads as no gate-and-question line")
	}

	// The approval-wait and non-approval-wait wordings are distinct branches,
	// keyed on the pinned rationale prefix (D7), and both carry the gate.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function workflowHaltReading\(card\) \{.*startsWith\(APPROVAL_WAIT_PREFIX\)`+
			`.*return .*return `))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const APPROVAL_WAIT_PREFIX = "approval-wait:";`))

	// The pane's headline question carries the card's question text: the
	// gate the operator must answer and the rationale the session waits on.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function workflowHaltQuestion\(card\) \{.*`+
			`\$\{card\.gate\} gate is waiting for your answer: \$\{answer\}`+
			`.*\$\{card\.gate\} gate asks: \$\{card\.rationale\}`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function decisionQuestion\(r\) \{.*k === "halted"\) \{.*`+
			`workflowHaltQuestion\(card\).*"The run halted\. Resume it, retry it, or stop it\?"`))

	// The parked state stays in the needs-you set (the fold is unchanged),
	// so the question reaches the inbox, the summary card, and the pane.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\["halted", "stalled", "failed"\]\.includes\(runStateKey\(r\)\)`))
}

// AC7: the operator can close a parked run — Stop is offered for
// halted:workflow_halt in the same gate table the detail header and the
// decision pane read, and the parked-only branch keys on the halt reason so
// the stop of a run in any other named halt stays hidden (SPEC-045 M4).
func TestStopIsOfferedForAParkedRun(t *testing.T) {
	js := webAsset(t, "app.js")

	// The gate table: stop's row carries the parked-halt branch.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const ACTIONS = \[.*verb: "stop".*parkedHaltToo: true`))

	// Both folds of the table — the board's allowedActionsFor and the detail
	// header's gateActions — allow stop only when the halt reason names the
	// parked halt.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function allowedActionsFor\(r\) \{.*`+
			`const parked = state === "halted" && !!r\.halt && r\.halt\.reason === WORKFLOW_HALT;`+
			`.*a\.parkedHaltToo && parked`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function gateActions\(detail\) \{.*`+
			`const parked = state === "halted" && !!detail\.halt`+
			`\s*\n\s*&& detail\.halt\.reason === WORKFLOW_HALT;`+
			`.*action\.parkedHaltToo && parked`))
}

// --- CDT-715-C2 r9: per-view legibility ---------------------------------

// cssPalette parses one top-level rule's custom properties into a token map.
// The shipped palette tokens are literal hex in :root, body.dark, and every
// per-view block, so a merge is a plain map overlay in cascade order.
// cssComments matches one CSS comment, for the palette reader below.
var cssComments = regexp.MustCompile(`(?s)/\*.*?\*/`)

func cssPalette(t *testing.T, css, selector string) map[string]string {
	t.Helper()
	out := map[string]string{}
	// Strip comments first: the split below is on ';', so a comment inside a
	// rule would carry the declaration that follows it into the previous
	// token's value and the palette would read the cascade's fallback.
	body := cssComments.ReplaceAllString(cssBlock(t, css, selector), " ")
	for _, decl := range strings.Split(body, ";") {
		name, value, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		if name = strings.TrimSpace(name); strings.HasPrefix(name, "--") {
			out[name] = strings.TrimSpace(value)
		}
	}
	return out
}

// cssPaletteMerge overlays the later rules on the earlier ones: the cascade
// the browser applies for one theme.
func cssPaletteMerge(sets ...map[string]string) map[string]string {
	merged := map[string]string{}
	for _, set := range sets {
		for k, v := range set {
			merged[k] = v
		}
	}
	return merged
}

// wcagLuminance is the WCAG 2.x relative luminance of a hex colour: sRGB
// channels linearized, then the 0.2126/0.7152/0.0722 sum.
func wcagLuminance(t *testing.T, hex string) float64 {
	t.Helper()
	digits := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(hex), "#"))
	if len(digits) == 3 {
		digits = digits[0:1] + digits[0:1] + digits[1:2] + digits[1:2] + digits[2:3] + digits[2:3]
	}
	if len(digits) != 6 {
		t.Fatalf("%q is not a 3- or 6-digit hex colour", hex)
	}
	var rgb [3]float64
	for i := range rgb {
		v, err := strconv.ParseInt(digits[i*2:i*2+2], 16, 64)
		if err != nil {
			t.Fatalf("%q: channel %q is not hex: %v", hex, digits[i*2:i*2+2], err)
		}
		c := float64(v) / 255
		if c <= 0.03928 {
			c /= 12.92
		} else {
			c = math.Pow((c+0.055)/1.055, 2.4)
		}
		rgb[i] = c
	}
	return 0.2126*rgb[0] + 0.7152*rgb[1] + 0.0722*rgb[2]
}

// wcagContrast is the WCAG 2.x contrast ratio of an ink on a surface.
func wcagContrast(t *testing.T, ink, surface string) float64 {
	t.Helper()
	l1, l2 := wcagLuminance(t, ink), wcagLuminance(t, surface)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// r9: every live scope ships a palette its own ink can sit on. The effective
// palette per theme is the cascade merge (:root, then body.dark in the dark
// theme, then the view's block); the pairs are the ink/surface pairings the
// shipped sheet writes. Every ratio reaches WCAG AA for body text (4.5:1) —
// in BOTH themes, because a per-view block cascades last and its palette is
// effective in the light theme and the dark one. --faint joins the floor on
// the surface its own scope paints it on, per the surface map below.
func TestEachViewStaysReadableOnItsOwnPalette(t *testing.T) {
	css := webAsset(t, "style.css")
	root := cssPalette(t, css, ":root")
	dark := cssPalette(t, css, "body.dark")

	scopes := []string{
		`body[data-view="board"]`,
		`body[data-view="console"]`,
		`body[data-view="kanban"]`,
		`body[data-view="timeline"]`,
		`body[data-view="chat"]`,
		`body[data-view="detail"]`,
		`.palette-backdrop`,
		`body[data-view="summary"]`,
		`body[data-view="summary"][data-screen="mobile"]`,
	}
	// Triage and route carry no block: they read :root, and body.dark in the
	// dark theme.
	shared := []string{"triage", "route"}

	pairs := [][2]string{
		{"--text", "--bg"},
		{"--text", "--panel"},
		{"--text", "--panel2"},
		{"--text", "--field"},
		{"--muted", "--panel"},
		{"--sub", "--panel"},
		// CDT-715-C7 r3 item 1 (D2): the output island is a pairing of its own
		// — its ink on its surface, in every scope, both themes.
		{"--out-ink", "--out-bg"},
	}
	const minContrast = 4.5

	// r8: the block declares the whole palette its artboard implies, so the
	// view's ink never lands on the other theme's surfaces.
	declared := []string{"--panel", "--panel2", "--border", "--border2",
		"--muted", "--sub", "--faint", "--field"}

	// CDT-715-C7 r3 item 1 (D1): --faint is ink, and it clears the same AA
	// floor on the surface the scope's own sheet paints it on. Most scopes
	// paint it on their panel — a journal row-number, the events dot's
	// fallback fill, a step-bar fill, a search placeholder. Two scopes paint it
	// only on a dark island, so they read the island: the board's faint is the
	// drawer log's reference-pinned ink on --log-bg, and the phone's is its
	// hero's age ink on the hero's own --out-bg. A faint ink that lands on both
	// surfaces cannot clear 4.5:1 on a white panel and a near-black island at
	// once, which is why the floor is a surface map and not one global pair.
	faintSurface := map[string][]string{
		`body[data-view="board"]`:                         {"--log-bg"},
		`body[data-view="summary"][data-screen="mobile"]`: {"--out-bg"},
	}

	check := func(what string, palette map[string]string, faintOn []string) {
		t.Helper()
		for _, pair := range pairs {
			ink, surface := palette[pair[0]], palette[pair[1]]
			if ink == "" || surface == "" {
				t.Errorf("%s: %s or %s carries no value: the pair cannot be read",
					what, pair[0], pair[1])
				continue
			}
			if ratio := wcagContrast(t, ink, surface); ratio < minContrast {
				t.Errorf("%s: %s %s on %s %s = %.2f:1, want >= %.1f:1",
					what, pair[0], ink, pair[1], surface, ratio, minContrast)
			}
		}
		for _, surface := range faintOn {
			ink, bg := palette["--faint"], palette[surface]
			if ink == "" || bg == "" {
				t.Errorf("%s: --faint or %s carries no value: the faint floor cannot be read",
					what, surface)
				continue
			}
			if ratio := wcagContrast(t, ink, bg); ratio < minContrast {
				t.Errorf("%s: --faint %s on %s %s = %.2f:1, want >= %.1f:1",
					what, ink, surface, bg, ratio, minContrast)
			}
		}
	}

	for _, scope := range scopes {
		block := cssPalette(t, css, scope)
		for _, name := range declared {
			if block[name] == "" {
				t.Errorf("%s declares no %s: the block ships ink without the artboard's surface", scope, name)
			}
		}
		surfaces, ok := faintSurface[scope]
		if !ok {
			surfaces = []string{"--panel"}
		}
		check(scope+" light", cssPaletteMerge(root, block), surfaces)
		check(scope+" dark", cssPaletteMerge(root, dark, block), surfaces)
	}
	// The two shared scopes read the page-wide palette: their ink is the
	// theme's, not an artboard's, so no faint surface map covers them.
	for _, name := range shared {
		check(name+" light", cssPaletteMerge(root), nil)
		check(name+" dark", cssPaletteMerge(root, dark), nil)
	}
}
