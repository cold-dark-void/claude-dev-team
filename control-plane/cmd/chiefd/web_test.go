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

// --- The shell's built page header (CDT-867 AC2, Copy-extract) --------------
//
// index.html ships each page header's four parts as mounts —
// <i data-head="title|crumb|modes|verb"> — and app.js paints them from its
// PAGE_HEADS table and its canonical fragment literals, one copy of each.
// shellPageHTML applies the same fill in Go, so a pin reads a header as the
// page paints it while the markup it names stays shipped text with one owner.
//
// The fill rule is the shipped rule and it is deliberately tiny: a mount in a
// head whose class and data-page-head both name a PAGE_HEADS row is replaced
// by that row's fragment with every @TOKEN@ cell filled — @CONF@ fills as
// ` data-conf="value"`, and a row that names none fills it empty. A mount no
// row asks for, or one left unpainted, fails the fill.
var shellHeadClasses = []string{
	"inbox-head", "summary-head", "runs-head", "chat-head",
}

func shellFragment(t *testing.T, js, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^const ` + name + ` =\s*'([^']*)';`).FindStringSubmatch(js)
	if m == nil {
		t.Fatalf("app.js ships no %s fragment literal", name)
	}
	return m[1]
}

func shellHeadRow(t *testing.T, js, head string) string {
	t.Helper()
	start := strings.Index(js, `{ head: "`+head+`",`)
	if start < 0 {
		t.Fatalf("app.js's PAGE_HEADS names no %s head", head)
	}
	end := strings.Index(js[start:], "},")
	if end < 0 {
		t.Fatalf("the %s row never closes", head)
	}
	return js[start : start+end]
}

func shellField(row, key string) string {
	m := regexp.MustCompile(`(?s)\b` + key + `: "([^"]*)"`).FindStringSubmatch(row)
	if m == nil {
		return ""
	}
	return m[1]
}

func shellConf(value string) string {
	if value == "" {
		return ""
	}
	return ` data-conf="` + value + `"`
}

// shellPartHTML is app.js pageHeadHTML: the row's fragment for one mount.
func shellPartHTML(t *testing.T, js, part, row string) string {
	t.Helper()
	switch part {
	case "title":
		class := shellField(row, "titleClass")
		if class == "" {
			class = "page-title"
		}
		return strings.NewReplacer("@CLASS@", class,
			"@CONF@", shellConf(shellField(row, "titleConf")),
			"@TITLE@", shellField(row, "title")).
			Replace(shellFragment(t, js, "PAGE_TITLE_HTML"))
	case "crumb":
		return shellFragment(t, js, "PAGE_CRUMB_HTML")
	case "modes":
		return shellFragment(t, js, "PAGE_MODES_HTML")
	case "verb":
		return strings.NewReplacer("@ID@", shellField(row, "verb"),
			"@CONF@", shellConf(shellField(row, "verbConf"))).
			Replace(shellFragment(t, js, "PAGE_VERB_HTML"))
	}
	t.Fatalf("the shell builds no %s part", part)
	return ""
}

func shellWants(row, part string) bool {
	switch part {
	case "crumb":
		return strings.Contains(row, "crumb: true")
	case "modes":
		return strings.Contains(row, "modes: true")
	}
	return true
}

// shellPageHTML returns index.html with every page-header mount filled by the
// fragment app.js paints for it — the document as the browser's DOM holds it.
func shellPageHTML(t *testing.T, page, js string) string {
	t.Helper()
	out := page
	for _, head := range shellHeadClasses {
		row := shellHeadRow(t, js, head)
		at := strings.Index(out, `<header class="`+head+` page-head" data-page-head="`)
		if at < 0 {
			t.Fatalf("index.html ships no %s page head", head)
		}
		end := strings.Index(out[at:], "</header>")
		if end < 0 {
			t.Fatalf("the %s head never closes", head)
		}
		block := out[at : at+end]
		want := `<header class="` + head + ` page-head" data-page-head="` +
			shellField(row, "page") + `">`
		if !strings.HasPrefix(block, want) {
			t.Errorf("the %s head's page key is not the one its PAGE_HEADS row names: %s",
				head, block[:strings.Index(block, ">")+1])
		}
		filled := block
		for _, part := range []string{"title", "crumb", "modes", "verb"} {
			tag := `<i data-head="` + part + `"></i>`
			if !strings.Contains(filled, tag) {
				continue
			}
			if !shellWants(row, part) {
				t.Errorf("the %s head mounts %s, which its PAGE_HEADS row does not ask for",
					head, part)
			}
			filled = strings.ReplaceAll(filled, tag, shellPartHTML(t, js, part, row))
		}
		out = out[:at] + filled + out[at+end:]
	}
	if n := strings.Count(out, `<i data-head=`); n != 0 {
		// CDT-890 AC4: the Runs toolbar is the header's row 2 and mounts the
		// mode group itself. app.js's renderPageHeads fills every element that
		// carries the page's own data-page-head mark, so the fill walks the
		// remaining mounts the same way — the nearest data-page-head ahead of
		// the mount names the page, and the page's PAGE_HEADS row names the
		// fragment.
		for strings.Contains(out, `<i data-head=`) {
			at := strings.Index(out, `<i data-head=`)
			end := strings.Index(out[at:], "</i>")
			if at < 0 || end < 0 {
				t.Errorf("%d page-header mounts are left unpainted: a part ships no fragment", n)
				break
			}
			tag := out[at : at+end+len("</i>")]
			part := regexp.MustCompile(`data-head="([^"]+)"`).FindStringSubmatch(tag)
			page := lastDataPageHead(out[:at])
			if part == nil || page == "" {
				t.Errorf("%d page-header mounts are left unpainted: a part ships no fragment", n)
				break
			}
			out = out[:at] + shellPartHTML(t, js, part[1], shellHeadRowByPage(t, js, page)) + out[at+end+len("</i>"):]
		}
	}
	if n := strings.Count(out, `<i data-head=`); n != 0 {
		t.Errorf("%d page-header mounts are left unpainted: a part ships no fragment", n)
	}
	return out
}

// lastDataPageHead is the data-page-head value nearest before at — the page key
// app.js's `[data-page-head="<page>"]` selector gives a mounted part.
func lastDataPageHead(before string) string {
	i := strings.LastIndex(before, `data-page-head="`)
	if i < 0 {
		return ""
	}
	rest := before[i+len(`data-page-head="`):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// shellHeadRowByPage is the PAGE_HEADS row whose page key is page.
func shellHeadRowByPage(t *testing.T, js, page string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)\{ head: "[^"]*", page: "` + regexp.QuoteMeta(page) + `",`).
		FindStringIndex(js)
	if m == nil {
		t.Fatalf("app.js's PAGE_HEADS names no page %q", page)
	}
	return shellHeadRow(t, js, regexp.MustCompile(`head: "([^"]*)"`).FindStringSubmatch(js[m[0]:])[1])
}

// shellHeadHTML is one page header as the page paints it: the shipped head,
// with its built parts filled.
func shellHeadHTML(t *testing.T, page, js, head string) string {
	t.Helper()
	doc := shellPageHTML(t, page, js)
	start := strings.Index(doc, `<header class="`+head+` page-head" data-page-head="`)
	if start < 0 {
		t.Fatalf("index.html ships no %s page head", head)
	}
	end := strings.Index(doc[start:], "</header>")
	if end < 0 {
		t.Fatalf("the %s head never closes", head)
	}
	block := doc[start : start+end]
	// CDT-890 AC4: a page's header is its rows — the 48 px head plus the 40 px
	// toolbar that follows it. The page's header reads as both, so a pin that
	// names the view switch, the state switch, or the Filter menu reads the
	// header the operator sees.
	if at := strings.Index(doc[start+end:], `<div class="runs-toolbar page-toolbar"`); at >= 0 {
		block += shellDivBlock(doc, start+end+at)
	}
	return block
}

// shellDivBlock is the div that opens at open, through its own close.
func shellDivBlock(doc string, open int) string {
	depth := 0
	for i := open; i < len(doc); {
		switch {
		case strings.HasPrefix(doc[i:], "</div>"):
			depth--
			if depth == 0 {
				return doc[open : i+len("</div>")]
			}
			i += len("</div>")
		case strings.HasPrefix(doc[i:], "<div"):
			depth++
			i += len("<div")
		default:
			i++
		}
	}
	return doc[open:]
}

var (
	// The home view (CDT-697 AC1): the two-pane triage is the main view, and
	// the console carries the ticket-group container.
	boardMain = regexp.MustCompile(`(?s)<section id="board" class="main-view"[^>]*>.*?id="inbox-list"`)
	// The detail pane is the secondary pane: it ships closed and opens on
	// select (SPEC-045 AC5).
	detailPane = regexp.MustCompile(`<aside id="detail" class="detail"[^>]*hidden[^>]*>`)
	// CDT-788 AC2 (R1), amended by CDT-956 AC2: every list carries the ticket's
	// carrier, while a live superseded row stays visible as a safety net. The
	// CDT-753-C6 "Group by ticket" toggle retires with the grouping that is now
	// unconditional.
	oneRowPerTicket = regexp.MustCompile(`(?s)function ticketRows\(rows\) \{.*rows\.filter\(\(r\) => !r\.superseded_by \|\| isLiveRow\(r\)\)`)
	// CDT-790 AC1: the board's row set is the ticket fold fed to the page's one
	// sort, so the list's order is sortRuns' and nothing else's.
	ticketFoldIn    = regexp.MustCompile(`(?s)function boardRows\(rows\) \{.*sortRuns\(ticketRows\(rows\)\)`)
	earlierAttempts = regexp.MustCompile(`(?s)function renderEarlierAttempts\(d\) \{.*runs\.filter\(\(r\) => r\.superseded_by === d\.run_id\)`)
	attemptsMounted = regexp.MustCompile(`(?s)<section id="detail-attempts"[^>]*>.*id="detail-attempt-rows"`)
)

// AC2 (CDT-788): one row per ticket on every list, the older attempts on the
// newest attempt's Run detail under "Earlier attempts", the grouping toggle
// retired; the board is the main view with the detail as a secondary pane, and
// one status color is defined per state.
func TestTheBoardListsOneRowPerTicketWithEarlierAttemptsOnTheDetail(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	mustMatch(t, "index.html", page, boardMain)
	mustMatch(t, "index.html", page, detailPane)
	mustMatch(t, "app.js", js, oneRowPerTicket)
	mustMatch(t, "app.js", js, ticketFoldIn)
	mustMatch(t, "app.js", js, earlierAttempts)
	mustMatch(t, "index.html", page, attemptsMounted)
	// The toggle and the group heads it switched on leave the page (AC2,
	// Step-5 ruling Q3): the grouping is unconditional, so a saved choice
	// would name no state of the list.
	for _, banned := range []string{"consoleGroup", "runsByTicket", "groupBlock",
		"Group by ticket"} {
		if strings.Contains(js, banned) || strings.Contains(page, banned) {
			t.Errorf("the page still ships %q: the per-ticket grouping is unconditional "+
				"and its toggle retired (CDT-788 AC2)", banned)
		}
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

// MUST/CDT-956 AC2: a running row carrying superseded_by remains in the folded
// row set, the Running band, and every live count, even beside a result carrier.
func TestCDT956LiveSupersededRowStaysInEveryLiveCount(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, oneRowPerTicket)
	shared := webAsset(t, "halt-question.js")
	mustMatch(t, "halt-question.js", shared, regexp.MustCompile(
		`(?s)function isLiveRow\(r, archived\) \{.*r\.archived.*archived.*key === "running".*key === "claimed".*key === "suspended".*key === "halted".*!!r\.halt.*operator_halt`))
	if strings.Contains(js, "function isLiveRow(") {
		t.Error("app.js carries a second isLiveRow predicate: the page and staged fold must share halt-question.js (Copy-extract)")
	}
	for _, want := range []string{
		"const live = ticketRows(rows).filter(isActiveRow).length;",
		`return summaryGroupRows(rows, ["running", "suspended"]);`,
		`const band = (key) => rows.filter((r) => runGroupKey(r) === key).length;`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js no longer routes the live count through the folded rows: missing %q", want)
		}
	}

	running := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "CDT-956-r3", State: "running", Ticket: "CDT-956",
		LastHeartbeatTS: "2026-11-29T12:00:00Z", SupersededBy: "CDT-956-r4",
	}}
	carrier := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "CDT-956-r4", State: "completed", Ticket: "CDT-956",
		LastHeartbeatTS: "2026-11-29T12:01:00Z",
	}}
	rows := []chief.RunDetail{running, carrier}

	// The Go lane has no JS runtime, so apply the shared ticketRows model and
	// then use the shipped band and count tables.
	folded := jsTicketRows(t, rows)
	if !containsString(runIDsOf(folded), running.RunID) {
		t.Fatalf("ticketRows dropped the running superseded row: %v", runIDsOf(folded))
	}

	rules := summaryRulesFor(t, js)
	readings := sortReadings(t, js, readInbox(rules.inbox, folded))
	bands := jsRunBands(t, js)
	active, phoneRunning := 0, 0
	runningBand := ""
	liveKeys := jsActiveRowKeys(t, js)
	for _, b := range readings {
		band := bandKeyOf(bands, b)
		if b.row.RunID == running.RunID {
			runningBand = band
		}
		if band == "running" {
			phoneRunning++
		}
		if !b.row.Archived && (b.needsYou || containsString(liveKeys, b.key)) {
			active++
		}
	}
	if runningBand != "running" {
		t.Errorf("the running superseded row band = %q, want running", runningBand)
	}
	if active != 1 {
		t.Errorf("the rail active count = %d, want 1 including the running row", active)
	}
	if phoneRunning != 1 {
		t.Errorf("the phone Now running count = %d, want 1", phoneRunning)
	}
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	today := readSummary(t, rules, folded, ref)
	if got := runIDsOf(today.working); len(got) != 1 || got[0] != running.RunID {
		t.Errorf("Today working rows = %v, want only %s", got, running.RunID)
	}
}

// TestTheStagedFoldDerivesTheAttemptFromTheRunID pins the CDT-788 lane
// fidelity rule the live journal exposed: the attempt is the run id's (SPEC-045
// M2), so the staged fold reads it the way chief/detail.go does. The
// agent.start intent's own attempt field is the node agent's retry counter — a
// live journal row for `-r6` can name 2 — so a fold that read it would print an
// Attempt fact the API never serves and rank the ticket's newest attempt (R1)
// by a number chiefd ignores.
func TestTheStagedFoldDerivesTheAttemptFromTheRunID(t *testing.T) {
	view, err := os.ReadFile(filepath.Join("web", "conformance", "fixture-view.js"))
	if err != nil {
		t.Fatalf("the staged page's fixture view is unreadable: %v", err)
	}
	fold := regexp.MustCompile(`(?s)function foldRun\(rows\) \{(.*?)\n  \}`).
		FindStringSubmatch(string(view))
	if fold == nil {
		t.Fatal("fixture-view.js ships no foldRun fold")
	}
	if !strings.Contains(fold[1], "d.attempt = attemptOf(d.run_id);") {
		t.Error("the staged fold derives the attempt from anything but the run id: the " +
			"detail's Attempt fact and the R1 newest-attempt ranking drift from chiefd")
	}
	if strings.Contains(fold[1], "p.intent.attempt") {
		t.Error("the staged fold reads the agent.start intent's attempt: the node " +
			"agent's retry counter outlives the M2 allocation on a retried ticket")
	}

	// The product is the authority the fold copies.
	raw, err := os.ReadFile(filepath.Join("..", "..", "chief", "detail.go"))
	if err != nil {
		t.Fatalf("chief/detail.go is unreadable: %v", err)
	}
	if !strings.Contains(string(raw), "Attempt: attemptFromRunID(rs.RunID)") {
		t.Error("chief/detail.go stopped deriving the attempt from the run id: the " +
			"fold lost the rule it mirrors (SPEC-045 M2)")
	}
}

// TestTheStagedFoldMirrorsTheGoLiveWorkConstants pins the rest of the CDT-788
// copy pair: chief/board.go's foldLiveWork is the authority (the R2 kind scope
// folds in chief/boardcache.go since CDT-822) and
// fixture-view.js restates it on the recorded rows, because the staged render
// lane runs no Go (plan waiver COPY-ACCEPTED: divergence-expected — the
// two-runtime ruling CDT-731 records for the halt-detail readers). The constants
// the restatement can drift on are the R2 completion scope, the R3 halt-reason
// exclusion, the R4 7-day bound, the R1/R2/R4 subtraction behind needs_operator,
// and the four served keys. Each is read off the shipped bytes of both lanes, so
// a rule change in the authority fails this test before the page serves it.
func TestTheStagedFoldMirrorsTheGoLiveWorkConstants(t *testing.T) {
	paths := map[string]string{
		"fixture-view.js":     filepath.Join("web", "conformance", "fixture-view.js"),
		"chief/board.go":      filepath.Join("..", "..", "chief", "board.go"),
		"chief/boardcache.go": filepath.Join("..", "..", "chief", "boardcache.go"),
		"chief/chief.go":      filepath.Join("..", "..", "chief", "chief.go"),
		"run/machine.go":      filepath.Join("..", "..", "run", "machine.go"),
	}
	lane := map[string]string{}
	for name, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s is unreadable: %v", name, err)
		}
		lane[name] = string(raw)
	}
	js, board := lane["fixture-view.js"], lane["chief/board.go"]
	shared := webAsset(t, "halt-question.js")
	// The R2 kind scope folds in boardcache.go since CDT-822: the cache fold
	// and the full read share one set of last-wins rules.
	goFold := board + lane["chief/boardcache.go"]

	// R4 — the archive bound, in each lane's own time unit.
	if !strings.Contains(board, "const archiveAge = 7 * 24 * time.Hour") {
		t.Error("chief/board.go no longer states the 7-day archive bound: the staged " +
			"ARCHIVE_MS mirrors a rule the authority moved (CDT-788 AC5)")
	}
	if !strings.Contains(js, "const ARCHIVE_MS = 7 * 24 * 60 * 60 * 1000;") {
		t.Error("the staged fold archives on a bound other than 7 days: the render lane " +
			"and chiefd archive different rows (CDT-788 AC5)")
	}

	// R2 — only a run_completed resolves, in both lanes. The Go fold reads one
	// kind off the replay (chief/boardcache.go's fold carries the rule since
	// CDT-822); the staged fold sets completedSeq in one branch.
	if !strings.Contains(goFold, "ev.Kind == journal.KindRunCompleted") {
		t.Error("the Go fold no longer reads run_completed as the resolver row: " +
			"the staged fold mirrors a moved R2 scope (CDT-788 AC3, ruling Q1)")
	}
	if strings.Contains(goFold, "journal.KindRunFailed") {
		t.Error("the Go fold reads run_failed in the live-work fold: a failed " +
			"attempt ships nothing and resolves nothing (ruling Q1)")
	}
	if !strings.Contains(jsKindBranch(t, js, "run_completed"), "d.completedSeq = ev.seq;") {
		t.Error("the staged fold takes completedSeq from anything but the run_completed " +
			"row: R2 resolves halts chiefd leaves standing (CDT-788 AC3)")
	}
	if strings.Contains(jsKindBranch(t, js, "run_failed"), "completedSeq") {
		t.Error("the staged fold's run_failed branch feeds R2: the render lane resolves " +
			"the halts a failed attempt ships nothing for (ruling Q1)")
	}
	// The seq guard is R2's "later": the journal's global counter, both sides.
	if !strings.Contains(board, "other.completedSeq <= rs.haltSeq") {
		t.Error("chief/board.go dropped the seq guard that orders the resolver after " +
			"the halt row (CDT-788 AC3)")
	}
	if !strings.Contains(js, "o.completedSeq > d.halt.seq") {
		t.Error("the staged fold resolves a halt a completion does not follow: the " +
			"render lane clears halts chiefd keeps (CDT-788 AC3)")
	}

	// R3 — the halt the operator chose is history. The exclusion constant is the
	// run machine's; the staged lane can only carry its literal.
	if !regexp.MustCompile(`ReasonOperatorHalt\s*=\s*"operator_halt"`).
		MatchString(lane["run/machine.go"]) {
		t.Error("run/machine.go moved the operator-halt reason literal: every fold that " +
			"excludes it needs the new words (CDT-788 AC4)")
	}
	if !strings.Contains(board, "func liveWorkUnchosenHalt(rs RunStatus) bool") ||
		!strings.Contains(board, "rs.Halt.Reason != run.ReasonOperatorHalt") ||
		strings.Count(board, "liveWorkUnchosenHalt(rs)") != 2 {
		t.Error("chief/board.go no longer shares the unchosen-halt guard between carrier and needs_operator: " +
			"the staged literal mirrors a moved rule (CDT-788 AC4)")
	}
	if !strings.Contains(shared, `!!r.halt && r.halt.reason !== "operator_halt"`) {
		t.Error("the shared JS live-row guard pages a halt without a report or for an operator-chosen halt: " +
			"the render lane shows an inbox chiefd keeps clear (CDT-788 AC4)")
	}

	// R1 — the carrier is the newest live-or-result attempt, not simply the
	// newest attempt. Both lanes retain the old order as the no-carrier fallback.
	for _, want := range []string{
		"liveWorkCarriesTicket(runs[i], now)",
		"case journal.StatusClaimed, journal.StatusRunning, journal.StatusSuspended:",
		"rs.status == journal.StatusCompleted || rs.shippedNow",
		"func liveWorkArchived(rs RunStatus, now time.Time) bool",
		"journalOlderThan(rs.newestTS, now, archiveAge)",
		"rs.Archived = liveWorkArchived(*rs, now)",
		"!liveWorkArchived(rs, now)",
		"if carrier >= 0 {",
	} {
		if !strings.Contains(board, want) {
			t.Errorf("chief/board.go no longer selects the amended R1 carrier: missing %q", want)
		}
	}
	for _, want := range []string{
		"function carrierRow(d)",
		`d.state === "completed"`,
		"return isLiveRow(d, archivedRow(d));",
		"if (carrier !== null) newest = carrier;",
		`if (d === newest) d.supersededBy = "";`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the staged fold no longer mirrors the amended R1 carrier: missing %q", want)
		}
	}
	if !strings.Contains(js, "function newerAttempt(a, b)") ||
		!strings.Contains(js, "if (a.attempt !== b.attempt) return a.attempt > b.attempt;") ||
		!strings.Contains(js, "if (a.newestTS !== b.newestTS) return a.newestTS > b.newestTS;") ||
		!strings.Contains(js, "return a.run_id > b.run_id;") ||
		strings.Count(js, "newerAttempt(d,") != 2 {
		t.Error("the staged fold no longer shares one attempt-order helper between newest and carrier selection")
	}
	for _, want := range []string{
		`key === "running"`, `key === "claimed"`, `key === "suspended"`, `key === "halted"`,
	} {
		if !strings.Contains(shared, want) {
			t.Errorf("the shared JS live-row guard no longer names %q: the staged carrier lost a live state", want)
		}
	}

	// The served keys: chief.go names them, board.go computes them, and the
	// staged lane serves the same names — the page reads these and no others.
	// `shipped` joins the CDT-788 set with CDT-812 AC3.
	for _, field := range []struct{ key, name string }{
		{"superseded_by", "SupersededBy"},
		{"resolved_by", "ResolvedBy"},
		{"archived", "Archived"},
		{"needs_operator", "NeedsOperator"},
		{"shipped", "Shipped"},
	} {
		if !strings.Contains(lane["chief/chief.go"], `json:"`+field.key) {
			t.Errorf("chief/chief.go serves no %q field: AC1's served set moved", field.key)
		}
		if !strings.Contains(board, "rs."+field.name+" =") {
			t.Errorf("chief/board.go no longer sets %s: the staged fold mirrors a field "+
				"the authority stopped deriving (CDT-788 AC1)", field.name)
		}
		if !strings.Contains(js, "r."+field.key+" =") {
			t.Errorf("the staged lane serves no %q field: the page reads a board the real "+
				"API answers differently (CDT-788 AC1)", field.key)
		}
	}

	// needs_operator is what survives all three folds, in both lanes.
	if !strings.Contains(board,
		"rs.SupersededBy == \"\" && rs.ResolvedBy == \"\" && !rs.Archived") {
		t.Error("chief/board.go stopped subtracting superseded, resolved, and archived " +
			"rows from needs_operator (CDT-788 AC1, AC6)")
	}
	if !strings.Contains(js, "!d.supersededBy && !d.resolvedBy && !d.archived") {
		t.Error("the staged fold pages the operator without the R1/R2/R4 subtraction: the " +
			"render lane counts a chiefd board never shows (CDT-788 AC1, AC6)")
	}
}

// TestTheStagedShippedReadingMirrorsTheGoShipReading pins the CDT-812 AC3 half
// of the copy pair: chief/ship.go derives shipped from the ticket's ship-choice
// card and the master commit that names the ticket, over the halt the operator
// chose, and fixture-view.js restates that reading on the recorded rows. The
// staged window carries no ledger file and no repository, so it reads the set
// the window recorded (fixture.json provenance.shipped_tickets). The card
// vocabulary, the master reading, and the operator-halt guard are one rule on
// both lanes, so the conformance checker and the page cannot drift apart.
func TestTheStagedShippedReadingMirrorsTheGoShipReading(t *testing.T) {
	js := webSourceFile(t, "conformance/fixture-view.js")
	read := chiefGoSource(t, "ship.go")
	board := chiefGoSource(t, "board.go")

	// The card vocabulary is skills/autopilot/append-card.sh's own, and the
	// staged lane mirrors a ship the authority cannot read.
	for _, want := range []string{
		`"ship-choice"`, `"proceed"`, `"merge"`, `".claude/autopilot"`,
	} {
		if !strings.Contains(read, want) {
			t.Errorf("chief/ship.go carries no %s: the staged mirror names a ship "+
				"vocabulary the authority does not (CDT-812 AC1a, AC3)", want)
		}
	}
	// The master reading is the bounded word-boundary log over the default
	// branch — the shape the staged lane mirrors as a recorded set.
	for _, want := range []string{
		`masterBranch = "master"`, `masterLogDepth`,
		"regexp.QuoteMeta(ticket)", `--format=%H%x09%cI%x09%s`,
	} {
		if !strings.Contains(read, want) {
			t.Errorf("chief/ship.go's master reading carries no %s: the staged set "+
				"mirrors a commit read the authority does not make (CDT-812 AC1b, AC3)", want)
		}
	}
	// The staged lane reads the recorded set and the operator's own halt, and
	// serves the flag the page's word rides.
	for _, want := range []string{
		"const SHIPPED_TICKETS = new Set(",
		"(fx.provenance && fx.provenance.shipped_tickets) || []",
		"SHIPPED_TICKETS.has(d.ticket || d.run_id)",
		`d.halt.reason === "operator_halt"`,
		"if (d.shipped) r.shipped = true;",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("fixture-view.js carries no %s: the staged lane serves a board "+
				"the checker no longer reads the same way (CDT-812 AC3)", want)
		}
	}
	// The shipped flag stays scoped to the operator's own halt on the authority
	// lane, and the backlog store is out of the reading on both files.
	if !strings.Contains(board, "rs.Halt.Reason == run.ReasonOperatorHalt") {
		t.Error("chief/board.go no longer scopes the shipped flag to the operator's " +
			"own halt: the staged literal mirrors a moved rule (CDT-812 AC3)")
	}
	for _, banned := range []string{"storeItemClosed", "closedStoreStatuses", "storeStatus"} {
		if strings.Contains(read, banned) || strings.Contains(board, banned) {
			t.Errorf("chief reads %s in the shipped path: the reading is the ship card "+
				"and the master commit, so a chiefd-routed ticket with no backlog item "+
				"reads stopped (CDT-812 AC3)", banned)
		}
	}
}

// TestTheStagedReleaseFoldMirrorsTheGoReleaseFold pins the staged browser
// copy of chief/releasewatch.go. The staged lane has no Go runtime, so the
// tables are decoded from both source files and compared without executing JS.
func TestTheStagedReleaseFoldMirrorsTheGoReleaseFold(t *testing.T) {
	goSource := chiefGoSource(t, "releasewatch.go")
	js := webSourceFile(t, "conformance/fixture-view.js")

	const ident = `[A-Za-z_][A-Za-z0-9_]*`
	const quoted = `"(?:[^"\\]|\\.)*"`
	block := func(source, pattern, name string) string {
		match := regexp.MustCompile(pattern).FindStringSubmatch(source)
		if match == nil {
			t.Fatalf("%s: source block not found", name)
		}
		return match[1]
	}
	goConstants := map[string]string{}
	constRE := regexp.MustCompile(`(?m)^[ \t]*(const[ \t]+)?(` + ident + `)[ \t]*=[ \t]*(` + quoted + `)[ \t]*(?://.*)?$`)
	for _, match := range constRE.FindAllStringSubmatch(goSource, -1) {
		goConstants[match[2]] = match[3]
	}
	stringValue := func(raw string) string {
		var value string
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatalf("invalid quoted source literal %s: %v", raw, err)
		}
		return value
	}
	goValue := func(token string) string {
		token = strings.TrimSpace(token)
		if strings.HasPrefix(token, `"`) {
			return stringValue(token)
		}
		raw, ok := goConstants[token]
		if !ok {
			t.Fatalf("Go constant %s is not a quoted literal", token)
		}
		return stringValue(raw)
	}
	same := func(a, b any) bool {
		aj, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		bj, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Equal(aj, bj)
	}

	rawPrefix, ok := goConstants["ReleaseTargetPrefix"]
	if !ok {
		t.Fatal("chief/releasewatch.go no longer declares ReleaseTargetPrefix")
	}
	goPrefix := stringValue(rawPrefix)
	jsPrefix := regexp.MustCompile(`const RELEASE_PREFIX = (` + quoted + `);`).FindStringSubmatch(js)
	if jsPrefix == nil {
		t.Fatal("fixture-view.js carries no RELEASE_PREFIX literal")
	}
	if got := stringValue(jsPrefix[1]); got != goPrefix {
		t.Errorf("RELEASE_PREFIX = %q, Go ReleaseTargetPrefix = %q", got, goPrefix)
	}

	goOutcomes := map[string]bool{}
	goOutcomeBlock := block(goSource,
		`(?s)var releaseClearingOutcomes = map\[string\]bool\{(.*?)\n\}`,
		"releaseClearingOutcomes")
	outcomeEntry := regexp.MustCompile(`(` + ident + `|` + quoted + `)\s*:\s*true`)
	for _, match := range outcomeEntry.FindAllStringSubmatch(goOutcomeBlock, -1) {
		goOutcomes[goValue(match[1])] = true
	}
	jsOutcomeBlock := block(js,
		`(?s)const RELEASE_CLEARING_OUTCOMES = new Set\((\[.*?\])\);`,
		"RELEASE_CLEARING_OUTCOMES")
	var jsOutcomeList []string
	if err := json.Unmarshal([]byte(jsOutcomeBlock), &jsOutcomeList); err != nil {
		t.Fatalf("RELEASE_CLEARING_OUTCOMES is not a JSON string array: %v", err)
	}
	jsOutcomes := map[string]bool{}
	for _, outcome := range jsOutcomeList {
		jsOutcomes[outcome] = true
	}
	if !same(goOutcomes, jsOutcomes) {
		t.Errorf("release clearing outcomes diverge: Go=%v JS=%v", goOutcomes, jsOutcomes)
	}

	goSteps := map[string]string{}
	goStepBlock := block(goSource,
		`(?s)var releaseClearingStep = map\[string\]string\{(.*?)\n\}`,
		"releaseClearingStep")
	stepEntry := regexp.MustCompile(`(` + ident + `)\s*:\s*(` + ident + `)`)
	for _, match := range stepEntry.FindAllStringSubmatch(goStepBlock, -1) {
		goSteps[goValue(match[1])] = goValue(match[2])
	}
	jsStepBlock := block(js,
		`(?s)const RELEASE_CLEARING_STEP = (\{.*?\});`,
		"RELEASE_CLEARING_STEP")
	jsSteps := map[string]string{}
	jsStepEntry := regexp.MustCompile(`(` + ident + `)\s*:\s*(` + quoted + `)`)
	for _, match := range jsStepEntry.FindAllStringSubmatch(jsStepBlock, -1) {
		jsSteps[match[1]] = stringValue(match[2])
	}
	if len(jsSteps) == 0 {
		t.Fatal("RELEASE_CLEARING_STEP decoded no entries")
	}
	if !same(goSteps, jsSteps) {
		t.Errorf("release clearing steps diverge: Go=%v JS=%v", goSteps, jsSteps)
	}

	goDeploy := map[string]any{}
	goDeployBlock := block(goSource,
		`(?s)var deployConditionClearing = map\[string\]struct \{.*?\}\{(.*?)\n\}`,
		"deployConditionClearing")
	goDeployEntry := regexp.MustCompile(`(?s)(` + ident + `)\s*:\s*\{\s*(` + ident + `)\s*,\s*\[\]string\{(.*?)\}\s*\}`)
	outcomeToken := regexp.MustCompile(ident + `|` + quoted)
	for _, match := range goDeployEntry.FindAllStringSubmatch(goDeployBlock, -1) {
		outcomes := []string{}
		for _, token := range outcomeToken.FindAllString(match[3], -1) {
			outcomes = append(outcomes, goValue(token))
		}
		goDeploy[goValue(match[1])] = map[string]any{
			"step": goValue(match[2]), "outcomes": outcomes,
		}
	}
	jsDeploy := map[string]any{}
	jsDeployBlock := block(js,
		`(?s)const DEPLOY_CONDITION_CLEARING = \{(.*?)\n  \};`,
		"DEPLOY_CONDITION_CLEARING")
	jsDeployEntry := regexp.MustCompile(`(?s)(` + ident + `)\s*:\s*\{\s*step\s*:\s*(` + quoted + `)\s*,\s*outcomes\s*:\s*(\[.*?\])\s*\}`)
	for _, match := range jsDeployEntry.FindAllStringSubmatch(jsDeployBlock, -1) {
		var outcomes []string
		if err := json.Unmarshal([]byte(match[3]), &outcomes); err != nil {
			t.Fatalf("DEPLOY_CONDITION_CLEARING outcomes are not a JSON string array: %v", err)
		}
		jsDeploy[match[1]] = map[string]any{
			"step": stringValue(match[2]), "outcomes": outcomes,
		}
	}
	if len(jsDeploy) == 0 {
		t.Fatal("DEPLOY_CONDITION_CLEARING decoded no entries")
	}
	if !same(goDeploy, jsDeploy) {
		t.Errorf("deploy condition clearing diverges: Go=%v JS=%v", goDeploy, jsDeploy)
	}

	goRows := block(goSource,
		`(?s)func releaseRowsOf\(st \*journal\.State\) \[\]releaseRow \{(.*?)\n\}`,
		"releaseRowsOf")
	goStepRow := block(goSource,
		`(?s)func \(r releaseRow\) step\(\) ReleaseStep \{(.*?)\n\}`,
		"releaseRow.step")
	goStepsOf := block(goSource,
		`(?s)func releaseStepsOf\(st \*journal\.State\) \[\]ReleaseStep \{(.*?)\n\}`,
		"releaseStepsOf")
	goNewest := block(goSource,
		`(?s)func releaseNewestStep\(steps \[\]ReleaseStep, step string\) \(ReleaseStep, bool\) \{(.*?)\n\}`,
		"releaseNewestStep")
	goQuestionClearing := block(goSource,
		`(?s)func releaseQuestionClearing\(q ReleaseStep\) \(string, \[\]string\) \{(.*?)\n\}`,
		"releaseQuestionClearing")
	goQuestion := block(goSource,
		`(?s)func releaseQuestionOf\(steps \[\]ReleaseStep\) \(ReleaseStep, bool\) \{(.*?)\n\}`,
		"releaseQuestionOf")
	goEpisode := block(goSource,
		`(?s)func releaseEpisodeOf\(st \*journal\.State\) \*ReleaseEpisode \{(.*?)\n\}`,
		"releaseEpisodeOf")
	goDeployCondition := block(goSource,
		`(?s)func deployConditionOf\(key string\) string \{(.*?)\n\}`,
		"deployConditionOf")
	goKeyBase := block(goSource,
		`(?s)func keyBase\(key string\) string \{(.*?)\n\}`,
		"keyBase")
	goEpisodeType := block(goSource,
		`(?s)type ReleaseEpisode struct \{(.*?)\n\}`,
		"ReleaseEpisode")

	jsRows := block(js,
		`(?s)function releaseRowsFromEvents\(rows\) \{(.*?)\n  \}`,
		"releaseRowsFromEvents")
	jsStepRow := block(js,
		`(?s)function releaseStepFromRow\(row\) \{(.*?)\n  \}`,
		"releaseStepFromRow")
	jsNewest := block(js,
		`(?s)function releaseNewestStep\(steps, name\) \{(.*?)\n  \}`,
		"releaseNewestStep")
	jsQuestionClearing := block(js,
		`(?s)function releaseQuestionClearing\(question\) \{(.*?)\n  \}`,
		"releaseQuestionClearing")
	jsQuestion := block(js,
		`(?s)function releaseQuestionOf\(steps\) \{(.*?)\n  \}`,
		"releaseQuestionOf")
	jsEpisode := block(js,
		`(?s)function releaseEpisodeFromEvents\(rows\) \{(.*?)\n  \}`,
		"releaseEpisodeFromEvents")
	jsDeployCondition := block(js,
		`(?s)function deployConditionOf\(key\) \{(.*?)\n  \}`,
		"deployConditionOf")

	require := func(lane, body string, snippets ...string) {
		normalized := strings.Join(strings.Fields(body), " ")
		for _, snippet := range snippets {
			if !strings.Contains(normalized, strings.Join(strings.Fields(snippet), " ")) {
				t.Errorf("%s lacks %q", lane, snippet)
			}
		}
	}

	require("chief/releasewatch.go releaseRowsOf", goRows,
		"repairRowsOf(st, ReleaseTargetPrefix,",
		"func(o releaseObservation) bool { return o.Step != \"\" }",
		"releaseRow{obs: r.Observation, TS: r.TS, Seq: r.Seq}")
	require("chief/releasewatch.go releaseRow.step", goStepRow,
		"Step: r.obs.Step", "Episode: r.obs.Version", "Outcome: r.obs.Outcome",
		"Detail: r.obs.Detail", "KeyDetail: r.obs.Key", "TS: r.TS", "Seq: r.Seq")
	require("chief/releasewatch.go releaseStepsOf", goStepsOf,
		"rows := releaseRowsOf(st)", "out = append(out, r.step())")
	require("fixture-view.js releaseRowsFromEvents", jsRows,
		`ev.kind !== "repair"`,
		"p.target.length <= RELEASE_PREFIX.length",
		"!p.target.startsWith(RELEASE_PREFIX)",
		`JSON.parse(p.observation || "")`,
		"!obs || !obs.step",
		"out.push({ obs, ts: ev.ts, seq: ev.seq })")
	require("fixture-view.js releaseStepFromRow", jsStepRow,
		"{ step: obs.step, ts: row.ts, seq: row.seq }",
		`[["episode", obs.version],`,
		`["outcome", obs.outcome]`, `["detail", obs.detail]`, `["key_detail", obs.key]`,
		"if (value) step[key] = value;")

	require("chief/releasewatch.go releaseNewestStep", goNewest,
		"s.Step == step && (!found || s.Seq > best.Seq)")
	require("fixture-view.js releaseNewestStep", jsNewest,
		"step.step === name && (!best || step.seq > best.seq)")
	require("chief/releasewatch.go releaseQuestionClearing", goQuestionClearing,
		"deployConditionClearing[deployConditionOf(q.KeyDetail)]",
		"releaseClearingStep[step]", "return step, nil")
	require("fixture-view.js releaseQuestionClearing", jsQuestionClearing,
		"DEPLOY_CONDITION_CLEARING[deployConditionOf(question.key_detail)]",
		"RELEASE_CLEARING_STEP[question.outcome] || question.outcome",
		"return { step, outcomes: null }")
	require("chief/releasewatch.go releaseQuestionOf", goQuestion,
		"s.Step != stepQuestion || s.Seq <= best",
		"releaseQuestionClearing(question)",
		"s.Seq <= question.Seq || s.Step != clearStep",
		"releaseClearingOutcomes[s.Outcome]", "for _, o := range clearOutcomes",
		"s.Outcome == o", "releaseNewestStep(steps, stepSupersede)")
	require("fixture-view.js releaseQuestionOf", jsQuestion,
		`step.step === "question" && (!question || step.seq > question.seq)`,
		"releaseQuestionClearing(question)",
		"step.seq <= question.seq || step.step !== clearing.step",
		"RELEASE_CLEARING_OUTCOMES.has(step.outcome)",
		"clearing.outcomes.includes(step.outcome)",
		`releaseNewestStep(steps, "supersede") ? null : question`)
	require("chief/releasewatch.go keyBase", goKeyBase,
		"strings.LastIndexByte(key, '#')", "return key[:i]")
	require("chief/releasewatch.go deployConditionOf", goDeployCondition,
		`const prefix = stepDeploy + ":"`, "strings.HasPrefix(key, prefix)",
		"strings.TrimPrefix(key, prefix)")
	require("fixture-view.js deployConditionOf", jsDeployCondition,
		`.replace(/#[^#]*$/, "")`, `base.startsWith("deploy:")`,
		`base.slice("deploy:".length)`)

	require("chief/releasewatch.go releaseEpisodeOf", goEpisode,
		"rows := releaseRowsOf(st)", "if len(rows) == 0", "return nil",
		"steps = append(steps, r.step())",
		`if first.Version == "" && r.obs.Version != ""`, "first = r.obs",
		"Version: first.Version", "SHA: first.SHA", "Tickets: first.Tickets", "Steps: steps",
		"releaseNewestStep(steps, stepSupersede)", "ep.Superseded = true",
		"releaseQuestionOf(steps)", "ep.Question = q.Detail")
	require("chief/releasewatch.go ReleaseEpisode", goEpisodeType,
		`json:"version"`, `json:"sha"`, `json:"tickets,omitempty"`,
		`json:"steps,omitempty"`, `json:"operator_question,omitempty"`,
		`json:"superseded,omitempty"`)
	require("fixture-view.js releaseEpisodeFromEvents", jsEpisode,
		"releaseRowsFromEvents(rows)", "if (!recorded.length) return null;",
		"recorded.map(releaseStepFromRow)",
		"if (!first.version && row.obs.version) first = row.obs;",
		`const ep = { version: first.version || "", sha: first.sha || "" };`,
		"if (first.tickets && first.tickets.length) ep.tickets = first.tickets;",
		"if (steps.length) ep.steps = steps;",
		`releaseNewestStep(steps, "supersede")`, "ep.superseded = true;",
		"releaseQuestionOf(steps)", "ep.operator_question = question.detail;")
}

// chiefGoSource reads one chief package source file — the authority the staged
// lane mirrors.
func chiefGoSource(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "chief", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// jsKindBranch returns the body of one `ev.kind === "<kind>"` branch of the
// staged fold's replay loop, up to the next branch of the same chain.
func jsKindBranch(t *testing.T, js, kind string) string {
	t.Helper()
	at := strings.Index(js, `ev.kind === "`+kind+`"`)
	if at < 0 {
		t.Fatalf("fixture-view.js folds no %q row: the replay loop lost a kind", kind)
	}
	rest := js[at:]
	end := strings.Index(rest, "} else if")
	if end < 0 {
		t.Fatalf("the %q branch closes no if/else chain: the replay loop was rewritten", kind)
	}
	return rest[:end]
}

// SPEC-044 CDT-671 AC2/AC3 shipped the console's Checks panel as the raw
// checks line (the progress time beside STALLED, and the NO_PROGRESS flag).
// CDT-763-F3 ruling T9 retires that panel with the Console Details fold
// (TestTheConsoleShipsNoDetailsFold). The two readings keep their live
// carriers: the stalled fold reads the checks row's last_progress_ts into the
// Why-it-stopped sentence ("… with no progress time", TestTheStalledRunExplainsTheSilence),
// and the det pane's Last output fact prints the same field.

// AC7: Stop, Resume, and Retry are gated on the run's state, and a refusal
// renders the API's verbatim typed message. CDT-870 AC7 amends the row's
// visibility rule (it amends CDT-811 AC2 in the same stroke): every verb the
// row ships is present and VISIBLE, and a verb the state, the host's route, or
// the retry budget cannot take renders disabled with its reason as its title.
func TestActionButtonsGateOnStateAndCapability(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	for _, pattern := range []string{
		`<button id="action-stop" type="button" class="b g">`,
		`<button id="action-resume" type="button" class="b p"
          data-conf="detail-resume">`,
		`<button id="action-retry" type="button" class="b">`,
		// SPEC-054 AC7: the park's verb mounts bordered, beside the pane's
		// other verbs — never the fill, and never after Stop.
		`<button id="action-suspend" type="button" class="b"
          data-conf="detail-suspend">`,
	} {
		if !strings.Contains(page, pattern) {
			t.Errorf("index.html lacks the gated action button %q", pattern)
		}
	}
	// CDT-870 AC7: the row hides no verb. A `hidden` attribute on any of them
	// is the defect the AC closes.
	for _, id := range []string{"action-stop", "action-resume", "action-retry",
		"action-suspend", "action-answer"} {
		btn := regexp.MustCompile(`<button id="` + id + `"[^>]*>`).FindString(page)
		if btn == "" {
			t.Errorf("index.html mounts no %s verb (AC7)", id)
			continue
		}
		if strings.Contains(btn, "hidden") {
			t.Errorf("the %s verb mounts hidden: an action-row verb is always visible (AC7)", id)
		}
	}

	// Stop is valid from every non-terminal state, including the park and all
	// halted runs; Resume from a named halt and from the park, and only where
	// the host has a resume route; Retry from failed and halted.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "stop", from: \["new", "running", "claimed", "suspended", "halted", "stopped"\]`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "resume", from: \["halted", "suspended"\], needsResumeRoute: true`))
	// SPEC-054 AC1/AC7: Suspend is the live run's verb alone.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "suspend", from: \["running"\]`))
	// CDT-763-F2 ruling T5.6 (driver item R4, the wave's one sanctioned
	// ship-gate byte change): the run the operator stopped waits on them for
	// its fresh attempt, so Retry admits the stopped state.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "retry", from: \["failed", "halted", "stopped"\]`))

	// The capability verdict is the API's cell (the matrix's CapResume), never
	// a second copy in the page, and the gate disables the verb on a host that
	// has no resume route — the verb stays in the row (CDT-870 AC7).
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`action\.needsResumeRoute && detail\.resume_supported !== true`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`btn\.disabled = !allowed`))
	// An unsettled state disables every verb and names the row's own reason.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)if \(!state\) \{.*btn\.disabled = true;.*btn\.title = NOT_SETTLED`))
	// AC7: the refusal is the verb's title AND visible text beside the row.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"btn\\.title = allowed \\? \"\" : \\(noRoute \\? NO_RESUME_ROUTE : "+
			"\\(spentBudget \\? NO_RETRIES_LEFT\\n\\s*: \\x60\\$\\{action\\.verb\\} "+
			"is not valid from \\$\\{state\\}\\x60\\)\\);"))
	mustMatch(t, "app.js", js, regexp.MustCompile(`setVerbReason\(action\.verb, btn\.title\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function paintVerbReason\(\) \{.*\$\("verb-reason"\)\.textContent`))
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<p id="verb-reason" class="verb-reason" role="status">`))

	// The refusal is rendered verbatim in the detail pane.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`Refused \(\$\{res\.status\}\): \$\{res\.data\.error`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`function showRefusal\(message\)`))

	// The actions ride the API's verbs through one call site: the gate table's
	// verb names the endpoint, so a success and a refusal share one path.
	mustMatch(t, "app.js", js,
		regexp.MustCompile("postJSON\\(`/v1/runs/\\$\\{encodeURIComponent\\(runID\\)\\}/"+
			"\\$\\{action\\.verb\\}`"))
	for _, verb := range []string{"stop", "resume", "retry", "suspend"} {
		if !regexp.MustCompile(`verb: "` + verb + `"`).MatchString(js) {
			t.Errorf("the action gate names no %q verb", verb)
		}
	}
}

// SPEC-054 CDT-834 AC7: the park rides the one gate. Suspend is the live run's
// verb alone, Resume is the park's way out and keeps the matrix's capability
// verdict there, Stop stays on the park, and Retry never touches it. Both verbs
// post through the page's one action call site, so a refusal renders the API's
// verbatim typed message (the SPEC-045 AC7 pattern).
func TestSuspendAndResumeButtonsGateOnState(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	// The mount: the row ships the mockup's five verbs in CDT-870 AC7's order —
	// Answer, Stop, Resume, Suspend, and the retained Retry fifth — and none of
	// them is hidden.
	if !strings.Contains(page, `<button id="action-suspend" type="button" class="b"
          data-conf="detail-suspend">`) {
		t.Fatal("index.html mounts no Suspend action button (AC7)")
	}
	at := -1
	for _, id := range []string{"action-answer", "action-stop", "action-resume",
		"action-suspend", "action-retry"} {
		next := strings.Index(page, `id="`+id+`"`)
		if next < 0 {
			t.Fatalf("the action row mounts no %s verb (CDT-870 AC7)", id)
		}
		if next < at {
			t.Errorf("the action row puts %s out of CDT-870 AC7's order", id)
		}
		at = next
	}

	// The gate's verdict per state, read through the shipped table.
	gate := jsGateActions(t, js)
	verdict := func(verb, state string) bool {
		t.Helper()
		for _, a := range gate {
			if a.verb == verb {
				return containsString(a.from, state)
			}
		}
		t.Fatalf("the gate names no %q verb", verb)
		return false
	}
	for _, tc := range []struct {
		verb, state string
		want        bool
	}{
		{"suspend", "running", true},
		{"suspend", "claimed", false},
		{"suspend", "suspended", false},
		{"suspend", "halted", false},
		{"resume", "suspended", true},
		{"resume", "halted", true},
		{"resume", "running", false},
		{"stop", "suspended", true},
		{"retry", "suspended", false},
	} {
		if got := verdict(tc.verb, tc.state); got != tc.want {
			t.Errorf("the gate's %s verdict for %s is %v, want %v (AC7)",
				tc.verb, tc.state, got, tc.want)
		}
	}
	// Resume keeps the capability gate on the park: the verb rides the matrix's
	// CapResume cell, never a second copy in the page (SPEC-054 AC2).
	for _, a := range gate {
		if a.verb == "resume" && !a.needsResumeRout {
			t.Error("the park's Resume drops the resume-route gate (AC7)")
		}
	}

	// The served reading: a suspended run's detail header shows Resume and Stop
	// live, and no Suspend live beside them. CDT-870 AC7: every verb of the row
	// is visible; the verdict is the live word.
	park := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-834-park", State: "suspended", Ticket: "CDT-834"},
		ResumeSupported: true}
	verbs := detailHeaderVerbs(t, js, park)
	var shown []string
	for _, v := range verbs {
		if !v.visible {
			t.Errorf("the parked run's %s is hidden: AC7 keeps every verb visible", v.verb)
		}
		if v.live {
			shown = append(shown, v.verb)
		}
	}
	if strings.Join(shown, ",") != "stop,resume" {
		t.Errorf("the suspended detail header shows %v, want Resume and Stop (AC7)", shown)
	}
	// A host with no resume route keeps the park's Resume visible and disabled,
	// titled with the reason; Stop stays live.
	off := detailHeaderVerbs(t, js, chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-834-park", State: "suspended", Ticket: "CDT-834"}})
	if r := headerVerbOf(off, "resume"); !r.visible || r.live || r.title != "no resume route" {
		t.Errorf("the park's Resume renders %+v on a host with no resume route (AC7)", r)
	}
	if s := headerVerbOf(off, "stop"); !s.visible || !s.live {
		t.Errorf("the park's Stop renders %+v on a host with no resume route: it stays "+
			"pressable (AC7)", s)
	}

	// One call site carries both verbs, so a refusal renders the typed message.
	if !strings.Contains(js,
		"postJSON(`/v1/runs/${encodeURIComponent(runID)}/${action.verb}`") {
		t.Error("app.js words the park's verbs on a second call site (AC7)")
	}
	for _, words := range []string{
		"Suspended ${runID}: the runner ends at its next step and its slot is free.",
		"Resumed ${runID} in place.",
	} {
		if !strings.Contains(js, words) {
			t.Errorf("the park's success line ships no %q (AC7)", words)
		}
	}
}

// SPEC-054 CDT-834 AC7: the suspended state renders with its own icon and label,
// one status colour per state (the SPEC-045 design pass). The park is no
// failure: it wears no halt reading and no red mark, and every screen names it
// with its own form of the one word.
func TestTheSuspendedStateRendersWithIconAndLabel(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The word: every screen's form of the park, from the page's one name set.
	// The pill wears the lowercase word, like every state's pill.
	for _, form := range []string{"triage", "header", "console", "kanban", "chat"} {
		if got := jsFormWords(t, js, form)["suspended"]; got != "Suspended" {
			t.Errorf("STATE_FORMS.%s names the park %q, want \"Suspended\" (AC7)", form, got)
		}
	}
	for _, form := range []string{"pill", "bar"} {
		if got := jsFormWords(t, js, form)["suspended"]; got != "suspended" {
			t.Errorf(`STATE_FORMS.%s names the park %q, want the lowercase state word (AC7)`,
				form, got)
		}
	}

	// The mark: the system's 14×14 geometry, one state colour, and the queued
	// language — the park waits to be started again and names no failure.
	icons := regexp.MustCompile(`(?s)const STATE_ICON = \{(.*?)\n\};`).FindStringSubmatch(js)
	if icons == nil {
		t.Fatal("app.js ships no STATE_ICON table")
	}
	marks := map[string]string{}
	for _, e := range regexp.MustCompile(`(?s)(\w+):\s*'(<svg[^']*)'`).
		FindAllStringSubmatch(icons[1], -1) {
		marks[e[1]] = e[2]
	}
	src, ok := marks["suspended"]
	if !ok {
		t.Fatal("STATE_ICON ships no suspended mark (AC7)")
	}
	if !strings.Contains(src, `width="14" height="14" viewBox="0 0 14 14"`) {
		t.Error("the park's mark is not the system's 14×14 geometry (AC7)")
	}
	for _, other := range []string{"var(--run)", "var(--stall)", "var(--stop)", "var(--done)"} {
		if strings.Contains(src, other) {
			t.Errorf("the park's mark carries %s: one state colour per mark (AC7)", other)
		}
	}
	if !strings.Contains(src, "var(--q)") {
		t.Error("the park's mark carries no queued colour (AC7)")
	}
	// The row's glyph cell and every icon reader key the park to its own mark.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`if \(k === "suspended"\) return "suspended";`))
	// One status colour per state: the park rides its own selector, and no
	// halt colour.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`\[data-state="suspended"\] \{ --st: var\(--st-claimed\); \}`))

	// The buckets: the page's band table gives the park one band — the Suspended
	// side, since it holds no slot and asks nothing (CDT-868 AC4) — and the
	// board's columns are that same table (CDT-868 AC8).
	if got := bandKeys(t, js); !containsString(got, "suspended") {
		t.Errorf("the page's bands are %v: the board ships no column for the park (AC7)", got)
	}
	for _, table := range []string{"STATE_WORDS"} {
		block := regexp.MustCompile(`(?s)const ` + table + ` = \{(.*?)\n\};`).FindStringSubmatch(js)
		if block == nil {
			t.Fatalf("app.js ships no %s table", table)
		}
		if !regexp.MustCompile(`suspended: "Suspended"`).MatchString(block[1]) {
			t.Errorf("%s ships no word for the park (AC7)", table)
		}
	}
	// The band table words the park, and the board's columns read that table
	// (CDT-868 AC4/AC8): one word, one membership rule, every surface.
	if !strings.Contains(js, `["suspended", "Suspended", "suspended",`) {
		t.Error("the band table ships no Suspended band with its own word (CDT-868 AC4)")
	}
	groups := regexp.MustCompile(`(?s)const RUNS_GROUPS = \[(.*?)\n\];`).FindStringSubmatch(js)
	if groups == nil {
		t.Fatal("app.js ships no RUNS_GROUPS table")
	}
	if !strings.Contains(groups[1], `key === "suspended"`) {
		t.Error("no runs band takes the park: the list would drop the row (AC7)")
	}
	// CDT-868 AC8 retires the board's fold table (SPEC-054 AC5's KANBAN_FOLD):
	// the board's columns ARE the shared bands, so the park rides its own column
	// and no state is folded onto another.
	if !regexp.MustCompile(`(?s)function boardColumnFor\(r\) \{.*return runGroupKey\(r\);`).MatchString(js) {
		t.Error("the board names a column of its own: the park leaves the shared band order (CDT-868 AC8)")
	}
}

// --- CDT-869: the Run a ticket dialog's shipped bytes -----------------
// The dialog replaces the Console command line and the /route page, so the
// form's vocabulary rides app.js's field table: the page ships the chips it
// builds from that table, and the lane reads the table itself.
var (
	// RT_FIELDS is the form's field table: one row per route field, in the
	// mockup's order, each naming its default pick and its [value, label] chips.
	rtFields = regexp.MustCompile(`(?s)const RT_FIELDS = \[(.*?)\n\];`)
	rtRow    = regexp.MustCompile(`(?s)\{ field: "(\w+)", pick: "([\w-]*)", words: \[(.*?)\]\s*\},`)
	rtWord   = regexp.MustCompile(`\[\s*"([\w-]*)",\s*"([\w -]*)"`)
	// rtSubmit is the dialog's one route call site: the form's submit handler.
	rtSubmit = regexp.MustCompile(`(?s)\$\("rt-form"\)\.addEventListener\("submit", async \(ev\) => \{.*?\n\}\);`)
	// rtPreviewBody is the premise line the picks compose (AC4).
	rtPreviewBody = regexp.MustCompile(`(?s)function rtCompose\(\) \{(.*?)\n\}`)
)

// rtChips returns one field's chip values and the pick the dialog marks.
func rtChips(t *testing.T, js, field string) ([]string, string) {
	t.Helper()
	table := rtFields.FindStringSubmatch(js)
	if table == nil {
		t.Fatal("app.js names no RT_FIELDS field table")
	}
	for _, row := range rtRow.FindAllStringSubmatch(table[1], -1) {
		if row[1] != field {
			continue
		}
		var values []string
		for _, w := range rtWord.FindAllStringSubmatch(row[3], -1) {
			values = append(values, w[1])
		}
		return values, row[2]
	}
	t.Fatalf("RT_FIELDS names no %q field", field)
	return nil, ""
}

func rtHas(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// AC4: the dialog's autopilot picker offers the plugin's closed six-token
// vocabulary (SPEC-045 AC4/M3) plus the Chief's own "off", and defaults to
// patch, the mockup's pick. The picker names the tokens the Chief's parser
// accepts and adds one of its own: "off" is the absent flag.
func TestTheDialogOffersTheAutopilotVocabulary(t *testing.T) {
	js := webAsset(t, "app.js")

	values, pick := rtChips(t, js, "autopilot")
	want := []string{"patch", "minor", "off", "auto", "bare", "major", "master"}
	if len(values) != len(want) {
		t.Fatalf("the autopilot picker offers %v, want %v", values, want)
	}
	for i, token := range want {
		if values[i] != token {
			t.Fatalf("the autopilot picker offers %v, want %v", values, want)
		}
	}
	if pick != "patch" {
		t.Errorf("the autopilot picker defaults to %q, want the mockup's patch", pick)
	}
	for _, token := range []string{"bare", "auto", "patch", "minor", "major", "master"} {
		if !rtHas(values, token) {
			t.Errorf("the autopilot picker offers no %q token: the parser's set is closed", token)
		}
	}
	// "off" is the Chief's own word for the absent flag: it composes no
	// --autopilot token in the premise line.
	if !strings.Contains(js, `token && token !== "off"`) {
		t.Error(`the "off" chip composes a flag: the absent flag is its own choice`)
	}
}

// CDT-806 AC1 and CDT-742 AC3/AC4, carried onto the dialog by CDT-869 AC9: the
// ticket route's two free-text fields — the optional title and the optional
// operator text — leave the page with the Console command line. Their contract
// stays the API's (RouteRequest.title / RouteRequest.text, composed into the
// run's premise by the Chief), the dialog composes its premise line from the
// picks it ships, and the run detail keeps showing the premise the journal
// carries (SPEC-045 AC9: a derived read, no UI state source).
func TestTheTicketRoutesFreeTextLeavesThePageAndStaysTheApi(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	// The retired form's fields leave the page entirely: a second text box on
	// the page would be a second start-work surface (AC9).
	for _, gone := range []string{`id="title-box"`, `id="work-box"`, `id="operator-box"`,
		`id="route-title"`, `id="route-title-optional"`, `id="route-text"`,
		`id="route-operator-text"`} {
		if strings.Contains(page, gone) {
			t.Errorf("index.html still ships %s: the retired form's field is a second start-work surface (AC9)", gone)
		}
	}
	for _, gone := range []string{"syncRouteForm", "composedCommands", "routeFromPalette",
		"showModelDefault"} {
		if strings.Contains(js, gone) {
			t.Errorf("app.js still names %s: the retired form's rule reads no field (AC9)", gone)
		}
	}

	// The dialog's body carries the fields its own form shows: kind, the id,
	// and the five picks — no text the dialog has no field for.
	body := rtSubmit.FindString(js)
	if body == "" {
		t.Fatal(`app.js ships no $("rt-form") submit handler`)
	}
	for _, field := range []string{`kind: "ticket"`, "ticket_id: id",
		`workflow: rtPick("workflow")`, `tier: rtPick("tier")`, `host: rtPick("host")`,
		`autopilot: rtPick("autopilot")`} {
		if !strings.Contains(body, field) {
			t.Errorf("the dialog's route body carries no %s (AC4)", field)
		}
	}
	for _, gone := range []string{"body.title", "body.text"} {
		if strings.Contains(body, gone) {
			t.Errorf("the dialog posts %s: the page ships no field for it (AC9)", gone)
		}
	}

	// The run detail shows the run's premise — the journal-derived read the
	// composed command rides.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`\$\("detail-premise"\)\.textContent = d\.premise`))
	mustMatch(t, "index.html", page, regexp.MustCompile(`<p id="detail-premise"`))
}

// AC4: the dialog's Model picker offers the map default plus the two overrides
// the mockup names, and the page resolves nothing of its own. The model the
// operator reads after a run is the route response's own pair — model and
// model_source (AC7) — never a page-side copy of the Model map, so the retired
// form's /v1/model preview leaves the page with it.
func TestTheDialogCarriesTheModelChoicesAndReportsTheRoutesModel(t *testing.T) {
	js := webAsset(t, "app.js")

	values, pick := rtChips(t, js, "model")
	want := []string{"", "opus", "sonnet"}
	if len(values) != len(want) {
		t.Fatalf("the model picker offers %v, want the map default, opus, sonnet", values)
	}
	for i, v := range want {
		if values[i] != v {
			t.Fatalf("the model picker offers %v, want the map default, opus, sonnet", values)
		}
	}
	if pick != "" {
		t.Errorf("the model picker defaults to %q, want the map default", pick)
	}
	// The map default posts no model: the Model map's answer stands.
	body := rtSubmit.FindString(js)
	if body == "" {
		t.Fatal(`app.js ships no $("rt-form") submit handler`)
	}
	if !strings.Contains(body, `const model = rtPick("model");`) ||
		!strings.Contains(body, "if (model) body.model = model;") {
		t.Error("the model picker posts a value for the map default: the map's answer must stand")
	}
	// The model the page reports is the response's, model with its source, and
	// it reads once — the answer states the model in one clause, never two.
	mustMatch(t, "app.js", js, regexp.MustCompile(`\$\{r\.model\} \(\$\{r\.model_source\}\)`))
	if strings.Contains(js, `"/v1/model`) {
		t.Error(`app.js reads "/v1/model": the preview rode the retired form (AC9)`)
	}
}

// AC4/AC7: the premise preview composes the picks the dialog ships, in
// SPEC-046 M2's pinned order — the Surface, the id, --tier, --autopilot. The
// dialog names the workflow, so the Chief composes exactly this head, and the
// authoritative line stays the route response's, printed in the result region.
func TestThePremisePreviewComposesThePicks(t *testing.T) {
	js := webAsset(t, "app.js")

	head := rtPreviewBody.FindStringSubmatch(js)
	if head == nil {
		t.Fatal("app.js composes no premise preview")
	}
	for _, want := range []string{"`/${rtPick(\"workflow\")}`, id", "`--tier=${tier}`",
		"`--autopilot=${token}`", `token === "bare"`, "--autopilot"} {
		if !strings.Contains(head[1], want) {
			t.Errorf("the premise preview composes no %s", want)
		}
	}
	// The order is SPEC-046 M2's: the tier before the autopilot token.
	if strings.Index(head[1], "--tier") > strings.Index(head[1], "--autopilot") {
		t.Error("the premise preview composes the autopilot token before the tier")
	}
	// An empty field composes nothing: the line says so in plain words.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`if \(!id\) return "Pick a ticket to compose the premise\."`))
	// The preview never claims the Chief's authority; the route response's
	// command is the prominent reading (AC7).
	if strings.Contains(js, "The Chief composes") {
		t.Error("the preview claims the Chief's authority: the route response names the command")
	}
	mustMatch(t, "app.js", js,
		regexp.MustCompile("r\\.command \\? ` The Chief runs \\$\\{r\\.command\\}\\.`"))
}

// SPEC-046 AC4/AC6, carried onto the dialog by CDT-869 AC9: the Advanced
// section leaves the page with the Console command line. The dialog ships the
// run option its form names — tier, as a chip group — and the option fields
// stay the API's contract, gated by the Chief's own validation. The retry
// still takes no option inputs at all.
func TestTheRunOptionsLeaveThePageAndStayTheApi(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	for _, gone := range []string{`id="route-advanced"`, `id="route-tier"`,
		`id="route-council-tier"`, `id="route-max-loc"`, `id="route-concurrency"`,
		`id="route-advisor"`, `id="route-wallclock-cap"`, `id="route-iteration-cap"`} {
		if strings.Contains(page, gone) {
			t.Errorf("index.html still ships %s: the retired form's option field is a second start-work surface (AC9)", gone)
		}
	}
	for _, gone := range []string{"ADVANCED_INPUTS", "advancedFlags", "advancedOptions",
		"advancedValue"} {
		if strings.Contains(js, gone) {
			t.Errorf("app.js still names %s: the retired form's option rule reads no field (AC9)", gone)
		}
	}

	// The dialog ships the option the mockup names: tier, the closed plugin
	// vocabulary, defaulting to the mockup's pick.
	values, pick := rtChips(t, js, "tier")
	want := []string{"light", "standard", "full"}
	if len(values) != len(want) {
		t.Fatalf("the tier picker offers %v, want %v", values, want)
	}
	for i, v := range want {
		if values[i] != v {
			t.Fatalf("the tier picker offers %v, want %v", values, want)
		}
	}
	if pick != "standard" {
		t.Errorf("the tier picker defaults to %q, want standard", pick)
	}

	// AC5 (SPEC-046): the retry keeps taking no option inputs — chiefd
	// recomposes the original run's options from the journaled trail
	// (CDT-763-F2 T5.6 driver item R4; CDT-811 AC1 budget verdict).
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`verb: "retry", from: \["failed", "halted", "stopped"\],`+
			` refusesSpentBudget: true, body: \{\} \}`))

	// A folded control stays folded: a component display rule outranks the user
	// agent's [hidden] rule, so style.css states the fold at body weight — above
	// every single-class rule, including the .row and .b boxes below it.
	// TestAFoldedControlNeverPaints reads the whole cascade.
	mustMatch(t, "style.css", css, regexp.MustCompile(`body \[hidden\] \{ display: none; \}`))
	if strings.Index(css, ".row { display: flex") > strings.Index(css, "body [hidden] { display: none; }") {
		t.Error("style.css states the hidden fold before the .row display rule, so it loses")
	}
}

// SPEC-046 M5: the caps ride the run's environment, never the command line, so
// the dialog's premise preview names none of the retired section's options.
func TestTheCapsStayOffTheCommandLine(t *testing.T) {
	js := webAsset(t, "app.js")

	head := rtPreviewBody.FindStringSubmatch(js)
	if head == nil {
		t.Fatal("app.js composes no premise preview")
	}
	for _, banned := range []string{"wallclock", "iteration", "max-loc", "concurrency",
		"with-advisor", "council-tier", "AUTOPILOT_"} {
		if strings.Contains(head[1], banned) {
			t.Errorf("the premise preview composes %q into the command line: the caps ride the environment (SPEC-046 M5)", banned)
		}
	}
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
	if strings.Index(page, `id="inbox"`) > strings.Index(page, `id="view-runs"`) {
		t.Error("the Needs-you inbox renders after the Runs page, not ahead of it")
	}

	// Halted and stalled runs lead (CDT-697 AC5): the inbox is the runs the
	// journal has not finished, in the page's one order — the needs-you group
	// leads and the newest journal event leads inside it (CDT-790 AC1).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function inboxRows\(rows\) \{.*rows\.filter\(\(r\) => runStateKey\(r\) !== "completed"\);\s*return sortRuns\(live\)`))

	// The card actions are the same gate table the detail header uses, and
	// Resume rides the run row's resume_supported cell.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function allowedActionsFor\(r\) \{.*a\.from\.includes\(state\).*a\.needsResumeRoute && r\.resume_supported !== true`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`function postChoiceAction\(r, action\)`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`\$\("inbox-list"\)\.addEventListener\("click"`))
}

// AC2, re-cut by CDT-870 AC1/AC2: picking a run opens the run-detail OVERLAY
// over the Runs page — a modal dialog with the `Runs ›` page crumb, the Close
// verb, a strip of four facts, and a steer note that rides the corrections verb.
func TestPickingARunOpensTheRunDetailPage(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	mustMatch(t, "app.js", js, regexp.MustCompile(`function showView\(view\) \{`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openDetail\(runID, focus = ""\) \{.*openDetailOverlay\(runTabFor\(focus\)\)`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function closeDetail\(writeHistory = true\) \{.*closeDetailOverlay\(\)`))
	// AC1: the overlay paints only while the page says one is open, and it is
	// a modal dialog over the page behind it.
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`body:not\(\[data-run-detail="open"\]\) #detail[ ,\n][^{]*\{[^}]*display: none`))
	for _, want := range []string{
		`id="detail" class="detail" role="dialog" aria-modal="true" aria-label="Run detail"`,
		`<span id="detail-back" class="crumb-page">Runs</span>`,
		`<button id="detail-close" type="button"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the run-detail overlay ships no %s (AC1)", want)
		}
	}
	// The crumb names the page it sits over and opens nothing: it is a word,
	// not a link, and no handler rides it (AC1).
	if strings.Contains(page, `<a id="detail-back"`) {
		t.Error(`the Runs crumb is a link: the overlay's breadcrumb names its page (AC1)`)
	}
	if strings.Contains(js, `$("detail-back").addEventListener`) {
		t.Error(`the Runs crumb carries a click handler: the Close verb is the way back (AC1)`)
	}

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
// CDT-763-F2 (operator ruling point 3, T15/T16): the theme is the
// chief-linear token set — one set, light and dark, switched together by
// prefers-color-scheme plus the palette's persisted toggle (chief.theme).
// The rail ships no theme control (F1 S3 stands); the palette verb is the
// toggle's surface.
func TestTheThemeSwitchIsTheOsSettingPlusThePersistedToggle(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	if strings.Contains(page, `id="theme-toggle"`) {
		t.Error(`index.html mounts a #theme-toggle rail control: the palette owns the theme verb (F1 S3)`)
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(`document\.body\.classList\.toggle\("dark", dark\)`))
	mustMatch(t, "style.css", css, regexp.MustCompile(`body\.dark \{`))
	if strings.Contains(css, "body.light {") {
		t.Error("style.css still carries the light-by-class theme: the page is light by token, dark by body class")
	}
	// The switch: the OS setting answers when no choice is stored.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function storedTheme\(\) \{.*?prefers-color-scheme: dark`))
	// The persisted toggle: one page-owned key, read and written through the
	// two guarded theme helpers, and the page boots through them.
	mustMatch(t, "app.js", js, regexp.MustCompile(`const THEME_KEY = "chief\.theme";`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function storedTheme\(\) \{.*?localStorage\.getItem\(THEME_KEY\)`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function rememberTheme\(dark\) \{.*?localStorage\.setItem\(THEME_KEY,`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`(?m)^applyTheme\(storedTheme\(\)\);$`))
	// The shipped markup opens with no theme class: the token set is light
	// until the OS setting or the toggle says dark.
	mustMatch(t, "index.html", page, regexp.MustCompile(`(?m)^<body data-view="triage">$`))

	// The narrow rules keep the single column at phone width: the facts
	// strip and the meta grid collapse, the inbox row wraps.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)@media \(max-width: 620px\) \{.*\.facts \{ grid-template-columns: repeat\(auto-fit, minmax\(var\(--l-128\), 1fr\)\); \}`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)@media \(max-width: 620px\) \{.*\.inbox-pick \{ flex-basis: 100%; \}`))
}

// --- CDT-697: the artboard conformance pass (SPEC-045 AC1–AC5) ---------
// The proofs are the shipped bytes again — the page has no build step and
// the lane has no JS runtime — and each one names the structure the
// operator's acceptance lines pin.

// cssBlock reads the rules the cascade answers with: every TOP-LEVEL rule whose
// selector list names this selector exactly, merged with the later declaration
// winning per property. The sheet states one selector in a base rule and a later
// amendment, and a reading of the first block alone pins the shadowed rule — a
// deleted rule and a live one are the same witness only when the reader reads
// the winner (CDT-890 rework 9). Scoped rules (`body[data-view="runs"] .x`) name
// other selectors, and rules nested in an at-rule (`@media`, `@font-face`) are
// the narrow page's own truth, so both stay out of this reading.
func cssBlock(t *testing.T, css, selector string) string {
	t.Helper()
	merged := []string{}
	seen := map[string]int{} // property -> slot, so the winner replaces in place
	found := 0
	for _, r := range cssTopRules(css) {
		if r.atDepth > 0 || !cssSelectorNames(r.selector, selector) {
			continue
		}
		found++
		for _, decl := range strings.Split(r.body, ";") {
			name, _, ok := strings.Cut(decl, ":")
			if !ok {
				continue
			}
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			text := strings.TrimSpace(decl)
			if at, ok := seen[name]; ok {
				merged[at] = text // the later rule wins; the declaration stays verbatim
				continue
			}
			seen[name] = len(merged)
			merged = append(merged, text)
		}
	}
	if found == 0 {
		t.Fatalf("style.css ships no %s rule", selector)
	}
	return "\n  " + strings.Join(merged, ";\n  ") + ";"
}

// cssSelectorNames reports whether a rule's selector list names one selector
// exactly: ".a, .b { … }" names both, "body .b { … }" names neither.
func cssSelectorNames(list, selector string) bool {
	want := strings.Join(strings.Fields(selector), " ")
	if strings.Join(strings.Fields(list), " ") == want {
		return true // the pin names the whole list, commas and all
	}
	for _, one := range strings.Split(list, ",") {
		if strings.Join(strings.Fields(one), " ") == want {
			return true
		}
	}
	return false
}

// cssTopRule is one rule block: its selector list, its declaration body, and the
// number of at-rule blocks enclosing it (0 = a top-level rule).
type cssTopRule struct {
	selector string
	body     string
	atDepth  int
}

// cssTopRules scans the sheet in order, brace-framed, comments stripped. A block
// whose selector begins with `@` is an at-rule; the rules it wraps carry its
// depth, so the desktop reading stays out of the media queries.
func cssTopRules(css string) []cssTopRule {
	text := cssComments.ReplaceAllString(css, " ")
	out := []cssTopRule{}
	sels := []string{}
	at := []bool{}
	var frame strings.Builder
	bodyStart := -1
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '{':
			sel := strings.Join(strings.Fields(frame.String()), " ")
			sels = append(sels, sel)
			at = append(at, strings.HasPrefix(sel, "@"))
			frame.Reset()
			bodyStart = i + 1
		case '}':
			if len(sels) > 0 && bodyStart >= 0 && bodyStart <= i {
				sel := sels[len(sels)-1]
				outer := 0
				for _, a := range at[:len(at)-1] {
					if a {
						outer++
					}
				}
				if !strings.HasPrefix(sel, "@") {
					out = append(out, cssTopRule{
						selector: sel,
						body:     text[bodyStart:i],
						atDepth:  outer,
					})
				}
			}
			if len(sels) > 0 {
				sels = sels[:len(sels)-1]
				at = at[:len(at)-1]
			}
			frame.Reset()
			bodyStart = -1
		default:
			frame.WriteByte(text[i])
		}
	}
	return out
}

// AC1: the home is the two-pane triage and nothing else. The inbox list
// mounts left at 360–420 px and the decision pane right, per
// Triage.dc.html; the route form, the Halts/Queue/Checks panels, the
// chat, and the lifecycle graph ship outside the home section, behind
// the nav.
func TestTheHomeIsTheTwoPaneTriage(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	// The head's parts are built from the shell's table (CDT-867 Copy-extract):
	// read the page as the browser's DOM holds it.
	page = shellPageHTML(t, page, webAsset(t, "app.js"))

	// CDT-869 AC9: the Run a ticket dialog took the /route page's place in the
	// page order, so the overlay marks the end of the home section.
	homeEnd := strings.Index(page, `<div id="run-ticket-backdrop"`)
	if homeEnd < 0 {
		t.Fatal(`index.html ships no <div id="run-ticket-backdrop"> — the home boundary is unpinned`)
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

	// The inbox column is the artboard's (needs.html:7): the 340 px pane with
	// its line edge.
	inbox := cssBlock(t, css, ".inbox")
	for _, want := range []string{"width: var(--l-340)", "border-right: 1px solid var(--line)"} {
		if !strings.Contains(inbox, want) {
			t.Errorf("style.css inbox pane lacks %q: the needs artboard column did not land", want)
		}
	}

	// The home sections AC1 lifts out: absent from the home, shipped in
	// the page. CDT-763-F3 ruling T9 retires the Halts/Queue/Checks panels
	// and the lifecycle graph, CDT-868 AC1/AC5 the console's grouped board,
	// and CDT-869 AC9 the route form's page — the start-work overlay ships
	// once, outside the home, and the runs live on the one Runs page.
	for _, id := range []string{`id="run-ticket-backdrop"`, `id="view-chat"`,
		`id="view-runs"`} {
		if strings.Contains(home, id) {
			t.Errorf("the home view ships %s: AC1 moved it behind the nav", id)
		}
		if !strings.Contains(page, id) {
			t.Errorf("%s left the page entirely: it must ride behind the nav", id)
		}
	}

	// The exits: the console rides no nav (CDT-867 AC1 retires its rail row,
	// and the router never paints it); the route form opens from the page
	// headers' Run a ticket verbs, which are the seam CDT-869 fills (T13's
	// rule, re-keyed: the rail carries no route row and the verbs name the
	// hook, not a view).
	for _, want := range []string{
		`id="needs-run-ticket"`, `id="summary-run-ticket"`,
		`id="runs-run-ticket"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page ships no route exit %s", want)
		}
	}
	if strings.Contains(page, `id="nav-console"`) {
		t.Error(`the rail carries a nav-console row: the shell is four rows (CDT-867 AC1)`)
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
		"Why it stopped",
		`<pre id="decision-output"`,
		`<form id="decision-steer-form"`,
		`id="decision-steer-text"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the decision pane ships no %s", want)
		}
	}

	// The cards are the artboard's .opt row (needs.html:29): one flex row of
	// three bordered cards; the recommended card wears the t1 edge and ring.
	if !strings.Contains(cssBlock(t, css, ".choices"), "display: flex") {
		t.Error("style.css ships no flex choice row: the cards are the artboard's .opt row")
	}
	card := cssBlock(t, css, ".choice-card")
	for _, want := range []string{"border-radius: var(--r-card)", "padding: var(--s-3) var(--s-3)", "flex: 1"} {
		if !strings.Contains(card, want) {
			t.Errorf("the choice card CSS lacks %q: the cards are shrinking to buttons", want)
		}
	}
	if !strings.Contains(cssBlock(t, css, ".choice-card.on"),
		"box-shadow: var(--ring)") {
		t.Error("the chosen card carries no t1 ring: the artboard's .opt.on")
	}
	if !strings.Contains(cssBlock(t, css, ":root"),
		"--ring: 0 0 0 1px var(--t1) inset") {
		t.Error(":root declares no --ring wash: the chosen card's ring has no token to ride (AC2)")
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
	// the resume_supported cell, and the no-resume-route tag. CDT-809 AC3
	// puts the gate halt's Answer card behind one eligibility reader, so the
	// card reads choiceAllowed and that reader reads the gate table.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`function choiceCard\(r, c\) \{\s*const allowed = choiceAllowed\(r, c\.verb\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function choiceAllowed\(r, verb\) \{.*if \(verb === ANSWER\) return isGateHalt\(r\);.*`+
			`return allowedActionsFor\(r\)\.some\(\(a\) => a\.verb === verb\);`))
	if !strings.Contains(js, `"no resume route"`) {
		t.Error("a host with no resume route gets no card tag naming the gate")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(allowed && decisionChosenVerb\(r\) === c\.verb\) btn\.classList\.add\("on"\);`))
	// CDT-763-F3 (ruling T5): the footer is the artboard's acts row
	// (needs.html:30) — the chosen verb as the primary, then Cancel. The pane
	// ships no link to the full detail: the inbox row and the rail reach it.
	for _, want := range []string{
		`<button id="decision-act" type="submit" class="b p">`,
		`<button id="decision-cancel" type="button" class="b g">Cancel</button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the decision pane ships no %s: the acts row is the artboard's", want)
		}
	}
	for _, gone := range []string{`id="decision-open"`, `id="decision-steer-send"`} {
		if strings.Contains(page, gone) {
			t.Errorf("the decision pane still ships %s: the acts row retires it (T5)", gone)
		}
	}
}

// AC3, re-cut by CDT-763-F2 (T14): the detail screen is chief-linear's
// detail.html — the "Runs › <id>" crumb with the gate verbs in the head row,
// the content column (title, why prose, the sunk session log, the steer
// input, the premise), and the 300px det pane (the props grid, the activity
// rows).
func TestTheRunDetailMatchesTheArtboard(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	for _, want := range []string{
		`<span id="detail-back" class="crumb-page">Runs</span>`,
		`id="detail-crumb"`,
		`role="group" aria-label="Operator actions"`,
		`<dl id="detail-facts" class="props"`,
		`<ol id="detail-events" class="events">`,
		`class="detail-block output-panel"`,
		`<pre id="detail-output"`,
		`<form id="steer-form"`,
		`id="detail-why"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the run detail ships no %s", want)
		}
	}

	// The det pane is the artboard's 300 px column with the 96 px props grid;
	// the output box is the theme's own sunk log (T15 — the console follows
	// the theme, so the output island is --sunk on --line in both themes).
	if !strings.Contains(cssBlock(t, css, ".detail-det"), "width: var(--l-300)") {
		t.Error("style.css ships not the artboard's 300px det pane (detail.html)")
	}
	if !strings.Contains(cssBlock(t, css, ".props"), "grid-template-columns: var(--l-96) 1fr") {
		t.Error("style.css ships no 96px props grid")
	}
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?m)^\.output \{[^}]*background: var\(--sunk\);`))

	// One token set serves every screen (CDT-763-F2 T15): the run detail
	// scope re-declares no palette.
	if regexp.MustCompile(`body\[data-view="detail"\]\s*\{[^}]*--(bg|accent)\s*:`).MatchString(css) {
		t.Error("the run detail scope re-declares the palette: the per-view scopes died (T15)")
	}

	// The activity rows carry the artboard's parts: the time cell and the
	// row's words (the canvas dot retired with the artboard's own rows).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderEvents\(events\) \{.*el\("span", "ts".*el\("strong", "kind".*el\("span", "note"`))
	// CDT-715-C5 P3-4: the window is the artboard's own — RunDetail.html
	// shows five journal rows. CDT-763-C10 ruling J5 keeps the window at
	// five and names them: the five milestones, newest-wins per effect.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`"run_claimed", "agent\.start", "agent\.premise",\s*"run_progress", "run_halted"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`detailMilestones\(events\)`))
}

// AC4: the visual language is the canvas — light-first, the white/orange
// accent, Inter and JetBrains Mono. docs/mockups/cdt-672/design.css is
// dropped as a reference: no web asset names it.
// CDT-763-F2 (operator ruling, T15/T16): the visual language is chief-linear
// — greys only, one token set (ui.css verbatim), Inter 13px weights 400/600,
// IBM Plex Mono for machine words, and the five state colours the icons read.
func TestTheVisualLanguageIsTheChiefLinearSet(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The light block is ui.css verbatim: the grey set and the five state
	// colours, one token set.
	root := cssBlock(t, css, ":root")
	for _, want := range []string{
		"--app:#fff", "--side:#f8f8f9", "--sunk:#f6f6f7", "--hover:#f1f1f3",
		"--line: #ebebee", "--line-subtle: #e2e2e6", "--t1:#1c1c1f", "--t2:#6b6b74",
		"--t3:#a1a1a9", "--btn: var(--accent)", "--accent: #1c1c1f", "--btn-t:#fff", "--chip:#fff",
		"--q:#9a9aa3", "--run:#d9a520", "--stall:#e07a2e", "--stop:#e5484d",
		"--done:#5e6ad2", "--ok:#30a46c",
	} {
		if !strings.Contains(root, want) {
			t.Errorf("style.css :root lacks %q: the chief-linear light set did not land", want)
		}
	}
	// The dark block is ui.css verbatim.
	dark := cssBlock(t, css, "body.dark")
	for _, want := range []string{
		"--app:#111113", "--side:#0c0c0e", "--sunk:#161618", "--hover:#1c1c1f",
		"--line: #222226", "--line-subtle: #2c2c31", "--t1:#ececef", "--t2:#8e8e97",
		"--t3:#5f5f67", "--btn: var(--accent)", "--accent: #ececef", "--btn-t:#111113", "--chip:#19191c",
	} {
		if !strings.Contains(dark, want) {
			t.Errorf("body.dark lacks %q: the chief-linear dark set did not land", want)
		}
	}

	// Greys only: the canvas colour families are gone from the sheet.
	for _, dead := range []string{"#C2410C", "#EA580C", "#FFF7ED", "#FFEDD5",
		"#9A3412", "#0C0C0E", "#FEF0C7", "#F7C66B", "#7A4A06", "#16A34A",
		"#D97706", "#7AA2F7", "#7DCFA0", "#FF9AA2", "#F2B866"} {
		if strings.Contains(css, dead) {
			t.Errorf("style.css still carries the canvas colour %s: greys only (CDT-763-F2)", dead)
		}
	}
	for _, font := range []string{"Inter", "IBM Plex Mono"} {
		if !strings.Contains(css, font) {
			t.Errorf("style.css carries no %s stack", font)
		}
	}
	// The retired faces die with the canvas: no @font-face names them.
	for _, face := range []string{"JetBrains Mono", "Fraunces", "Space Grotesk"} {
		if strings.Contains(css, `font-family: "`+face+`"`) {
			t.Errorf("style.css still declares the %s face: the canvas typography died (T16)", face)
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
	// spawn-slot wait by this fold order. CDT-789 AC3 splits a halt after that:
	// the named halt's own reading words the row (stateIconKey is the icon
	// half of the same table).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runStateKey\(r\) \{.*isStoppedByYou\(r\).*isStalled\(r\).*key === "halted" \? haltStateKey\(r\) : key;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function haltStateKey\(r\) \{.*HALT_STATE_KEYS\[reason\] \|\| HALT_STATE_FALLBACK`))

	// CDT-789 AC3 words the halts; CDT-790 AC1 retires the state-word rank that
	// ordered them. The stalled reading is the halt fold's own key, and the
	// page's one rank is the runs list's band order, whose needs-you band leads.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const HALT_STATE_KEYS = \{.*workflow_halt: "needs",.*stalled: "stalled",`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const RUN_SORT_GROUPS = RUNS_GROUPS\.map\(\(\[key\]\) => key\);`))
	for _, retired := range []string{"const STATE_ORDER", "function stateRank"} {
		if strings.Contains(js, retired) {
			t.Errorf("app.js ships %s: CDT-790 AC1 retires the state-word rank, so the "+
				"page ships one rank (RUN_SORT_GROUPS)", retired)
		}
	}

	// The inbox names the reason, and the rail's Needs-you count folds
	// through runStateKey (CDT-763-F2 T13: the tally chips retire; the
	// count is the rail row's live em, painted by updateNavNeeds).
	// The inbox names the reason: the stall's sentence is its state word over its
	// own cause clause (CDT-790 AC3 keeps the two parts in one table).
	if stalled := haltCauses(t, js)["stalled"]; stalled[0] != "Stalled" ||
		stalled[1] != "no session progress" {
		t.Errorf("the inbox words the stall %q, want the stalled word over %q",
			stalled[0]+" · "+stalled[1], "no session progress")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function updateNavNeeds\(n\) \{.*dot\.textContent = String\(n\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\).*updateRailCounts\(rows, waiting\)`))

	// The state word (CDT-763-C4 re-pin of the CDT-697 AC5 pin): every
	// screen's state text is the screen's word from STATE_FORMS — a stalled
	// run never reads as the bare journal state. The detail's Status row
	// wears the triage form (the artboard's grey word beside the icon, T14).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function badgeText\(r, form\) \{.*stateForm\(r, form\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderFacts\(d\) \{.*stateForm\(d, "triage"\)`))

	// The stalled state carries its own color token.
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`\[data-state="stalled"\] \{ --st: var\(--st-stalled\); \}`))
}

// CDT-789 AC3: one mapping table words every screen that prints a state, and
// the two new readings wear their own marks. A workflow halt — the run that
// asks a question — reads "Needs a decision" and wears the orange needs mark.
// "Stalled" names only a run with no session progress, "Stopped" only the halt
// the operator chose, and a handshake failure reads "Could not start" with the
// mark of a session that never opened. No state code reaches a screen. The new
// marks are the page's icon language at the 14×14 geometry, one state colour
// each, and the state text beside them stays grey.
func TestTheStateTableWordsAndIconsEveryState(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The four AC3 readings in every screen form. The screens word the reading
	// in their own case: capitalised words on the triage row, the header, the
	// Console's STATE column, the Kanban state line, and the chat aside; the
	// pill and the bar word the same reading in lower case (CDT-763-C4 D1).
	capital := []string{"triage", "header", "console", "kanban", "chat"}
	lower := []string{"pill", "bar"}
	readings := map[string]string{
		"needs":    "Needs a decision",
		"halted":   "Needs a decision",
		"no_start": "Could not start",
		"stalled":  "Stalled",
		"stopped":  "Stopped",
	}
	for _, form := range capital {
		words := jsFormWords(t, js, form)
		for key, want := range readings {
			if words[key] != want {
				t.Errorf("the %s form words %s as %q: AC3 words it %q", form, key, words[key], want)
			}
		}
	}
	for _, form := range lower {
		words := jsFormWords(t, js, form)
		for key, want := range readings {
			if words[key] != strings.ToLower(want) {
				t.Errorf("the %s form words %s as %q: AC3 words it %q",
					form, key, words[key], strings.ToLower(want))
			}
		}
	}

	// The halt's reason picks the reading, and an unnamed reason falls to the
	// question — never to the reason's own code.
	halts := regexp.MustCompile(`(?s)const HALT_STATE_KEYS = \{(.*?)\n\};`).FindStringSubmatch(js)
	if halts == nil {
		t.Fatal("app.js ships no halt-reason to state-key map")
	}
	for _, want := range []string{`workflow_halt: "needs"`, `stalled: "stalled"`,
		`operator_halt: "stopped"`, `handshake_failed: "no_start"`} {
		if !strings.Contains(halts[1], want) {
			t.Errorf("the halt map carries no %s: the halt words the wrong reading", want)
		}
	}
	if jsStringConst(t, js, `const HALT_STATE_FALLBACK = "([^"]+)"`) != "needs" {
		t.Error("an unnamed halt reads no question: the fallback words a state code")
	}
	// The halt's sentence words the same reading as the state cell: the
	// handshake failure never reached a session, so it never wears the generic
	// halted words, and the "Why it halted" block trims its own label off.
	if start := haltCauses(t, js)["handshake_failed"]; start[0] != "Could not start" ||
		start[1] != "the session never opened" {
		t.Errorf("the handshake failure reads %q, want its own word over %q (AC3)",
			start[0]+" · "+start[1], "the session never opened")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function haltWhy\(r\) \{.*replace\(/\^\(Halted\|Stopped\|Stalled\|Could not start\|Needs a decision\) · /`))
	// The icon half of the same table.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function stateIconKey\(r\) \{.*k === "needs" \|\| k === "halted"\) return "needs"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function stateIconKey\(r\) \{.*k === "no_start"\) return "no_start"`))

	// The marks: 14×14 like the five the chief-linear source carries, and one
	// state colour each — the icon carries the colour, the text stays grey.
	icons := regexp.MustCompile(`(?s)const STATE_ICON = \{(.*?)\n\};`).FindStringSubmatch(js)
	if icons == nil {
		t.Fatal("app.js ships no STATE_ICON table")
	}
	marks := map[string]string{}
	for _, e := range regexp.MustCompile(`(?s)(\w+):\s*'(<svg[^']*)'`).FindAllStringSubmatch(icons[1], -1) {
		marks[e[1]] = e[2]
	}
	stateColours := []string{"var(--q)", "var(--run)", "var(--stall)", "var(--stop)", "var(--done)"}
	for _, want := range []struct{ key, colour string }{
		{"needs", "var(--stall)"},
		{"no_start", "var(--stop)"},
		{"stalled", "var(--stall)"},
		{"stopped", "var(--stop)"},
	} {
		src, ok := marks[want.key]
		if !ok {
			t.Errorf("STATE_ICON ships no %s mark", want.key)
			continue
		}
		if !strings.Contains(src, `width="14" height="14" viewBox="0 0 14 14"`) {
			t.Errorf("the %s mark is not the system's 14×14 geometry", want.key)
		}
		if !strings.Contains(src, want.colour) {
			t.Errorf("the %s mark carries no %s", want.key, want.colour)
		}
		for _, other := range stateColours {
			if other != want.colour && strings.Contains(src, other) {
				t.Errorf("the %s mark carries %s: one state colour per mark", want.key, other)
			}
		}
	}

	// The state text beside the mark stays grey in both themes: the two new
	// keys ride the grey state tokens the row paints.
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`\[data-state="needs"\] \{ --st: var\(--st-halted\); \}`))
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`\[data-state="no_start"\] \{ --st: var\(--st-failed\); \}`))
	for _, block := range []string{":root", "body.dark"} {
		body := cssBlock(t, css, block)
		for _, tok := range []string{"--st-halted:", "--st-failed:"} {
			if !strings.Contains(body, tok) {
				t.Errorf("%s defines no %s token: the row's state bar is unreadable in that theme", block, tok)
			}
		}
	}
	// The marks' colours are the system's one set, shared by both themes.
	root := cssBlock(t, css, ":root")
	for _, tok := range []string{"--stall:", "--stop:"} {
		if !strings.Contains(root, tok) {
			t.Errorf("the sheet defines no %s token: the mark carries no colour", tok)
		}
	}

	// No state code reaches a screen: no form words the colon form, and no
	// screen prints the raw journal state.
	for _, form := range append(append([]string{}, capital...), lower...) {
		for key, word := range jsFormWords(t, js, form) {
			if strings.Contains(word, ":") {
				t.Errorf("the %s form words %s as %q: a state code reaches a screen", form, key, word)
			}
		}
	}
	for _, ban := range []string{`", r.state)`, `", d.state)`, "${r.state}", "${d.state}"} {
		if strings.Contains(js, ban) {
			t.Errorf("app.js prints the raw journal state (%s): the screens read the table", ban)
		}
	}
}

// --- CDT-698-C1: the shell — one header, every view one click away -----

// AC1: the rail navigates to every page in one click. CDT-867 AC1 drops it
// from seven rows to four — Needs you (the live open-halt count), Runs (the
// live active-run count), Chat, then the "Summary" section with Today — and
// Board, Timeline, and Console leave the rail: the first two are view modes of
// Runs and the third is gone (SPEC-056 ### CDT-867 AC1, JOURNEY.md § 5). There
// is no route row (the Run-ticket verbs open the seam, T13).
func TestTheHeaderNavigatesEveryViewInOneClick(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	nav := regexp.MustCompile(`(?s)<nav class="viewnav"[^>]*>(.*?)</nav>`).FindStringSubmatch(page)
	if nav == nil {
		t.Fatal("index.html ships no header view nav")
	}
	// The four rows, in order, with the Summary section leading Today.
	var at = -1
	for _, id := range []string{"nav-triage", "nav-runs", "nav-chat", "nav-summary"} {
		where := strings.Index(nav[1], `id="`+id+`"`)
		if where < 0 {
			t.Errorf("the header nav lacks the %s button", id)
			continue
		}
		if where < at {
			t.Errorf("the header nav puts %s out of order: the rail is Needs you, Runs, Chat, Today", id)
		}
		at = where
	}
	if n := strings.Count(nav[1], "<button"); n != 4 {
		t.Errorf("the header nav carries %d rows, want the shell's four (CDT-867 AC1)", n)
	}
	for _, gone := range []string{"nav-board", "nav-kanban", "nav-timeline",
		"nav-console", "nav-route"} {
		if strings.Contains(nav[1], `id="`+gone+`"`) {
			t.Errorf("the header nav carries the %s row: the rail is four rows (CDT-867 AC1)", gone)
		}
	}
	// The two live counts ride their rows (AC1).
	for _, want := range []string{`id="nav-needs-dot"`, `id="nav-runs-dot"`} {
		if !strings.Contains(nav[1], want) {
			t.Errorf("the header nav carries no %s: the row prints no live count", want)
		}
	}
	if !strings.Contains(nav[1], `<div class="nav-sec" aria-hidden="true">Summary</div>`) {
		t.Error(`the header nav ships no "Summary" section: Today rides it (AC1)`)
	}
	// Every view section ships closed (built since C7; the epic has no
	// placeholder left).
	for _, id := range []string{"view-summary", "view-runs", "view-chat"} {
		mustMatch(t, "index.html", page,
			regexp.MustCompile(`<section id="`+id+`"[^>]*hidden[^>]*>`))
	}
	// One table drives the nav: the views that own a row name it, and the
	// Runs page's two secondary modes name none (they ride the Runs row).
	table := regexp.MustCompile(`(?s)const VIEWS = \[(.*?)\];`).FindStringSubmatch(js)
	if table == nil {
		t.Fatal("app.js ships no VIEWS table")
	}
	rows := []string{
		`["summary", "nav-summary", "view-summary"],`,
		`["triage", "nav-triage", ""],`,
		`["runs", "nav-runs", "view-runs"],`,
		`["chat", "nav-chat", "view-chat"],`,
	}
	prev := -1
	for _, want := range rows {
		at := strings.Index(table[1], want)
		if at < 0 {
			t.Errorf("the VIEWS table ships no %s: the view has no row or section", want)
			continue
		}
		if at < prev {
			t.Errorf("the VIEWS table puts %s out of order", want)
		}
		prev = at
	}
	if strings.Contains(table[1], "nav-console") || strings.Contains(table[1], `"console",`) {
		t.Error(`the VIEWS table carries the console view: the shell has no console page (CDT-867 AC1)`)
	}
	// The Runs row is current for the Runs page and for an open run
	// (CDT-868 AC1: the three modes are one view, so the map names one row;
	// CDT-870 AC1 retires the detail's own view, so the map names no detail
	// view and the overlay leaves the rail's mark where it was).
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)const RAIL_ROW = \{\s*runs: "runs",\s*\};`))
	// The row's element id rides the same table the conformance lanes read
	// (CDT-867 AC1, Copy-extract): one mark, one map.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)const RAIL_ROW_ID = \{\s*`+
			`summary: "nav-summary", triage: "nav-triage", chat: "nav-chat",\s*`+
			`runs: "nav-runs",\s*\};`))
	for _, retired := range []string{`detail: "runs"`, `detail: "nav-runs"`,
		`"detail", "nav-detail"`} {
		if strings.Contains(js, retired) {
			t.Errorf("app.js ships the retired detail-view row %s: the run detail is an "+
				"overlay (CDT-870 AC1)", retired)
		}
	}
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function showView\(view\) \{.*?document\.body\.dataset\.view = view;`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function showView\(view\) \{.*?const railRow = RAIL_ROW_ID\[view\] \|\| "";`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function showView\(view\) \{.*?if \(id === railRow\) \$\(id\)\.setAttribute\("aria-current", "page"\);`))
	// The lanes read the tables off the page, so no lane mirrors the shell.
	for _, tbl := range []string{"PAGE_HEADS", "RAIL_ROW", "RAIL_ROW_ID",
		"RUNS_MODE_PATHS", "RUNS_MODES"} {
		mustMatch(t, "app.js", js,
			regexp.MustCompile(`(?m)^window\.`+tbl+` = `+tbl+`;$`))
	}
	// A view hides the home behind it. The route view is gone (CDT-869 AC9):
	// the dialog is an overlay and rides no view switch. CDT-870 AC1 retires
	// the run-detail view the same way — the overlay rides its own attribute.
	for _, view := range []string{"summary", "runs", "chat"} {
		mustMatch(t, "style.css", css,
			regexp.MustCompile(`body\[data-view="`+view+`"\] #board[ ,]`))
	}
	if strings.Contains(css, `body[data-view="detail"]`) {
		t.Error(`style.css keeps a body[data-view="detail"] page branch: the run detail ` +
			"is an overlay over the Runs page, not a page of its own (CDT-870 AC1)")
	}
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`body:not\(\[data-run-detail="open"\]\) #detail[ ,\n]`))
}

// AC3: the dark theme is the Console artboard's — its colors read off
// docs/mockups/chief-ui-canvas/Console.dc.html (artboard 02), with the
// mono type for ids and output carried by the bundled JetBrains Mono.
// CDT-763-F2 (T15): the dark theme is the chief-linear dark set, and the
// Console follows the theme — the per-view scopes and the separate dark
// terminal are gone, so every screen switches together.
func TestTheDarkThemeIsTheChiefLinearSet(t *testing.T) {
	css := webAsset(t, "style.css")
	dark := cssBlock(t, css, "body.dark")
	for _, token := range []string{
		"--app:#111113", "--side:#0c0c0e", "--sunk:#161618", "--hover:#1c1c1f",
		"--line: #222226", "--line-subtle: #2c2c31", "--t1:#ececef", "--t2:#8e8e97",
		"--t3:#5f5f67", "--btn: var(--accent)", "--accent: #ececef", "--btn-t:#111113", "--chip:#19191c",
	} {
		if !strings.Contains(dark, token) {
			t.Errorf("body.dark lacks the chief-linear token %q", token)
		}
	}
	// The per-view scopes are gone: one token set — no body[data-view]
	// block re-declares the palette (T15 — every screen switches together;
	// the board scope died with the shared rail, T13).
	for _, scope := range []string{`body[data-view="runs"]`, `body[data-view="runs"][data-runs-mode="list"]`,
		`body[data-view="runs"][data-runs-mode="board"]`, `body[data-view="runs"][data-runs-mode="timeline"]`, `body[data-view="chat"]`,
		`body[data-view="detail"]`, `body[data-view="summary"]`} {
		if regexp.MustCompile(regexp.QuoteMeta(scope) + `\s*\{[^}]*--(bg|text)\s*:`).MatchString(css) {
			t.Errorf("%s re-declares the palette: the per-view scope died (T15)", scope)
		}
	}
	// The output island follows the theme: the Console's separate dark
	// terminal (--out-bg #0C0C0E always-dark) is gone.
	for _, theme := range []string{":root", "body.dark"} {
		block := cssBlock(t, css, theme)
		if strings.Contains(block, "#0C0C0E") {
			t.Errorf("%s carries the always-dark output token: the console follows the theme (T15)", theme)
		}
	}

	// The console's run-row marker is dynamic — the strip sheds it while
	// another view is up, and every activation path calls it, so the shared
	// DOM never ships two run-row owners.
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	// CDT-868 AC5 retires the Console's run cards, so the artboard's run-row
	// marker has one owner in the shipped DOM: the Runs list's row, painted by
	// one writer. The dynamic shed (markConsoleRunRows) retired with the
	// second owner, and nothing ships a static copy of the marker.
	if n := strings.Count(js, `data-conf="run-row"`); n != 1 {
		t.Errorf("app.js paints the run-row marker %d times, want the Runs list's one: "+
			"the shared DOM must have one run-row owner", n)
	}
	if strings.Contains(js, "markConsoleRunRows") {
		t.Error("app.js still ships markConsoleRunRows: the console's run cards are gone (CDT-868 AC5)")
	}
	if strings.Contains(page, `data-conf="run-row"`) {
		t.Error(`index.html ships a static data-conf="run-row": the marker is painted on the row`)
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
		"ibm-plex-mono-regular.woff2"} {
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

// runsFixtureTitles is the store H1 of every ticket the Runs fixture names —
// the title each row serves through the fold's backfill (SPEC-045 ### CDT-789
// AC1), keyed by ticket, and planted by plantFixtureStore.
var runsFixtureTitles = map[string]string{
	"CDT-690": "Web UI v2: operator actions, run detail, design pass",
	"CDT-691": "Progress row for a silent run",
	"CDT-693": "The session beat on the Console",
	"CDT-694": "No-progress flag for a silent run",
	"CDT-695": "Steer a Grok run with a note",
	"CDT-696": "Deliver the premise to the session",
	"CDT-697": "Two-pane triage home",
}

// runsFixtureJSON is the /v1/runs answer the CDT-698-C2 report ships with:
// the six Grok runs the operator stopped on purpose and the one run that
// finished. The bytes are the served shape —
// TestTheRunsFixtureIsTheServedRunShape replays the same runs through the
// journal and pins the served row's fields against them.
const runsFixtureJSON = `{
  "runs": [
    {"run_id": "cdt-691-progress-row", "state": "halted:operator_halt", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T06:41:02Z"}, {"kind": "run_started", "ts": "2026-11-29T07:41:02Z"}, {"kind": "run_halted", "ts": "2026-11-29T08:41:02Z"}], "ticket": "CDT-691",
     "title": "Progress row for a silent run",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T08:41:02Z",
     "halt": {"run_id": "cdt-691-progress-row", "seq": 14, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418823)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T08:41:02Z", "notified": true},
     "slot": "released", "phase": "implement", "runner_type": "container",
     "premise": "/orchestrate CDT-691 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-693-session-beat", "state": "halted:operator_halt", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T06:33:47Z"}, {"kind": "run_started", "ts": "2026-11-29T07:33:47Z"}, {"kind": "run_halted", "ts": "2026-11-29T08:33:47Z"}], "ticket": "CDT-693",
     "title": "The session beat on the Console",
     "owner": "chiefd", "model": "sonnet", "stint": 2, "last_heartbeat_ts": "2026-11-29T08:33:47Z",
     "halt": {"run_id": "cdt-693-session-beat", "seq": 21, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418790)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T08:33:47Z", "notified": true},
     "slot": "released", "phase": "review", "runner_type": "container",
     "premise": "/orchestrate CDT-693 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-694-no-progress", "state": "halted:operator_halt", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T06:20:11Z"}, {"kind": "run_started", "ts": "2026-11-29T07:20:11Z"}, {"kind": "run_halted", "ts": "2026-11-29T08:20:11Z"}], "ticket": "CDT-694",
     "title": "No-progress flag for a silent run",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T08:20:11Z",
     "halt": {"run_id": "cdt-694-no-progress", "seq": 9, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418712)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T08:20:11Z", "notified": true},
     "slot": "released", "phase": "implement", "runner_type": "container",
     "premise": "/orchestrate CDT-694",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-695-steer-note", "state": "halted:operator_halt", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T05:58:30Z"}, {"kind": "run_started", "ts": "2026-11-29T06:58:30Z"}, {"kind": "run_halted", "ts": "2026-11-29T07:58:30Z"}], "ticket": "CDT-695",
     "title": "Steer a Grok run with a note",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T07:58:30Z",
     "halt": {"run_id": "cdt-695-steer-note", "seq": 17, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418601)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T07:58:30Z", "notified": true},
     "slot": "released", "phase": "implement", "runner_type": "container",
     "premise": "/orchestrate CDT-695 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-696-premise-delivery", "state": "halted:operator_halt", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T05:41:55Z"}, {"kind": "run_started", "ts": "2026-11-29T06:41:55Z"}, {"kind": "run_halted", "ts": "2026-11-29T07:41:55Z"}], "ticket": "CDT-696",
     "title": "Deliver the premise to the session",
     "owner": "chiefd", "model": "sonnet", "stint": 3, "last_heartbeat_ts": "2026-11-29T07:41:55Z",
     "halt": {"run_id": "cdt-696-premise-delivery", "seq": 33, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418544)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T07:41:55Z", "notified": true},
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-696 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-697-two-pane-triage", "state": "halted:operator_halt", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T05:12:09Z"}, {"kind": "run_started", "ts": "2026-11-29T06:12:09Z"}, {"kind": "run_halted", "ts": "2026-11-29T07:12:09Z"}], "ticket": "CDT-697",
     "title": "Two-pane triage home",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T07:12:09Z",
     "halt": {"run_id": "cdt-697-two-pane-triage", "seq": 12, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418402)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T07:12:09Z", "notified": true},
     "slot": "released", "phase": "review", "runner_type": "container",
     "premise": "/orchestrate CDT-697 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-690-web-ui-v2", "state": "completed", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T04:40:00Z"}, {"kind": "run_started", "ts": "2026-11-29T05:40:00Z"}, {"kind": "run_completed", "ts": "2026-11-29T06:40:00Z"}], "ticket": "CDT-690",
     "title": "Web UI v2: operator actions, run detail, design pass",
     "owner": "chiefd", "model": "sonnet", "stint": 4, "last_heartbeat_ts": "2026-11-29T06:40:00Z",
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-690 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false}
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

// plantFixtureStore points the record root at a bare temp dir and writes one
// backlog item per ticket, whose H1 is the title the fixture rows carry
// (SPEC-045 ### CDT-789 AC1). The fixture chief's fold reads the store through
// the same M8 seam a live chiefd does, so the fixture's title is a store H1 the
// fold backfills — the served shape, never an invented field — and the lane
// reads a planted store instead of the developer's.
func plantFixtureStore(t *testing.T, titles map[string]string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("DEVTEAM_MROOT", root)
	dir := filepath.Join(root, ".claude", "backlog")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for id, title := range titles {
		body := fmt.Sprintf("---\nkind: ticket\n---\n\n# %s\n\n**Status**: DONE\n", title)
		if err := os.WriteFile(filepath.Join(dir, id+".md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// seedStoppedRunsChief is fixtureChief over a journal that carries one run per
// id: claimed, started, then halted with the reason the stop verb names
// (operator_halt) — the same rows the agent's stop path writes — plus one run
// that completed. The AC4 fixture is measured against what this chief serves.
func seedStoppedRunsChief(t *testing.T, stoppedIDs []string, completedID string) *chief.Chief {
	t.Helper()
	plantFixtureStore(t, runsFixtureTitles)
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
		chief.WithVersion(fixtureVersion, fixtureCommit))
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
// halt reason the operator owns and the plain-language reading of each named
// halt. The needs-you set is not a page rule: from CDT-788 AC1 the page reads
// the served `needs_operator` field, so the reading below takes it off the
// fixture row, exactly as the page does. CDT-763-C2 AC1's urgency order retired
// with CDT-790 AC1: sortRuns orders every screen's rows and RUN_SORT_GROUPS is
// the page's only rank.
type inboxRules struct {
	operatorReason string
	readings       map[string]string
}

func inboxRulesFor(t *testing.T, js string) inboxRules {
	t.Helper()
	body := regexp.MustCompile(`(?s)function waitsOnOperator\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no waitsOnOperator rule")
	}
	// CDT-788 AC1: the needs-you rule is the server's. The page reads the
	// served `needs_operator` field and ships no state list of its own, so the
	// lift reads the rule's body and the reading comes from the fixture row.
	// CDT-763-F2's stopped-inclusion (ruling L2.2/T5.6) is reversed: a halt the
	// operator chose is Done-side history (R3).
	if !strings.Contains(body[1], "r.needs_operator === true") {
		t.Error("waitsOnOperator is not the served needs_operator reading: the page " +
			"carried a copy of the live-work rule (CDT-788 AC1)")
	}
	return inboxRules{
		operatorReason: jsStringConst(t, js, `const OPERATOR_HALT = "([^"]+)"`),
		readings:       haltReadings(t, js),
	}
}

// haltCauses lifts the shipped HALT_CAUSES table: each named halt reason's state
// word and its own cause clause (CDT-790 AC3). The lane applies the same table
// the page does, so it never lifts a sentence to cut a prefix out of it.
func haltCauses(t *testing.T, js string) map[string][2]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const HALT_CAUSES = \{(.*?)\n\};`).
		FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no HALT_CAUSES table")
	}
	out := map[string][2]string{}
	for _, m := range regexp.MustCompile(`(\w+): \{ word: "([^"]*)", cause: "([^"]*)" \}`).
		FindAllStringSubmatch(block[1], -1) {
		out[m[1]] = [2]string{m[2], m[3]}
	}
	if len(out) == 0 {
		t.Fatal("HALT_CAUSES words no halt reason")
	}
	return out
}

// haltReadings is HALT_READINGS as app.js composes it: the state word, the
// separator, and the cause clause.
func haltReadings(t *testing.T, js string) map[string]string {
	t.Helper()
	// The pin covers the composed sentence, not just the table it maps: the
	// template literal IS the "word · cause" shape the mirror composes below.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const HALT_READINGS = Object\.fromEntries\(\s*Object\.entries\(HALT_CAUSES\)\s*`+
			`\.map\(\(\[reason, \{ word, cause \}\]\) => \[reason, `+"`"+
			`\$\{word\} · \$\{cause\}`+"`"+`\]`))
	out := map[string]string{}
	for reason, parts := range haltCauses(t, js) {
		out[reason] = parts[0] + " · " + parts[1]
	}
	return out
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
			// The page's runStateKey fold is what keys the row (CDT-763-F2
			// L2.2/T5.6: the stopped fold is unconditional — the run the
			// operator stopped is its own state and joins the needs-you set).
			key = "stopped"
			label = rules.readings[r.Halt.Reason]
		}
		reading := inboxReading{row: r, key: key, label: label}
		// CDT-788 AC1: the needs-you reading is the served field. The fixture
		// row carries it the way the API serves it, and the page folds it.
		reading.needsYou = r.NeedsOperator
		out = append(out, reading)
	}
	return out
}

// CDT-790 AC1 — the page's one sort, read through the tables it ships. The
// lane runs no JS runtime, so the proofs apply the shipped data tables
// (RUNS_GROUPS, RUN_EVENT_FIELDS) to the fixture rows, the way readInbox
// applies the shipped HALT_CAUSES. RUN_SORT_GROUPS is RUNS_GROUPS' key column,
// so the lane reads the bands once and takes their order from them.

// bandRule is one RUNS_GROUPS entry, lifted: its key, the state keys its test
// names, whether the band is the served needs_operator reading, and whether it
// sheds a row the needs reading claims.
type bandRule struct {
	key           string
	keys          []string
	needsOperator bool
	excludesNeeds bool
}

func jsRunBands(t *testing.T, js string) []bandRule {
	t.Helper()
	block := regexp.MustCompile(`(?s)const RUNS_GROUPS = \[(.*?)\n\];`).
		FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no RUNS_GROUPS table")
	}
	var out []bandRule
	var cur []string
	flush := func() {
		text := strings.Join(cur, "\n")
		cur = nil
		if !strings.Contains(text, `["`) {
			return
		}
		head := regexp.MustCompile(`(?m)^\s*\["([a-z-]+)"`).FindStringSubmatch(text)
		if head == nil {
			t.Fatalf("a RUNS_GROUPS entry names no band key: %s", text)
		}
		band := bandRule{key: head[1]}
		for _, m := range regexp.MustCompile(`key === "([a-z_]+)"`).
			FindAllStringSubmatch(text, -1) {
			band.keys = append(band.keys, m[1])
		}
		band.needsOperator = strings.Contains(text, "=> r.needs_operator === true")
		band.excludesNeeds = strings.Contains(text, `needs_operator === true) return false`)
		out = append(out, band)
		cur = nil
	}
	for _, line := range strings.Split(block[1], "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), `["`) {
			flush()
		}
		cur = append(cur, line)
	}
	flush()
	if len(out) == 0 {
		t.Fatal("RUNS_GROUPS names no band")
	}
	return out
}

// jsActiveRowBody is isActiveRow's rule as app.js ships it. The page's Active
// membership is lifted here once, for every test that reads it (SPEC-003
// copy-extract).
func jsActiveRowBody(t *testing.T, js string) string {
	t.Helper()
	body := regexp.MustCompile(`(?s)function isActiveRow\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no isActiveRow rule")
	}
	return body[1]
}

// jsActiveRowKeys is the live state keys isActiveRow names.
func jsActiveRowKeys(t *testing.T, js string) []string {
	t.Helper()
	var keys []string
	for _, m := range regexp.MustCompile(`key === "([a-z_]+)"`).
		FindAllStringSubmatch(jsActiveRowBody(t, js), -1) {
		keys = append(keys, m[1])
	}
	return keys
}

// jsTicketRows applies the page's ticket fold to served rows. The Go lane has
// no JS runtime, so both callers use this one model of the pinned predicate
// (Copy-extract); a halted row needs its halt report, just as the shared JS
// helper and chief's fold require one.
func jsTicketRows(t *testing.T, rows []chief.RunDetail) []chief.RunDetail {
	t.Helper()
	isLiveRow := func(r chief.RunDetail) bool {
		if r.Archived {
			return false
		}
		key := jsStateKey(r.State)
		if key == "running" || key == "claimed" || key == "suspended" {
			return true
		}
		return key == "halted" && r.Halt != nil && r.Halt.Reason != "operator_halt"
	}
	folded := make([]chief.RunDetail, 0, len(rows))
	for _, r := range rows {
		if r.SupersededBy == "" || isLiveRow(r) {
			folded = append(folded, r)
		}
	}
	return folded
}

// bandKeyOf is the band one row rides: the first band whose shipped test claims
// it, which is app.js's runGroupKey.
func bandKeyOf(bands []bandRule, b inboxReading) string {
	for _, band := range bands {
		if band.needsOperator {
			if b.needsYou {
				return band.key
			}
			continue
		}
		if band.excludesNeeds && b.needsYou {
			continue
		}
		for _, k := range band.keys {
			if k == b.key {
				return band.key
			}
		}
	}
	return ""
}

// bandKeys is RUN_SORT_GROUPS as the lane reads it: RUNS_GROUPS' key column in
// the runs list's own order, which is the array app.js derives with one map.
func bandKeys(t *testing.T, js string) []string {
	t.Helper()
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const RUN_SORT_GROUPS = RUNS_GROUPS\.map\(\(\[key\]\) => key\);`))
	var out []string
	for _, band := range jsRunBands(t, js) {
		out = append(out, band.key)
	}
	return out
}

// jsEventFields lifts RUN_EVENT_FIELDS: each served timestamp as the pair
// [the object holding it, the field on it] that app.js names.
func jsEventFields(t *testing.T, js string) [][2]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const RUN_EVENT_FIELDS = \[(.*?)\];`).
		FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no RUN_EVENT_FIELDS table")
	}
	var out [][2]string
	for _, m := range regexp.MustCompile(`\["([a-z_]*)", "([a-z_]+)"\]`).
		FindAllStringSubmatch(block[1], -1) {
		out = append(out, [2]string{m[1], m[2]})
	}
	if len(out) == 0 {
		t.Fatal("RUN_EVENT_FIELDS names no served timestamp")
	}
	return out
}

// runEventStampMs is app.js's runEventStamp: the newest of the timestamps the
// shipped field list names, and false when the row carries none.
func runEventStampMs(t *testing.T, r chief.RunDetail, fields [][2]string) (int64, bool) {
	t.Helper()
	var best time.Time
	found := false
	for _, pair := range fields {
		var raw string
		switch {
		case pair[0] == "" && pair[1] == "last_heartbeat_ts":
			raw = r.LastHeartbeatTS
		case pair[0] == "halt" && pair[1] == "ts":
			if r.Halt != nil {
				raw = r.Halt.TS
			}
		default:
			t.Fatalf("RUN_EVENT_FIELDS names %s.%s, which the served row shape does not carry",
				pair[0], pair[1])
		}
		if raw == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			t.Fatalf("the row %s carries the unreadable time %q: %v", r.RunID, raw, err)
		}
		if !found || at.After(best) {
			best, found = at, true
		}
	}
	if !found {
		return 0, false
	}
	return best.UnixMilli(), true
}

// sortReadings is app.js's sortRuns over the lifted tables: the group order
// Needs you, Running, Queued, Done, newest journal event first inside a group,
// and the run id's code-point order breaking equal stamps (CDT-790 AC1).
func sortReadings(t *testing.T, js string, readings []inboxReading) []inboxReading {
	t.Helper()
	groups := bandKeys(t, js)
	bands := jsRunBands(t, js)
	fields := jsEventFields(t, js)
	type keyed struct {
		row    inboxReading
		rank   int
		stamp  int64
		stampd bool
	}
	list := make([]keyed, 0, len(readings))
	for _, b := range readings {
		rank := len(groups)
		for i, g := range groups {
			if g == bandKeyOf(bands, b) {
				rank = i
				break
			}
		}
		stamp, ok := runEventStampMs(t, b.row, fields)
		list = append(list, keyed{row: b, rank: rank, stamp: stamp, stampd: ok})
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.stampd != b.stampd {
			return a.stampd
		}
		if a.stamp != b.stamp {
			return a.stamp > b.stamp
		}
		return a.row.row.RunID < b.row.row.RunID
	})
	out := make([]inboxReading, 0, len(list))
	for _, k := range list {
		out = append(out, k.row)
	}
	return out
}

// sortRowsFor applies the page's one sort to served rows.
func sortRowsFor(t *testing.T, js string, rows []chief.RunDetail) []chief.RunDetail {
	t.Helper()
	sorted := sortReadings(t, js, readInbox(inboxRulesFor(t, js), rows))
	out := make([]chief.RunDetail, 0, len(sorted))
	for _, b := range sorted {
		out = append(out, b.row)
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
		// CDT-788 AC1: the needs-you reading is served, and the fixture
		// recorded it. An operator halt reads false (R3: it is Done-side
		// history) and the journal replay must answer the same.
		if s.NeedsOperator != want.NeedsOperator {
			t.Errorf("served %s needs_operator = %v, the fixture reads %v",
				s.RunID, s.NeedsOperator, want.NeedsOperator)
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

// AC4 (CDT-788, reversing CDT-763-F2 ruling L2.2/T5.6): a run the operator
// stopped reads "Stopped · by you", ranks below every run that needs a word
// more urgently, and is absent from the "Needs you" badge — the halt the
// operator chose is Done-side history (R3), so it asks nothing. Rendered from
// the AC4 fixture.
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
		// R3/AC4: the halt the operator chose is Done-side history — the badge
		// never counts it and the row carries no needs-you marker.
		if b.needsYou {
			t.Errorf("row %s: a run the operator stopped counts in the Needs-you badge (CDT-788 AC4)", b.row.RunID)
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
		t.Errorf("the badge counts %d runs for the fixture, want none: every row is a halt you chose or a shipped run (CDT-788 AC4)", counted)
	}

	// The badge is the needs-you count and nothing else; the completed run is
	// not listed.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`\$\("inbox-count"\)\.textContent = String\(waiting\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`rows\.filter\(\(r\) => runStateKey\(r\) !== "completed"\)`))

	// The order (CDT-790 AC1): the bands are the page's one rank, and the run
	// you stopped rides the Done band — below every band that waits on the
	// operator and below the live bands (Triage.dc.html's reading stands as band
	// membership now that the state-word rank is retired).
	bands := jsRunBands(t, js)
	bandRank := func(key string) int {
		for i, s := range bandKeys(t, js) {
			if s == key {
				return i
			}
		}
		t.Fatalf("the page ships no %q band", key)
		return -1
	}
	stoppedBand := bandKeyOf(bands, inboxReading{key: "stopped"})
	for _, ahead := range []string{"needs-you", "running", "suspended"} {
		if bandRank(stoppedBand) <= bandRank(ahead) {
			t.Errorf("the run you stopped rides the %s band at or above %s: the run you stopped "+
				"leads the bands that need you (CDT-788 AC4, CDT-790 AC1)", stoppedBand, ahead)
		}
	}

	// The row: the needs-you marker belongs to a run that waits, and the run
	// you stopped waits for nothing (CDT-788 AC4). The artboard's rows are
	// borderless — the selection is the hover wash (.it.sel, needs.html:8) and
	// the meta word carries the reading.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`if \(waitsOnOperator\(r\)\) row\.dataset\.needs = "you";`))
	row := cssBlock(t, css, ".inbox-row")
	if strings.Contains(row, "border-left: 3px") {
		t.Error("the inbox row keeps the canvas highlight bar: the artboard's .it is borderless (T13)")
	}
}

// AC2 and AC4 (CDT-788): the decision pane opens for every run that waits on
// the operator, and the run the operator stopped is not one of them — CDT-788
// R3 reverses CDT-763-F2 ruling L2.2/T5.6, so a halt you chose is Done-side
// history and the pane answers the calm empty state instead. The finished run
// asks nothing either.
func TestTheDecisionPaneOpensOnlyForARunThatWaitsOnYou(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	rules := inboxRulesFor(t, js)

	// One rule for the badge, the row, and the pane: the pane's source list is
	// the needs-you filter, so the pane answers exactly the runs that wait.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDecision\(rows\) \{.*inboxRows\(rows\)\.filter\(waitsOnOperator\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*filter\(waitsOnOperator\)`))

	// A row that does not wait opens the run detail, where its verbs live.
	handler := regexp.MustCompile(`(?s)\$\("inbox-list"\)\.addEventListener\("click", (?:async )?\(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no inbox-list click handler")
	}
	if !strings.Contains(handler[1], "waitsOnOperator") || !strings.Contains(handler[1], "openDetail") {
		t.Error("the inbox click handler sends a run that does not wait on you nowhere: it must open the run detail")
	}

	// The fixture's six stops were the operator's own, and the seventh run
	// shipped: the page leaves none of them in the needs-you set (AC4).
	board := readInbox(rules, fixtureRunsRows(t))
	waiting := 0
	for _, b := range board {
		if b.needsYou {
			waiting++
		}
	}
	if waiting != 0 {
		t.Fatalf("the fixture leaves %d runs waiting on the operator, want none (CDT-788 AC4)", waiting)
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

	// The subject is the ticket plus the first line of the run's title — the
	// store H1 the workflow journaled — never a bare run id and never a guess
	// (CDT-763-C3). CDT-789 AC1 retires the premise from the chain: a ticket
	// route's premise is its composed command, so it words no row.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function subjectOf\(r\) \{.*firstLine\(r\.title\)`))
	// The meta line is the runs row's one reader (CDT-763-F2 QA F7,
	// needs.html:8): "Stalled, 1 retry left", "Stopped by you", "After
	// CDT-672". The host leaves the line — the runs row's chip wears it, and
	// the needs artboard draws none.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function inboxMeta\(r\) \{.*return runsMeta\(r\)`))
	// The retry count is a fact about a budget: the row says nothing about
	// retries where no budget above 0 exists.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`if \(\(isHaltKey\(k\) \|\| k === "stalled"\) && r\.halt && r\.halt\.retry_budget > 0\) \{`))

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

// CDT-763-C3: the row subject reads the run's title first — the store H1 the
// workflow journaled — over the premise, falls back to the ticket id alone,
// and hides a subject that would duplicate the id line. "attempt 1" is never
// a title: the attempt suffix survives only where the run id names one
// beyond the first.
func TestTheRowSubjectReadsTheRunTitle(t *testing.T) {
	js := webAsset(t, "app.js")
	// CDT-763-F3 ruling T1: the id slot is runKey (the ticket, "probe" for a
	// ticket-less run) and the subject is the journaled H1's first line
	// verbatim — stripIdPrefix's prefix-eat is retired, so "CDT-600 dogfood"
	// reads as runs.html:3 draws it.
	key := regexp.MustCompile(`(?s)function runKey\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if key == nil {
		t.Fatal("app.js ships no runKey rule")
	}
	if !strings.Contains(key[1], "r.ticket") {
		t.Errorf(`runKey reads no "the row's ticket first": %s`, key[1])
	}
	if jsStringConst(t, js, `const PROBE_KEY = "([^"]+)"`) != "probe" {
		t.Error(`runKey's ticket-less word is not the artboard's "probe"`)
	}
	subject := regexp.MustCompile(`(?s)function subjectOf\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if subject == nil {
		t.Fatal("app.js ships no subjectOf rule")
	}
	for _, want := range []string{
		"firstLine(r.title)",
		"runKey(r)",
		`s.toLowerCase() === key.toLowerCase()`,
	} {
		if !strings.Contains(subject[1], want) {
			t.Errorf("the row subject carries no %s", want)
		}
	}
	// The row's bound is the only thing runSubject adds: the dedup lives once,
	// in subjectOf (SPEC-003 copy-extract, CDT-806 QA round 1).
	rowSubject := regexp.MustCompile(`(?s)function runSubject\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if rowSubject == nil {
		t.Fatal("app.js ships no runSubject rule")
	}
	if !strings.Contains(rowSubject[1], "clip(subjectOf(r), ROW_TITLE_CHARS)") {
		t.Error("the row subject is not subjectOf bounded to the row")
	}
	// CDT-789 AC1: the composed command is dead as a title — the subject chain
	// reads the journaled title alone, and an unresolved title leaves the row
	// reading the key.
	if strings.Contains(subject[1], "r.premise") {
		t.Error("the row subject still falls back to the premise: the command renders as a title (CDT-789 AC1)")
	}
	if strings.Contains(subject[1], "stripIdPrefix") {
		t.Error("the row subject still eats a leading id: ruling T1 words the H1 verbatim")
	}
	line := regexp.MustCompile(`(?s)function runSubjectLine\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if line == nil {
		t.Fatal("app.js ships no runSubjectLine rule")
	}
	if !strings.Contains(line[1], "r.attempt > 1") {
		t.Error("the subject line carries no attempt suffix for a -rN run")
	}
	if strings.Contains(line[1], "attempt ${r.attempt || 1}") {
		t.Error(`the row subject still falls back to "attempt 1" as a title`)
	}
	// The composite a row with no id cell of its own prints the key over the
	// subject, and hides the subject where it duplicates the key.
	composite := regexp.MustCompile(`(?s)function inboxTitle\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if composite == nil {
		t.Fatal("app.js ships no inboxTitle rule")
	}
	for _, want := range []string{"runKey(r)", "runSubjectLine(r)"} {
		if !strings.Contains(composite[1], want) {
			t.Errorf("the composite title reads no %s", want)
		}
	}
}

// CDT-789 AC5: a run the journal gives no ticket reads a word. The setup
// probe's run — the run whose start record names the native runner, no host
// CLI — reads "probe"; every other ticket-less run (a new-work route's run,
// hosted by a host CLI) reads "ad hoc". The slug reaches the page in its two
// labeled places — Run detail's "Run id" prop and the Console's run column —
// unchanged.
func TestATicketlessRunReadsProbeOrAdHoc(t *testing.T) {
	js := webAsset(t, "app.js")
	if jsStringConst(t, js, `const AD_HOC_KEY = "([^"]+)"`) != "ad hoc" {
		t.Error(`the word for a hosted run with no ticket is not "ad hoc"`)
	}
	if jsStringConst(t, js, `const NATIVE_HOST = "([^"]+)"`) != "native" {
		t.Error("app.js names the probe's runner reading in no constant")
	}
	key := regexp.MustCompile(`(?s)function runKey\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if key == nil {
		t.Fatal("app.js ships no runKey rule")
	}
	for _, want := range []string{"r.ticket", "r.host === NATIVE_HOST", "PROBE_KEY", "AD_HOC_KEY"} {
		if !strings.Contains(key[1], want) {
			t.Errorf("runKey carries no %s: %s", want, key[1])
		}
	}
	if strings.Contains(key[1], "run_id") {
		t.Error("a ticket-less run prints its slug: the slug has two labeled homes")
	}

	// The staged lane feeds the discriminator the facts it reads: the two
	// probe runs of the conformance dataset are ticket-less and name the
	// native runner on their start intent, so they keep the artboard's
	// "probe" word (runs.html:9, kanban.html, today.html).
	type fixtureRow struct {
		RunID   string          `json:"run_id"`
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
	}
	raw, err := os.ReadFile(filepath.Join("web", "conformance", "fixture.json"))
	if err != nil {
		t.Fatalf("the conformance fixture is unreadable: %v", err)
	}
	var doc struct {
		Events []fixtureRow `json:"events"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("the conformance fixture is not the journal shape: %v", err)
	}
	events := doc.Events
	ticketless := map[string]bool{}
	for _, ev := range events {
		if ev.Kind != string(journal.KindRunClaimed) {
			continue
		}
		var p struct {
			Ticket string `json:"ticket"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil {
			t.Fatalf("the %s row is not the journal shape", ev.Kind)
		}
		if p.Ticket == "" {
			ticketless[ev.RunID] = true
		}
	}
	if len(ticketless) == 0 {
		t.Fatal("the conformance dataset carries no ticket-less run: the two readings go unproven")
	}
	var natives int
	for _, ev := range events {
		if ev.Kind != string(journal.KindSideEffect) || !ticketless[ev.RunID] {
			continue
		}
		var p struct {
			Effect string `json:"effect"`
			Intent struct {
				Runner string `json:"runner"`
			} `json:"intent"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil {
			t.Fatalf("the %s row is not the journal shape", ev.Kind)
		}
		if p.Effect == "agent.start" && p.Intent.Runner == "native" {
			natives++
		}
	}
	if natives != len(ticketless) {
		t.Errorf("the dataset names the native runner on %d of its %d ticket-less runs", natives, len(ticketless))
	}

	// Every Go-side fixture row carries a ticket, so the page prints the two
	// words for a ticket-less run and the ticket key for every row it has.
	for _, r := range fixtureRunsRows(t) {
		if r.Ticket == "" {
			t.Errorf("fixture row %s carries no ticket: the key cell would print %q", r.RunID, "ad hoc")
		}
	}
}

// CDT-789 AC5: the key column truncates with an ellipsis and never overlaps
// the title. On every row, card, and pane that prints a key beside a subject,
// each sits in a cell of its own: min-width: 0, overflow: hidden, and
// text-overflow: ellipsis on the key cell and on the subject cell.
func TestTheKeyCellTruncatesBesideTheTitle(t *testing.T) {
	css := webAsset(t, "style.css")
	js := webAsset(t, "app.js")
	clip := []string{"min-width: 0", "overflow: hidden", "text-overflow: ellipsis"}
	// The key cells: the cell app.js writes the runKey word into, on the
	// surface that prints it.
	keys := []struct{ surface, cell string }{
		{"the board row", ".board-id"},
		{"the triage inbox row", ".inbox-id"},
		{"the Today digest row", ".line-id"},
		{"the phone's halt card", ".phone-halt-key"},
		{"the chat notice head", `body[data-view="chat"] .notice-key`},
		{"the chat run chip", ".chat-chip-key"},
		{"the kanban card", ".kanban-ticket"},
		{"the timeline row", ".timeline-ticket"},
		{"the dialog's ticket row", ".rt-opt-id"},
	}
	// The subject cells that share the key's line. The kanban card's title
	// needs no pin: it is the card's own line under the ticket, bounded by
	// the card, and it wraps there by the artboard's design (kanban.html).
	// The phone halt card's title and its why line are the card's own prose
	// lines for the same reason (phone-needs.html `.ti` / `.why`).
	subjects := []struct{ surface, cell string }{
		{"the board row", ".board-title"},
		{"the Today digest row", ".line-ti"},
		{"the chat notice head", `body[data-view="chat"] .notice-subject`},
		{"the chat run chip", ".chat-chip-why"},
		{"the timeline row", ".timeline-subject"},
		{"the dialog's ticket row", ".rt-opt-title"},
	}
	for _, c := range append(keys, subjects...) {
		block := cssBlock(t, css, c.cell)
		for _, want := range clip {
			if !strings.Contains(block, want) {
				t.Errorf("%s's %s cell carries no %s: the key and the title share one box",
					c.surface, c.cell, want)
			}
		}
	}
	// The triage row's subject is the block under the key line: it clips its
	// own line (min-width belongs to its column, .inbox-tx).
	title := cssBlock(t, css, ".inbox-title")
	for _, want := range []string{"overflow: hidden", "text-overflow: ellipsis"} {
		if !strings.Contains(title, want) {
			t.Errorf("the triage inbox row's subject cell carries no %s", want)
		}
	}
	// The page groups a ticket's attempts on the ticket, and on the run id
	// where the journal gives none: the two ticket-less words name a kind of
	// run, so they cannot be the group key. The palette's list rode the same
	// key; the runs surfaces and the dialog's rows keep the law (CDT-869 AC9).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function ticketGroupKey\(r\) \{.*?r\.ticket \|\| r\.run_id`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryFinishedRows\(rows\) \{.*?ticketGroupKey\(r\)`))
}

// AC1 styling: the stopped row is the artboard's plain row in both themes —
// the red label rides a token that light and dark each define.
func TestTheStoppedRowCarriesTheArtboardPlainStyleInBothThemes(t *testing.T) {
	css := webAsset(t, "style.css")

	mustMatch(t, "style.css", css,
		regexp.MustCompile(`\[data-state="stopped"\] \{ --st: var\(--st-stopped\); \}`))
	for _, block := range []string{":root", "body.dark"} {
		body := cssBlock(t, css, block)
		if !strings.Contains(body, "--st-stopped:") {
			t.Errorf("%s defines no --st-stopped token: the stopped label is unreadable in that theme", block)
		}
	}
	// CDT-763-F2 (T17): state text is grey in both themes — the stop icon
	// carries the colour, the label never does. The needs row's meta (the
	// artboard's .c line) is that grey text; the icon node replaced the kind
	// word (T13).
	if !strings.Contains(cssBlock(t, css, ":root"), "--st-stopped: #6b6b74") {
		t.Error("the light --st-stopped token is not the state text grey (T17)")
	}
	kind := cssBlock(t, css, ".inbox-meta")
	if strings.Contains(kind, "var(--st") {
		t.Error(".inbox-meta takes a --st token: the state text is grey (T17), the icon is the coloured element")
	}
	if !strings.Contains(kind, "var(--t2)") {
		t.Error(".inbox-meta carries no grey ink: the state text is the theme's t2 (T17)")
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

// pageStorageKeys are the localStorage keys the page owns: the theme key
// (CDT-698-C1), the kanban toggle set (the R2 ruling, CDT-753-C6), the sidebar
// rail's collapsed state (CDT-763-C2), and the Timeline's window (CDT-790 AC4).
// Nothing else stores — the Console's grouping and disclosure keys retired with
// their folds (the R4 ruling, CDT-763-F3 T9).
// pageStorageKeys is every key the page may keep (CDT-868 AC3): the theme and
// the rail's width. The board's column toggles and the timeline's window stored
// per-viewer choices over a list the page now filters in one place, so both keys
// left app.js and the census refuses their return.
var pageStorageKeys = []string{"THEME_KEY", "SIDEBAR_KEY"}

// localStorageCensus is every localStorage touch in the shipped script: the
// touches that name none of the page's keys, and the count of unkeyed touches.
// The page's one storage pair (storedChoice/rememberChoice, SPEC-003
// copy-extract) reads (key) and writes (key, value): exactly one touch each,
// and a second unkeyed touch is a second pair.
func localStorageCensus(js string) (offenders []string, generic int) {
	for _, m := range regexp.MustCompile(`localStorage\.\w+\([^)]*\)`).FindAllString(js, -1) {
		if m == "localStorage.getItem(key)" || m == "localStorage.setItem(key, value)" {
			generic++
			continue
		}
		keyed := false
		for _, key := range pageStorageKeys {
			if strings.Contains(m, key) {
				keyed = true
				break
			}
		}
		if !keyed {
			offenders = append(offenders, m)
		}
	}
	return offenders, generic
}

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
	// Every localStorage touch names one of the page's keys (pageStorageKeys)
	// and the page carries the one storage pair exactly once.
	offenders, generic := localStorageCensus(js)
	for _, m := range offenders {
		t.Errorf("the UI touches localStorage outside its theme and toggle keys: %q", m)
	}
	if generic != 2 {
		t.Errorf("the page carries %d unkeyed localStorage touches, want the one pair's read and write", generic)
	}
	// The allowlist is the page's own, not a wider allowance: every key the
	// census lets through is a key the shipped script really stores under —
	// straight into localStorage (the theme key) or through the pair.
	for _, key := range pageStorageKeys {
		if !regexp.MustCompile(`(localStorage\.\w+|storedChoice|rememberChoice)\(\s*` + key).MatchString(js) {
			t.Errorf("the page's key set allows %s, which the UI never stores under", key)
		}
	}
	// The rail rides the pair.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function storedRail\(\) \{.*storedChoice\(SIDEBAR_KEY, \(v\) => v === "collapsed", ""\) === "collapsed"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rememberRail\(collapsed\) \{.*rememberChoice\(SIDEBAR_KEY, collapsed \? "collapsed" : "expanded"\);`))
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
			`"commit":"` + fixtureCommit + `"`,
			// CDT-763-F2 ruling T5.7: the node name rides the served identity
			// (os.Hostname at construction) — the rail's foot words it.
			`"hostname":`}},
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

// AC4 (CDT-789): the rail's brand row names the pair the endpoint serves — the
// chiefd build and the plugin it serves. Both halves are read from the served
// payload, the plugin half rides plugin_version, and an unserved plugin version
// leaves the row on chiefd's reading alone. The fixture lane keeps its law:
// nothing where the rail reads carries a version the page invented.
func TestTheRailNamesTheServedVersionPair(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	fx, err := os.ReadFile(filepath.Join("web", "conformance", "fixture.json"))
	if err != nil {
		t.Fatalf("the staged fixture is unreadable: %v", err)
	}

	version := regexp.MustCompile(`(?s)async function loadVersion\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if version == nil {
		t.Fatal("app.js ships no loadVersion reader")
	}
	// Both halves come off one served payload.
	for _, want := range []string{`v.plugin_version`, `$("brand-version").textContent`} {
		if !strings.Contains(version[1], want) {
			t.Errorf("the rail's brand row reads no %s (CDT-789 AC4)", want)
		}
	}
	// The failed read clears the brand row: the page renders no version, never
	// a guessed pair.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)catch \(err\) \{.*\$\("brand-version"\)\.textContent = "";`))

	// No hard-coded version where the rail reads: the shipped markup's brand
	// row is empty, and app.js carries no version-shaped literal of its own.
	if regexp.MustCompile(`<p id="brand-version"[^>]*>[^<]+<`).MatchString(page) {
		t.Error("index.html ships a brand version: the rail shows only what the API serves")
	}
	if regexp.MustCompile(`["']v?\d+\.\d+\.\d+["']`).MatchString(js) {
		t.Error("app.js carries a hard-coded version literal: the rail's pair is served")
	}
	// The staged lane serves the pair, so the render lane shows both readings.
	if !strings.Contains(string(fx), `"plugin_version"`) {
		t.Error("the staged fixture serves no plugin_version: the rail's pair is unproven in the render lane")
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
// summaryFixtureTitles is the store H1 of every ticket the Summary fixture
// names, planted by plantFixtureStore so each served row's title is the fold's
// reading of the store (SPEC-045 ### CDT-789 AC1).
var summaryFixtureTitles = map[string]string{
	"CDT-671": "Progress signal for silent runs",
	"CDT-672": "Web UI v2: operator actions, run detail, design pass",
	"CDT-674": "Readable output tail per host",
	"CDT-685": "The macOS lane",
	"CDT-687": "The CI lane fix",
	"CDT-688": "The docs sync",
	"CDT-690": "Web UI v2: operator actions, run detail, design pass",
}

const summaryFixtureJSON = `{
  "runs": [
    {"run_id": "cdt-672-web-ui-v2", "state": "running", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T09:57:00Z"}, {"kind": "run_started", "ts": "2026-11-29T10:57:00Z"}], "ticket": "CDT-672",
     "title": "Web UI v2: operator actions, run detail, design pass",
     "owner": "chiefd", "model": "sonnet", "stint": 3, "last_heartbeat_ts": "2026-11-29T11:57:00Z",
     "slot": "held", "phase": "review", "runner_type": "container",
     "premise": "/orchestrate CDT-672 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-671-progress-row", "state": "halted:workflow_halt", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T09:40:00Z"}, {"kind": "run_started", "ts": "2026-11-29T10:40:00Z"}, {"kind": "run_halted", "ts": "2026-11-29T11:40:00Z"}], "ticket": "CDT-671",
     "title": "Progress signal for silent runs",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T11:40:00Z",
     "halt": {"run_id": "cdt-671-progress-row", "seq": 18, "reason": "workflow_halt",
              "detail": "the workflow asks for a ruling on the bump",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T11:40:00Z", "notified": true},
     "slot": "released", "phase": "review", "runner_type": "container",
     "premise": "/orchestrate CDT-671 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": true},
    {"run_id": "cdt-674-readable-output", "state": "failed", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T09:20:00Z"}, {"kind": "run_started", "ts": "2026-11-29T10:20:00Z"}, {"kind": "run_failed", "ts": "2026-11-29T11:20:00Z"}], "ticket": "CDT-674",
     "title": "Readable output tail per host",
     "owner": "chiefd", "model": "sonnet", "stint": 2, "last_heartbeat_ts": "2026-11-29T11:20:00Z",
     "slot": "released", "phase": "verify", "runner_type": "container",
     "premise": "/orchestrate CDT-674 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-690-web-ui-v2", "state": "halted:operator_halt", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T09:05:00Z"}, {"kind": "run_started", "ts": "2026-11-29T10:05:00Z"}, {"kind": "run_halted", "ts": "2026-11-29T11:05:00Z"}], "ticket": "CDT-690",
     "title": "Web UI v2: operator actions, run detail, design pass",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T11:05:00Z",
     "halt": {"run_id": "cdt-690-web-ui-v2", "seq": 11, "reason": "operator_halt",
              "detail": "stopped by the operator (pid 418901)",
              "retry_budget": 0, "retry_remaining": 0,
              "ts": "2026-11-29T11:05:00Z", "notified": true},
     "slot": "released", "phase": "implement", "runner_type": "container",
     "premise": "/orchestrate CDT-690 --autopilot=minor",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-688-docs-sync", "state": "completed", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T09:30:00Z"}, {"kind": "run_started", "ts": "2026-11-29T10:30:00Z"}, {"kind": "run_resumed", "ts": "2026-11-29T11:00:00Z"}, {"kind": "run_suspended", "ts": "2026-11-29T11:10:00Z"}, {"kind": "run_completed", "ts": "2026-11-29T11:30:00Z"}], "ticket": "CDT-688",
     "title": "The docs sync",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-29T11:30:00Z",
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-688 --autopilot=patch",
     "today_cards": [{"ts": "2026-11-29T11:05:00Z", "gate": "ship-choice", "decision": "merge",
                      "decided_by": "operator", "actor": "claude-opus-driver"}],
     "shipped": true, "shipped_version": "v2.9.54", "shipped_ts": "2026-11-29T11:31:00Z",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-687-lane-fix", "state": "completed", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-29T08:15:00Z"}, {"kind": "run_started", "ts": "2026-11-29T09:15:00Z"}, {"kind": "run_completed", "ts": "2026-11-29T10:15:00Z"}], "ticket": "CDT-687",
     "title": "The CI lane fix",
     "owner": "chiefd", "model": "sonnet", "stint": 2, "last_heartbeat_ts": "2026-11-29T10:15:00Z",
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-687 --autopilot=patch",
     "today_cards": [{"ts": "2026-11-29T10:20:00Z", "gate": "scope-confirm", "decision": "approve",
                      "decided_by": "autopilot", "actor": "claude-opus-driver"}],
     "shipped": true, "shipped_ts": "2026-11-29T10:16:00Z",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false},
    {"run_id": "cdt-685-macos-lane", "state": "completed", "lifecycle": [{"kind": "run_claimed", "ts": "2026-11-28T09:15:00Z"}, {"kind": "run_started", "ts": "2026-11-28T10:15:00Z"}, {"kind": "run_completed", "ts": "2026-11-28T11:15:00Z"}], "ticket": "CDT-685",
     "title": "The macOS lane",
     "owner": "chiefd", "model": "sonnet", "stint": 1, "last_heartbeat_ts": "2026-11-28T11:15:00Z",
     "slot": "released", "phase": "seal", "runner_type": "container",
     "premise": "/orchestrate CDT-685 --autopilot=patch",
     "host": "grok", "attempt": 1, "resume_supported": true, "needs_operator": false}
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
	plantFixtureStore(t, summaryFixtureTitles)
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
		chief.WithVersion(fixtureVersion, fixtureCommit))
}

// jsGateActions lifts the shipped action gate: each verb, the states it is
// valid from, whether it needs the host's resume route, and whether the
// parked halt excepts it.
type jsGateAction struct {
	verb            string
	from            []string
	parkedHaltToo   bool
	stalledHaltToo  bool
	needsResumeRout bool
	exceptParked    bool
	// refusesSpentBudget is CDT-811 AC1's budget branch: the verb the halt's
	// spent retry budget refuses.
	refusesSpentBudget bool
}

// retryBudgetSpentReading is app.js's retryBudgetSpent over a served row
// (SPEC-045 ### CDT-811 AC1): the halt that reports no retries left refuses the
// fresh attempt. The halt the operator chose keeps it — its budget is 0 by
// design and the fresh attempt is its ruled recovery path (CDT-763-F2 T5.6).
func retryBudgetSpentReading(r chief.RunDetail) bool {
	return r.Halt != nil && r.Halt.Remaining <= 0 &&
		r.Halt.Reason != "operator_halt"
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
			verb:               verb[1],
			from:               from,
			parkedHaltToo:      strings.Contains(line, "parkedHaltToo: true"),
			stalledHaltToo:     strings.Contains(line, "stalledHaltToo: true"),
			needsResumeRout:    strings.Contains(line, "needsResumeRoute: true"),
			exceptParked:       strings.Contains(line, "exceptParkedHalt: true"),
			refusesSpentBudget: strings.Contains(line, "refusesSpentBudget: true"),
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
	for _, kv := range regexp.MustCompile(`verb: (?:"(\w+)"|(ANSWER)), label: "([^"]+)"`).
		FindAllStringSubmatch(block[1], -1) {
		word := kv[1]
		if word == "" {
			// The Answer row names the pane's constant, so its word resolves
			// through that constant (CDT-809 AC3).
			word = jsStringConst(t, js, `const ANSWER = "([^"]+)"`)
		}
		out[word] = kv[3]
	}
	if len(out) == 0 {
		t.Fatal("the CHOICES table carries no verb and label pair")
	}
	return out
}

// summaryRules are the Summary view's shipped tables, lifted from app.js.
type summaryRules struct {
	// js is the shipped script, so the section readers lift the sort's and the
	// caps' own tables (CDT-790 AC1/AC2).
	js          string
	working     []string
	lines       map[string]string
	counts      []string
	inbox       inboxRules
	needsCap    int
	finishedCap int
}

func summaryRulesFor(t *testing.T, js string) summaryRules {
	t.Helper()
	number := func(name string) int {
		m := regexp.MustCompile(`const ` + name + ` = (\d+);`).FindStringSubmatch(js)
		if m == nil {
			t.Fatalf("app.js ships no %s const", name)
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return n
	}
	return summaryRules{
		js:          js,
		working:     jsStringArray(t, js, `(?s)const WORKING_STATES = \[(.*?)\];`),
		lines:       jsStringMap(t, js, `(?s)const HEADLINE_LINES = \{(.*?)\};`),
		counts:      jsStringArray(t, js, `(?s)const COUNT_WORDS = \[(.*?)\];`),
		inbox:       inboxRulesFor(t, js),
		needsCap:    number("TODAY_NEEDS_ROWS"),
		finishedCap: number("TODAY_FINISHED_ROWS"),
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
	// needsCut and earlierCut are the rows AC2's caps leave off the page — the
	// rows the section's "Show all" verb opens in the Runs view.
	needsCut   []chief.RunDetail
	earlierCut []chief.RunDetail
}

// readSummary is the Today view read through the shipped tables: the page's
// one sort (CDT-790 AC1) narrowed to each section's bands, with AC2's caps on
// the Needs-you and finished sections.
func readSummary(t *testing.T, rules summaryRules, rows []chief.RunDetail, now time.Time) summaryReading {
	t.Helper()
	_ = now
	bands := jsRunBands(t, rules.js)
	var out summaryReading
	for _, b := range sortReadings(t, rules.js, readInbox(rules.inbox, rows)) {
		switch bandKeyOf(bands, b) {
		case "needs-you":
			out.needs = append(out.needs, b.row)
		case "running", "suspended":
			out.working = append(out.working, b.row)
		case "done":
			out.earlier = append(out.earlier, b.row)
		}
	}
	// AC2's caps: the sections keep the newest rows and the cut rows are what
	// the "Show all" verb opens. The finished band first folds under the
	// CDT-788 Active rule (summaryFinishedRows): one newest row per ticket,
	// and a ticket with a live row (needs-you, running, queued) keeps its
	// history in that live row.
	liveTickets := map[string]bool{}
	for _, b := range out.needs {
		liveTickets[ticketKeyOf(b)] = true
	}
	for _, b := range out.working {
		liveTickets[ticketKeyOf(b)] = true
	}
	seen := map[string]bool{}
	folded := out.earlier[:0]
	for _, r := range out.earlier {
		k := ticketKeyOf(r)
		if liveTickets[k] || seen[k] {
			continue
		}
		seen[k] = true
		folded = append(folded, r)
	}
	out.earlier = folded
	out.needs, out.needsCut = capRows(out.needs, rules.needsCap)
	out.earlier, out.earlierCut = capRows(out.earlier, rules.finishedCap)
	return out
}

// ticketKeyOf is the page's ticketGroupKey: the ticket a row carries, the run
// id alone where it carries none.
func ticketKeyOf(r chief.RunDetail) string {
	if r.Ticket != "" {
		return r.Ticket
	}
	return r.RunID
}

// capRows splits a section's rows at its cap: the drawn set and the cut set.
func capRows(rows []chief.RunDetail, cap int) ([]chief.RunDetail, []chief.RunDetail) {
	if len(rows) <= cap {
		return rows, nil
	}
	return rows[:cap], rows[cap:]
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
	// CDT-788 (R3, R5, ruling Q2): the needs set is the served needs_operator
	// reading, so the halted run that asks for a ruling is the one row that
	// waits — the operator's own stop and the failed run are history.
	if len(reading.needs) != 1 {
		t.Errorf("the fixture reads %d runs needing you (%v), want the one that waits (CDT-788 R3/R5)",
			len(reading.needs), runIDsOf(reading.needs))
	}
	got := headlineFrom(rules, len(reading.working), len(reading.needs))
	want := "One run is working. One run needs a word from you."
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

// AC2/AC3 (CDT-872): Today's halts section is a digest row per open halt, and
// the row answers on Needs you. The needs-you set itself keeps CDT-788 R3/R5 —
// the halt the operator chose and the failed run are history, not halts.
func TestTheTodayHaltsRowCarriesTheHaltAndAnswersOnNeedsYou(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	// The head's parts are built from the shell's table (CDT-867 Copy-extract):
	// read the page as the browser's DOM holds it.
	page = shellPageHTML(t, page, webAsset(t, "app.js"))

	rules := summaryRulesFor(t, js)
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	reading := readSummary(t, rules, summaryFixtureRows(t), ref)

	// One guard for the inbox, the badge, the pane, and the Summary card set:
	// the needs-you band of the page's shared groups, in the shared order
	// (CDT-790 AC1/AC2).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryNeedsRows\(rows\) \{.*return summaryGroupRows\(rows, \["needs-you"\]\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryGroupRows\(rows, groups\) \{.*return sortRuns\(rows\)\.filter\(\(r\) => groups\.includes\(runGroupKey\(r\)\)\)`))

	got := runIDsOf(reading.needs)
	want := []string{"cdt-671-progress-row"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the Summary needs set is %v, want %v (CDT-788 R3/R5: the operator's stop "+
			"and the failed run are history)", got, want)
	}

	// The halt card's verbs are the gate's own, in the page's one order: the
	// phone's Needs-you card words them off surfaceVerbs (CDT-763-F4 ruling L9
	// keeps the first constructive verb the primary). The CDT-872 digest carries
	// no verb row — its halt row hands the answer to Needs you (AC3), so the
	// verb order is pinned on the card that ships the verbs.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function phoneHaltActions\(r\) \{.*surfaceVerbs\(r\)`))
	gate := jsGateActions(t, js)
	labels := jsChoiceLabels(t, js)
	primaries := map[string]string{}
	for _, r := range reading.needs {
		primaries[r.RunID] = primaryLabelFor(gate, labels, jsChoiceVerbs(t, js), r)
	}
	// The gate halt answers (SPEC-045 ### CDT-809 AC3, the driver's render
	// review): the primary is the pane's Answer, not the Retry the parked
	// budget refuses. The slot stays constructive.
	if primaries["cdt-671-progress-row"] != "Answer" {
		t.Errorf("the parked run's primary action is %q, want the pane's Answer — "+
			"a gate decision answers on every surface, the resume gate always refuses "+
			"a parked run (the workflow_halt budget stays 0), and Stop never takes the "+
			"slot (L9)",
			primaries["cdt-671-progress-row"])
	}
	// The rows the reading leaves out of the set carry no card at all: the
	// failed run is terminal history (Step-5 ruling Q2) and the halt the
	// operator chose is Done-side history (CDT-788 AC4).
	for _, gone := range []string{"cdt-674-readable-output", "cdt-690-web-ui-v2"} {
		if _, ok := primaries[gone]; ok {
			t.Errorf("the needs card set still carries %s: that run asks nothing (CDT-788 AC4/Q2)", gone)
		}
	}

	// The digest's halt row (AC2/AC3): the run key, the halt's one reason line,
	// the state reading, and the time, in one anchor into Needs you. The state
	// icon names the state (the five status icons carry the colour; the canvas
	// kind line is gone).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTodayHalts\(needs\) \{.*todayLine\("today-halt", "/needs", r,`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function todayLine\(className, href, r, words, tag, at\) \{.*stateIconNode\(r\).*data-conf="run-status-dot"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function todayLine\(className, href, r, words, tag, at\) \{.*el\("span", "line-id", words\.id\)`))

	// The halt row answers through the shipped Needs-you seam — select the halt,
	// switch the view, repaint the pane — and the decision and ship rows open the
	// run's journal through the shipped overlay seam (AC3). No second call site
	// is invented for the Summary.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("summary-needs"\)\.addEventListener\("click".*selectedDecision = line\.dataset\.halt.*gotoView\("triage"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\["summary-decisions", "summary-ships"\].*?\$\(id\)\.addEventListener\("click".*openDetail\(line\.dataset\.run, line\.dataset\.tab \|\| "events"\)`))

	// The mount points. The digest's four sections and the head's way to the
	// halts replace the shipped card set; the runs list leaves the page with
	// them (AC2 — the Runs page is the list).
	for _, id := range []string{"summary-headline", "summary-counts", "summary-needs",
		"summary-decisions", "summary-ships", "summary-working", "summary-halts-link",
		"summary-run-ticket"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s in the Summary view", id)
		}
	}
	if strings.Contains(page, `id="summary-runlist"`) {
		t.Error(`index.html still mounts id="summary-runlist": Today is a digest, ` +
			"the runs list lives only on the Runs page (SPEC-056 ### CDT-872 AC2)")
	}
	if !strings.Contains(page, `aria-label="Needs an answer"`) {
		t.Error(`the Summary's halts panel carries no "Needs an answer" label`)
	}
}

// CDT-763-F3 QA P2 (ruling L2/T3, driver item G5): "one primary (filled) per
// surface; others bordered; Stop is a ghost button". The class rides the verb,
// never the surface — the Today card painted its primary verb with the fill
// whatever the verb was, so the card that answered a stall wore a filled
// "Stop" (button.summary-act.b.p on the served page). The needs pane's act row
// reads the same law off the chosen verb.
func TestADestructiveVerbNeverWearsTheFill(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	// One reader for the law, and it names the ghost verb.
	body := regexp.MustCompile(`(?s)function verbClass\(verb\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no verbClass(verb) reader for the verb colour law")
	}
	law := regexp.MustCompile(`verb === "(\w+)" \? "([^"]+)" : "([^"]+)"`).
		FindStringSubmatch(body[1])
	if law == nil {
		t.Fatalf("verbClass reads no verb: %s", strings.TrimSpace(body[1]))
	}
	ghostVerb, ghost, fill := law[1], law[2], law[3]
	if ghostVerb != "stop" {
		t.Errorf("verbClass keeps the ghost from %q: the destructive verb is stop", ghostVerb)
	}
	if ghost != "b g" || fill != "b p" {
		t.Errorf("verbClass reads ghost %q and fill %q, want the artboard's \"b g\" and \"b p\"",
			ghost, fill)
	}

	// The CDT-872 Today digest carries no verb row — its halt row answers on
	// Needs you — so the surface that ships the verbs is the phone's Needs-you
	// card. Its verb button reads the class off the verb, so no surface can
	// paint a filled Stop.
	card := regexp.MustCompile(`(?s)function phoneHaltActions\(r\) \{(.*?)\n\}\n`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no phoneHaltActions renderer for the phone's Needs-you verbs")
	}
	if !strings.Contains(card[1], "MOBILE_ACT_CLASS[a.verb]") {
		t.Error("the phone halt card's verb wears a fixed class: the class rides the verb (L2)")
	}
	if strings.Contains(js, `"phone-halt-act b p"`) {
		t.Error(`the phone halt card's verb wears the literal "phone-halt-act b p": the class rides the verb (L2)`)
	}
	// The needs pane's act row follows the chosen verb the same way.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDecisionActs\(r\) \{.*act\.className = verbClass\(verb\)`))

	// The mirror on the shipped dataset. CDT-763-F4 ruling L9 moves the card's
	// one slot onto a constructive verb, so the fill can no longer reach the
	// destructive verb from the slot at all — and every surface that does
	// draw the stop verb draws it in the ghost class, read off the verb.
	gate := jsGateActions(t, js)
	labels := jsChoiceLabels(t, js)
	verbByLabel := map[string]string{}
	for verb, label := range labels {
		verbByLabel[label] = verb
	}
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	reading := readSummary(t, summaryRulesFor(t, js), summaryFixtureRows(t), ref)
	cards := 0
	for _, r := range reading.needs {
		label := primaryLabelFor(gate, labels, jsChoiceVerbs(t, js), r)
		verb := verbByLabel[label]
		if label != "" && verb == "" {
			t.Fatalf("the %s card's verb %q names no gate verb", r.RunID, label)
		}
		if verb == ghostVerb {
			t.Errorf("the %s card's one slot names %q: the slot is a constructive "+
				"verb, so no card can paint a filled Stop (L9)", r.RunID, label)
		}
		cards++
	}
	if cards == 0 {
		t.Error("the shipped dataset carries no needs card: the law pins nothing")
	}
	for _, s := range []struct{ name, fn, ghost string }{
		{"the runs pane", `boardDrawerActions`, `if (a.verb === "stop") btn.classList.add("g")`},
		{"the chat card", `noticeCard`, `"notice-verb b g"`},
		{"the phone's halt card", `phoneHaltActions`, `MOBILE_ACT_CLASS[a.verb]`},
	} {
		body := regexp.MustCompile(`(?s)function ` + s.fn + `\(r\) \{(.*?)\n\}\n`).
			FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s renderer", s.fn)
		}
		if !strings.Contains(body[1], s.ghost) {
			t.Errorf("%s draws no %s: the stop verb leaves the ghost (L2, L9)",
				s.name, s.ghost)
		}
	}
	if ghostOf(js, "MOBILE_ACT_CLASS") != ghost {
		t.Errorf("the phone card's stop verb wears %q, want the ghost (T19)",
			ghostOf(js, "MOBILE_ACT_CLASS"))
	}
	// The dataset really carries a run whose gate admits Stop on those rows, so
	// the ghost pins above are live readings, not dead code.
	rules := boardRulesFor(t, js)
	stops := 0
	for _, b := range readBoard(t, rules, summaryFixtureRows(t)) {
		for _, v := range gateVerbOrder(rules, b) {
			if v == ghostVerb {
				stops++
			}
		}
	}
	if stops == 0 {
		t.Error("no run on the shipped dataset admits the stop verb: the ghost pins nothing")
	}

	// The static markup keeps its destructive verbs ghost.
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`<button id="action-stop" type="button" class="b g"`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`<button id="decision-cancel" type="button" class="b g"`))
}

// CDT-763-F3 QA P2 (ruling G1/L1): the needs pane's head line is the
// artboard's key line — needs.html:13 draws "CDT-671 · omp · stint 2". The
// product printed the run slug there, so the slug reached a surface G1 keeps
// it off: the slug is the run page's "Run id" prop and the Console's column.
// The #decision-slug element keeps its name as the DOM anchor; the words it
// wears are the key.
func TestTheNeedsPaneHeadLineWearsTheKey(t *testing.T) {
	js := webAsset(t, "app.js")

	// The head line: key, host word, stint — the artboard's three facts.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("decision-slug"\)\.textContent = factLine\(\s*\[\s*runKey\(r\),\s*hostWord\(r\.host, "title"\),`))

	// The slug law: no text the pane prints is worded from the run id. The
	// pick logic keeps its identity reads; only printed text is in scope.
	pane := regexp.MustCompile(`(?s)function renderDecision\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if pane == nil {
		t.Fatal("app.js ships no renderDecision(rows) pane")
	}
	for _, line := range strings.Split(pane[1], "\n") {
		if !strings.Contains(line, "run_id") {
			continue
		}
		if strings.Contains(line, ".textContent =") || strings.Contains(line, "factLine(") {
			t.Errorf("the needs pane prints the run slug: %s", strings.TrimSpace(line))
		}
	}
}

// AC1 (CDT-872): the chat column names the thread's runs as bordered chips
// (chief-journey chat.html) — the key cell, one state word, and the state icon
// per chip. CDT-763-F3 ruling G2's law (one state word per row, the key as its
// own grey cell, the tail as the clipping cell) moves to the chip.
func TestTheChatMentionChipCarriesTheKeyCellAndOneStateWord(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	chip := regexp.MustCompile(`(?s)function chatRunChip\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if chip == nil {
		t.Fatal("app.js ships no chatRunChip")
	}
	// The composite reader stays out of the chip: it prints a key cell, so the
	// title composite would double the run's name (G2).
	if strings.Contains(chip[1], "inboxTitle(r)") {
		t.Error(`the chat mention chip prints inboxTitle(r): the chip wears the key cell and its tail alone (G2)`)
	}
	// One tail per chip, in the chip's own cell.
	if n := strings.Count(chip[1], "chatChipWhy(r)"); n != 1 {
		t.Errorf("the chip prints its tail %d times, want once, in the chip's own cell (G2)", n)
	}
	// The tail words one state: the gate a halt stopped at, the phase a live run
	// is in, the state word for everything else — and it reads the word once.
	why := regexp.MustCompile(`(?s)function chatChipWhy\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if why == nil {
		t.Fatal("app.js ships no chatChipWhy tail reader")
	}
	if n := strings.Count(why[1], "chatStateWord(r)"); n != 1 {
		t.Errorf("the chip's tail words the state %d times, want once (G2)", n)
	}
	// The chip is the run's own link, so the browser's affordances survive.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatRunChip\(r\) \{.*runLink\("chat-chip", r\.run_id\)`))

	// The stylesheet ships the two cells: the chip is the grey box, and each
	// cell inside it can clip alone.
	box := cssBlock(t, css, `.chat-chip`)
	if !strings.Contains(box, "var(--t2)") {
		t.Error("the chat chip is no grey chip: the artboard's chip is the t2 box (chat.html .run)")
	}
	for _, c := range []struct{ cell, surface string }{
		{".chat-chip-key", "key"},
		{".chat-chip-why", "tail"},
	} {
		block := cssBlock(t, css, c.cell)
		for _, want := range []string{"min-width: 0", "overflow: hidden", "text-overflow: ellipsis"} {
			if !strings.Contains(block, want) {
				t.Errorf("the chat chip's %s cell carries no %s: the chip cannot clip inside the column",
					c.surface, want)
			}
		}
	}
}

// stalledHaltFold is app.js's stalledHalt reading (CDT-763-F3 ruling T4): the
// run the journal halted with reason "stalled", and a run the gate folds to
// halted with no halt record at all. The fixture carries no checks row, so the
// journaled stall is the row the readers meet.
func stalledHaltFold(state string, halt *chief.HaltReport) bool {
	return state == "halted" && (halt == nil || halt.Reason == "stalled")
}

// primaryLabelFor applies the lifted gate table to one fixture row the way
// summaryPrimary does: the run's admitted verbs in the CHOICES priority (the
// G6 order, CDT-763-F4 ruling L9), and the first constructive verb takes the
// card's one slot — a Stop never leads a card. With the parked halt's
// exceptions and the resume route honored. The fixture carries no checks row,
// so the stalled fold leaves every key as the journal's.
func primaryLabelFor(gate []jsGateAction, labels map[string]string, order []string,
	r chief.RunDetail) string {
	key := jsStateKey(r.State)
	if r.Halt != nil && r.Halt.Reason == "operator_halt" {
		key = "stopped"
	}
	parked := key == "halted" && r.Halt != nil && r.Halt.Reason == "workflow_halt"
	stalledHalt := stalledHaltFold(key, r.Halt)
	allowed := map[string]bool{}
	var verbs []string
	for _, a := range gate {
		if !containsString(a.from, key) && !(a.parkedHaltToo && parked) &&
			!(a.stalledHaltToo && stalledHalt) {
			continue
		}
		if a.exceptParked && parked {
			continue
		}
		if a.needsResumeRout && !r.ResumeSupported {
			continue
		}
		// CDT-811 AC1: the spent budget refuses Retry, so no card's primary
		// slot takes it.
		if a.refusesSpentBudget && retryBudgetSpentReading(r) {
			continue
		}
		allowed[a.verb] = true
		verbs = append(verbs, a.verb)
	}
	// gateOrder's ranking: CHOICES first, every other verb behind them in the
	// gate's own order (Array.prototype.sort is stable).
	rank := func(v string) int {
		for i, w := range order {
			if w == v {
				return i
			}
		}
		return len(order)
	}
	sort.SliceStable(verbs, func(i, j int) bool { return rank(verbs[i]) < rank(verbs[j]) })
	// surfaceVerbs' prefix (SPEC-045 ### CDT-809 AC3): a gate halt leads every
	// surface's row with the pane's Answer card, ahead of the gate's verbs.
	// CHOICES leads with Answer, pinned by TestTheGateDecisionRecommendsAnswer.
	if parked && len(order) > 0 {
		verbs = append([]string{order[0]}, verbs...)
	}
	for _, v := range verbs {
		if v == "stop" {
			continue
		}
		return labels[v]
	}
	return ""
}

// AC2 (CDT-872): Today's `Working now` stanza names the live runs in the Slots
// and the phase each is in, over the one link into the day in Timeline. The
// set is the served live set (CDT-763-F2 T14's law: a queued run and a finished
// run are not "working"), the words are the served readings, and the stanza
// claims no progress fraction. CDT-763-F3 ruling T9's retired sub line stays
// retired (TestTheTodayHeadlineCarriesNoSubLine).
func TestTheTodayWorkingStanzaNamesTheLiveRunsAndTheirPhases(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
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

	// The stanza is prose over served readings: the count, each run's key, and
	// the phase the row serves. It paints no rows and no verbs — the runs list
	// lives on the Runs page (AC2), and a digest answers nothing in place.
	now := regexp.MustCompile(`(?s)function renderTodayNow\(working\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if now == nil {
		t.Fatal("app.js ships no renderTodayNow stanza painter (AC2)")
	}
	for _, want := range []string{"runKey(r)", "in phase ${r.phase}", "working.length",
		`link.href = "/runs?view=timeline"`, "SUMMARY_EMPTY.working"} {
		if !strings.Contains(now[1], want) {
			t.Errorf("the Working now stanza carries no %s: the stanza is not the served "+
				"live reading (AC2)", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTodayHalts\(needs\) \{.*summaryWhy\(r\)`))
	stanza := now[1]
	for _, banned := range []string{"progressTS", "style.width", "progress_fraction",
		"r.progress", "summaryDetails", "phoneHaltActions", "inboxRows"} {
		if strings.Contains(stanza, banned) {
			t.Errorf("the Working now stanza carries %s: the stanza names runs and claims "+
				"no progress and no verb (T14, G2)", banned)
		}
	}
	for _, banned := range []string{`"phase?"`, `"host?"`, `"model?"`, `"last output?"`} {
		if strings.Contains(js, banned) {
			t.Errorf("the Summary renders the placeholder text %s", banned)
		}
	}
	// The digest's marked regions are its four sections and the stanza's box;
	// the canvas-era progress rules stay retired.
	for _, sel := range []string{".summary-card-progress",
		".summary-card-progress-fill"} {
		if regexp.MustCompile(`(?m)^\Q` + sel + `\E \{`).MatchString(webAsset(t, "style.css")) {
			t.Errorf("style.css still ships %s: the C9 stripe retired with the canvas (T14)", sel)
		}
	}
	if strings.Contains(webAsset(t, "style.css"), "calm-progress-stripe") {
		t.Error("style.css ships the calm stripe keyframes: the digest has no bar (T14)")
	}
	for _, want := range []string{`data-conf="working-panel"`, `data-conf="today-working"`} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html mounts no %s in the Working now panel (AC2)", want)
		}
	}
}

// CDT-763-F2 (T14, T20) shipped the Today sub line as the queue's
// after-reading. CDT-763-F3 ruling T9 retires it: the Today head is the
// artboard's headline alone, and the after-reading keeps its carriers in the
// chat rail's meta line and the console's queued row.
// TestTheTodayHeadlineCarriesNoSubLine is the pin.

// TestTheChatAsideWordsTheBoardMetaLine pins CDT-763-C9 rulings I4 and I5: the
// aside's state word is the chat form's board word (Running, Stalled, Queued,
// Stopped, Shipped), and the facts line is the host's title word, that word,
// and the run's age — the shared fact-line joiner, the phase clause dropped.
// The spawn-slot waiter keeps the ratified F4 reading.
func TestTheChatAsideWordsTheBoardMetaLine(t *testing.T) {
	js := webAsset(t, "app.js")
	forms := jsFormWords(t, js, "chat")
	for key, want := range map[string]string{
		"running": "Running", "stalled": "Stalled",
		"halted": "Needs a decision", "needs": "Needs a decision",
		"no_start": "Could not start",
		"new":      "Queued", "waiting": "Queued", "stopped": "Stopped",
		"completed": "Shipped",
	} {
		if forms[key] != want {
			t.Errorf("the chat word for %s is %q, want the board's %q", key, forms[key], want)
		}
	}
	for _, key := range []string{"running", "claimed", "new", "waiting", "completed",
		"failed", "halted", "needs", "no_start", "stopped", "stalled"} {
		if forms[key] == "" {
			t.Errorf("STATE_FORMS names no chat word for %s", key)
		}
	}

	word := regexp.MustCompile(`(?s)function chatStateWord\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if word == nil {
		t.Fatal("app.js ships no chatStateWord rule")
	}
	// I5, as amended by CDT-763-F2 (driver item R5, ruling L2.2b/T5.1): the
	// state carrier reads "queued" — the F4 spawn-slot reading leaves the
	// state word (the waiter's place rides its meta line, the after-reading).
	for _, want := range []string{`stateForm(r, "chat")`} {
		if !strings.Contains(word[1], want) {
			t.Errorf("the chat state word carries no %s", want)
		}
	}
	if got := jsStringConst(t, js, `const SPAWN_SLOT_WAITING = "([^"]+)"`); got != "waiting for a slot · autopilot auto" {
		t.Errorf("the waiting reading is %q, want %q (CDT-763-F2 R5)", got, "waiting for a slot · autopilot auto")
	}

	meta := regexp.MustCompile(`(?s)function chatRunMeta\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if meta == nil {
		t.Fatal("app.js ships no chatRunMeta rule")
	}
	// I4, as amended by CDT-763-F3 (QA P2, ruling G2/L1): the facts line is
	// the host's title word then the age — no phase clause, and no state word.
	// The row ends in its own state cell, so the rail says the state once.
	for _, want := range []string{`hostWord(r.host, "title")`,
		"fmtAgeShort(r.last_heartbeat_ts)", "factLine(["} {
		if !strings.Contains(meta[1], want) {
			t.Errorf("the aside's facts line carries no %s", want)
		}
	}
	if strings.Contains(meta[1], "chatStateWord(r)") {
		t.Error("the chat rail's facts line carries the state word: the row's own " +
			"state cell is the row's one state word (G2)")
	}
	host := strings.Index(meta[1], `hostWord(r.host, "title")`)
	age := strings.Index(meta[1], "fmtAgeShort(r.last_heartbeat_ts)")
	if !(host >= 0 && host < age) {
		t.Errorf("the facts line is out of the board's order: host %d, age %d", host, age)
	}
	for _, banned := range []string{"r.phase", `hostWord(r.host, "full")`, "KANBAN_WORDS"} {
		if strings.Contains(meta[1], banned) {
			t.Errorf("the aside's facts line carries %s (I4: the phase clause is dropped,"+
				" the host is the title word)", banned)
		}
	}
	// The chip's tail is the same vocabulary, so the column reads one word list.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatChipWhy\(r\) \{.*return chatStateWord\(r\);`))
}

// AC2 (CDT-872, carrying CDT-790 AC2's cap): Today's "Ships that landed"
// section lists the last five finished runs — the Done band, newest journal
// event first, an unfinished run absent, the empty set said in words — and each
// row's id cell is the version the release commit subject on master names, so a
// finished run no commit names leaves the section. The day-window stand-in
// (SUMMARY_EARLIER_ROWS), the runs list, and the sections' "Show all" verbs
// retire with it: Today is a digest, the Runs page is the list.
func TestTheShipsSectionListsTheLastFiveShipsWithTheirVersions(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := summaryRulesFor(t, js)
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	reading := readSummary(t, rules, summaryFixtureRows(t), ref)

	if rules.finishedCap != 5 {
		t.Errorf("the ships section caps at %d rows, want the five AC2 names",
			rules.finishedCap)
	}
	got := strings.Join(runIDsOf(reading.earlier), ",")
	want := "cdt-688-docs-sync,cdt-674-readable-output,cdt-690-web-ui-v2,cdt-687-lane-fix,cdt-685-macos-lane"
	if got != want {
		t.Errorf("the finished set is %s, want %s", got, want)
	}
	// The finished set is the Done band: terminal history, the halt you chose
	// included, and never a run that still needs you (R5).
	for _, r := range reading.earlier {
		if r.NeedsOperator {
			t.Errorf("the finished set lists the run %s that needs you", r.RunID)
		}
		switch k := jsStateKey(r.State); k {
		case "completed", "failed", "stopped", "halted":
		default:
			t.Errorf("the finished set lists %s in state %s: the Done band is terminal history",
				r.RunID, r.State)
		}
	}

	// The rule: the Done band of the shared groups, in the shared order, cut to
	// the shipped cap. No day filter and no two-row stand-in survive.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryFinishedRows\(rows\) \{.*return summaryGroupRows\(rows, \["done"\]\)`))
	// The section paints the served shipped reading: a finished run the record
	// marks shipped keeps its row, and a ticket whose release subject names no
	// version keeps it too, with no version cell — the honest absence AC2 names.
	// The day the row lands is the release commit's own stamp (shipped_ts); a ship
	// the record dates nowhere stays, because the page invents no day.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTodayShips\(rows, day\) \{.*summaryFinishedRows\(rows\)\.filter\(\(r\) => r\.shipped\s*&& \(!r\.shipped_ts \|\| stampDay\(r\.shipped_ts\) === day\)\).*slice\(0, TODAY_FINISHED_ROWS\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTodayShips\(rows, day\) \{.*r\.shipped_version\s*\?\s*\{ id: r\.shipped_version, ti: factLine\(\[runKey\(r\), runSubjectLine\(r\)\]\)\s*\}\s*: \{ id: runKey\(r\), ti: runSubjectLine\(r\) \|\| runKey\(r\) \}`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTodayShips\(rows, day\) \{.*todayStamp\(r\.shipped_ts \|\| r\.last_heartbeat_ts\)`))
	for _, retired := range []string{"SUMMARY_EARLIER_ROWS", "function summaryEarlier",
		"function dayStamp", "SUMMARY_SHOW_ALL", "function summaryShowAll",
		"summary-show-", "summary-earlier"} {
		if strings.Contains(js, retired) {
			t.Errorf("app.js still ships %s: the two-row earlier window and the "+
				"sections' Show-all verbs retire with the runs list (AC2)", retired)
		}
	}
	for _, retired := range []string{"summary-show-needs", "summary-show-live",
		"summary-show-finished", "summary-earlier", "summary-runlist"} {
		if strings.Contains(page, retired) {
			t.Errorf("index.html still mounts %s: the digest's sections carry no "+
				"Show-all verb and no runs list (AC2)", retired)
		}
	}
	if !strings.Contains(js, `"No ship has landed today."`) {
		t.Error("the Summary names no empty ships set")
	}
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<section class="summary-ships" aria-label="Ships that landed"`))
	// A ship row opens the run's journal in the overlay (AC3).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\["summary-decisions", "summary-ships"\].*?openDetail\(line\.dataset\.run, line\.dataset\.tab \|\| "events"\)`))
}

// dayStampUTC is the day one served stamp names, in the record's own UTC form:
// app.js's `stampDay`, chief's `dayStampOf`, and this fold read the same leading
// date, so the day the page buckets by is the day the record wrote (AC2).
func dayStampUTC(ts string) string {
	if len(ts) < len("2006-01-02") {
		return ""
	}
	return ts[:len("2006-01-02")]
}

// jsTodayCounts lifts the count row's [word, kind] table, in the artboard's
// order: the digest's four figures and the lifecycle kind each one counts.
func jsTodayCounts(t *testing.T, js string) [][2]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const TODAY_COUNTS = \[(.*?)\n\];`).FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no TODAY_COUNTS table")
	}
	var out [][2]string
	for _, kv := range regexp.MustCompile(`\["([^"]+)", "([^"]+)"\]`).
		FindAllStringSubmatch(block[1], -1) {
		out = append(out, [2]string{kv[1], kv[2]})
	}
	if len(out) != 4 {
		t.Fatalf("TODAY_COUNTS carries %d figures, want the digest's four", len(out))
	}
	return out
}

// AC1 (CDT-872, Tech Lead round 1): the chat thread is its own scroller and the
// overlay hides the view that carries it, so the place the overlay opened from
// names #thread's reading position, and Close, Esc, and Back hand Chat back with
// the thread where the operator left it.
func TestTheChatThreadReturnsToItsReadingPosition(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function captureDetailReturn\(fromView\) \{.*`+
			`thread: \$\("thread"\) \? \$\("thread"\)\.scrollTop : 0,`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function closeDetailOverlay\(\) \{.*`+
			`if \(at\.view === "chat" && \$\("thread"\)\) \$\("thread"\)\.scrollTop = at\.thread;`))
}

// AC2 (CDT-872, Tech Lead round 1): the Today view asks for the read that carries
// the day's cards. chief/api.go serves `today_cards` only under the digest gate,
// so a page that reads the plain /v1/runs and prints r.today_cards answers "No
// decision-card was answered today" on every real day. The page's Today read is
// the gated URL, taken on the board's cadence and on the view switch, and it is
// view-scoped: a digest that lands after the operator left paints nothing.
func TestTheTodayViewAsksForTheDigestRead(t *testing.T) {
	js := webAsset(t, "app.js")
	api := chiefGoSource(t, "api.go")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?m)^const TODAY_DIGEST_URL = "/v1/runs\?digest=today";$`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function refreshTodayDigest\(\) \{.*`+
			`if \(document\.body\.dataset\.view !== "summary"\) return;.*`+
			`getJSON\(TODAY_DIGEST_URL\).*renderSummary\(rows\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function showView\(view\) \{.*if \(view === "summary"\) refreshTodayDigest\(\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function refreshBoard\(\) \{.*refreshTodayDigest\(\);`))
	// The gated URL is the page's one digest read, and the plain board read stays
	// the plain board read (the cost law, SPEC-044 ### CDT-822 AC2).
	if n := strings.Count(js, "/v1/runs?digest=today"); n != 1 {
		t.Errorf("app.js names the digest URL %d times, want the one constant (AC2)", n)
	}
	if !strings.Contains(api, "wantsTodayDigest(r.URL.Query())") {
		t.Error("chief/api.go serves the runs read with no digest gate: the page's " +
			"gated URL and the served field are one pair (AC2)")
	}
}

// AC2 (CDT-872, Tech Lead round 1): the digest reads the record's day in one
// zone. The ledger writer and journal.FormatTS stamp UTC and chief/digest.go
// narrows the day's cards by the UTC date, so the page buckets by the UTC day
// and words its clock in UTC — a browser set to any other zone paints the same
// decisions, ships, and counts.
func TestTheTodayDigestReadsOneZone(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function digestDayStamp\(now\) \{.*now\.getUTCFullYear\(\).*pad2\(now\.getUTCMonth\(\) \+ 1\).*pad2\(now\.getUTCDate\(\)\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function dayLine\(now\) \{.*DAY_NAMES\[now\.getUTCDay\(\)\]`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function todayStamp\(ts\) \{.*return stallClock\(ts\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?m)^const pad2 = \(n\) => String\(n\)\.padStart\(2, "0"\);$`))
	if strings.Contains(js, "const pad =") {
		t.Error("app.js pads a clock in a local copy: the day's stamp and the clock's " +
			"hours share the page's one pad seam (SPEC-003)")
	}
	for _, header := range []string{`digestDayStamp\(now\)`, `dayLine\(now\)`,
		`todayStamp\(ts\)`, `dayCounts\(rows, day\)`, `stampDay\(ts\)`} {
		body := jsFuncBody(t, js, header)
		for _, banned := range []string{".getDay()", ".getDate()", ".getMonth()",
			".getHours()", ".getMinutes()", "toLocale"} {
			if strings.Contains(body, banned) {
				t.Errorf("app.js reads %s in %s: the digest has one zone, the record's UTC "+
					"(AC2)", banned, header)
			}
		}
	}
	// SPEC-003 copy-extract: the day's clock seam is the shipped stallClock, so
	// the digest path pads no clock of its own.
	for _, header := range []string{`digestDayStamp\(now\)`, `todayStamp\(ts\)`} {
		if body := jsFuncBody(t, js, header); strings.Contains(body, `padStart(2, "0")`) {
			t.Errorf("%s pads a clock of its own: the digest path ships no second copy of "+
				"the pad seam (SPEC-003)", header)
		}
	}
}

// Tech Lead round 1 (quality): the page reads the phone fold through the shipped
// isPhoneScreen, the chat chip finds a run reference as its own word, and
// chief/ship.go caches the one reading its reader uses.
func TestTheRoundOneQualityLaws(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderSummary\(rows\) \{.*const isPhone = isPhoneScreen\(\);`))
	if body := jsFuncBody(t, js, `renderSummary\(rows\)`); strings.Contains(body, "matchMedia(") {
		t.Error("renderSummary reads the media query itself: the page has one phone-fold " +
			"reading, isPhoneScreen (SPEC-003, CDT-872)")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function mentionAt\(text, needle\) \{.*`+
			`if \(!MENTION_EDGE\.test\(before\) && !MENTION_EDGE\.test\(after\)\) return at;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function firstRunMention\(text\) \{.*mentionAt\(text, needle\)`))
	if body := jsFuncBody(t, js, `firstRunMention\(text\)`); strings.Contains(body, ".indexOf(needle)") {
		t.Error("firstRunMention matches a bare substring: the chip for CDT-872 opens " +
			"inside CDT-8721 (AC1)")
	}
	ship := chiefGoSource(t, "ship.go")
	if strings.Contains(ship, "verdicts map[") || strings.Contains(ship, ".verdicts") {
		t.Error("chief/ship.go keeps the verdicts cache: masterReleaseForTicket reads the " +
			"releases map, so the field grows unread (CDT-872)")
	}
	digest := chiefGoSource(t, "digest.go")
	if strings.Contains(digest, "func lifecycleRowsOf") {
		t.Error("chief/digest.go re-declares the lifecycle fold: boardEntry.fold is the " +
			"one writer of the served set (SPEC-003, CDT-872 AC2)")
	}
	board := chiefGoSource(t, "boardcache.go")
	if !strings.Contains(board, "lifecycleBound") || !strings.Contains(board, "rs.Lifecycle") {
		t.Error("chief/boardcache.go's fold no longer writes the served lifecycle set: " +
			"the digest's counts have no writer (AC2)")
	}
}

// Tech Lead round 1 (item 6): the staged fold mirrors the served day reading —
// the closed lifecycle kind set, the bound, the day rule, and the release
// reading — and the staged window records the readings it serves, so the Today
// digest's counts band counts the window's own rows.
func TestTheStagedDigestFoldMirrorsTheServedDayReading(t *testing.T) {
	js := webSourceFile(t, "conformance/fixture-view.js")
	digest := chiefGoSource(t, "digest.go")
	fx, err := os.ReadFile(filepath.Join("web", "conformance", "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Provenance struct {
			TodayCards      *map[string]json.RawMessage `json:"today_cards"`
			ShippedReleases *map[string]json.RawMessage `json:"shipped_releases"`
			ShippedTickets  *[]string                   `json:"shipped_tickets"`
		} `json:"provenance"`
	}
	if err := json.Unmarshal(fx, &fixture); err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]any{
		"today_cards":      fixture.Provenance.TodayCards,
		"shipped_releases": fixture.Provenance.ShippedReleases,
		"shipped_tickets":  fixture.Provenance.ShippedTickets,
	} {
		if v == nil {
			t.Errorf("fixture.json records no %s reading: the staged fold serves a "+
				"reading chiefd computes from data the window never recorded (AC2)", name)
		}
	}
	// The closed kind set is the Go set, kind for kind: the staged counts and the
	// served counts read one vocabulary.
	goKinds := map[string]bool{}
	for _, k := range regexp.MustCompile(`journal\.(KindRun\w+):\s+true`).
		FindAllStringSubmatch(digest, -1) {
		goKinds[strings.ToLower(strings.TrimPrefix(k[1], "KindRun"))] = true
	}
	if len(goKinds) == 0 {
		t.Fatal("chief/digest.go declares no lifecycle kind set: the staged mirror has " +
			"nothing to mirror (AC2)")
	}
	kindsBlock := regexp.MustCompile(`(?s)const LIFECYCLE_KINDS = new Set\(\[(.*?)\]\);`).
		FindStringSubmatch(js)
	if kindsBlock == nil {
		t.Fatal("fixture-view.js declares no LIFECYCLE_KINDS set (AC2)")
	}
	staged := map[string]bool{}
	for _, k := range regexp.MustCompile(`"run_(\w+)"`).
		FindAllStringSubmatch(kindsBlock[1], -1) {
		staged[k[1]] = true
	}
	if len(staged) != len(goKinds) {
		t.Errorf("the staged lifecycle set carries %d kinds, chief/digest.go names %d (AC2)",
			len(staged), len(goKinds))
	}
	for k := range staged {
		if !goKinds[k] {
			t.Errorf("fixture-view.js counts a lifecycle kind chief/digest.go names "+
				"none: run_%s (AC2)", k)
		}
	}
	for _, want := range []string{
		"const LIFECYCLE_BOUND = 64;",
		"d.lifecycle.push({ kind: ev.kind, ts: ev.ts });",
		"if (d.lifecycle.length > LIFECYCLE_BOUND) d.lifecycle.shift();",
		"if (d.lifecycle.length) r.lifecycle = d.lifecycle;",
		"const today = cards.filter((c) => String(c.ts).slice(0, 10) === DIGEST_DAY);",
		"if (today.length) r.today_cards = today;",
		"if (rel.version) r.shipped_version = rel.version;",
		"if (rel.ts) r.shipped_ts = rel.ts;",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("fixture-view.js carries no %s: the staged lane serves a day the "+
				"checker no longer reads the same way (AC2)", want)
		}
	}
	// The bound is chief's own number, restated in the staged mirror.
	if !strings.Contains(digest, "const lifecycleBound = 64") {
		t.Error("chief/digest.go's lifecycleBound moved: the staged mirror names a " +
			"bound the authority does not (AC2)")
	}
	// The geometry witnesses measure the digest's own figures, not a blank page.
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	for _, token := range []string{"today-counts-are-the-days-figures",
		"today-absence-bands-name-their-reading"} {
		if !strings.Contains(geo, `"`+token+`"`) {
			t.Errorf("geometry.js pins no %q row: the Today digest's own figures are "+
				"unmeasured (AC2)", token)
		}
	}
}

// AC2 (CDT-872): the Today digest paints the day its read names, and every
// figure, card, and ship it paints is a served reading. Over the fixture's rows
// the count row's four figures are the day's served lifecycle rows, the
// decisions section answers the served cards with their gate, verb, decider,
// and time, and the ships section is the served shipped reading — a row whose
// release subject names no version keeps its row and carries no version cell.
// The read that carries the cards is the one the page asks for: the plain board
// read answers without the ledger walk, the digest read carries the day's cards.
func TestTheTodayDigestPaintsTheDayCounts(t *testing.T) {
	js := webAsset(t, "app.js")
	counts := jsTodayCounts(t, js)
	rows := summaryFixtureRows(t)
	day := dayStampUTC(summaryRefTS)

	// The count row: app.js's dayCounts over the fixture's lifecycle rows — the
	// rows of the day, one count per kind, no figure authored here.
	fig := map[string]int{}
	for _, kc := range counts {
		fig[kc[1]] = 0
	}
	for _, r := range rows {
		for _, row := range r.Lifecycle {
			if dayStampUTC(row.TS) != day {
				continue
			}
			if _, named := fig[row.Kind]; named {
				fig[row.Kind]++
			}
		}
	}
	for _, kc := range counts {
		if fig[kc[1]] == 0 {
			t.Errorf("the digest paints %s 0 over the fixture: the count row carries no "+
				"lifecycle row of kind %s to count, so the section is a hollow pin (AC2)",
				kc[0], kc[1])
		}
	}

	// The decisions section: the served cards of the day, each naming the gate
	// it asked at, the verb it carried, and the decider the row words.
	type cardRow struct{ runID, gate, verb, by, ts string }
	var decisions []cardRow
	for _, r := range rows {
		for _, card := range r.TodayCards {
			if dayStampUTC(card.TS) != day {
				continue
			}
			decisions = append(decisions, cardRow{r.RunID, card.Gate, card.Decision,
				card.DecidedBy, card.TS})
		}
	}
	if len(decisions) != 2 {
		t.Errorf("the decisions section paints %d rows over the fixture, want its two "+
			"cards of %s (AC2)", len(decisions), day)
	}
	for _, d := range decisions {
		if d.gate == "" || d.verb == "" || d.by == "" {
			t.Errorf("the decision row %s carries no gate, verb, or decider: %+v (AC2)",
				d.runID, d)
		}
	}

	// The ships section: the served shipped reading of the finished band. The
	// filter is the shipped mark, never the version token — the fixture carries
	// one ship whose release subject names a version and one that names none,
	// and both rows land.
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	reading := readSummary(t, summaryRulesFor(t, js), rows, ref)
	var ships []chief.RunDetail
	for _, r := range reading.earlier {
		if !r.Shipped {
			continue
		}
		if r.ShippedTS != "" && dayStampUTC(r.ShippedTS) != day {
			continue
		}
		ships = append(ships, r)
	}
	if len(ships) != 2 {
		t.Errorf("the ships section paints %d rows over the fixture, want its two ships (AC2)",
			len(ships))
	}
	named := 0
	for _, r := range ships {
		if r.ShippedVersion != "" {
			named++
		}
	}
	if named != 1 {
		t.Errorf("the ships section names a version on %d of %d rows, want the one release "+
			"subject that names a token: the version is an absent cell, not a filter (AC2)",
			named, len(ships))
	}

	// The served read: the cards ride the digest gate and nothing else. The
	// plain board read answers without them (the cost law), the digest read
	// carries the day's card with the words the row prints.
	c := seedSummaryChief(t, rows)
	today := time.Now().UTC().Format("2006-01-02")
	dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "autopilot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	card := `{"ts":"` + today + `T09:15:00Z","gate":"plan-approve","decision":"approve",` +
		`"decided_by":"operator","actor":"claude-opus-driver","run_id":"cdt-688-docs-sync"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "CDT-688.jsonl"), []byte(card), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	_, plain := getStatus(t, srv, "/v1/runs")
	if strings.Contains(plain, "today_cards") {
		t.Errorf("the plain board read carries the ledger walk: %s", plain)
	}
	_, digest := getStatus(t, srv, "/v1/runs?digest=today")
	var doc struct {
		Runs []struct {
			RunID      string               `json:"run_id"`
			TodayCards []chief.DecisionCard `json:"today_cards"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(digest), &doc); err != nil {
		t.Fatalf("digest read: %v\n%s", err, digest)
	}
	cards := 0
	for _, r := range doc.Runs {
		for _, card := range r.TodayCards {
			cards++
			if card.Gate != "plan-approve" || card.Decision != "approve" ||
				card.DecidedBy != "operator" {
				t.Errorf("the digest served %+v, want the plan-approve approve card "+
					"the operator wrote (AC2)", card)
			}
		}
	}
	if cards != 1 {
		t.Errorf("the digest read served %d cards, want the day's one card: %s",
			cards, digest)
	}
}

// Driver render review (CDT-790): the finished band folds under the CDT-788
// Active rule — one newest row per ticket, and a ticket whose newest row is
// live (Needs you, Running, or Queued) keeps its history in that live row, so
// "Recently finished" never shows a ticket twice or behind a live run.
func TestTheSummaryFinishedBandFoldsToOneRowPerTicket(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := summaryRulesFor(t, js)
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	base, _ := time.Parse(time.RFC3339, "2026-11-29T12:00:00Z")
	at := func(d time.Duration) string { return base.Add(-d).Format(time.RFC3339) }
	rows := []chief.RunDetail{
		// CDT-760 twice finished and once live: the live row owns the ticket,
		// both finished rows leave the band.
		{RunStatus: chief.RunStatus{RunID: "cdt-760", State: "completed",
			Ticket: "CDT-760", LastHeartbeatTS: at(6 * time.Hour)}},
		{RunStatus: chief.RunStatus{RunID: "cdt-760-r2", State: "halted:workflow_halt",
			Ticket: "CDT-760", LastHeartbeatTS: at(4 * time.Hour),
			Halt: &chief.HaltReport{Reason: "operator_halt"}}},
		{RunStatus: chief.RunStatus{RunID: "cdt-760-r3", State: "running",
			Ticket: "CDT-760", LastHeartbeatTS: at(1 * time.Hour)}},
		// CDT-717 finished twice: only the newest row draws.
		{RunStatus: chief.RunStatus{RunID: "cdt-717", State: "failed",
			Ticket: "CDT-717", LastHeartbeatTS: at(8 * time.Hour)}},
		{RunStatus: chief.RunStatus{RunID: "cdt-717-r2", State: "completed",
			Ticket: "CDT-717", LastHeartbeatTS: at(2 * time.Hour)}},
		// A ticket with one finished row stays.
		{RunStatus: chief.RunStatus{RunID: "cdt-718", State: "completed",
			Ticket: "CDT-718", LastHeartbeatTS: at(3 * time.Hour)}},
	}
	reading := readSummary(t, rules, rows, ref)
	got := strings.Join(runIDsOf(reading.earlier), ",")
	want := "cdt-717-r2,cdt-718"
	if got != want {
		t.Errorf("the folded finished set is %s, want %s", got, want)
	}
	// The shipped rule: the live bands feed the skip set, and the dedup keeps
	// the newest row per ticket in the band's own order.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryFinishedRows\(rows\) \{.*`+
			`summaryGroupRows\(rows, \["needs-you", "running", "suspended"\]\).*`+
			`ticketGroupKey\(r\)\).*`+
			`return summaryGroupRows\(rows, \["done"\]\)\.filter`))
}

// Driver render review (CDT-790, carrier moved by CDT-872): the digest row's
// reason line and the Board drawer's why line keep their clamps — the raw gate
// text never wraps the digest row — while Run detail keeps the full prose.
func TestTheTodayAndBoardDrawerHaltReasonsStayOneLine(t *testing.T) {
	css := webAsset(t, "style.css")
	js := webAsset(t, "app.js")
	// The digest row's words cell: one line, ellipsis (today.html's `.ti`).
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`\.line-ti \{[^}]*white-space: nowrap;[^}]*overflow: hidden;[^}]*text-overflow: ellipsis;[^}]*\}`))
	// The board drawer's why line is one readable line that never clips
	// (SPEC-056 ### CDT-868 AC7, superseding the clamp the driver review ruled
	// for CDT-790): the sheet wraps it, and the whole sentence rides its
	// tooltip, so the pane width leaves the reading whole.
	why := cssBlock(t, css, ".board-det-why-body")
	if !strings.Contains(why, "white-space: normal") || !strings.Contains(why, "overflow-wrap: anywhere") {
		t.Error("the drawer's why line clips: the pane leaves the reading cut at the pane width (CDT-868 AC7)")
	}
	for _, clip := range []string{"nowrap", "text-overflow: ellipsis"} {
		if strings.Contains(why, clip) {
			t.Errorf("the drawer's why line carries %s: the one readable line is never clipped (CDT-868 AC7)", clip)
		}
	}
	// The wiring is unchanged in kind: Today reads summaryWhy into the row's
	// words cell, the drawer reads the page's one plain-sentence reader, and Run
	// detail keeps its own reader.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTodayHalts\(needs\) \{.*ti: why \|\| summaryWhy\(r\)`))
	// CDT-868 AC7: the drawer reads the page's one plain-sentence reader, which
	// is decisionWhy — the drawer invents no second why.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runsWhy\(r\) \{.*return decisionWhy\(r\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const why = runsWhy\(r\);.*whyNode\.textContent = why;.*whyNode\.title = why;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("detail-why"\)\.textContent = decisionWhy\(d\);`))
	clean := regexp.MustCompile(`\.detail-why \{[^}]*\}`).FindString(css)
	if strings.Contains(clean, "nowrap") {
		t.Error("Run detail's why line clamps: the full gate text must stay readable there")
	}
}

// AC3 (CDT-872, carrying CDT-790 AC2's caps): the digest's sections stay capped
// at five rows, the live band stays uncapped, and every way out of the digest
// names the surface that owns the reading: `Open the halts` → Needs you, the
// `Working now` stanza → the day in Timeline, a run row → that run's overlay.
// The sections' "Show all" verbs and Today's band hand-off retire with the runs
// list — a digest links to a run, a halt, and the Timeline, and never opens a
// filtered list of its own.
func TestTheDigestLinksIntoTheSurfacesThatOwnThem(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := summaryRulesFor(t, js)
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)

	if rules.needsCap != 5 {
		t.Errorf("the halts section caps at %d rows, want the five AC2 names",
			rules.needsCap)
	}
	// The caps cut the rows, so the payload below proves the caps are live: five
	// halts draw, the sixth is a cut row, and the cut is words-free — the digest
	// names no "show all" affordance to open with.
	reading := readSummary(t, rules, sortFixtureRows(t), ref)
	if len(reading.needs) != 5 || len(reading.needsCut) != 2 {
		t.Errorf("the halts section draws %d and cuts %d rows, want 5 and 2 (AC2)",
			len(reading.needs), len(reading.needsCut))
	}
	if len(reading.earlier) != 5 || len(reading.earlierCut) != 2 {
		t.Errorf("the ships section draws %d and cuts %d rows, want 5 and 2 (AC2)",
			len(reading.earlier), len(reading.earlierCut))
	}
	// The live band is uncapped: every running and queued row is live work.
	if len(reading.working) != 4 {
		t.Errorf("the Working now stanza draws %d rows, want the payload's four live runs "+
			"(running and the parked work, CDT-868 AC4)", len(reading.working))
	}

	// The head's way to the halts is a real anchor to /needs, and it names the
	// count it opens (AC3).
	halts := regexp.MustCompile(`(?s)<a id="summary-halts-link"[^>]*>`).FindString(page)
	if halts == "" {
		t.Fatal(`index.html mounts no #summary-halts-link in the Today head (AC3)`)
	}
	if !strings.Contains(halts, `href="/needs"`) {
		t.Errorf(`the head's halts link is no anchor to /needs: %s`, halts)
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderSummary\(rows\) \{.*const haltsCount = \$\("summary-halts-count"\);.*haltsCount\.textContent = needs\.length`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderSummary\(rows\) \{.*\$\("summary-halts-link"\)\.hidden = needs\.length === 0;`))

	// The `Working now` stanza's link opens the day in the Runs page's timeline
	// mode — one history entry, the mode in the URL (AC3).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTodayNow\(working\) \{.*link\.href = "/runs\?view=timeline"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("summary-working"\)\.addEventListener\("click".*runsMode = "timeline";\s*gotoView\("runs"\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("summary-needs"\)\.addEventListener\("click".*selectedDecision = line\.dataset\.halt;\s*gotoView\("triage"\);`))

	// The retired hand-off: no section verb, no band filter, and no phone runs
	// list — the Runs page's one list narrows only by the shared filter.
	for _, retired := range []string{"SUMMARY_SHOW_ALL", "function summaryShowAll",
		"showRunsGroup", "runsGroupFilter", "inGroupNarrow", "mobileRunGroups"} {
		if strings.Contains(js, retired) {
			t.Errorf("app.js still ships %s: the digest opens no filtered runs list (AC2/AC3)", retired)
		}
	}
	for _, retired := range []string{"summary-show-", "summary-runlist", "summary-earlier"} {
		if strings.Contains(page, retired) {
			t.Errorf("index.html still mounts %s: Today carries no runs list and no "+
				"Show-all verb (AC2)", retired)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runsRows\(rows\) \{.*boardRows\(rows\)\.filter\(\(r\) => test\(r\)\s*&& \(!runsValues\.host`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)for \(const \[name\] of BOARD_FILTERS\) \{\s*\$\(`+"`runs-filter-\\$\\{name\\}`"+
			`\)\.addEventListener\("click", \(\) => \{.*boardFilter = name;.*applyListFilter\(\);`))

	// The geometry witness reads the shipped digest: every open-halt row is the
	// anchor that opens its halt. The needs card it measured retired with AC2, so
	// the lane names no card row.
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	if !strings.Contains(geo, `"today-halt-row-opens-the-halt"`) {
		t.Error(`geometry.js pins no "today-halt-row-opens-the-halt" row: ` +
			"the served digest rows are unpinned (AC2/AC3)")
	}
	if strings.Contains(geo, `"today-card-primary-is-constructive"`) {
		t.Error(`geometry.js pins the retired "today-card-primary-is-constructive" row: ` +
			"Today paints no needs cards (AC2)")
	}
}

// AC4 (CDT-790) re-keyed by SPEC-056 ### CDT-867 AC2: every page header's
// "Run a ticket" verb invokes the one placeholder seam — it opens no view, and
// the router never paints the route form. The seam records
// body[data-run-ticket="open"] and builds no dialog: CDT-869 fills it. The
// route form and the verb it posts stay in the page, unreached.
func TestThePageHeaderRunTicketVerbsOpenTheSeam(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	built := shellPageHTML(t, page, js)

	// Copy-extract (CDT-867 AC2): the verb is the shell's one fragment. The
	// markup ships once, in app.js, and every head gets it from its row.
	if n := strings.Count(js, "data-run-ticket-open@CONF@"); n != 1 {
		t.Errorf("app.js ships %d Run a ticket verb fragments, want the shell's one", n)
	}
	if n := strings.Count(page, "data-run-ticket-open"); n != 0 {
		t.Errorf("index.html carries %d Run a ticket verb copies: the fragment is the shell's one", n)
	}
	for _, id := range []string{"needs-run-ticket", "runs-run-ticket",
		"chat-run-ticket", "summary-run-ticket"} {
		want := `<button id="` + id + `" type="button" class="b p" data-run-ticket-open`
		if !strings.Contains(built, want) {
			t.Errorf("the shell builds no seam verb %s", want)
		}
	}
	if n := strings.Count(built, "data-run-ticket-open"); n != 4 {
		t.Errorf("the painted page carries %d seam verbs, want the shell's four "+
			"(CDT-868 AC1: one Runs page, so one Runs verb)", n)
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`for \(const verb of document\.querySelectorAll\("\[data-run-ticket-open\]"\)\) \{\s*`+
			`verb\.addEventListener\("click", \(\) => openRunTicket\(\)\);`))
	// The hook: the body attribute is the one open record, and the pair is the
	// only writer.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function openRunTicket\(\) \{.*document\.body\.dataset\.runTicket = "open";`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function closeRunTicket\(\) \{.*delete document\.body\.dataset\.runTicket;`))
	// The phone keeps its full-width verb, and it rides the same hook.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("mobile-run-ticket"\)\.addEventListener\("click", \(\) => openRunTicket\(\)\);`))
	// No verb routes to the route form: the router never paints it (AC3).
	if strings.Contains(js, `gotoView("route")`) {
		t.Error(`app.js navigates to the route view: the route form is a seam, not a page (CDT-867 AC3)`)
	}

	// One path to a view for the nav, so a nav click opens with an open run
	// detail closed first, and the seam closes with the navigation.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function gotoView\(view\) \{.*closeDetail\(false\).*closeRunTicket\(\).*showView\(view\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\(id\)\.addEventListener\("click", \(\) => gotoView\(view\)\);`))

	// The form itself, and the verb it posts, are the C1 surface: the dialog
	// (CDT-869 AC1/AC9) posting the route verb's own endpoint.
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<section id="run-ticket" class="rt-dlg" role="dialog"[^>]*aria-modal="true"`))
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<button id="rt-run" type="submit"`))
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
	// CDT-872 AC2 names the digest's four sections, in the artboard's order.
	for _, panel := range []string{"Needs an answer", "Decisions answered today",
		"Ships that landed", "Working now"} {
		if !strings.Contains(summary[0], panel) {
			t.Errorf("the Summary view ships no %q panel", panel)
		}
	}
	// Every view is built now: Chat (C7) was the last placeholder, and the
	// page ships none.
	if n := strings.Count(page, `class="placeholder-view"`); n != 0 {
		t.Errorf("the page ships %d placeholder views, want none", n)
	}

	// The layout is the artboard's (T14 + CDT-872 AC2, today.html): the 44 px head
	// with its verb, the lead over the count row and the boxed sections in one
	// column, and each section's rows in its box.
	for _, sel := range []string{".summary-view", ".summary-head", ".summary-wrap",
		"#summary-headline", ".sub", ".sh", ".box", ".today-counts", ".today-count",
		".today-count-n", ".today-count-w", ".today-lines", "a.line", ".line-id",
		".line-ti", ".line-tag", ".line-when", ".today-now", ".today-note"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E \{`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the Today view", sel)
		}
	}
	// The state icon names the state — the canvas kind line is gone, and the
	// artboard's needs row leads with the five status icons.
	mustMatch(t, "app.js", webAsset(t, "app.js"), regexp.MustCompile(
		`(?s)function todayLine\(className, href, r, words, tag, at\) \{.*stateIconNode\(r\)`))
	if !strings.Contains(cssBlock(t, css, ".summary-wrap"), "max-width: var(--l-760)") {
		t.Error(".summary-wrap ships no 760 px cap: the artboard's column is centred at 760")
	}
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".summary-wrap") {
		t.Error("the narrow page leaves the Today column unpadded: 375 px overflows")
	}

	// One token set serves every screen (CDT-763-F2 T15): the Summary scope
	// re-declares no palette, and the headline is the page's own type at the
	// chief-linear lead size (T16 — the Fraunces serif died in the tokens
	// commit; today.html's .lead is 20px/600).
	calmScope := cssBlock(t, css, `body[data-view="summary"]`)
	if strings.Contains(calmScope, "--bg:") || strings.Contains(calmScope, "--serif") {
		t.Error("the Summary scope re-declares the palette: the per-view scopes died (T15)")
	}
	mustMatch(t, "style.css", css,
		regexp.MustCompile(`(?s)#summary-headline \{[^}]*font-size: var\(--t-display\)[^}]*font-weight: var\(--w-600\)[^}]*\}`))
	// The artboard's greys are the tokens: the boxes draw var(--line) frames,
	// the rows read the t2/t3 ink, and no rule re-declares a surface.
	for _, sel := range []string{".box", ".line-ti", ".today-count-w", ".today-now"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "var(--line") && !strings.Contains(block, "var(--t") {
			t.Errorf("%s names no shipped token: the Today view is unreadable in the dark theme", sel)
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
		// CDT-788 AC1: the needs-you reading is served, and the fixture
		// recorded it. An operator halt reads false (R3: it is Done-side
		// history) and the journal replay must answer the same.
		if s.NeedsOperator != want.NeedsOperator {
			t.Errorf("served %s needs_operator = %v, the fixture reads %v",
				s.RunID, s.NeedsOperator, want.NeedsOperator)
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
	// js is the shipped script, kept so the row-set readers can lift the sort's
	// own tables (CDT-790 AC1) instead of copying its rule.
	js       string
	words    map[string]string
	pill     map[string]string
	triage   map[string]string
	fallback string
	none     string
	inbox    inboxRules
	gate     []jsGateAction
	labels   map[string]string
	// acts and actLabels are the verb row's shipped order and words: the G6
	// order is the CHOICES priority (CDT-763-F4 ruling L9/T13) and the words
	// are the pane's per-surface set (CDT-763-F3 ruling T6).
	acts      []string
	actLabels map[string]string
	// answer is the pane's Answer verb (ANSWER, SPEC-045 ### CDT-809 AC3): the
	// card surfaceVerbs puts in front of a gate halt on every surface.
	answer string
}

func boardRulesFor(t *testing.T, js string) boardRules {
	t.Helper()
	return boardRules{
		js:        js,
		words:     jsStringMap(t, js, `(?s)const STATE_WORDS = \{(.*?)\};`),
		pill:      jsFormWords(t, js, "pill"),
		triage:    jsFormWords(t, js, "triage"),
		fallback:  jsStringConst(t, js, `const BOARD_STATE_FALLBACK = "([^"]+)"`),
		none:      jsStringConst(t, js, `const BOARD_DRAWER_NONE = "([^"]+)"`),
		inbox:     inboxRulesFor(t, js),
		gate:      jsGateActions(t, js),
		labels:    jsChoiceLabels(t, js),
		acts:      jsChoiceVerbs(t, js),
		actLabels: jsStringMap(t, js, `const BOARD_ACT_LABELS = \{([^}]*)\}`),
		answer:    jsStringConst(t, js, `const ANSWER = "([^"]+)"`),
	}
}

// jsChoiceVerbs lifts the CHOICES verbs in the table's own order: the one
// priority every verb row reads (CDT-763-F2 ruling T5.5, CDT-763-F4 L9). A row
// that names the pane's Answer constant resolves through that constant, so the
// word has one writer in the page (CDT-809 AC3).
func jsChoiceVerbs(t *testing.T, js string) []string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const CHOICES = \[(.*?)\n\];`).FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no CHOICES table")
	}
	var out []string
	for _, kv := range regexp.MustCompile(`verb: (?:"(\w+)"|(ANSWER))`).
		FindAllStringSubmatch(block[1], -1) {
		word := kv[1]
		if word == "" {
			word = jsStringConst(t, js, `const ANSWER = "([^"]+)"`)
		}
		out = append(out, word)
	}
	if len(out) == 0 {
		t.Fatal("the CHOICES table carries no verb")
	}
	return out
}

// ghostOf lifts one shipped verb-to-class map's stop entry out of app.js, so a
// proof reads the class the page wears instead of copying it.
func ghostOf(js, name string) string {
	block := regexp.MustCompile(`const ` + name + ` = \{([^}]*)\}`).FindStringSubmatch(js)
	if block == nil {
		return ""
	}
	kv := regexp.MustCompile(`stop:\s*"([^"]*)"`).FindStringSubmatch(block[1])
	if kv == nil {
		return ""
	}
	return kv[1]
}

// jsFormWords lifts one STATE_FORMS form (the screen word, CDT-763-C4 D1)
// out of app.js: the state-key to word map for the named form.
func jsFormWords(t *testing.T, js, form string) map[string]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const STATE_FORMS = \{(.*?)\n\};`).
		FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no STATE_FORMS table")
	}
	out := map[string]string{}
	entries := regexp.MustCompile(`(?s)(\w+): \{([^}]*)\}`).
		FindAllStringSubmatch(block[1], -1)
	for _, e := range entries {
		word := regexp.MustCompile(form + `: "([^"]*)"`).FindStringSubmatch(e[2])
		if word != nil {
			out[e[1]] = word[1]
		}
	}
	if len(out) == 0 {
		t.Fatalf("STATE_FORMS carries no %q form", form)
	}
	return out
}

// readBoard applies the shipped boardRows rule to the fixture: one row per
// ticket (CDT-788 AC2) in the page's one order (CDT-790 AC1), with no state
// filtered out.
func readBoard(t *testing.T, rules boardRules, rows []chief.RunDetail) []inboxReading {
	t.Helper()
	return sortReadings(t, rules.js, readInbox(rules.inbox, rows))
}

// boardStateReading is app.js's boardStateText, read through the shipped
// tables: the STATE_FORMS pill word for every state key the table names
// (CDT-763-C4 D1 — the Main pill form), and the shipped fallback for a
// state the tables do not name.
// boardStateReading is app.js's runsMeta: the runs row's grey word (T13,
// runs.html .m) — the phase leads, the queue's after-reading follows, the run
// you stopped reads "Stopped by you", and the halt's retries ride the state
// word.
func boardStateReading(rules boardRules, b inboxReading) string {
	if b.row.Phase != "" {
		return b.row.Phase
	}
	if b.key == "waiting" {
		return "After CDT-672"
	}
	if b.key == "stopped" {
		return "Stopped by you"
	}
	word := rules.triage[b.key]
	if word == "" {
		word = rules.fallback
	}
	if (b.key == "halted" || b.key == "stalled") && b.row.Halt != nil &&
		b.row.Halt.Budget > 0 {
		// retryLeftReading: the screens' own words (runs.html:7, needs.html:8).
		left := b.row.Halt.Remaining
		noun := "retries"
		if left == 1 {
			noun = "retry"
		}
		return fmt.Sprintf("%s, %d %s left", word, left, noun)
	}
	return word
}

// boardDrawerVerbs is app.js's boardDrawerActions: the run page's own gate
// table (allowedActionsFor) read through the lifted ACTIONS rows, worn in the
// G6 order (gateOrder, CDT-763-F4 ruling L9/T13) and the pane's own words
// (BOARD_ACT_LABELS, CDT-763-F3 ruling T6). A gate halt leads with Answer
// (SPEC-045 ### CDT-809 AC3): the pane answers the decision it is parked on.
func boardDrawerVerbs(rules boardRules, b inboxReading) []string {
	var out []string
	for _, verb := range surfaceVerbOrder(rules, b) {
		label, ok := rules.actLabels[verb]
		if !ok {
			if l, ok := rules.labels[verb]; ok {
				label = l
			} else {
				label = verb
			}
		}
		out = append(out, label)
	}
	return out
}

// gateVerbOrder is app.js's gateOrder over the gate's verdict: the admitted
// verbs ranked by the CHOICES index, every verb CHOICES names nowhere behind
// them in the gate's own order (CDT-763-F4 ruling L9/T13 — the reader the runs
// pane's BOARD_ACT_ORDER retired into). The fold is allowedActionsFor's own:
// the operator halt reads as stopped, the parked halt keeps its exceptions, and
// the resume route gates Resume. The fixture carries no checks row, so the
// checks-fold stall leaves every key as the journal's.
func gateVerbOrder(rules boardRules, b inboxReading) []string {
	state := jsStateKey(b.row.State)
	if state == "halted" && b.row.Halt != nil && b.row.Halt.Reason == "operator_halt" {
		state = "stopped"
	}
	var allowed []string
	for _, a := range rules.gate {
		// The parked-halt branch (SPEC-044 CDT-731 AC7): stop rides a run in
		// halted:workflow_halt beside its own from-list, and only that halt;
		// the actions the parked halt excepts (resume — the workflow_halt
		// budget stays 0, so the Chief's resume gate always refuses it) stay
		// hidden there.
		parked := state == "halted" && b.row.Halt != nil &&
			b.row.Halt.Reason == "workflow_halt"
		// CDT-763-F3 ruling T4: the stalled halt rides the stop branch too.
		stalledHalt := stalledHaltFold(state, b.row.Halt)
		if !containsString(a.from, state) && !(a.parkedHaltToo && parked) &&
			!(a.stalledHaltToo && stalledHalt) {
			continue
		}
		if a.exceptParked && parked {
			continue
		}
		if a.needsResumeRout && !b.row.ResumeSupported {
			continue
		}
		// CDT-811 AC1: the spent budget refuses the verb it budgets, on the one
		// gate every surface reads.
		if a.refusesSpentBudget && retryBudgetSpentReading(b.row) {
			continue
		}
		allowed = append(allowed, a.verb)
	}
	rank := func(v string) int {
		for i, w := range rules.acts {
			if w == v {
				return i
			}
		}
		return len(rules.acts)
	}
	sort.SliceStable(allowed, func(i, j int) bool { return rank(allowed[i]) < rank(allowed[j]) })
	return allowed
}

// gateHaltReading is app.js's isGateHalt for one fixture row (SPEC-045
// ### CDT-809 AC3): the run the journal parked on a workflow halt — the halt the
// operator answers. The lane reads the served state and halt reason, the two
// fields the page reads.
func gateHaltReading(b inboxReading) bool {
	return jsStateKey(b.row.State) == "halted" && b.row.Halt != nil &&
		b.row.Halt.Reason == "workflow_halt"
}

// surfaceVerbOrder is app.js's surfaceVerbs (SPEC-045 ### CDT-809 AC3, the
// driver's render review): the gate's admitted verbs in the G6 order, with the
// pane's Answer card leading a gate halt. Every surface that draws a primary
// verb for a run reads it — the Today card, the runs det pane, the Console's
// acts row, the chat halt card, both phone rows, and the palette — so the lane
// words each of those surfaces through this one reader.
func surfaceVerbOrder(rules boardRules, b inboxReading) []string {
	verbs := gateVerbOrder(rules, b)
	if !gateHaltReading(b) {
		return verbs
	}
	answer := rules.answer
	return append([]string{answer}, verbs...)
}

// AC1: the runs list groups every run — the completed, failed, and stopped
// rows included — under its needs-you/running/queued/done head, each row
// wearing the state icon, the id, the title, the grey meta word, the host
// chip, and the age (T13, chief-linear runs.html).
func TestTheBoardListsEveryRunByStateHostTicketAndAge(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	// The head's parts are built from the shell's table (CDT-867 Copy-extract):
	// read the page as the browser's DOM holds it.
	page = shellPageHTML(t, page, webAsset(t, "app.js"))

	rules := boardRulesFor(t, js)
	rows := summaryFixtureRows(t)

	// The row set is one row per ticket (CDT-788 AC2) in the page's one order
	// (CDT-790 AC1) — no state filter here (the view's tab narrows it, and the
	// inbox's row set is separate: it drops the finished runs).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardRows\(rows\) \{.*return sortRuns\(ticketRows\(rows\)\)`))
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

	board := readBoard(t, rules, rows)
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
	// The order is the page's one sort (CDT-790 AC1): a halt leads, a finished
	// run falls.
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
	// The meta word is the run's own reading, phase-first (runsMeta): the
	// summary fixture's rows all carry phases, so each row reads its phase.
	for _, want := range []struct{ key, text string }{
		{"completed", "seal"}, {"failed", "verify"},
		{"stopped", "implement"}, {"running", "review"},
		{"halted", "review"},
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
		`(?s)function boardStateText\(r\) \{.*stateForm\(r, "pill"\)`))
	for _, banned := range []string{`r.host || "?"`, `r.workflow || "?"`, `r.state`} {
		row := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
		if row == nil {
			t.Fatal("app.js ships no boardRow renderer")
		}
		if strings.Contains(row[1], banned) {
			t.Errorf("the board row renders from the machine text %s", banned)
		}
	}

	// Every row carries the runs row's facts (T13, and the status column the
	// round-4 operator word restores, ruling T14): the state icon, the id, the
	// title, the status word, the host chip, and the age — the age in the
	// artboard's short form. The board's subject is the bare H1 title the
	// journal carries, in board form (CDT-763-C5).
	row := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)[1]
	for _, want := range []string{
		"stateIconNode(r)", `el("span", "board-id mono", runKey(r))`,
		"boardTitle(r)", `el("span", "board-state", runsMeta(r))`,
		`hostWord(r.host, "title")`,
		"fmtAgeShort(r.last_heartbeat_ts)",
	} {
		if !strings.Contains(row, want) {
			t.Errorf("the board row draws no %s", want)
		}
	}

	// The runs head is the artboard's: the three tabs (All, Active, Done) and
	// the Run-ticket verb (runs.html:4).
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<div id="runs-state"[^>]*data-conf="runs-filters"[^>]*>.*id="runs-filter-all".*`+
			`id="runs-filter-active".*id="runs-filter-done"`))

	// The mount points and the refresh: the rows land in the board view and
	// follow the board's cadence, and an empty journal says so in words.
	for _, id := range []string{"board-rows", "board-none", "runs-run-ticket"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s on the Runs page", id)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderBoard\(rows\) \{.*runsRows\(rows\).*boardRow\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function refreshBoard\(\) \{.*paintRunsModes\(runs\);`))
	// CDT-868 AC3: one refresh repaints every mode, so a mode the operator is not
	// looking at stays current for the switch back.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function paintRunsModes\(rows\) \{.*renderBoard\(rows\);.*renderKanban\(rows\);.*`+
			`renderTimeline\(rows\);`))
	if !strings.Contains(js, `"Nothing has run yet. Route work to start one."`) {
		t.Error("the board names no empty journal in words")
	}
}

// CDT-753-C6 H2: the Console's right pane answers the board's urgency head, so
// the highlighted row and the pane name one run. The default is the one order
// the view already prints (sortRuns through boardRows, the run id as the
// tie-break); a run whose journal state is terminal sits at the tail of that
// order, so a pane that preferred the newest finished heartbeat highlighted a
// row below the run that needs you. The conformance run measured it:
// Console run-row[5]:backgroundColor carried the selection highlight on the
// shipped run while the artboard highlights the run the pane answers.
func TestTheConsolePaneDefaultsToTheBoardsUrgencyHead(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := boardRulesFor(t, js)
	rows := summaryFixtureRows(t)

	// CDT-868 AC3/AC5: the Console's picked pane is gone; the Runs page's det
	// pane answers the list's head, picked from the page's one narrowed row set
	// by the page's one order.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderBoard\(rows\) \{.*runsRows\(rows\).*`+
			`if \(!boardPick && visible\.length\) boardPick = visible\[0\]\.run_id;`))
	body := regexp.MustCompile(`(?s)function renderBoard\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("the Runs page ships no list renderer to pick from")
	}
	// The pane has one order. A state filter or a heartbeat sort here re-opens
	// the divergence between the highlight and the pane.
	for _, banned := range []string{"TERMINAL_STATES", "last_heartbeat_ts", "sort(", "boardRows("} {
		if strings.Contains(body[1], banned) {
			t.Errorf("the drawer's default pick reads through %s: the pane answers the list's head, "+
				"which is the whole order narrowed by the shared filter (CDT-868 AC3)", banned)
		}
	}

	pick := readBoard(t, rules, rows)[0].row.RunID
	// The fixture carries a terminal run whose heartbeat is the newest in the
	// journal, so the head is not that run: the assertion bites on the rule H2
	// replaces, not on an empty set.
	head := readBoard(t, rules, rows)[0]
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
		t.Errorf("the det pane answers %q, want the halted run the list prints first", pick)
	}
}

// AC2: picking a row opens the artboard's side drawer beside the table, with
// no view change — the board stays on screen — and the drawer carries the
// run's facts, a link to the full run page, and a way to close it.
func TestPickingABoardRowOpensTheDrawerWithoutLeavingTheBoard(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	// The det pane ships in the board view (T13/T14, runs.html:24): the pane
	// answers the picked run, folded only while the journal serves no pick.
	board := regexp.MustCompile(`(?s)<div id="runs-mode-list".*?\n      </div>`).
		FindStringSubmatch(page)
	if board == nil {
		t.Fatal("index.html ships no Runs list mode container")
	}
	if strings.Contains(board[0], "Not built yet") {
		t.Error("the Runs list mode is still the C1 placeholder panel")
	}
	for _, want := range []string{
		`<aside id="board-drawer" class="board-det" aria-label="Selected run" hidden data-conf="selected-run">`,
		`id="board-drawer-slug"`, `id="board-drawer-title"`,
		`<dl id="board-drawer-facts"`, `id="board-drawer-why"`,
		`id="board-drawer-actions"`,
		`id="board-drawer-refusal"`,
	} {
		if !strings.Contains(board[0], want) {
			t.Errorf("the board view ships no drawer part %s", want)
		}
	}

	// A row is the pick: a real link that names the det pane it answers
	// (SPEC-050 AC4: the row's href is the run's page).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardRow\(r\) \{.*runLink\("board-row", r\.run_id\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`row\.setAttribute\("aria-controls", "board-drawer"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("board-rows"\)\.addEventListener\("click".*closest\("a\.board-row"\).*pickRunsRun`))

	// The pane opens in place: it unhides, and it calls no view change —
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

	// The pane answers the picked run: its id, its subject, the props grid,
	// the why prose, and the run's verbs.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderBoardDrawer\(\) \{.*runs\.find.*boardPick`))
	for _, want := range []string{
		`$("board-drawer-slug").textContent`,
		`$("board-drawer-title").textContent`,
		`pair(facts, "Host"`, `pair(facts, "Model"`,
		// The Retries row is hide-when-empty: a run with no halt claims no
		// budget (J3's served reading).
		`pairIf(facts, "Retries"`,
		`pair(facts, "Last output", fmtAge(progressTS.get(`,
		`const why = runsWhy(r);`,
		`whyNode.textContent = why;`,
		`whyNode.title = why;`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("the drawer draws no %s", want)
		}
	}

	// The pane is the surface: the board ships no link out of it (CDT-763-F3
	// ruling T6 — the row click answers in the pane, the page link retired).
	// The phone's own top action keeps its words (K13 is a kept behaviour).
	for _, banned := range []string{"board-drawer-open", "board-det-foot"} {
		if strings.Contains(js, banned) || strings.Contains(page, banned) {
			t.Errorf("app.js/index.html carry %s: the det pane's page link retired (T6)", banned)
		}
	}
	if strings.Contains(board[0], "Open the full run page") {
		t.Error("the Runs list mode ships the page link: the row click answers in the pane (T6)")
	}
	// The pane always answers a run (T13): no close verb, and the nav leaves
	// the pick alone — the pane hides with its own view section.
	if strings.Contains(js, "closeBoardDrawer") {
		t.Error("app.js ships closeBoardDrawer: the det pane always answers a run (T13)")
	}
	if strings.Contains(page, `id="board-drawer-close"`) {
		t.Error("index.html mounts a drawer close verb: the det pane has none (T13)")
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

	board := regexp.MustCompile(`(?s)<div id="runs-mode-list".*?\n      </div>`).
		FindStringSubmatch(page)
	if board == nil {
		t.Fatal("index.html ships no Runs list mode container")
	}
	for _, want := range []string{
		`<form id="board-drawer-steer" class="board-steer">`,
		`id="board-drawer-steer-text"`, `rows="2"`,
		`data-conf="steer-field"`,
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

	// The pane ships no send verb (CDT-763-F3 ruling T6): the artboard's
	// composer is the field alone, and Enter submits it.
	for _, banned := range []string{"board-steer-send", `"Send steer"`} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js ships %s: the composer has no send verb (T6)", banned)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("board-drawer-steer-text"\)\.addEventListener\("keydown", \(ev\) => \{.*`+
			`ev\.key === "Enter" && !ev\.shiftKey.*\$\("board-drawer-steer"\)\.requestSubmit\(\)`))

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

	// The composer is the artboard's field (runs.html:28): full width, the
	// secondary edge, the app face, 13 px.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)\.board-steer \{[^}]*display: flex;[^}]*margin: var\(--s-3\) 0 0;`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)\.board-steer textarea \{[^}]*width: 100%;[^}]*border: 1px solid var\(--line-subtle\);[^}]*background: var\(--app\);`))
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
	// with the none line, never an invented verb. CDT-763-F3 (ruling T6)
	// re-pins the row's words to the pane's own reading: the G6 verb order
	// (gateOrder, CDT-763-F4 ruling T13) and the pane's stop word ("Stop run").
	want := map[string][]string{
		// SPEC-054 AC7: a live run carries Suspend ahead of the pane's stop
		// word — the gate's order, destructive verb last.
		"cdt-672-web-ui-v2": {"Suspend", "Stop run"},
		// offers Answer and Stop (SPEC-044 CDT-731 AC7). Answer leads
		// (SPEC-045 ### CDT-809 AC3): the
		// gate decision is what the operator answers, and the note field is the
		// one path the parked budget leaves open. Resume stays hidden there —
		// the workflow_halt budget stays 0, so the Chief's resume gate always
		// refuses it. Retry left the row with SPEC-045 ### CDT-811 AC1: the
		// halt's 0-of-0 budget refuses it, and the pane draws refused verbs
		// nowhere (the decision pane keeps the card, disabled, with its tag).
		"cdt-671-progress-row":    {"Answer", "Stop run"},
		"cdt-674-readable-output": {"Retry"},
		// The operator-stopped run admits idempotent Stop beside its budget-
		// gated Retry (CDT-920 AC6).
		"cdt-690-web-ui-v2": {"Retry", "Stop run"},
		"cdt-688-docs-sync": nil,
	}
	for _, b := range readBoard(t, rules, summaryFixtureRows(t)) {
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

	board := regexp.MustCompile(`(?s)<div id="runs-mode-list".*?\n      </div>`).
		FindStringSubmatch(page)
	if board == nil {
		t.Fatal("index.html ships no Runs list mode container")
	}
	if strings.Contains(board[0], "Not built yet") {
		t.Error("the Runs list mode is still the C1 placeholder panel")
	}
	// The nav's contract is C1's: the page section the nav's aria-controls names
	// ships closed, and so does every Runs mode panel — the page opens one
	// mode (CDT-868 AC1).
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<div id="runs-mode-list"[^>]*hidden[^>]*>`))

	for _, sel := range []string{".runs-view", ".runs-head", ".board-tab",
		".runs-scroll-list", ".board-rows", ".board-row", ".board-grp", ".board-title",
		".board-id", ".board-state", ".board-det", ".board-props",
		".board-acts", ".board-act", ".board-drawer-none", ".board-log", ".chip"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the Runs list mode", sel)
		}
	}
	// The runs layout (T13): the list and the 368 px det pane share one row,
	// the row is one flex line, and the state text is grey (T17 — the icon is
	// the coloured element, the label never is).
	if !strings.Contains(cssBlock(t, css, ".board-layout"), "display: flex") {
		t.Error(".board-layout ships no flex rule: the pane is not beside the list")
	}
	if !strings.Contains(cssBlock(t, css, "body[data-view=\"runs\"][data-runs-mode=\"list\"] .board-det"), "width: var(--l-368)") {
		t.Error(".board-det carries not the artboard's 368 px pane (runs.html)")
	}
	if strings.Contains(cssBlock(t, css, ".board-state"), "var(--st") {
		t.Error(".board-state takes a --st token: the state text is grey (T17)")
	}
	for _, sel := range []string{".board-det", ".board-row", ".board-log"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "var(--app") && !strings.Contains(block, "var(--line") &&
			!strings.Contains(block, "var(--sunk") {
			t.Errorf("%s names no theme token: the board is unreadable in the dark theme", sel)
		}
	}
	// 375 px: the det pane drops under the list.
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".board-det") {
		t.Error("the narrow page leaves the det pane beside the list: 375 px overflows")
	}
	// CDT-763-F2 (T13): the rail is the one shared chief-linear rail — 224 px
	// expanded, 60 px collapsed — and two consumers pay it: the fixed
	// header's width and the desktop main's margin. The board's own fluid
	// formula and rail overrides died with the shared rail.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-screen="desktop"\] \{ --rail: var\(--l-224\); \}`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-screen="desktop"\]\[data-rail="collapsed"\] \{ --rail: var\(--l-60\); \}`))
	if n := strings.Count(css, "var(--rail)"); n != 2 {
		t.Errorf("style.css pays the rail back in %d rules, want 2 (the header's width, the desktop main's margin)", n)
	}

	// One token set serves every screen (CDT-763-F2 T15): the board scope
	// re-declares no palette — the scope block itself is gone with the
	// shared rail.
	if regexp.MustCompile(`body\[data-view="board"\] \{[^}]*--(bg|accent)\s*:`).MatchString(css) {
		t.Error("the board scope re-declares the palette: the per-view scopes died (T15)")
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
// kanbanRules is the shipped board model (SPEC-056 ### CDT-868 AC7/AC8): the
// Runs page's four shared bands, their words and state icons, the note an empty
// band carries, and the state words a card reads. The board owns no column
// vocabulary of its own — a column IS a band — so the list, the rail, Today, and
// the board all read the one membership table (CDT-788 R5, SPEC-045
// ### CDT-809, CDT-868 AC8).
type kanbanRules struct {
	js            string
	keys          []string
	words         map[string]string
	icons         map[string]string
	notes         map[string]string
	noteFallback  string
	bands         []bandRule
	boardWords    map[string]string
	stateFallback string
	inbox         inboxRules
}

// jsBandHeads lifts RUNS_GROUPS into the band keys, header words, and state
// icons the page ships, in the page's own order (CDT-868 AC4/AC8). The lane
// mirrors no copy of the table: it reads the shipped bytes.
func jsBandHeads(t *testing.T, js string) ([]string, map[string]string, map[string]string) {
	t.Helper()
	block := regexp.MustCompile(`(?s)const RUNS_GROUPS = \[(.*?)\n\];`).FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no RUNS_GROUPS table")
	}
	var keys []string
	words := map[string]string{}
	icons := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*\["([a-z-]+)", "([^"]+)", "([a-z-]+)",`).
		FindAllStringSubmatch(block[1], -1) {
		keys = append(keys, m[1])
		words[m[1]] = m[2]
		icons[m[1]] = m[3]
	}
	if len(keys) == 0 {
		t.Fatal("RUNS_GROUPS carries no band entry")
	}
	return keys, words, icons
}

// jsBandStateKeys is the state vocabulary the bands claim: every key a row can
// wear that a band names. The closed cover is proved over this set.
func jsBandStateKeys(t *testing.T, js string) []string {
	t.Helper()
	var out []string
	for _, band := range jsRunBands(t, js) {
		for _, k := range band.keys {
			if !containsString(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

func kanbanRulesFor(t *testing.T, js string) kanbanRules {
	t.Helper()
	keys, words, icons := jsBandHeads(t, js)
	return kanbanRules{
		js: js, keys: keys, words: words, icons: icons,
		notes:         jsStringMap(t, js, `(?s)const BOARD_BAND_EMPTY = \{(.*?)\n\};`),
		noteFallback:  jsStringConst(t, js, `const BOARD_BAND_EMPTY_FALLBACK = "([^"]+)"`),
		bands:         jsRunBands(t, js),
		boardWords:    jsStringMap(t, js, `(?s)const STATE_WORDS = \{(.*?)\};`),
		stateFallback: jsStringConst(t, js, `const BOARD_STATE_FALLBACK = "([^"]+)"`),
		inbox:         inboxRulesFor(t, js),
	}
}

// kanbanColumnKeyOf is the shipped column for one row: its shared band, the one
// membership rule every screen reads (CDT-788 R5, SPEC-045 ### CDT-809,
// CDT-868 AC8). A row the bands leave unplaced has no column, which is the
// defect the closed-cover test below refuses.
func kanbanColumnKeyOf(rules kanbanRules, c inboxReading) string {
	return bandKeyOf(rules.bands, c)
}

// kanbanColumnReading is one shipped column: its band key, its head word, its
// cards in the page's one order, and the note an empty band carries.
type kanbanColumnReading struct {
	key    string
	header string
	rows   []inboxReading
	note   string
}

// readKanban applies the shipped band set to the fixture: the four columns in
// the page's own order, each holding the page's one order narrowed to that band
// (CDT-790 AC1), and the note an empty band carries (CDT-868 AC8: an empty band
// keeps its column and says so).
func readKanban(t *testing.T, rules kanbanRules, rows []chief.RunDetail) []kanbanColumnReading {
	t.Helper()
	cards := sortReadings(t, rules.js, readInbox(rules.inbox, rows))
	out := make([]kanbanColumnReading, 0, len(rules.keys))
	for _, key := range rules.keys {
		col := kanbanColumnReading{key: key, header: rules.words[key]}
		if col.header == "" {
			col.header = rules.boardWords[key]
		}
		if col.header == "" {
			col.header = rules.stateFallback
		}
		for _, c := range cards {
			if kanbanColumnKeyOf(rules, c) == key {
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

// CDT-868 AC8 (the ticket's AC3): the board is the Runs list in columns — the
// page's four shared bands, one column each, in the page's own order, over the
// page's one row set. This replaces R2's board-owned column set
// (KANBAN_ORDER/KANBAN_COLUMNS) and CDT-809 AC4's per-viewer break-out.
func TestTheKanbanShowsTheArtboardsFourColumnsByDefault(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	// The head's parts are built from the shell's table (CDT-867 Copy-extract):
	// read the page as the browser's DOM holds it.
	page = shellPageHTML(t, page, webAsset(t, "app.js"))

	rules := kanbanRulesFor(t, js)
	rows := summaryFixtureRows(t)

	// The column set is the page's four bands, in the page's own order.
	if got := strings.Join(rules.keys, ","); got != "needs-you,running,suspended,done" {
		t.Fatalf("the board's columns are %q, want the page's four bands: "+
			"needs-you,running,suspended,done (CDT-868 AC8)", got)
	}
	// Each band wears its own word and its own state icon: the head is a plain
	// word the page owns, never a journal code.
	for _, want := range []struct{ key, word, icon string }{
		{"needs-you", "Needs you", "stalled"}, {"running", "Running", "running"},
		{"suspended", "Suspended", "suspended"}, {"done", "Done", "done"},
	} {
		if rules.words[want.key] != want.word {
			t.Errorf("the %s column is headed %q, want the page's word %q",
				want.key, rules.words[want.key], want.word)
		}
		if rules.icons[want.key] != want.icon {
			t.Errorf("the %s column's head wears no %s icon: the band's own state glyph left the head",
				want.key, want.icon)
		}
	}

	cols := readKanban(t, rules, rows)
	seen := map[string]int{}
	for _, c := range cols {
		if n := seen[c.key]; n > 0 {
			t.Errorf("the board draws the %s band in %d columns, want one", c.key, n+1)
		}
		seen[c.key]++
	}
	// Every run lands in exactly one column, and every column is the page's one
	// order narrowed to that band (CDT-790 AC1): no column re-sorts.
	cards := 0
	for _, c := range cols {
		cards += len(c.rows)
	}
	if cards != len(rows) {
		t.Errorf("the board draws %d cards for the fixture's %d runs", cards, len(rows))
	}
	shared := runIDsOf(sortRowsFor(t, js, rows))
	for _, c := range cols {
		ids := make([]string, 0, len(c.rows))
		for _, r := range c.rows {
			ids = append(ids, r.row.RunID)
		}
		if !isSubsequence(shared, ids) {
			t.Errorf("the %s column is not the shared order narrowed to the band (AC1): %v",
				c.header, ids)
		}
	}
	// The columns over the fixture's seven runs, read through the shared
	// membership: Needs you carries the run the served reading pages, Running
	// the live run, Suspended nothing, and Done the terminal history — the
	// finished runs, the failed run (Step-5 ruling Q2), and the run the operator
	// stopped (CDT-788 R3/AC4, CDT-868 AC4).
	for _, want := range []struct {
		key  string
		want int
	}{
		{"needs-you", 1}, {"running", 1}, {"suspended", 0}, {"done", 5},
	} {
		col, ok := kanbanColumnOf(cols, want.key)
		if !ok {
			t.Errorf("the board draws no %s column", want.key)
			continue
		}
		if len(col.rows) != want.want {
			t.Errorf("the %s column holds %d cards, want %d", col.header, len(col.rows), want.want)
		}
	}
	// The band set is closed: no state key of its own escapes into a column the
	// page did not name.
	for _, key := range jsBandStateKeys(t, js) {
		if containsString(rules.keys, key) {
			continue
		}
		if key == "running" {
			continue
		}
		if _, ok := kanbanColumnOf(cols, key); ok {
			t.Errorf("the board draws a %q column of its own: the columns are the page's four bands", key)
		}
	}

	// The shared membership: the columns read the bands RUNS_GROUPS decides, the
	// same rule Today, the rail, and the runs list read — so the Needs-you column
	// carries the rows the served reading pages and nothing else, and the
	// terminal history rides Done.
	needs, ok := kanbanColumnOf(cols, "needs-you")
	if !ok {
		t.Fatal("the board draws no column for the runs that need you")
	}
	for _, c := range needs.rows {
		if !c.needsYou {
			t.Errorf("the %q column carries %s, which the served reading says asks "+
				"nothing (CDT-788 R5, SPEC-045 ### CDT-809)", needs.header, c.row.RunID)
		}
	}
	done, ok := kanbanColumnOf(cols, "done")
	if !ok {
		t.Fatal("the board draws no Done column")
	}
	for _, key := range []string{"cdt-690-web-ui-v2", "cdt-674-readable-output"} {
		at := -1
		for i, c := range done.rows {
			if c.row.RunID == key {
				at = i
			}
		}
		if at < 0 {
			t.Errorf("%s is off the %q column: the board disagrees with the shared "+
				"band the runs list reads (SPEC-045 ### CDT-809)", key, done.header)
		}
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

	// The columns derive from the shipped bands, over the page's one narrowed row
	// set, and the view follows the page's cadence (CDT-868 AC3/AC8).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderKanban\(rows\) \{.*renderRunsFilters\(rows\);.*`+
			`for \(const \[key, word, iconKey\] of BOARD_BANDS\) \{.*kanbanColumn\(key, word, iconKey, boardBandRows\(rows, key\)\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardBandRows\(rows, key\) \{.*runsRows\(rows\)\.filter\(\(r\) => boardColumnFor\(r\) === key\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardColumnFor\(r\) \{.*return runGroupKey\(r\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const BOARD_BANDS = RUNS_GROUPS\.map\(\(\[key, word, iconKey\]\) => \[key, word, iconKey\]\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardBandHead\(key, word, iconKey, count\) \{.*kanban-column-n.*String\(count\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function refreshBoard\(\) \{.*paintRunsModes\(runs\);`))
	for _, id := range []string{"kanban-columns", "runs-filter-all", "runs-filter-active",
		"runs-filter-done", "runs-filter-toggle", "runs-run-ticket"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s on the Runs page", id)
		}
	}
	// The board mode owns no head, no verb, no tab row, and no count line of its
	// own (CDT-868 AC1): the page's one head carries them.
	for _, banned := range []string{`id="kanban-head"`, `id="kanban-run-ticket"`,
		`id="kanban-toggles"`, `id="kanban-tab-all"`, `id="kanban-tab-active"`,
		`id="kanban-count"`, `id="kanban-drawer-slot"`, `data-page-head="kanban"`} {
		if strings.Contains(page, banned) {
			t.Errorf("index.html mounts %s: the board mode rides the page's one head (CDT-868 AC1)", banned)
		}
	}
}

// The band cover is closed: every state key a row can wear is named by exactly
// one band, so a card never falls off the board and is never drawn twice. This
// replaces R2's fold table (KANBAN_FOLD), which mapped a state onto a column the
// board owned; CDT-868 AC4 folds the queue, the waiter, and the park into
// Suspended and the terminal states into Done.
func TestTheKanbanFoldsEveryOtherStateIntoADefaultColumn(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := kanbanRulesFor(t, js)

	for _, want := range [][2]string{
		{"claimed", "running"}, {"stalled", "running"},
		{"new", "suspended"}, {"waiting", "suspended"},
		{"queued", "suspended"}, {"suspended", "suspended"},
		{"completed", "done"}, {"failed", "done"},
		{"stopped", "done"}, {"halted", "done"},
	} {
		got := ""
		for _, band := range rules.bands {
			if containsString(band.keys, want[0]) {
				got = band.key
			}
		}
		if got != want[1] {
			t.Errorf("the board puts the %s state in %q, want %q (CDT-868 AC4)",
				want[0], got, want[1])
		}
	}
	// A state every band claims is a run the list draws twice, so the cover must
	// be disjoint.
	claims := map[string][]string{}
	for _, band := range rules.bands {
		for _, k := range band.keys {
			claims[k] = append(claims[k], band.key)
		}
	}
	for _, key := range jsBandStateKeys(t, js) {
		if len(claims[key]) != 1 {
			t.Errorf("the %s state is claimed by %v: a run the bands claim twice rides two columns",
				key, claims[key])
		}
	}
	// The band test is the renderer's only membership rule: boardColumnFor
	// answers runGroupKey, so a card's column is the band and nothing else.
	membership := regexp.MustCompile(`(?s)function boardColumnFor\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if membership == nil {
		t.Fatal("app.js ships no boardColumnFor rule")
	}
	for _, banned := range []string{"KANBAN_FOLD", "kanbanToggles", "kanbanFoldOf", "switch ("} {
		if strings.Contains(membership[1], banned) {
			t.Errorf("boardColumnFor reads %s: the board owns a column vocabulary the page retired (AC8)", banned)
		}
	}
	// Every band carries a word and an icon, so a column head always reads.
	for _, key := range rules.keys {
		if rules.words[key] == "" || rules.icons[key] == "" {
			t.Errorf("the %s band ships no word or icon: the column head reads blank", key)
		}
	}
}

// CDT-809 AC4's per-viewer break-out retires with the board's own column set
// (SPEC-056 ### CDT-868 AC8): every band draws its column, so a state is never
// hidden behind a toggle the operator must find. The state that used to need one
// keeps its own reading on the card.
func TestAKanbanStateToggleGivesThatStateItsOwnColumn(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := kanbanRulesFor(t, js)
	rows := summaryFixtureRows(t)

	// No toggle row, no toggle table, no saved toggle set reaches the page.
	for _, banned := range []string{"KANBAN_TOGGLES", "KANBAN_ORDER", "KANBAN_COLUMNS",
		"kanbanToggles", "renderKanbanToggles", "kanbanOpen", "kanbanVisibleColumns",
		"kanbanFiltered", "rememberKanbanToggles", "storedKanbanToggles",
		`"kanban-toggles"`, `data-conf="kanban-toggle"`} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js keeps %s: the board's per-viewer column toggle is retired (CDT-868 AC8)", banned)
		}
	}
	for _, banned := range []string{`id="kanban-toggles"`, `data-conf="kanban-toggle"`} {
		if strings.Contains(page, banned) {
			t.Errorf("index.html mounts %s: the board ships no toggle row (CDT-868 AC8)", banned)
		}
	}
	// Every band draws its column over the fixture, including the band the
	// fixture leaves empty: the park that used to need a toggle is on the board.
	cols := readKanban(t, rules, rows)
	if len(cols) != len(rules.keys) {
		t.Errorf("the board draws %d columns for the page's %d bands", len(cols), len(rules.keys))
	}
	for _, key := range []string{"suspended", "needs-you", "running", "done"} {
		if _, ok := kanbanColumnOf(cols, key); !ok {
			t.Errorf("the board draws no %s column: every band keeps its column", key)
		}
	}
	// The renderer's loop is unconditional: no filter of the band set, no
	// viewer choice.
	render := regexp.MustCompile(`(?s)function renderKanban\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if render == nil {
		t.Fatal("app.js ships no renderKanban renderer")
	}
	for _, banned := range []string{".filter(", "kanbanToggles", "tab[0]", "boardFilter ==="} {
		if strings.Contains(render[1], banned) {
			t.Errorf("renderKanban narrows the band set through %s: the four bands always draw (AC8)", banned)
		}
	}
	// The state keeps its reading on the card: the icon line words the run, so
	// a card in a band of another state still names its own state.
	card := regexp.MustCompile(`(?s)function kanbanCard\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no kanbanCard(r) renderer")
	}
	for _, want := range []string{"meta.appendChild(stateIconNode(r));",
		`el("span", "kanban-meta-word", kanbanMeta(r))`} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the card draws no %s: a card in a band of another state names no state of its own", want)
		}
	}
}

// The board stores no choice of its own (SPEC-056 ### CDT-868 AC3): the filter,
// the pick, and the mode are the page's one state, and the page keeps only the
// keys it names. R2's saved toggle set retired with the toggle.
func TestTheKanbanToggleSetIsSavedAndOffByDefault(t *testing.T) {
	js := webAsset(t, "app.js")

	for _, banned := range []string{"KANBAN_TOGGLE_KEY", "TIMELINE_WINDOW_KEY",
		"KANBAN_EMPTY_KEY", "chief.kanbanToggles", "chief.timelineWindow"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js names the storage key %s: the board and the timeline store no choice (CDT-868 AC3)", banned)
		}
	}
	// The page's state is one shared triple, opened at the page's own default.
	for _, want := range []string{`let boardFilter = "active";`,
		`let runsValues = { host: "", workflow: "" };`,
		`let boardPick = "";`, `let runsMode = "list";`} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js ships no %s: the Runs page's shared state is incomplete (AC3)", want)
		}
	}
	// The one storage pair stays the page's only writer, and the keys it may
	// write are the set the census reads.
	for _, key := range pageStorageKeys {
		if !strings.Contains(js, `const `+key+` = "`) {
			t.Errorf("the page's key set names %s, which app.js never declares", key)
		}
	}
}

// Every run rides the board exactly once: the band cover is closed and
// disjoint, so no run leaves the board and none is drawn twice.
func TestNoRunEverLeavesTheKanbanBoard(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := kanbanRulesFor(t, js)
	rows := summaryFixtureRows(t)

	cols := readKanban(t, rules, rows)
	seen := map[string]int{}
	for _, c := range cols {
		for _, r := range c.rows {
			seen[r.row.RunID]++
		}
	}
	for _, r := range rows {
		if seen[r.RunID] != 1 {
			t.Errorf("the board draws run %s %d times: every run rides the board once",
				r.RunID, seen[r.RunID])
		}
	}
	if len(seen) != len(rows) {
		t.Errorf("the board draws %d of the fixture's %d runs", len(seen), len(rows))
	}
	for _, c := range cols {
		for _, r := range c.rows {
			if want := kanbanColumnKeyOf(rules, r); want != c.key {
				t.Errorf("run %s lands in the %q column, want %q",
					r.row.RunID, c.header, want)
			}
		}
	}

	// CDT-763-F3 (QA P3): the card's top line is the artboard's id-and-host row
	// alone. The driver's round-3 word on BOARD — "no state word beside the id;
	// the icon line already says it" — supersedes ruling K4 (3e92aabf), which
	// gave a card folded out of its own column a state pill there. The state
	// reading stays on the bot line: the icon plus the run's own words.
	card := regexp.MustCompile(`(?s)function kanbanCard\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no kanbanCard(r) renderer")
	}
	for _, want := range []string{`el("span", "kanban-ticket", runKey(r))`,
		`el("span", "kanban-host", hostWord(r.host, "title"))`} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the card's top line draws no %s (kanban.html:13)", want)
		}
	}
	for _, banned := range []string{"kanban-card-state", "columnKey"} {
		if strings.Contains(card[1], banned) {
			t.Errorf("kanbanCard carries %s: the state word beside the id is retired "+
				"(the driver's round-3 word supersedes K4)", banned)
		}
	}
	if !strings.Contains(js, "kanbanCard(r)") {
		t.Error("kanbanColumn never draws its cards through kanbanCard(r)")
	}
	css := webAsset(t, "style.css")
	if strings.Contains(css, "kanban-card-state") {
		t.Error("style.css still styles the retired .kanban-card-state pill")
	}
	// K4's size clause survives for the host chip: the artboard's host box
	// (Kanban.dc.html:43 — 11 px, normal leading, no border) fits the board's
	// 18 px card top line.
	hostBox := cssBlock(t, css, `body[data-view="runs"][data-runs-mode="board"] .kanban-host`)
	for _, want := range []string{"font-size: var(--t-meta)", "line-height: var(--lh-meta)", "border: 0"} {
		if !strings.Contains(hostBox, want) {
			t.Errorf("the kanban host chip ships no %s: the chip must fit the board's "+
				"18 px card top line", want)
		}
	}
}

// --- The Console's run list (CDT-753-C6 ruling R4, amended by CDT-788 AC2) --
// R4 (CDT-759 comment a0b50390, recorded bb2b4b89) put the artboard's flat rows
// first and the per-ticket group heads behind a toggle. CDT-788 AC2 makes one
// row per ticket unconditional (R1) and retires that toggle; the row it owned
// carries the list's tabs, and AC6 makes the Active set the default.

// R4's list clause, as amended: flat rows in the board's own order, narrowed by
// the list's tab, with the per-ticket group heads gone from the page.
func TestTheConsoleListIsFlatRowsByDefault(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	// CDT-868 AC5: the Console's duplicate list is gone, so this law reads the
	// page's ONE runs list — flat rows in the board's own order, narrowed by the
	// shared filter, the per-ticket group heads still absent.
	list := regexp.MustCompile(`(?s)function renderBoard\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if list == nil {
		t.Fatal("the Runs page ships no list renderer")
	}
	if !strings.Contains(js, "const list = runsRows(rows);") ||
		!strings.Contains(js, "function runsRows(rows) {") {
		t.Error("the Runs list draws no runsRows(rows): the rows leave the board's order " +
			"and the page's one shared filter (CDT-788 AC6, CDT-868 AC3)")
	}
	if !strings.Contains(list[1], "boardRow(r)") {
		t.Error("the flat list draws no boardRow(r): the artboard's rows did not land")
	}
	// The literal `"group-head"` is the Console list's own class; the command
	// palette's group caption ("palette-group-head") is a different surface and
	// is not the Console's second runs list.
	for _, banned := range []string{"groupBlock(", `"group-head"`, "runsByTicket(", "consoleGroup",
		"renderGroups(", "runCard("} {
		if strings.Contains(js, banned) {
			t.Errorf("the page still ships %s: the Console's second list is gone (CDT-868 AC5)", banned)
		}
	}

	// The list's controls ride the page head, and the rows follow them inside
	// the one runs region (CDT-868 AC1/AC5): filters < rows, behind the nav.
	head := strings.Index(page, `data-page-head="runs"`)
	filters := strings.Index(page, `data-conf="runs-filters"`)
	region := strings.Index(page, `data-region="runs-list"`)
	rows := strings.Index(page, `id="board-rows"`)
	if head < 0 || filters < 0 || region < 0 || rows < 0 {
		t.Fatalf("the Runs page ships no head/filter/region/rows part: head=%d filters=%d region=%d rows=%d",
			head, filters, region, rows)
	}
	if !(head < filters && filters < region && region < rows) {
		t.Error("the Runs filters are not on the page head above the one runs region")
	}
	if n := strings.Count(page, `data-region="runs-list"`); n != 1 {
		t.Errorf("the page ships %d runs-list regions, want the Runs page's one (CDT-868 AC5)", n)
	}
	for _, gone := range []string{`id="console-toggles"`, `id="ticket-groups"`,
		`id="console-command"`, `class="console-columns"`, `id="view-console"`} {
		if strings.Contains(page, gone) {
			t.Errorf("index.html still ships %s: the Console page and its list are removed (CDT-868 AC5)", gone)
		}
	}
}

// R4's clause 3, amended by CDT-763-C8 ruling H4: a flat retry row still reads
// as a retry — its own run id stays on the row and its STINT cell stays — and
// no row is merged. The row's first cell is now the state glyph, so the attempt
// reading lives where H4 puts it: the pane's facts and the group head's
// "attempt N" wording.
func TestAFlatConsoleRowKeepsItsRunIDAndAttempt(t *testing.T) {
	js := webAsset(t, "app.js")

	// CDT-868 AC4/AC5: the flat row is the Runs list's row — the Console's card
	// is gone, and the row keeps the run id, the icon, and the age.
	card := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if card == nil {
		t.Fatal("the Runs list ships no row renderer")
	}
	for _, want := range []string{
		`stateIconNode(r)`,
		`runLink("board-row", r.run_id)`,
		`row.dataset.runPick = r.run_id`,
		`el("span", "board-age", fmtAgeShort(r.last_heartbeat_ts))`,
	} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the flat run row draws no %s: a retry row must read as a retry", want)
		}
	}
	// The artboard's row carries no stint cell (chief-linear console.html:
	// Run, State, Host, Beat) — the stint retired with the canvas; H4's
	// attempt reading lives in the group head's wording.
	for _, banned := range []string{"run-stint", "r.attempt", "board-grp"} {
		if strings.Contains(card[1], banned) {
			t.Errorf("the flat run row prints %s: the row names the run, not its attempt or band", banned)
		}
	}
	// The attempt reading's carrier moves with the grouping (CDT-788 AC2): the
	// newest attempt's detail lists the earlier attempts, each naming its own
	// run id. The pane's facts line retired with the canvas — the artboard's
	// det carries the icon, the id, the verbs, and the journal.
	earlier := regexp.MustCompile(`(?s)function renderEarlierAttempts\(d\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if earlier == nil || !strings.Contains(earlier[1], `runLink("attempt-link", r.run_id)`) {
		t.Error(`the detail lists no earlier-attempt row: the attempt left the page ` +
			`with the row cell and the group head (CDT-788 AC2)`)
	}
	// The det pane's Status row leads with the state icon (the system's one
	// coloured element) and names the picked run.
	drawer := regexp.MustCompile(`(?s)function renderBoardDrawer\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if drawer == nil {
		t.Fatal("the Runs page ships no det pane renderer")
	}
	if !strings.Contains(drawer[1], `facts.appendChild(el("dt", "", "Status"));`) ||
		!strings.Contains(drawer[1], "stateIconNode(r)") ||
		!strings.Contains(drawer[1], `'data-conf="status-pill"'`) {
		t.Error("the det pane draws no status row: the picked run's state left the pane")
	}
	// The flat path is one row per run: the list maps the rows themselves, so
	// two attempts of one ticket never fold into one row (the superseded
	// attempt is folded away by ticketRows, and the newest one is a row).
	list := regexp.MustCompile(`(?s)function renderBoard\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if list == nil || !strings.Contains(list[1], "for (const r of group)") {
		t.Error("the flat list draws no row per board row: the rows are merged")
	}
}

// CDT-763-C8 ruling H4: the run row's first cell is the board's status glyph —
// the artboard's five glyphs on the states it draws them for, the neutral dot
// on every other state, and the state word in the cell's accessible name. No
// glyph the board does not draw is invented.
// CDT-763-F2 (T17): the Console's RUN_GLYPHS died with the canvas artboard —
// the row leads with the same five state icons every screen wears
// (chief-linear _icons.sh), the icon is the only coloured element, and the
// state word rides the cell's tooltip and aria-label.
func TestTheConsoleRowLeadsWithTheBoardsStatusGlyph(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	table := regexp.MustCompile(`(?s)const STATE_ICON = \{(.*?)\n\};`).FindStringSubmatch(js)
	if table == nil {
		t.Fatal("app.js ships no STATE_ICON table")
	}
	for _, want := range []string{
		`stroke="var(--q)"`, `stroke-dasharray="2.2 2"`,
		`fill="var(--run)"`, `fill="var(--stall)"`, `fill="var(--stop)"`,
		`fill="var(--done)"`,
	} {
		if !strings.Contains(table[1], want) {
			t.Errorf("the icon table carries no %s: the chief-linear _icons.sh source did not land", want)
		}
	}
	// The map is a closed set of five; the fold falls closed to queued.
	for _, invented := range []string{"claimed:", "failed:", "halted:"} {
		if strings.Contains(table[1], invented+"\n") {
			t.Errorf("the icon table invents a %s entry: the map is the five states (T17)", invented)
		}
	}

	cell := regexp.MustCompile(`(?s)function runGlyphCell\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if cell == nil {
		t.Fatal("app.js ships no runGlyphCell renderer")
	}
	for _, want := range []string{
		`stateIconNode(r)`, `cell.dataset.state = stateIconKey(r)`,
		`cell.setAttribute("aria-label", word)`, `cell.title = word`,
	} {
		if !strings.Contains(cell[1], want) {
			t.Errorf("the status glyph cell ships no %s: an unlisted state must name its state, fail closed", want)
		}
	}

	// The icon's colours ride its own SVG tokens; the cell paints no per-state
	// colour (the icon is the coloured element).
	for _, sel := range []string{
		`.board-row .run-glyph[data-state="running"]`,
		`.board-row .run-glyph[data-state="halted:stalled"]`,
		`.board-row .run-glyph[data-state="completed"]`,
		`.kanban-card[data-state="running"]`,
		`.timeline-strip[data-state="running"]`,
	} {
		if regexp.MustCompile(`(?s)` + regexp.QuoteMeta(sel) + ` \{([^}]*)\}`).MatchString(css) {
			t.Errorf("%s still paints the glyph cell: the per-state colour died (T17)", sel)
		}
	}
}

// CDT-763-F2 QA F2 (P1): the runs list lost the stalled halt. Its served
// state is halted:stalled, so runStateKey names it "halted", and the Needs-you
// group's test claimed only "stalled" and "stopped" — no bucket took the run,
// so the list drew 6 rows for 7 runs and headed "Needs you 1" while the rail,
// the inbox, and the phone badge all said 2. The group set is a closed cover of
// the state keys a row can carry. From CDT-788 the "Needs you" group is the
// served needs_operator reading, and the halts it leaves out are Done-side
// history (AC4).
func TestTheRunsGroupsGiveEveryStateOneBucket(t *testing.T) {
	js := webAsset(t, "app.js")
	table := regexp.MustCompile(`(?s)const RUNS_GROUPS = \[(.*?)\n\];`).
		FindStringSubmatch(js)
	if table == nil {
		t.Fatal("app.js ships no RUNS_GROUPS table")
	}
	// From CDT-788 the tests read the row, so each entry is lifted from its
	// arrow body to the next entry: the four groups, in the artboard's order.
	heads := regexp.MustCompile(`(?m)^\s*\["([a-z-]+)",\s*"[^"]*",\s*"([a-z]+)",\s*\(r\)\s*=>`).
		FindAllStringSubmatchIndex(table[1], -1)
	if len(heads) != 4 {
		t.Fatalf("the runs table carries %d groups, want the artboard's four", len(heads))
	}
	want := []string{"needs-you", "running", "suspended", "done"}
	claims := map[string][]string{}
	needsBody := ""
	for i, h := range heads {
		key := table[1][h[2]:h[3]]
		if key != want[i] {
			t.Errorf("group %d is %q, want the artboard's %q", i, key, want[i])
		}
		bodyEnd := len(table[1])
		if i+1 < len(heads) {
			bodyEnd = heads[i+1][0]
		}
		body := table[1][h[1]:bodyEnd]
		if key == "needs-you" {
			needsBody = body
		}
		// One claim per group: a body that names a key twice (the done group
		// folds the operator halt into "stopped" and tests it again) is still
		// one bucket.
		seen := map[string]bool{}
		for _, quoted := range regexp.MustCompile(`"([a-z]+)"`).FindAllStringSubmatch(body, -1) {
			if seen[quoted[1]] {
				continue
			}
			seen[quoted[1]] = true
			claims[quoted[1]] = append(claims[quoted[1]], key)
		}
	}
	// Needs you is the served reading, not a state list (CDT-788 AC1).
	if !strings.Contains(needsBody, "r.needs_operator === true") {
		t.Error(`the "Needs you" group tests no r.needs_operator: the page carried ` +
			`its own copy of the live-work rule (CDT-788 AC1)`)
	}
	// Every state key runStateKey can name — the folds it applies are the
	// operator-halt fold, the stalled fold, the spawn-slot fold, and stateKey's
	// halt split — lands in exactly one group. A key with no bucket leaves the
	// list; a key with two lands twice.
	for key, group := range map[string]string{
		"new": "suspended", "waiting": "suspended", "queued": "suspended",
		"suspended": "suspended",
		"claimed":   "running", "running": "running", "stalled": "running",
		"completed": "done", "failed": "done",
		// CDT-788 AC4: the halt you chose, and every halt the reading leaves
		// standing, are Done-side history.
		"halted": "done", "stopped": "done",
	} {
		if got := claims[key]; len(got) != 1 || got[0] != group {
			t.Errorf("the state key %q lands in %v, want %v: a run the list cannot "+
				"place disappears (CDT-763-F2 QA F2)", key, got, group)
		}
	}
}

// CDT-763-F2 QA F3 (P1): no board-row surface offered an enabled, recommended
// Resume for the resumable stalled run, and the needs pane printed the banned
// "no resume route" tag. chiefd serves the cell on the board — apiRuns answers
// with c.Details() and detail.go sets ResumeSupported from the host's resume
// route — and only the staged fixture's boardRow dropped the field (detailRow
// carried it), so ACTIONS' needsResumeRoute gate took Resume away from the
// runs det pane, Today, chat, the phone card, and the needs pane.
func TestTheConformanceBoardRowCarriesTheServedResumeRoute(t *testing.T) {
	view, err := os.ReadFile(filepath.Join("web", "conformance", "fixture-view.js"))
	if err != nil {
		t.Fatalf("the staged page's fixture view is unreadable: %v", err)
	}
	body := regexp.MustCompile(`(?s)function boardRow\(d\) \{(.*?)\n  \}`).
		FindStringSubmatch(string(view))
	if body == nil {
		t.Fatal("fixture-view.js ships no boardRow fold")
	}
	if !strings.Contains(body[1], "if (d.host) r.resume_supported = true;") {
		t.Error("the staged board row carries no resume route: every board-row " +
			"surface loses Resume and the needs pane prints the no-route tag (QA F3)")
	}

	// The product is the authority the fixture copies: the board serves the
	// detail fold, and the detail fold names the resume route.
	for _, pin := range []struct{ path, want string }{
		{filepath.Join("..", "..", "chief", "api.go"), "runs, err := c.Details(r.Context())"},
		{filepath.Join("..", "..", "chief", "detail.go"), "d.ResumeSupported = hostadapter.ResumeRoute(host)"},
	} {
		raw, err := os.ReadFile(pin.path)
		if err != nil {
			t.Errorf("%s is unreadable: %v", pin.path, err)
			continue
		}
		if !strings.Contains(string(raw), pin.want) {
			t.Errorf("%s no longer carries %q: the board stopped serving the cell the "+
				"fixture copies (QA F3 boundary)", pin.path, pin.want)
		}
	}
}

// TestTheStagedBoardRowNamesTheSlotWaitersGrantHost pins the CDT-763-F2 QA F4
// expectation for the queued run CDT-670: its chip reads "Claude" and the
// Console's host cell reads "claude" (runs.html:17, console.html), because
// chiefd serves the host the refused grant named (chief.go: the waiting slot's
// stand-in). The staged fold copied every other board-row field and left this
// rule out, so the staged row wore no host and the chip cell stayed empty.
func TestTheStagedBoardRowNamesTheSlotWaitersGrantHost(t *testing.T) {
	view, err := os.ReadFile(filepath.Join("web", "conformance", "fixture-view.js"))
	if err != nil {
		t.Fatalf("the staged page's fixture view is unreadable: %v", err)
	}
	body := regexp.MustCompile(`(?s)function boardRow\(d\) \{(.*?)\n  \}`).
		FindStringSubmatch(string(view))
	if body == nil {
		t.Fatal("fixture-view.js ships no boardRow fold")
	}
	if !strings.Contains(body[1],
		`if (!r.host && d.slotState === "waiting" && d.slotHost) r.host = d.slotHost;`) {
		t.Error("the staged board row gives the slot waiter no host: the runs chip and " +
			"the Console host cell print nothing where chiefd serves the grant's host (QA F4)")
	}

	// The product is the authority the fixture copies: the waiting slot's
	// refused grant stands in for a start record the run has not journaled.
	// CDT-822 moved the serve-time tail of the board row (the host stand-in
	// among it) into chief/boardcache.go's finishStatus — the rule, not the
	// file, is what the fixture copies.
	raw, err := os.ReadFile(filepath.Join("..", "..", "chief", "boardcache.go"))
	if err != nil {
		t.Fatalf("chief/boardcache.go is unreadable: %v", err)
	}
	if !strings.Contains(string(raw),
		"if rs.Host == \"\" && slot == queue.SlotWaiting {\n\t\trs.Host = slotHost") {
		t.Error("chief.go no longer stands the refused grant's host in for the waiting run: " +
			"the fixture's stand-in lost its authority (QA F4 boundary)")
	}

	// The staged journal names the grant's host for the queued run.
	fx, err := os.ReadFile(filepath.Join("web", "conformance", "fixture.json"))
	if err != nil {
		t.Fatalf("the staged fixture is unreadable: %v", err)
	}
	if !regexp.MustCompile(`"run_id": "cdt-670-setup-restart"[\s\S]{0,160}"slot_host": "claude-code"`).
		MatchString(string(fx)) {
		t.Error("the staged fixture carries no refused-grant host for the queued run")
	}
}

// CDT-763-F2 QA F4 (P2): "—" printed in four meta lines — the runs row's host
// chip and age, the inbox row's age, the phone row's age, and the Console's
// host cell. T5.2/D3's hide-when-empty law retires the placeholder from the
// fact lines: a fact the journal does not carry is absent, and the artboards
// draw an empty cell (runs.html:17 <span class="age"></span>). The Console's
// Beat column is the one exception — "—" is console.html's own literal (T20).
func TestTheMetaLinesHideAnAbsentFact(t *testing.T) {
	js := webAsset(t, "app.js")

	for _, name := range []string{"fmtAgeShort", "hostWord"} {
		body := regexp.MustCompile(`(?s)function ` + name + `\([^)]*\) \{(.*?)\n\}`).
			FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s rule", name)
		}
		if strings.Contains(body[1], `"—"`) {
			t.Errorf("%s prints the em-dash placeholder for an absent fact: the meta "+
				"lines hide it (T5.2/D3, CDT-763-F2 QA F4)", name)
		}
	}

	// A run with no host wears no chip — the bordered pill is the placeholder.
	row := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if row == nil {
		t.Fatal("app.js ships no boardRow renderer")
	}
	if !regexp.MustCompile(`hostWord\(r\.host, "title"\);\s*\n?\s*if \(host\)`).
		MatchString(row[1]) {
		t.Error(`the runs row appends the host chip unconditionally: a hostless run wears an empty "—" chip (QA F4)`)
	}

	// The Console's Beat column retired with the page (CDT-868 AC5), and the
	// sanctioned em-dash allowance retires with it: no runs surface prints a
	// placeholder for a fact the run does not carry.
	for _, retired := range []string{"CONSOLE_BEAT_NONE", `"run-age"`} {
		if strings.Contains(js, retired) {
			t.Errorf("app.js keeps %s: the Console's absence allowance retired with its "+
				"page, so the em-dash is sanctioned nowhere (CDT-868 AC5)", retired)
		}
	}
}

// CDT-763-F2 QA F6 (P2), carried by CDT-872 AC2/AC5: a phone row's one-line
// cells clip with an ellipsis at the body's own 13px, and the phone halt card's
// prose lines (the title and the why line) are the artboard's wrapping prose
// (phone-needs.html `.ti` / `.why`) — the two shapes stay distinct.
func TestThePhoneRowTitlesTruncateToTheirOneLine(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	for _, sel := range []string{".line-ti", ".line-id", ".phone-halt-key"} {
		for _, decl := range []string{"white-space: nowrap", "overflow: hidden",
			"text-overflow: ellipsis"} {
			if !cssRulesLastState(rules, sel, decl) {
				t.Errorf("%s ships no %s: the phone row wraps to two lines and wears the "+
					"canvas type (phone.html:18, T5.3 R6, QA F6)", sel, decl)
			}
		}
	}
	if !cssRulesLastState(rules, "a.line", "font-size: var(--t-body)") {
		t.Error(`a.line ships no font-size: 13px: the digest row wears the canvas type (QA F7)`)
	}
	for _, sel := range []string{".line-ti", ".line-id", "a.line"} {
		if cssRulesLastState(rules, sel, "overflow-wrap: anywhere") {
			t.Errorf("%s keeps overflow-wrap: anywhere: the line breaks instead of clipping", sel)
		}
	}
	// The halt card's prose wraps by the artboard's design — it is bounded by
	// the card, so it is never the clipped row shape. The title is the body's
	// 13px line and the why line the artboard's smaller 12px reading
	// (phone-needs.html `.ti` / `.why`).
	for _, want := range []struct{ sel, size string }{
		{".phone-halt-title", "font-size: var(--t-body)"},
		{".phone-halt-why", "font-size: var(--t-small)"},
	} {
		if !cssRulesLastState(rules, want.sel, "overflow-wrap: anywhere") {
			t.Errorf("%s ships no overflow-wrap: anywhere: the card's prose has no "+
				"break rule and overruns the card (phone-needs.html)", want.sel)
		}
		if !cssRulesLastState(rules, want.sel, want.size) {
			t.Errorf("%s ships no %s: the card's prose wears the canvas type (QA F7)",
				want.sel, want.size)
		}
	}
}

// CDT-763-F2 (T23): the acceptance render's stage driver seeds the theme, the
// screen's OWN view, and the open action. The live lane takes the view from
// measure.js's state map; the render mode ships no driver, so a render-boot
// that seeds no view boots every screen on the page's default — each shot
// would be the Needs-you screen, and the driver's pair review would score the
// same view nine times.
func TestTheRenderBootSeedsTheScreensOwnView(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("web", "conformance", "render-boot.js"))
	if err != nil {
		t.Fatalf("the render driver is unreadable: %v", err)
	}
	boot := string(raw)
	for _, want := range []string{
		"Runs: \"runs\"", "Needs: \"triage\"",
		// CDT-870 AC1/AC8: the run detail is the overlay over the Runs list, so the
		// Detail screen's shot is the Runs page in its list mode with the overlay
		// raised — the retired `detail` view has no place left to paint.
		"Detail: \"runs\"",
		"Today: \"summary\"", "Kanban: \"runs\"", "Timeline: \"runs\"",
		"Chat: \"chat\"", "RunTicket: \"runs\"", "Phone: \"summary\"",
		// CDT-869 AC1/AC8: the dialog is shot over the pages it opens on, and
		// its two answer states ride the same screen map.
		"RunTicketChat: \"chat\"", "RunTicketRuns: \"runs\"",
		"RunTicketResult: \"runs\"", "RunTicketError: \"runs\"",
		`const MODES = { Runs: "list", Kanban: "board", Timeline: "timeline",`,
		`Detail: "list",`,
		`RunTicket: "list", RunTicketRuns: "list", RunTicketResult: "list",`,
		"window.showView(view)",
		"window.setRunsMode(mode)",
		`(window.__conf && window.__conf.screen)`,
		// CDT-870 AC4/AC7: the shot names the tab it opens on, and a disabled-verb
		// shot names the run whose gate refuses the verb. Both ride the page's own
		// verbs — showRunTab and openDetail — and a tab write is no navigation.
		`const tab = q.get("tab") || "";`,
		`window.openDetail(q.get("run")`,
		"if (window.showRunTab) window.showRunTab(tab);",
	} {
		if strings.Contains(boot, "\"console\"") {
			t.Error(`render-boot.js seeds a "console" screen: the Console page is gone (CDT-868 AC5)`)
		}
		if !strings.Contains(boot, want) {
			t.Errorf("render-boot.js ships no %s: the staged shot renders the default "+
				"view, not the screen it names (T23)", want)
		}
	}
	// The theme seed lands before the view: the boot chain puts render-boot
	// ahead of app.js, and the view applies on load (after app.js boots).
	theme := strings.Index(boot, `localStorage.setItem("chief.theme"`)
	view := strings.Index(boot, "window.addEventListener")
	if theme < 0 || view < 0 || theme > view {
		t.Error("render-boot.js applies the view before the theme seed: the shot opens unthemed")
	}
}

// CDT-763-F2 QA F1 (P1): the five state icons painted black, and the queued
// dashed circle and the running outline painted nothing. The cause is the
// parse, not var(): the STATE_ICON sources are the artboard's inline HTML,
// where the HTML parser supplies the SVG namespace, and the same bytes through
// DOMParser("image/svg+xml") parse to namespace-less elements (namespaceURI
// null, no CSSStyleDeclaration) that are not SVG elements at all. iconNode
// declares the namespace on the source it parses, so the imported tree is real
// SVG and the source's own var() paints resolve. Measured on the served page:
// --stall rgb(224,122,46), --stop rgb(229,72,77), --done rgb(94,106,210),
// --q rgb(154,154,163) with the dash, --run rgb(217,165,32).
func TestTheImportedIconsCarryTheSVGNamespace(t *testing.T) {
	js := webAsset(t, "app.js")

	if got := jsStringConst(t, js, `const SVG_NS = "([^"]+)"`); got != "http://www.w3.org/2000/svg" {
		t.Errorf("the icon parse declares namespace %q, want the SVG namespace (CDT-763-F2 QA F1)", got)
	}

	node := regexp.MustCompile(`(?s)function iconNode\(src\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if node == nil {
		t.Fatal("app.js ships no iconNode rule")
	}
	for _, want := range []string{
		`src.replace("<svg", "<svg" + SVG_NS_ATTR)`,
		`"image/svg+xml"`,
		"root.namespaceURI !== SVG_NS",
		"document.importNode(root, true)",
	} {
		if !strings.Contains(node[1], want) {
			t.Errorf("iconNode ships no %s: the imported icon is not an SVG node and paints black (CDT-763-F2 QA F1)", want)
		}
	}
	if strings.Contains(node[1], "innerHTML") {
		t.Error("iconNode assigns innerHTML: the sheet ships no innerHTML assignment")
	}
	// A source that fails the namespace guard returns null, so every caller
	// that appends an icon answers it.
	for _, want := range []string{
		`(?s)function boardGroup\(word, iconKey, count\) \{.*const icon = iconNode\(STATE_ICON\[iconKey\]\);\s*if \(icon\) grp\.appendChild\(icon\)`,
		`(?s)function runGlyphCell\(r\) \{.*const icon = stateIconNode\(r\);\s*if \(icon\) cell\.appendChild\(icon\)`,
	} {
		if !regexp.MustCompile(want).MatchString(js) {
			t.Errorf("an icon call site takes no null answer: %s", want)
		}
	}
}

// CDT-763-C8 ruling H2, as re-skinned by CDT-763-F2 (chief-linear
// console.html): the Console's bar is the artboard's ONE status item — the
// chiefd uptime read from the served started_unix_ms beside its ok dot. The
// node word lives on the rail's foot (T5.7); the halted count lives on the
// needs screen; build identity stays on the footer line loadVersion writes.
func TestTheNodeLineIsTheArtboardsUptime(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	// CDT-868 AC5 retires the Console bar; the uptime reading lives on the rail
	// foot's one node line (the page's single #conn, CDT-763-F2 T5.7).
	if !strings.Contains(page, `id="conn" class="conn node-status"`) {
		t.Error(`the page's node line carries no node-status marker`)
	}
	if strings.Contains(page, `id="console-status"`) {
		t.Error("index.html mounts #console-status: the Console bar is removed (CDT-868 AC5)")
	}
	bar := regexp.MustCompile(`(?s)function nodeLineText\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if bar == nil {
		t.Fatal("app.js ships no nodeLineText reader")
	}
	for _, want := range []string{
		`"chiefd up " + ageWords(Math.max(0, Math.round((Date.now() - chiefdStartedMs) / 1000)))`,
		`factLine([chiefdHostname, up])`,
	} {
		if !strings.Contains(bar[1], want) {
			t.Errorf("the node line prints no %s: the artboard's uptime is the node line", want)
		}
	}
	// An unserved uptime leaves the word out: the page hides an absent fact
	// rather than inventing one (the hide-when-empty law, T5.2).
	for _, retired := range []string{"chiefd uptime unknown", `${$("conn-text").textContent}`,
		"${waiting} halted", `$("build-version")`, "chiefd identity unread"} {
		if strings.Contains(bar[1], retired) {
			t.Errorf("the node line still prints %s: the line carries the uptime alone", retired)
		}
	}

	// The uptime's one honest source is the served field (ruling H2), read with
	// the build identity and never invented: an unserved field is the fallback.
	version := regexp.MustCompile(`(?s)async function loadVersion\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if version == nil || !strings.Contains(version[1], "chiefdStartedMs = ") ||
		!strings.Contains(version[1], "v.started_unix_ms") {
		t.Error("loadVersion reads no started_unix_ms: the bar's uptime has no served source")
	}
	// CDT-763-F2 ruling T5.7: the node line's hostname is the served field,
	// read with the build identity — never a name the page guesses.
	if version == nil || !strings.Contains(version[1], "chiefdHostname = ") ||
		!strings.Contains(version[1], "v.hostname") {
		t.Error("loadVersion reads no hostname: the rail foot's node line has no served source")
	}
	if !strings.Contains(js, `$("build-version").textContent = `) {
		t.Error("loadVersion no longer writes the build identity: ruling H3 keeps it there")
	}
}

// CDT-763-C8 ruling H7: the session tail is the page's decoded prose. Every
// tail line flows through the one transcript decoder, so no raw host record is
// ever printed — the record tokens of the fixture's hosts appear nowhere in the
// page's code as printed text.
func TestTheConsoleTailPrintsNoRawJournalLines(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	// CDT-868 AC5/AC8: the Console's tail is gone; the Runs page's det pane
	// answers the pick with its "Last output" excerpt, and the same decoder law
	// holds — prose only, newest assistant text line.
	if !strings.Contains(page, `id="board-drawer-log-label">Last output</div>`) {
		t.Error(`the det pane's excerpt carries no "Last output" label (CDT-868 AC8)`)
	}
	if !strings.Contains(page, `id="board-drawer-log" class="board-log" data-conf="run-log"`) {
		t.Error(`the det pane's excerpt carries no run-log marker`)
	}
	if strings.Contains(page, `id="console-tail"`) {
		t.Error("index.html mounts #console-tail: the Console page is removed (CDT-868 AC5)")
	}
	tail := regexp.MustCompile(`(?s)async function loadBoardDrawerLog\(runID\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if tail == nil {
		t.Fatal("app.js ships no loadBoardDrawerLog reader")
	}
	if !strings.Contains(tail[1], "for (const part of decodeTranscript(line, tail.host))") {
		t.Error("the session excerpt prints a line it did not decode: ruling D6/H7 keeps prose only")
	}
	if !strings.Contains(tail[1], `assistant[assistant.length - 1]`) {
		t.Error("the excerpt prints no newest assistant text line: the label promises the last output (AC8)")
	}
	for _, banned := range []string{"node.textContent = line", "node.appendChild(el(\"div\", \"\", line))"} {
		if strings.Contains(tail[1], banned) {
			t.Errorf("the session excerpt writes raw bytes through %s", banned)
		}
	}
	// The raw record tokens of the hosts the page decodes are never printed.
	// The decoder's own block-type keys (tool_use, toolCall, isError) are not
	// in this list: they name the record's shape, and the decoders read them.
	for _, raw := range []string{
		"tool_execution_end", "turn_end", "turn_start", "message_start",
		"content_block_delta",
	} {
		if strings.Contains(js, `"`+raw+`"`) {
			t.Errorf("app.js carries the raw record token %q: the tail prints prose, never the record", raw)
		}
	}
}

// CDT-788 AC2/AC6 replaces R4's storage clause: the grouping toggle retires and
// the row it owned carries the list's tabs, so the Console opens on Active —
// live work — with All as the newest-first history. The choice is the run list's
// one shared choice, so no per-viewer key is saved.
func TestTheRunsListOpensOnTheActiveTab(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	// The default is the Active tab, on the page and in the script.
	if !strings.Contains(js, `let boardFilter = "active";`) {
		t.Error("the run list does not open on Active: the operator lands on the history (CDT-788 AC6)")
	}
	if n := strings.Count(page, `data-conf="filter-pill"`); n != 3 {
		t.Errorf("index.html ships %d filter pills, want the page's one row of three (CDT-868 AC3)", n)
	}
	if !strings.Contains(page, `data-conf="filter-pill" aria-pressed="true"`) {
		t.Error("index.html ships no pressed tab: the page opens with no filter marked")
	}
	for _, banned := range []string{`id="console-toggles"`, `id="kanban-tabs"`,
		`id="timeline-windows"`, `id="board-filters"`} {
		if strings.Contains(page, banned) {
			t.Errorf("index.html mounts %s: the page ships one filter row (CDT-868 AC3)", banned)
		}
	}
	// Active is R5's closed set: the served needs_operator reading, plus the
	// running run and the queue. A halt you chose, a resolved halt, an archived
	// halt, and a failed run are history (Step-5 rulings Q2/Q3).
	active := jsActiveRowBody(t, js)
	for _, want := range []string{"r.archived", "r.needs_operator === true",
		`key === "running"`, `key === "claimed"`, `key === "waiting"`} {
		if !strings.Contains(active, want) {
			t.Errorf("the Active set names no %s: R5's membership left the page", want)
		}
	}
	for _, banned := range []string{`"failed"`, `"completed"`} {
		if strings.Contains(active, banned) {
			t.Errorf("the Active set names the terminal state %s: a finished run is history "+
				"(Step-5 ruling Q2)", banned)
		}
	}
	// All reads the history newest-event-first inside its group: CDT-790 AC1
	// supersedes CDT-788 AC6's flat newest-first order, so the reading is the
	// one shared sort's stamp rule, not a second sort of its own.
	stamp := regexp.MustCompile(`(?s)function runEventStamp\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if stamp == nil || !strings.Contains(stamp[1], "Date.parse(holder[field])") {
		t.Error("the shared sort reads no newest-event stamp: the All view has no order (AC1)")
	}
	// Each served timestamp is the pair [the object holding it, the field on
	// it], so the reader needs no dotted-field parser.
	if !strings.Contains(js, `const RUN_EVENT_FIELDS = [["", "last_heartbeat_ts"], ["halt", "ts"]];`) {
		t.Error("the shared sort names no newest-event fields (CDT-790 AC1)")
	}

	// The row draws the tabs, pressed on the shared choice, and the click path
	// re-draws every list from the rows the page already holds.
	// CDT-868 AC3: the head's filter row is the page's ONE filter — every mode
	// reads the same choice, and the row is pressed from that choice.
	row := regexp.MustCompile(`(?s)function renderRunsFilters\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if row == nil {
		t.Fatal("app.js ships no renderRunsFilters renderer")
	}
	for _, want := range []string{
		"for (const [name, word] of BOARD_FILTERS)",
		"const btn = $(`runs-filter-${name}`);",
		`btn.setAttribute("aria-pressed", String(boardFilter === name))`,
		`$("runs-count").textContent = String(runsRows(rows).length)`,
		"renderRunsFilterMenu(rows);",
		"renderRunsChips();"} {
		if !strings.Contains(row[1], want) {
			t.Errorf("the page's filter row draws no %s", want)
		}
	}
	// CDT-890 AC4: the Filter menu's options and the active filters' chips are
	// their own renderers, each pressed from the one chosen value.
	menu := regexp.MustCompile(`(?s)function renderRunsFilterMenu\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if menu == nil {
		t.Fatal("app.js ships no renderRunsFilterMenu renderer (CDT-890 AC4)")
	}
	for _, want := range []string{
		"for (const [name, word, , show] of RUNS_VALUE_FILTERS)",
		"group.setAttribute(\"aria-label\", `${word} filter`);",
		`opt.setAttribute("aria-pressed", String(runsValues[name] === value))`} {
		if !strings.Contains(menu[1], want) {
			t.Errorf("the Filter menu draws no %s (CDT-890 AC4)", want)
		}
	}
	chipRow := regexp.MustCompile(`(?s)function renderRunsChips\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if chipRow == nil {
		t.Fatal("app.js ships no renderRunsChips renderer (CDT-890 AC4)")
	}
	for _, want := range []string{
		"chip.appendChild(el(\"span\", \"runs-chip-word\", `${word}: ${show(chosen)}`));",
		"off.dataset.filterClear = name;",
		"host.hidden = host.children.length === 0;"} {
		if !strings.Contains(chipRow[1], want) {
			t.Errorf("the filter chip row draws no %s (CDT-890 AC4)", want)
		}
	}
	for _, banned := range []string{"renderConsoleToggles", "console-toggles",
		"renderKanbanTabs", "renderKanbanFilters", "renderTimelineWindows"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js keeps %s: the page ships one filter row (CDT-868 AC3)", banned)
		}
	}
	handler := regexp.MustCompile(`(?s)for \(const \[name\] of BOARD_FILTERS\) \{.*?\$\(` + "`" + `runs-filter-\$\{name\}` + "`" + `\)\.addEventListener\("click", \(\) => \{(.*?)\n  \}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no shared filter-tab click handler")
	}
	for _, want := range []string{"boardFilter = name;", "applyListFilter();", "saveRunsScroll();"} {
		if !strings.Contains(handler[1], want) {
			t.Errorf("the filter tab click path does no %s (CDT-868 AC3)", want)
		}
	}
	for _, banned := range []string{"getJSON(", "fetch(", "showView(", "gotoView(", "setRunsMode("} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the filter tab click path calls %s: a tab re-draws the modes in place", banned)
		}
	}
}

// CDT-763-F3 (ruling T9, L7.3) supersedes CDT-753-C6 ruling 3e92aabf (class
// C1): the console's "Details" disclosure retires as the driver's stray link,
// and the v1 Halts/Queue/Checks panels and the lifecycle graph it opened leave
// the page with it — a fold no trigger opens carries no shipped content. The
// facts stay served on their own carriers: GET /v1/checks drives the stalled
// fold and the det pane's Last output fact, GET /v1/queue drives the
// after-reading, and the halts ride the needs-you pane and the timeline marks.
func TestTheConsoleShipsNoDetailsFold(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	for _, banned := range []string{
		`id="console-details-toggles"`, `id="console-details-body"`,
		`id="halts"`, `id="queue"`, `id="checks"`,
		`id="graph"`, `id="graph-run"`, `id="lifecycle"`, `id="graph-legend"`,
		`class="panels"`, `data-conf="console-toggles" aria-label="Journal detail panels"`,
	} {
		if strings.Contains(page, banned) {
			t.Errorf("index.html mounts %s: the console ships no Details fold (T9)", banned)
		}
	}
	// CDT-868 AC5: the Console page is gone, so its toggle row leaves the page
	// with it; the Runs head carries the page's ONE filter row.
	for _, banned := range []string{`id="console-toggles"`, `class="console-toggles"`,
		`id="view-console"`, `id="console-command"`} {
		if strings.Contains(page, banned) {
			t.Errorf("index.html mounts %s: the Console page and its controls are removed (CDT-868 AC5)", banned)
		}
	}
	if n := strings.Count(page, `data-conf="runs-filters"`); n != 1 {
		t.Errorf("the page mounts %d filter rows, want the Runs head's one (CDT-868 AC3)", n)
	}
	for _, banned := range []string{
		"CONSOLE_DETAILS_LABEL", "CONSOLE_DETAILS_KEY", "storedConsoleDetails",
		"rememberConsoleDetails", "consoleDetails", "renderConsoleDetailsToggles",
		`"console-details-toggles"`, `"console-details-body"`, `"graph-run"`,
		`"lifecycle"`, `"graph-legend"`, "drawGraph", "markGraph", "loadGraph",
		"renderList", "syncRunPickers", "haltLine", "slotLine", "checkLine",
		`"/v1/halts"`, `"/v1/graph"`,
	} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js keeps %s: the fold's renderer is dead code (T9)", banned)
		}
	}
	for _, banned := range []string{".panels", "#graph", "svg#lifecycle",
		"state-current", "phase-current", "edge-label", ".console-details-row"} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css styles %s: the retired fold leaves no rule (T9)", banned)
		}
	}
	// The reads the panels served stay: /v1/checks and /v1/queue ride the
	// board's cadence, and the queue's slots keep their reader.
	for _, want := range []string{`getJSON("/v1/checks")`, `getJSON("/v1/queue")`,
		"queueSlots = queueDoc.slots || [];", "checksById = new Map(checks.map"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js drops %s: the checks and queue reads feed the live carriers (T9)", want)
		}
	}
	// QA P3-B (round 2): the graph's seven "Halted: <reason>" vertex labels were
	// ungated because the word checker retired. With section#graph gone, no
	// view can paint them: the ban is mechanical.
	if strings.Contains(js, "Halted:") {
		t.Error(`app.js prints "Halted:" with a colon: the retired graph's label form (T9, QA P3-B)`)
	}
}

// R4's geometry clause: the flat list's row line box, the journal's pitch, the
// command row's label, and the toggle chip are the artboard's, so no waiver
// covers them.
func TestTheRunsListKeepsTheArtboardPitch(t *testing.T) {
	css := webAsset(t, "style.css")

	// CDT-868 AC4: the flat row is the Runs list's row. Its cells keep the
	// artboard's own leading inside the 38 px row, so no cell grows the line.
	// The leading is the row's own 13px/1.4, stated as a number: the geometry
	// lane measures each cell's own line box, and the keyword "normal" carries
	// no number to read (CDT-868 AC4, geometry.js board-id-cell-fixed-one-line).
	for _, sel := range []string{".board-title", ".board-id", ".board-state", ".board-age"} {
		if !strings.Contains(cssBlock(t, css, sel), "line-height: var(--lh-body)") {
			t.Errorf("%s leaves the cell's own leading: the flat row leaves the design system's 36 px pitch", sel)
		}
	}
	if !strings.Contains(cssBlock(t, css, ".board-row"), "height: var(--row-h)") {
		t.Error(".board-row keeps no fixed 36 px line: the list's pitch is unowned")
	}
	// The det pane's excerpt block keeps the pane's own rhythm: the label, the
	// log box, and the theme's face.
	journal := cssBlock(t, css, `.board-log`)
	for _, want := range []string{"margin: 0", "background: var(--sunk)", "white-space: pre-wrap"} {
		if !strings.Contains(journal, want) {
			t.Errorf("the det pane's excerpt lacks %q: the pane leaves the theme's face", want)
		}
	}
	// The head's filter chips state the artboard's box: the page's global margin
	// would push the row off the 44 px head.
	field := cssBlock(t, css, `.runs-chip`)
	for _, want := range []string{"height: var(--ctl-sm)",
		"font: var(--w-400) var(--t-small)/var(--lh-small) var(--sans)"} {
		if !strings.Contains(field, want) {
			t.Errorf("the filter chip lacks %q: the chip moves off the head's line", want)
		}
	}
	// The mode tabs are the artboard's .b.g chips: the page's own verb box
	// (26 px, 400 12px) with the pressed state the page's primary.
	toggle := cssBlock(t, css, `.runs-head-actions`)
	if !strings.Contains(toggle, "margin: 0") {
		t.Error("the head's verb row keeps a margin: the .b verb box did not land")
	}
	if !regexp.MustCompile(`(?m)^\.b \{[^}]*height: var\(--ctl\)`).MatchString(css) {
		t.Error("the Console toggle's .b base lacks the design system's 28 px verb (CDT-890 AC5)")
	}
	if !regexp.MustCompile(`(?m)^\.b \{[^}]*font: var\(--w-400\) var\(--t-small\)`).MatchString(css) {
		t.Error("the Console toggle's .b base lacks the 400 --t-small verb type (F7)")
	}
}

// AC2, as re-derived by CDT-763-F2 (T13/T14, kanban.html): every card shows
// the ticket, the host, and the meta line, and a card opens the run page —
// the artboard's kanban has no det pane, so the dock re-derives there.
func TestAKanbanCardNamesTheTicketHostAndAgeAndOpensTheBoardDrawer(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := kanbanRulesFor(t, js)

	card := regexp.MustCompile(`(?s)function kanbanCard\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no kanbanCard renderer")
	}
	for _, want := range []string{
		`el("article", "kanban-card")`, `runLink("kanban-card-pick", r.run_id)`,
		`el("span", "kanban-ticket", runKey(r))`, `hostWord(r.host, "title")`,
		`el("span", "kanban-meta-word", kanbanMeta(r))`,
		`el("p", "kanban-why", kanbanWhy(r))`,
		`card.setAttribute("aria-controls", "board-drawer")`,
		"runStateKey(r)",
	} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the kanban card draws no %s", want)
		}
	}
	for _, banned := range []string{"r.state", `r.host || "?"`, "innerHTML",
		"kanban-card-progress", "kanban-card-chip", "kanban-card-actions",
		"waitsOnOperator"} {
		if strings.Contains(card[1], banned) {
			t.Errorf("the kanban card renders %s: the artboard's card prints no"+
				" verbs and no stripe (T14)", banned)
		}
	}

	// The title line is the run's subject (CDT-763-F3 ruling T1): the journaled
	// H1's first line verbatim, and it reads empty where the subject IS the key
	// (CDT-763-C6 ruling F7's one-name law).
	subject := regexp.MustCompile(`(?s)function kanbanTitle\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if subject == nil {
		t.Fatal("app.js ships no kanbanTitle rule")
	}
	if !strings.Contains(subject[1], "runSubject(r)") {
		t.Errorf("the card's title line reads no runSubject(r): %s", subject[1])
	}
	if strings.Contains(subject[1], "attempt") {
		t.Error("the card's title line still falls back to attempt text")
	}
	if !strings.Contains(card[1], "if (title) {") ||
		!strings.Contains(card[1], "card.appendChild(titleNode);") {
		t.Error("the kanban card draws the title line unconditionally: a run titled as its ticket is named twice")
	}
	aria := regexp.MustCompile(`(?s)function kanbanSubject\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if aria == nil {
		t.Fatal("app.js ships no kanbanSubject rule")
	}
	if !strings.Contains(aria[1], "kanbanTitle(r) || runKey(r)") {
		t.Error("the card's one-line name no longer reads the subject over the key it stands for")
	}

	// The card is the run page's pick: the click path marks the page's one
	// shared pick and opens the run page, posting no verb (the dock re-derives
	// there — the artboard's kanban has no det pane, so the pick leaves the
	// board for the run page, SPEC-050 D4).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("kanban-columns"\)\.addEventListener\("click".*closest\("\.kanban-card"\).*pickRunsRun`))
	handler := regexp.MustCompile(
		`(?s)\$\("kanban-columns"\)\.addEventListener\("click", \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no kanban-columns click handler")
	}
	for _, banned := range []string{"showView(", "gotoView(", "postJSON("} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the kanban card click path calls %s: the card marks the shared pick and "+
				"opens the run page, posting no verb (CDT-868 AC8)", banned)
		}
	}

	// The shared pick is ONE seam (CDT-868 AC3; the CDT-870 overlay consumer
	// rides this call): every surface's click path runs through pickRunsRun,
	// which marks the page's one run and then opens the answer the surface owns
	// — the drawer for a list row, the run page for a card or a lane. No
	// renderer marks the pick itself: the mark is the seam's and the render
	// pass's, never a per-row copy.
	pick := regexp.MustCompile(`(?s)async function pickRunsRun\(runID, answer\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if pick == nil {
		t.Fatal("app.js ships no pickRunsRun pick seam")
	}
	for _, want := range []string{"markRunsPick(runID)",
		"answer === RUNS_PICK_PAGE", "openDetail(runID)", "openBoardDrawer(runID)"} {
		if !strings.Contains(pick[1], want) {
			t.Errorf("the pick seam ships no %s: a pick is half-taken (CDT-868 AC3)", want)
		}
	}
	if n := strings.Count(js, "function pickRunsRun"); n != 1 {
		t.Errorf("app.js ships %d pick seams, want the one shared pick", n)
	}
	// The mark the seam hands off is one pair, in one setter, and the drawer's
	// own opener runs it — a page that opens the drawer directly answers the run
	// it names, and no second copy of the pair rides the seam.
	mark := regexp.MustCompile(`(?s)function markRunsPick\(runID\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if mark == nil {
		t.Fatal("app.js ships no markRunsPick pick mark: the shared pick is marked ad hoc (CDT-868 AC3)")
	}
	for _, want := range []string{"boardPick = runID", "markRunsSelection()"} {
		if !strings.Contains(mark[1], want) {
			t.Errorf("markRunsPick ships no %s: the mark of the shared pick is incomplete (CDT-868 AC3)", want)
		}
	}
	if n := strings.Count(js, "boardPick = runID"); n != 1 {
		t.Errorf("app.js writes the picked run in %d places, want the one mark setter (CDT-868 AC3)", n)
	}
	drawer := regexp.MustCompile(`(?s)function openBoardDrawer\(runID\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if drawer == nil {
		t.Fatal("app.js ships no openBoardDrawer drawer opener")
	}
	if !strings.Contains(drawer[1], "markRunsPick(runID)") {
		t.Error("openBoardDrawer answers a run it never marks: the drawer pane reads the pick, so a direct open shows the previous run (CDT-868 AC3)")
	}
	for _, surface := range []string{"board-rows", "kanban-columns", "timeline-lanes"} {
		re := regexp.MustCompile(`(?s)\$\("` + surface + `"\)\.addEventListener\("click", \(ev\) => \{(.*?)\n\}\);`)
		h := re.FindStringSubmatch(js)
		if h == nil {
			t.Fatalf("app.js ships no %s click handler", surface)
		}
		if !strings.Contains(h[1], "pickRunsRun(") {
			t.Errorf("%s opens a pick on its own: the page has one pick seam (CDT-868 AC3)", surface)
		}
	}
	if n := strings.Count(js, `classList.add("sel")`); n != 0 {
		t.Errorf("app.js marks the pick in %d renderers, want 0: markRunsSelection marks every [data-run-pick] after each render (CDT-868 AC3)", n)
	}

	// The drawer is C4's, docked into the runs view the pick came from: no
	// second drawer, no second gate. The kanban's slot is gone (T14), so the
	// dock names no kanban branch.
	if n := strings.Count(page, `id="board-drawer"`); n != 1 {
		t.Errorf("the page mounts the board drawer %d times, want the one drawer", n)
	}
	if !strings.Contains(page, `id="board-drawer-slot" class="board-det-slot"`) {
		t.Error("index.html mounts no board drawer slot for the drawer to dock in")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function dockBoardDrawer\(\) \{.*board-drawer-slot`))
	dock := regexp.MustCompile(`(?s)function dockBoardDrawer\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if dock == nil {
		t.Fatal("app.js ships no dockBoardDrawer rule")
	}
	if strings.Contains(dock[1], "kanban-drawer-slot") {
		t.Error("dockBoardDrawer docks into the kanban slot: the artboard's kanban has no det pane (T14)")
	}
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
	for _, c := range readKanban(t, rules, summaryFixtureRows(t)) {
		cards += len(c.rows)
	}
	if cards != 7 {
		t.Errorf("the kanban draws %d cards, want the fixture's seven", cards)
	}
}

// kanbanDetailForms lifts the Kanban column of the shipped state-word table
// (STATE_FORMS), so a test can name the word the card's meta line prints for
// one state key.
func kanbanDetailForms(t *testing.T, js string) map[string]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const STATE_FORMS = \{(.*?)\n\};`).
		FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no STATE_FORMS table")
	}
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w+): \{[^}]*?kanban: "([^"]+)"`).
		FindAllStringSubmatch(block[1], -1) {
		out[m[1]] = m[2]
	}
	if len(out) < 6 {
		t.Fatalf("the Kanban column lifted %d words, want the table's set", len(out))
	}
	return out
}

// CDT-763-C6 rulings F1, F3, F4, F6, and F8: the card's fact line is the
// board's meta line — the state's detail words, the halt's retry count, and
// the age last. The spawn-slot wait wears the ratified waiting reading, the
// running card's track claims no number, and a fact the run does not carry is
// absent, never a placeholder.
func TestTheKanbanCardMetaLineWordsTheRunFacts(t *testing.T) {
	js := webAsset(t, "app.js")
	meta := regexp.MustCompile(`(?s)function kanbanMeta\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if meta == nil {
		t.Fatal("app.js ships no kanbanMeta rule")
	}
	for _, want := range []string{
		`runStateKey(r) === "waiting"`, "spawnSlotReading(r)",
		`stateForm(r, "kanban")`,
		"r.halt && r.halt.retry_budget > 0",
		"retry ${r.halt.retry_remaining} of ${r.halt.retry_budget}",
		"factLine(facts)",
	} {
		if !strings.Contains(meta[1], want) {
			t.Errorf("the card's meta line carries no %s", want)
		}
	}
	// The board's order: the state's words, the retry count, then the age
	// (Kanban.html:48,54).
	state := strings.Index(meta[1], `stateForm(r, "kanban")`)
	retry := strings.Index(meta[1], "retry_budget")
	age := strings.Index(meta[1], "fmtAgeShort(r.last_heartbeat_ts)")
	if age < 0 {
		t.Fatal("the card's meta line prints no age")
	}
	if !(state >= 0 && state < retry && retry < age) {
		t.Errorf("the meta line's facts are out of the board's order: state %d, retry %d, age %d",
			state, retry, age)
	}
	// F4, as amended by CDT-763-F2 (driver item R5, ruling T5.1): the waiting
	// reading is the spawn-slot meta sentence — the host suffix dies.
	if got := jsStringConst(t, js, `const SPAWN_SLOT_WAITING = "([^"]+)"`); got != "waiting for a slot · autopilot auto" {
		t.Errorf("the waiting reading is %q, want %q (CDT-763-F2 R5)", got, "waiting for a slot · autopilot auto")
	}
	// F3 (CDT-715-C4 r4): the running card's track is the indeterminate
	// stripe — the card sets no width, so the line claims no fraction.
	card := regexp.MustCompile(`(?s)function kanbanCard\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no kanbanCard renderer")
	}
	for _, banned := range []string{"style.width", "progress_fraction", "r.progress"} {
		if strings.Contains(card[1], banned) {
			t.Errorf("the kanban card sets %s: the board's row carries no progress fraction (F3)", banned)
		}
	}
	// The board's fact line, not the shipped age-only line.
	if strings.Contains(card[1], "kanban-age") {
		t.Error("the kanban card still draws the age-only line")
	}
	// F6, as superseded by CDT-763-F2 (T14): the artboard's card prints no
	// verb row — the run's own reading is the bot line, and the verbs ride the
	// needs and runs screens. The gate table is untouched.
	if strings.Contains(card[1], "waitsOnOperator(r)") {
		t.Error("the kanban card draws its verb row: the artboard's card prints no verbs (T14)")
	}

	// Over the fixture: every card's first meta fact is its STATE_FORMS
	// Kanban word, so no raw journal state reaches a card (the C2 rule).
	forms := kanbanDetailForms(t, js)
	for _, c := range readKanban(t, kanbanRulesFor(t, js), summaryFixtureRows(t)) {
		for _, r := range c.rows {
			word, ok := forms[r.key]
			if !ok {
				t.Fatalf("STATE_FORMS names no Kanban word for %s (state %q)", r.row.RunID, r.key)
			}
			if word == "" {
				t.Errorf("the Kanban word for %s is empty", r.row.RunID)
			}
			if strings.Contains(word, "_") {
				t.Errorf("the card's meta word %q prints the journal's raw state token", word)
			}
			// CDT-788 AC4 (R3) restores F6's exclusion: the halt the operator
			// chose is Done-side history, so its card wears no needs-you
			// reading and the needs surfaces leave it out.
			if r.key == "stopped" && r.needsYou {
				t.Errorf("%s is a run the operator stopped and counts as needing the operator (CDT-788 AC4)", r.row.RunID)
			}
		}
	}
}

// CDT-763-C6 ruling F7 (the C3 carry): a run whose subject repeats its ticket
// line is named once — the card draws no title line for it, and the pick keeps
// the full name for the reader that cannot see the card.
func TestTheKanbanCardNamesARunTitledAsItsTicketOnce(t *testing.T) {
	js := webAsset(t, "app.js")
	bound, err := strconv.Atoi(jsStringConst(t, js, `const ROW_TITLE_CHARS = (\d+)`))
	if err != nil {
		t.Fatalf("app.js ships no ROW_TITLE_CHARS bound: %v", err)
	}
	// A run the store titled as its ticket, and its ticket-less twin: both
	// read as one name on the card.
	titled := chief.RunDetail{
		RunStatus: chief.RunStatus{
			RunID: "setup-probe", State: "completed", Ticket: "Setup probe",
			Host: "native", LastHeartbeatTS: "2026-11-29T11:30:00Z"},
		Premise: "Setup probe"}
	solo := chief.RunDetail{
		RunStatus: chief.RunStatus{
			RunID: "solo-run", State: "completed",
			LastHeartbeatTS: "2026-11-29T11:30:00Z"},
		Premise: "solo-run"}
	rows := append(summaryFixtureRows(t), titled, solo)

	omitted := 0
	for _, r := range rows {
		subject := strings.Join(strings.Fields(strings.SplitN(r.Premise, "\n", 2)[0]), " ")
		if len(subject) > bound {
			subject = subject[:bound] + "…"
		}
		base := r.Ticket
		if base == "" {
			base = r.RunID
		}
		// kanbanTitle reads empty where the subject is the ticket line, and
		// kanbanCard draws the title line only where the rule keeps a word.
		duplicate := subject != "" && strings.EqualFold(subject, base)
		lines := []string{base}
		if duplicate {
			omitted++
		} else {
			lines = append(lines, subject)
		}
		if len(lines) > 1 && strings.EqualFold(lines[0], lines[1]) {
			t.Errorf("the card for %s prints %q on both its lines", r.RunID, lines[0])
		}
		if name := strings.Join(lines, " · "); !strings.Contains(strings.ToLower(name), strings.ToLower(base)) {
			t.Errorf("the card for %s no longer names its ticket: %q", r.RunID, name)
		}
	}
	if omitted == 0 {
		t.Error("no row exercises the duplicate-title rule")
	}
}

// AC2 (CDT-867, Copy-extract under SPEC-003): the page header's parts are the
// shell's, not six copies of markup. index.html mounts one part per head,
// app.js ships one canonical fragment per part and one table that says which
// head gets which, and the conformance lanes read those tables off the page
// instead of restating them.
func TestTheShellPartsShipOnceAndBuildIntoEveryHead(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	for _, frag := range []string{"PAGE_TITLE_HTML",
		"PAGE_MODES_HTML", "PAGE_VERB_HTML"} {
		if n := strings.Count(js, "const "+frag+" ="); n != 1 {
			t.Errorf("app.js ships %d %s fragment literals, want the shell's one", n, frag)
		}
	}
	// CDT-890 AC4: the top-level breadcrumb is gone, and its fragment with it —
	// a crumb renders only in a drill-down, where it is that view's own markup.
	if n := strings.Count(js, "PAGE_CRUMB_HTML"); n != 0 {
		t.Errorf("app.js carries %d PAGE_CRUMB_HTML uses, want 0 "+
			"(CDT-890 AC4: no breadcrumb on a top-level page)", n)
	}
	for _, banned := range []string{`class="page-title"`, `data-page-crumb`,
		`class="page-modes"`, `data-run-ticket-open`} {
		if n := strings.Count(page, banned); n != 0 {
			t.Errorf("index.html carries %d copies of %s: the shell's parts ship once, as fragments",
				n, banned)
		}
	}
	if n := strings.Count(page, "<i data-head="); n != 9 {
		t.Errorf("index.html mounts %d header parts, want the shell's nine "+
			"(CDT-890 AC4: 4 titles, 4 verbs, and the Runs toolbar's 1 mode group)", n)
	}

	// The one table: the head, its page, its title, and its verb.
	type row struct{ head, page, title, verb string }
	for _, w := range []row{
		{"inbox-head", "needs", "Needs you", "needs-run-ticket"},
		{"summary-head", "today", "Today", "summary-run-ticket"},
		{"runs-head", "runs", "Runs", "runs-run-ticket"},
		{"chat-head", "chat", "Chat", "chat-run-ticket"},
	} {
		r := shellHeadRow(t, js, w.head)
		if got := shellField(r, "page"); got != w.page {
			t.Errorf("the %s row names page %q, want %q", w.head, got, w.page)
		}
		if got := shellField(r, "title"); got != w.title {
			t.Errorf("the %s row titles itself %q, want %q (AC2)", w.head, got, w.title)
		}
		if got := shellField(r, "verb"); got != w.verb {
			t.Errorf("the %s row names verb %q, want %q (AC2)", w.head, got, w.verb)
		}
	}
	if n := strings.Count(js, `{ head: "`); n != 4 {
		t.Errorf("PAGE_HEADS carries %d rows, want the shell's four "+
			"(CDT-868 AC1: the three runs heads are one Runs page)", n)
	}

	// The painted page holds each part at the count the AC names, and no mount.
	built := shellPageHTML(t, page, js)
	for _, pair := range []struct {
		needle string
		n      int
	}{
		// CDT-890 AC4: no top-level crumb paints; the Runs toolbar carries the
		// one mode group, and every head carries its verb.
		{"data-run-ticket-open", 4}, {"data-page-crumb", 0},
		{"data-runs-modes", 1}, {`data-runs-mode="list"`, 1},
		{`<i data-head=`, 0},
	} {
		if n := strings.Count(built, pair.needle); n != pair.n {
			t.Errorf("the built page carries %d %s, want %d", n, pair.needle, pair.n)
		}
	}

	// The shape tables reach the lanes as the page's own.
	for _, tbl := range []string{"PAGE_HEADS", "RAIL_ROW", "RAIL_ROW_ID",
		"RUNS_MODE_PATHS", "RUNS_MODES"} {
		mustMatch(t, "app.js", js,
			regexp.MustCompile(`(?m)^window\.`+tbl+` = `+tbl+`;$`))
	}
	// Byte-identity (SPEC-002's canonical-text pattern): each canonical table
	// line ships once, in app.js, and appears in no lane file.
	for _, line := range []string{
		`summary: "nav-summary", triage: "nav-triage", chat: "nav-chat",`,
		`  runs: "nav-runs",`,
		`const RAIL_ROW = {`,
		`  runs: "runs",`,
		`  ["list", "runs-mode-list", "/runs?view=list"],`,
	} {
		if n := strings.Count(js, line); n != 1 {
			t.Errorf("the canonical line %s ships %d times in app.js, want once", line, n)
		}
	}
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	dl := webSourceFile(t, filepath.Join("conformance", "deep-links", "test.sh"))
	walk := webSourceFile(t, filepath.Join("conformance", "stream", "live", "walk.sh"))
	for name, lane := range map[string]string{"geometry.js": geo, "deep-links/test.sh": dl,
		"stream/live/walk.sh": walk} {
		for _, banned := range []string{
			`const RAIL_ROW = {`, `var NAV_ROW = {`, `var MODE_TAB = {`,
			`summary: "nav-summary", triage: "nav-triage", chat: "nav-chat",`,
			`runs: "runs", detail: "runs"`,
		} {
			if strings.Contains(lane, banned) {
				t.Errorf("%s ships a copy of the shell's shape (%s): the lane reads the page's own table",
					name, banned)
			}
		}
	}
	if !strings.Contains(geo, `(window.RAIL_ROW || {})[view] || view`) {
		t.Error("geometry.js does not read the page's own RAIL_ROW")
	}
	for _, lane := range []string{dl, walk} {
		if !strings.Contains(lane, "window.RAIL_ROW_ID") ||
			!strings.Contains(lane, "window.RUNS_MODE_PATHS") {
			t.Error("a lane drives the shell without the page's own tables")
		}
	}
}

// AC1 and AC4 (CDT-763-C6, rulings F2 and F5), re-keyed by SPEC-056
// ### CDT-867 AC2: the columns are a view MODE of the Runs page, so the head
// carries the page title "Runs" (never "Board"), the breadcrumb back to Needs
// you, the three view-mode tabs with Board marked, the Host and Workflow
// filter chips, and the "Run a ticket" verb. The R2 toggle row stays beside
// them (CDT-753-C6). Headlessly verifiable here: the shipped markup, the
// artboard's chip box in CSS, and the cycle the chips run. NOT verifiable
// without a browser: the pixels.
func TestTheKanbanHeadCarriesTheRunsTitleItsFiltersAndItsVerb(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	// CDT-868 AC1: board mode has no head of its own — the page's one head
	// carries the title, the count, and the verb, and the 40 px toolbar under it
	// carries the switch. CDT-890 AC4: Runs is a top-level page, so the head
	// ships no breadcrumb, and the count is the header's own --t-meta line.
	head := kanbanHeadHTML(t, page)
	for _, want := range []string{
		`data-page-head="runs"`,
		`<h1 class="page-title">Runs</h1>`,
		`id="runs-count" class="page-count" data-conf="runs-count"`,
		`<a class="tab" href="/runs?view=board" data-runs-mode="board">Board</a>`,
	} {
		if !strings.Contains(head, want) {
			t.Errorf("the board mode's head ships no %s", want)
		}
	}
	if strings.Contains(head, "page-crumb") {
		t.Error("the board mode's head ships a breadcrumb: a top-level page has none (CDT-890 AC4)")
	}
	if strings.Contains(head, "<h2>Board</h2>") || strings.Contains(page, "Runs by state") {
		t.Error(`the board mode's head titles itself "Board": the title is Runs in every mode (AC2)`)
	}

	// The verb wears the shell's text, marked as the seam's opener. It is
	// the shell's one fragment, mounted by this head's row (Copy-extract).
	if !strings.Contains(head,
		`id="runs-run-ticket" type="button" class="b p" data-run-ticket-open`) {
		t.Error("the Runs head builds no Run a ticket verb (CDT-867 AC2)")
	}
	if !strings.Contains(head, "Run a ticket") {
		t.Error(`the board's verb does not read "Run a ticket" (CDT-867 AC2)`)
	}

	// The page's one filter: the three state tabs, marked with the runs
	// screen's filter-pill role, each starting unpinned until the page's one
	// filter row words them (CDT-868 AC3).
	for _, want := range []string{`id="runs-filter-all"`, `id="runs-filter-active"`,
		`id="runs-filter-done"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the Runs head ships no %s tab", want)
		}
	}
	if got := strings.Count(page, `class="board-tab"`); got != 3 {
		t.Errorf("the Runs head marks %d state tabs, want the artboard's three", got)
	}

	// CDT-890 AC4 (SCOPE-Q-4): the value filters leave the head's cycling chips
	// and ride the toolbar's ONE Filter menu — a 28 px trigger, a panel app.js
	// fills with one 24 px option per served value, and the active filters as
	// 24 px removable chips. The toolbar is the 40 px row under the header.
	toolbar := strings.Index(page, `data-page-toolbar="runs"`)
	trigger := strings.Index(page, `id="runs-filter-toggle"`)
	panel := strings.Index(page, `id="runs-filter-panel"`)
	chips := strings.Index(page, `id="runs-chips"`)
	if toolbar < 0 || trigger < 0 || panel < 0 || chips < 0 {
		t.Fatalf("the Runs toolbar ships no part: toolbar=%d trigger=%d panel=%d chips=%d",
			toolbar, trigger, panel, chips)
	}
	if !(toolbar < trigger && trigger < panel && panel < chips) {
		t.Error("the Runs toolbar's order is not the Filter menu, then its chips: the row is not the design's")
	}
	for _, want := range []string{`class="b g runs-filter-trigger"`,
		`aria-controls="runs-filter-panel"`, `class="runs-chip`, `class="filter-panel`} {
		if !strings.Contains(page, want) {
			t.Errorf("the Runs toolbar ships no %s (CDT-890 AC4)", want)
		}
	}
	if strings.Contains(page, "<select") {
		t.Error("the Runs page mounts a select box: the header and toolbar ship none (CDT-890 AC4)")
	}
	if strings.Contains(page, `Host: any`) || strings.Contains(page, `Workflow: any`) {
		t.Error("the Runs head ships a cycling filter chip: the Filter menu names the value (AC4)")
	}

	// The title wears the page's own face at the artboard's 13 px (T14/T16 —
	// the canvas 32 px face died; the head is the 44 px bar's 13 px/600), on
	// the shell's own title rule (CDT-867 AC2).
	titleRules := cssBlock(t, css, ".page-title")
	for _, want := range []string{"font-size: var(--t-title)", "font-weight: var(--w-title)"} {
		if !strings.Contains(titleRules, want) {
			t.Errorf("the shell's .page-title rule omits %s", want)
		}
	}
	// The chip rides the board's own template — the R2 toggle row's box, in
	// the scope's tokens. The shared .chip class stays out of the rule.
	// CDT-763-F3 (QA P3, ruling T3 "one .b metrics block"): the 30 px the chip
	// and the state toggle invented retire — the height rides the .b block with
	// every other screen's verb, and these rules keep shape, colour, and width.
	// CDT-890 AC4/AC5: the board's own filter chip retires with the cycling
	// chips — the toolbar's chip is the design system's 24 px compact control
	// on the 4 px chip radius and the subtle hairline.
	chip := cssBlock(t, css, `.runs-chip`)
	for _, want := range []string{"border-radius: var(--r-chip)",
		"border: 1px solid var(--line)", "height: var(--ctl-sm)",
		"font: var(--w-400) var(--t-small)/var(--lh-small) var(--sans)"} {
		if !strings.Contains(chip, want) {
			t.Errorf("the toolbar's filter chip rule omits %s", want)
		}
	}
	// Ruling T3's one-metrics-block rule survives the redesign as the design
	// system's one control height: the .b block states --ctl (28 px) and no
	// per-surface rule names a verb height. The compact segments state --ctl-sm.
	if !regexp.MustCompile(`(?m)^\.b \{[^}]*height: var\(--ctl\)`).MatchString(css) {
		t.Error(`style.css's .b metrics block states no --ctl control height (T3, AC1)`)
	}
	for _, sel := range []string{".page-seg > *", ".filter-opt", ".runs-chip"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "height: var(--ctl-sm)") {
			t.Errorf("%s ships no --ctl-sm height: the compact control is unpinned (AC1)", sel)
		}
	}
	if strings.Contains(css, "kanban-filter") || strings.Contains(css, "kanban-toggle") {
		t.Error("style.css still styles the retired board toggle/filter row: the toolbar owns them (AC4)")
	}
}

// kanbanHeadHTML is the Runs page's head block — the one head board mode
// rides (CDT-868 AC1) — and the ban's scope.
func kanbanHeadHTML(t *testing.T, page string) string {
	t.Helper()
	return shellHeadHTML(t, page, webAsset(t, "app.js"), "runs-head")
}

// AC2 (CDT-763-C6 ruling F2): the filters narrow the board, and their values
// come from the runs the journal serves — never a fixed list. The pins bind
// the shipped table and wiring; the model below states the cycle the shipped
// functions run over the fixture's run set.
func TestTheRunsFilterMenuCarriesTheValuesTheRunSetCarries(t *testing.T) {
	js := webAsset(t, "app.js")

	// The shipped table: two chips, each naming its field, its word, the
	// field's reader, and the word it prints. Host reads through hostWord's
	// title form; Workflow prints the journal's own word.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const RUNS_VALUE_FILTERS = \[.*\["host", "Host", \(r\) => r\.host, \(v\) => hostWord\(v, "title"\)\].*`+
			`\["workflow", "Workflow", \(r\) => r\.workflow, \(v\) => v\],?\s*\];`))
	// The unfiltered word, and the filter's place: the rows every mode draws
	// are the one narrowed set, so a pick narrows all three modes (CDT-868 AC3).
	mustMatch(t, "app.js", js, regexp.MustCompile(`const RUNS_FILTER_ANY = "any";`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderKanban\(rows\) \{.*renderRunsFilters\(rows\);.*`+
			`kanbanColumn\(key, word, iconKey, boardBandRows\(rows, key\)\)`))
	// CDT-890 AC4: the cycling chips retire. A menu option names the value, and the
	// chip's clear glyph clears it; each press repaints every mode in place and
	// leaves no view (CDT-868 AC3).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("runs-filter-panel"\)\.addEventListener\("click", \(ev\) => \{.*closest\("\.filter-opt"\).*`+
			`setRunsFilter\(opt\.dataset\.filterName, opt\.dataset\.filterValue \|\| ""\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("runs-chips"\)\.addEventListener\("click", \(ev\) => \{.*closest\("\[data-filter-clear\]"\).*`+
			`setRunsFilter\(off\.dataset\.filterClear, ""\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function setRunsFilter\(name, value\) \{.*runsValues\[name\] = value;\s*saveRunsScroll\(\);\s*applyListFilter\(\);`))
	if strings.Contains(js, "runsValueCycle") {
		t.Error("app.js ships runsValueCycle: the Filter menu names the value the operator picks (CDT-890 AC4)")
	}
	// The pressed state is carried by aria-pressed, not by colour alone.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderRunsFilterMenu\(rows\) \{.*opt\.setAttribute\("aria-pressed", String\(runsValues\[name\] === value\)\);`))
	// The head's state tabs narrow the row set before the chips do, and a
	// tab's press repaints the modes in place (CDT-868 AC3).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)for \(const \[name\] of BOARD_FILTERS\) \{.*boardFilter = name;.*applyListFilter\(\);`))

	// The model, over the run set the fixture serves.
	rows := summaryFixtureRows(t)
	hosts := kanbanFilterValuesModel(rows, "host")
	if !sameStringSlice(hosts, []string{"grok"}) {
		t.Errorf("the host chip's values over the fixture are %v, want the set's one host [grok]", hosts)
	}
	// The fixture carries no workflow, so the workflow chip has nothing to
	// cycle: the chip stays on the board's unfiltered word.
	if got := kanbanFilterValuesModel(rows, "workflow"); len(got) != 0 {
		t.Errorf("the workflow chip's values over the fixture are %v, want none", got)
	}
	if got := kanbanFilterCycleModel(hosts, ""); got != "grok" {
		t.Errorf("the host chip from %q goes to %q, want the set's first value", "", got)
	}
	if got := kanbanFilterCycleModel(hosts, "grok"); got != "" {
		t.Errorf("the host chip from its last value goes to %q, want the unfiltered word", got)
	}
	if got := len(kanbanFilteredModel(rows, "grok", "")); got != len(rows) {
		t.Errorf("the unfiltered board keeps %d of %d runs, want every run (AC1)", got, len(rows))
	}
	if got := len(kanbanFilteredModel(rows, "grok", "grok")); got != len(rows) {
		t.Errorf("the board filtered to the set's only host keeps %d runs, want %d", got, len(rows))
	}
	if got := len(kanbanFilteredModel(rows, "grok", "claude")); got != 0 {
		t.Errorf("the board filtered to a host the set lacks keeps %d runs, want none", got)
	}
}

// kanbanFilterValuesModel mirrors kanbanFilterValues: one chip's distinct
// live values, in the board's row order, with the empty value dropped.
func kanbanFilterValuesModel(rows []chief.RunDetail, name string) []string {
	out := []string{}
	for _, r := range rows {
		value := r.Host
		if name == "workflow" {
			value = r.Workflow
		}
		if value == "" {
			continue
		}
		seen := false
		for _, v := range out {
			if v == value {
				seen = true
				break
			}
		}
		if !seen {
			out = append(out, value)
		}
	}
	return out
}

// kanbanFilterCycleModel mirrors kanbanFilterCycle: the next value in the
// set, wrapping back to the unfiltered word.
func kanbanFilterCycleModel(values []string, chosen string) string {
	at := -1
	for i, v := range values {
		if v == chosen {
			at = i
			break
		}
	}
	if at+1 < len(values) {
		return values[at+1]
	}
	return ""
}

// kanbanFilteredModel mirrors kanbanFiltered over one chip's pick.
func kanbanFilteredModel(rows []chief.RunDetail, hostPick, chosen string) []chief.RunDetail {
	if chosen == "" {
		return rows
	}
	out := []chief.RunDetail{}
	for _, r := range rows {
		if r.Host == chosen {
			out = append(out, r)
		}
	}
	return out
}

// AC3 (SPEC-056 ### CDT-868 AC8): a band the journal leaves empty keeps its
// column on the board and says so in plain words.
func TestEveryKanbanColumnStaysVisibleWithAnEmptyNote(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := kanbanRulesFor(t, js)
	cols := readKanban(t, rules, summaryFixtureRows(t))

	for _, want := range rules.keys {
		if _, ok := kanbanColumnOf(cols, want); !ok {
			t.Errorf("the board drops the %s column: every band keeps its column", want)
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
	// The park band is the one the fixture leaves empty, and it carries a note
	// of its own (the run that waits on a spawn slot rides it, CDT-868 AC4).
	park, ok := kanbanColumnOf(cols, "suspended")
	if !ok {
		t.Fatal("the board draws no Suspended column")
	}
	if len(park.rows) != 0 {
		t.Errorf("the %q column holds %d cards, want the fixture's none", park.header, len(park.rows))
	}
	if rules.notes["suspended"] == "" {
		t.Errorf("the %q column ships no note of its own", park.header)
	}

	// The renderer draws one column per band over the page's one row set, and
	// the note is a paragraph in the column, taken from the shipped table.
	// CDT-868 AC3 amends the row set, not the drawing: the shared filter narrows
	// the cards, and the renderer still hides no band.
	render := regexp.MustCompile(`(?s)function renderKanban\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if render == nil {
		t.Fatal("app.js ships no renderKanban renderer")
	}
	for _, want := range []string{"replaceChildren()",
		"for (const [key, word, iconKey] of BOARD_BANDS)",
		"kanbanColumn(key, word, iconKey, boardBandRows(rows, key))",
		"renderRunsFilters(rows);", "markRunsSelection();"} {
		if !strings.Contains(render[1], want) {
			t.Errorf("renderKanban does no %s", want)
		}
	}
	// K1 (ruling 3e92aabf): the head carries no count line, so the renderer
	// writes none. The count the board draws is the column head's.
	if strings.Contains(render[1], `$("kanban-count")`) {
		t.Error("renderKanban still writes the #kanban-count line ruling 3e92aabf K1 removes")
	}
	col := regexp.MustCompile(`(?s)function kanbanColumn\(key, word, iconKey, list\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if col == nil {
		t.Fatal("app.js ships no kanbanColumn renderer")
	}
	for _, want := range []string{"if (!list.length)", "boardBandEmpty(key)",
		`el("p", "kanban-empty"`} {
		if !strings.Contains(col[1], want) {
			t.Errorf("kanbanColumn draws no %s", want)
		}
	}
	if strings.Contains(col[1], ".hidden") {
		t.Error("kanbanColumn hides a column: an empty column stays visible")
	}
	if !strings.Contains(js, `const BOARD_BAND_EMPTY = {`) {
		t.Error("app.js ships no BOARD_BAND_EMPTY table of empty-band notes")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardBandEmpty\(key\) \{.*BOARD_BAND_EMPTY\[key\] \|\| BOARD_BAND_EMPTY_FALLBACK`))
}

// The kanban view is built, not a placeholder: the artboard's layout rides the
// shipped tokens, so both themes follow, and Kanban.dc.html's own palette
// stays in the mockup.
func TestTheKanbanViewIsBuiltNotPlaceholderInBothThemes(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	kanban := regexp.MustCompile(`(?s)<div id="runs-mode-board".*?\n      </div>`).
		FindStringSubmatch(page)
	if kanban == nil {
		t.Fatal("index.html ships no Runs board mode container")
	}
	if strings.Contains(kanban[0], "Not built yet") {
		t.Error("the Runs board mode is still the C1 placeholder panel")
	}
	// The nav's contract is C1's: the page section the nav's aria-controls names
	// ships closed, and so does every Runs mode panel — the page opens one
	// mode (CDT-868 AC1).
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<div id="runs-mode-board"[^>]*hidden[^>]*>`))
	// No placeholder remains anywhere: Chat (C7) was the last, and the
	// kanban view itself rides none.
	if strings.Contains(kanban[0], "placeholder-view") {
		t.Error("the kanban view still rides the placeholder class")
	}
	if n := len(regexp.MustCompile(`class="[^"]*\bplaceholder-view\b[^"]*"`).
		FindAllString(page, -1)); n != 0 {
		t.Errorf("the page ships %d placeholder views, want none", n)
	}

	for _, sel := range []string{".runs-view", ".runs-head", ".runs-mode",
		".kanban-why", ".kanban-layout", ".kanban-columns", ".kanban-column",
		".kanban-column-head", ".kanban-column-count", ".kanban-cards",
		".kanban-card", ".kanban-card-top", ".kanban-ticket", ".kanban-host",
		".kanban-title", ".kanban-meta", ".kanban-empty", ".drawer-slot"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the Runs board mode", sel)
		}
	}
	// The artboard's kanban has no det pane, so the view mounts no drawer slot
	// (T14) — the runs view keeps the board's own.
	if strings.Contains(page, `id="kanban-drawer-slot"`) {
		t.Error("the kanban view mounts a drawer slot: the artboard's kanban has no det pane (T14)")
	}
	// The board's own slot is the det pane's display-contents wrapper (T13).
	if !strings.Contains(page, `id="board-drawer-slot" class="board-det-slot"`) {
		t.Error("the board's slot is not the det pane's wrapper: the pane leaves the runs layout")
	}
	// The artboard's layout: the columns are equal flex tracks over the
	// board's own padding (kanban.html's .board/.col).
	if !strings.Contains(cssBlock(t, css, ".kanban-columns"), "repeat(4, minmax(0, 1fr))") {
		t.Error(".kanban-columns ships no equal 4-track grid: the artboard's board is absent")
	}
	// The artboard's face is the page's own 13 px (T16 — the canvas 16px face
	// died with the tokens).
	if !strings.Contains(cssBlock(t, css, ".kanban-card"), "font-size: var(--t-body)") {
		t.Error(".kanban-card lost the page's --t-body face")
	}
	if !strings.Contains(cssBlock(t, css, ".kanban-layout"), "display: flex") {
		t.Error(".kanban-layout ships no flex rule: the board is not the root's flexing row")
	}
	if !strings.Contains(cssBlock(t, css, ".drawer-slot"), "display: contents") {
		t.Error(".drawer-slot ships no display: contents rule: a docked drawer leaves the layout")
	}
	// The state icon carries the colour (T17): the column head leads with the
	// state icon, the card's bot line wears the run's own.
	for _, sel := range []string{".kanban-column-head svg", ".kanban-meta svg"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E \{`).MatchString(css) {
			t.Errorf("style.css ships no %s rule: the state icon is the colour carrier", sel)
		}
	}
	for _, sel := range []string{".kanban-column", ".kanban-card", ".kanban-empty"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "var(--chip") && !strings.Contains(block, "var(--t") {
			t.Errorf("%s names no token: the kanban is unreadable in the dark theme", sel)
		}
	}
	// 375 px: the columns follow the narrow page.
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".kanban-columns") {
		t.Error("the narrow page leaves the kanban in its wide columns: 375 px overflows")
	}

	// One token set serves every screen (CDT-763-F2 T15): the kanban scope
	// re-declares no palette.
	kanbanScope := cssBlock(t, css, `body[data-view="runs"][data-runs-mode="board"]`)
	if strings.Contains(kanbanScope, "--bg:") || strings.Contains(kanbanScope, "--accent:") {
		t.Error("the kanban scope re-declares the palette: the per-view scopes died (T15)")
	}
	for _, banned := range []string{"#B5532A", "#3D5A8C", "#EFEDE8"} {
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
// the journal rows a bar ends on, the rows that carry a mark, and the
// page's word for each mark (CDT-868 AC6), the board's live set, and the inbox's own halt
// readings the marks speak.
type timelineRules struct {
	endKinds  []string
	markKinds []string
	markWords map[string]string
	// recoveryWords is the ladder-step word table (SPEC-044 ### CDT-860 AC1),
	// keyed by "<ladder>:<step>"; recoveryPrefix/questionStep/questionWord are
	// the shipped constants the lane reads a ladder-step row with.
	recoveryWords  map[string]string
	recoveryPrefix string
	questionStep   string
	questionWord   string
	working        []string
	inbox          inboxRules
}

func timelineRulesFor(t *testing.T, js string) timelineRules {
	t.Helper()
	return timelineRules{
		endKinds:       jsStringArray(t, js, `(?s)const TIMELINE_END_KINDS = \[(.*?)\];`),
		markKinds:      jsStringArray(t, js, `(?s)const TIMELINE_MARK_KINDS = \[(.*?)\];`),
		markWords:      jsStringMap(t, js, `(?s)const TIMELINE_MARK_WORDS = \{(.*?)\};`),
		recoveryWords:  jsQuotedStringMap(t, js, `(?s)const TIMELINE_RECOVERY_WORDS = \{(.*?)\};`),
		recoveryPrefix: jsStringConst(t, js, `const TIMELINE_RECOVERY_PREFIX = "([^"]*)";`),
		questionStep:   jsStringConst(t, js, `const TIMELINE_QUESTION_STEP = "([^"]*)";`),
		questionWord:   jsStringConst(t, js, `const TIMELINE_QUESTION_WORD = "([^"]*)";`),
		working:        jsStringArray(t, js, `(?s)const WORKING_STATES = \[(.*?)\];`),
		inbox:          inboxRulesFor(t, js),
	}
}

// jsQuotedStringMap lifts a JS object literal whose keys are quoted strings —
// the ladder-step table's flat "<ladder>:<step>" keys.
func jsQuotedStringMap(t *testing.T, js, pattern string) map[string]string {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(js)
	if m == nil {
		t.Fatalf("app.js ships no object that matches %s", pattern)
	}
	out := map[string]string{}
	for _, kv := range regexp.MustCompile(`"([^"]+)":\s*"([^"]*)"`).FindAllStringSubmatch(m[1], -1) {
		out[kv[1]] = kv[2]
	}
	if len(out) == 0 {
		t.Fatalf("the object app.js ships for %s carries no entries", pattern)
	}
	return out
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
		chief.WithVersion(fixtureVersion, fixtureCommit))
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
			rd.markWords = append(rd.markWords, markWordFor(rules, ev))
		}
		out = append(out, rd)
	}
	return out
}

// markWordFor is the page's word for one mark row: the kind's own word, and for
// a recovery-ladder step row the ladder/step word the record names (SPEC-044
// ### CDT-860 AC1). A repair row outside the ladder prefix keeps the plain word.
func markWordFor(rules timelineRules, ev journal.Event) string {
	if ev.Kind == journal.KindRepair {
		var p struct {
			Target      string `json:"target"`
			Observation string `json:"observation"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil &&
			strings.HasPrefix(p.Target, rules.recoveryPrefix) {
			var obs map[string]any
			if json.Unmarshal([]byte(p.Observation), &obs) == nil {
				step, _ := obs["step"].(string)
				ladder, _ := obs["ladder"].(string)
				if step == rules.questionStep {
					return rules.questionWord
				}
				if w, ok := rules.recoveryWords[ladder+":"+step]; ok {
					return w
				}
			}
		}
	}
	return markWordOf(rules, ev.Kind)
}

// markWordOf is the page's word for one mark kind (CDT-868 AC6): the word is
// read off the shipped TIMELINE_MARK_WORDS table, the same one the lane paints,
// and a kind the table does not name is the lane's own "Mark".
func markWordOf(rules timelineRules, kind journal.Kind) string {
	if w, ok := rules.markWords[string(kind)]; ok {
		return w
	}
	return "Mark"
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
	if gate.markWords[0] != markWordOf(rules, journal.KindRunHalted) {
		t.Errorf("the halt mark reads %q, want the page's own halt word (CDT-868 AC6)",
			gate.markWords[0])
	}
	if gate.markWords[1] != markWordOf(rules, journal.KindRunResumed) {
		t.Errorf("the decision mark reads %q, want the page's own resume word",
			gate.markWords[1])
	}
	// A run the operator stopped carries its halt as a mark; a plain live run
	// carries none.
	stopped := byID["cdt-704-stopped-run"]
	if len(stopped.markTS) != 1 || !stopped.markTS[0].Equal(lastEventTS(t, stopped.evs)) {
		t.Errorf("the stopped run carries %d marks, want its halt row's one", len(stopped.markTS))
	}
	if stopped.markWords[0] != markWordOf(rules, journal.KindRunHalted) {
		t.Errorf("the stopped mark reads %q, want the page's own halt word (CDT-868 AC6)",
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
		`(?s)function timelineLane\(r, evs, win, now\) \{.*stateForm\(r, "triage"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineStartEnd\(r, evs, now\) \{.*WORKING_STATES\.includes\(runStateKey\(r\)`))
	// CDT-868 AC6 (superseding ruling G4): the mark vocabulary is data the model
	// reads off the journal — the halt, the park, and the resume rows — and the
	// lane paints each as a dashed segment wearing the page's own word.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const TIMELINE_MARK_KINDS = \["run_halted", "run_suspended", "run_resumed", "repair"\];`))
	if !strings.Contains(js, "timeline-seg timeline-mark") {
		t.Error("app.js paints no lane mark: a halt leaves the lane unreadable (CDT-868 AC6)")
	}
	// The marks and the bar ends are the journal's own instants: the timeline
	// reads the run's own events verb, the one the run detail reads.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"getJSON\\(`/v1/runs/\\$\\{encodeURIComponent\\(id\\)\\}/events\\`\\)"))
	// The lane's label facts are the artboard's own (T14, timeline.html): the
	// state icon, the t2 64 px id, and the clipping title — never a bare id
	// and never a placeholder.
	lane := regexp.MustCompile(`(?s)function timelineLane\(r, evs, win, now\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if lane == nil {
		t.Fatal("app.js ships no timelineLane renderer")
	}
	for _, want := range []string{"stateIconNode(r)",
		`el("span", "timeline-ticket", runKey(r))`,
		`el("span", "timeline-subject", runSubjectLine(r))`} {
		if !strings.Contains(lane[1], want) {
			t.Errorf("the lane draws no %s", want)
		}
	}
	for _, banned := range []string{"timeline-host", "stripIdPrefix", "r.workflow"} {
		if strings.Contains(lane[1], banned) {
			t.Errorf("the lane's label carries %s: the artboard's label is the icon, the id, and the title (T14)", banned)
		}
	}
}

// SPEC-044 ### CDT-860 AC1: the ladder's step rows are the record's own
// `repair` rows, and the lane words each by its ladder and step — the nudge,
// the second nudge, the question — while a repair row outside the ladder
// family keeps the page's plain word.
func TestTheTimelineWordsTheRecoveryLadderSteps(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := timelineRulesFor(t, js)
	ctx := context.Background()
	eng, err := journal.OpenPath(ctx, filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	const runID = "cdt-860-ladder-run"
	m := runmachine.New(eng, runID)
	token, err := m.Claim(ctx, "ui-fixture", ticketOfRunID(runID), "", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "ui-fixture", token, "sonnet"); err != nil {
		t.Fatal(err)
	}

	// appendRepair writes one ladder-step row in the shape chief journals
	// (recovery.go journalRecoveryStep): the target names the ladder, the
	// observation names the step, its episode, and its outcome.
	appendRepair := func(target, observation string) {
		t.Helper()
		ev, err := journal.NewEvent(runID, journal.KindRepair, journal.RepairPayload{
			Target:      target,
			Observation: observation,
			Action:      "the ladder ran the step (SPEC-044 ### CDT-860 AC1)",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := eng.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	episode := "2026-12-20T12:00:00Z"
	for _, step := range []string{"nudge", "second_nudge", "question"} {
		appendRepair("recovery:idle_turn",
			`{"ladder":"idle_turn","step":"`+step+`","episode":"`+episode+
				`","outcome":"ok","detail":"the nudge text"}`)
	}
	// The CDT-859 idle_turn finding is a repair row outside the ladder family:
	// the lane words it plainly, inventing no ladder.
	appendRepair("idle_turn", `{"run":"`+runID+`"}`)

	c := chief.NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		chief.WithModelMap(fixtureModels{}),
		chief.WithVersion(fixtureVersion, fixtureCommit))
	readings := readTimeline(t, rules, c, time.Now())
	var rd *timelineReading
	for i := range readings {
		if readings[i].row.RunID == runID {
			rd = &readings[i]
		}
	}
	if rd == nil {
		t.Fatalf("the board serves no %s lane", runID)
	}
	want := []string{"Nudge", "Second nudge", "Asked the operator", "Repair"}
	if len(rd.markWords) != len(want) {
		t.Fatalf("the lane carries %d marks (%v), want the ladder's 3 steps and the plain repair",
			len(rd.markWords), rd.markWords)
	}
	for i, w := range want {
		if rd.markWords[i] != w {
			t.Errorf("mark %d reads %q, want the page's own %q word (SPEC-044 ### CDT-860 AC1)",
				i, rd.markWords[i], w)
		}
	}
	// A ladder step the page has no word for keeps the plain word: the lane
	// never guesses a reading off an unknown step.
	words := jsQuotedStringMap(t, js, `(?s)const TIMELINE_RECOVERY_WORDS = \{(.*?)\};`)
	if _, ok := words["idle_turn:nudge"]; !ok {
		t.Error("app.js ships no word for the idle_turn nudge step")
	}
	if !strings.Contains(js, `const TIMELINE_QUESTION_WORD = "Asked the operator";`) {
		t.Error(`app.js ships no "Asked the operator" question word`)
	}
	// The lane's mark word comes from the ladder-aware reader, never the bare
	// kind table.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`out\.push\(\{ at, word: timelineMarkWord\(ev\), kind: ev\.kind \}\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineMarkWord\(ev\) \{.*timelineRecoveryWord\(ev\.payload\)`))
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

	timeline := regexp.MustCompile(`(?s)<div id="runs-mode-timeline".*?\n      </div>`).
		FindStringSubmatch(page)
	if timeline == nil {
		t.Fatal("index.html ships no Runs timeline mode container")
	}
	if strings.Contains(timeline[0], "Not built yet") {
		t.Error("the Runs timeline mode is still the C1 placeholder panel")
	}
	// The nav's contract is C1's: the page section the nav's aria-controls names
	// ships closed, and so does every Runs mode panel — the page opens one
	// mode (CDT-868 AC1).
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<div id="runs-mode-timeline"[^>]*hidden[^>]*>`))
	if strings.Contains(timeline[0], "placeholder-view") {
		t.Error("the timeline view still rides the placeholder class")
	}
	// No placeholder remains anywhere: Chat (C7) was the last, and the
	// timeline view itself rides none.
	if n := strings.Count(page, `class="placeholder-view"`); n != 0 {
		t.Errorf("the page ships %d placeholder views, want none", n)
	}

	for _, sel := range []string{".runs-view", ".runs-head", ".timeline-count",
		".timeline-layout", ".timeline-frame", ".timeline-grid", ".timeline-axis",
		".timeline-lane", ".timeline-run", ".timeline-track", ".timeline-strip",
		".timeline-bar", ".timeline-quiet", ".timeline-subject"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the Runs timeline mode", sel)
		}
	}
	// CDT-868 AC6: a halt or a park is a dashed segment at its journal instant,
	// so the mark rule is the lane's own.
	mark := cssBlock(t, css, ".timeline-mark")
	if !strings.Contains(mark, "dashed") {
		t.Error("the lane's mark rule is no dashed rule: a halt reads as a phase (CDT-868 AC6)")
	}
	// CDT-868 AC6: a phase box sits on its own anchors. The open phase runs to
	// now, so it is anchored on its right edge; a phase too narrow for its word
	// keeps neither the word nor its padding, because a box's used width never
	// falls under its own padding and would paint past the plot's edge.
	seg := cssBlock(t, css, ".timeline-seg")
	for _, want := range []string{"position: absolute", "text-overflow: ellipsis"} {
		if !strings.Contains(seg, want) {
			t.Errorf("the .timeline-seg rule lost %s: a phase box is no longer an anchored, ellipsized box (CDT-868 AC6)", want)
		}
	}
	clip := cssBlock(t, css, ".timeline-seg.clip")
	if !strings.Contains(clip, "padding-left: 0") || !strings.Contains(clip, "padding-right: 0") {
		t.Error("a clipped phase keeps its padding: the box paints past its anchor and past the plot (CDT-868 AC6)")
	}
	for _, want := range []string{`if (seg.open) node.style.right = "0";`, `seg.classList.add("clip");`} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js ships no %s: a phase box leaves its anchors (CDT-868 AC6)", want)
		}
	}
	// CDT-868 AC6 read with CDT-763-C12 R3: a phase box is the phase's own span.
	// The floor a short phase would want is room bought from a neighbour, and the
	// geometry law is that no painted box crosses a sibling — so the placer
	// clamps the box to the plot, and a phase the plot has no room for paints no
	// box at all (its word rides the strip's tooltip with its neighbour's).
	segpct := regexp.MustCompile(`(?s)function timelineSegPct\(seg, span\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if segpct == nil {
		t.Fatal("app.js ships no timelineSegPct phase placer")
	}
	if strings.Contains(segpct[1], "Math.min(100 - TIMELINE_SEG_MIN, start)") {
		t.Error("timelineSegPct shoves a short phase left of its own start: the box crosses the phase before it (CDT-763-C12 R3)")
	}
	for _, want := range []string{"const start = at(seg.start);",
		"Math.min(100 - start, at(seg.end) - start)"} {
		if !strings.Contains(segpct[1], want) {
			t.Errorf("timelineSegPct ships no %s: a phase box is no longer the phase's own span (CDT-868 AC6)", want)
		}
	}
	if !strings.Contains(js, "if (at.width <= 0) continue;") {
		t.Error("timelineLane paints a phase the plot has no room for: the box crosses its neighbour (CDT-868 AC6)")
	}
	// The artboard's layout: the axis and the lanes share one label column,
	// and the bar and its marks are positioned on the track.
	for _, sel := range []string{".timeline-axis", ".timeline-lane"} {
		if !strings.Contains(cssBlock(t, css, sel), "grid-template-columns") {
			t.Errorf("%s ships no two-column grid: the artboard's label column is absent", sel)
		}
	}
	if !strings.Contains(cssBlock(t, css, ".timeline-track"), "position: relative") {
		t.Error(".timeline-track is not the positioning box the bar rides")
	}
	// The state icon carries the colour (T17): the label's icon is the lane's
	// state signal, and the bar's surface is the theme's own grey (T26).
	if !regexp.MustCompile(`(?m)^\.timeline-run svg \{`).MatchString(css) {
		t.Error("style.css ships no .timeline-run svg rule: the state icon is the colour carrier")
	}
	for _, sel := range []string{".timeline-axis", ".timeline-strip"} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "var(--t") && !strings.Contains(block, "var(--hover") &&
			!strings.Contains(block, "var(--line") {
			t.Errorf("%s names no shipped token: the timeline is unreadable in the dark theme", sel)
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

	// CDT-763-F2 (T14, timeline.html): the bar's type is the artboard's 12 px
	// t2 reading, pinned on the rule the checker reads (the data-conf
	// selector).
	barType := cssBlock(t, css, `body[data-view="runs"][data-runs-mode="timeline"] [data-conf="timeline-bar"]`)
	if !strings.Contains(barType, "font-size: var(--t-small)") || !strings.Contains(barType, "font-weight: var(--w-400)") {
		t.Error("the timeline bar lost the artboard's --t-small/400 type")
	}

	// One token set serves every screen (CDT-763-F2 T15): the timeline scope
	// re-declares no palette, and the per-state bar tokens read the theme's
	// own grey (T26 — the canvas tints died in the tokens commit).
	timelineScope := cssBlock(t, css, `body[data-view="runs"][data-runs-mode="timeline"]`)
	if strings.Contains(timelineScope, "--bg:") || strings.Contains(timelineScope, "--accent:") {
		t.Error("the timeline scope re-declares the palette: the per-view scopes died (T15)")
	}
	for _, banned := range []string{"#F1EFF6", "#7C5CF0", "#5B3FD6"} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css carries the Timeline mockup value %s: no shipped token names it", banned)
		}
	}
}

// TestTheTimelineReadsTheServedPhaseShape pins the AC6 phase reader to the
// shape live chiefd serves: the run ROW carries its current phase at the top
// level (chief.RunStatus.Phase, board.go currentPhase) while a journal record
// carries its own in the payload, and a live run_progress payload carries no
// phase at all. A reader that opens only the payload never sees a served row,
// and a live lane falls to the neutral bar.
func TestTheTimelineReadsTheServedPhaseShape(t *testing.T) {
	js := webSourceFile(t, "app.js")
	read := regexp.MustCompile(`(?s)function timelinePhaseWord\(record\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if read == nil {
		t.Fatal("app.js ships no timelinePhaseWord reader")
	}
	for _, want := range []string{
		"record.phase",
		"record.payload && record.payload.phase",
		"record.stage",
		"record.payload && record.payload.stage",
	} {
		if !strings.Contains(read[1], want) {
			t.Errorf("timelinePhaseWord reads no %s: a served row's top-level phase is invisible, and the lane falls to the neutral bar (CDT-868 AC6)", want)
		}
	}
	if strings.Contains(read[1], "if (!payload) return") {
		t.Error("timelinePhaseWord refuses a record with no payload: a served RunStatus row carries no payload (CDT-868 AC6)")
	}
	cut := regexp.MustCompile(`(?s)function timelinePhases\(r, evs, span, now\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if cut == nil {
		t.Fatal("app.js ships no timelinePhases cutter")
	}
	for _, want := range []string{
		"timelinePhaseWord(r)",
		"last.open = WORKING_STATES.includes(runStateKey(r))",
	} {
		if !strings.Contains(cut[1], want) {
			t.Errorf("timelinePhases ships no %s: the row's own phase never opens to now (CDT-868 AC6)", want)
		}
	}
	// The staged window must serve the same shape the live page gets, so the
	// conformance lane paints an open current-phase segment off a top-level
	// field with an empty-payload row.
	fx := webSourceFile(t, filepath.Join("conformance", "fixture.json"))
	view := webSourceFile(t, filepath.Join("conformance", "fixture-view.js"))
	for _, want := range []string{
		`"cdt-672-web-ui-v2": { "phase": "QA", "stage": 4 }`,
		`"cdt-671-progress-signal": { "phase": "Build", "stage": 2 }`,
	} {
		if !strings.Contains(fx, want) {
			t.Errorf("fixture.json records no served phase %s: the staged window serves no top-level phase (CDT-868 AC6)", want)
		}
	}
	for _, want := range []string{"SERVED_PHASE", "d.phase = served.phase"} {
		if !strings.Contains(view, want) {
			t.Errorf("fixture-view.js ships no %s: the staged row never carries the served phase (CDT-868 AC6)", want)
		}
	}
}

// CDT-763-C7 (rulings G5, G6, G7) as re-keyed by SPEC-056 ### CDT-867 AC2:
// the timeline is a view MODE of the Runs page, so its head is the page
// header — the 48 px row 1 with the page title "Runs", its count and the
// "Run a ticket" verb, and the 40 px row 2 toolbar with the mode tabs.
// CDT-890 AC4 drops the top-level breadcrumb and moves the live day · runs ·
// node line to the rail's footer; the Bars/Table group stays retired (G7).
func TestTheTimelineHeadCarriesTheRunsTitleItsDataLineAndItsToggle(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The head is built from the shell's table (CDT-867 Copy-extract): read
	// it as the page paints it. CDT-868 AC1: timeline mode has no head of its
	// own — it rides the page's one head.
	head := shellHeadHTML(t, page, js, "runs-head")
	// The title is the page's, not the mode's, on the 44 px bar; the data line
	// rides the head's right.
	if !strings.Contains(head, `<h1 class="page-title">Runs</h1>`) {
		t.Error(`the Runs head ships no "Runs" title (CDT-868 AC1)`)
	}
	for _, want := range []string{
		`<a class="tab" href="/runs?view=timeline" data-runs-mode="timeline">Timeline</a>`,
		`<a class="tab" href="/runs?view=list" data-runs-mode="list">List</a>`,
		`<a class="tab" href="/runs?view=board" data-runs-mode="board">Board</a>`,
	} {
		if !strings.Contains(head, want) {
			t.Errorf("the Runs head ships no %s", want)
		}
	}
	// CDT-890 AC4: the data line leaves the head with the status line — the
	// rail's footer carries it, and a head row prints nothing under the title.
	if !strings.Contains(page, `id="timeline-count" class="rail-status-line" data-conf="timeline-head"`) {
		t.Error("the rail's footer carries no timeline-head marker (CDT-890 AC4)")
	}
	if strings.Contains(head, `id="timeline-count"`) {
		t.Error("the Runs head prints the day · runs · node line: the status line is the " +
			"rail's footer row (CDT-890 AC4)")
	}
	// The head's one group is the mode switch (CDT-868 AC1). Ruling G7's
	// Bars/Table display group retires with it: the switch is the head's only
	// group, and a second display group would name a view the page does not
	// implement.
	for _, banned := range []string{`data-conf="timeline-toggle"`, ">Bars</span>", ">Table</span>"} {
		if strings.Contains(head, banned) {
			t.Errorf("the Runs head ships %s: the mode switch is the head's one group (CDT-868 AC1)", banned)
		}
	}
	// CDT-867 AC2: the page header carries the Run a ticket verb in every mode.
	if !strings.Contains(head, `id="runs-run-ticket" type="button" class="b p" data-run-ticket-open`) {
		t.Error(`the Runs head ships no "Run a ticket" verb (CDT-867 AC2)`)
	}

	// The data line's words: the day, the runs the view draws, and the page's
	// own connection reading. The day words compose from the date's own parts,
	// the same rule the axis cells follow (the C2 rule).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineDateWords\(ms\) \{.*DAY_WORDS\[d\.getDay\(\)\].*MONTH_WORDS\[d\.getMonth\(\)\]`))
	// CDT-811 AC4: the line composes through factLine, the page's one joiner, so
	// a head with no node reading carries no trailing separator.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTimeline\(rows\) \{.*\$\("timeline-count"\)\.textContent =\s*`+
			`factLine\(\[timelineDateWords\(now\),\s*`+
			"`\\$\\{list\\.length\\} runs`, \\$\\(\\\"conn-text\\\"\\)\\.textContent\\]\\)"))
	if strings.Contains(js, "runs over time") {
		t.Error(`app.js still words the head line "runs over time": the board words the day, the runs, and the node`)
	}

	// The switch is the design system's one segmented style (AC4): the 24 px
	// segment box on the control radius, one hairline between the segments.
	group := cssBlock(t, css, `.page-seg`)
	for _, want := range []string{"display: flex", "border: 1px solid var(--line)",
		"border-radius: var(--r-ctl)"} {
		if !strings.Contains(group, want) {
			t.Errorf("the Runs head's mode group omits %s: the switch is not the segmented style", want)
		}
	}
	pill := cssBlock(t, css, `.page-seg > *`)
	for _, want := range []string{"height: var(--ctl-sm)", "padding: 0 var(--s-2)", "border: 0"} {
		if !strings.Contains(pill, want) {
			t.Errorf("the Runs head's mode segment omits %s: the switch is not the 24 px segmented style", want)
		}
	}
	for _, dead := range []string{".page-modes .tab {", ".tab:hover", ".tab.on {"} {
		if strings.Contains(css, dead) {
			t.Errorf("style.css keeps the legacy %s rule: the view switch would ride two cascades (AC4)", dead)
		}
	}

	// The head's type is the artboard's, pinned on the rules the checker reads
	// (the head's own title rule, the C4 pattern).
	title := cssBlock(t, css, `.page-title`)
	if !strings.Contains(title, "font-size: var(--t-title)") || !strings.Contains(title, "font-weight: var(--w-title)") {
		t.Error("the Runs title lost the head's --t-title/--w-title type (CDT-890 AC4)")
	}
	if !strings.Contains(cssBlock(t, css, `body[data-view="runs"][data-runs-mode="timeline"] [data-conf="timeline-head"]`),
		"font-size: var(--t-small)") {
		t.Error("the timeline data line lost the rail's --t-small t3 type")
	}

	// Ruling G6 retired with CDT-867 AC2: the timeline is a mode of the Runs
	// page, and the page header carries the Run a ticket verb in every mode.
	// The verb is wired through the shell's one seam marker, not by id.
	if !strings.Contains(head,
		`id="runs-run-ticket" type="button" class="b p" data-run-ticket-open`) {
		t.Error(`the Runs head builds no Run a ticket verb (CDT-867 AC2)`)
	}
	if !strings.Contains(js, `querySelectorAll("[data-run-ticket-open]")`) {
		t.Error(`app.js wires no [data-run-ticket-open] verbs: the page headers' verbs are inert`)
	}
}

// CDT-763-F2 (T14, timeline.html): the picked pane retired with the canvas —
// the artboard's timeline is the head and the chart. The board's six stage
// words live in the today screen's stage bar (the G2 fixed shape, filled from
// the run's phase trail — SPEC-045 ### CDT-813 AC1), and the halt and decision
// mark vocabulary stands as data: the bar's word is the run's own reading, and
// the mark kinds stay the journal rows the model reads.
func TestTheTimelinePaneCarriesTheBoardsSixStagesAndTheHaltRecords(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The six words are the board's, in the board's order (today.html's
	// steplbl).
	stageWords := regexp.MustCompile(`(?s)const STAGE_WORDS = \[(.*?)\];`).FindStringSubmatch(js)
	if stageWords == nil {
		t.Fatal("app.js ships no STAGE_WORDS table")
	}
	for _, want := range []string{"Scope", "Plan", "Build", "Tech Lead review", "QA", "Ship"} {
		if !strings.Contains(stageWords[1], `"`+want+`"`) {
			t.Errorf("the stage bar ships no %q stage", want)
		}
	}

	// The six words reach the operator through the Timeline lane (CDT-872 AC2
	// retires the Today card's static bar): the lane spells each served phase in
	// the board's word, and a lane the journal gives no phase fails closed to
	// the state-only bar (G2 fail-closed).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineLane\(r, evs, win, now\) \{.*timelinePhases\(r, evs, span, now\).*`+
			`el\("span", "timeline-bar", stateForm\(r, "triage"\)\)`))
	// The ladder's length guard rides the word reader: a phase the six-stage
	// ladder has no rung for is the record's own word, never a rung index.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelinePhaseWord\(record\) \{.*STAGE_WORDS\.length`))
	for _, banned := range []string{"STAGE_OF", "dataset.current"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js lights a stage through %s: the highlight fails closed (ruling G2)", banned)
		}
	}
	for _, sel := range []string{".timeline-seg", ".timeline-seg.cur", ".timeline-bar"} {
		if !strings.Contains(css, sel+" ") && !strings.Contains(css, sel+"{") {
			t.Errorf("style.css ships no %s rule: the lane's phase boxes are not the board's fixed shape", sel)
		}
	}

	// The pane is gone: no pane markup, no pane renderer, and no pane fills.
	for _, banned := range []string{"timeline-pane", "timeline-steps",
		"timeline-records", "timeline-next"} {
		if strings.Contains(page, banned) {
			t.Errorf("index.html still mounts the %s pane: the artboard's timeline is the head and the chart (T14)", banned)
		}
		if strings.Contains(css, "body[data-view=\"timeline\"] ."+banned) {
			t.Errorf("style.css still styles the %s pane: the artboard's timeline has no pane (T14)", banned)
		}
	}
	for _, id := range []string{"timeline-pane-head", "timeline-steps",
		"timeline-records", "timeline-next-title", "timeline-next-note"} {
		if strings.Contains(js, `$("`+id+`")`) {
			t.Errorf("app.js still fills #%s: the artboard's timeline has no pane (T14)", id)
		}
	}

	// CDT-868 AC6 (superseding ruling G4): the mark vocabulary is data the model
	// reads off the journal — the halt, the park, and the resume rows — and the
	// lane paints each as a dashed segment wearing the page's own word.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const TIMELINE_MARK_KINDS = \["run_halted", "run_suspended", "run_resumed", "repair"\];`))
	for _, want := range []string{`run_halted: "Halted"`, `run_suspended: "Suspended"`,
		`run_resumed: "Resumed"`} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js ships no %s mark word (CDT-868 AC6)", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineLane\(r, evs, win, now\) \{.*for \(const mark of timelineMarks\(evs, span\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`el\("span", "timeline-seg timeline-mark", mark\.word\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`node\.dataset\.mark = mark\.kind;`))

	// Ruling G4: the lane-mark overlap exemption is gone from the geometry
	// lane, and its check keeps its teeth on synthetic input.
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	if strings.Contains(geo, "timeline-mark") {
		t.Error("geometry.js keeps the .timeline-mark exemption: ruling G4 deletes it")
	}
	_ = page
}

// CDT-763-F2 (T14, timeline.html): the lane is the artboard's 44 px row — the
// state icon, the id, and the title on the 260 px label column, the bar on
// the track — and the lane column starts where the artboard draws it: no left
// rule of its own, the row's border-bottom drawing the lane line.
func TestTheTimelineLaneStartsWhereTheArtboardDrawsIt(t *testing.T) {
	css := webAsset(t, "style.css")

	lane := cssBlock(t, css, ".timeline-lane")
	for _, want := range []string{"grid-template-columns: var(--l-260) minmax(0, 1fr)",
		"height: var(--row-h)", "border-left: 1px solid var(--line)"} {
		if !strings.Contains(lane, want) && want != "border-left: 1px solid var(--line)" {
			t.Errorf("the timeline lane lacks %q: the lane is not the design system's 36 px row", want)
		}
	}
	if strings.Contains(lane, "border-left:") {
		t.Error("the timeline lane keeps a left rule: the lane column starts right of the artboard's")
	}

	// The label's cells are the artboard's: the icon, the 64 px t2 id, and the
	// clipping title.
	for _, sel := range []string{".timeline-run svg", ".timeline-ticket", ".timeline-subject"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E \{`).MatchString(css) {
			t.Errorf("style.css ships no %s rule: the label is not the artboard's", sel)
		}
	}
	ticket := cssBlock(t, css, ".timeline-ticket")
	for _, want := range []string{"width: var(--l-64)", "color: var(--t2)"} {
		if !strings.Contains(ticket, want) {
			t.Errorf("the lane's id cell lacks %q: the artboard's label is the t2 64 px cell", want)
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
	if !strings.Contains(meta, "min-height: var(--l-15)") {
		t.Error(`style.css "body[data-view=\"triage\"] .inbox-meta" lacks "min-height: var(--l-15)": an empty fact line drops the row's box`)
	}

	// The meta row is the artboard's 12 px pair (Triage.html:65-67).
	age := cssBlock(t, css, `body[data-view="triage"] .decision-meta .muted`)
	if !strings.Contains(age, "font-size: var(--t-small)") {
		t.Error(`the decision meta row's age lacks "font-size: var(--t-small)": the row leaves the --t-small meta line`)
	}

	// The choice card's label and tag take their own normal line box
	// (Triage.html:70-72) — the card is the artboard's 117.69 px.
	for _, sel := range []string{
		`body[data-view="triage"] .choice-label`,
		`body[data-view="triage"] .choice-tag`,
		`body[data-view="triage"] .why-label`,
	} {
		block := cssBlock(t, css, sel)
		if !strings.Contains(block, "line-height: var(--lh-body)") {
			t.Errorf("%s lacks \"line-height: var(--lh-body)\": the leading rides no token and the line box drifts (AC2)", sel)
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

	// CDT-763-F2 (T14, today.html): the section head is the artboard's .sh —
	// 12 px t2, its own margins.
	head := cssBlock(t, css, `.sh`)
	for _, want := range []string{"font-size: var(--t-small)", "color: var(--t2)", "margin: var(--s-6) 0 var(--s-2)"} {
		if !strings.Contains(head, want) {
			t.Errorf(`the "Earlier today" head lacks %q: the artboard's .sh is the --t-small t2 label`, want)
		}
	}
	// CDT-872 AC2: the digest's sections stack in the artboard's box, one row per
	// line, the separator the row's own border-bottom and the last row bare
	// (today.html's `.line`).
	lines := cssBlock(t, css, `.today-lines`)
	if !strings.Contains(lines, "flex-direction: column") {
		t.Error(`the digest's box is not the artboard's stacked rows (today.html)`)
	}
	// The base rule, read at the line's start: the 390 px block's tap-floor rule
	// names a.line in a selector list, and that block is not the row's shape.
	row := regexp.MustCompile(`(?m)^a\.line \{([^}]*)\}`).FindStringSubmatch(css)
	if row == nil {
		t.Fatal("style.css ships no base a.line rule for the digest row")
	}
	for _, want := range []string{"display: flex", "gap: var(--s-2)", "height: var(--row-h)",
		"padding: 0 var(--s-3)", "border-bottom: 1px solid var(--line)"} {
		if !strings.Contains(row[1], want) {
			t.Errorf("the digest row lacks %s: the artboard's .line is a flex row on the box's rhythm", want)
		}
	}
	last := cssBlock(t, css, `a.line:last-child`)
	if !strings.Contains(last, "border-bottom: 0") {
		t.Error("the digest's last row keeps its separator: the artboard's box closes bare (today.html)")
	}
}

// CDT-763-F2 (T13/T14): the det pane rides chief-linear's runs.html stack —
// the 368 px pane, the id over the 15 px/600 title, the 96 px props grid, the
// why prose, the sunk log box, the composer, and the verb row.
func TestTheBoardDrawerRidesTheArtboardsColumn(t *testing.T) {
	css := webAsset(t, "style.css")
	page := webAsset(t, "index.html")

	drawer := cssBlock(t, css, "body[data-view=\"runs\"][data-runs-mode=\"list\"] .board-det")
	for _, want := range []string{"width: var(--l-368)", "border-left: 1px solid var(--line)"} {
		if !strings.Contains(drawer, want) {
			t.Errorf(`the det pane lacks %q: the pane is runs.html's 368 px column`, want)
		}
	}

	// The id and the title lead the pane: the id at 12 px t2, the title at
	// 15 px/600 with the artboard's 4/18 lead.
	slug := cssBlock(t, css, ".board-det-k")
	if !strings.Contains(slug, "font-size: var(--t-small)") {
		t.Error(`the pane's id keeps the page's mono size: the artboard's .k is the --t-small t2 line`)
	}
	title := cssBlock(t, css, "#board-drawer-title")
	for _, want := range []string{"font-size: var(--t-title)", "font-weight: var(--w-600)", "margin: var(--s-1) 0 var(--s-4)"} {
		if !strings.Contains(title, want) {
			t.Errorf(`the pane title lacks %q: the pane's h2 is the --t-title face at 600 (runs.html:25)`, want)
		}
	}

	// The props grid is the artboard's 96 px pair with 10 px of row gap; the
	// labels are the muted ink and the values flex their icon beside them.
	props := cssBlock(t, css, ".board-props")
	for _, want := range []string{"grid-template-columns: var(--l-96) 1fr", "row-gap: var(--s-2)"} {
		if !strings.Contains(props, want) {
			t.Errorf(`the props grid lacks %q: the artboard's grid is 96 px/1fr (runs.html:25)`, want)
		}
	}
	labels := cssBlock(t, css, ".board-props dt")
	if !strings.Contains(labels, "color: var(--t2)") {
		t.Error(`the props labels keep the page's ink: the artboard's labels are t2`)
	}
	values := cssBlock(t, css, ".board-props dd")
	if !strings.Contains(values, "display: flex") {
		t.Error(`the props values do not flex: the Status row carries the icon and the word`)
	}

	// The why prose and the log box wear the artboard's faces: the muted prose
	// and the sunk log on the line edge.
	why := cssBlock(t, css, ".board-det-why-body")
	if !strings.Contains(why, "color: var(--t2)") {
		t.Error(`the why prose keeps the page's ink: the artboard's prose is t2`)
	}
	log := cssBlock(t, css, ".board-log")
	for _, want := range []string{"background: var(--sunk)", "border: 1px solid var(--line)",
		"font-family: var(--mono)", "font-size: var(--t-small)"} {
		if !strings.Contains(log, want) {
			t.Errorf(`the log box lacks %q: the artboard's .log is the sunk mono box`, want)
		}
	}
	if !strings.Contains(page, `id="board-drawer-why"`) {
		t.Error(`index.html ships no why prose in the det pane (runs.html:26)`)
	}
}

// Ruling 1335dbf0 E7, as amended by CDT-763-F2 (T15): the drawer answers the
// run the board highlights, and the highlighted row wears the theme's own
// hover wash (chief-linear .row.sel).
func TestTheHighlightedBoardRowWearsTheArtboardsWash(t *testing.T) {
	css := webAsset(t, "style.css")

	row := cssBlock(t, css, ".board-row.sel")
	if !strings.Contains(row, "background: var(--hover)") {
		t.Error(`the highlighted board row wears no hover wash: the selected row is chief-linear .row.sel`)
	}
}

// AC3, as re-derived by CDT-763-F2 (T14, timeline.html): a bar is the pick —
// it opens the run page. The artboard's timeline has no det pane, so the dock
// re-derives there.
func TestAClickOnTheTimelineOpensTheBoardDrawer(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	// The lane is the pick: SPEC-050 AC4 — the anchor's own href names the run
	// page it opens, so the row is linkable.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineLane\(r, evs, win, now\) \{.*runLink\("timeline-lane", r\.run_id\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineLane\(r, evs, win, now\) \{.*lane\.setAttribute\("aria-controls", "board-drawer"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("timeline-lanes"\)\.addEventListener\("click".*closest\("a\.timeline-lane"\).*pickRunsRun`))
	handler := regexp.MustCompile(
		`(?s)\$\("timeline-lanes"\)\.addEventListener\("click", \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no timeline-lanes click handler")
	}
	for _, banned := range []string{"showView(", "gotoView(", "postJSON("} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the timeline lane click path calls %s: the lane marks the shared pick and "+
				"opens the run page, posting no verb (CDT-868 AC6)", banned)
		}
	}

	// The head's parts are built from the shell's table (CDT-867 Copy-extract):
	// read the page as the browser's DOM holds it.
	page = shellPageHTML(t, page, js)

	// The drawer is C4's, docked into the runs view the pick came from: no
	// second drawer, no second gate. The timeline's slot is gone (T14), so the
	// dock names no timeline branch.
	if n := strings.Count(page, `id="board-drawer"`); n != 1 {
		t.Errorf("the page mounts the board drawer %d times, want the one drawer", n)
	}
	if strings.Contains(page, `id="timeline-drawer-slot"`) {
		t.Error("index.html mounts a timeline drawer slot: the artboard's timeline has no det pane (T14)")
	}
	dock := regexp.MustCompile(`(?s)function dockBoardDrawer\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if dock == nil {
		t.Fatal("app.js ships no dockBoardDrawer rule")
	}
	if strings.Contains(dock[1], "timeline-drawer-slot") {
		t.Error("dockBoardDrawer docks into the timeline slot: the artboard's timeline has no det pane (T14)")
	}

	// CDT-867 AC2 retires ruling G6's ban: the timeline is a mode of the Runs
	// page and its page header carries the Run a ticket verb, wired through
	// the shell's one seam marker.
	if !strings.Contains(page, `id="runs-run-ticket"`) {
		t.Error("index.html ships no Run a ticket verb on the Runs page (CDT-867 AC2, CDT-868 AC1)")
	}
	if strings.Contains(js, `$("timeline-run-ticket")`) || strings.Contains(js, `$("runs-run-ticket")`) {
		t.Error("app.js wires the Runs verb by id: every header verb rides the one seam marker")
	}

	// The empty journal says so in words, on the board's own line.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTimeline\(rows\) \{.*BOARD_EMPTY`))
	for _, id := range []string{"timeline-count", "timeline-none",
		"timeline-lanes", "timeline-axis"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html mounts no %s in the timeline view", id)
		}
	}
}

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

	// The head's parts are built from the shell's table (CDT-867 Copy-extract):
	// read the page as the browser's DOM holds it.
	page = shellPageHTML(t, page, webAsset(t, "app.js"))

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

	// The page header (CDT-867 AC2): the breadcrumb back to Needs you, the
	// view's name over the one-line brief, and the Run a ticket verb.
	for _, want := range []string{
		`<h1 class="page-title">Chat</h1>`, `class="chat-sub"`,
		`data-conf="chat-sub"`,
		`id="chat-run-ticket" type="button" class="b p" data-run-ticket-open`,
		`<ol id="thread" class="chat-thread"`,
	} {
		if !strings.Contains(chat[0], want) {
			t.Errorf("the chat view ships no %s", want)
		}
	}
	// The composer: the artboard's four starts, the message input, and Send
	// (CDT-763-F3 ruling T8 retires the run picker — see
	// TestTheChatComposerSendsToTheImplicitRun); the aside's rows own the
	// run-list-item role (CDT-715-C6c r6/r11).
	// CDT-763-F1 (driver item ChatFirst): the composer is the artboard's one
	// line, so each field carries its name as aria-label — the box holds the
	// field and Send, and no visible label text.
	for _, want := range []string{
		`<form id="chat-composer"`,
		`id="chat-message"`, `aria-label="Message the Chief"`,
		`type="submit"`, `Run a ticket`,
		`Report a defect`, `New idea`, `Plan an epic`,
	} {
		if !strings.Contains(chat[0], want) {
			t.Errorf("the chat composer ships no %s", want)
		}
	}

	// The composer posts the page's one corrections verb, and its pills open
	// the Run a ticket seam with the kind they name (CDT-867 AC2) — the router
	// never paints the route form.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("chat-composer"\)\.addEventListener\("submit", async \(ev\) => \{(.*?)\n\}\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("chat-pills"\)\.addEventListener\("click".*openRunTicket\(\)`))

	// CDT-763-F3 ruling T8 retires the composer's run picker: no page surface
	// carries a #chat-run control any more (TestTheChatComposerSendsToTheImplicitRun
	// pins the implicit target that replaces it).
	if strings.Contains(js, `"chat-run"`) {
		t.Error(`app.js still wires a "chat-run" control: the composer picker is gone (T8)`)
	}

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

	for _, sel := range []string{".chat-view", ".chat-head", ".chat-av",
		".chat-thread", ".chat-composer", ".chat-pills", ".chat-pill",
		".chat-entry", ".chat-run-card", ".chat-card-open"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the chat view", sel)
		}
	}
	// The artboard's bubbles (chief-linear chat.html): the operator's words
	// right-aligned on the hover wash with the page's own ink, the Chief's
	// left-aligned avatar rows, the you box at the artboard's 10px radius,
	// every color a shipped token so both themes follow.
	if !strings.Contains(cssBlock(t, css, ".chat-thread li.you"), "var(--hover)") {
		t.Error(".chat-thread li.you takes no hover wash: the artboard's bubble fill is absent")
	}
	if !strings.Contains(cssBlock(t, css, ".chat-thread li.you"), "border-radius: var(--r-card)") {
		t.Error("the you bubble lacks the design system's 8 px card radius")
	}
	if !strings.Contains(cssBlock(t, css, ".chat-thread li.you"), "border: 1px solid var(--line)") {
		t.Error("the you bubble lacks the artboard's hairline")
	}
	if !strings.Contains(cssBlock(t, css, ".chat-av"), "var(--") {
		t.Error(".chat-av names no token: the Chief's avatar cannot follow the themes")
	}
	// 375 px: the bubbles follow the narrow page.
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".chat-thread") {
		t.Error("the narrow page leaves the thread bubbles wide: 375 px overflows")
	}

	// The ChatFirst artboard's palette is the view's own (CDT-715-C2): the
	// One token set serves every screen (CDT-763-F2 T15): the chat scope
	// re-declares no palette.
	chatScope := cssBlock(t, css, `body[data-view="chat"]`)
	if strings.Contains(chatScope, "--bg:") || strings.Contains(chatScope, "--accent:") {
		t.Error("the chat scope re-declares the palette: the per-view scopes died (T15)")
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
		"color: var(--bubble-you-ink, var(--t1))",
		"line-height: var(--lh-body)",
	} {
		if !strings.Contains(scope[1], want) {
			t.Errorf("the chat view's operator bubble lacks %q", want)
		}
	}
	tok := regexp.MustCompile(`(?s)body\[data-view="chat"\] \{\s*--bubble-you: (.*?);(.*?)\}`).
		FindStringSubmatch(css)
	if tok == nil || !strings.Contains(tok[2], "--bubble-you-ink: var(--t1)") {
		t.Error("the chat scope declares no --bubble-you-ink: the operator bubble's ink is the page's own (chief-linear chat.html)")
	}
	if tok == nil || !strings.Contains(tok[1], "var(--hover)") {
		t.Error("the operator bubble is not the hover wash (chief-linear chat.html)")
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
		`el("li", "chief")`,
		`setAttribute("aria-label", "Chief")`,
		`conf(card, 'data-conf="notice-card"')`,
		`el("div", "notice-head")`,
		`head.dataset.state = runStateKey(r)`,
		`head.appendChild(stateIconNode(r))`,
		`el("span", "notice-age", fmtAgeShort(r.last_heartbeat_ts))`,
		`el("p", "notice-why", noticeNarrative(r))`,
		`el("div", "notice-verbs")`,
		`const ordered = surfaceVerbs(r)`,
		`for (const a of ordered)`,
		`if (a.verb === "stop") stopDrawn = true`,
		`if (a.verb === "stop" || (!stopDrawn && a === ordered[ordered.length - 1]))`,
		`chip.dataset.verb = a.verb`,
		`el("button", "notice-verb b notice-open", "Show session output")`,
		`$("thread").appendChild(li)`,
	} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the notice card draws no %s", want)
		}
	}
	// CDT-763-F4 (ruling T18, driver item CHAT): the head names the key once —
	// the key cell in t2 over the subject, on one line, never a bold composite
	// (chief-linear today.html:13). inboxTitle stays the composite reader for
	// the carriers that print no id cell of their own.
	for _, want := range []string{
		`el("span", "notice-key", runKey(r))`,
		`el("span", "notice-subject", runSubjectLine(r))`,
	} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the notice head draws no %s (T18)", want)
		}
	}
	if strings.Contains(card[1], `el("strong", "notice-title", inboxTitle(r))`) {
		t.Error("the notice head keeps the bold key-and-title composite: the head is the " +
			"key cell over the subject (T18, driver item CHAT)")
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
	for _, want := range []string{"display: flex", "gap: var(--s-2)", "align-items: center"} {
		if !strings.Contains(head, want) {
			t.Errorf("the notice head lacks %s", want)
		}
	}
	// CDT-763-F4 (ruling T18): the head's key cell is the artboard's t2 cell on
	// the row's own 400, the subject rides it on one line, and the bold
	// composite rule retires with the composite.
	key := cssBlock(t, css, `body[data-view="chat"] .notice-key`)
	for _, want := range []string{"color: var(--t2)", "font-weight: var(--w-400)"} {
		if !strings.Contains(key, want) {
			t.Errorf("the notice key cell lacks %s: the head is the t2 key cell (T18)", want)
		}
	}
	sub := cssBlock(t, css, `body[data-view="chat"] .notice-subject`)
	if !strings.Contains(sub, "font-weight: var(--w-400)") {
		t.Error("the notice subject keeps a bold head: the head row is one line, not a composite (T18)")
	}
	if strings.Contains(css, ".notice-title") {
		t.Error("style.css styles the retired .notice-title composite (T18)")
	}
	why := cssBlock(t, css, `body[data-view="chat"] .notice-why`)
	for _, want := range []string{"font-size: var(--t-body)", "line-height: var(--lh-body)", "margin: 0 0 var(--s-2)"} {
		if !strings.Contains(why, want) {
			t.Errorf("the notice narrative lacks %s: the card's second part leaves the artboard's line", want)
		}
	}
	verb := cssBlock(t, css, `body[data-view="chat"] .notice-verb`)
	if !strings.Contains(verb, "margin: 0") {
		t.Error("the notice verb keeps a margin: the artboard's verb row is the acts row")
	}
	if !regexp.MustCompile(`(?m)^\.b \{[^}]*height: var\(--ctl\)`).MatchString(css) {
		t.Error("the notice verb's .b base lacks the design system's 28 px verb (CDT-890 AC5)")
	}
	if !regexp.MustCompile(`(?m)^\.b \{[^}]*border-radius: var\(--r-chip\)`).MatchString(css) {
		t.Error("the notice verb's .b base lacks the design system's 4 px chip radius")
	}
}

// AC2: a message sent to a run rides POST /v1/runs/{run}/corrections, and the
// thread quotes the Chief's own answer — the state the verb reached (queued:
// SPEC-044 ### CDT-828 AC2), or the verbatim typed refusal. The composer posts
// the page's own body (a message, no host): the Chief derives the host itself,
// so a run whose start record names none is refused — the CDT-695 surface,
// shown and not fixed here.
func TestAChatCorrectionShowsQueuedOrRefusedInTheThread(t *testing.T) {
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
	// The thread's queue line quotes the API's own state field.
	mustMatch(t, "app.js", handler[1], regexp.MustCompile(
		`Recorded for \$\{runID\} — \$\{res\.data\.state\}\.`))
	// The thread's refusal line is C4's verbatim pattern, read through
	// apiRefusal (CDT-763-F3 ruling T6's null-body-safe reader).
	mustMatch(t, "app.js", handler[1], regexp.MustCompile(`apiRefusal\(res\)`))
	if strings.Contains(handler[1], "res.data.error") {
		t.Error("the chat composer reads res.data.error: the refusal is apiRefusal's (T6)")
	}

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
		t.Fatalf("POST corrections = %d %s, want 202 queued", status, raw)
	}
	var reply struct {
		RunID string `json:"run_id"`
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.RunID != "cdt-704-live-run" || reply.State != "queued" {
		t.Fatalf("the queue answer carries run_id=%q state=%q, want the run and %q: "+
			"the thread quotes them (SPEC-044 ### CDT-828 AC2)",
			reply.RunID, reply.State, "queued")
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

// AC3, as amended by CDT-763-F3 ruling T8: a run named in the thread answers
// where the run lives — the run page. The chat view ships no drawer, so the
// card's two triggers both open it, and the file ships one openBoardDrawer
// that the card adds nothing to.
func TestAChatRunCardOpensTheRunPage(t *testing.T) {
	js := webAsset(t, "app.js")

	// The card is the thread's run answer: the key line over the run's state
	// in the page's own words (the C2 rule).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatRunCard\(runID\) \{.*runs\.find.*boardStateText\(r\)`))
	// CDT-763-F3 ruling T8: the chat ships no drawer, so both of the card's
	// triggers open the run page.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatRunCard\(runID\) \{.*aria-controls", "detail"`))
	if strings.Contains(regexp.MustCompile(`(?s)function chatRunCard\(runID\) \{.*?\n\}`).
		FindString(js), "openBoardDrawer") {
		t.Error("the chat card opens the board drawer: the chat view ships no drawer (T8)")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function chatRunCard\(runID\) \{.*openDetail\(r\.run_id\)`))
	// The card rides the Chief's reply, never a bare message: the composer's
	// handler attaches it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("chat-composer"\)\.addEventListener\("submit".*chatRunCard\(runID\)`))

	// The drawer is C4's: the file ships one openBoardDrawer, and the board is
	// the one view that gives it a slot (CDT-763-F3 ruling T8 retires the chat
	// slot — TestTheChatViewShipsNoDrawerPopover).
	if n := strings.Count(js, "function openBoardDrawer"); n != 1 {
		t.Errorf("app.js ships %d openBoardDrawer functions, want the one C4 drawer", n)
	}
	if strings.Contains(js, "chat-drawer-slot") {
		t.Error(`app.js still names "chat-drawer-slot": the chat popover is gone (T8)`)
	}
}

// --- CDT-698-C8 → CDT-869: the Run a ticket dialog -------------------
// The command palette's overlay role passes to the Run a ticket dialog
// (SPEC-056 ### CDT-869 AC1): ⌘K / Ctrl+K opens it over whatever page is up,
// Esc closes it before the run detail beneath it answers, and it is the page's
// one start-work overlay — the palette markup and JS are gone (AC9). Typing
// filters the tickets the served read answers (AC3); the form's picks post the
// route verb's own body (AC4); a routed run closes the dialog and answers with
// a toast (AC5); Cancel, Esc, and the scrim return to the page with focus and
// scroll (AC6); the route's answer renders in the dialog's status region
// (AC7). The lane ships no JS runtime, so these proofs pin the shipped bytes,
// and the Chief's typed refusals ride the loopback handler with the parser
// seams planted at a fixture root, so no run spawns.

// dialogParsers plants the seam files the ticket route execs at one fixture
// plugin root — the autopilot and advisor flag parsers and the model-slug
// grammar — each exiting its own code, so a test pins one verdict at a time.
// The chief package's plantDialogSeams is the pattern; the web lane plants its
// own because that helper is test-scoped to the chief package.
// fixtureTickets is the ticket-store read the dialog lists: canned rows, so
// the lane proves the page reads served data and holds no list of its own.
type fixtureTickets struct{}

func (fixtureTickets) Open(_ context.Context) ([]chief.TicketSummary, error) {
	return []chief.TicketSummary{
		{ID: "CDT-869", Title: "Run a ticket dialog", State: "In Progress"},
		{ID: "CDT-866", Title: "Backlog read for the dialog", State: "Ready In Sprint"},
	}, nil
}

// countRuns reads the board the fixture serves: a refused route spawns
// nothing and journals nothing.
func countRuns(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	res, err := http.Get(srv.URL + "/v1/runs")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var served struct {
		Runs []json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(raw, &served); err != nil {
		t.Fatalf("GET /v1/runs answers %s: %v", raw, err)
	}
	return len(served.Runs)
}

func dialogParsers(t *testing.T, parserCode, advisorCode, slugCode int) string {
	t.Helper()
	root := t.TempDir()
	for _, s := range []struct {
		rel  string
		code int
	}{
		{"skills/autopilot/parse-flags.sh", parserCode},
		{"skills/advisor/parse-flags.sh", advisorCode},
		{"skills/model-map/slug-grammar.sh", slugCode},
	} {
		path := filepath.Join(root, s.rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf("#!/usr/bin/env bash\nexit %d\n", s.code)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// AC1: the dialog is an overlay over every page — shipped closed, opened by
// the shortcut with no view guard, closed by Esc before the run detail
// beneath it answers, and the page gains no view for it. The Console command
// line and its palette leave the page entirely (AC9).
func TestTheRunTicketDialogIsAnOverlayNotAView(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The overlay ships closed over the page, and carries the mockup's dialog:
	// the modal role, the status region, the ticket combobox with its listbox,
	// the five chip groups, the premise line, and the Run/Cancel row.
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<div id="run-ticket-backdrop" class="rt-backdrop" hidden[^>]*>`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<section id="run-ticket" class="rt-dlg" role="dialog"[^>]*aria-modal="true"[\s\S]*?aria-label="Run a ticket"`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<p id="rt-status" class="rt-status" role="status" aria-live="polite"`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<form id="rt-form" class="rt-form">.*?<input id="rt-ticket".*?role="combobox".*?aria-controls="rt-suggest"[\s\S]*?<div id="rt-suggest" class="rt-suggest" role="listbox"`))
	for _, field := range []string{"workflow", "tier", "host", "model", "autopilot"} {
		mustMatch(t, "index.html", page, regexp.MustCompile(
			`<div class="rt-ch" role="radiogroup" aria-labelledby="rt-`+field+`-name"[\s\S]{0,120}?data-field="`+field+`"`))
	}
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<p id="rt-preview" class="rt-pv" aria-labelledby="rt-premise-name"`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<button id="rt-cancel"[\s\S]*?<button id="rt-run" type="submit"`))
	// The toast ships closed, with its Open run verb hidden until a run id
	// arrives (AC5).
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<div id="rt-toast" class="rt-toast" role="status" aria-live="polite" hidden[\s\S]*?<button id="rt-toast-open"[^>]*hidden[\s\S]*?Open run`))

	// The Console command line retires with the palette (AC9): no markup, no
	// rule, and no stylesheet hook of it stays on the page.
	for _, gone := range []string{`id="palette-backdrop"`, `id="palette-input"`,
		`id="palette-list"`, `id="route-view"`, `id="route-form"`} {
		if strings.Contains(page, gone) {
			t.Errorf("index.html still ships %s: the retired surface is a second start-work overlay (AC9)", gone)
		}
	}
	for _, gone := range []string{"openPalette", "closePalette", "renderPalette",
		"paletteTickets", "paletteActions", "routeFromPalette", "toggleRunTicketPalette"} {
		if strings.Contains(js, gone) {
			t.Errorf("app.js still names %s: the retired palette's rule is unreachable (AC9)", gone)
		}
	}
	for _, sel := range []string{".palette", ".palette-backdrop", ".palette-option",
		".palette-foot"} {
		if regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {,]`).MatchString(css) {
			t.Errorf("style.css ships a %s rule for a surface that left the page (AC9)", sel)
		}
	}

	// Not a view: no nav button, no VIEWS row, no showView touch. The dialog is
	// an overlay, and the seam's body attribute is the one open record.
	if strings.Contains(page, `id="nav-run-ticket"`) {
		t.Error("the nav ships a Run a ticket row: the dialog is an overlay, not a view")
	}
	for _, name := range jsStringArray(t, js, `(?s)const VIEWS = \[(.*?)\];`) {
		if strings.Contains(name, "run-ticket") || strings.Contains(name, "route") {
			t.Errorf("the VIEWS table carries %q: the dialog is an overlay, not a view (AC9)", name)
		}
	}
	if show := regexp.MustCompile(`(?s)function showView\(view\) \{(.*?)\n\}`).
		FindStringSubmatch(js); show == nil || strings.Contains(show[1], "rt-") {
		t.Error("showView touches the dialog: the overlay must not ride the view switch")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)openRunTicket\(\) \{.*?dataset\.runTicket = "open";.*?rtOpen\(\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)closeRunTicket\(\) \{.*?delete document\.body\.dataset\.runTicket;.*?rtClose\(\);`))

	// ⌘K / Ctrl+K opens the dialog from every page (AC1): the keydown carries
	// the Ctrl and Cmd fold and no view guard, and it names the seam's verb.
	open := regexp.MustCompile(`(?s)document\.addEventListener\("keydown", \(ev\) => \{(.*?)\}\);`).
		FindAllStringSubmatch(js, -1)
	var shortcut string
	for _, h := range open {
		if strings.Contains(h[1], "toggleRunTicket()") {
			shortcut = h[1]
		}
	}
	if shortcut == "" {
		t.Fatal("app.js ships no keydown handler that opens the Run a ticket seam")
	}
	if !strings.Contains(shortcut, "ev.ctrlKey || ev.metaKey") ||
		!strings.Contains(shortcut, `ev.key !== "k"`) {
		t.Error("the Run a ticket shortcut does not fold Ctrl and Cmd (the Mac keyboard)")
	}
	if strings.Contains(shortcut, "dataset.view") {
		t.Error("the shortcut carries a view guard: it must open from every page")
	}

	// Esc closes the dialog and stops, so a run detail beneath it stays as it
	// was (AC6).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(ev\.key !== "Escape"\) return;.*?if \(isRunTicketOpen\(\)\) \{\s*closeRunTicket\(\);\s*return;\s*\}.*?closeDetail\(\)`))

	// The stylesheet ships the overlay for both themes: the tokens own the
	// panel, the border, the ink, the active row, and the toast.
	for _, sel := range []string{".rt-backdrop", ".rt-backdrop[hidden]", ".rt-dlg",
		".rt-head", ".rt-title", ".rt-from", ".rt-status", ".rt-status[hidden]",
		".rt-form", ".rt-cell .in", ".rt-suggest", ".rt-suggest[hidden]", ".rt-opt",
		".rt-opt-id", ".rt-opt-title", ".rt-opt-state", ".rt-none", ".rt-ch",
		".rt-chip", ".rt-pv", ".rt-note", ".rt-acts", ".rt-toast", ".rt-toast[hidden]"} {
		if !regexp.MustCompile(`(?m)^\Q` + sel + `\E[ {,]`).MatchString(css) {
			t.Errorf("style.css ships no %s rule for the dialog", sel)
		}
	}
	if block := cssBlock(t, css, ".rt-dlg"); !strings.Contains(block, "background: var(--app)") ||
		!strings.Contains(block, "border: 1px solid var(--line-subtle)") {
		t.Error(".rt-dlg names no app surface and the subtle hairline: the overlay is unreadable in the dark theme")
	}
	if block := cssBlock(t, css, ".rt-opt-title"); !strings.Contains(block, "var(--t2)") {
		t.Error(".rt-opt-title names no ink token: the ticket rows cannot follow the themes")
	}
	if block := cssBlock(t, css, ".rt-active"); !strings.Contains(block, "var(--") {
		t.Error(".rt-active names no token: the selection cannot follow the themes")
	}
	// The dark theme themes the dialog through the tokens it paints with: the
	// scrim, the elevation, the surfaces. CDT-890 AC2 moved the wash literals
	// into the token blocks, so a per-surface `body.dark .rt-*` rule is now a
	// second source of truth — the law is that both theme blocks define the
	// washes and that the surfaces the dialog paints name tokens.
	for _, sel := range []string{".rt-status", ".rt-pv"} {
		if !regexp.MustCompile(`(?m)^body\.dark \Q` + sel + `\E[ {,]`).MatchString(css) {
			t.Errorf("style.css ships no dark rule for %s: the dialog is half-themed (AC10)", sel)
		}
	}
	for _, pair := range []struct{ block, decl string }{
		{":root", "--scrim: rgba(10,10,12,.28)"},
		{":root", "--elev: 0 24px 60px rgba(0,0,0,.22)"},
		{"body.dark", "--scrim: rgba(0,0,0,.55)"},
		{"body.dark", "--elev: 0 24px 60px rgba(0,0,0,.55)"},
	} {
		if !strings.Contains(cssBlock(t, css, pair.block), pair.decl) {
			t.Errorf("style.css %s declares no %s: the dialog wash lost its theme value",
				pair.block, pair.decl)
		}
	}
	// One token set serves every screen (CDT-763-F2 T15): the overlay
	// re-declares no palette — the dialog rides the theme's own surfaces.
	if scope := cssBlock(t, css, ".rt-backdrop"); strings.Contains(scope, "--bg:") ||
		strings.Contains(scope, "--panel:") {
		t.Error("the dialog backdrop re-declares the palette: the per-view scopes died (T15)")
	}
	if block := cssBlock(t, css, ".rt-backdrop"); !strings.Contains(block, "background: var(--scrim)") {
		t.Error("the dialog scrim lost its translucent background: the overlay is opaque")
	}
	// CDT-715-C6 QA P3: the action colours are out of this list — the shipped
	// --act-* tokens carry them, and no shipped token names these mockup values.
	for _, banned := range []string{"#2C2C34", "#2A2A31", "#202027", "#8B8B96"} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css carries the mockup value %s: no shipped token names it", banned)
		}
	}
}

// AC3: the suggestion list is served data. GET /v1/tickets answers the ticket
// id, the title, and the state; the page holds no ticket list of its own,
// reads it once, and degrades to the empty store on a failed read. The dialog
// adds no run verbs: the gate's verbs stay on the run page (AC9).
func TestTheDialogListsTheServedTickets(t *testing.T) {
	js := webAsset(t, "app.js")

	// One read per page load, through the page's own JSON verb, and the served
	// array is the list.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function rtReadTickets\(\) \{.*?if \(rtTicketsRead\) return;.*?getJSON\("/v1/tickets"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`rtTickets = Array\.isArray\(d\.tickets\) \? d\.tickets : \[\];`))
	// A read that fails is the empty store: the field stays typeable and the
	// form still submits the id the operator names.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function rtReadTickets\(\) \{.*?catch \(err\) \{\s*rtTickets = \[\];`))

	// The served read answers on the loopback handler, and it answers read-only.
	_, c := fixtureChief(t, chief.WithTicketReader(fixtureTickets{}))
	srv := httptest.NewServer(withUI(c.Handler()))
	t.Cleanup(srv.Close)
	res, err := http.Get(srv.URL + "/v1/tickets")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/tickets = %d, want 200 (AC3)", res.StatusCode)
	}
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var served struct {
		Tickets []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			State string `json:"state"`
		} `json:"tickets"`
	}
	if err := json.Unmarshal(raw, &served); err != nil {
		t.Fatalf("GET /v1/tickets answers %s: %v", raw, err)
	}
	if len(served.Tickets) == 0 {
		t.Errorf("GET /v1/tickets serves no tickets: the dialog's list is served data (AC3): %s", raw)
	}
	for _, tk := range served.Tickets {
		if tk.ID == "" || tk.State == "" {
			t.Errorf("a served ticket carries no id or state: %q (AC3)", tk)
		}
	}
	// The verb is a read: POST to it is no part of the page's contract.
	if strings.Contains(js, `postJSON("/v1/tickets"`) {
		t.Error(`app.js posts to "/v1/tickets": the ticket store is read-only (AC3)`)
	}

	// No run verb rides the dialog: the gate's verbs keep their one call site
	// on the run page, so the dialog adds no second gate.
	if rt := regexp.MustCompile(`(?s)\$\("rt-form"\)\.addEventListener\("submit", async \(ev\) => \{.*?\n\}\);`).
		FindString(js); rt == "" || strings.Contains(rt, "postChoiceAction") {
		t.Error("the dialog posts a gate action: the run verbs stay on the run page (AC9)")
	}
}

// AC3: the query rides the ticket key. The needle is the id first, then the
// title, case-folded; an empty query lists nothing; a bounded list answers,
// and a query nothing answers speaks one plain-language line and offers no row
// to accept. G1's slug law stands: no row is worded from a run id.
func TestTheDialogSearchRidesTheTicketKey(t *testing.T) {
	js := webAsset(t, "app.js")

	filter := regexp.MustCompile(`(?s)function rtMatches\(query\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if filter == nil {
		t.Fatal("app.js ships no rtMatches(query) filter")
	}
	needle := regexp.MustCompile("(?s)`\\$\\{id\\} \\$\\{title\\}`\\.toLowerCase\\(\\)\\.includes\\(q\\)").
		FindStringSubmatch(filter[1])
	if needle == nil {
		t.Fatalf("rtMatches filters no id-and-title needle: %s", strings.TrimSpace(filter[1]))
	}
	if !strings.Contains(filter[1], "query.trim().toLowerCase()") {
		t.Error("the query is not trimmed and case-folded: the search is case-sensitive")
	}
	if !strings.Contains(filter[1], `if (!q) return [];`) {
		t.Error("an empty query lists rows: the field is the operator's own until they name a ticket")
	}
	if !strings.Contains(filter[1], "out.length >= RT_SUGGEST_CAP") {
		t.Error("the answer is unbounded: a suggestion list is a picker, not a page")
	}
	// The row's words: the id, the title, and the store's own state word.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`out\.push\(\{ id, title, state: String\(t\.state \|\| ""\) \}\)`))

	// The no-match reading: one plain line, and the empty store names itself.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`box\.appendChild\(el\("p", "rt-none",\s*rtTickets\.length \? RT_NO_MATCH : RT_NO_STORE\)\)`))

	// The row's parts: the state icon, the key cell, the title, the state word.
	row := regexp.MustCompile(`(?s)function rtSuggestRow\(t, index\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if row == nil {
		t.Fatal("app.js ships no rtSuggestRow(t, index)")
	}
	for _, want := range []string{`el("span", "rt-opt-id mono", t.id)`,
		`el("span", "rt-opt-title", t.title)`, `el("span", "rt-opt-state", t.state)`} {
		if !strings.Contains(row[1], want) {
			t.Errorf("the suggestion row ships no %s", want)
		}
	}
	// G1's slug law: the row prints no run id, and the row's words are the
	// ticket's own three fields.
	for _, banned := range []string{"run_id", "runKey(", "boardTitle("} {
		if strings.Contains(row[1], banned) {
			t.Errorf("the suggestion row reads %s: the row is a ticket, not a run (G1)", banned)
		}
	}
}

// AC4/AC7: the dialog's Run verb posts the route verb's own body — kind, the
// id, and the five picks, the model only where the picker names one. A refusal
// renders the API's own words with its status in the status region and keeps
// the dialog; a routed run answers in the status region, closes the dialog,
// raises the toast, and refreshes the lists — no navigation, no detail open.
// Every refusal the Chief types lands before any run spawns.
func TestTheDialogRunPostsTheChosenFields(t *testing.T) {
	js := webAsset(t, "app.js")

	body := rtSubmit.FindString(js)
	if body == "" {
		t.Fatal(`app.js ships no $("rt-form") submit handler`)
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(`postJSON\("/v1/route", body\)`))
	// An empty ticket submits nothing (AC3).
	if !strings.Contains(body, `if (!id) {`) || !strings.Contains(body, "rtSay(\"empty\", RT_NO_TICKET)") {
		t.Error("an empty ticket field submits a route: the dialog composes a premise from nothing")
	}
	// The refusal is the API's own text, verbatim, with its status (AC7): the
	// dialog stays open, the form stays, and no toast appears.
	if !strings.Contains(body, "rtSay(\"refused\", `Refused (${res.status}): ${res.data && res.data.error") {
		t.Error("the refusal loses the API's own words and its status (AC7)")
	}
	refused := strings.Index(body, `rtSay("refused"`)
	if refused < 0 || strings.Index(body, "rtClose()") < refused {
		t.Error("the dialog closes on a refusal: the operator loses the form (AC7)")
	}
	if !strings.Contains(body[refused:strings.Index(body, "rtClose()")], "return;") {
		t.Error("the refusal branch falls through to the success path (AC7)")
	}
	// The success path: the status region, the close, the toast, one board
	// read — and no detail open (AC5). The status region and the toast read ONE
	// composed answer, so the page states the run, the model, and the command
	// once and the answer outlives the close it follows.
	for _, want := range []string{"const words = rtResultText(r);",
		`rtSay("routed", words);`, "rtClose();",
		"rtHideToast();", "rtShowToast(words, r.run_id);",
		"await refreshBoard();"} {
		if !strings.Contains(body, want) {
			t.Errorf("the success path ships no %s (AC5)", want)
		}
	}
	if strings.Contains(body, "openDetail(") {
		t.Error("the success path opens a run detail: the page behind stays as it was (AC5)")
	}
	// A POST that never answers is the page's own refusal, not a hung Run verb
	// (AC7): the catch renders the line, wakes Run, and keeps the form.
	catch := regexp.MustCompile(`(?s)try \{\s*res = await postJSON\("/v1/route", body\);\s*\} catch \(err\) \{(.*?)\n  \}`).
		FindStringSubmatch(body)
	if catch == nil {
		t.Fatal("the route POST has no rejection branch: a network failure leaves Run disabled and silent (AC7)")
	}
	for _, want := range []string{`rtSay("refused"`, `$("rt-run").disabled = false;`, "return;"} {
		if !strings.Contains(catch[1], want) {
			t.Errorf("the route's rejection branch ships no %s (AC7)", want)
		}
	}
	if strings.Contains(catch[1], "rtClose()") || strings.Contains(catch[1], "rtShowToast(") {
		t.Error("a refusal the page names itself closes the dialog or raises a toast (AC7)")
	}
	// The result names the run, the model with its source, and the command;
	// the child-ticket outcome answers without a run (AC7). The model reads
	// once — the run line and the model line never both name it.
	result := regexp.MustCompile(`(?s)function rtResultText\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if result == nil {
		t.Fatal("app.js composes no route result line")
	}
	for _, want := range []string{`Run ${r.run_id} started.`,
		`Model ${r.model} (${r.model_source})`,
		"RT_CHILDREN", "The Chief runs"} {
		if !strings.Contains(result[1], want) {
			t.Errorf("the route result names no %s (AC7)", want)
		}
	}
	if n := strings.Count(result[1], "r.model_source"); n != 1 {
		t.Errorf("the route result names the model source %d times: the answer states it once", n)
	}
	// The toast's Open run verb opens the run detail on its output tab (AC5).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("rt-toast-open"\)\.addEventListener\("click", async \(\) => \{.*?openDetail\(runID, "output"\)`))
	// The submit verb never rides the browser's own navigation.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("rt-form"\)\.addEventListener\("submit", async \(ev\) => \{.*?ev\.preventDefault\(\);`))

	// Live: the body the dialog composes reaches POST /v1/route, and every
	// refusal the Chief types on it lands before any run spawns — no process,
	// no store write. The success path's full cycle is the chief package's own
	// e2e journey proof.
	for _, tc := range []struct {
		name    string
		parsers int
		slug    int
		body    string
		wantIn  string
	}{
		{"the autopilot token rides the plugin's flag parser", 64, 0,
			`{"kind":"ticket","ticket_id":"cdt-9999","workflow":"orchestrate","autopilot":"nope","host":"grok"}`,
			"is not one of bare, auto, patch, minor, major, master"},
		{"the workflow rides the closed set", 0, 0,
			`{"kind":"ticket","ticket_id":"cdt-9999","workflow":"ship","autopilot":"patch","host":"grok"}`,
			"is not one of orchestrate, kickoff, epic, debug"},
		{"the host rides the matrix", 0, 0,
			`{"kind":"ticket","ticket_id":"cdt-9999","workflow":"orchestrate","autopilot":"patch","host":"not-a-host"}`,
			"not-a-host"},
		{"the model rides the plugin's slug grammar", 0, 65,
			`{"kind":"ticket","ticket_id":"cdt-9999","workflow":"orchestrate","autopilot":"patch","host":"grok","model":"not a slug"}`,
			"is refused by the plugin's model-slug grammar"},
		{"the ticket id rides the grammar", 0, 0,
			`{"kind":"ticket","ticket_id":"../escape","workflow":"orchestrate","autopilot":"patch","host":"grok"}`,
			"must match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, c := fixtureChief(t, chief.WithPluginRoot(dialogParsers(t, tc.parsers, 0, tc.slug)))
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)
			before := countRuns(t, srv)
			status, raw := postBody(t, srv, "/v1/route", tc.body)
			if status != http.StatusBadRequest {
				t.Fatalf("POST /v1/route = %d %s, want the typed 400 refusal", status, raw)
			}
			if !strings.Contains(raw, tc.wantIn) {
				t.Errorf("the refusal lost its typed reason: %s", raw)
			}
			if after := countRuns(t, srv); after != before {
				t.Errorf("the refused route added %d runs: the refusal lands before any run spawns",
					after-before)
			}
		})
	}
}

// AC3/AC6: the dialog is usable with the keyboard alone — the arrows move the
// highlighted ticket through the list and the chips through their own group,
// ↵ accepts the highlighted ticket, Tab stays trapped on the dialog, and focus
// moves to the ticket field on open and back to the opener on close.
func TestTheDialogIsKeyboardUsable(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The listbox wiring: the input owns the focus and names the active option;
	// the rows are options, not tab stops.
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`(?s)<input id="rt-ticket"[^>]*role="combobox".*?aria-expanded="false".*?aria-controls="rt-suggest"`))
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`<div id="rt-suggest"[^>]*role="listbox"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtSuggestRow\(t, index\) \{.*?"role", "option".*?"aria-selected"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("rt-ticket"\)\.setAttribute\("aria-activedescendant", `+"`rt-opt-\\$\\{rtIndex\\}`"+`\)`))
	// The arrows move the highlight and wrap; the list scrolls it into view.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(ev\.key === "ArrowDown" \|\| ev\.key === "ArrowUp"\) \{.*?rtMoveSuggestion\(delta\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtMoveSuggestion\(delta\) \{.*?rtIndex = \(rtIndex \+ delta \+ rtShown\.length\) % rtShown\.length.*?scrollIntoView`))
	// The chips answer the arrows inside their own radiogroup.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)ev\.target\.closest\("\.rt-chip"\).*?rtMoveChip\(chip, delta\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtMoveChip\(chip, delta\) \{.*?\(chips\.indexOf\(chip\) \+ delta \+ chips\.length\) % chips\.length`))
	// ↵ accepts the highlighted ticket; with no list up, Enter submits the form.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(ev\.key === "Enter" && !\$\("rt-suggest"\)\.hidden && rtShown\.length.*?rtAcceptRow\(rtShown\[rtIndex\]\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtAcceptRow\(t\) \{.*?\$\("rt-ticket"\)\.value = t\.id`))
	// The list is the query's, not the field's: one verb puts it away, and an
	// accept is the last thing the list answers (AC3). A list that survived its
	// own accept would take every ↵ for itself, so the form could never submit.
	hide := regexp.MustCompile(`(?s)function rtHideSuggest\(\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if hide == nil {
		t.Fatal("app.js ships no rtHideSuggest(): nothing closes the suggestion list")
	}
	for _, want := range []string{`box.hidden = true;`, "box.replaceChildren();",
		`$("rt-ticket").setAttribute("aria-expanded", "false")`,
		`$("rt-ticket").setAttribute("aria-activedescendant", "")`} {
		if !strings.Contains(hide[1], want) {
			t.Errorf("rtHideSuggest ships no %s: the list leaves half-open", want)
		}
	}
	accept := regexp.MustCompile(`(?s)function rtAcceptRow\(t\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if accept == nil || !strings.Contains(accept[1], "rtHideSuggest();") {
		t.Error("accepting a row leaves the list standing: ↵ re-accepts and never submits (AC3)")
	}
	// Focus (CDT-869 AC3, the browser-level proof is deep-links/test.sh's real-
	// input wave): a row is pressed, never focused. A real mousedown moves the
	// focus to the button, the field blurs, the list is destroyed, and mouseup
	// lands on nothing — so the row cancels its own press and the field keeps
	// the focus. The field and the list are one pair: a focus that stays in it
	// (Tab onto a row) keeps the list standing, a focus that leaves it closes it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtSuggestRow\(t, index\) \{.*?row\.addEventListener\("mousedown", \(ev\) => ev\.preventDefault\(\)\);.*?row\.addEventListener\("click", \(\) => rtAcceptRow\(t\)\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtListKeepsFocus\(target\) \{.*?target === \$\("rt-ticket"\).*?\$\("rt-suggest"\)\.contains\(target\)`))
	leave := regexp.MustCompile(`(?s)function rtCloseListOnLeave\(ev\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if leave == nil {
		t.Fatal("app.js ships no rtCloseListOnLeave(ev): nothing answers a focus that leaves the pair")
	}
	for _, want := range []string{"rtListKeepsFocus(ev.relatedTarget)",
		"rtListKeepsFocus(document.activeElement)", "rtHideSuggest();"} {
		if !strings.Contains(leave[1], want) {
			t.Errorf("the focus-leave verb ships no %s: the list answers half the blur (AC3)", want)
		}
	}
	if strings.Contains(leave[1], "rtSuggest();") {
		t.Error("the focus-leave verb rebuilds the list it was closing (AC3)")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("rt-ticket"\)\.addEventListener\("blur", rtCloseListOnLeave\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("rt-suggest"\)\.addEventListener\("focusout", rtCloseListOnLeave\)`))
	// The trap: Tab stays inside the modal dialog.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(\$\("run-ticket-backdrop"\)\.hidden\) return;\s*if \(ev\.key === "Tab"\) \{\s*rtTrapTab\(ev\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtTrapTab\(ev\) \{.*?ev\.preventDefault\(\);\s*last\.focus\(\)`))
	// Focus: opening records where it came from and moves to the ticket field;
	// closing hands it back (AC6).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtOpen\(\) \{.*?rtOpener = document\.activeElement;.*?\$\("rt-ticket"\)\.focus\(\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtClose\(\) \{.*?if \(rtOpener && rtOpener\.focus\) rtOpener\.focus\(\)`))

	// 375 px: the overlay follows the narrow page.
	narrow := regexp.MustCompile(`(?s)@media \(max-width: 620px\) \{(.*?)\n\}`).FindStringSubmatch(css)
	if narrow == nil || !strings.Contains(narrow[1], ".rt-dlg") {
		t.Error("the narrow page leaves the dialog unstyled: 375 px overflows")
	}
}

// AC4/AC10: the dialog is the mockup's box. The form grid, the premise
// surface, the slot note, and the panel's own padding and radius read off
// docs/mockups/chief-journey/run-ticket-dialog.html, on shipped tokens.
func TestTheDialogRowsRideTheMockupsEdge(t *testing.T) {
	css := webAsset(t, "style.css")

	dlg := cssBlock(t, css, ".rt-dlg")
	for _, want := range []string{"width: min(var(--l-620), 100%)", "border-radius: var(--r-dlg)",
		"padding: var(--s-4) var(--s-5)", "box-shadow: var(--elev)"} {
		if !strings.Contains(dlg, want) {
			t.Errorf("the dialog box lacks %q: the panel is the 620 px dialog at radius 12 on the token padding", want)
		}
	}
	form := cssBlock(t, css, ".rt-form")
	for _, want := range []string{"grid-template-columns: var(--l-104) 1fr", "gap: var(--s-2) var(--s-3)",
		"align-items: center", "margin: var(--s-3) 0 var(--s-1)"} {
		if !strings.Contains(form, want) {
			t.Errorf("the dialog form lacks %q: the mockup's .form grid did not land", want)
		}
	}
	label := cssBlock(t, css, ".rt-form > label")
	for _, want := range []string{"var(--t2)", "font-size: var(--t-small)"} {
		if !strings.Contains(label, want) {
			t.Errorf("the dialog's field labels lack %q: the labels are the --t-small t2 line", want)
		}
	}
	pv := cssBlock(t, css, ".rt-pv")
	for _, want := range []string{"background: var(--sunk)", "border: 1px solid var(--line)",
		"border-radius: var(--r-ctl)", "padding: var(--s-2) var(--s-2)"} {
		if !strings.Contains(pv, want) {
			t.Errorf("the premise line lacks %q: the mockup's .pv is the sunk --r-ctl surface", want)
		}
	}
	// The slot note rides the mockup's own margins and the column it sits in.
	note := cssBlock(t, css, ".rt-note")
	for _, want := range []string{"margin: var(--s-2) 0 var(--s-1)", "grid-column: 2"} {
		if !strings.Contains(note, want) {
			t.Errorf("the slot note lacks %q: the mockup's note is the field column's note line", want)
		}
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
	literal := regexp.MustCompile(`(^|[\s;])((?:min-)?width): *([0-9.]+)(px|rem)`)
	named := regexp.MustCompile(`(^|[\s;])((?:min-)?width): *var\((--[a-z0-9-]+)\)`)
	// CDT-890 AC1 states a sheet length as a token, so the census resolves the
	// token through the sheet's own token blocks before it rules.
	tokens := cssLengthTokens(css)
	for _, r := range rule.FindAllStringSubmatch(css, -1) {
		selector := strings.TrimSpace(r[1])
		for _, d := range literal.FindAllStringSubmatch(r[2], -1) {
			px, err := strconv.ParseFloat(d[3], 64)
			if err != nil {
				continue
			}
			if d[4] == "rem" {
				px *= 16
			}
			out = append(out, fixedWidth{selector: selector, property: d[2], px: px})
		}
		for _, d := range named.FindAllStringSubmatch(r[2], -1) {
			px, ok := tokens[d[3]]
			if !ok {
				continue
			}
			out = append(out, fixedWidth{selector: selector, property: d[2], px: px})
		}
	}
	return out
}

// cssLengthTokens maps every `--name: <number>px` the sheet declares to its px
// value, so a pin can rule on a tokenised length (CDT-890 AC1).
func cssLengthTokens(css string) map[string]float64 {
	out := map[string]float64{}
	for _, t := range regexp.MustCompile(`(--[a-z0-9-]+): *([0-9.]+)px`).FindAllStringSubmatch(css, -1) {
		if px, err := strconv.ParseFloat(t[2], 64); err == nil {
			out[t[1]] = px
		}
	}
	return out
}

// cssWeightTokens maps the sheet's weight tokens (--w-400, --w-meta, …) to the
// number each declares, so a pin can rule on a tokenised weight (CDT-890 AC1).
func cssWeightTokens(css string) map[string]string {
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`--(w-[a-z0-9-]+): *(400|500|600)`).FindAllStringSubmatch(css, -1) {
		out["var(--"+m[1]+")"] = m[2]
	}
	return out
}

// cssDeclaredWeights returns every weight the sheet declares, in a longhand or a
// font: shorthand, resolved through the token map. A weight the tokens do not
// name is returned as "bare:<value>", and @font-face is skipped — its
// descriptors are the sheet's one literal weight surface.
func cssDeclaredWeights(css string) []string {
	weights := cssWeightTokens(css)
	decl := regexp.MustCompile(`(?:font-weight|font): *([^;}]*)`)
	var out []string
	for _, r := range cssRulesNoComments(css) {
		if strings.TrimSpace(r[0]) == "@font-face" {
			continue
		}
		for _, d := range decl.FindAllStringSubmatch(r[1], -1) {
			v := strings.Join(strings.Fields(d[1]), " ")
			if v == "" {
				continue
			}
			first := strings.Fields(v)[0]
			if n, ok := weights[first]; ok {
				out = append(out, n)
				continue
			}
			if m := regexp.MustCompile(`^([0-9]{3})( |$)`).FindStringSubmatch(v); m != nil {
				out = append(out, "bare:"+m[1])
				continue
			}
			if strings.HasPrefix(first, "var(") || first == "inherit" {
				continue // a size-first font: shorthand and a field that takes its parent's
				// face name no weight of their own
			}
			out = append(out, "bare:"+first)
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

// cssRulesNoComments reads the whole sheet's rules with its comments cut: a
// comment block sits between the closing brace and the next selector, and
// cssRules takes that whole span as the selector list.
func cssRulesNoComments(css string) [][2]string {
	return cssRules(regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, " "))
}

// cssRulesLastState reports what the cascade states for one selector: the
// declaration of the LAST rule whose selector list names it. A sheet that
// re-states a selector carries its own history, so a pin on a rule the cascade
// never reaches proves nothing.
// cssRulesForState walks the cascade for one exact selector, in source order:
// the loop every "what does the cascade state here" reader shares.
func cssRulesForState(rules [][2]string, selector string, visit func(body string)) {
	for _, r := range rules {
		for _, sel := range strings.Split(r[0], ",") {
			if strings.TrimSpace(sel) == selector {
				visit(r[1])
				break
			}
		}
	}
}

func cssRulesLastState(rules [][2]string, selector, decl string) bool {
	last := ""
	cssRulesForState(rules, selector, func(body string) { last = body })
	return strings.Contains(last, decl)
}

// cssRulesLastPropState reports the cascade for one property: the value the LAST
// rule naming this exact selector states for it. A rule that names the selector
// to move another property — the phone's 44 px tap-target list — leaves a
// rule's ink where it was, the way the cascade does.
func cssRulesLastPropState(rules [][2]string, selector, prop string) (string, bool) {
	val, found := "", false
	cssRulesForState(rules, selector, func(body string) {
		for _, d := range strings.Split(body, ";") {
			d = strings.TrimSpace(d)
			if strings.HasPrefix(d, prop+":") {
				val = strings.TrimSpace(strings.TrimPrefix(d, prop+":"))
				found = true
			}
		}
	})
	return val, found
}

// AC5 (CDT-872, carrying CDT-763-F2 AC1's phone law): at the phone fold the home
// is chief-journey phone-needs.html — the head with the open-halt count and the
// node chip, one card per open halt with the verbs the halt allows, the "what is
// running" strip that links to Runs, the full-width Run a ticket bar, and the
// fixed bottom rail. The cards' verbs ride the shipped gate (allowedActionsFor)
// and the shared post (postChoiceAction); the phone layout adds no gate, invents
// no verb, and writes no fetch. The single hero card (#mobile-top) retires: the
// cards answer every halt, not one.
func TestTheHomeAtPhoneWidthIsTheMobileArtboard(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	homeEnd := strings.Index(page, `<div id="run-ticket-backdrop"`)
	if homeEnd < 0 {
		t.Fatal(`index.html ships no <div id="run-ticket-backdrop"> — the home boundary is unpinned`)
	}
	home := page[:homeEnd]
	for _, want := range []string{
		`id="mobile-badge"`, `id="inbox-node-chip"`, `id="needs-now"`,
		`id="mobile-refusal"`, `id="inbox-list"`, `<button id="mobile-run-ticket" type="button"`,
	} {
		if !strings.Contains(home, want) {
			t.Errorf("the home view ships no %s: the phone layout did not land", want)
		}
	}
	// The artboard's order in the home: head (badge, node chip), the cards,
	// the run verb. CDT-890 AC4 moves the running strip to the rail's footer,
	// so the strip's place in the phone's stack is the fixed bar's rule, not
	// its DOM index.
	order := []string{`id="mobile-badge"`, `id="inbox-node-chip"`,
		`id="inbox-list"`, `id="mobile-run-ticket"`}
	for i := 1; i < len(order); i++ {
		if strings.Index(home, order[i-1]) > strings.Index(home, order[i]) {
			t.Errorf("the phone home mounts %s after %s: phone-needs.html draws head, strip, cards, verb",
				order[i], order[i-1])
		}
	}
	// The retired phone hero and its glass menu leave the page (AC4).
	for _, retired := range []string{"mobile-top", "mobile-nav", "summary-runlist", "chat-run-list"} {
		if strings.Contains(page, retired) {
			t.Errorf("index.html still mounts %s: the phone hero and the chat rail retire (AC1/AC4)", retired)
		}
	}
	mustMatch(t, "index.html", home, regexp.MustCompile(
		`<button id="mobile-run-ticket" type="button" class="primary mobile-only">Run a ticket</button>`))

	// The badge counts the runs the inbox marks: the one needs-you guard,
	// spoken in the artboard's form.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"(?s)function mobileBadgeText\\(n\\) \\{.*return `\\$\\{n\\} need you`;"))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*\$\("mobile-badge"\)\.textContent = mobileBadgeText\(waiting\);`))

	// The phone home is the card stack: one card per run the inbox marks, in the
	// inbox's own order, painted by the phone's own builder. The desktop keeps
	// its row + pane and is untouched.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*const list = inboxRows\(rows\)\.filter\(waitsOnOperator\).*if \(isPhoneScreen\(\)\) \{\s*for \(const r of list\) host\.appendChild\(phoneHaltCard\(r\)\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderPhoneNeeds\(list\) \{.*renderNodeChip\(\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderPhoneNeeds\(list\) \{.*strip\.textContent = "Runs ›"`))
	mustMatch(t, "index.html", home, regexp.MustCompile(
		`<a id="needs-now-link" class="needs-now-link" href="/runs\?view=list">`))

	// The card's words are the page's own readings: the run key, the age, the
	// state word, the pane's title, the served halt facts as one fact line, and
	// the state icon that names the state.
	card := regexp.MustCompile(`(?s)function phoneHaltCard\(r\) \{(.*?)\n\}\n`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no phoneHaltCard builder (AC5)")
	}
	for _, want := range []string{"runKey(r)", "fmtAgeShort(r.last_heartbeat_ts)",
		`stateForm(r, "triage")`, "inboxTitle(r)", "factLine([", "stateIconNode(r)",
		`data-conf="run-status-dot"`, "r.halt.blocking_condition", "phoneHaltActions(r)"} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the phone halt card carries no %s: the card is not the served reading (AC5)", want)
		}
	}
	// The verbs are the halt's own set, in the page's one order, wearing the
	// phone's verb look; the card writes nothing of its own.
	for _, name := range []string{"phoneHaltCard", "phoneHaltActions", "renderPhoneNeeds"} {
		body := regexp.MustCompile(`(?s)function ` + name + `\(.*?\) \{(.*?)\n\}\n`).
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

	// The card answers through the shipped seams: Answer opens the shipped answer
	// pane, every other verb rides the shipped verb post, and the run key opens
	// the run-detail sheet through the page's one opener.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("inbox-list"\)\.addEventListener\("click", async \(ev\) => \{.*phone-halt-act.*openAnswerPane.*allowedActionsFor\(r\).*postChoiceAction\(r, action\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("inbox-list"\)\.addEventListener\("click", async \(ev\) => \{.*a\.phone-halt-key.*openDetail\(key\.dataset\.run\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function showMobileRefusal\(message\) \{.*\$\("mobile-refusal"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function postChoiceAction\(r, action\) \{.*hideMobileRefusal\(\);.*showMobileRefusal\(message\)`))

	// The phone's verb opens the Run a ticket seam (CDT-867 AC2).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?m)^\$\("mobile-run-ticket"\)\.addEventListener\("click", \(\) => openRunTicket\(\)\);$`))

	// The phone parts ride the page's own fold: hidden on every wider page,
	// shown only at the artboard's width, and a closed box stays closed.
	mustMatch(t, "style.css", css, regexp.MustCompile(`(?m)^\.mobile-only \{ display: none; \}$`))
	mustMatch(t, "style.css", css, regexp.MustCompile(`(?m)^\.mobile-only\[hidden\] \{ display: none; \}$`))
	if strings.Index(css, ".mobile-only[hidden] { display: none; }") <
		strings.Index(css, "[hidden] { display: none; }") {
		t.Error("the mobile fold sits before the page's [hidden] rule: the box can open itself")
	}
	// The artboard's card, strip, and bar (phone-needs.html: card, running strip,
	// full-width bar over the rail).
	cardCSS := cssBlock(t, css, ".phone-halt-card")
	for _, want := range []string{"border: 1px solid var(--line-subtle)", "border-radius: var(--r-card)",
		"background: var(--chip)"} {
		if !strings.Contains(cardCSS, want) {
			t.Errorf(".phone-halt-card lacks %s: the card is not the artboard's chip box", want)
		}
	}
	// The running strip keeps the artboard's place from CSS, not the DOM.
	strip := cssBlock(t, css, `body[data-screen="mobile"] #needs-now`)
	if !strings.Contains(strip, "position: fixed") {
		t.Error("the phone's running strip is not the fixed strip: the rail's foot leaves " +
			"it unplaced (CDT-872 AC5, CDT-890 AC4)")
	}
	bar := cssBlock(t, css, `body[data-screen="mobile"] #mobile-run-ticket`)
	for _, want := range []string{"position: fixed", "background: var(--btn)",
		"color: var(--btn-t)", "min-height: var(--toolbar-h)"} {
		if !strings.Contains(bar, want) {
			t.Errorf("the phone's Run a ticket bar lacks %s: the artboard's full-width bar did not land", want)
		}
	}
	if strings.Index(css, "body[data-screen=\"mobile\"] #mobile-run-ticket") <
		strings.Index(css, "body[data-screen=\"mobile\"] > header") {
		t.Error("the Run a ticket bar is styled before the rail: the rail's stack order is unpinned (AC5)")
	}
	// The phone's own .mobile-only boxes open on the phone screen, not on the
	// 390 px media query alone: chromium clamps the 390 px window to a 500 px
	// viewport, and the geometry lane measures the phone page there (ruling T2).
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?m)^body\[data-screen="mobile"\] \.mobile-only \{ display: flex; \}$`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?m)^body\[data-screen="mobile"\] \.mobile-only\[hidden\] \{ display: none; \}$`))
	// The lane measures the strip and the bar at the phone's own 390 px, and the
	// retired hero's row left with the hero (AC5).
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	for _, token := range []string{"phone-needs-strip-state-icon",
		"phone-needs-bar-is-the-artboards-go"} {
		if !strings.Contains(geo, `"`+token+`"`) {
			t.Errorf("geometry.js pins no %q row: the phone's own box is unpinned (AC5)", token)
		}
	}
	if strings.Contains(geo, `"phone-hero-state-icon"`) {
		t.Error(`geometry.js pins the retired "phone-hero-state-icon" row: ` +
			"the phone draws no hero card (AC5)")
	}
	// The node chip is the head's chip, drawn only on the phone (AC5).
	chip := cssBlock(t, css, ".node-chip")
	for _, want := range []string{"border: 1px solid var(--line-subtle)", "color: var(--t2)"} {
		if !strings.Contains(chip, want) {
			t.Errorf(".node-chip lacks %s: the head's node chip is not the token chip", want)
		}
	}
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body:not\(\[data-screen="mobile"\]\) \.node-chip \{ display: none; \}`))

	// The shipped tokens own the phone's surfaces: one token set, no mockup
	// palette, and the retired hero's dark panel leaves with it.
	for _, retired := range []string{".mobile-top", ".mobile-nav", ".mobile-run-card",
		".summary-card", ".summary-chip"} {
		if regexp.MustCompile(`(?m)^\Q` + retired + `\E`).MatchString(css) {
			t.Errorf("style.css still styles %s: the retired phone markup leaves no rule (AC1/AC2/AC4)", retired)
		}
	}
	for _, banned := range []string{"#FEE2E2", "#991B1B", "#27272A"} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css carries the Mobile mockup value %s: no shipped token names it", banned)
		}
	}
	mobileScope := cssBlock(t, css, `body[data-view="summary"][data-screen="mobile"]`)
	if strings.Contains(mobileScope, "--bg:") || strings.Contains(mobileScope, "--accent:") {
		t.Error("the mobile summary scope re-declares the palette: the per-view scopes died (T15)")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function syncScreen\(\) \{.*document\.body\.dataset\.screen.*`+
			`window\.matchMedia\("\(\s*max-width: 620px\)"\)\.matches \? "mobile" : "desktop"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`syncScreen\(\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`window\.addEventListener\("resize", syncScreen\);`))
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
		".timeline-lane", ".phone-halt-card", ".phone-halt-act", "a.line",
		".rt-opt", ".rt-chip", ".chat-pill",
		".chat-entry .b", ".choice-card", ".board-act", ".run-pick",
		"input[type=\"text\"]", "input[type=\"number\"]", "select", "textarea"} {
		if !cssRulesState(rules, sel, "min-height: var(--l-44)") {
			t.Errorf("the 390 px block gives %s no 44 px tap target", sel)
		}
	}
	if !strings.Contains(phone, ".chat-entry input { height: var(--l-44); }") {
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
	// CDT-868 AC5 retires the Console det, so the sheet states two widths at
	// or above the phone's: the scroll-contained grid and the phone's frame.
	if len(wide) != 2 {
		var got []string
		for _, w := range wide {
			got = append(got, fmt.Sprintf("%s %s %.0fpx", w.selector, w.property, w.px))
		}
		sort.Strings(got)
		t.Fatalf("the sheet states these fixed widths at or above the phone width: %v, want the scroll-contained grid and the phone frame", got)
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
		case `body[data-view="console"] .console-picked`:
			// CDT-868 AC5 retires the Console det, so the console scope leaves
			// the sheet entirely: no console rule may state a fixed width.
			t.Error(`style.css states body[data-view="console"] .console-picked: ` +
				`the Console page is removed and its det with it (CDT-868 AC5)`)
		case "svg#lifecycle":
			// CDT-763-F3 ruling T9 retires the lifecycle graph with the
			// Console Details fold, so the selector leaves the sheet.
			if strings.Contains(css, "svg#lifecycle") {
				t.Error("style.css styles svg#lifecycle: the retired graph leaves no rule (T9)")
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
		".summary-wrap { padding: 0 var(--s-4); }",
		".board-layout { flex-wrap: wrap; }",
		".kanban-columns { grid-template-columns: minmax(0, 1fr); }",
		`body[data-view="chat"] #view-chat { flex-direction: column; }`,
		`body[data-view="chat"] .chat-ctx {`} {
		if !strings.Contains(narrow, want) {
			t.Errorf("the narrow block lacks %s: the view has no single column at phone width", want)
		}
	}
	if !strings.Contains(phone, ".line-tag { display: none; }") {
		t.Error("the 390 px block keeps the digest row's state pill: the row's words " +
			"have no room at the phone's width (AC2)")
	}
	// CDT-869 AC1: the dialog's scrim keeps the panel off the header at phone
	// width — the retired overlay's 24 px band, stated as the scrim's padding.
	if !strings.Contains(narrow, ".rt-backdrop { padding: var(--s-6) var(--s-3) var(--s-8); }") {
		t.Error("the narrow block gives the dialog no scrim pad: the panel lands under the header")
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
		"halt-question.js", "index.html", "style.css"}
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
	if len(refs) != 6 {
		t.Fatalf("the page references %d assets, want the sheet, the sentence reader, "+
			"the script and the three faces the chief-linear system names (T16): %v",
			len(refs), refs)
	}
	for _, want := range []string{"style.css", "halt-question.js", "app.js",
		"fonts/inter-regular.woff2",
		"fonts/inter-bold.woff2", "fonts/ibm-plex-mono-regular.woff2"} {
		if !refs[want] {
			t.Errorf("the shipped page references no %s: the asset list and the page "+
				"have parted", want)
		}
	}
	if strings.Index(page, `src="/static/halt-question.js"`) >
		strings.Index(page, `src="/static/app.js"`) {
		t.Error("the page loads app.js before halt-question.js: the board reads the " +
			"halt sentence through that file, so it must load first")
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
		`renderSummary\(rows\)`, `showView\(view\)`, `openDetail\(runID, focus = ""\)`} {
		if body := jsFuncBody(t, js, header); strings.Contains(body, "new EventSource(") {
			t.Errorf("%s constructs a stream: the journal feed is the page's one", header)
		}
	}

	// Poll-first, then the stream takes over: the unconditional first board
	// read, then the arming poll, then the stream.
	// The dialog's chip build opens the boot tail (CDT-869 AC4): the retired
	// form's sync call left the page with it.
	tail := js[strings.LastIndex(js, "rtBuildChips();"):]
	// The boot's board read is the line the URL open waits on (SPEC-050 AC2).
	bootRead := "const bootRead = refreshBoard();"
	for _, line := range []string{bootRead, "armBoardPoll();", "openJournalStream();"} {
		at := strings.Index(tail, "\n"+line)
		if at < 0 {
			t.Fatalf("the init block never runs %s", line)
		}
		if line == bootRead {
			continue
		}
		want := bootRead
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

	closeBody := jsFuncBody(t, js, `closeDetail\(writeHistory = true\)`)
	if !strings.Contains(closeBody, "outputES.close()") {
		t.Error("closeDetail leaves the transcript stream open: the pane's stream outlives the pane")
	}
	openBody := jsFuncBody(t, js, `openDetail\(runID, focus = ""\)`)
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
		`(?s)function runStateKey\(r\) \{.*isStoppedByYou\(r\).*isStalled\(r\).*r\.slot === "waiting".*return "waiting";.*key === "halted" \? haltStateKey\(r\) : key;`))

	// The inbox order (CDT-790 AC1, amended by SPEC-056 ### CDT-868 AC4): the
	// spawn-slot wait rides the Suspended band — below the bands that wait on the
	// operator, above the Done band — and that band's column is the board's.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\["suspended", "Suspended", "suspended", \(r\) => \{.*key === "new" \|\| key === "waiting" \|\| key === "queued"`))

	// The band is the board's column: no fold table and no per-state toggle
	// stands between the waiter and its column (CDT-868 AC8). The state keeps its
	// own word on the card, and the band keeps its calm note.
	rules := kanbanRulesFor(t, js)
	if rules.words["suspended"] != "Suspended" {
		t.Errorf("the park band is headed %q, want the page's word %q",
			rules.words["suspended"], "Suspended")
	}
	if rules.notes["suspended"] == "" {
		t.Error("the empty Suspended column ships no note of its own")
	}
	if rules.boardWords["waiting"] != "Waiting" {
		t.Errorf("STATE_WORDS spells the waiting state %q, want %q",
			rules.boardWords["waiting"], "Waiting")
	}

	// The AC1 reading, one named const — as amended by CDT-763-F2 (driver
	// item R5, ruling T5.1): the reading is the spawn-slot meta sentence and
	// the "on claude" host suffix dies (the host is the ledger's own fact).
	if got := jsStringConst(t, js, `const SPAWN_SLOT_WAITING = "([^"]+)"`); got != "waiting for a slot · autopilot auto" {
		t.Errorf("the spawn-slot reading is %q, want %q (CDT-763-F2 R5)", got, "waiting for a slot · autopilot auto")
	}

	// The reading's carriers, as amended by CDT-763-F2 R5: the state carrier
	// reads "queued" (the badge and the inbox kind), and the after-reading
	// names the waiter's place on the meta lines.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function badgeText\(r, form\) \{.*return stateForm\(r, form\)`))
	// T20 (CDT-763-F2): the after-reading is capital-A "After CDT-672" — the
	// chief-linear sources are the copy authority (runs.html:17, kanban.html,
	// phone.html) — and spawnSlotReading's sentence is the no-holder fallback
	// on every meta carrier, never the depicted reading.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function slotAfterReading\(r\) \{.*return `+"`After \\$\\{holder \\? runKey\\(holder\\) : s.run_id\\}`"+`;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function inboxMeta\(r\) \{.*runStateKey\(r\) === "waiting".*slotAfterReading\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"(?s)queue_position.*`#\\$\\{r\\.queue_position\\} waiting · slot`"))

	// AC2 (CDT-788 AC1, R3): the needs-you set is the served reading, so a
	// starved run needs nothing but time — waiting never pages the operator,
	// and neither does a halt the operator chose.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function waitsOnOperator\(r\) \{.*r\.needs_operator === true`))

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
			`.*readHaltQuestion\(r\.halt\.detail\)`+
			`.*return \{ gate: gate, rationale: rationale \};`))
	// The sentence has one JavaScript reader (halt-question.js): the board calls
	// it and ships no copy of the format of its own.
	mustMatch(t, "halt-question.js", webAsset(t, "halt-question.js"),
		regexp.MustCompile(`function readHaltQuestion\(detail\) \{`))
	if strings.Contains(js, "the last autopilot card of ticket") {
		t.Error("app.js carries its own copy of the halt question's format: the page's " +
			"one reader is halt-question.js (Copy-extract, SPEC-003)")
	}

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

	// The pane's headline is the short readable line SPEC-045 ### CDT-811 AC3
	// amends: the ticket's title and the gate it is parked on, never the gate's
	// internal question string. The rationale the headline gives up stays in the
	// Why-it-halted body (decisionWhy), where the approval-wait card's answer
	// rides with it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function workflowHaltQuestion\(r, card\) \{.*`+
			`\$\{gateName\(card\.gate\)\} gate waits for your answer`+
			`.*\$\{gateName\(card\.gate\)\} gate asks a question`+
			`.*return factLine\(\[runHeading\(r\), ask\]\);`))
	if strings.Contains(js, "answer it, retry it, or stop it?") {
		t.Error("the pane's heading still asks the three-verb question: CDT-811 AC3 " +
			"words the heading from the ticket and the gate")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function decisionQuestion\(r\) \{.*isHaltKey\(k\)\) \{.*`+
			`workflowHaltQuestion\(r, card\).*"The run halted\. Resume it, retry it, or stop it\?"`))
	// The approval-wait card's answer-remainder rides the halt's prose
	// (CDT-731 AC4/D7, kept in the body by CDT-811 AC3).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function approvalWaitAnswer\(r\) \{.*startsWith\(APPROVAL_WAIT_PREFIX\)`+
			`.*card\.rationale\.slice\(APPROVAL_WAIT_PREFIX\.length\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function decisionWhy\(r\) \{.*const answer = approvalWaitAnswer\(r\);`+
			`.*\$\{haltWhy\(r\)\}: \$\{answer\}`))

	// The parked state stays in the needs-you set: the served reading takes
	// every halt the operator did not choose, so the question reaches the
	// inbox, the summary card, and the pane (CDT-788 AC1).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function waitsOnOperator\(r\) \{.*r\.needs_operator === true`))
}

// AC7: Stop remains offered for halted:workflow_halt in the same gate table
// the detail header and decision pane read. The parked-only branch is retained
// alongside the every-non-terminal-state admission (CDT-920 AC6).
func TestStopIsOfferedForAParkedRun(t *testing.T) {
	js := webAsset(t, "app.js")

	// The gate table: stop's row carries the parked-halt branch.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const ACTIONS = \[.*verb: "stop".*parkedHaltToo: true`))

	// Both folds retain the park reading alongside the general halt admission:
	// the workflow card's park and the parked question (SPEC-059 ### CDT-883 AC4),
	// the pair parkedHaltRow names and chief.Stop's st.IsParked() reads.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function parkedHaltRow\(state, halt\) \{.*state === "halted" && !!halt\s*\n\s*`+
			`&& \(halt\.reason === WORKFLOW_HALT \|\| halt\.reason === OPERATOR_ASK\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function allowedActionsFor\(r\) \{.*`+
			`const parked = parkedHaltRow\(state, r\.halt\);`+
			`.*a\.parkedHaltToo && parked`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function gateActions\(detail\) \{.*`+
			`const parked = parkedHaltRow\(state, detail\.halt\);`+
			`.*action\.parkedHaltToo && parked`))
}

// CDT-763-F3 ruling T4 and CDT-920 AC6: Stop admits the journaled stall, the
// checks-fold stall with no halt record, and the operator halt on every surface
// that reads the one gate table. The parked branch rides parkedHaltToo unchanged
// (CDT-731 AC7). Flipping the byte faults this test.
func TestStopIsOfferedForAStalledRun(t *testing.T) {
	js := webAsset(t, "app.js")

	// The token, named once, is the stall's halt reason.
	if got := jsStringConst(t, js, `const STALLED_HALT = "([^"]+)"`); got != "stalled" {
		t.Errorf(`STALLED_HALT = %q, want "stalled" (CDT-697 AC5)`, got)
	}

	// The byte: stop's row carries the stalled-halt branch beside the parked
	// one, and the citation names the two records that sanction it.
	stopRow := regexp.MustCompile(`(?m)^\s*\{ id: "action-stop".*$`).FindString(js)
	if stopRow == "" {
		t.Fatal(`app.js ships no action-stop row in the ACTIONS table`)
	}
	for _, want := range []string{"parkedHaltToo: true", "stalledHaltToo: true"} {
		if !strings.Contains(stopRow, want) {
			t.Errorf("action-stop carries no %s: the gate's stall branch is gone (T4)", want)
		}
	}
	gate := regexp.MustCompile(`(?s)const ACTIONS = \[(.*?)\n\];`).FindStringSubmatch(js)
	if gate == nil {
		t.Fatal("app.js ships no ACTIONS gate table")
	}
	for _, want := range []string{"SPEC-045 M4", "CDT-731 AC7"} {
		if !strings.Contains(gate[1], want) {
			t.Errorf("the stop row's comment carries no %s citation (T4)", want)
		}
	}

	// Both folds compute the reading: the board's allowedActionsFor and the
	// detail header's gateActions.
	for _, want := range []string{
		`(?s)function allowedActionsFor\(r\) \{.*` +
			`const stalledHalt = state === "halted"` +
			`\s*\n\s*&& \(!r\.halt \|\| r\.halt\.reason === STALLED_HALT\);` +
			`.*a\.stalledHaltToo && stalledHalt`,
		`(?s)function gateActions\(detail\) \{.*` +
			`const stalledHalt = state === "halted"` +
			`\s*\n\s*&& \(!detail\.halt \|\| detail\.halt\.reason === STALLED_HALT\);` +
			`.*action\.stalledHaltToo && stalledHalt`,
	} {
		mustMatch(t, "app.js", js, regexp.MustCompile(want))
	}

	// The verdicts, computed in Go over the fixture's own halts through the
	// lifted table: stalls, the operator halt, and the parked run all admit Stop.
	gateRows := jsGateActions(t, js)
	verbsFor := func(r chief.RunDetail) []string {
		key := jsStateKey(r.State)
		parked := key == "halted" && r.Halt != nil && r.Halt.Reason == "workflow_halt"
		stalledHalt := stalledHaltFold(key, r.Halt)
		var out []string
		for _, a := range gateRows {
			allowed := containsString(a.from, key) || (a.parkedHaltToo && parked) ||
				(a.stalledHaltToo && stalledHalt)
			if allowed && a.exceptParked && parked {
				allowed = false
			}
			if allowed && a.needsResumeRout && !r.ResumeSupported {
				allowed = false
			}
			if allowed {
				out = append(out, a.verb)
			}
		}
		return out
	}
	journaledStall := chief.RunDetail{
		RunStatus: chief.RunStatus{
			RunID: "cdt-671-progress-signal", State: "halted:stalled",
			Halt: &chief.HaltReport{Reason: "stalled", Budget: 2, Remaining: 1},
		},
		ResumeSupported: true,
	}
	checksFoldStall := chief.RunDetail{
		RunStatus:       chief.RunStatus{RunID: "cdt-697-watchdog", State: "halted"},
		ResumeSupported: true,
	}
	operatorStop := chief.RunDetail{
		RunStatus: chief.RunStatus{
			RunID: "cdt-600-dogfood", State: "halted:operator_halt",
			Halt: &chief.HaltReport{Reason: "operator_halt"},
		},
		ResumeSupported: true,
	}
	parkedRun := chief.RunDetail{
		RunStatus: chief.RunStatus{
			RunID: "cdt-731-gate", State: "halted:workflow_halt",
			Halt: &chief.HaltReport{Reason: "workflow_halt"},
		},
		ResumeSupported: true,
	}
	for _, r := range []chief.RunDetail{journaledStall, checksFoldStall} {
		if !containsString(verbsFor(r), "stop") {
			t.Errorf("%s: the stalled halt admits no stop verb (verdict %v) — T4's byte is off",
				r.RunID, verbsFor(r))
		}
	}
	if !containsString(verbsFor(operatorStop), "stop") {
		t.Errorf("the run already halted operator_halt loses its idempotent stop verb (CDT-920 AC6)")
	}
	if !containsString(verbsFor(parkedRun), "stop") {
		t.Errorf("the parked run lost its stop verb: the parked branch is unchanged (CDT-731 AC7)")
	}

	// The card's stop tag reads the artboard's word (needs.html:29 "Final").
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function choiceTag\(r, c, allowed, recommended\) \{.*if \(c\.verb === "stop"\) return "Final";`))
}

// TestTheStopGateAgreesBetweenTheJSAndGoGates pins CDT-920 AC6: the test parses
// app.js's ACTIONS row with its parked and stalled folds and chief.Stop's admit
// set in chief/actions.go, then runs one state table through both. Every class
// agrees, and terminal states remain refused on both sides.
func TestTheStopGateAgreesBetweenTheJSAndGoGates(t *testing.T) {
	js := webAsset(t, "app.js")

	// Side 1: the shipped gate's stop row, folded by the shipped rule.
	var stop jsGateAction
	for _, a := range jsGateActions(t, js) {
		if a.verb == "stop" {
			stop = a
		}
	}
	if stop.verb != "stop" {
		t.Fatal(`the ACTIONS gate table ships no stop verb`)
	}
	jsStop := func(r chief.RunDetail) bool {
		key := jsStateKey(r.State)
		parked := key == "halted" && r.Halt != nil &&
			(r.Halt.Reason == "workflow_halt" || r.Halt.Reason == "operator_ask")
		return containsString(stop.from, key) ||
			(stop.parkedHaltToo && parked) ||
			(stop.stalledHaltToo && stalledHaltFold(key, r.Halt))
	}

	// Side 2: chief.Stop's admit set, parsed out of the Go source, so a change
	// to the guard moves the verdict read here.
	raw, err := os.ReadFile(filepath.Join("..", "..", "chief", "actions.go"))
	if err != nil {
		t.Fatalf("chief/actions.go is unreadable: %v", err)
	}
	src := string(raw)
	at := strings.Index(src, "func (c *Chief) Stop(")
	if at < 0 {
		t.Fatal("chief/actions.go ships no Stop method")
	}
	body := src[at:]
	if end := strings.Index(body, "\n}"); end > 0 {
		body = body[:end]
	}
	goStatuses := map[string]bool{}
	for _, m := range regexp.MustCompile(`st\.Status != journal\.Status(\w+)`).
		FindAllStringSubmatch(body, -1) {
		goStatuses[strings.ToLower(m[1])] = true
	}
	if len(goStatuses) == 0 {
		t.Fatal("chief.Stop's guard names no journal status it admits")
	}
	goParked := strings.Contains(body, "!parked") &&
		strings.Contains(body, "st.IsParked()")
	goStop := func(r chief.RunDetail) bool {
		parked := strings.HasPrefix(r.State, "halted") && r.Halt != nil &&
			(r.Halt.Reason == "workflow_halt" || r.Halt.Reason == "operator_ask")
		return goStatuses[strings.SplitN(r.State, ":", 2)[0]] || (goParked && parked)
	}

	// The state table. agree is the parity contract: every class carries the
	// same verdict on both sides.
	cases := []struct {
		name           string
		row            chief.RunDetail
		jsWant, goWant bool
		agree          bool
	}{
		{"running", chief.RunDetail{
			RunStatus: chief.RunStatus{State: "running"}}, true, true, true},
		{"claimed", chief.RunDetail{
			RunStatus: chief.RunStatus{State: "claimed"}}, true, true, true},
		{"suspended", chief.RunDetail{
			RunStatus: chief.RunStatus{State: "suspended"}}, true, true, true},
		{"the parked halt", chief.RunDetail{RunStatus: chief.RunStatus{
			State: "halted:workflow_halt",
			Halt:  &chief.HaltReport{Reason: "workflow_halt"}}}, true, true, true},
		// The parked question (SPEC-059 ### CDT-883 AC4): the session is alive
		// with its question open, so the operator's Stop reaches it on both gates.
		{"the parked ask", chief.RunDetail{RunStatus: chief.RunStatus{
			State: "halted:operator_ask",
			Halt:  &chief.HaltReport{Reason: "operator_ask"}}}, true, true, true},
		{"the journaled stall", chief.RunDetail{RunStatus: chief.RunStatus{
			State: "halted:stalled",
			Halt:  &chief.HaltReport{Reason: "stalled", Budget: 2, Remaining: 1}}},
			true, true, true},
		// The checks-fold stall (CDT-697 AC5): the reading lands as halted with
		// no halt record, and the gate's stalledHalt fold opens for it.
		{"halted with no halt record", chief.RunDetail{
			RunStatus: chief.RunStatus{State: "halted"}}, true, true, true},
		{"the operator halt", chief.RunDetail{RunStatus: chief.RunStatus{
			State: "halted:operator_halt",
			Halt:  &chief.HaltReport{Reason: "operator_halt"}}}, true, true, true},
		{"a budget halt", chief.RunDetail{RunStatus: chief.RunStatus{
			State: "halted:wallclock_cap",
			Halt:  &chief.HaltReport{Reason: "wallclock_cap"}}}, true, true, true},
		{"completed", chief.RunDetail{
			RunStatus: chief.RunStatus{State: "completed"}}, false, false, true},
		{"failed", chief.RunDetail{
			RunStatus: chief.RunStatus{State: "failed"}}, false, false, true},
		{"new", chief.RunDetail{
			RunStatus: chief.RunStatus{State: "new"}}, true, true, true},
	}
	divergent := 0
	for _, tc := range cases {
		gotJS, gotGo := jsStop(tc.row), goStop(tc.row)
		if gotJS != tc.jsWant {
			t.Errorf("%s: the JS gate offers stop=%v, want %v (the ACTIONS row's folds moved)",
				tc.name, gotJS, tc.jsWant)
		}
		if gotGo != tc.goWant {
			t.Errorf("%s: chief.Stop admits stop=%v, want %v (the Go gate's admit set moved)",
				tc.name, gotGo, tc.goWant)
		}
		if gotJS == gotGo {
			continue
		}
		divergent++
		if tc.agree {
			t.Errorf("%s: the two stop gates drifted apart (JS %v, chief.Stop %v)",
				tc.name, gotJS, gotGo)
		}
	}
	if divergent != 0 {
		t.Errorf("CDT-920 makes the stop gates agree on every non-terminal state; %d rows diverge",
			divergent)
	}

	// A stale client still gets the typed refusal as an API conflict, and the
	// page prints that refusal verbatim instead of reporting silent success.
	api, err := os.ReadFile(filepath.Join("..", "..", "chief", "api.go"))
	if err != nil {
		t.Fatalf("chief/api.go is unreadable: %v", err)
	}
	if !regexp.MustCompile(`(?s)errors\.Is\(err, ErrNotStoppable\)[\s\S]{0,300}?` +
		`return http\.StatusConflict`).MatchString(string(api)) {
		t.Error("ErrNotStoppable no longer maps to the conflict status for a terminal run")
	}
	if !strings.Contains(js, "Refused (${res.status})") {
		t.Error("the page no longer surfaces a stale action refusal's status")
	}
}

// CDT-763-F3 ruling T5: the needs-you pane is the artboard's page
// (needs.html:21-30). The list is the runs that wait on you and nothing else;
// the "then N stopped · N running" tail retires with its element; the choice
// cards select and the acts row is the pane's one post; a typed note rides the
// corrections verb first, and its refusal surfaces with the note kept.
func TestTheNeedsYouListCarriesOnlyTheRunsThatWaitOnYou(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The list is the needs-you guard, applied to the rows it paints.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*const list = inboxRows\(rows\)\.filter\(waitsOnOperator\);`))
	// The tail's builder is gone, and so is its carrier.
	for _, banned := range []string{`$("inbox-note")`, `" stopped")`, `" queued")`} {
		if strings.Contains(js, banned) {
			t.Errorf("renderInbox still carries %s: the needs-you tail retires (T5)", banned)
		}
	}
	for _, banned := range []string{`id="inbox-note"`, "inbox-note"} {
		if strings.Contains(page, banned) || strings.Contains(css, ".inbox-note") {
			t.Errorf("the home still mounts %s: the note element retires with its builder (T5)", banned)
		}
	}
	// The count, the rail's two live counts, and the phone badge all speak the
	// same number (CDT-867 AC1: the rail's Needs-you count is the inbox's).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*const waiting = list\.length;.*`+
			`\$\("inbox-count"\)\.textContent = String\(waiting\);.*`+
			`updateRailCounts\(rows, waiting\);.*mobileBadgeText\(waiting\)`))
}

// CDT-763-F3 ruling T5: the pane's footer. The cards pick, the acts row
// posts, Cancel asks for nothing, and a typed note is never silently dropped:
// the corrections verb runs first and its refusal stops the verb.
func TestTheDecisionPaneActsRowIsThePanesOnePost(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	for _, want := range []string{
		`<button id="decision-act" type="submit" class="b p">`,
		`<button id="decision-cancel" type="button" class="b g">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the pane ships no %s: the artboard's acts row (needs.html:30)", want)
		}
	}
	// The box paints: an sr-only label around the textarea clips it off the
	// page, so the name rides aria-label (needs.html:30). CDT-871 AC4 re-keys
	// the witness to the answer box's own name: the box takes the ruling the
	// halt answers with, and the name says so in the endpoint's words.
	if !strings.Contains(page, `aria-label="Write the ruling the run records on its next stint"`) {
		t.Error("the answer box carries no accessible name of its own (CDT-871 AC4)")
	}
	if strings.Contains(page, `sr-only" for="decision-steer-text"`) {
		t.Error("the note box sits inside a visually-hidden label: the artboard draws a visible textarea (T5)")
	}

	// The acts row wears the chosen verb, and the pick defaults to the
	// recommended verb (CDT-809 AC3: on a gate halt that recommendation is
	// Answer, so the pre-selected card follows it).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function decisionChosenVerb\(r\) \{.*choiceAllowed\(r, decisionChoice\).*return recommendedVerb\(r\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDecisionActs\(r\) \{.*const verb = decisionChosenVerb\(r\);.*`+
			`act\.dataset\.verb = verb;.*act\.textContent = c \? c\.label : verb;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDecision\(rows\) \{.*renderDecisionActs\(r\);`))

	// The card click selects and repaints: it posts nothing.
	card := regexp.MustCompile(`(?s)\$\("decision-choices"\)\.addEventListener\("click", (?:async )?\(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal(`app.js ships no "decision-choices" click handler`)
	}
	for _, banned := range []string{"postChoiceAction", "postAction(", "postJSON("} {
		if strings.Contains(card[1], banned) {
			t.Errorf("the choice card posts through %s: a card selects, the acts row posts (T5)", banned)
		}
	}
	for _, want := range []string{"decisionChoice = card.dataset.verb", "renderDecision(runs)"} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the choice card carries no %s: the pick is the pane's state (T5)", want)
		}
	}

	// The acts row: the note rides the corrections verb first. A refusal
	// surfaces verbatim and returns before the verb; the note stays in the box.
	form := regexp.MustCompile(`(?s)\$\("decision-steer-form"\)\.addEventListener\("submit", async \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if form == nil {
		t.Fatal(`app.js ships no "decision-steer-form" submit handler`)
	}
	body := form[1]
	noteAt := strings.Index(body, `/corrections`)
	verbAt := strings.Index(body, "postChoiceAction(r, action)")
	if noteAt < 0 || verbAt < 0 || noteAt > verbAt {
		t.Error("the pane posts the verb before the corrections verb: a typed note can be dropped (T5)")
	}
	// The note is the box's own text, read once, and it gates the corrections
	// post: an empty box posts no correction.
	for _, want := range []string{
		`const message = $("decision-steer-text").value.trim();`,
		"if (message) {",
		"{ message });",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the acts row carries no %s: the typed note is the pane's read (T5)", want)
		}
	}
	mustMatch(t, "app.js", body, regexp.MustCompile(
		`(?s)if \(!res\.ok\) \{\s*\n\s*showDecisionRefusal\(apiRefusal\(res\)\);\s*\n\s*return;\s*\n\s*\}`))
	if !strings.Contains(js, "const why = res.data && res.data.error") {
		t.Error("apiRefusal reads the typed message only when the document carries one: " +
			"a POST with an empty body answers null")
	}

	// Cancel asks for nothing: it clears the note and the pick and posts
	// nothing.
	cancel := regexp.MustCompile(`(?s)\$\("decision-cancel"\)\.addEventListener\("click", \(\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if cancel == nil {
		t.Fatal(`app.js ships no "decision-cancel" click handler (T5)`)
	}
	for _, banned := range []string{"postChoiceAction", "postAction(", "postJSON("} {
		if strings.Contains(cancel[1], banned) {
			t.Errorf("Cancel posts through %s: Cancel asks for nothing (T5)", banned)
		}
	}
	for _, want := range []string{`$("decision-steer-text").value = ""`, "decisionChoice = \"\"", "hideDecisionRefusal()"} {
		if !strings.Contains(cancel[1], want) {
			t.Errorf("Cancel carries no %s: it clears the note, the pick, and the refusal (T5)", want)
		}
	}
}

// CDT-871 (SPEC-056 ### CDT-871 AC2–AC6): the Needs-you card is the halt's own
// facts, one verb picker, and one Answer post; the home gains one "What is
// running" line and no second runs list. The lane
// (control-plane/cmd/chiefd/web/test-chief-needs.sh) proves the served and
// painted behaviour; this pin keeps the shipped bytes the lane reads honest.
func TestTheNeedsYouCardCarriesTheHaltFactsTheVerbPickerAndTheOneSummaryLine(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	for _, want := range []string{
		`id="needs-now" class="needs-now" role="status" data-conf="needs-now"`,
		`href="/runs?view=list">Open Runs</a>`,
		`id="decision-facts" class="halt-facts" aria-label="The halt's facts"`,
		`role="radiogroup"`,
		`<button id="decision-answer" type="submit" class="b p">Answer</button>`,
		`<button id="decision-open-run" type="button" class="b g">Open run</button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the home ships no %s (CDT-871 AC2–AC6)", want)
		}
	}
	// AC3: the summary line is the page's only runs reading — the marker the
	// Runs page owns stays out of the home view's own markup. (index.html is
	// one document for every view, so the witness reads the home's section,
	// from its root to the dialog that follows it.)
	homeAt := strings.Index(page, `<section id="board"`)
	dialogAt := strings.Index(page, "<!-- CDT-869 (SPEC-056): the Run a ticket dialog")
	if homeAt < 0 || dialogAt < 0 || dialogAt < homeAt {
		t.Fatal("the home view's markup is unbounded: the AC3 witness needs the section's own slice")
	}
	if strings.Contains(page[homeAt:dialogAt], `data-region="runs-list"`) {
		t.Error("the home view carries a runs-list region: \"What is running\" is one line (CDT-871 AC3)")
	}

	// The line paints with the inbox, off the same served rows, through the
	// page's one group reading (no second count rule).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*renderNeedsNow\(rows\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function needsNowLine\(rows\) \{.*runGroupKey\(r\).*runGroupKey\(r\) === "done"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderNeedsNow\(rows\) \{.*\$\("needs-now-counts"\)\.textContent = needsNowLine\(rows\)`))

	// AC2: the card prints the served halt facts, and names an absence in
	// words the halt carries none of — it invents no value.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDecisionFacts\(r\) \{.*factRow\(list, "State", haltFactState\(r\)\);`))
	for _, want := range []string{`"Halt reason", h ? h.reason : FACT_NONE`,
		`"Gate", h && h.gate ? h.gate : FACT_NONE`,
		`"Blocking", h && h.blocking_condition`,
		`"Halt seq", h && h.seq ? String(h.seq) : FACT_NONE`} {
		if !regexp.MustCompile(`(?s)function renderDecisionFacts\(r\) \{.*` +
			regexp.QuoteMeta(want)).MatchString(js) {
			t.Errorf("the card prints no %s (CDT-871 AC2)", want)
		}
	}
	if !strings.Contains(js, `const FACT_NONE = "the halt names none";`) {
		t.Error("the card names no absence reading for a fact the halt carries not (CDT-871 AC2)")
	}
	if !regexp.MustCompile("r\\.slot === \"released\" \\? `\\$\\{word\\} · slot released").MatchString(js) {
		t.Error("the state fact carries no slot-released reading (CDT-871 AC2)")
	}

	// AC4: the picker is the endpoint's closed set, in the card's order.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const ANSWER_VERBS = \[\s*\["resume",.*\["rework",.*\["stop",`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderAnswerVerbs\(r\) \{.*`+
			`for \(const \[verb, label, effect\] of ANSWER_VERBS\) \{.*`+
			`answerVerbStop\(verb, label, effect, chosen\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function answerVerbStop\(verb, label, effect, chosen\) \{.*`+
			`input\.name = "answer-verb";.*input\.value = verb;`))

	// SPEC-059 ### CDT-883 AC1/AC2: the card prints the question its session
	// asked — every question's text with every option label the served payload
	// carries — and the picker answers a parked question with the two verbs the
	// endpoint admits for it. The card invents no option and drops none.
	for _, want := range []string{
		`const OPERATOR_ASK = "operator_ask";`,
		`r.halt.reason === OPERATOR_ASK ? r.halt.ask : null`,
		`factRow(list, "Question", q.text)`,
		`q.options.length ? q.options.join(" · ") : FACT_NONE`,
		`operator_ask: { word: "Halted", cause: "your session asks a question" }`,
		`operator_ask: "needs",`} {
		if !strings.Contains(js, want) {
			t.Errorf("the card carries no %s (CDT-883 AC1)", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const ANSWER_VERBS_ASK = \[\s*\["resume", "Answer",.*\["stop", "Stop",`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderAnswerVerbs\(r\) \{.*`+
			`if \(servedAsk\(r\)\) \{[^}]*for \(const \[verb, label, effect\] of ANSWER_VERBS_ASK\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderAnswerGate\(r\) \{[^}]*if \(servedAsk\(r\)\) \{`+
			`\s*renderAskAnswerGate\(\);\s*\n\s*return;\s*\n\s*\}`+
			`[^}]*const off = !\(r\.halt && r\.halt\.gate\);`))
	// The box's enable/disable fold is one function both doors call: the gate
	// reading hands it `off`, the ask door hands it the ask's words with the box
	// open (SPEC-044 ### CDT-871 AC4, SPEC-059 ### CDT-883 AC2).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function setAnswerGate\(off, note, placeholder\) \{.*`+
			`for \(const input of \$\("answer-verbs"\)\.querySelectorAll\("input"\)\) \{`+
			`\s*input\.disabled = off;\s*\n\s*\}`+
			`\s*\$\("decision-steer-text"\)\.disabled = off;`+
			`\s*\$\("decision-answer"\)\.disabled = off;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderAskAnswerGate\(\) \{`+
			`\s*setAnswerGate\(false, ANSWER_ASK_NOTE, ANSWER_ASK_PLACEHOLDER\);`))

	// AC4/AC5: Answer posts the ruling and the picked verb to the one new
	// write; a refusal surfaces verbatim and stops there; the success re-reads
	// the rows, keeps the inbox scroll and the page scroll, and reloads
	// nothing.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function postAnswer\(r, text, verb\) \{.*`+
			"postJSON\\(`/v1/runs/\\$\\{encodeURIComponent\\(r\\.run_id\\)\\}/answer`"+
			",\\s*\\{ text, verb \\}\\);"))
	post := regexp.MustCompile(`(?s)async function postAnswer\(r, text, verb\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if post == nil {
		t.Fatal(`app.js ships no postAnswer function (CDT-871 AC4)`)
	}
	body := post[1]
	for _, want := range []string{"showDecisionRefusal(apiRefusal(res));",
		"await refreshBoard();", `$("inbox").scrollTop = boxTop`,
		"window.scrollTo(0, pageTop);"} {
		if !strings.Contains(body, want) {
			t.Errorf("postAnswer carries no %s: the refusal is verbatim and the scrolls stay (CDT-871 AC5)", want)
		}
	}
	for _, banned := range []string{"location.reload(", "history.pushState", "writePath("} {
		if strings.Contains(body, banned) {
			t.Errorf("postAnswer calls %s: an answer reloads no page and writes no history (CDT-871 AC5)", banned)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(ev\.submitter === \$\("decision-answer"\)\) \{.*await postAnswer\(r, message, chosenAnswerVerb\(\)\);`))

	// AC6: Open run rides the one opener; Esc on the home clears the selection
	// in place, on the same page. The Esc that closes an overlay stops with the
	// overlay — it closes and returns above the card's clear verb, so closing
	// the reading state never empties the halt the card had selected (AC2).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("decision-open-run"\)\.addEventListener\("click", \(\) => \{\s*if \(selectedDecision\) openDetail\(selectedDecision, "overview"\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(isDetailOpen\(\) && !backThroughHistory\(\)\) \{\s*closeDetail\(\);\s*return;\s*\}`+
			`.*if \(!isRunTicketOpen\(\) && !isDetailOpen\(\) && selectedDecision\) \{`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(!isRunTicketOpen\(\) && !isDetailOpen\(\) && selectedDecision\) \{.*selectedDecision = "";.*markInboxSelected\(\);.*clearDecision\(\);`))
}

// CDT-871 AC2: the card question's sentence has one format and two readers —
// chief/chief.go's workflowHaltQuestionRE, which parses the bc=/gate=/rationale=
// trio the terminal autopilot card writes into a workflow halt's detail and
// serves it as halt.blocking_condition, and the page's ONE JavaScript reader,
// web/halt-question.js, which every script calls: app.js's workflowHaltCard and
// the staged conformance fold (conformance/fixture-view.js). The pair is the
// one cross-runtime site — a regex literal cannot cross RE2 and JavaScript — so
// this test pins the two literals byte for byte and refuses a second copy on
// either side (Copy-extract, SPEC-003): a format change in the writer fails the
// build before a page reads a stale sentence.
func TestTheCardQuestionSentenceHasOneFormatReadByTwoRuntimes(t *testing.T) {
	goRaw, err := os.ReadFile(filepath.Join("..", "..", "chief", "chief.go"))
	if err != nil {
		t.Fatalf("chief/chief.go is unreadable: %v", err)
	}
	goDecl := regexp.MustCompile(
		"(?s)var workflowHaltQuestionRE = regexp\\.MustCompile\\((.*?)\\)\n").
		FindStringSubmatch(string(goRaw))
	if goDecl == nil {
		t.Fatal("chief/chief.go ships no workflowHaltQuestionRE (CDT-871 AC2)")
	}
	var goPat strings.Builder
	for _, lit := range regexp.MustCompile("`([^`]*)`").FindAllStringSubmatch(goDecl[1], -1) {
		goPat.WriteString(lit[1])
	}
	jsDecl := regexp.MustCompile(`(?s)const HALT_QUESTION_RE =\s*/(.*?)/;`).
		FindStringSubmatch(webAsset(t, "halt-question.js"))
	if jsDecl == nil {
		t.Fatal("halt-question.js ships no HALT_QUESTION_RE reader (CDT-871 AC2)")
	}
	if goPat.String() != jsDecl[1] {
		t.Errorf("the two readers diverged: chief parses %q, the page parses %q (CDT-871 AC2)",
			goPat.String(), jsDecl[1])
	}
	for _, want := range []string{`bc=(\S+)`, `gate=(.*)`, `rationale=(.*)`} {
		if !strings.Contains(goPat.String(), want) {
			t.Errorf("the card question format lost %s (CDT-871 AC2)", want)
		}
	}
	// One reader per runtime: the board and the staged fold call it, and neither
	// ships a copy of the sentence.
	page := []struct {
		name, text, call string
	}{
		{"app.js", webAsset(t, "app.js"), `readHaltQuestion\(r\.halt\.detail\)`},
		{"conformance/fixture-view.js",
			webSourceFile(t, filepath.Join("conformance", "fixture-view.js")),
			`readHaltQuestion\(p\.detail\)`},
	}
	for _, src := range page {
		mustMatch(t, src.name, src.text, regexp.MustCompile(src.call))
		if strings.Contains(src.text, "the last autopilot card of ticket") {
			t.Errorf("%s carries its own copy of the halt question's format: the page's "+
				"one reader is halt-question.js (CDT-871 AC2)", src.name)
		}
	}
	// The page reads the served field, never the sentence.
	if !strings.Contains(webAsset(t, "app.js"), "h.blocking_condition") {
		t.Error("the card reads no halt.blocking_condition (CDT-871 AC2)")
	}
}

// CDT-763-F3 ruling T5: the head and the list pane are the artboard's
// geometry — the h1 at rail + 20 px (244 at the 224 px rail) and the list
// pane's border running the full page height.
func TestTheNeedsYouHeadAndPaneFillThePage(t *testing.T) {
	css := webAsset(t, "style.css")

	head := cssBlock(t, css, ".inbox-title-h")
	if !strings.Contains(head, "margin: 0;") {
		t.Error("the needs-you h1 keeps a left margin: the artboard's head reads at 244 px (T5)")
	}
	board := cssBlock(t, css, `body[data-view="triage"][data-screen="desktop"] #board`)
	for _, want := range []string{"display: flex", "flex-direction: column", "min-height: var(--view-fill)"} {
		if !strings.Contains(board, want) {
			t.Errorf("the home root lacks %s: the list pane's border stops at the content (T5)", want)
		}
	}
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
	// A token may name another token (`--btn: var(--accent)`, CDT-890 AC1's
	// one accent token). Resolve the chain so the census reads the colour the
	// browser paints; the bound keeps a self-reference from spinning.
	for name := range out {
		for hop := 0; hop < 6; hop++ {
			v := out[name]
			ref, ok := strings.CutPrefix(v, "var(")
			if !ok {
				break
			}
			if ref = strings.TrimSuffix(strings.TrimSpace(ref), ")"); !strings.HasPrefix(ref, "--") {
				break
			}
			next, ok := out[ref]
			if !ok {
				break
			}
			out[name] = next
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
// CDT-763-F2 (T15): one token set serves every screen, so the readability
// law is theme-wide: the ink pairs clear AA on the theme's own surfaces, in
// light and dark. The per-view palettes are gone — no scope re-declares the
// palette, so no per-scope pairing can drift.
func TestEachViewStaysReadableOnItsOwnPalette(t *testing.T) {
	css := webAsset(t, "style.css")
	root := cssPalette(t, css, ":root")
	dark := cssPalette(t, css, "body.dark")

	// The surfaces and inks the screens paint: the app, the sunk panels and
	// islands, the chip cards, the primary button, and the rail.
	pairs := [][2]string{
		{"--t1", "--app"},
		{"--t1", "--sunk"},
		{"--t1", "--chip"},
		{"--t2", "--app"},
		{"--t2", "--sunk"},
		{"--t2", "--chip"},
		{"--btn-t", "--btn"},
		// The output island is a pairing of its own — its ink on its surface,
		// in both themes.
		{"--out-ink", "--out-bg"},
	}
	const minContrast = 4.5

	check := func(what string, palette map[string]string) {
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
	}
	check("light", root)
	check("dark", cssPaletteMerge(root, dark))

	// The state text is grey in both themes (the icon is the coloured
	// element): the --st bridge names --t2's grey, never a state colour.
	for _, theme := range []struct{ name, block string }{{"light", ":root"}, {"dark", "body.dark"}} {
		palette := cssPalette(t, css, theme.block)
		for _, token := range []string{"--st-stalled", "--st-completed", "--st-stopped", "--st-waiting"} {
			if got := palette[token]; got != palette["--muted"] {
				t.Errorf("%s: %s is %q, want the state text grey %q (T17)",
					theme.name, token, got, palette["--muted"])
			}
		}
	}
}

// TestTheDisplayWordsAreTheArtboardsOwn pins CDT-763-C4, re-anchored by
// CDT-763-F2 (T25): the display-word authority is the chief-linear HTML
// sources (docs/mockups/chief-linear/) — the state-word table, the host
// words, the short ages, the journal prose, and the ban on raw internals at
// every render site. The words stand; the canvas artboards they once
// mirrored are guarded historical artifacts.
func TestTheDisplayWordsAreTheArtboardsOwn(t *testing.T) {
	js := webAsset(t, "app.js")
	for _, want := range []string{
		// CDT-763-F2 QA F7: the halt entries are the chief-linear state words
		// — no artboard prints "Halted" and no state cell prints a code.
		`pill: "stalled"`, `pill: "stopped"`,
		`triage: "Stalled"`, `triage: "Stopped"`, `triage: "Running"`, `triage: "Queued"`,
		`header: "Stalled"`, `header: "Stopped"`, `bar: "shipped"`,
		// The State column's cell is the artboard's word, spelled as
		// console.html:14-20 spells it (QA F7).
		`console: "Stalled"`, `console: "Stopped"`, `console: "Running"`,
		`console: "Queued"`, `console: "Completed"`,
		`kanban: "Stalled"`, `kanban: "Stopped"`,
		`full: "Claude Code"`, `title: "Claude"`, `mono: "claude"`,
		`full: "Grok"`, `mono: "grok"`, `mono: "omp"`,
		`padStart(2, "0")`,
		"token ${p.token}", "pid ${outcome.pid}", "× ${hb}",
		`"last session event"`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js ships no display word %s", want)
		}
	}
	for _, banned := range []string{
		"no host named", `"no time"`, "no workflow named",
		"halted:workflow_halt", "consolePayloadNote(ev.payload)",
		"BOARD_NO_HOST", "BOARD_NO_WORKFLOW",
		// The canvas colon words and the word they carried (QA F7). The halt
		// card's sentences (HALT_READINGS, workflowHaltReading) keep theirs:
		// they are prose the panes print, never a state cell.
		`"Halted · stalled"`, `"halted · stalled"`, `"halted · operator"`,
		`"halted:stalled"`, `"halted:operator"`,
	} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js renders the banned string %q", banned)
		}
	}
	for _, pin := range [][2]string{
		{`function refreshDecisionOutput`, `decodeTranscript\(line, tail\.host\)`},
		{`function loadBoardDrawerLog`, `decodeTranscript\(line, tail\.host\)`},
	} {
		start := strings.Index(js, pin[0])
		if start < 0 {
			t.Errorf("app.js ships no %s", pin[0])
			continue
		}
		end := start + 2000
		if end > len(js) {
			end = len(js)
		}
		if !regexp.MustCompile(pin[1]).MatchString(js[start:end]) {
			t.Errorf("%s does not decode transcript lines", pin[0])
		}
	}
	// The Console's own tail reader retired with the page (CDT-868 AC5).
	if strings.Contains(js, "loadConsoleTail") {
		t.Error("app.js keeps loadConsoleTail: the Console page is gone (CDT-868 AC5)")
	}
}

// TestTheTypeScaleCarriesTheRulingsTwoWeights pins CDT-763-F2 QA F7's weight
// ruling (PM adjudication, 2026-12-09): style.css ships two weights — 400 and
// 600 — and the migration is per selector, by what chief-linear renders. The
// F7 premise that the artboard's `.b` uses 500 is a dead shorthand: ui.css:70
// overrides `.grp`, `.col h4`, `.h3`, and `.b` to 400 after the fact and states
// `.b.p` at 600, so the artboards render two weights.
func TestTheTypeScaleCarriesTheRulingsTwoWeights(t *testing.T) {
	css := webAsset(t, "style.css")

	// CDT-890 AC1 re-keys the census to the token surface: every longhand and
	// every font: shorthand names a --w-* token, and the ramp resolves to the
	// three weights the type scale ships — 400, 500 (the meta line), 600. A
	// weight declared as a bare number outside the token blocks fails.
	for _, m := range cssDeclaredWeights(css) {
		if m != "400" && m != "500" && m != "600" {
			t.Errorf("style.css declares weight %q: AC1 states every weight through a --w-* token "+
				"and the ramp ships 400, 500, 600 (F7)", m)
		}
	}
	// Each face names one literal weight: an @font-face descriptor leaves var()
	// unresolved, so the faces stay literal and nothing synthesizes between them.
	face := regexp.MustCompile(`(?s)@font-face \{[^}]*font-family: "Inter";[^}]*font-weight: *([^;]+);`).
		FindAllStringSubmatch(css, -1)
	if len(face) != 2 {
		t.Fatalf("style.css ships %d Inter faces, want the two the ruling leaves", len(face))
	}
	if face[0][1] != "400" || face[1][1] != "600" {
		t.Errorf("the Inter faces declare %q and %q, want the literal 400 and 600: a descriptor "+
			"takes no custom property and the bold face synthesizes (F7, AC1)", face[0][1], face[1][1])
	}

	// The migration, selector by selector. Every rule that names the selector
	// states the ruling's weight and carries no other.
	rules := cssRulesNoComments(css)
	weights := cssWeightTokens(css)
	weight := regexp.MustCompile(`(?:font-weight: *|font: *(?:italic |normal )?)([0-9]{3}|var\(--w-[a-z0-9]+\))`)
	for _, want := range []struct{ selector, weight string }{
		// 700 → 600: the artboard's 600 words (header h1, .det h2, .lead,
		// .ph-h h1, needs question).
		// The disclosure head is in-system (CDT-763-F3 ruling T6): the head is
		// the system's own 13 px/400 row, the chevron is its marker.
		{"summary", "400"},
		{`body[data-view="summary"][data-screen="mobile"] [data-conf="mobile-head"]`, "600"},
		{".b.p", "600"},
		// 700 → 400: the mono carriers and the phone title (phone.html:18).
		{".kanban-column-head", "400"},
		{".kanban-column-count", "400"},
		{".phone-halt-title", "400"},
		{".phone-halt-age", "400"},
		{".phone-halt-state", "400"},
		{".today-count-w", "400"},
		{".today-count-n", "600"},
		// 500 → 400: the artboard's final overrides and the chips.
		{".board-grp", "400"},
		{".h3", "400"},
		{".why-label", "400"},
		{".premise-block h3", "400"},
		{".output-head h3", "400"},
		{".b", "400"},
		{".runs-chip", "400"},
		{".board-tab", "400"},
		{".kanban-why", "400"},
		// The chat pills are chat.html:15's `.b g` chips row, not the bubble's
		// `<b style="font-weight:600">` message title — the 400 bucket.
		{`body[data-view="chat"] .chat-pill`, "400"},
	} {
		hits, stated := 0, false
		for _, r := range rules {
			for _, sel := range strings.Split(r[0], ",") {
				if strings.TrimSpace(sel) != want.selector {
					continue
				}
				hits++
				for _, w := range weight.FindAllStringSubmatch(r[1], -1) {
					n := w[1]
					if tok, ok := weights[n]; ok {
						n = tok
					}
					if n == want.weight {
						stated = true
					} else {
						t.Errorf("%s states the %s weight: the ruling gives it %s (F7)",
							want.selector, n, want.weight)
					}
				}
			}
		}
		if hits == 0 {
			t.Errorf("style.css names no %s rule: the ruling's migration has no carrier", want.selector)
		}
		if hits > 0 && !stated {
			t.Errorf("%s states no %s weight (F7)", want.selector, want.weight)
		}
	}
}

// sameStringSlice compares two string slices element by element.
func sameStringSlice(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// --- CDT-763-C10: RunDetail lands board-exact ---------------------------

// CDT-763-C10 ruling J2: the pane heading prints the ticket title the journal
// names (detailOf's title fold, C3), and the run id stays in the crumb. The
// board's h1 sentence is a board-only literal (F8) and appears nowhere in the
// page; a run whose journal names no title keeps its key in the heading (T1) —
// the page never invents a title.
func TestTheDetailPaneHeadingPrintsTheJournaledTitle(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	if !strings.Contains(page, `<h2 id="detail-run" data-conf="detail-title">`) {
		t.Error(`index.html mounts the run detail heading with no data-conf="detail-title" marker`)
	}
	// The crumb is the key (detail.html's "Runs › CDT-671" head, CDT-763-F3
	// ruling T1): openDetail words it from the served row, and renderDetail
	// re-derives it from the detail document.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("detail-crumb"\)\.textContent = pickedKey`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("detail-crumb"\)\.textContent = runKey\(d\)`))
	// The heading prints the served title, with the key as its fallback —
	// including where the title IS the key and boardTitle empties it
	// (CDT-806 AC3: the head prints no id cell of its own).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("detail-run"\)\.textContent = runHeading\(d\)`))
	// CDT-763-F3 (the walker's T1 amendment): the slug never words the detail
	// head. The "Run id" prop is the page's one slug carrier, so a head that
	// reads d.run_id (the detail document) or runID (openDetail's argument)
	// prints the slug where the law reads the key.
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`\$\("detail-(?:run|crumb)"\)\.textContent = [^\n]*d\.run_id`),
		regexp.MustCompile(`\$\("detail-(?:run|crumb)"\)\.textContent = [^\n]*: runID\b`),
	} {
		if re.MatchString(js) {
			t.Errorf(`app.js words the detail head from the slug: %s`, re)
		}
	}
	// The board's h1 sentence is a board-only literal (J2, F8).
	for _, asset := range []struct{ name, text string }{{"app.js", js}, {"index.html", page}} {
		if strings.Contains(asset.text, "A run whose session never starts") {
			t.Errorf("%s carries the board's h1 literal (J2: it re-pins, it never lands)", asset.name)
		}
	}
}

// CDT-763-C10 ruling J3, re-cut by CDT-763-F2 (T14): the stint and the
// halt's retries are the detail det pane's props rows — read off the fields
// the detail API already serves (RunStatus.Stint rides the embedded status
// row; detailOf adds nothing), an absent fact leaving its row out (T5.2).
func TestTheDetailMetaWordsTheBoardComposition(t *testing.T) {
	js := webAsset(t, "app.js")
	facts := regexp.MustCompile(`(?s)function renderFacts\(d\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if facts == nil {
		t.Fatal("app.js ships no renderFacts")
	}
	for _, want := range []string{
		`pair(facts, "Stint", d.stint ? String(d.stint) : "")`,
		"pairIf(facts, \"Retries\", d.halt",
	} {
		if !strings.Contains(facts[1], want) {
			t.Errorf("the det props carry no %s (J3)", want)
		}
	}
	// J3's serving proof: stint is a field the detail API serves (the
	// embedded RunStatus), so the pane reads it and adds no new field.
	var d chief.RunDetail
	if err := json.Unmarshal([]byte(
		`{"run_id":"cdt-671-progress-signal","state":"halted:workflow_halt","stint":2}`),
		&d); err != nil {
		t.Fatalf("the detail document rejects the stint field: %v", err)
	}
	if d.Stint != 2 {
		t.Errorf("the detail document reads stint %d, want 2", d.Stint)
	}
}

// detailCdt671Events are the depicted run's journal rows, copied from the
// conformance fixture (web/conformance/fixture.json, seqs 17-29; the CDT-868
// fixture ladder shifts every seq at and above the insertion point by three): the
// milestone pairs, the three heartbeats, and the stalled halt the CDT-763-F2
// driver ruling R3 reclassified (the parked ship-gate halt depiction is
// superseded for this dataset — the fixture's halt_ruling provenance block
// records it).
const detailCdt671Events = `[
  {"seq":17,"ts":"2026-11-25T19:39:43Z","kind":"run_claimed","payload":{"owner":"node-agent-858212","token":1,"ticket":"CDT-671","workflow":"orchestrate","model":"tier-default"}},
  {"seq":18,"ts":"2026-11-25T19:39:43Z","kind":"side_effect","payload":{"effect":"ticket.title","intent":{"title":"Progress signal for silent runs"}}},
  {"seq":19,"ts":"2026-11-25T19:39:43Z","kind":"side_effect","payload":{"effect":"ticket.title","outcome":{"named":true},"intent_seq":15}},
  {"seq":20,"ts":"2026-11-25T19:39:43Z","kind":"side_effect","payload":{"effect":"agent.start","intent":{"command":"omp","args":["--mode","rpc"],"attempt":1}}},
  {"seq":21,"ts":"2026-11-25T19:39:43Z","kind":"side_effect","payload":{"effect":"agent.start","outcome":{"pid":2665430}}},
  {"seq":22,"ts":"2026-11-25T19:39:44Z","kind":"run_started","payload":{"stall_limit_s":108,"wallclock_cap_s":7200,"iteration_cap_s":24}},
  {"seq":23,"ts":"2026-11-25T19:39:44Z","kind":"stint_started","payload":{"stint":2}},
  {"seq":24,"ts":"2026-11-25T19:39:45Z","kind":"side_effect","payload":{"effect":"agent.premise","outcome":{"premise":"Progress signal","delivered":true}}},
  {"seq":25,"ts":"2026-11-25T19:40:00Z","kind":"heartbeat","payload":{}},
  {"seq":26,"ts":"2026-11-25T20:12:02Z","kind":"heartbeat","payload":{}},
  {"seq":27,"ts":"2026-11-25T20:44:18Z","kind":"run_progress","payload":{"out_time":"2026-11-25T20:44:18Z","chars":2048}},
  {"seq":28,"ts":"2026-11-25T20:44:30Z","kind":"heartbeat","payload":{}},
  {"seq":29,"ts":"2026-11-25T20:44:30Z","kind":"run_halted","payload":{"reason":"stalled","detail":"No session output for 108 seconds after go test ./chief/... finished. The stall limit is 108 s.","retry_budget":2,"retry_remaining":1}}
]`

// CDT-763-C10 ruling J5: the pane quotes the FIVE named milestones — claim,
// start, premise, output, halt — newest-wins per effect, the detailFold
// discipline (chief/detail.go). The newest-five raw slice is retired for
// this pane: over the depicted run it is heartbeat-heavy and scrolls the
// milestones out. Ban test: no pane row is a heartbeat kind, every pane note
// flows journalNote, and no raw payload bytes reach the pane's text.
func TestTheDetailJournalQuotesTheFiveMilestones(t *testing.T) {
	js := webAsset(t, "app.js")

	set := regexp.MustCompile(`const DETAIL_MILESTONES = \[([^\]]*)\]`).FindStringSubmatch(js)
	if set == nil {
		t.Fatal("app.js names no DETAIL_MILESTONES window")
	}
	want := []string{"run_claimed", "agent.start", "agent.premise", "run_progress", "run_halted"}
	for _, m := range want {
		if !strings.Contains(set[1], `"`+m+`"`) {
			t.Errorf("the pane quotes no %s milestone (J5)", m)
		}
	}
	if strings.Contains(set[1], "heartbeat") {
		t.Error(`the pane window quotes "heartbeat": heartbeat rows leave this pane (J5)`)
	}

	// The fold, mirrored: one row per effect, newest-wins, journal order.
	type paneEvent struct {
		Seq     int64  `json:"seq"`
		Kind    string `json:"kind"`
		Payload struct {
			Effect string `json:"effect"`
		} `json:"payload"`
	}
	var events []paneEvent
	if err := json.Unmarshal([]byte(detailCdt671Events), &events); err != nil {
		t.Fatalf("the milestone fixture is unreadable: %v", err)
	}
	quote := map[string]bool{}
	for _, m := range want {
		quote[m] = true
	}
	newest := map[string]int64{}
	for _, ev := range events {
		k := ev.Kind
		if ev.Kind == "side_effect" {
			k = ev.Payload.Effect
		}
		if quote[k] {
			newest[k] = ev.Seq
		}
	}
	if _, ok := newest["heartbeat"]; ok {
		t.Error(`a "heartbeat" row lands in the pane window (J5)`)
	}
	gotSeq := fmt.Sprint([]int64{newest["run_claimed"], newest["agent.start"],
		newest["agent.premise"], newest["run_progress"], newest["run_halted"]})
	if gotSeq != "[17 21 24 27 29]" {
		t.Errorf("the milestone window is %s, want [17 21 24 27 29]: the claim, the "+
			"start's outcome, the premise, the output, and the halt, newest-wins per effect", gotSeq)
	}

	// The shipped renderer: the window is the fold, the note is journalNote's
	// prose, and the raw slice is retired.
	render := regexp.MustCompile(`(?s)function renderEvents\(events\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if render == nil {
		t.Fatal("app.js ships no renderEvents renderer")
	}
	for _, want := range []string{"detailMilestones(events)", "journalNote(ev", "journalEventWord(ev)"} {
		if !strings.Contains(render[1], want) {
			t.Errorf("the pane draws no %s", want)
		}
	}
	for _, banned := range []string{
		"slice(-DETAIL_JOURNAL_ROWS)",
		`el("span", "note", raw)`,
		`el("strong", "kind", ev.kind)`,
		"note = JSON.stringify",
	} {
		if strings.Contains(render[1], banned) {
			t.Errorf("the pane pane text flows through %s: no raw payload, no heartbeat kind (J5, H7)", banned)
		}
	}
	if strings.Contains(js, "DETAIL_JOURNAL_ROWS") {
		t.Error("the newest-five raw slice constant is retired by the milestone window (J5)")
	}
}

// gateActionsLines are the shipped gate's verdict statements, pinned in order
// byte for byte (CDT-763-C10 ruling J4): the gate's verdict is authoritative
// (C9 I3, F6) and lands unchanged. CDT-870 AC7 moves the row's visibility rule
// — no verb is hidden, and every refused verb's reason lands as its title and
// in the row's visible reason line — and the pinned statements carry that. The
// template literal is split around the backtick because the pin is a Go string.
var gateActionsLines = []string{
	`  const state = detail ? gateState(detail) : "";`,
	`  for (const action of ACTIONS) {`,
	`    const btn = $(action.id);`,
	// An unsettled state disables every verb and names the row's own reason.
	`    if (!state) {`,
	`      btn.disabled = true;`,
	"      btn.title = NOT_SETTLED;",
	`      setVerbReason(action.verb, NOT_SETTLED);`,
	`      continue;`,
	`    }`,
	// SPEC-059 ### CDT-883 AC4: the park's verbs ride the pair parkedHaltRow
	// names — the workflow card's park and the parked question.
	`    const parked = parkedHaltRow(state, detail.halt);`,
	// CDT-763-F3 ruling T4: the stall reading rides next to the parked one,
	// and the verdict line reads all three branches.
	"    const stalledHalt = state === \"halted\"\n" +
		"      && (!detail.halt || detail.halt.reason === STALLED_HALT);",
	"    let allowed = action.from.includes(state)\n" +
		"      || (action.parkedHaltToo && parked)\n" +
		"      || (action.stalledHaltToo && stalledHalt);",
	`    if (allowed && action.exceptParkedHalt && parked) {`,
	`      allowed = false;`,
	`    }`,
	// CDT-870 AC7: the host's missing resume route is its own named reason,
	// and the verb stays in the row.
	`    const noRoute = allowed && action.needsResumeRoute && detail.resume_supported !== true;`,
	`    if (noRoute) {`,
	`      allowed = false;`,
	`    }`,
	// CDT-811 AC1: the spent retry budget rides the same verdict and lands as a
	// visible, disabled verb that names its reason — never a hidden one.
	`    const spentBudget = action.refusesSpentBudget && retryBudgetSpent(detail);`,
	`    if (allowed && spentBudget) {`,
	`      allowed = false;`,
	`    }`,
	`    btn.disabled = !allowed;`,
	"    btn.title = allowed ? \"\" : (noRoute ? NO_RESUME_ROUTE : (spentBudget ? NO_RETRIES_LEFT\n" +
		"      : " + "`${action.verb} is not valid from ${state}`));",
	`    setVerbReason(action.verb, btn.title);`,
	`  }`,
	// Answer is the pane's verb, never a gate verb, so the row's unsettled
	// reading names it beside the gate's four (CDT-870 AC7, CDT-813 AC3).
	`  if (!state) {`,
	`    $("action-answer").disabled = true;`,
	`    $("action-answer").title = NOT_SETTLED;`,
	`    setVerbReason(ANSWER, NOT_SETTLED);`,
	`  }`,
}

// CDT-763-C10 ruling J4, re-cut by CDT-870 AC7: every action-row verb is present
// and visible, and a verb the run cannot take is disabled with the gate's typed
// refusal as its title and as visible text in the row's own reason line. The
// gate table and gateActions are byte-for-byte pinned; each verb posts through
// the shared runAction call site only where the gate admits it.
func TestTheDetailPaneShowsTheRefusedResume(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	if !strings.Contains(page,
		"<button id=\"action-resume\" type=\"button\" class=\"b p\"\n          data-conf=\"detail-resume\">") {
		t.Error(`index.html mounts the Resume button with no data-conf="detail-resume" marker`)
	}
	// gateActions byte-for-byte: the pinned statements, in order, are the
	// whole function body.
	gate := regexp.MustCompile(`(?s)function gateActions\(detail\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if gate == nil {
		t.Fatal("app.js ships no gateActions verdict loop")
	}
	// The pin reads the statements; the gate's own commentary rides between
	// them and is not part of the verdict.
	gotLines := []string{}
	for _, line := range strings.Split(strings.TrimPrefix(gate[1], "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "//") {
			continue
		}
		gotLines = append(gotLines, line)
	}
	if got, want := strings.Join(gotLines, "\n"), strings.Join(gateActionsLines, "\n"); got != want {
		t.Errorf("gateActions moved from the shipped verdict loop:\n got %q\nwant %q", got, want)
	}

	// The detail-pane reading reads the verdict in the row itself: every verb
	// sits visible, a verb the run cannot take is disabled, and the gate's
	// typed refusal rides both the button's title and the row's reason line
	// (CDT-870 AC7 amends J4 — the visible-disabled reading stays, the hiding
	// retires).
	for _, want := range []string{
		"gateState", "btn.disabled = !allowed;",
		"`${action.verb} is not valid from ${state}`",
		"setVerbReason(action.verb, btn.title);",
	} {
		if !strings.Contains(gate[1], want) {
			t.Errorf("the refused-verb reading carries no %s (J4)", want)
		}
	}
	if strings.Contains(gate[1], "btn.hidden") {
		t.Error("gateActions hides a verb: AC7 keeps every verb visible")
	}
	// The Answer pane reads the row's verdict through the same reason seam and
	// never recomputes the gate's table.
	answer := regexp.MustCompile(`(?s)function renderDetailAnswer\(detail\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if answer == nil {
		t.Fatal("app.js ships no renderDetailAnswer pane reading (J4)")
	}
	for _, banned := range []string{"ACTIONS", "parked", "resume_supported"} {
		if strings.Contains(answer[1], banned) {
			t.Errorf("renderDetailAnswer recomputes %s: it reads the gate's verdict, never a second copy", banned)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDetail\(d\) \{.*gateActions\(d\);\s*\n\s*renderDetailAnswer\(d\);`))

	// The gate's verdicts, in Go over the served rows: the parked pick's
	// Resume is refused (the visible-disabled reading), a plain halt on a
	// host with a resume route admits it, and the admitted verb posts through
	// the shared runAction call site.
	gateRows := jsGateActions(t, js)
	labels := map[string]string{"resume": "Resume", "retry": "Retry", "stop": "Stop"}
	verdicts := func(r chief.RunDetail) []string {
		key := jsStateKey(r.State)
		parked := key == "halted" && r.Halt != nil && r.Halt.Reason == "workflow_halt"
		var out []string
		for _, a := range gateRows {
			allowed := containsString(a.from, key) || (a.parkedHaltToo && parked)
			if allowed && a.exceptParked && parked {
				allowed = false
			}
			if allowed && a.needsResumeRout && !r.ResumeSupported {
				allowed = false
			}
			if !allowed && a.verb == "resume" {
				out = append(out, "resume-refused: resume is not valid from "+key)
			} else if allowed {
				out = append(out, labels[a.verb])
			}
		}
		return out
	}
	parked := verdicts(chief.RunDetail{
		RunStatus: chief.RunStatus{
			RunID: "cdt-671-progress-signal", State: "halted:workflow_halt",
			Halt: &chief.HaltReport{Reason: "workflow_halt", Budget: 2, Remaining: 1},
		},
		ResumeSupported: true,
	})
	if !containsString(parked, "resume-refused: resume is not valid from halted") {
		t.Errorf("the parked pick's Resume verdict is %v, want the typed refusal (J4)", parked)
	}
	admitted := chief.RunDetail{
		RunStatus: chief.RunStatus{
			RunID: "cdt-691-progress-row", State: "halted:stalled",
			Halt: &chief.HaltReport{Reason: "stalled"},
		},
		ResumeSupported: true,
	}
	if !containsString(verdicts(admitted), "Resume") {
		t.Errorf("a plain halted run with a resume route admits no Resume: %v", verdicts(admitted))
	}
	// The admitted verb posts through the one call site.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"postJSON\\(`/v1/runs/\\$\\{encodeURIComponent\\(runID\\)\\}/\\$\\{action\\.verb\\}`"))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\(action\.id\)\.addEventListener\("click", \(\) => runAction\(action\)\)`))
}

// --- CDT-763-C11: Mobile lands board-exact --------------------------------

// CDT-763-C11 ruling K1: the phone head is the artboard's own — the static
// "Runs" label with the mobile-head marker, and the live needs badge with the
// need-badge marker (Mobile.html:21-24). The Calm day line and headline retire
// from the PHONE head only, so every wider page keeps the Calm head as shipped.
func TestThePhoneHeadCarriesThePageLabelAndTheLiveBadge(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The head's parts are built from the shell's table (CDT-867 Copy-extract):
	// read the page as the browser's DOM holds it.
	page = shellPageHTML(t, page, webAsset(t, "app.js"))

	head := regexp.MustCompile(`(?s)<header class="summary-head page-head" data-page-head="today">(.*?)<h1 class="page-title">Today</h1>`).
		FindStringSubmatch(page)
	if head == nil {
		t.Fatal(`index.html mounts no phone head inside the Summary head (K1)`)
	}
	if !strings.Contains(head[1], `data-conf="mobile-head">Today</h1>`) {
		t.Error(`the phone head carries no static data-conf="mobile-head" "Today" label (K1, CDT-872 AC4)`)
	}
	if !strings.Contains(head[1], `id="summary-mobile-badge" class="summary-mobile-badge" data-conf="need-badge"`) {
		t.Error(`the phone head badge carries no data-conf="need-badge" marker (K1)`)
	}
	// K2: the badge prints the live needs count through the shipped word
	// function — the board's "2 need you" figure re-pins, it never lands.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("summary-mobile-badge"\)\.textContent = mobileBadgeText\(needs\.length\)`))
	for _, banned := range []string{"2 need you", "1 run needs you"} {
		if strings.Contains(head[1], banned) {
			t.Errorf("the phone head badge carries the board literal %q: the live count prints (K2)", banned)
		}
	}
	// The swap rides the phone scope: the label and the badge are hidden by
	// default, and the Calm lead retires only under data-screen="mobile".
	base := cssBlock(t, css, ".summary-mobile-head, .summary-mobile-badge")
	if !strings.Contains(base, "display: none") {
		t.Error(`the phone head chrome is visible outside the phone scope (K1: desktop Calm moves)`)
	}
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-view="summary"\]\[data-screen="mobile"\] #summary-headline \{[^}]*display: none`))
	// CDT-763-F6 (driver item P2): the label is the artboard's 22 px semibold
	// (phone.html:2 .ph-h h1{font-size:22px;font-weight:600}), not the Calm-era
	// 30 px it shipped at.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-view="summary"\]\[data-screen="mobile"\] \[data-conf="mobile-head"\] \{[^}]*font-size: var\(--t-display\)[^}]*font-weight: var\(--w-600\)`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-view="summary"\]\[data-screen="mobile"\] \[data-conf="need-badge"\] \{[^}]*font-size: var\(--t-small\)[^}]*font-weight: var\(--w-600\)`))
	// The pill keeps the shipped badge surface: the board's red ink names no
	// shipped token (CDT-715-C2 r8), so it re-pins (K1) and lands nowhere.
	badge := cssBlock(t, css, `body[data-view="summary"][data-screen="mobile"] .summary-mobile-badge`)
	for _, want := range []string{"var(--badge-bg)", "var(--badge-ink)",
		"border-radius: var(--r-pill)", "padding: var(--s-1) var(--s-2)"} {
		if !strings.Contains(badge, want) {
			t.Errorf("the phone head badge lacks %s: the pill keeps the shipped badge surface (CDT-715-C2 r8)", want)
		}
	}
	// CDT-763-F6 (driver item P2): the pill carries the orange needs glyph —
	// the artboard draws the stall disc inside the chip (phone.html:13) — and
	// the glyph is the shipped STATE_ICON source, never a second copy of it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function mobileNeedsIcon\(\) \{.*iconNode\(STATE_ICON\.stalled\).*\}`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function mobileNeedsPill\(\) \{.*\$\("summary-mobile-badge"\).*mobileNeedsIcon\(\).*insertBefore`))
	// The glyph rides the artboard's chip: the 14 px glyph on the pill's 5 px
	// gap (phone.html:13, ui.css:47 .chip).
	pill := cssBlock(t, css, `body[data-view="summary"][data-screen="mobile"] .summary-mobile-badge`)
	if !strings.Contains(pill, "gap: var(--s-1)") {
		t.Error("the phone head pill carries no --s-1 gap: the chip spaces its glyph (F6 P2, AC1)")
	}
	glyph := cssBlock(t, css,
		`body[data-view="summary"][data-screen="mobile"] .summary-mobile-badge svg`)
	for _, want := range []string{"width: var(--l-14)", "height: var(--l-14)", "flex: none"} {
		if !strings.Contains(glyph, want) {
			t.Errorf("the phone head pill's glyph lacks %s: the glyph is the 14 px state icon (F6 P2)", want)
		}
	}
	// The served page carries the proof.
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	if !strings.Contains(geo, `"phone-head-is-the-page-label"`) {
		t.Error(`geometry.js pins no "phone-head-is-the-page-label" row: the served head is unpinned (F6 P2, CDT-872 AC4)`)
	}
	if !strings.Contains(geo, `"phone-head-pill-carries-the-needs-icon"`) {
		t.Error(`geometry.js pins no "phone-head-pill-carries-the-needs-icon" row: the served pill is unpinned (F6 P2)`)
	}
}

// CDT-763-F6 (driver item P1): the phone page IS the artboard's 390 x 844
// frame. The app fills the viewport edge to edge — the root pays the frame's
// own box with no margin — and nothing rides below the page: the page's footer
// line is desktop chrome the artboard never draws, so the phone scope takes it
// off the page. The shot's crop is the harness's half of the same law: the
// 390 x 844 frame sits at the capture's origin and crop-shot.sh cuts it.
func TestThePhonePageFillsTheFrame(t *testing.T) {
	css := webAsset(t, "style.css")
	frame := webSourceFile(t, filepath.Join("conformance", "frame-phone.html"))
	crop := webSourceFile(t, filepath.Join("conformance", "crop-shot.sh"))
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))

	root := cssBlock(t, css, `body[data-view="summary"][data-screen="mobile"] main`)
	for _, want := range []string{"width: var(--l-390)", "height: var(--l-844)", "margin: 0", "padding: 0"} {
		if !strings.Contains(root, want) {
			t.Errorf("the phone root lacks %s: the app must fill the frame edge to edge (F6 P1)", want)
		}
	}
	if regexp.MustCompile(`body\[data-view="summary"\]\[data-screen="mobile"\] main \{[^}]*margin: 0 auto`).MatchString(css) {
		t.Error("the phone root carries a centring margin: the page leaves a gutter (F6 P1)")
	}
	// The band below the page dies: the page's footer line is off the phone.
	foot := cssBlock(t, css, `body[data-view="summary"][data-screen="mobile"] > footer`)
	if !strings.Contains(foot, "display: none") {
		t.Error("the phone page keeps the footer band: the shot reads a page that runs past the frame (F6 P1)")
	}
	// The harness cuts the frame at the capture's origin: no centring box, and
	// the phone shot runs through crop-shot.sh at 390x844.
	if strings.Contains(frame, "justify-content:center") {
		t.Error("frame-phone.html centres the frame: the crop cannot find the page (F6 P1)")
	}
	if !strings.Contains(frame, "crop-shot.sh") || !strings.Contains(frame, "390 844") {
		t.Error("frame-phone.html names no 390 844 crop: the phone shot keeps the harness frame (F6 P1)")
	}
	// The crop script's defaults stay the desktop's; the phone passes its size.
	mustMatch(t, "crop-shot.sh", crop,
		regexp.MustCompile(`W=\$\{3:-1280\}\nH=\$\{4:-820\}`))
	// The served page carries the proof.
	if !strings.Contains(geo, `"phone-page-fills-the-frame"`) {
		t.Error(`geometry.js pins no "phone-page-fills-the-frame" row: the served page is unpinned (F6 P1)`)
	}
}

// CDT-763-C11 ruling K3, carried on CDT-872 AC5: the phone's halt card words
// the board's facts — the journaled title, the halt's own facts, the state
// reading, and the journal's age — and its verbs are the gate's own, read
// through surfaceVerbs. CDT-763-F6 (driver item P3) retired the phone's hero
// card (mobileTopCard); the phone home is the Needs-you artboard's card stack,
// so phoneHaltCard is that reading's only carrier. The board's hero why prose
// and its Resume/Stop pair stay board-only literals (F6, F8).
func TestThePhoneHaltCardWordsTheBoardFacts(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	// The retired hero's carriers are gone from every shipped asset.
	for _, asset := range []struct{ name, text string }{{"app.js", js}, {"style.css", css},
		{"index.html", page}} {
		for _, banned := range []string{"mobileTopCard", "mobile-top", "summary-card-meta"} {
			if strings.Contains(asset.text, banned) {
				t.Errorf("%s still names %s: the phone hero retired with the phone's "+
					"run list (F6 P3, CDT-872 AC5)", asset.name, banned)
			}
		}
	}

	card := regexp.MustCompile(`(?s)function phoneHaltCard\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no phoneHaltCard builder")
	}
	for _, want := range []string{
		`inboxTitle(r)`,
		`factLine([`,
		`fmtAgeShort(r.last_heartbeat_ts)`,
		`stateForm(r, "triage")`,
		`phoneHaltActions(r)`} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the phone halt card lost %s: the card words the board's facts (K3)", want)
		}
	}
	// The card's verbs are the gate's own, in the page's one order, and the
	// card posts nothing of its own.
	acts := regexp.MustCompile(`(?s)function phoneHaltActions\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if acts == nil {
		t.Fatal("app.js ships no phoneHaltActions builder")
	}
	for _, want := range []string{`surfaceVerbs(r)`, `BOARD_ACT_LABELS[a.verb]`,
		`MOBILE_ACT_CLASS[a.verb] || "b"`, `btn.dataset.verb = a.verb;`} {
		if !strings.Contains(acts[1], want) {
			t.Errorf("the card's verb row lost %s (K3, F6 P4)", want)
		}
	}
	for _, banned := range []string{"The session went quiet after a test run", "One retry is left."} {
		for _, asset := range []struct{ name, text string }{{"app.js", js}, {"index.html", page}} {
			if strings.Contains(asset.text, banned) {
				t.Errorf("%s carries the board's hero literal %q (K3: it re-pins, it never lands)", asset.name, banned)
			}
		}
	}
}

// CDT-872 AC4/AC5: the phone's Today page is the digest and the phone's home is
// the Needs-you card stack — the phone draws no runs rows of its own. The runs
// reading (runsMeta, the age, the state pill) belongs to the Runs page's rows
// and to the digest's rows; the retired phone card's carriers leave the sheet.
func TestThePhoneDrawsNoRunsRowsOfItsOwn(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	for _, asset := range []struct{ name, text string }{{"app.js", js},
		{"index.html", page}, {"style.css", css}} {
		for _, banned := range []string{"mobileRunCard", "mobile-run-card", "mobile-run-meta",
			"mobile-run-age", "mobile-run-id", "mobile-run-subject", "mobile-run-state",
			"summary-runlist"} {
			if strings.Contains(asset.text, banned) {
				t.Errorf("%s carries %s: the phone's own runs list retired with the "+
					"digest rebuild (CDT-872 AC2/AC4)", asset.name, banned)
			}
		}
	}
	// The runs page's row keeps the shared reading; the digest row carries the
	// age in its own cell, printed by the shared stamp reader.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function todayLine\(className, href, r, words, tag, at\) \{.*el\("span", "line-when", at \|\| ""\)`))
	// The board's card literals stay board-only.
	for _, banned := range []string{"TL review · 42m", "Shipped v2.2.4"} {
		for _, asset := range []struct{ name, text string }{{"app.js", js}, {"index.html", page}} {
			if strings.Contains(asset.text, banned) {
				t.Errorf("%s carries the board's card literal %q (K4: it re-pins, it never lands)", asset.name, banned)
			}
		}
	}
}

// CDT-763-F6 (driver item P3) retires ruling K5's chevron: the phone's row is
// the runs page's row, and the runs page draws no chevron. Nothing on the phone
// path carries the chrome.
func TestThePhoneRunCardCarriesNoChevron(t *testing.T) {
	for _, name := range []string{"app.js", "index.html", "style.css"} {
		text := webAsset(t, name)
		for _, banned := range []string{"mobileRunChevron", "mobile-run-chevron"} {
			if strings.Contains(text, banned) {
				t.Errorf("%s carries %s: the chevron retires with the phone card (F6 P3)",
					name, banned)
			}
		}
	}
}

// CDT-763-F3 (ruling T10) carried onto CDT-872 AC5: the phone's halt card leads
// with the system's state icon, not a grey disc, and its first line is the key
// cell over the title (the artboard's phone-needs.html row). The grey dot's
// rules, its --dot-* palette, and the retired phone card's carriers leave with
// it.
func TestThePhoneHaltCardWearsTheStateIconAndTheKey(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)

	card := regexp.MustCompile(`(?s)function phoneHaltCard\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no phoneHaltCard builder")
	}
	for _, want := range []string{
		`stateIconNode(r)`,
		`conf(icon, 'data-conf="run-status-dot"')`,
		`runLink("phone-halt-key mono", r.run_id)`,
		`runKey(r)`,
		`inboxTitle(r)`,
	} {
		if !strings.Contains(card[1], want) {
			t.Errorf("the phone halt card ships no %s: the row leads with the state "+
				"icon over the key (T10, CDT-872 AC5)", want)
		}
	}
	for _, banned := range []string{`el("span", "summary-run-dot")`, "mobile-run-id",
		"mobile-run-subject", "mobile-top-dot"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js ships %s: the grey disc and the retired phone card's "+
				"carriers are gone (T10)", banned)
		}
	}
	sel := `.phone-halt-top [data-conf="run-status-dot"]`
	for _, decl := range []string{"width: var(--l-14)", "height: var(--l-14)", "flex: none"} {
		if !cssRulesLastState(rules, sel, decl) {
			t.Errorf("%s ships no %s: the phone's icon is the artboard's 14 px glyph "+
				"(phone-needs.html, T10)", sel, decl)
		}
	}
	if cssRulesLastState(rules, sel, "background:") {
		t.Errorf("%s paints a background: the icon paints itself, no disc sits behind it (T10)", sel)
	}
	for _, dead := range []string{"--dot-stalled", "--dot-running", "--dot-new"} {
		if strings.Contains(css, dead) {
			t.Errorf("style.css still declares %s: the dot palette died with the grey dot (T10)", dead)
		}
	}
	if !cssRulesLastState(rules, `.phone-halt-key`, "color: var(--t2)") {
		t.Error("the card's key cell carries no id colour: the artboard draws the .t2 key (T10)")
	}
	// The served page carries the proof: the lane measures the icon, the key,
	// and the verb row on the phone's own 390 px frame.
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	for _, token := range []string{"phone-card-state-icon", "phone-card-key-then-title",
		"phone-card-verb-row"} {
		if !strings.Contains(geo, `"`+token+`"`) {
			t.Errorf("geometry.js pins no %q row: the served phone card is unpinned (T10, AC5)", token)
		}
	}
}

// CDT-872 AC5 retires the phone's hero card: the Needs-you page's head carries
// no run's glyph, so the hero's icon slot, its filler, and its grey disc leave
// every asset. The card's own icon law rides
// TestThePhoneHaltCardWearsTheStateIconAndTheKey.
func TestThePhoneHeroCarriesNoRunGlyph(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	for _, a := range []struct{ name, text string }{{"index.html", page}, {"style.css", css},
		{"app.js", js}} {
		for _, banned := range []string{"mobile-top-icon", "mobile-top-dot", "renderMobileTop",
			"mobileTopRun", "mobileTopActions", "mobile-top-actions"} {
			if strings.Contains(a.text, banned) {
				t.Errorf("%s still names %s: the phone hero is gone, so its glyph has "+
					"no mount and no filler (CDT-872 AC5)", a.name, banned)
			}
		}
	}
	// The card stack is the needs set alone: a run that asks nothing draws no
	// card, so the closed page carries no glyph at all.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderInbox\(rows\) \{.*const list = inboxRows\(rows\)\.filter\(waitsOnOperator\)`))
}

// CDT-763-C11 ruling K1's scope clause: the head swap is the phone's. The Calm
// headline, the day line, and the view verb keep their shipped rules, and the
// phone head shows nowhere else.
func TestThePhoneHeadSwapLeavesCalmAsShipped(t *testing.T) {
	css := webAsset(t, "style.css")
	page := webAsset(t, "index.html")

	// The Calm head keeps its own rule set: the day line and the headline stay
	// styled outside the phone scope.
	// The head's parts are built from the shell's table (CDT-867 Copy-extract):
	// read the page as the browser's DOM holds it.
	page = shellPageHTML(t, page, webAsset(t, "app.js"))

	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-view="summary"\] \.summary-when \{[^}]*font-size: var\(--t-body\)`))
	if regexp.MustCompile(`(?m)^\.summary-lead \{[^}]*display: none`).MatchString(css) {
		t.Error(`style.css hides .summary-lead in every scope: the Calm head moves (K1)`)
	}
	if regexp.MustCompile(`(?m)^\.summary-mobile-head[^,]*\{[^}]*display: block`).MatchString(css) {
		t.Error(`the phone head label shows outside the phone scope (K1)`)
	}
	// The Today header keeps the page header's verb in the head's flow, on the
	// shell's one words pair (CDT-867 AC2): "Run a ticket", shipped in the
	// markup and restamped by no paint.
	if !strings.Contains(page,
		`<button id="summary-run-ticket" type="button" class="b p" data-run-ticket-open`) {
		t.Error(`index.html no longer mounts the head's Run a ticket verb (K1, CDT-867 AC2)`)
	}
	// CDT-872 AC4/AC5 retires the phone's absolute verb band: the head keeps its
	// verb in the head's flow, and the phone's Run a ticket bar is the
	// Needs-you artboard's full-width fixed bar (#mobile-run-ticket).
	if strings.Contains(css, `body[data-view="summary"][data-screen="mobile"] #summary-run-ticket {`) {
		t.Error("style.css keeps the retired phone verb band")
	}
	bar := cssBlock(t, css, `body[data-screen="mobile"] #mobile-run-ticket`)
	for _, want := range []string{"position: fixed", "left: var(--icon)", "right: var(--icon)", "bottom: var(--s-3)"} {
		if !strings.Contains(bar, want) {
			t.Errorf("the phone's Run a ticket bar lacks %s: the artboard's bar is the "+
				"page's full-width foot (phone-needs.html, AC5)", want)
		}
	}
}

// --- CDT-763-C11 addendum: operator ruling K13 (option C2) ---------------

// CDT-763-C11 addendum ruling K13: at phone width there is no rail and no
// head-logo opener (the ruling replaces AC7's opener clause and voids K0). A
// CDT-872 AC4 (SPEC-056 ### CDT-872): at 390 px the rail IS the phone's
// navigation — ONE fixed bottom bar on every phone page (Needs you, Runs, Chat,
// Today) — and the shell's rail row carries the current-page mark, so the
// phone's glass menu button, its menu, its dot, and its current-mark system
// retire. The desktop rail keeps its own column.
func TestThePhoneRailIsTheOneBottomRail(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")
	js := webAsset(t, "app.js")
	rules := cssRulesNoComments(css)

	// The rail is the shell's own: four rows in the rail's order, each a
	// data-conf sidebar-link, with the current row carrying aria-current.
	nav := regexp.MustCompile(`(?s)<nav class="viewnav".*?</nav>`).FindString(page)
	if nav == "" {
		t.Fatal(`index.html mounts no .viewnav rail (CDT-867 AC1)`)
	}
	var ids []string
	for _, m := range regexp.MustCompile(`id="(nav-[a-z]+)"`).FindAllStringSubmatch(nav, -1) {
		ids = append(ids, m[1])
	}
	want := []string{"nav-triage", "nav-runs", "nav-chat", "nav-summary"}
	if len(ids) != len(want) {
		t.Fatalf("the rail carries the ids %v, want the four rows %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Errorf("the rail's %dth id is %q, want %q (the rail's row order)", i, ids[i], want[i])
		}
	}
	for _, label := range []string{">Needs you<", ">Runs<", ">Chat<", ">Today<"} {
		if !strings.Contains(nav, label) {
			t.Errorf("the rail prints no %s row (AC4)", label)
		}
	}
	if n := strings.Count(nav, `data-conf="sidebar-link"`); n != 4 {
		t.Errorf(`the rail marks %d rows with data-conf="sidebar-link", want 4 (AC4)`, n)
	}
	if !strings.Contains(nav, `aria-current="page"`) {
		t.Error(`the rail ships no aria-current="page" row: the current page is marked in the markup (AC4)`)
	}
	for _, dot := range []string{`id="nav-needs-dot"`, `id="nav-runs-dot"`} {
		if !strings.Contains(nav, dot) {
			t.Errorf("the rail drops its count dot %s (the live counts stay)", dot)
		}
	}
	// The retired glass menu leaves no carrier on any surface.
	for _, asset := range []struct{ name, text string }{{"index.html", page},
		{"style.css", css}, {"app.js", js}} {
		for _, banned := range []string{"mobile-nav", "mobileNav", "markMobileNavCurrent",
			"setMobileNav", "updateMobileNav"} {
			if strings.Contains(asset.text, banned) {
				t.Errorf("%s carries %s: the phone's glass menu retires with the bottom rail (AC4)",
					asset.name, banned)
			}
		}
	}

	// The rail is the page's foot: fixed, full width, at the fold, above the
	// page; the brand leaves; the rows ride one row across.
	foot := cssBlock(t, css, `body[data-screen="mobile"] > header`)
	for _, decl := range []string{"position: fixed", "left: 0", "right: 0", "bottom: 0",
		"z-index: 6", "background: var(--panel)"} {
		if !strings.Contains(foot, decl) {
			t.Errorf("the phone rail lacks %s: the rail is one fixed bar at the foot (AC4)", decl)
		}
	}
	if !cssRulesState(rules, `body[data-screen="mobile"] .brand`, "display: none") {
		t.Error("the phone rail keeps the brand block: the artboard's rail is four rows only (AC4)")
	}
	if !cssRulesState(rules, `body[data-screen="mobile"] .viewnav`, "flex-direction: row") {
		t.Error("the phone rail stacks its rows: the rail rides one row across the foot (AC4)")
	}
	if cssRulesLastState(rules, `body[data-screen="mobile"] .viewnav`, "display: none") {
		t.Error("the phone scope hides the rail: the rail IS the phone's navigation (AC4, voids K13)")
	}
	if cssRulesState(rules, `body[data-screen="desktop"] .viewnav`, "display: none") {
		t.Error("the desktop rail's nav rule hides the rail: the phone rule is keyed to the phone screen")
	}
	// The rail's rows pay the phone's tap floor and the mark is ink, not fill.
	if !cssRulesState(rules, `body[data-screen="mobile"] .viewnav button`, "min-height: var(--l-44)") {
		t.Error("the phone rail's rows pay no 44 px tap floor (AC4)")
	}
	mark := cssBlock(t, css, `body[data-screen="mobile"] .viewnav button[aria-current="page"]`)
	for _, decl := range []string{"background: transparent", "color: var(--t1)"} {
		if !strings.Contains(mark, decl) {
			t.Errorf("the rail's current row lacks %s: the mark is ink on the rail's own surface (AC4)", decl)
		}
	}
	// The Needs-you page foots clear the rail AND its full-width Run a ticket
	// bar, so the rail rides above the bar (phone-needs.html) and the bar above
	// the page.
	if !cssRulesState(rules, `body[data-screen="mobile"] main`, "padding-bottom: var(--l-64)") {
		t.Error("the phone page pays no rail reserve: the last card lands under the rail (AC4)")
	}
	if !cssRulesState(rules, `body[data-view="triage"][data-screen="mobile"] main`, "padding-bottom: var(--l-122)") {
		t.Error("the Needs-you page pays no bar reserve: the last card lands under the Run a ticket bar (AC5)")
	}
	if !cssRulesState(rules, `body[data-view="triage"][data-screen="mobile"] > header`, "bottom: var(--l-64)") {
		t.Error("the rail does not ride above the phone's Run a ticket bar (phone-needs.html, AC5)")
	}

	// The mark follows every view change through the rail's own table.
	show := regexp.MustCompile(`(?s)function showView\(view\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if show == nil {
		t.Fatal("app.js ships no showView switch")
	}
	for _, want := range []string{`const railRow = RAIL_ROW_ID[view] || "";`,
		`$(id).setAttribute("aria-current", "page");`,
		`$(id).removeAttribute("aria-current");`} {
		if !strings.Contains(show[1], want) {
			t.Errorf("showView lost %s: the rail row is the phone's one current-page mark (AC4)", want)
		}
	}
	// The served page carries the proof: the lane reads the rail's mark through
	// the page's own table (Copy-extract) and never ships a copy of it.
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	for _, token := range []string{"phone-rail-is-the-bottom-bar", "phone-rail-marks-the-page"} {
		if !strings.Contains(geo, `"`+token+`"`) {
			t.Errorf("geometry.js pins no %q row: the served phone rail is unpinned (AC4)", token)
		}
	}
	if !strings.Contains(geo, "window.RAIL_ROW_ID") {
		t.Error("geometry.js does not read the page's own RAIL_ROW_ID: the lane mirrors no copy of the rail's table (Copy-extract)")
	}
	if strings.Contains(geo, "const RAIL_ROW_ID = {") || strings.Contains(geo, "const RAIL_ROW = {") {
		t.Error("geometry.js ships its own rail table: the shell's shape ships once, in app.js")
	}
}

// CDT-763-F2 (T26): the phone's menu is chief-linear's grey-glass stack — a
// 236px, 14px-radius column that rises from the 48px FAB. Its items are Needs

// --- CDT-763-F1: the driver fix wave (the C13 verdict, round 1) ---------
// The C13 driver walked all ten screens against the boards and passed none.
// The pins below carry the shared items (S1-S5) the driver names for every
// desktop screen, and each pin cites its driver item.

// cssF1Block cuts the F1 region out of the sheet: the shared block and the
// per-screen block that follows it, bounded by the wave's markers. The F1
// colour literals are the wave's own, so the exemption is bounded to this
// region.
func cssF1Block(t *testing.T, css string) string {
	t.Helper()
	start := strings.Index(css, "/* --- CDT-763-F1:")
	if start < 0 {
		t.Fatal("style.css carries no CDT-763-F1 block")
	}
	end := strings.LastIndex(css, "/* --- end CDT-763-F1")
	if end < 0 {
		t.Fatal("the CDT-763-F1 block carries no end marker")
	}
	if end <= start {
		t.Fatal("the CDT-763-F1 end marker precedes its start")
	}
	return css[start:end]
}

// S1 (every desktop screen): the rail's foot is chief-linear's .foot row —
// the node-status line and ONE collapse control labelled "Collapse" sharing
// the row (_side.html: the .foot carries the node dot, the node words, and
// the panel icon at its right). The driver's stray pair ("‹ ›") is the
// collapse control drawing both chevrons at once, so the pair is stated on
// the glyph, where the row-glyph rule reaches both SVGs.
func TestTheRailFootCarriesOneCollapseControlUnderTheNodeLine(t *testing.T) {
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	if n := strings.Count(page, `<button id="sidebar-toggle"`); n != 1 {
		t.Errorf("index.html mounts %d #sidebar-toggle controls, want the rail's one control (F1 S1)", n)
	}
	toggle := regexp.MustCompile(`(?s)<button id="sidebar-toggle".*?</button>`).FindString(page)
	if toggle == "" {
		t.Fatal("index.html mounts no #sidebar-toggle")
	}
	if !strings.Contains(toggle, `<span class="nav-label">Collapse</span>`) {
		t.Error(`the collapse control carries no "Collapse" label (F1 S1 names the a2 foot's label)`)
	}
	if n := strings.Count(toggle, `class="nav-glyph"`); n != 1 {
		t.Errorf("the collapse control carries %d glyph slots, want one (F1 S1: one chevron control)", n)
	}
	// The foot's order is the artboard's: nav, then the foot row — the node
	// line inside it, the control at its right (T13/T14: .rail-foot wraps
	// both, the C5 E12 node reading inside).
	nav := strings.Index(page, `<nav class="viewnav"`)
	foot := strings.Index(page, `<div class="rail-foot">`)
	conn := strings.Index(page, `id="conn"`)
	btn := strings.Index(page, `<button id="sidebar-toggle"`)
	if !(nav >= 0 && foot > nav && conn > foot && btn > conn) {
		t.Error(`index.html does not order the rail as nav, foot row, node line, collapse control (F1 S1)`)
	}
	if !strings.Contains(page, `class="conn node-status"`) {
		t.Error(`the node line left the .node-status role: the rail's foot is the artboard's node line (F1 S1)`)
	}

	// The chevron pair is stated on the glyph.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`\.nav-glyph \.glyph-collapse \{ display: block; \}`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`\.nav-glyph \.glyph-expand \{ display: none; \}`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-rail="collapsed"\] \.nav-glyph \.glyph-collapse \{ display: none; \}`))
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`body\[data-rail="collapsed"\] \.nav-glyph \.glyph-expand \{ display: block; \}`))

	// The foot row pins to the rail's bottom: .rail-foot carries the artboard
	// foot's own margin-top auto, and the node line rides inside it.
	rules := cssRulesNoComments(css)
	if !cssRulesState(rules, ".rail-foot", "margin-top: auto") {
		t.Errorf(".rail-foot carries no margin-top: auto: the foot is unpinned and lands under the nav (F1 S1)")
	}
	// The node line rides the rail's flow: nothing parks it over the nav.
	if regexp.MustCompile(`\.node-status[^{]*\{[^}]*position: absolute`).MatchString(css) {
		t.Error("style.css parks .node-status absolutely: the node line rides the rail's flow (F1 S1)")
	}
}

// S2 (all screens): the brand row is chief-linear's .ws row on every desktop
// scope. One wordmark rule, stated on the shared rail, so seven screens
// cannot keep the base 1.5rem/700 wordmark while one wears the artboard's
// 13px/600 (ui.css: the 13px body base, .ws span 600, the 12px t3 version).
func TestTheBrandRowIsTheA2RowOnEveryDesktopScreen(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	// The rail is one shared header, so the row's rules are the unscoped base
	// — the desktop scope adds nothing (the F1 S2 size block retired with the
	// a2 artboard, T13).
	if !cssRulesState(rules, ".brand h1", "font-size: var(--t-body)") {
		t.Error("the brand row declares no --t-body wordmark: the logo size is per-scope, not shared (F1 S2)")
	}
	if !cssRulesState(rules, ".brand h1", "font-weight: var(--w-600)") {
		t.Error("the brand row declares no 600 wordmark (F1 S2, _side.html .ws span)")
	}
	if !cssRulesState(rules, ".brand-version", "font-size: var(--t-small)") {
		t.Error("the brand row declares no --t-small served version (F1 S2, _side.html .ws i)")
	}
	// Every rule that sizes the wordmark states the .ws size.
	for _, r := range rules {
		for _, sel := range strings.Split(r[0], ",") {
			sel = strings.TrimSpace(sel)
			if !strings.HasSuffix(sel, ".brand h1") {
				continue
			}
			m := regexp.MustCompile(`font-size: *([^;]+);`).FindStringSubmatch(r[1])
			if m == nil {
				continue
			}
			if m[1] != "var(--t-body)" {
				t.Errorf("%s sizes the wordmark at %s: the rail sizes it --t-body on every scope (F1 S2)", sel, m[1])
			}
		}
	}
}

// S3 (every desktop screen): the rail ships no theme control. The command
// palette's theme verb (ruling E2) is the page's only switch, so the rail's
// "Dark" row leaves the markup, the sheet, and the wiring.
func TestTheRailCarriesNoThemeControl(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	for name, text := range map[string]string{"index.html": page, "style.css": css, "app.js": js} {
		if strings.Contains(text, "theme-toggle") {
			t.Errorf("%s still names theme-toggle: the rail's theme verb retires (F1 S3)", name)
		}
		for _, lit := range []string{"theme-label", "theme-glyph"} {
			if strings.Contains(text, lit) {
				t.Errorf("%s still names %s: the rail's theme verb retires (F1 S3)", name, lit)
			}
		}
	}
	// The theme itself stays, driven by one persisted verb and the boot read.
	// CDT-869 AC9: the verb's surface is the Run a ticket dialog's footer — the
	// overlay that owns the switch is the one the shell's verbs open.
	mustMatch(t, "app.js", js, regexp.MustCompile(`(?s)function rtToggleTheme\(\) \{`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtToggleTheme\(\) \{.*?applyTheme\(dark\);\s*rememberTheme\(dark\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("rt-theme"\)\.addEventListener\("click", \(\) => rtToggleTheme\(\)\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`applyTheme\(storedTheme\(\)\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function applyTheme\(dark\) \{[^}]*document\.body\.classList\.toggle\("dark", dark\)[^}]*\}`))
}

// S4 (every desktop screen), as amended by CDT-763-F2 (T15 — the canvas
// tints died in the tokens commit): the active nav row is the theme's own
// hover wash under the page's ink, on every screen, in both themes.
func TestTheActiveNavLinkWearsItsScopeTint(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	light := `body[data-screen="desktop"] .viewnav button[aria-current="page"]`
	if cssRulesState(rules, light, "background-color: #EEF0FB") ||
		cssRulesState(rules, light, "background-color: #1B2337") {
		t.Error("the rail's active row carries a canvas tint: the tints died in the tokens commit (T15)")
	}
	// The base active row reads the theme's wash.
	if !cssRulesState(rules, `.viewnav button[aria-current="page"]`, "background: var(--hover)") {
		t.Error("the rail's active row carries no hover wash (chief-linear nav a.on)")
	}
	if !cssRulesState(rules, `.viewnav button[aria-current="page"]`, "color: var(--t1)") {
		t.Error("the active row paints the muted ink: the row's ink is the page's own (chief-linear a.on)")
	}
}

// S5 (the row titles), as amended by CDT-763-F3 ruling T1: the id prints once
// because the row prints the KEY in its own cell and the SUBJECT in its own,
// and the subject leaves only where the whole string IS the key (case-folded).
// stripIdPrefix's prefix-eat is retired — the artboard words the journaled H1
// verbatim ("CDT-600 dogfood" under the CDT-600 key, runs.html:3, needs.html:8,
// today.html). The dedup is one helper, subjectOf, that every subject reader
// reads — and it builds no pattern from a run field.
func TestASubjectThatIsItsKeyPrintsTheIdOnce(t *testing.T) {
	js := webAsset(t, "app.js")

	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function subjectOf\(r\) \{.*?const key = runKey\(r\);.*?`+
			`firstLine\(r\.title\);.*?`+
			`s && s\.toLowerCase\(\) === key\.toLowerCase\(\) \? "" : s`))
	// The row's bound is all runSubject adds over that one dedup.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runSubject\(r\) \{.*?clip\(subjectOf\(r\), ROW_TITLE_CHARS\)`))
	for _, name := range []string{"boardTitle", "kanbanTitle"} {
		mustMatch(t, "app.js", js, regexp.MustCompile(
			`(?s)function `+name+`\(r\) \{.*?runSubject\(r\)`))
	}
	// The dialog's suggestion rows carry the store's own title, verbatim: the
	// subject dedup is a run-surface law, and a store item is no run
	// (CDT-869 AC3).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function rtSuggestRow\(t, index\) \{.*?el\("span", "rt-opt-title", t\.title\)`))
	// The prefix-eat is gone from every surface: no reader leaves the app.js
	// a leading id to chew on.
	if strings.Contains(js, "stripIdPrefix") {
		t.Error("app.js still carries stripIdPrefix: ruling T1 words the H1 verbatim")
	}
	// The key is never read as a pattern: the dedup builds no regular
	// expression from a run field.
	if regexp.MustCompile(`(?:subjectOf|runSubject)[\s\S]{0,240}new RegExp`).MatchString(js) {
		t.Error("the title dedup builds a pattern from the key: the compare is a folded whole string")
	}
}

// CDT-806 AC3: a run whose ticket resolves to no title anywhere shows its key
// exactly once. The board row's subject cell is empty where the subject would
// repeat the key — the kanban card's rule (kanbanTitle) — its tooltip carries
// the deduped subject, and the two surfaces that print no key cell of their own
// (the board drawer head, the run detail head) keep the key as their name.
func TestTheBoardRowPrintsTheKeyOnce(t *testing.T) {
	js := webAsset(t, "app.js")

	title := regexp.MustCompile(`(?s)function boardTitle\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if title == nil {
		t.Fatal("app.js ships no boardTitle rule")
	}
	if !strings.Contains(title[1], "runSubject(r)") {
		t.Errorf("the board subject reads no runSubject dedup: %s", title[1])
	}
	if strings.Contains(title[1], "|| runKey(r)") {
		t.Errorf("the board subject cell falls back to the key, so the row prints it twice: %s", title[1])
	}

	row := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if row == nil {
		t.Fatal("app.js ships no boardRow renderer")
	}
	if !strings.Contains(row[1], `title.title = clip(boardSubjectFull(r), 240);`) {
		t.Error("the board row's tooltip carries the raw title: it repeats the key")
	}
	full := regexp.MustCompile(`(?s)function boardSubjectFull\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if full == nil {
		t.Fatal("app.js ships no boardSubjectFull rule")
	}
	if !strings.Contains(full[1], "subjectOf(r)") {
		t.Error("the board tooltip's subject reads no subjectOf dedup")
	}

	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("board-drawer-title"\)\.textContent = r \? runHeading\(r\) : "—"`))
	// The key fallback these two heads share is one helper (SPEC-003
	// copy-extract, CDT-806 QA round 1): the subject cell, and the key behind it.
	heading := regexp.MustCompile(`(?s)function runHeading\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if heading == nil {
		t.Fatal("app.js ships no runHeading rule")
	}
	if !strings.Contains(heading[1], "boardTitle(r) || runKey(r)") {
		t.Errorf("the head's name is not the subject cell with the key behind it: %s", heading[1])
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("detail-run"\)\.textContent = runHeading\(d\)`))
}

// F1 token discipline: the wave's colour literals are its own, so the exemption
// is bounded — each literal may appear only inside the F1 region, and the
// Mobile board's banned values (CDT-715-C2 r8) stay out of the sheet.
// CDT-763-F2 (T26): the F1 colour blocks and this bounded-literal test die in
// the tokens commit — greys-only removes the amber/teal/accent families, and
// the colour law is the chief-linear token set's (one set, five icon colours).

// --- CDT-763-F1: the driver's per-screen fixes ---------------------------
// The pins below carry the per-screen items of the round-1 driver verdict, and
// each pin cites its driver item.

// Driver item RunDetail, re-cut by CDT-763-F2 (T14): the activity row is the
// artboard's — the time's 44 px t3 cell over the row's words. The canvas dot
// retired with the artboard's own rows; the milestone names itself in the
// row's kind word (journalKind), and no canvas colour paints on it.
func TestTheDetailJournalDotNamesItsMilestone(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The activity rows carry no dot: the artboard's rows are time + words.
	if strings.Contains(js, `el("span", "dot")`) {
		t.Error(`app.js renders an activity dot: the artboard's rows are time + words (T14)`)
	}
	for _, sel := range []string{`.events .dot[data-kind="run_claimed"]`,
		`.events .dot[data-kind="agent.premise"]`, `.events .dot[data-kind="run_halted"]`} {
		if regexp.MustCompile(`(?s)` + regexp.QuoteMeta(sel) + ` \{[^}]*#[0-9A-Fa-f]`).MatchString(css) {
			t.Errorf("the sheet paints a canvas colour on %s: greys only (T26)", sel)
		}
	}
	// The steer bar follows the theme: no canvas dark island, the note lands
	// on the theme's own field.
	if strings.Contains(css, "#0F131C") {
		t.Error("the steer bar keeps the canvas dark island: the output island follows the theme (T15)")
	}
}

// Driver item RunDetail: the session header's silence clock words the last
// output's age (RunDetail.html:60) on a session the journal still calls
// running, and a session with no last-output time carries no clock.
func TestTheSessionHeaderWordsItsSilence(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("output-silent"\)\.hidden = silent === "";.*\$\("output-silent"\)\.textContent = silent;`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)const lastOut = progressTS\.get\(d\.run_id\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		"const silent = stateKey\\(d\\.state\\) === \"running\" && lastOut\\n\\s*\\? `silent \\$\\{fmtAgeShort\\(lastOut\\)\\}`"))
	// The clock is the last output's age and nothing else: no invented
	// fraction, no stall sentence in its place.
	if strings.Contains(js, `"stalled — the session waits on the operator"`) {
		t.Error("the stall sentence returned to the session header: the header's clock is the last output's age")
	}
}

// Driver item Calm: the running card's stripe is the artboard's moving fill
// (Calm.html:46). The shared keyframes start the fill outside the track, so a
// frame sampled at the start showed an empty bar; the Calm fill now travels
// inside its track. The indeterminate rule stands (C6 F3) — the stripe claims
// no number, and the Kanban stripe keeps its own keyframes (the register's
// D-4 reading stands there).
// Driver item Calm, as amended by CDT-763-F2 (T14 — the C9 stripe retired
// with the canvas): the artboard's working card is the subject over the six
// static stage segments, so no summary progress rule and no calm keyframes
// ship; the Kanban stripe keeps its own keyframes.
func TestTheCalmStripeTravelsInsideItsTrack(t *testing.T) {
	css := webAsset(t, "style.css")
	for _, sel := range []string{`body[data-view="summary"] .summary-card-progress`,
		`body[data-view="summary"] .summary-card-progress-fill`} {
		if regexp.MustCompile(`(?m)^\Q` + sel + `\E \{`).MatchString(css) {
			t.Errorf("style.css ships %s: the C9 stripe retired with the canvas (T14)", sel)
		}
	}
	if strings.Contains(css, "calm-progress-stripe") {
		t.Error("style.css ships the calm stripe keyframes: the artboard's bar is six static segments (T14)")
	}
	// The Kanban stripe retired with the canvas (T14): the artboard's card
	// prints no track, so no stripe keyframes ship at all.
	if strings.Contains(css, "kanban-progress-stripe") {
		t.Error("style.css ships the kanban stripe keyframes: the artboard's card prints no track (T14)")
	}
}

// Driver item Calm, as amended by CDT-763-F2 (T14 — the canvas type died):
// the working card is the artboard's row over its stage bar, so no strip rule
// rides the first card, and the chip is the artboard's row — no separator
// span, so the pair reads id, title, state word, age.
func TestTheCalmPanelKeepsItsHeadlineClean(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	if cssRulesState(rules, "body[data-view=\"summary\"] .summary-working h2",
		"font-family: var(--serif)") {
		t.Error(`"Working now" wears var(--serif): the canvas serif died in the tokens commit (T26)`)
	}
	if cssRulesState(rules, ".summary-working .summary-card",
		"border-top: 1px solid") {
		t.Error("the first working card pays a strip rule: the artboard's box frames the rows (T14)")
	}
	if strings.Contains(css, ".summary-chip span") {
		t.Error("style.css styles the chip's separator span: the artboard's row prints id, title, state, age (T14)")
	}
}

// Driver item Triage (ruling T4): "Why it halted" is ONE plain sentence built
// from haltReading's prose plus the board's retry count. The raw halt.detail
// field leaves the page, so its internals print nowhere in the block: the
// ban below is the pin. The halt's age rides the header row's right edge.
func TestTheHaltWhyIsOnePlainSentence(t *testing.T) {
	js := webAsset(t, "app.js")
	why := regexp.MustCompile(`(?s)function decisionWhy\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if why == nil {
		t.Fatal("app.js ships no decisionWhy")
	}
	if strings.Contains(why[1], "r.halt.detail") {
		t.Error("decisionWhy appends the raw halt.detail: the driver's item Triage retires it (ruling T4)")
	}
	for _, banned := range []string{"bc=", "gate=", "rationale="} {
		if strings.Contains(why[1], banned) {
			t.Errorf("the decision-why body carries the raw internal field %q: the block is the halt's plain-language prose", banned)
		}
	}
	if !strings.Contains(why[1], "haltWhy(r)") || !strings.Contains(why[1], "retry_remaining") {
		t.Error("decisionWhy words no halt reading, or leaves the board's retry count out")
	}
	// The phone's halt card words the halt's own facts on one clipped line, and
	// a halt that names no fact prints no line at all (AC5).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function phoneHaltCard\(r\) \{.*const why = factLine\(\[.*if \(why\) card\.appendChild\(el\("p", "phone-halt-why", why\)\);`))

	css := webAsset(t, "style.css")
	if !cssRulesState(cssRulesNoComments(css), "body[data-view=\"triage\"] #decision-age",
		"margin-left: auto") {
		t.Error("the halt's age does not ride the header row's right edge")
	}
}

// CDT-763-F2 (driver items R3/R5, rulings L1.10/L2.2/T5.4/T5.5): the three
// readings the driver failed never print on the conformance dataset. The pin
// is the fixture itself: the R3 stall reclassification removes the parked
// depiction (no workflow_halt row — the gate-question template never fires,
// so "the ship gate asks" prints nowhere), the R5 re-word removes the
// spawn-slot reading's host suffix (the old literal is not in the shipped
// source), and every run the needs-you set answers is hosted (the "no
// resume route" tag has no row to land on — T5.5).
func TestTheConformanceDatasetPrintsNoFailedReading(t *testing.T) {
	js := webAsset(t, "app.js")

	// "Waiting · spawn slot on claude" — the R5 re-word retires the literal
	// and the host suffix with it; the reading is the card meta line's own.
	for _, banned := range []string{
		"Waiting · spawn slot on claude", "Waiting · spawn slot",
	} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js carries the retired spawn-slot reading %q (CDT-763-F2 R5: the reading is %q)",
				banned, "waiting for a slot · autopilot auto")
		}
	}

	// The dataset's halts: the fixture's run_halted rows name no
	// workflow_halt — the parked depiction is gone, so the gate-question
	// template ("The <gate> gate asks: …") never fires and the driver's
	// banned reading prints nowhere. The template's code path stays (L1.3:
	// J4's mechanism re-arms when a parked halt is depicted again).
	fx := conformanceFixtureEvents(t)
	for _, ev := range fx {
		if ev.Kind == "run_halted" {
			var p struct {
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				t.Fatalf("the fixture halt row %d is unreadable: %v", ev.Seq, err)
			}
			if p.Reason == "workflow_halt" {
				t.Error("the conformance fixture depicts a parked workflow halt: the dataset carries the stall reading the driver ruled (R3), so the gate-question reading has no row")
			}
		}
	}

	// "no resume route" — the tag fires only on a run the pane answers with
	// no resume route; every needs-you run the fixture depicts is hosted, so
	// resume_supported serves true (T5.5: the tag's code path stays for
	// unhosted runs).
	for _, ev := range fx {
		if ev.Kind != "side_effect" {
			continue
		}
		var p struct {
			Effect string `json:"effect"`
			Intent *struct {
				Command string `json:"command"`
				Runner  string `json:"runner"`
			} `json:"intent"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			t.Fatalf("the fixture side_effect row %d is unreadable: %v", ev.Seq, err)
		}
		if p.Effect != "agent.start" || p.Intent == nil {
			// The outcome rows close the pair (the pid); the intent rows are
			// the ones that name the host (the fixture-view's own fold).
			continue
		}
		if p.Intent.Command == "" && p.Intent.Runner != "native" {
			t.Errorf("the fixture start row carries no host command and no native runner: the run answers no resume route (T5.5)")
		}
	}
}

// conformanceFixtureEvent is one row of the conformance fixture's journal
// window, decoded loosely: the lane's own rows, read by their kind.
type conformanceFixtureEvent struct {
	Seq     int64           `json:"seq"`
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

// conformanceFixtureEvents reads the conformance fixture's events. The file
// is the dataset the staged page serves; the pins above read the depicted
// halts and starts, never a second copy.
func conformanceFixtureEvents(t *testing.T) []conformanceFixtureEvent {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("web", "conformance", "fixture.json"))
	if err != nil {
		t.Fatalf("the conformance fixture is unreadable: %v", err)
	}
	var doc struct {
		Events []conformanceFixtureEvent `json:"events"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("the conformance fixture is not the journal shape: %v", err)
	}
	if len(doc.Events) == 0 {
		t.Fatal("the conformance fixture carries no events")
	}
	return doc.Events
}

// Driver item Console: the journal row is four columns with a gap, so its
// cells read as seq, clock, kind, and note.
// CDT-763-F2 (chief-linear console.html): the journal row is the artboard's
// three columns — clock, kind, note — the seq cell retired with the canvas.
func TestTheRunJournalRowKeepsItsColumns(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	// CDT-868 AC5 retires the Console's journal window; the run page's journal
	// row keeps the same law: the clock, the event word, and the note are three
	// gapped cells, never a run-together line.
	selector := ".events li"
	if !cssRulesState(rules, selector, "display: flex") {
		t.Errorf("the cascade names no row rule for %s", selector)
	}
	if !cssRulesState(rules, selector, "gap: var(--s-2)") {
		t.Error("the journal row carries no gap: the cells run together")
	}
	if !strings.Contains(cssBlock(t, css, ".events .ts"), "width: var(--l-64)") {
		t.Error("the journal clock keeps no fixed column: the event word shifts row to row")
	}
	if strings.Contains(css, `body[data-view="console"]`) {
		t.Error(`style.css still scopes body[data-view="console"]: the Console page is removed (CDT-868 AC5)`)
	}
}

// Driver item Console, as amended by CDT-763-F2 (T15 — the console follows
// the theme): the "ok" status dot is the system's own green (--ok, ui.css's
// theme-stable state colour) in both themes.
func TestTheNodeStatusDotIsGreenForUp(t *testing.T) {
	css := webAsset(t, "style.css")
	root := cssBlock(t, css, ":root")
	if !strings.Contains(root, "--ok:#30a46c") {
		t.Error("the token set carries no --ok: the up dot's green is the chief-linear state colour")
	}
	rules := cssRulesNoComments(css)
	// CDT-868 AC5: the console's bar dot retires with the bar; the rail foot's
	// node dot wears the same token.
	if !cssRulesState(rules, `.conn[data-state="live"] .dot`, "background: var(--ok)") {
		t.Error(`the node line's "up" dot no longer wears the system's green`)
	}
	if strings.Contains(css, ".console-dot") {
		t.Error("style.css styles .console-dot: the bar's dot retired with the bar (CDT-868 AC5)")
	}
}

// Driver item Console, as re-skinned by CDT-763-F2 (chief-linear console.html):
// the grouping row rides the board head — the artboard carries "Group by
// ticket" on the head's right edge — and the disclosure row rides the picked
// pane's head, inside the fold.
func TestTheRunsHeadCarriesItsFilterRowAndVerbs(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	// CDT-868 AC1: the Runs page's ONE head carries the filter row and the
	// verbs on the artboard's 44 px board head.
	bar := cssBlock(t, css, `.runs-head`)
	for _, want := range []string{"display: flex", "height: var(--head-h)",
		"border-bottom: 1px solid var(--line)"} {
		if !strings.Contains(bar, want) {
			t.Errorf("the Runs head lacks %s: the header is the design system's 48 px row", want)
		}
	}
	for _, banned := range []string{".console-details-row", ".console-bar",
		".console-toggles", ".console-journal", ".console-picked", ".console-tail"} {
		if strings.Contains(css, banned) {
			t.Errorf("the sheet styles %s: the Console page's rules are removed (CDT-868 AC5)", banned)
		}
	}
	_ = rules
}

// Driver item Kanban: the card's top line stays one line, and a run with no
// host wears no host chip.
func TestTheKanbanCardTopStaysOneLine(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	if !cssRulesState(rules, `body[data-view="runs"][data-runs-mode="board"] .kanban-card-top`, "flex-wrap: nowrap") {
		t.Error("the card's top line may wrap: the driver saw an id split across two lines")
	}
	if !strings.Contains(cssBlock(t, css, ".kanban-ticket"), "text-overflow: ellipsis") {
		t.Error("the ticket cell wraps instead of truncating")
	}
	js := webAsset(t, "app.js")
	card := regexp.MustCompile(`(?s)function kanbanCard\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no kanbanCard")
	}
	if !strings.Contains(card[1], `if (r.host) top.appendChild(el("span", "kanban-host"`) {
		t.Error(`the host chip returns for a hostless run: a queued card wears no "—" chip`)
	}
	meta := regexp.MustCompile(`(?s)function kanbanMeta\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if meta == nil || !strings.Contains(meta[1], "if (r.last_heartbeat_ts) facts.push") {
		t.Error(`the card's fact line ages a run with no heartbeat: the line ends in "· —"`)
	}
}

// Driver item Timeline, as amended by CDT-763-F2 (T26 — the amber trio died
// in the tokens commit; the bar's surface is the theme's own grey): the chart
// fits its frame, the axis rules run the chart's whole height, and a narrow
// bar keeps its label.
func TestTheHaltedBarWearsTheBoardsAmber(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	// Greys only: the canvas amber tokens are gone from the sheet, and the
	// picked pane's badge retired with the canvas pane (T14).
	for _, lit := range []string{"#FEF0C7", "#F7C66B", "#7A4A06"} {
		if strings.Contains(css, lit) {
			t.Errorf("style.css still carries the canvas amber %s: greys only (CDT-763-F2 T26)", lit)
		}
	}
	if strings.Contains(css, "timeline-pane-state") {
		t.Error("style.css styles the pane's badge: the picked pane retired with the canvas (T14)")
	}
	if !cssRulesState(rules, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-frame`, "overflow-x: visible") {
		t.Error("the timeline frame scrolls sideways: the chart leaves its frame")
	}
	if !cssRulesState(rules, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-grid`, "min-width: 0") {
		t.Error("the timeline grid keeps a 900 px floor: the frame clips a bar at its right edge")
	}
	if !cssRulesState(rules, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-track`,
		"background-image: var(--timeline-grid, none)") {
		t.Error("the lane tracks carry no tick rules: the grid lines stop inside the axis")
	}
	// CDT-763-F4 (ruling T16): the plot clips, and a word that does not fit its
	// bar moves outside it — so no word paints past the plot's edge. The strip
	// and the bar keep the shipped clip (the ellipsis, never a hard cut), and
	// the view's `overflow: visible` + `text-overflow: clip` override is gone.
	if strings.Contains(css, "text-overflow: clip") {
		t.Error("style.css keeps the hard-cut clip: a narrow bar's word is cut by the plot's edge (T16)")
	}
	for _, sel := range []string{`body[data-view="runs"][data-runs-mode="timeline"] .timeline-strip`,
		`body[data-view="runs"][data-runs-mode="timeline"] .timeline-bar`} {
		if strings.Contains(css, sel+" {") || strings.Contains(css, sel+",") {
			t.Errorf("style.css still scopes %s: the plot clips its own words (T16)", sel)
		}
	}
	for _, want := range []string{"overflow: hidden", "text-overflow: ellipsis"} {
		if !strings.Contains(cssBlock(t, css, ".timeline-bar"), want) {
			t.Errorf("the bar label lost %s: the last resort is an ellipsis with the tooltip (T16)", want)
		}
	}
}

// CDT-763-F4 (ruling T16): the painted plot is the track. The tick rules paint
// at the artboard's column boundaries — the first boundary IS the plot's left
// rule — the axis label reads left-aligned inside its own column, and a bar
// narrower than its state word prints the word OUTSIDE the bar with the whole
// word as the bar's tooltip.
func TestTheTimelinePlotContainsItsOwnPaint(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The rules ride the boundaries i / TIMELINE_TICKS: the grid's first rule
	// lands on the track's own left edge and the last inside its right edge.
	for _, want := range []string{
		`for (let i = 0; i < TIMELINE_TICKS; i++) {`,
		`const at = win.start + ((win.end - win.start) * i) / TIMELINE_TICKS;`,
		`tick.style.left = (i / TIMELINE_TICKS) * 100 + "%";`} {
		if !strings.Contains(js, want) {
			t.Errorf("the tick loop lost %s: the painted plot leaves both ends unpainted (T16)", want)
		}
	}
	if strings.Contains(js, "TIMELINE_TICKS + 1") {
		t.Error("the tick loop paints between the columns: the plot's ends stay unpainted (T16)")
	}
	// The label is the artboard's column label: left-aligned on its rule, so a
	// label never hangs out of the plot at the left.
	tick := cssBlock(t, css, ".timeline-tick")
	if !strings.Contains(tick, "transform: translateY(-50%)") {
		t.Error("the axis label is not the column's left-aligned label (T16, timeline.html:11-16)")
	}
	if strings.Contains(tick, "translate(-50%") {
		t.Error("the axis label is centred on its rule: the first label leaves the plot's left edge (T16)")
	}
	// The labels live inside the plot, so the plot clips them (timeline.html:10
	// wraps the columns in overflow:hidden) — a crowded phone plot never
	// widens the page.
	if !cssRulesState(cssRulesNoComments(css),
		`body[data-view="runs"][data-runs-mode="timeline"] .timeline-ticks`, "overflow: hidden") {
		t.Error("the axis cells carry no clip: a crowded plot scrolls the page sideways (T16)")
	}
	// The word a bar cannot hold rides beside the bar, on the bar's own type.
	word := cssBlock(t, css, ".timeline-word")
	for _, want := range []string{"position: absolute", "font-size: var(--t-small)",
		"font-weight: var(--w-400)", "white-space: nowrap", "var(--t2)"} {
		if !strings.Contains(word, want) {
			t.Errorf("the .timeline-word rule lost %s: the outside word is not the bar's own type (T16)", want)
		}
	}
	// The label pass is the renderer's own last step, and the bar keeps the
	// whole word as its tooltip.
	pass := regexp.MustCompile(`(?s)function timelinePlaceWords\(lanesEl\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if pass == nil {
		t.Fatal("app.js ships no timelinePlaceWords label pass")
	}
	for _, want := range []string{`el("span", "timeline-word", word)`,
		"strip.title = word", "label.remove()", ".scrollWidth <= strip.clientWidth"} {
		if !strings.Contains(pass[1], want) {
			t.Errorf("the label pass lost %s: the narrow bar cuts its word (T16)", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTimeline\(rows\) \{.*lanes\.appendChild\(timelineLane\(.*timelinePlaceWords\(lanes\);`))
	if strings.Contains(js, `el("span", "timeline-word", word)`) &&
		!strings.Contains(pass[1], "roomRight") {
		t.Error("the label pass picks no side: the outside word can leave the plot (T16)")
	}
}

// The lane's rules ride the same percentages the axis labels, from the one
// tick loop — the page never draws a second grid.
func TestTheTimelineRulesRideTheAxisTicks(t *testing.T) {
	js := webAsset(t, "app.js")
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)for \(let i = 0; i < TIMELINE_TICKS; i\+\+\) \{.*ruleAt\.push\(tick\.style\.left \+ " 0"\).*lanes\.style\.setProperty\("--timeline-grid-at", ruleAt\.join\(", "\)\);`))
}

// Driver item ChatFirst, as amended by CDT-763-F2 (T18): the composer is the
// artboard's one line (its own box) with Send inside it as the page's primary,
// the run picker a compact chip, and the quick actions at the artboard's 500.
func TestTheChatComposerIsOneLineWithItsSend(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	if !cssRulesState(rules, `body[data-view="chat"] .chat-entry`, "flex-wrap: nowrap") {
		t.Error("the composer may wrap: Send leaves the box the artboard draws it inside")
	}
	// CDT-763-F3 ruling T8 retires the picker and its chip: the entry draws no
	// select box at all.
	if strings.Contains(css, ".chat-run-chip") {
		t.Error("style.css styles the retired run chip: the composer is the field and Send (T8)")
	}
	if strings.Contains(css, ".chat-entry select") {
		t.Error("style.css keeps the composer select rules (T8)")
	}
	// The pills are the artboard's .b.g chips: the page's own verb word —
	// 400 12px (ui.css:70 overrides the draft 500; F7) — with the line2
	// hairline the artboard paints on the ghosts.
	if !cssRulesState(rules, ".b", "font: var(--w-400) var(--t-small)") {
		t.Error("the quick actions lose the .b verb type: the pills are the design system's .b.g chips")
	}
	if !cssRulesState(rules, `body[data-view="chat"] .chat-pill`, "border-color: var(--line-subtle)") {
		t.Error("the quick actions lose the design system's subtle hairline")
	}
}

// Driver item Main, as amended by CDT-763-F2 (T18): the primary verb is the
// neutral primary — the dark (light theme) / light (dark theme) button — and
// the per-view blue overrides died in the tokens commit.
func TestTheBoardPrimaryVerbIsTheNeutralPrimary(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	for _, decl := range []string{"background: var(--btn)", "color: var(--btn-t)",
		"border-color: var(--btn)"} {
		if !cssRulesState(rules, "button.primary", decl) {
			t.Errorf("the primary verb carries no %s (chief-linear .b.p, T18)", decl)
		}
	}
	// The per-view primary overrides are gone: no scope re-paints the verb.
	for _, scope := range []string{`body[data-view="runs"][data-runs-mode="board"] button.primary`,
		`body[data-view="chat"] button.primary`} {
		if cssRulesState(rules, scope, "background: var(--accent)") {
			t.Errorf("%s still paints the accent: the per-view blue died (T18)", scope)
		}
	}
}

// Driver item Palette, as amended by CDT-763-F2 (T15) and carried onto the
// dialog (CDT-869 AC10): the selected row is the theme's own hover wash under
// the row's own ink, in both themes (chief-linear .pr.on).
func TestTheDialogSelectedRowIsDark(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	if !cssRulesLastState(rules, ".rt-active", "background: var(--hover)") {
		t.Error("the selected dialog row keeps the canvas panel: the row is the hover wash (chief-linear palette.html)")
	}
	if !cssRulesLastState(rules, "body.dark .rt-active", "background: var(--hover)") {
		t.Error("the selected dialog row carries no dark wash: the selection is half-themed (AC10)")
	}
	// The row's ink rides the row's own rule; the phone's 44 px tap-target list
	// names the row for its height alone, so the ink is read as the cascade
	// reads a property (the shipped .palette-option rule carried both).
	if ink, ok := cssRulesLastPropState(rules, ".rt-opt", "color"); !ok || ink != "var(--t1)" {
		t.Errorf("the dialog's rows carry no ink of their scope: the last color is %q", ink)
	}
}

// Driver item Palette, carried to the dialog (CDT-869 AC1): the scrim
// out-ranks every shipped stacking site, so it paints over the rail. The rail
// rides 6 (the desktop rail rule) and the phone's glass menu 8; the scrim
// rides 60.
func TestTheScrimOutRanksTheShippedStacks(t *testing.T) {
	css := webAsset(t, "style.css")
	rules := cssRulesNoComments(css)
	sites := map[string]string{
		`body[data-screen="desktop"] > header`: "6",
		`body[data-screen="mobile"] > header`:  "6",
	}
	scrim := ""
	for _, r := range rules {
		for _, sel := range strings.Split(r[0], ",") {
			if strings.TrimSpace(sel) == ".rt-backdrop" {
				m := regexp.MustCompile(`z-index: (\d+)`).FindStringSubmatch(r[1])
				if m != nil {
					scrim = m[1]
				}
			}
		}
	}
	if scrim == "" {
		t.Fatal("style.css states no z-index for .rt-backdrop")
	}
	scrimN, err := strconv.Atoi(scrim)
	if err != nil {
		t.Fatalf("the scrim's z-index %q is not a number", scrim)
	}
	for selector, want := range sites {
		found := ""
		for _, r := range rules {
			for _, sel := range strings.Split(r[0], ",") {
				if strings.TrimSpace(sel) == selector {
					m := regexp.MustCompile(`z-index: (\d+)`).FindStringSubmatch(r[1])
					if m != nil {
						found = m[1]
					}
				}
			}
		}
		if found != want {
			t.Errorf("%s rides z-index %s, the sheet's history says %s: the scrim's ordering pin needs both numbers",
				selector, want, found)
			continue
		}
		stack, err := strconv.Atoi(found)
		if err != nil {
			t.Fatalf("%s z-index %q is not a number", selector, found)
		}
		if scrimN <= stack {
			t.Errorf("the scrim (z-index %d) no longer out-ranks %s (z-index %d)", scrimN, selector, stack)
		}
	}
}

// --- CDT-763-F3 ruling T6: the runs det pane and the run page -------------

// T6 (driver item RUNS "props label/value list one per row", runs.html:25):
// the props grid is the row — pair() lands the label cell and the value cell
// as the grid's own children. The wrapper box dropped both into the 96 px
// label column, which is how the served page read "Hostomp".
func TestTheDetPropsGridPrintsOneLabelAndOneValuePerFact(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	pair := regexp.MustCompile(`(?s)function pair\(list, label, value, cls\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if pair == nil {
		t.Fatal("app.js ships no pair() fact row")
	}
	for _, want := range []string{
		`list.appendChild(el("dt", "", label))`,
		`list.appendChild(el("dd", cls || "", String(value)))`,
	} {
		if !strings.Contains(pair[1], want) {
			t.Errorf("pair() appends no %s: the props grid reads one label and one "+
				"value per row (T6)", want)
		}
	}
	if strings.Contains(pair[1], `el("div")`) {
		t.Error(`pair() wraps the row in a box: the grid puts both cells in the label column (T6)`)
	}
	// The hide-when-empty law stands (T5.2): a fact the record does not carry
	// leaves both cells out.
	if !strings.Contains(pair[1], `if (value === "" || value === undefined || value === null) return null;`) {
		t.Error("pair() lost its hide-when-empty guard (T5.2)")
	}

	// The Status row's value is a value cell too: the pane's label/value count
	// is the grid's, and the geometry row reads every cell.
	mustMatch(t, "app.js", js, regexp.MustCompile(`el\("dd", "board-det-status"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(`el\("dd", "detail-status"\)`))

	// The Run-options list wears the same law: the label column and the value
	// column, no wrapper card.
	if strings.Contains(css, `.fields div {`) {
		t.Error("style.css keeps the .fields wrapper rule: the list has no wrapper (T6)")
	}
	if !strings.Contains(cssBlock(t, css, ".fields"), "grid-template-columns: var(--l-96) minmax(0, 1fr)") {
		t.Error(".fields ships no label/value grid (T6)")
	}
	// The shared muted-label rule must not out-rank the in-system label size.
	if strings.Contains(css, `.meta dt, .fields dt {`) {
		t.Error("the .fields label rule rides the .meta rule: the label keeps its 13 px size (T6)")
	}
}

// T6 (driver item RUNS "actions Resume/Retry/Stop-run-ghost"): the det pane's
// verb row is the artboard's order and the artboard's words. The pane invents
// no verb and renames no gate: CHOICES keeps its own labels, the pane wears
// its own stop word. CDT-763-F4 (ruling T13) retires the pane's private
// BOARD_ACT_ORDER into the page's one order reader, gateOrder.
func TestTheDetPaneActsRowIsTheArtboards(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := boardRulesFor(t, js)

	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const BOARD_ACT_LABELS = \{ stop: "Stop run" \}`))
	acts := regexp.MustCompile(`(?s)function boardDrawerActions\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if acts == nil {
		t.Fatal("app.js ships no boardDrawerActions")
	}
	for _, want := range []string{
		"surfaceVerbs(r)",
		"BOARD_ACT_LABELS[a.verb] || (c ? c.label : a.verb)",
		`if (isFillVerb(a.verb)) btn.classList.add("p")`,
		`if (a.verb === "stop") btn.classList.add("g")`,
	} {
		if !strings.Contains(acts[1], want) {
			t.Errorf("the det pane's verb row carries no %s (T6)", want)
		}
	}
	// The gate's own order never reaches the pane, and the pane adds no verb
	// of its own: the composer's send button retired with it (T6).
	for _, banned := range []string{"board-steer-send", `"Send steer"`, `setAttribute("form"`} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js ships %s: the det pane's verb row is the gate's verbs alone (T6)", banned)
		}
	}
	// CHOICES keeps its own words: the pane's stop label is the pane's.
	if got := rules.labels["stop"]; got == "Stop run" {
		t.Error("CHOICES renamed the stop verb: the label is per-surface (T6)")
	}

	// The served reading: the fixture's verbs, in the pane's order, wearing
	// the pane's words.
	want := map[string][]string{
		// SPEC-054 AC7: the live run's pane carries Suspend ahead of its stop
		// word, in the gate's order.
		"cdt-672-web-ui-v2": {"Suspend", "Stop run"},
		"cdt-671-progress-row": {
			// SPEC-045 ### CDT-809 AC3: the gate halt's pane leads with Answer.
			// SPEC-045 ### CDT-811 AC1 drops Retry: the halt's 0-of-0 budget
			// refuses it, so the pane draws no verb the budget refuses.
			"Answer", "Stop run",
		},
		"cdt-674-readable-output": {"Retry"},
		// The operator-stopped run admits idempotent Stop beside its budget-
		// gated Retry (CDT-920 AC6).
		"cdt-690-web-ui-v2": {"Retry", "Stop run"},
		"cdt-688-docs-sync": nil,
	}
	for _, b := range readBoard(t, rules, summaryFixtureRows(t)) {
		expect, pinned := want[b.row.RunID]
		if !pinned {
			continue
		}
		if got := boardDrawerVerbs(rules, b); strings.Join(got, ",") != strings.Join(expect, ",") {
			t.Errorf("the %s row's pane verbs are %v, want %v (the artboard's order, T6)",
				b.row.RunID, got, expect)
		}
	}
}

// CDT-763-F4 (ruling L9/T13, driver item G6): one action order and one name set
// on every surface. The order is the run's own admitted verbs read in the
// CHOICES priority — Resume, Retry, then Stop LAST — through the page's one
// reader, gateOrder. The gate table stays the only verdict of what a run may do;
// this reads it, it never widens it. The runs det pane's own BOARD_ACT_ORDER
// retires into it, the Today card's primary is the first constructive verb (the
// stalled card lost its Resume to the gate's array order), the chat halt card
// inserts its fixed extra slot before the stop word, and the Console's acts row,
// the pane, and the phone card read the same order.
func TestTheGateVerbsRideOneOrderOnEverySurface(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	rules := boardRulesFor(t, js)

	// One reader, ranked by the CHOICES index, stable behind the three.
	order := regexp.MustCompile(`(?s)function gateOrder\(allowed\) \{(.*?)\n\}\n`).
		FindStringSubmatch(js)
	if order == nil {
		t.Fatal("app.js ships no gateOrder(allowed) reader for the G6 verb order")
	}
	for _, want := range []string{"CHOICES.findIndex",
		// The ascending comparator is the order: a reversed rank puts Stop
		// first on every surface, so the bytes are pinned, not just the shape.
		"allowed.slice().sort((a, b) => rank(a.verb) - rank(b.verb))"} {
		if !strings.Contains(order[1], want) {
			t.Errorf("gateOrder carries no %s: the order is not read off CHOICES (L9)", want)
		}
	}
	// The pane's private order retires into the reader, and the phone card's
	// fill-by-position retires with it (ruling N4 folded): the class follows
	// the verb.
	for _, banned := range []string{"const BOARD_ACT_ORDER", "function boardActOrder",
		`i === 0 ? " p" : ""`, "MOBILE_TOP_ACTIONS", "function mobileTopActions",
		"function mobileRunActions"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js ships %s: the verb order is the one reader (T13)", banned)
		}
	}
	// The surfaces that draw a primary verb all read the page's one verb row,
	// surfaceVerbs (SPEC-045 ### CDT-809 AC3), which is gateOrder over the
	// gate's verdict with the pane's Answer card in front of a gate halt.
	for _, want := range []string{
		`(?s)function boardDrawerActions\(r\) \{.*surfaceVerbs\(r\)`,
		`(?s)function noticeCard\(r\) \{.*surfaceVerbs\(r\)`,
		// CDT-872 AC5: the phone's Needs-you card is the phone's verb surface —
		// it draws every verb the halt allows, in this same order.
		`(?s)function phoneHaltActions\(r\) \{.*surfaceVerbs\(r\)`,
		`(?s)function surfaceVerbs\(r\) \{.*gateOrder\(allowedActionsFor\(r\)\).*` +
			`isGateHalt\(r\) \? \[\{ verb: ANSWER \}, \.\.\.allowed\] : allowed`,
	} {
		mustMatch(t, "app.js", js, regexp.MustCompile(want))
	}
	// The Console row retired with its page (CDT-868 AC5) and the palette's
	// action group with the overlay (CDT-869 AC9): five surfaces draw gate
	// verbs and every one reads the page's one verb row — the count is the ban
	// on a sixth surface with its own verb order.
	if n := strings.Count(js, "surfaceVerbs(r)"); n != 4 {
		t.Errorf("the page reads the gate's verbs in %d places, want the one row read by "+
			"its three surfaces (SPEC-045 ### CDT-809 AC3, CDT-868 AC5, CDT-872 AC5)", n)
	}
	// The card's primary slot is constructive: Stop never takes the fill (L9,
	// G5). The map that words the phone's slots names the ghost for Stop and
	// gives the fill to nothing destructive.
	verbmap := regexp.MustCompile(`(?s)const MOBILE_ACT_CLASS = \{([^}]*)\};`).
		FindStringSubmatch(js)
	if verbmap == nil || strings.Contains(verbmap[1], `stop: "b p"`) {
		t.Error("the phone's verb map gives Stop the fill: the destructive verb " +
			"never takes the primary slot (L9, G5)")
	}
	// The phone card's look follows the verb: the constructive verbs fill —
	// Resume, and Answer, the gate halt's card (SPEC-045 ### CDT-809 AC3) —
	// every other verb is bordered like the desktop pane's, stop keeps the ghost.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const MOBILE_ACT_CLASS = \{ resume: "b p", answer: "b p", stop: "b g" \};`))
	mobile := regexp.MustCompile(`(?s)function phoneHaltActions\(r\) \{(.*?)\n\}\n`).
		FindStringSubmatch(js)
	if mobile == nil || !strings.Contains(mobile[1], `MOBILE_ACT_CLASS[a.verb] || "b"`) {
		t.Error("the phone card words its verb class from the slot, not the verb (T13/T19)")
	}

	// The served reading: one order on every surface, over the shipped dataset.
	const outputSlot = "Show session output"
	// AC5: the phone's halt card draws the whole verb row the gate allows, so
	// the card's row is the order itself — no pair cap and no second order.
	cards, panes, rails, phones := 0, 0, 0, 0
	for _, b := range readBoard(t, rules, summaryFixtureRows(t)) {
		verbs := surfaceVerbOrder(rules, b)
		if len(verbs) == 0 {
			continue
		}
		// Stop is the last verb the gate admits, so it is the last verb drawn
		// on every surface that draws it (L9's order tuple).
		for i, v := range verbs[:len(verbs)-1] {
			if v == "stop" {
				t.Errorf("%s: the gate's verbs reach a surface in the gate's order — "+
					"stop sits at %d of %d (L9)", b.row.RunID, i, len(verbs))
			}
		}
		// The runs det pane: the order, wearing the pane's stop word.
		panes++
		if pane := boardDrawerVerbs(rules, b); len(pane) > 1 && pane[len(pane)-1] != "Stop run" {
			t.Errorf("the %s pane's last verb is %q, want the pane's \"Stop run\" (L9)",
				b.row.RunID, pane[len(pane)-1])
		}
		// The chat halt card: the order, the fixed slot before stop, the
		// surface's stop word, and Stop run LAST.
		chat := chatCardVerbs(rules, b)
		rails++
		if len(chat) > 1 && chat[len(chat)-1] != "Stop run" {
			t.Errorf("the %s chat card's last verb is %q, want \"Stop run\" last (T18)",
				b.row.RunID, chat[len(chat)-1])
		}
		for i, w := range chat {
			if w != outputSlot {
				continue
			}
			// The fixed slot rides the run's own verbs: it sits directly before
			// the surface's stop word, which is the row's last verb, so the slot
			// is never last itself. A gate that admits no constructive verb
			// leaves the slot beside the stop word alone (ruling L9).
			if i+1 >= len(chat) || chat[i+1] != "Stop run" {
				t.Errorf("the %s chat card's %q sits at %d of %v: the fixed slot sits "+
					"before the stop word, which is last (T18)",
					b.row.RunID, outputSlot, i, chat)
			}
			cards++
		}
		// The Console's acts row: the same order, the artboard's own stop word.
		console := consoleVerbLabels(rules, b)
		if len(console) > 1 && console[len(console)-1] != "Stop" {
			t.Errorf("the %s Console row's last verb is %q, want the artboard's \"Stop\" (T13)",
				b.row.RunID, console[len(console)-1])
		}
		// The phone card: the whole verb row in the same order (AC5).
		phone := gateVerbLabels(rules, verbs)
		phones++
		if len(phone) > 1 && phone[0] == "Stop" {
			t.Errorf("the %s phone card leads with %v: the order is resume, retry, stop (T13)",
				b.row.RunID, phone)
		}
	}
	if panes < 4 || rails < 1 || phones < 4 {
		t.Fatalf("the order pins nothing: %d panes, %d chat cards, %d phone cards read",
			panes, rails, phones)
	}
	if cards == 0 {
		t.Error("no chat card on the shipped dataset carries a stop verb: the slot pins nothing")
	}

	// One name set (driver item RUN DETAIL): the detail head says "Retry".
	if strings.Contains(page, "Retry from scratch") {
		t.Error(`index.html ships "Retry from scratch": the detail head wears the one name set (T15)`)
	}
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<button id="action-retry" type="button" class="b">Retry</button>`))
	// The gate's own words stay: the pane's stop word is per-surface, never a
	// rename of the CHOICES label.
	if got := rules.labels["stop"]; got == "Stop run" {
		t.Error("CHOICES renamed the stop verb: the surface word is not the gate's (L9)")
	}
	if got := rules.actLabels["stop"]; got != "Stop run" {
		t.Errorf("the pane's stop word is %q, want \"Stop run\" (L9)", got)
	}
}

// gateVerbLabels words one verb list with the gate's own labels.
func gateVerbLabels(rules boardRules, verbs []string) []string {
	out := make([]string, 0, len(verbs))
	for _, v := range verbs {
		if l, ok := rules.labels[v]; ok {
			out = append(out, l)
		} else {
			out = append(out, v)
		}
	}
	return out
}

// chatCardVerbs is app.js's noticeCard verb row: the gate's verbs in the G6
// order, the fixed "Show session output" slot before the surface's stop word
// (CDT-763-F4 ruling L9/T18), and the Answer card in front of a gate halt
// (SPEC-045 ### CDT-809 AC3).
func chatCardVerbs(rules boardRules, b inboxReading) []string {
	var out []string
	for _, v := range surfaceVerbOrder(rules, b) {
		if v != "stop" {
			out = append(out, rules.labels[v])
			continue
		}
		// The fixed slot sits between the constructive verbs and stop (T18).
		out = append(out, "Show session output", rules.actLabels["stop"])
	}
	return out
}

// consoleVerbLabels is app.js's consolePickedHead verb row: the run's surface
// verbs in the G6 order — Answer in front of a gate halt (SPEC-045 ### CDT-809
// AC3) — wearing the gate's own labels; the Console keeps the artboard's
// "Stop" (chief-linear console.html, CDT-763-F4 ruling L9).
func consoleVerbLabels(rules boardRules, b inboxReading) []string {
	return gateVerbLabels(rules, surfaceVerbOrder(rules, b))
}

// T6 (driver item RUNS "dropping Open the full run page"): the pane answers a
// row click, and the page link retires with the button that drew it.
func TestTheDetPaneShipsNoLinkToTheFullRunPage(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	for _, asset := range []struct{ name, text string }{{"app.js", js}, {"index.html", page}} {
		for _, banned := range []string{"board-drawer-open", "board-det-foot"} {
			if strings.Contains(asset.text, banned) {
				t.Errorf("%s carries %s: the pane's page link retired (T6)", asset.name, banned)
			}
		}
	}
	// The board's own section draws no link out; the phone's top action keeps
	// its words (K13 is a kept behaviour).
	board := regexp.MustCompile(`(?s)<div id="runs-mode-list".*?\n      </div>`).
		FindStringSubmatch(page)
	if board == nil {
		t.Fatal("index.html ships no Runs list mode container")
	}
	if strings.Contains(board[0], "Open the full run page") {
		t.Error("the Runs list mode ships the page link: the row click answers in the pane (T6)")
	}
	// A row click still opens the pane — the pick is the pane's only opener.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("board-rows"\)\.addEventListener\("click".*closest\("a\.board-row"\).*pickRunsRun`))
}

// T6 (driver item RUNS "note box aligns pane left edge", runs.html:28): the
// note box stays in the pane, sits on the pane's own text column, and submits
// on Enter — the artboard draws no send verb beside it.
func TestTheDetPaneNoteBoxStaysAndEnterSubmits(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	for _, want := range []string{
		`<form id="board-drawer-steer" class="board-steer">`,
		`id="board-drawer-steer-text"`, `rows="2"`, `data-conf="steer-field"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html ships no composer part %s (T6)", want)
		}
	}
	// The field pays the page's form padding nothing: it starts on the pane's
	// text column.
	mustMatch(t, "style.css", css, regexp.MustCompile(
		`(?s)\.board-steer \{[^}]*padding: 0;`))
	// Enter submits; Shift+Enter keeps the newline.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("board-drawer-steer-text"\)\.addEventListener\("keydown", \(ev\) => \{.*`+
			`ev\.key === "Enter" && !ev\.shiftKey.*ev\.preventDefault\(\).*`+
			`\$\("board-drawer-steer"\)\.requestSubmit\(\)`))
	// The submit path is untouched: the corrections verb, the refusal on the
	// pane's own status line, the field keeps its text on a refusal.
	post := regexp.MustCompile(`(?s)\$\("board-drawer-steer"\)\.addEventListener\("submit", async \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if post == nil {
		t.Fatal("app.js ships no submit handler on the drawer composer")
	}
	for _, want := range []string{
		"`/v1/runs/${encodeURIComponent(boardPick)}/corrections`", "{ message }",
		`$("board-drawer-steer-text").value = ""`, "showBoardRefusal(",
	} {
		if !strings.Contains(post[1], want) {
			t.Errorf("the drawer composer posts no %s (T6)", want)
		}
	}
	// The refusal reads the answer null-body safe: an answer with no body must
	// not throw, or the submitted note drops in silence (T6).
	if strings.Contains(post[1], "res.data.error") {
		t.Error("the drawer composer reads res.data.error: the refusal is apiRefusal's (T6)")
	}
	if !strings.Contains(post[1], "showBoardRefusal(apiRefusal(res))") {
		t.Error("the drawer composer shows no apiRefusal reading (T6)")
	}
}

// T6 (driver item RUNS "Filter button left of Run ticket", runs.html:12),
// re-keyed by SPEC-056 ### CDT-890 AC4: the Runs toolbar ships the artboard's
// ghost Filter, and it is the Filter menu's disclosure — the menu ships closed
// and the press opens it. Row 1 keeps the verb, so the Filter control rides
// row 2 and leads the chip group it fills.
func TestTheRunsToolbarShipsTheFilterMenuLeftOfTheChips(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	// The head is built from the shell's table (CDT-867 Copy-extract).
	head := shellHeadHTML(t, page, js, "runs-head")
	toggle := regexp.MustCompile(`<button id="runs-filter-toggle"[^>]*>`).
		FindStringSubmatch(head)
	if toggle == nil {
		t.Fatal(`index.html's head ships no #runs-filter-toggle (CDT-868 AC3)`)
	}
	for _, want := range []string{`class="b g runs-filter-trigger"`, `aria-expanded="false"`,
		`aria-controls="runs-filter-panel"`, `data-conf="filter-trigger"`} {
		if !strings.Contains(toggle[0], want) {
			t.Errorf("the Filter ghost carries no %s (T6, CDT-890 AC4)", want)
		}
	}
	if !strings.Contains(head, "<svg") {
		t.Error("the Filter ghost draws no glyph: the artboard's Filter carries the funnel (T6)")
	}
	// CDT-890 AC4: row 1 is title, count, verb; row 2 is the toolbar. The verb
	// stays on row 1, the menu rides row 2, and the menu leads the chips it
	// fills — the artboard draws the control left of what it discloses (T6).
	toolbar := strings.Index(head, `data-page-toolbar="runs"`)
	if toolbar < 0 {
		t.Fatal("the Runs head ships no row-2 toolbar (CDT-890 AC4)")
	}
	if strings.Index(head, `id="runs-run-ticket"`) > toolbar {
		t.Error("the Run a ticket verb leaves row 1: row 1 is title, count, verb (CDT-890 AC4)")
	}
	if strings.Index(head, `id="runs-filter-toggle"`) < toolbar {
		t.Error("the Filter ghost leaves the toolbar: the menu is a row-2 control (CDT-890 AC4)")
	}
	if strings.Index(head, `id="runs-chips"`) < 0 ||
		strings.Index(head, `id="runs-filter-toggle"`) > strings.Index(head, `id="runs-chips"`) {
		t.Error("the Filter ghost sits right of the chips: the menu leads the group it fills (T6)")
	}
	// The disclosure flips the row and names its own state; it reads no run.
	handler := regexp.MustCompile(`(?s)\$\("runs-filter-toggle"\)\.addEventListener\("click", \(\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal("app.js ships no #runs-filter-toggle handler")
	}
	for _, want := range []string{
		`getAttribute("aria-expanded")`,
		`setAttribute("aria-expanded", open ? "false" : "true")`,
		`$("runs-filter-panel").hidden = open`,
	} {
		if !strings.Contains(handler[1], want) {
			t.Errorf("the Filter ghost toggles no %s (T6)", want)
		}
	}
	for _, banned := range []string{"renderBoard(", "postJSON(", "runs."} {
		if strings.Contains(handler[1], banned) {
			t.Errorf("the Filter ghost calls %s: it discloses the row and nothing else (T6)", banned)
		}
	}
}

// T6 (driver item RUN DETAIL "event names plain words"): the journal panes
// print one plain word per kind in the schema's closed set and per side
// effect the services write. No raw journal token reaches a pane.
func TestTheJournalWordsAreAClosedMap(t *testing.T) {
	js := webAsset(t, "app.js")

	block := regexp.MustCompile(`(?s)const JOURNAL_EVENT_WORDS = \{(.*?)\n\};`).
		FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no JOURNAL_EVENT_WORDS map")
	}
	words := map[string]string{}
	for _, e := range regexp.MustCompile(`(?m)^\s*"?([\w.]+)"?: "([^"]*)",?$`).
		FindAllStringSubmatch(block[1], -1) {
		words[e[1]] = e[2]
	}

	// The schema's closed kind set is the contract (journal/schema.sql).
	schema, err := os.ReadFile(filepath.Join("..", "..", "journal", "schema.sql"))
	if err != nil {
		t.Fatalf("the journal schema is unreadable: %v", err)
	}
	set := regexp.MustCompile(`(?s)kind IN \((.*?)\)`).FindStringSubmatch(string(schema))
	if set == nil {
		t.Fatal("the journal schema names no closed kind set")
	}
	var kinds []string
	for _, line := range strings.Split(set[1], ",") {
		k := strings.Trim(strings.TrimSpace(line), "'")
		if k != "" {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) < 8 {
		t.Fatalf("the schema's kind set reads %d kinds, want the closed set", len(kinds))
	}
	for _, k := range kinds {
		if _, ok := words[k]; !ok {
			t.Errorf("the journal map words no %s (T6)", k)
		}
	}
	// Every side effect the services write is a key: the Go constants are the
	// set, so a new effect lands here before it reaches a pane.
	for _, e := range []string{
		agent.EffectStart, agent.EffectStop, agent.EffectSteer, agent.EffectStatus,
		agent.EffectKill, agent.EffectSession, agent.EffectPremise, agent.EffectHandshake,
		journal.EffectSlotRelease, journal.EffectTicketTitle,
		"slot.grant", "slot.wait",
	} {
		if _, ok := words[e]; !ok {
			t.Errorf("the journal map words no %s effect (T6)", e)
		}
	}
	// The fixture's served rows all read a word.
	for _, ev := range conformanceFixtureEvents(t) {
		key := ev.Kind
		if ev.Kind == "side_effect" {
			var p struct {
				Effect string `json:"effect"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				t.Fatalf("the fixture row %d is unreadable: %v", ev.Seq, err)
			}
			key = p.Effect
		}
		if _, ok := words[key]; !ok {
			t.Errorf("the fixture's %s row (seq %d) prints a raw token: the map words it (T6)",
				key, ev.Seq)
		}
	}

	// The pane reads the map, never the row's kind, and the named words are
	// the ruling's.
	reader := regexp.MustCompile(`(?s)function journalEventWord\(ev\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if reader == nil {
		t.Fatal("app.js ships no journalEventWord reader")
	}
	if !strings.Contains(reader[1], "milestoneKey(ev)") {
		t.Error("journalEventWord does not read the row's key: a side effect names its effect (T6)")
	}
	for _, want := range []string{
		`run_claimed: "Claimed"`,
		`"agent.start": "Agent started"`,
		`"agent.premise": "Premise delivered"`,
		`run_progress: "Output"`,
		`run_halted: "Halted"`,
		`run_started: "Session started"`,
	} {
		if !strings.Contains(block[1], want) {
			t.Errorf("the journal map carries no %s (T6)", want)
		}
	}
	render := regexp.MustCompile(`(?s)function renderEvents\(events\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if render == nil {
		t.Fatal("app.js ships no renderEvents renderer")
	}
	for _, banned := range []string{`el("strong", "kind", ev.kind)`, "journalKind(ev)"} {
		if strings.Contains(render[1], banned) {
			t.Errorf("the activity row prints through %s: the words are the map's (T6)", banned)
		}
	}
	if !strings.Contains(render[1], "journalEventWord(ev)") {
		t.Error("the activity row draws no journalEventWord (T6)")
	}
	// The Console's mono journal keeps its raw kind token (console.html:22),
	// so journalKind stands as that pane's own reader.
	if !strings.Contains(js, `function journalKind(ev)`) {
		t.Error("app.js retired journalKind: the Console's mono journal reads the raw kind (T6)")
	}
}

// T6 (driver item RUN DETAIL "timestamps never wrap"): the activity row's
// clock cell is the artboard's 64 px column and it never wraps
// (RunDetail.dc.html:47 names the width in its own grid template).
func TestTheActivityClockCellIsSixtyFourAndNeverWraps(t *testing.T) {
	css := webAsset(t, "style.css")
	block := cssBlock(t, css, ".events .ts")
	for _, want := range []string{"width: var(--l-64)", "white-space: nowrap"} {
		if !strings.Contains(block, want) {
			t.Errorf("the activity clock cell carries no %s: the clock wraps (T6)", want)
		}
	}
}

// T6 (driver item RUN DETAIL "Run-options disclosure in-system"): the
// disclosure head is the system's own 13 px/400 row with a chevron, and the
// route form's Advanced head rides the same rule.
func TestTheDisclosureHeadIsInTheTypeSystem(t *testing.T) {
	css := webAsset(t, "style.css")
	block := cssBlock(t, css, "summary")
	for _, want := range []string{"font-size: var(--t-body)", "font-weight: var(--w-400)"} {
		if !strings.Contains(block, want) {
			t.Errorf("the disclosure head carries no %s (T6)", want)
		}
	}
	for _, banned := range []string{"font-weight: var(--w-600)", "font-size: .9rem"} {
		if strings.Contains(block, banned) {
			t.Errorf("the disclosure head keeps %s: the head is in-system (T6)", banned)
		}
	}
	// The chevron is the marker: the UA triangle retires, the mark turns with
	// the disclosure.
	mustMatch(t, "style.css", css, regexp.MustCompile(`summary::before \{`))
	mustMatch(t, "style.css", css, regexp.MustCompile(`details\[open\] > summary::before \{`))
	mustMatch(t, "style.css", css, regexp.MustCompile(`summary::-webkit-details-marker \{ display: none; \}`))
	if strings.Contains(css, "#route-advanced > summary { padding: .35rem .6rem; font-size: .84rem; }") {
		t.Error("#route-advanced keeps its out-of-system head size (T6)")
	}
}

// T6 (ruling L1: the slug renders in exactly two labeled places): the run
// page's props list carries the "Run id" row.
func TestTheDetailPropsCarryTheRunIdProp(t *testing.T) {
	js := webAsset(t, "app.js")
	facts := regexp.MustCompile(`(?s)function renderFacts\(d\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if facts == nil {
		t.Fatal("app.js ships no renderFacts")
	}
	if !strings.Contains(facts[1], `pair(facts, "Run id", d.run_id, "mono")`) {
		t.Error(`the det props carry no mono Run id row (T6, L1, CDT-890 AC5)`)
	}
}

// CDT-763-F3 (ruling T7) as re-keyed by SPEC-056 ### CDT-867 AC2: the
// timeline head is the shared chief-linear page header — the 44 px bar with
// the breadcrumb and the page title on its 20 px inset, the view-mode tabs and
// the Bars/Table pills after it, the data line at its right edge, and the
// chart full-bleed under it. ui.css:27-28 is the artboard authority;
// runs-timeline.html the page.
func TestTheTimelineHeadIsTheSharedHead(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The head is built from the shell's table (CDT-867 Copy-extract): read
	// it as the page paints it. CDT-868 AC1: timeline mode rides the page's one
	// head, so the parts in order are the title, the count, the verb, then the
	// toolbar's mode switch (CDT-890 AC4: the data line lives in the rail's foot).
	head := shellHeadHTML(t, page, js, "runs-head")
	title := strings.Index(head, `>Runs</h1>`)
	count := strings.Index(head, `id="runs-count"`)
	verb := strings.Index(head, `id="runs-run-ticket"`)
	toolbar := strings.Index(head, `data-page-toolbar="runs"`)
	listTab := strings.Index(head, `data-runs-mode="list"`)
	boardTab := strings.Index(head, `data-runs-mode="board"`)
	timeTab := strings.Index(head, `data-runs-mode="timeline"`)
	if title < 0 || count < 0 || verb < 0 || toolbar < 0 || listTab < 0 || boardTab < 0 || timeTab < 0 {
		t.Fatalf("the head is missing a part: title=%d count=%d verb=%d toolbar=%d list=%d board=%d timeline=%d",
			title, count, verb, toolbar, listTab, boardTab, timeTab)
	}
	if !(title < count && count < verb && verb < toolbar && toolbar < listTab &&
		listTab < boardTab && boardTab < timeTab) {
		t.Errorf("the head's order is title %d, count %d, verb %d, toolbar %d, tabs %d/%d/%d: "+
			"row 1 is title, count, verb; row 2 is the switch (CDT-890 AC4, T7)",
			title, count, verb, toolbar, listTab, boardTab, timeTab)
	}
	if strings.Contains(head, `>Timeline</span>`) {
		t.Error(`the switch words its tab in a span: the mode tabs are the head's tabs (T7, AC1)`)
	}
	// The retired display group stays unwired: CDT-868 AC1's switch is the head's
	// one group, so no pill row rides beside it.
	if strings.Contains(js, "timeline-pill") || strings.Contains(js, `"timeline-toggle"`) {
		t.Error("app.js wires a timeline pill: the mode switch is the head's one group (T7, AC1)")
	}

	// The head bar is ui.css:27 verbatim: the 44 px bar, the 20 px left inset,
	// the 6 px gap, the bottom rule.
	base := cssBlock(t, css, ".page-head")
	for _, want := range []string{"height: var(--head-h)", "gap: var(--s-2)"} {
		if !strings.Contains(base, want) {
			t.Errorf("the shared head base rule lost %s (T7, CDT-890 AC3: the 48 px header)", want)
		}
	}
	scope := cssBlock(t, css, `body[data-view="runs"][data-runs-mode="timeline"] .runs-head`)
	if !strings.Contains(scope, "padding: 0 var(--s-6)") {
		t.Error("the Runs head ships no 24 px gutter: the title leaves the shared head's edge (T7, AC5)")
	}
	if !strings.Contains(scope, "border-bottom: 1px solid var(--line)") {
		t.Error("the timeline head carries no bottom rule: the head is not the shared bar (T7)")
	}
	if strings.Contains(scope, "padding: 0;") {
		t.Error("the timeline head zeroes its own padding (T7)")
	}
	// The chart is full-bleed (timeline.html:10-11: the label column starts at
	// the rail, the grid lines run to the window's edge), so the view root pays
	// no page pad.
	root := cssBlock(t, css, `body[data-view="runs"][data-runs-mode="timeline"] [data-conf="view-root"]`)
	if strings.Contains(root, "padding: 28px 32px") {
		t.Error("the timeline root keeps the shipped 28/32 page pad: the chart is inset (T7)")
	}
	// The full-bleed chart keeps its own 1 px rules inside: the now line rides
	// the plot's right edge, which is the window's end less the inset, so an
	// unclamped reading would widen the page sideways.
	now := cssBlock(t, css, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-lanes::after`)
	if !strings.Contains(now, "calc(100% - var(--timeline-inset, var(--s-6)) - var(--l-1))") {
		t.Error("the now line is unclamped inside the plot: the page scrolls sideways (T7)")
	}
}

// CDT-763-F5 (driver item Timeline): the painted plot keeps the artboard's
// right margin. The inset is one literal on the view, the axis and every lane
// pay it, and the now line is placed as a fraction of that inset plot — so an
// open-ended bar that ends at now ends inside the plot and paints its cap.
func TestTheTimelinePlotKeepsItsRightInset(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	root := cssBlock(t, css, `.runs-view`)
	if !strings.Contains(root, "--timeline-inset: var(--s-6);") {
		t.Error("the Runs view carries no --s-6 plot inset (F5, CDT-890 AC1)")
	}
	rules := cssRulesNoComments(css)
	if !cssRulesState(rules, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-axis`, "padding-right: var(--timeline-inset, var(--s-6))") {
		t.Error("the axis's tick row runs to the viewport edge (F5)")
	}
	if !cssRulesState(rules, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-lane`, "padding-right: var(--timeline-inset, var(--s-6))") {
		t.Error("the lane's track runs to the viewport edge (F5)")
	}
	now := cssBlock(t, css, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-lanes::after`)
	if !strings.Contains(now, "calc(var(--l-260) + (100% - var(--l-284)) * var(--timeline-now-frac, 1))") {
		t.Error("the now line is not a fraction of the inset plot (F5)")
	}
	// The lanes box publishes the fraction, so the rule and the bars read the
	// same plot.
	if strings.Contains(js, `setProperty("--timeline-now",`) {
		t.Error("app.js publishes the now reading as a percentage of the lanes box (F5)")
	}
	// The published value is the fraction, so a pin on the property name alone
	// would pass a percentage under the new name.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`setProperty\("--timeline-now-frac",\s*String\(timelinePct\(now, win\) / 100\)\)`))
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))
	for _, token := range []string{"timeline-plot-right-inset-24",
		"timeline-bar-end-caps-are-visible", "timeline-open-bar-ends-at-the-now-line"} {
		if !strings.Contains(geo, `"`+token+`"`) {
			t.Errorf("geometry.js pins no %q row: the served plot is unpinned (F5)", token)
		}
	}
}

// CDT-763-F3 (ruling T7): the bar never leaves its track. The left clamps into
// 0..100, the width into the room that is left, and the painted box keeps the
// artboard's 8 px label inset while its own floor is the 2 px border.
func TestTheTimelineBarNeverLeavesTheTrack(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	mustMatch(t, "app.js", js, regexp.MustCompile(`const TIMELINE_BAR_MIN = 1\.5;`))
	bar := regexp.MustCompile(`(?s)function timelineBar\(r, evs, win, now\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if bar == nil {
		t.Fatal("app.js ships no timelineBar")
	}
	if !strings.Contains(bar[1], "Math.min(100 - TIMELINE_BAR_MIN, timelinePct(start, win))") {
		t.Error("timelineBar leaves the left unclamped (T7)")
	}
	if !strings.Contains(bar[1], "Math.min(100 - left,") {
		t.Error("timelineBar lets the width pass the track's right edge (T7)")
	}
	strip := cssBlock(t, css, ".timeline-strip")
	if !strings.Contains(strip, "padding: 0;") {
		t.Error(".timeline-strip keeps its own 8 px pad: the box's floor eats the last pixels (T7)")
	}
	label := cssBlock(t, css, ".timeline-bar")
	if !strings.Contains(label, "padding: 0 var(--s-2)") {
		t.Error("the bar label lost the artboard's 8 px inset (T7, timeline.html)")
	}
}

// CDT-763-F3 (ruling T7): the key cell is the artboard's — the 64 px column at
// the row's own 400, one line, the subject beside it (timeline.html:20-25).
func TestTheTimelineKeyCellIsTheArtboards(t *testing.T) {
	css := webAsset(t, "style.css")

	base := cssBlock(t, css, ".timeline-ticket")
	for _, want := range []string{"width: var(--l-64)", "white-space: nowrap"} {
		if !strings.Contains(base, want) {
			t.Errorf("the key cell lost %s (T7, timeline.html:20)", want)
		}
	}
	rules := cssRulesNoComments(css)
	if cssRulesState(rules, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-ticket`, "font-weight: var(--w-600)") {
		t.Error("the key cell rides 600: the artboard's id cell is the row's 400 (T7)")
	}
	if !cssRulesLastState(rules, `body[data-view="runs"][data-runs-mode="timeline"] .timeline-ticket`, "font-weight: var(--w-400)") {
		t.Error("the key cell names no 400 weight (T7)")
	}
}

// CDT-763-F3 (ruling T8): the chat view has no floating run-detail popover.
// The board drawer is the board's: it docks into the board's slot only, and
// the chat view ships no slot. The rail rows keep their data and become the
// picks that open the run page.
func TestTheChatViewShipsNoDrawerPopover(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	if strings.Contains(page, "chat-drawer-slot") {
		t.Error(`index.html mounts #chat-drawer-slot: the chat view has no drawer popover (T8)`)
	}
	dock := regexp.MustCompile(`(?s)function dockBoardDrawer\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if dock == nil {
		t.Fatal("app.js ships no dockBoardDrawer")
	}
	if strings.Contains(dock[1], "chat") {
		t.Error("dockBoardDrawer keeps its chat branch: the drawer docks into the board only (T8)")
	}
	if !strings.Contains(dock[1], `$("board-drawer-slot")`) {
		t.Error("dockBoardDrawer docks into no board slot (T8)")
	}

	// CDT-872 AC1: the Chat page ships NO runs list — the right-hand column is
	// the thread's mention chips, and each chip is SPEC-050 AC4's anchor whose
	// href names the run page, carrying the state icon, the key, and one state
	// word. A plain click opens the shipped overlay; the retired rail's pane and
	// its renderer are gone from every asset.
	chip := regexp.MustCompile(`(?s)function chatRunChip\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if chip == nil {
		t.Fatal("app.js ships no chatRunChip builder")
	}
	for _, want := range []string{
		`runLink("chat-chip", r.run_id)`,
		`chip.dataset.state = runStateKey(r)`,
		`stateIconNode(r)`,
		`el("span", "chat-chip-key", runKey(r))`,
		`chatChipWhy(r)`,
	} {
		if !strings.Contains(chip[1], want) {
			t.Errorf("the chat mention chip ships no %s (T8, AC1)", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)\$\("chat-mentions"\)\.addEventListener\("click", \(ev\) => \{.*openDetail\(`))
	for _, asset := range []struct{ name, text string }{{"index.html", page}, {"app.js", js}} {
		for _, banned := range []string{"chat-runs", "chat-run-list", "renderChatRuns",
			"chat-run-key", "chat-run-subject"} {
			if strings.Contains(asset.text, banned) {
				t.Errorf("%s carries %s: Chat ships no runs list (AC1)", asset.name, banned)
			}
		}
	}
}

// CDT-763-F3 (ruling T8): the composer is the artboard's plain input and Send.
// The run picker and its chip die; Send posts to the run the page already
// picked — the selected run, the needs-you pick, the board's drawer pick, the
// run at the head of the needs-you list — and a message with no target is
// answered by the page's own typed refusal in the thread. Send is never
// disabled. T8 records this as its one invented behaviour.
func TestTheChatComposerSendsToTheImplicitRun(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	chat := regexp.MustCompile(`(?s)<section id="view-chat".*?</section>`).
		FindStringSubmatch(page)
	if chat == nil {
		t.Fatal("index.html ships no chat view")
	}
	for _, gone := range []string{`id="chat-run"`, "chat-run-chip", "<select"} {
		if strings.Contains(chat[0], gone) {
			t.Errorf("the chat composer ships %s: the composer is the plain input and Send (T8)", gone)
		}
	}
	for _, want := range []string{`id="chat-message"`, `aria-label="Message the Chief"`,
		`type="submit"`, `Run a ticket`, `Report a defect`, `New idea`, `Plan an epic`} {
		if !strings.Contains(chat[0], want) {
			t.Errorf("the chat composer ships no %s (T8)", want)
		}
	}
	if strings.Contains(js, "chatPickerLabel") {
		t.Error("app.js keeps chatPickerLabel: the picker is gone (T8)")
	}
	// The page ships no run picker at all: ruling T8 retired the composer's
	// and ruling T9 retired the graph's, so the filler they fed is gone.
	for _, banned := range []string{"syncRunPickers", "runLabel"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js keeps %s: the page names no run picker (T8, T9)", banned)
		}
	}
	if strings.Contains(page, `id="graph-run"`) {
		t.Error("index.html mounts #graph-run: the page's run pickers are retired (T8, T9)")
	}

	target := regexp.MustCompile(`(?s)function chatTarget\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if target == nil {
		t.Fatal("app.js ships no chatTarget reader")
	}
	for _, want := range []string{"selectedRun", "selectedDecision", "boardPick",
		"inboxRows(runs)", "waitsOnOperator"} {
		if !strings.Contains(target[1], want) {
			t.Errorf("chatTarget reads no %s (T8)", want)
		}
	}
	if !strings.Contains(target[1], "if (selectedRun)") {
		t.Error("chatTarget does not try the selected run first (T8)")
	}
	if !(strings.Index(target[1], "selectedRun") < strings.Index(target[1], "selectedDecision") &&
		strings.Index(target[1], "selectedDecision") < strings.Index(target[1], "boardPick")) {
		t.Error("chatTarget's order is not selected run, decision pick, board pick (T8)")
	}

	post := regexp.MustCompile(`(?s)\$\("chat-composer"\)\.addEventListener\("submit", async \(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if post == nil {
		t.Fatal("app.js ships no chat composer handler")
	}
	if !strings.Contains(post[1], "chatTarget()") {
		t.Error("the composer reads no implicit target (T8)")
	}
	if !strings.Contains(post[1], "CHAT_NO_TARGET") {
		t.Error("a message with no target is not answered by the page's typed refusal (T8)")
	}
	if strings.Contains(js, `$("chat-send").disabled`) {
		t.Error("the page disables Send: Send is never disabled (T8)")
	}
}

// CDT-763-F4 (ruling T14, driver item RUNS: "restore the status column, 40px
// rows"): the runs row is the artboard's six-cell row — the state icon, the
// key, the title, the status word, the host chip, the age (chief-linear
// runs.html:8, ui.css:41's 38 px row, the driver's 40 px reading row plus its
// border). This supersedes CDT-763-F3 ruling T9's runs-row clause (the later
// operator word wins; T9's pins retire with it). The row's status cell is
// runsMeta's reading, never a word the row invents, and the group head keeps
// its word (the K4 fold law) beside the det pane's Status value.
func TestTheBoardRowCarriesTheRunsStatusCell(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	row := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if row == nil {
		t.Fatal("app.js ships no boardRow renderer")
	}
	for _, want := range []string{
		"stateIconNode(r)", `el("span", "board-id mono", runKey(r))`,
		"boardTitle(r)", `el("span", "board-state", runsMeta(r))`,
		`hostWord(r.host, "title")`,
		"fmtAgeShort(r.last_heartbeat_ts)",
	} {
		if !strings.Contains(row[1], want) {
			t.Errorf("the board row draws no %s (T14, runs.html:8)", want)
		}
	}
	// The cell order is the artboard's: the status word sits before the chip,
	// and the age is the row's last cell.
	cells := []string{"stateIconNode(r)", `"board-id mono"`, `"board-title"`,
		`"board-state"`, `"chip"`, `"board-age"`}
	at := -1
	for _, c := range cells {
		i := strings.Index(row[1], c)
		if i < 0 {
			t.Errorf("the board row draws no %s cell (runs.html:8)", c)
			continue
		}
		if i < at {
			t.Errorf("the board row's %s cell is out of the artboard's order (T14)", c)
		}
		at = i
	}
	// No status carrier invents a word: the row reads runsMeta, and no state
	// literal reaches it (runsMeta, stateForm and retryLeftReading own the
	// vocabulary, ruling L9).
	for _, banned := range []string{`"Stalled"`, `"Stopped`, `"Completed"`,
		`"Queued"`, `"Running"`, `data-conf="status-pill"`} {
		if strings.Contains(row[1], banned) {
			t.Errorf("the board row words the status cell from the literal %s: the "+
				"reading is runsMeta's (T14)", banned)
		}
	}
	// The row is the artboard's fixed 38 px row (ui.css:41) — the collapsed
	// row that reads ~21 px is the fault this pins out.
	block := cssBlock(t, css, ".board-row")
	if !strings.Contains(block, "height: var(--row-h)") {
		t.Errorf(".board-row names no 36 px --row-h height: the row is the design system's list row "+
			"(CDT-890 AC1/AC5). The block reads: %s", block)
	}
	// The word lives where the artboard prints it: the group head's fold row,
	// the det pane's Status value, and the run page's Status value.
	group := regexp.MustCompile(`(?s)function boardGroup\((.*?)\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if group == nil {
		t.Fatal("app.js ships no boardGroup renderer")
	}
	if !strings.Contains(group[2], `el("span", "board-grp-word", word)`) {
		t.Error("the group head loses its state word: the fold law keeps it (K4, T9)")
	}
	for _, want := range []string{`el("span", "board-state", stateForm(r, "triage"))`,
		`el("span", "board-state", stateForm(d, "triage"))`} {
		if !strings.Contains(js, want) {
			t.Errorf("the det Status value loses %s (T9)", want)
		}
	}
	if strings.Contains(cssBlock(t, css, ".board-state"), "var(--st") {
		t.Error(".board-state takes a --st token: the state text is grey (T17)")
	}
}

// CDT-763-F4 (ruling T15, driver item RUN DETAIL "steer input uses the system's
// 13px type"): the detail's steer field lost to the page's generic input rule,
// so it wore .88rem/10px radius/--field. The specific rule outranks it, and the
// field is the system's type.
func TestTheDetailSteerFieldWearsTheSystemType(t *testing.T) {
	css := webAsset(t, "style.css")
	// The specific rule must outrank the generic one that follows it in the file.
	specific := regexp.MustCompile(`(?m)^\.steer input\[type="text"\] \{([^}]*)\}$`).
		FindStringSubmatch(css)
	if specific == nil {
		t.Fatal(`style.css ships no .steer input[type="text"] rule: the generic input ` +
			`rule out-ranks the field's own type (T15)`)
	}
	for _, want := range []string{"font: var(--t-body)/var(--lh-body) var(--sans)",
		"border: 1px solid var(--line-subtle)", "border-radius: var(--r-ctl)",
		"background: var(--app)"} {
		if !strings.Contains(specific[1], want) {
			t.Errorf("the steer field's rule lacks %s: the field leaves the system (T15)", want)
		}
	}
	generic := strings.Index(css, `input[type="text"], input[type="number"], textarea, select {`)
	if generic < 0 {
		t.Fatal("style.css ships no generic field rule to outrank")
	}
	if strings.Index(css, `.steer input[type="text"] {`) > generic {
		t.Error("the steer field's rule sits after the generic rule: the cascade " +
			"has no reason to prefer it (T15)")
	}
}

// CDT-763-F3 (ruling T9): the Today head is the artboard's headline alone. The
// "After CDT-672" sub line dies with its element; the T20 after-reading keeps
// its carriers (the chat rail's meta line and the console's queued row).
func TestTheTodayHeadlineCarriesNoSubLine(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	if strings.Contains(page, `id="summary-sub"`) {
		t.Error("index.html mounts #summary-sub: the Today head carries no sub line (T9)")
	}
	if strings.Contains(page, `data-conf="calm-next"`) {
		t.Error(`the page keeps the data-conf="calm-next" marker (T9)`)
	}
	if strings.Contains(js, `"summary-sub"`) {
		t.Error(`app.js fills "summary-sub": the line is gone (T9)`)
	}
	if strings.Contains(js, "summaryNextReading") {
		t.Error("app.js keeps summaryNextReading: its only reader was the sub line (T9)")
	}
	// The T20 carriers stand: the after-reading the queue's waiter names is
	// still read where the artboard prints it.
	for _, want := range []string{"slotAfterReading(r)", "spawnSlotReading(r)"} {
		if n := strings.Count(js, want); n < 2 {
			t.Errorf("app.js reads %s %d times: the T20 carriers stay (T9)", want, n)
		}
	}
	mustMatch(t, "index.html", page, regexp.MustCompile(
		`<h2 id="summary-headline" class="lead" aria-live="polite">`))
}

// CDT-763-F3 (ruling T9, driver item Palette), carried onto the dialog
// (CDT-869 AC3): the highlighted row's wash spans the whole row — the row
// carries no side margin and no radius, so the highlight reaches the list
// box's own edges, on the artboard's 10 px inset.
func TestTheDialogHighlightSpansTheRow(t *testing.T) {
	css := webAsset(t, "style.css")

	block := cssBlock(t, css, ".rt-opt")
	if !strings.Contains(block, "margin: 0;") {
		t.Error("the dialog's ticket row keeps its side margin: the highlight stops short of the row (T9)")
	}
	if strings.Contains(block, "border-radius: var(--r-ctl)") {
		t.Error("the dialog's ticket row keeps its radius: a full-row wash carries none (T9)")
	}
	if !strings.Contains(block, "padding: var(--s-1) var(--s-2)") {
		t.Error("the dialog's ticket row lost its token inset (T9, ui.css:94)")
	}
	if !strings.Contains(cssBlock(t, css, ".rt-active"), "background: var(--hover)") {
		t.Error("the highlighted row's wash is no longer the theme's own hover")
	}
}

// CDT-763-F4 (ruling T17, driver item Needs): the output pane is the journal's
// tail and ends on its last journal line. The decoration line the pane appended
// under the tail ("— tail —") is not the artboard's (needs.html:30) and retires.
func TestTheNeedsOutputEndsOnItsLastJournalLine(t *testing.T) {
	js := webAsset(t, "app.js")

	if strings.Contains(js, "— tail —") {
		t.Error(`app.js prints the "— tail —" decoration line: the pane ends on its last journal line (T17)`)
	}
	tail := regexp.MustCompile(`(?s)async function refreshDecisionOutput\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if tail == nil {
		t.Fatal("app.js ships no refreshDecisionOutput")
	}
	for _, want := range []string{
		"`/v1/runs/${encodeURIComponent(id)}/output?lines=${DECISION_OUTPUT_LINES}`",
		`out.replaceChildren();`,
		`el("div", "line " + part.cls, part.text)`,
		`tail.reason || "— the tail is empty —"`} {
		if !strings.Contains(tail[1], want) {
			t.Errorf("the output pane lost %s: the tail reading is the pane's own (T17)", want)
		}
	}
	if strings.Contains(tail[1], "out-meta") {
		t.Error("the output pane paints its own meta line: the tail needs no caption (T17)")
	}
}

// CDT-872 AC2 retires the phone's grouped runs list: Today is the digest, and
// the Runs page is the page's one list (the digest names no list and ships no
// `#summary-runlist`). The runs page's bands, order, and counts stay its own;
// the phone draws no rows of its own, so the list's carriers leave the sheet.
func TestThePhoneDrawsNoGroupedRunsList(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))

	for _, asset := range []struct{ name, text string }{{"app.js", js},
		{"index.html", page}, {"style.css", css}} {
		for _, banned := range []string{"mobileRunGroups", "#summary-runlist",
			"summary-runlist", "inGroupNarrow", "showRunsGroup", "runsGroupFilter"} {
			if strings.Contains(asset.text, banned) {
				t.Errorf("%s carries %s: the phone's grouped list retired with the digest (AC2/AC4)",
					asset.name, banned)
			}
		}
	}
	// Today paints its five digest sections and nothing else; the phone's home is
	// the Needs-you card stack.
	summary := regexp.MustCompile(`(?s)function renderSummary\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if summary == nil {
		t.Fatal("app.js ships no renderSummary")
	}
	for _, want := range []string{"renderTodayCounts(rows, day);", "renderTodayHalts(needs);",
		"renderTodayDecisions(rows, day);", "renderTodayShips(rows, day);",
		"renderTodayNow(working);"} {
		if !strings.Contains(summary[1], want) {
			t.Errorf("renderSummary paints no %s: the Today page is the digest (AC2)", want)
		}
	}
	if strings.Contains(summary[1], "mobileRunGroups") {
		t.Error("renderSummary still draws the phone's grouped list (AC2)")
	}
	// The runs page keeps the bands through its own seams.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardRows\(rows\) \{.*sortRuns\(rows\)`))
	// The served page carries the proof, and the retired rows are gone.
	for _, token := range []string{"phone-rail-is-the-bottom-bar", "phone-card-state-icon",
		"phone-card-key-then-title", "phone-card-verb-row"} {
		if !strings.Contains(geo, `"`+token+`"`) {
			t.Errorf("geometry.js pins no %q row: the served phone page is unpinned (AC4/AC5)", token)
		}
	}
	for _, dead := range []string{"phone-list-is-one-grouped-list", "phone-row-is-the-56px-row",
		"phone-row-carries-no-chevron-host-or-prose", "phone-card-verb-pair",
		"phone-card-title-keeps-the-width", "phone-card-group-is-one-surface",
		"phone-card-ink-is-the-themes", "phone-card-verbs-are-bordered"} {
		if strings.Contains(geo, `"`+dead+`"`) {
			t.Errorf("geometry.js pins the retired %q row: the phone draws no runs list (AC2/AC4)", dead)
		}
	}
}

// CDT-763-F5 (driver item SHOTS): the desktop acceptance shot is the page. The
// harness shoots through frame-desktop.html at --window-size=1280,963, whose
// layout viewport is exactly 1280x820, so the capture is 1280x963 and rows
// 820..962 are the harness band. The band reads as a layout bug, so the render
// path ends with crop-shot.sh, which keeps the page's own 820 rows. CDT-763-F6
// (driver item P1) gives the phone path the same law: the 390 px frame sits at
// the capture's origin and the shot crops to 390x844. The shot's text proof
// keeps its contract.
func TestTheDesktopShotCropsToThePage(t *testing.T) {
	frame := webSourceFile(t, filepath.Join("conformance", "frame-desktop.html"))
	phoneFrame := webSourceFile(t, filepath.Join("conformance", "frame-phone.html"))
	crop := webSourceFile(t, filepath.Join("conformance", "crop-shot.sh"))

	// The frame keeps the viewport it proves: the 1280x820 iframe and the
	// inner= reading the --dump-dom proof carries.
	for _, want := range []string{`width="1280" height="820"`, `inner=" + w.innerWidth`,
		`id="conf-render"`} {
		if !strings.Contains(frame, want) {
			t.Errorf("frame-desktop.html lost %s: the desktop shot loses its viewport proof (F5)", want)
		}
	}
	if !strings.Contains(frame, "crop-shot.sh") {
		t.Error("frame-desktop.html names no crop: the shipped shot keeps the harness band (F5)")
	}
	// The crop is the page's 820 rows, cut from the capture, never stretched.
	mustMatch(t, "crop-shot.sh", crop,
		regexp.MustCompile(`W=\$\{3:-1280\}\nH=\$\{4:-820\}`))
	for _, want := range []string{"pngtopnm", "pnmcut -left 0 -top 0 -width \"$W\" -height \"$H\"",
		"pnmtopng"} {
		if !strings.Contains(crop, want) {
			t.Errorf("crop-shot.sh lost %s: the crop is a netpbm pass (F5)", want)
		}
	}
	for _, banned := range []string{"-scale", "-resize", "-distort"} {
		if strings.Contains(crop, banned) {
			t.Errorf("crop-shot.sh resamples with %s: the page's rows must keep their bytes (F5)", banned)
		}
	}
	// Fail closed: the crop names its own reason, and the size is checked both
	// before the pass (the capture is the desktop frame) and after (the shot is
	// the page's size).
	mustMatch(t, "crop-shot.sh", crop, regexp.MustCompile(`die\(\) \{ echo "crop-shot: \$\*" >&2; exit 1; \}`))
	if !strings.Contains(crop, "bigger than the input") ||
		!strings.Contains(crop, "want ${W}x${H}") {
		t.Error("crop-shot.sh stopped checking the size it cut (F5)")
	}
	for _, tool := range []string{"pngtopnm", "pnmcut", "pnmtopng", "pnmfile"} {
		if !strings.Contains(crop, tool) {
			t.Errorf("crop-shot.sh never checks %s: it must fail closed when netpbm is absent (F5)", tool)
		}
	}
	// The phone path keeps the 390 frame and joins the crop law (F6 P1).
	if !strings.Contains(phoneFrame, `width="390"`) {
		t.Error("frame-phone.html lost its 390 px frame (F5)")
	}
	if !strings.Contains(phoneFrame, "crop-shot.sh") {
		t.Error("the phone frame names no crop: the driver's shot keeps the harness band (F6 P1)")
	}
}

// --- CDT-763-F6 c3: the phone's verb row, its bottom bar, and the menu ----

// CDT-872 AC5: every halt card carries its own gate verbs — the run's actions in
// the page's one G6 order (surfaceVerbs), in the runs pane's words
// (BOARD_ACT_LABELS), on the phone's verb look (MOBILE_ACT_CLASS) — and a tap
// rides the shipped Needs-you answer path and the shipped verb path. The
// selected-row verb row and the phone's list seam retire with the list.
func TestThePhoneHaltCardCarriesTheVerbRow(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")
	geo := webSourceFile(t, filepath.Join("conformance", "geometry.js"))

	acts := regexp.MustCompile(`(?s)function phoneHaltActions\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if acts == nil {
		t.Fatal("app.js ships no phoneHaltActions builder")
	}
	for _, want := range []string{
		`surfaceVerbs(r)`,
		`BOARD_ACT_LABELS[a.verb]`,
		`MOBILE_ACT_CLASS[a.verb] || "b"`,
		`btn.dataset.run = r.run_id;`,
		`btn.dataset.verb = a.verb;`} {
		if !strings.Contains(acts[1], want) {
			t.Errorf("the phone's verb row lost %s: the verbs ride the page's gate, "+
				"order, words, and verb look (AC5)", want)
		}
	}
	// Every card carries its own row: the builder is the card's own last child.
	card := regexp.MustCompile(`(?s)function phoneHaltCard\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if card == nil {
		t.Fatal("app.js ships no phoneHaltCard builder")
	}
	if !strings.Contains(card[1], "card.appendChild(phoneHaltActions(r));") {
		t.Error("the halt card carries no verb row: the card is the answer surface (AC5)")
	}
	// The taps ride the shipped seams: Answer opens the answer pane, every other
	// verb posts through the page's one action call site, and the key opens the
	// run-detail sheet.
	handler := regexp.MustCompile(`(?s)\$\("inbox-list"\)\.addEventListener\("click", (?:async )?\(ev\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if handler == nil {
		t.Fatal(`app.js wires no #inbox-list click seam`)
	}
	for _, want := range []string{`button.phone-halt-act`, `openAnswerPane`,
		`allowedActionsFor`, `postChoiceAction`, `a.phone-halt-key`,
		`openDetail(key.dataset.run)`} {
		if !strings.Contains(handler[1], want) {
			t.Errorf("the phone's card seam lost %s: the phone posts nothing of its own (AC5)", want)
		}
	}
	// The retired list seam and its verb row are gone.
	for _, banned := range []string{"mobileRunActions", "summary-act",
		`$("summary-runlist")`, "mobileRunGroups", "mobileTopRun"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js carries %s: the phone's list and its selected-row verb row retired (AC5)", banned)
		}
	}
	// The row is the artboard's: a wrapping flex row of the phone's own buttons.
	row := cssBlock(t, css, `.phone-halt-actions`)
	for _, want := range []string{"display: flex", "flex-wrap: wrap"} {
		if !strings.Contains(row, want) {
			t.Errorf("the card's verb row lacks %s (AC5)", want)
		}
	}
	if !strings.Contains(geo, `"phone-card-verb-row"`) {
		t.Error(`geometry.js pins no "phone-card-verb-row" row: the served verb row is unpinned (AC5)`)
	}
	for _, dead := range []string{"phone-selected-row-carries-the-verb-row",
		"phone-open-menu-keeps-the-bar-law"} {
		if strings.Contains(geo, `"`+dead+`"`) {
			t.Errorf("geometry.js pins the retired %q row: the phone's list is gone (AC5)", dead)
		}
	}
}

// Driver items P5 and P6: the bottom bar is the artboard's .go (phone.html:8) —
// its words name the ticket, the words ride the bar's centre, and its ink is the
// theme's own primary pair, so the dark theme draws a light bar with dark words.
// The open menu keeps its shipped law and the bar under it keeps this one.
func TestThePhoneBottomBarIsTheArtboardsGo(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	css := webAsset(t, "style.css")

	// CDT-867 AC2 retires the per-screen words pair: the Run a ticket verb
	// reads the same on the phone's bar and on every page header, and the
	// markup carries it once — no paint restamps the verb (a restamp wiped
	// the verb's glyph and key chip).
	for _, banned := range []string{
		`const PHONE_RUN_VERB = `, `const SUMMARY_RUN_VERB = `,
		`$("summary-run-ticket").textContent = `} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js carries %s: the Run a ticket verb's words are the shell's one pair",
				banned)
		}
	}
	// The built head keeps the Today header's verb and its action role,
	// which is what styles the phone's bar. The verb ships as the shell's
	// one fragment and the Today row mounts it (CDT-867 Copy-extract).
	built := shellPageHTML(t, page, js)
	if !strings.Contains(built,
		`<button id="summary-run-ticket" type="button" class="b p" data-run-ticket-open`) {
		t.Error(`the shell mounts no Run a ticket verb on the Today head (CDT-867 AC2)`)
	}
	if !strings.Contains(built,
		`id="summary-run-ticket" type="button" class="b p" data-run-ticket-open data-conf="primary-action"`) {
		t.Error(`the Today verb carries no primary-action role: the phone's bar loses its fill (F6 P5)`)
	}
	bar := cssBlock(t, css,
		`body[data-view="summary"][data-screen="mobile"] [data-conf="primary-action"]`)
	for _, want := range []string{"background: var(--btn)", "color: var(--btn-t)",
		"justify-content: center", "font-size: var(--t-body)", "font-weight: var(--w-600)",
		"min-height: var(--head-h)"} {
		if !strings.Contains(bar, want) {
			t.Errorf("the phone's bar lost %s: the artboard's .go fills with --btn "+
				"under --btn-t (F6 P5)", want)
		}
	}
	for _, banned := range []string{"var(--accent)", "color: #fff"} {
		if strings.Contains(bar, banned) {
			t.Errorf("the phone's bar paints %s: white words on the dark theme's light "+
				"bar are invisible (F6 P5)", banned)
		}
	}
	// CDT-872 AC5: the Needs-you page's own foot bar is the artboard's
	// full-width bar — the phone's one "Run a ticket" surface under the rail.
	if !strings.Contains(page, `<button id="mobile-run-ticket" type="button" class="primary mobile-only">Run a ticket</button>`) {
		t.Error(`index.html mounts no full-width Run a ticket bar on the Needs-you page (AC5)`)
	}
	phone := cssBlock(t, css, `body[data-screen="mobile"] #mobile-run-ticket`)
	for _, want := range []string{"position: fixed", "left: var(--icon)", "right: var(--icon)",
		"bottom: var(--s-3)", "background: var(--btn)", "color: var(--btn-t)",
		"justify-content: center", "font-weight: var(--w-600)"} {
		if !strings.Contains(phone, want) {
			t.Errorf("the Needs-you bar lost %s: the artboard's bar is the fixed, "+
				"full-width foot (phone-needs.html, AC5)", want)
		}
	}
	for _, banned := range []string{"var(--accent)", "color: #fff"} {
		if strings.Contains(phone, banned) {
			t.Errorf("the Needs-you bar paints %s: white words on the dark theme's light "+
				"bar are invisible (AC5)", banned)
		}
	}
}

// --- CDT-789: the Chief names real work (SPEC-045 ### CDT-789) ----------

// AC2: one ladder words every age the page prints about a run. The rung bodies
// are pinned as shipped bytes, the rung bounds are pinned as the ladder's own
// numbers, and the table names the words the rungs print: "42m", "5h", "8d",
// "Nov 25", and "0m" under a minute. The zero-padded compound ("1h 05m") and
// the seconds form retire from run ages, and every age cell refuses to wrap.
func TestTheAgeLadderWordsEveryRunAge(t *testing.T) {
	js := webAsset(t, "app.js")

	ladder := regexp.MustCompile(`(?s)function runAgeWords\(seconds, atMS\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if ladder == nil {
		t.Fatal("app.js ships no runAgeWords ladder")
	}
	for _, want := range []string{
		`if (seconds < 60) return "0m";`,
		"if (seconds < AGE_HOUR_S) return `${Math.floor(seconds / 60)}m`;",
		"if (seconds < AGE_DAY_S) return `${Math.floor(seconds / AGE_HOUR_S)}h`;",
		"if (seconds < AGE_DATE_S) return `${Math.floor(seconds / AGE_DAY_S)}d`;",
		"return `${AGE_MONTHS[at.getMonth()]} ${at.getDate()}`;",
	} {
		if !strings.Contains(ladder[1], want) {
			t.Errorf("the age ladder carries no rung %s", want)
		}
	}
	if strings.Contains(ladder[1], "padStart") {
		t.Error(`the run ladder still zero-pads a compound ("1h 05m"): the form retires (AC2)`)
	}
	if regexp.MustCompile(`\$\{seconds\}s`).MatchString(ladder[1]) {
		t.Error("the run ladder still carries the seconds rung (AC2)")
	}

	// The rungs are these numbers, and the date rung spells its own months so
	// the reading never reads the browser's locale.
	for _, want := range []string{
		"const AGE_HOUR_S = 3600;",
		"const AGE_DAY_S = 86400;",
		"const AGE_DATE_S = 14 * AGE_DAY_S;",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lost the ladder bound %s", want)
		}
	}
	months := jsStringArray(t, js, `(?s)const AGE_MONTHS = \[(.*?)\];`)
	if len(months) != 12 || months[0] != "Jan" || months[10] != "Nov" {
		t.Errorf("the ladder's month words are %v, want the twelve short names from Jan", months)
	}

	// Every age the page prints about a run reads the ladder: the row cells and
	// the fact lines share one reading.
	for _, name := range []string{"fmtAge", "fmtAgeShort"} {
		body := regexp.MustCompile(`(?s)function ` + name + `\(ts\) \{(.*?)\n\}`).
			FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s reader", name)
		}
		if !strings.Contains(js, "runAgeWords(") {
			t.Errorf("app.js prints no age through runAgeWords in %s", name)
		}
		if strings.Contains(body[1], `" ago"`) || strings.Contains(body[1], "s ago") {
			t.Errorf("%s still words the age with the retired ago form", name)
		}
	}

	// The four rungs, and the sub-minute reading.
	for _, c := range []struct {
		seconds int64
		at      string
		want    string
	}{
		{12, "2026-12-10T09:00:00Z", "0m"},
		{42 * 60, "2026-12-10T09:00:00Z", "42m"},
		{5 * 3600, "2026-12-10T09:00:00Z", "5h"},
		{8 * 86400, "2026-12-10T09:00:00Z", "8d"},
		{40 * 86400, "2026-11-25T09:00:00Z", "Nov 25"},
	} {
		if got := ageLadderReading(t, js, c.seconds, c.at); got != c.want {
			t.Errorf("the ladder words %d seconds as %q, want %q", c.seconds, got, c.want)
		}
	}

	// The bar's chiefd-uptime word is the one age the ladder does not word
	// (AC2's boundary): the duration form keeps its compound.
	up := regexp.MustCompile(`(?s)function ageWords\(seconds\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if up == nil {
		t.Fatal("app.js ships no ageWords duration reader")
	}
	if !strings.Contains(up[1], `padStart(2, "0")`) {
		t.Error(`the bar's uptime word lost its duration form: ageWords no longer pads the compound (AC2 boundary)`)
	}
	if !strings.Contains(js, "ageWords(Math.max(0, Math.round((Date.now() - chiefdStartedMs) / 1000)))") {
		t.Error("the bar no longer words the chiefd uptime through ageWords (AC2 boundary)")
	}

	// An age cell never wraps.
	css := webAsset(t, "style.css")
	for _, sel := range []string{
		".inbox-age", ".board-age", ".attempt-age", ".helper-age",
		".phone-halt-age", ".line-when", `body[data-view="chat"] .notice-age`,
	} {
		if !strings.Contains(cssBlock(t, css, sel), "white-space: nowrap") {
			t.Errorf("%s carries no white-space: nowrap: an age cell wraps (AC2)", sel)
		}
	}
}

// ageLadderReading applies the shipped ladder to one age. The lane runs no JS
// runtime (the file header), so the rung that fires is read off the shipped
// body and its words are composed here from the shipped bounds and month words.
func ageLadderReading(t *testing.T, js string, seconds int64, at string) string {
	t.Helper()
	bound := func(name string, fallback int64) int64 {
		m := regexp.MustCompile(`(?m)^const ` + name + ` = (\d+);`).FindStringSubmatch(js)
		if m == nil {
			return fallback
		}
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return fallback
		}
		return n
	}
	hour, day := bound("AGE_HOUR_S", 3600), bound("AGE_DAY_S", 86400)
	months := jsStringArray(t, js, `(?s)const AGE_MONTHS = \[(.*?)\];`)
	switch {
	case seconds < 60:
		return "0m"
	case seconds < hour:
		return fmt.Sprintf("%dm", seconds/60)
	case seconds < day:
		return fmt.Sprintf("%dh", seconds/hour)
	case seconds < 14*day:
		return fmt.Sprintf("%dd", seconds/day)
	}
	ts, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return "?"
	}
	return fmt.Sprintf("%s %d", months[ts.Month()-1], ts.Day())
}

// --- CDT-790: one sort order and a lighter layout (SPEC-045 AC1-AC5) -------

// sortFixtureRows is CDT-790's synthetic journal: seven runs that need the
// operator, two live sessions, two queued runs, and seven finished runs, each
// with a known newest-event stamp. The AC1 order, the AC2 caps, and the AC3
// readings are all pinned over rows the lane controls. One queued row carries no
// timestamp at all, one needs-you pair shares one stamp, and one finished row's
// newest event is its halt row, so the stampless rule, the run-id tie-break,
// and the newest-of-fields rule are proved, not assumed.
func sortFixtureRows(t *testing.T) []chief.RunDetail {
	t.Helper()
	base := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	at := func(mins int) string {
		return base.Add(time.Duration(mins) * time.Minute).Format(time.RFC3339)
	}
	needs := func(id string, state string, mins int, halt *chief.HaltReport) chief.RunDetail {
		return chief.RunDetail{
			RunStatus: chief.RunStatus{
				RunID: id, State: state, Ticket: strings.ToUpper(id[8:]),
				LastHeartbeatTS: at(mins), Halt: halt, NeedsOperator: true,
			},
			Attempt: 1,
		}
	}
	row := func(id, state string, mins int, halt *chief.HaltReport) chief.RunDetail {
		r := needs(id, state, mins, halt)
		r.NeedsOperator = false
		return r
	}
	// stampless is a run the journal gives no time to: no heartbeat, no halt.
	// The newest-event rule leaves it to the run id (AC1).
	stampless := func(id, state string) chief.RunDetail {
		r := row(id, state, 0, nil)
		r.LastHeartbeatTS = ""
		return r
	}
	return []chief.RunDetail{
		// The runs that need the operator, newest first, with n4 and n5 on one
		// stamp so the run id governs them.
		needs("cdt-790-n1", "halted:workflow_halt", 0, &chief.HaltReport{
			RunID: "cdt-790-n1", Seq: 11, Reason: "workflow_halt",
			Budget: 1, Remaining: 1, TS: at(0),
			Gate: "g-02", Rationale: "the suite is red — ship the fix?",
		}),
		needs("cdt-790-n2", "halted:stalled", -60, &chief.HaltReport{
			RunID: "cdt-790-n2", Seq: 12, Reason: "stalled",
			Budget: 0, Remaining: 0, TS: at(-60),
		}),
		needs("cdt-790-n3", "halted:handshake_failed", -120, &chief.HaltReport{
			RunID: "cdt-790-n3", Seq: 13, Reason: "handshake_failed",
			Budget: 0, Remaining: 0, TS: at(-120),
		}),
		needs("cdt-790-n4", "halted:workflow_halt", -180, &chief.HaltReport{
			RunID: "cdt-790-n4", Seq: 14, Reason: "workflow_halt",
			Budget: 0, Remaining: 0, TS: at(-180),
		}),
		needs("cdt-790-n5", "halted:workflow_halt", -180, &chief.HaltReport{
			RunID: "cdt-790-n5", Seq: 15, Reason: "workflow_halt",
			Budget: 0, Remaining: 0, TS: at(-180),
		}),
		needs("cdt-790-n6", "halted:lease_lost", -240, &chief.HaltReport{
			RunID: "cdt-790-n6", Seq: 16, Reason: "lease_lost",
			Budget: 0, Remaining: 0, TS: at(-240),
		}),
		needs("cdt-790-n7", "halted:operator_halt", -300, &chief.HaltReport{
			RunID: "cdt-790-n7", Seq: 17, Reason: "operator_halt",
			Budget: 0, Remaining: 0, TS: at(-300),
		}),
		// The live work: two sessions, then the queue. q-a is the run the journal
		// gives no time to — no heartbeat, no halt — so the newest-event rule
		// leaves it below the stamped rows of its band and the run id governs it.
		row("cdt-790-run-a", "running", -5, nil),
		row("cdt-790-run-b", "claimed", -30, nil),
		row("cdt-790-q-b", "waiting", 0, nil),
		stampless("cdt-790-q-a", ""),
		// The finished history. d3's newest event is its halt row, older than
		// d4's heartbeat, so the newest-of-fields rule moves it below d4.
		row("cdt-790-d1", "completed", -700, nil),
		row("cdt-790-d2", "completed", -710, nil),
		row("cdt-790-d3", "completed", -740, &chief.HaltReport{
			RunID: "cdt-790-d3", Seq: 33, Reason: "workflow_halt",
			Budget: 1, Remaining: 0, TS: at(-730),
		}),
		row("cdt-790-d4", "completed", -720, nil),
		row("cdt-790-d5", "failed", -750, nil),
		row("cdt-790-d6", "stopped", -760, &chief.HaltReport{
			RunID: "cdt-790-d6", Seq: 36, Reason: "operator_halt",
			Budget: 0, Remaining: 0, TS: at(-760),
		}),
		row("cdt-790-d7", "completed", -770, nil),
	}
}

// runIDList names a row list by its ids, for the order proofs.
func runIDList(rows []chief.RunDetail) string {
	return strings.Join(runIDsOf(rows), ",")
}

// AC1: one sort rule, one shared function. The group order is Needs you,
// Running, Suspended, Done (SPEC-056 ### CDT-868 AC4); inside a group the newest journal event leads, the run
// id breaks equal stamps, and a row with no stamp is ordered by its id.
func TestTheSharedSortGroupsThenOrdersByNewestEvent(t *testing.T) {
	js := webAsset(t, "app.js")
	rows := sortFixtureRows(t)

	groups := bandKeys(t, js)
	if got := strings.Join(groups, ","); got != "needs-you,running,suspended,done" {
		t.Errorf("the shared group order is %s, want the AC1 order", got)
	}
	if fields := jsEventFields(t, js); len(fields) == 0 {
		t.Error("app.js names no newest-event fields to sort on")
	}

	// n4 and n5 carry one stamp, so the run id governs them, and q-a names no
	// stamp at all, so it falls below the stamped rows of the queue band.
	got := runIDList(sortRowsFor(t, js, rows))
	want := "cdt-790-n1,cdt-790-n2,cdt-790-n3,cdt-790-n4,cdt-790-n5,cdt-790-n6," +
		"cdt-790-n7,cdt-790-run-a,cdt-790-run-b,cdt-790-q-b,cdt-790-q-a," +
		"cdt-790-d1,cdt-790-d2,cdt-790-d4,cdt-790-d3,cdt-790-d5,cdt-790-d6,cdt-790-d7"
	if got != want {
		t.Errorf("the shared order is\n  %s\nwant\n  %s", got, want)
	}

	// The rule is one function, and the state-word rank is gone from it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function sortRuns\(rows\) \{.*runGroupRank\(a\) - runGroupRank\(b\).*runEventStamp\(b\) - runEventStamp\(a\).*String\(a\.run_id\) < String\(b\.run_id\)`))
	for _, retired := range []string{"const RUNS_ROW_ORDER", "function boardOrder",
		"function newestFirst", "stateRank(runStateKey(", "const STATE_ORDER",
		"localeCompare(String(b.run_id))"} {
		if strings.Contains(js, retired) {
			t.Errorf("app.js still ships %s: a second row order survives inside a group (AC1)",
				retired)
		}
	}
}

// AC1: every screen that draws runs — Today, Needs you, Runs, the Board's
// columns, the Timeline's rows, and the Console — draws them in that one order.
// The proof is the same payload through each screen's row set: every screen's
// list is the shared order narrowed to its membership, never re-sorted. The lane
// ships no JS runtime, so each screen's list is built from the tables app.js
// ships (the seam convention in the readInbox header): readInbox, jsRunBands,
// isActiveRow's own key list, jsEventFields, and readSummary's caps. The
// assertion is model against model — no entry below is the shared order echoed.
func TestEveryScreenDrawsRunsInTheOneSharedOrder(t *testing.T) {
	js := webAsset(t, "app.js")
	rows := sortFixtureRows(t)
	order := strings.Split(runIDList(sortRowsFor(t, js, rows)), ",")
	readings := sortReadings(t, js, readInbox(inboxRulesFor(t, js), rows))
	rules := summaryRulesFor(t, js)
	ref, _ := time.Parse(time.RFC3339, summaryRefTS)
	today := readSummary(t, rules, rows, ref)

	// The runs list's row set (R1's carrier fold and CDT-956's live-row safety
	// net, then the one sort), through the same test model as the count proof.
	folded := jsTicketRows(t, rows)
	// The list's tab the views open on (AC5): the served needs reading plus the
	// live keys app.js names in isActiveRow.
	liveKeys := jsActiveRowKeys(t, js)
	isLive := func(b inboxReading) bool {
		return !b.row.Archived &&
			(b.needsYou || containsString(liveKeys, b.key))
	}
	idsOf := func(keep func(inboxReading) bool) []string {
		var out []string
		for _, b := range readings {
			if keep(b) {
				out = append(out, b.row.RunID)
			}
		}
		return out
	}
	// CDT-868 AC3/AC6: the Timeline draws the page's one narrowed row set, so it
	// narrows exactly as the list's Active tab does — no window of its own.
	screens := map[string][]string{
		"Runs":          strings.Split(runIDList(sortRowsFor(t, js, folded)), ","),
		"Runs timeline": idsOf(isLive),
		"Needs you":     idsOf(func(b inboxReading) bool { return b.needsYou }),
		// The Today sections are readSummary's capped bands.
		"Today needs":    runIDsOf(today.needs),
		"Today live":     runIDsOf(today.working),
		"Today finished": runIDsOf(today.earlier),
	}
	for name, list := range screens {
		if len(list) == 0 {
			t.Errorf("%s draws no row: the screen's model reads no fixture row (AC1)", name)
			continue
		}
		if !isSubsequence(order, list) {
			t.Errorf("%s draws %v, which is not the shared order %v narrowed (AC1)",
				name, list, order)
		}
	}

	// The Board's columns: each column's cards are the shared order narrowed to
	// the column's fold, in the shared order's own relative order.
	bands := jsRunBands(t, js)
	column := map[string][]string{
		"halted":    {"cdt-790-n1", "cdt-790-n2", "cdt-790-n3", "cdt-790-n4", "cdt-790-n5", "cdt-790-n6"},
		"running":   {"cdt-790-run-a", "cdt-790-run-b"},
		"new":       {"cdt-790-q-b", "cdt-790-q-a"},
		"completed": {"cdt-790-d1", "cdt-790-d2", "cdt-790-d4", "cdt-790-d3", "cdt-790-d5", "cdt-790-d6", "cdt-790-d7"},
	}
	for key, list := range column {
		if !isSubsequence(order, list) {
			t.Errorf("the Board's %q column is %v, which is not the shared order narrowed (AC1)",
				key, list)
		}
	}
	if len(bands) == 0 {
		t.Fatal("app.js ships no bands to group by")
	}

	// Every screen routes through the shared function, and none re-sorts.
	for name, fn := range map[string]string{
		"Needs you": `function inboxRows(rows) {`,
		"Runs":      `function boardRows(rows) {`,
		"Today":     `function summaryGroupRows(rows, groups) {`,
	} {
		body := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(fn) + `(.*?)\n\}`).
			FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s row rule", name)
		}
		if !strings.Contains(body[1], "sortRuns(") {
			t.Errorf("%s draws runs through no sortRuns: the screen keeps its own sort (AC1)", name)
		}
	}
	for _, fn := range []string{"inboxRows", "boardRows", "boardBandRows",
		"phoneHaltCard", "renderTimeline", "summaryGroupRows"} {
		body := regexp.MustCompile(`(?s)function ` + fn + `\((.*?)\) \{(.*?)\n\}`).
			FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s rule", fn)
		}
		if strings.Contains(body[2], ".sort(") {
			t.Errorf("%s calls .sort( itself: a second sort implementation survives (AC1)", fn)
		}
	}
	// CDT-868 AC3: every mode reads the page's one narrowed row set, so the
	// board's columns and the timeline's lanes inherit its order.
	for _, seam := range []string{`const list = runsRows(rows);`,
		`runsRows(rows).filter((r) => boardColumnFor(r) === key)`} {
		if !strings.Contains(js, seam) {
			t.Errorf("app.js draws no %s: a screen lists runs outside the shared row set (AC1)", seam)
		}
	}
	// The Board's column builder is that narrowed set and nothing more: the
	// statement ends on the filter, so no column re-orders what it inherits.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function boardBandRows\(rows, key\) \{.*return runsRows\(rows\)`+
			`\.filter\(\(r\) => boardColumnFor\(r\) === key\);\s*\}`))
}

// filterIDs keeps the ids one predicate claims.
func filterIDs(ids []string, keep func(string) bool) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if keep(id) {
			out = append(out, id)
		}
	}
	return out
}

// isSubsequence reports whether list appears inside order, in order.
func isSubsequence(order, list []string) bool {
	at := 0
	for _, id := range list {
		found := false
		for at < len(order) {
			got := order[at]
			at++
			if got == id {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// AC3: a halt card carries one short reason line — the state word from the one
// state table plus the halt's own named reason — and the long prose readings
// live on the panes that read a sentence, Run detail above them.
func TestAHaltCardCarriesOneShortReasonLine(t *testing.T) {
	js := webAsset(t, "app.js")
	triage := jsFormWords(t, js, "triage")
	causes := haltCauses(t, js)

	cause := func(reason string) string {
		named := causes[reason]
		if named[1] == "" {
			t.Fatalf("HALT_CAUSES words no %q halt", reason)
		}
		return named[1]
	}
	for _, tc := range []struct{ reason, word string }{
		{"stalled", triage["stalled"]},
		{"handshake_failed", triage["no_start"]},
		{"operator_halt", triage["stopped"]},
		{"lease_lost", triage["halted"]},
	} {
		line := tc.word + " · " + cause(tc.reason)
		if strings.Contains(strings.TrimPrefix(line, tc.word+" · "), ".") {
			t.Errorf("the %q card line %q is a sentence, not a one-line reason (AC3)", tc.reason, line)
		}
		if strings.Count(line, "\n") != 0 {
			t.Errorf("the %q card line %q is not one line (AC3)", tc.reason, line)
		}
	}

	// The card builders print the short line; the prose stays on the panes.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function shortHaltReason\(r\) \{.*const word = stateForm\(r, "triage"\).*`+
			`const cause = haltCause\(r\);.*return cause \?`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function summaryWhy\(r\) \{.*return shortHaltReason\(r\)`))
	// The digest's halt row words the same short line, and the phone's card
	// words the halt's own facts (AC2/AC5).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTodayHalts\(needs\) \{.*ti: why \|\| summaryWhy\(r\)`))
	for _, card := range []string{"inboxRow", "boardRow", "kanbanCard",
		"phoneHaltCard", "chatRunChip"} {
		body := regexp.MustCompile(`(?s)function ` + card + `\((r|rows)\) \{(.*?)\n\}`).
			FindStringSubmatch(js)
		if body == nil {
			t.Fatalf("app.js ships no %s builder", card)
		}
		for _, prose := range []string{"decisionWhy(", "haltWhy("} {
			if strings.Contains(body[2], prose) {
				t.Errorf("the %s card prints the prose reading %s: the paragraph belongs to "+
					"Run detail (AC3)", card, prose)
			}
		}
	}
	// Run detail keeps the prose and the guidance; so do the decision pane and
	// the runs drawer, which read a sentence.
	for _, pane := range []string{
		`$("detail-why").textContent = decisionWhy(d);`,
		`$("decision-why-body").textContent = decisionWhy(r);`,
		`return decisionWhy(r);`,
		`const why = runsWhy(r);`,
		`whyNode.textContent = why;`} {
		if !strings.Contains(js, pane) {
			t.Errorf("app.js drops the prose reading %s: Run detail keeps it (AC3)", pane)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`You stopped this run\. Nothing resumes it: a fresh attempt from the ticket is the way forward\.`))
	// The parked gate's question rides the same one line, clipped on a word
	// boundary (SPEC-045 ### CDT-813 AC4).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function haltCause\(r\) \{.*the \$\{card\.gate\} gate asks: `+"`"+`.*clipWords\(card\.rationale, SHORT_REASON_CHARS\)`))
	// The cause is read off the table, never cut out of a sentence
	// (SPEC-003 copy-extract): one table words a halt, in prose and on a card.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function haltCause\(r\) \{.*HALT_CAUSES\[STALLED_HALT\]\.cause.*const named = HALT_CAUSES\[reason\];.*return named \? named\.cause : "";`))
	for _, banned := range []string{"reading.replace(/^(Halted|Stopped|Stalled|Could not start)"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js ships %s beside HALT_CAUSES: the card cuts its cause out of prose "+
				"instead of reading the table (AC3, SPEC-003 copy-extract)", banned)
		}
	}
}

// windowFixtureRows is AC4's synthetic journal: one run at 2 hours, one at
// 3 days, and one at 30 days.
func windowFixtureRows(t *testing.T) []chief.RunDetail {
	t.Helper()
	base := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string {
		return base.Add(-d).Format(time.RFC3339)
	}
	return []chief.RunDetail{
		{RunStatus: chief.RunStatus{RunID: "cdt-790-w2h", State: "running",
			Ticket: "CDT-2H", LastHeartbeatTS: at(2 * time.Hour)}},
		{RunStatus: chief.RunStatus{RunID: "cdt-790-w3d", State: "completed",
			Ticket: "CDT-3D", LastHeartbeatTS: at(3 * 24 * time.Hour)}},
		{RunStatus: chief.RunStatus{RunID: "cdt-790-w30d", State: "completed",
			Ticket: "CDT-30D", LastHeartbeatTS: at(30 * 24 * time.Hour)}},
		// A queued run has no event to age: it stays in every window.
		{RunStatus: chief.RunStatus{RunID: "cdt-790-wnew", State: "new",
			Ticket: "CDT-NEW"}},
	}
}

// CDT-868 AC3 retires the timeline's window picker — SPEC-045 ### CDT-813
// AC4's 24 h / 7 days / All toggles and their saved choice — because the lane
// set is now the page's one filter: the lanes, the list's rows, and the board's
// cards answer to one choice. The axis spans the lanes the view draws.
func TestTheTimelineLanesRideThePagesSharedRowSet(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	// One row set: the ticket's newest attempt, narrowed by the page's filter.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTimeline\(rows\) \{.*const list = runsRows\(rows\);`))
	// The head counts the lanes it draws, through the page's one joiner.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTimeline\(rows\) \{.*\$\("timeline-count"\)\.textContent =\s*`+
			`factLine\(\[timelineDateWords\(now\),\s*`+
			"`\\$\\{list\\.length\\} runs`, \\$\\(\\\"conn-text\\\"\\)\\.textContent\\]\\)"))
	// The journal read follows the same set: no lane fetches outside it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function refreshTimeline\(\) \{.*runsRows\(runs\)\.map\(\(r\) => r\.run_id\)`))

	// The picker retires with AC3: no table, no saved choice, no toggle row, and
	// no window predicate beside the shared filter.
	for _, retired := range []string{"TIMELINE_WINDOWS", "timelineWindowKey",
		"renderTimelineWindows", "storedTimelineWindow", "rememberTimelineWindow",
		"timelineInWindow", "timelineWindowBound", "chief.timelineWindow",
		`id="timeline-windows"`} {
		if strings.Contains(js, retired) || strings.Contains(page, retired) {
			t.Errorf("the page keeps the window picker's %s: the lane set is the page's "+
				"one filter (CDT-868 AC3)", retired)
		}
	}

	// The axis is the lanes' own span: the shared window is built from the spans
	// the lane set draws, so the axis names the time the lanes live in.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineWindow\(spans, now\) \{.*if \(s && s < start\) start = s;`+
			`.*return \{ start, end \};`))
}

// AC5: the Console shows running, queued, and needs-you runs by default — the
// list's Active set is the live work — and terminal history stays off it. The
// bar's "chiefd up" reading derives from the served started_unix_ms.
func TestTheRunsListOpensOnLiveWorkOnly(t *testing.T) {
	js := webAsset(t, "app.js")
	rows := sortFixtureRows(t)

	// The Console's list is the shared row set narrowed by the list's tab, and
	// the tab it opens on is Active.
	// CDT-868 AC3/AC5: the page's ONE row set is the ticket fold narrowed by the
	// page's one filter, and the filter it opens on is Active.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runsRows\(rows\) \{.*boardFilterTest\(\).*boardRows\(rows\).*`+
			`runsValues\.host.*runsValues\.workflow`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\["active", "Active", \(r\) => isActiveRow\(r\)\],`))
	if !strings.Contains(js, `let boardFilter = "active";`) {
		t.Error("the Runs page does not open on the live-work set (AC5)")
	}
	// The Active set is exactly AC5's live work: needs-you, running, queued.
	active := jsActiveRowBody(t, js)
	for _, want := range []string{"r.needs_operator === true", `key === "running"`,
		`key === "claimed"`, `key === "new"`, `key === "waiting"`, `key === "queued"`,
		`key === "stalled"`} {
		if !strings.Contains(active, want) {
			t.Errorf("the Console's live set names no %s (AC5)", want)
		}
	}
	// Over the mixed payload the view draws the ten live rows and none of the
	// seven finished ones.
	bands := jsRunBands(t, js)
	readings := sortReadings(t, js, readInbox(inboxRulesFor(t, js), rows))
	live, history := 0, 0
	for _, b := range readings {
		switch bandKeyOf(bands, b) {
		case "needs-you", "running", "suspended":
			live++
		case "done":
			history++
		}
	}
	if live != 11 || history != 7 {
		t.Errorf("the payload reads %d live and %d history rows, want 11 and 7 (AC5)",
			live, history)
	}
	for _, banned := range []string{`"failed"`, `"completed"`} {
		if strings.Contains(active, banned) {
			t.Errorf("the Console's live set names the terminal state %s: terminal history "+
				"stays on the other screens (AC5)", banned)
		}
	}
	// The uptime law is untouched: served started_unix_ms, the real duration,
	// and the honest unknown when none is served.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function nodeLineText\(\) \{.*chiefdStartedMs\s*\n?\s*\? "chiefd up " \+ ageWords\(Math\.max\(0, Math\.round\(\(Date\.now\(\) - chiefdStartedMs\) / 1000\)\)\)`))
	// CDT-811 AC4: an uptime the service never served leaves the line — the
	// joiner drops an absent fact, so no head claims "unknown".
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function nodeLineText\(\) \{.*const up = chiefdStartedMs.*: "";\s*`+
			`return factLine\(\[chiefdHostname, up\]\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function loadVersion\(\) \{.*chiefdStartedMs = .*started_unix_ms`))
}

// --- CDT-717: SPEC-050 Chief UI deep links ---------------------------

// The run the UI fixture owns; every deep-link probe names it.
const uiFixtureRun = "ui-fixture"

// AC1: chiefd serves the embedded page for exactly the route table's path
// shapes over real HTTP — a route opens in a fresh tab, so the server answers
// the page there — keeps /v1/* and /static/* on their own handlers, and
// answers 404 for every path outside the table.
func TestTheServerServesThePageOnEveryRoute(t *testing.T) {
	_, c := fixtureChief(t)
	srv := httptest.NewServer(withUI(c.Handler()))
	t.Cleanup(srv.Close)

	page := webAsset(t, "index.html")
	// The canonical paths are the rail labels the user reads (D1): /today,
	// /needs, /runs, /board, /timeline, /chat, /console, /route — /board is
	// the Board, and the Runs list's path is /runs, so a run's detail rides
	// under it.
	routes := []string{
		"/today", "/needs", "/runs", "/board", "/timeline", "/chat",
		"/console", "/route",
		"/runs/" + uiFixtureRun,
		"/runs/" + uiFixtureRun + "/output",
		"/runs/" + uiFixtureRun + "/events",
	}
	// The pre-CDT-717 internal paths are aliases: they serve the same page —
	// an old bookmark must still land — and the page's router replaces the
	// URL with the canonical path (D1).
	routes = append(routes, "/summary", "/triage", "/kanban")
	// A query string rides the same route: the path names the route, the
	// query is the caller's own.
	routes = append(routes, "/needs?focus=1", "/runs/"+uiFixtureRun+"/events?after=9")
	for _, path := range routes {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d, want the served page", path, res.StatusCode)
			continue
		}
		if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Errorf("GET %s answers %s: the route serves the page", path, ct)
		}
		if string(body) != page {
			t.Errorf("GET %s serves %d bytes, want the embedded index.html's %d",
				path, len(body), len(page))
		}
	}

	// The API keeps its handler: every verb the page reads answers JSON, and
	// an unknown run keeps its typed refusal (CDT-672 AC3) — never a page.
	for _, path := range []string{"/v1/runs", "/v1/version", "/v1/checks",
		"/v1/runs/" + uiFixtureRun, "/v1/runs/" + uiFixtureRun + "/output"} {
		res, err := probe(srv, http.MethodGet, path)
		if err != nil {
			t.Fatal(err)
		}
		ct := res.Header.Get("Content-Type")
		res.Body.Close()
		if !strings.Contains(ct, "application/json") {
			t.Errorf("GET %s answers %s: /v1 keeps its own handler", path, ct)
		}
	}
	if status, body := probeStatus(t, srv, http.MethodGet, "/v1/runs/none-here"); status != http.StatusNotFound {
		t.Errorf("GET /v1/runs/<unknown> = %d, want the typed 404", status)
	} else if !strings.Contains(body, "chief: unknown run") {
		t.Errorf("GET /v1/runs/<unknown> answers %q: the refusal stays typed", body)
	}

	// /static keeps its table.
	for path, want := range map[string]string{
		"/static/style.css":        "text/css",
		"/static/app.js":           "text/javascript",
		"/static/halt-question.js": "text/javascript",
	} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		ct := res.Header.Get("Content-Type")
		res.Body.Close()
		if res.StatusCode != http.StatusOK || !strings.Contains(ct, want) {
			t.Errorf("GET %s = %d %s, want 200 %s", path, res.StatusCode, ct, want)
		}
	}

	// Outside the exact table there is no page: every path below answers 404.
	// The table is exact — no client-side catch-all swallows a typo (D1) —
	// and an alias is exact too: a trailing slash or a case change is a
	// different path, never the page.
	for _, path := range []string{
		"/nope", "/summary/", "/Summary", "/today/", "/run/" + uiFixtureRun,
		"/runs/", "/runs/" + uiFixtureRun + "/logs",
		"/runs/" + uiFixtureRun + "/output/", "/v1/nope", "/static/none.css",
	} {
		if status, _ := getStatus(t, srv, path); status != http.StatusNotFound {
			t.Errorf("GET %s = %d, want the 404 outside the route table", path, status)
		}
	}
}

// AC2/AC3/AC4 (SPEC-050, as CDT-867 re-keys them): on load the page reads
// location.pathname + location.search, opens the view, the Runs view mode, and
// the Run a ticket open state the URL names, redirects an old path in place,
// and for /runs/{run_id} opens the run detail with that run selected. A URL
// with no route mapping opens the page's default view.
func TestThePageOpensTheViewAndRunTheURLNames(t *testing.T) {
	js := webAsset(t, "app.js")

	// The router's view table names the URL of every page the rail carries,
	// and the Runs page's three view modes share ONE path with the mode in the
	// query (SPEC-056 ### CDT-867 AC3).
	table := regexp.MustCompile(`(?s)const VIEW_PATHS = \{(.*?)\n\};`).FindStringSubmatch(js)
	if table == nil {
		t.Fatal("app.js ships no VIEW_PATHS route table")
	}
	for _, want := range []string{
		`summary: "/today"`, `triage: "/needs"`, `runs: "/runs"`, `chat: "/chat"`,
	} {
		if !strings.Contains(table[1], want) {
			t.Errorf("the route table names no %s: the view has no URL (SPEC-050 D1)", want)
		}
	}
	for _, gone := range []string{`kanban:`, `timeline:`, `board:`, `console:`} {
		if strings.Contains(table[1], gone) {
			t.Errorf("the view table names %s: the shell has four pages and one Runs page "+
				"(SPEC-056 ### CDT-867 AC3, CDT-868 AC1)", gone)
		}
	}

	// The Runs modes' addresses: three queries, ONE path (CDT-868 AC1). Each mode
	// names its own query, List included, so the history entry a mode switch
	// writes is the URL that names the mode the operator is looking at.
	modes := regexp.MustCompile(`(?s)const RUNS_MODES = \[(.*?)\n\];`).FindStringSubmatch(js)
	if modes == nil {
		t.Fatal("app.js ships no RUNS_MODES mode table")
	}
	for _, want := range []string{`["list", "runs-mode-list", "/runs?view=list"]`,
		`["board", "runs-mode-board", "/runs?view=board"]`,
		`["timeline", "runs-mode-timeline", "/runs?view=timeline"]`} {
		if !strings.Contains(modes[1], want) {
			t.Errorf("the Runs mode table names no %s: a mode has no address (CDT-868 AC1)", want)
		}
	}
	// The URL table is the mode table read by mode word: one spelling, no
	// second copy of the three addresses (Copy-extract, SPEC-003).
	paths := regexp.MustCompile(`(?s)const RUNS_MODE_PATHS = (.*?);`).FindStringSubmatch(js)
	if paths == nil {
		t.Fatal("app.js ships no RUNS_MODE_PATHS table")
	}
	if !strings.Contains(paths[1], "RUNS_MODES.map(") {
		t.Errorf("RUNS_MODE_PATHS spells its own addresses (%s): the mode table is the one spelling", paths[1])
	}
	if strings.Contains(js, "RUNS_MODE_VIEW") {
		t.Error("app.js keeps RUNS_MODE_VIEW: a mode is a mode, not a view (CDT-868 AC1)")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runsModeOf\(params\) \{.*return RUNS_MODE_PATHS\[mode\] \? mode : "list";`))

	// REDIRECTS is the shell's route map (AC3): the seven-item rail's paths and
	// the pre-CDT-717 aliases all land on a new home.
	redirects := regexp.MustCompile(`(?s)const REDIRECTS = \{(.*?)\n\};`).FindStringSubmatch(js)
	if redirects == nil {
		t.Fatal("app.js ships no REDIRECTS route map")
	}
	for _, want := range []string{
		`"/": "/needs"`, `"/board": "/runs?view=board"`,
		`"/timeline": "/runs?view=timeline"`, `"/console": "/runs"`,
		`"/route": "/runs?run=1"`, `"/summary": "/today"`,
		`"/triage": "/needs"`, `"/kanban": "/runs?view=board"`,
	} {
		if !strings.Contains(redirects[1], want) {
			t.Errorf("the redirect map carries no %s: an old path has no home (AC3)", want)
		}
	}
	// No target is itself a key, so a redirect can never run twice (AC4).
	keys := map[string]bool{}
	targets := map[string]string{}
	for _, pair := range regexp.MustCompile(`"(/[^"]*)": "(/[^"]*)"`).
		FindAllStringSubmatch(redirects[1], -1) {
		keys[pair[1]] = true
		targets[pair[1]] = pair[2]
	}
	if len(keys) != 8 {
		t.Errorf("the redirect map carries %d keys, want the shell's eight (AC3)", len(keys))
	}
	for from, to := range targets {
		if keys[to] {
			t.Errorf("the redirect map sends %s to %s, which redirects again: a loop (AC4)", from, to)
		}
	}
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function redirectTarget\(path\) \{.*REDIRECTS\[path\] \|\| ""`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openFromURL\(\) \{.*const target = redirectTarget\(location\.pathname\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openFromURL\(\) \{.*history\.replaceState\(history\.state, "", target\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openFromURL\(\) \{.*await openPath\(target \|\| currentURL\(\)\);`))
	// The router reads the query too (AC2), and it never pushes a redirect.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function currentURL\(\) \{.*location\.pathname \+ location\.search`))
	if strings.Contains(js, `history.pushState({ path: target`) {
		t.Error("the router pushes a redirect target: a redirect writes no entry (AC4)")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(`(?m)^const DEFAULT_VIEW = "triage";$`))

	// The Run a ticket open state is a URL state (AC2): ?run=1 opens the seam,
	// and the router applies it on load and on popstate.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function runTicketWanted\(params\) \{.*params\.get\("run"\) === "1"`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function openPath\(url\) \{.*const open = runTicketWanted\(at\.params\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function openPath\(url\) \{.*if \(open\) openRunTicket\(\);\s*else closeRunTicket\(\);`))

	// A URL with no mapping is the default view, never a blank page.
	view := regexp.MustCompile(`(?s)function viewForURL\(url\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if view == nil {
		t.Fatal("app.js ships no viewForURL rule")
	}
	for _, want := range []string{"VIEW_PATHS", "return DEFAULT_VIEW;",
		`if (splitURL(name).path === at.path) return view;`} {
		if !strings.Contains(view[1], want) {
			t.Errorf("viewForURL carries no %s: an unmapped URL has no default view", want)
		}
	}
	// /runs is the table's own Runs row, so the rule spells no clause for it
	// (Copy-extract: the lookup is the one place a path names a view).
	if strings.Contains(view[1], `at.path === "/runs"`) {
		t.Error(`viewForURL spells its own /runs clause: VIEW_PATHS already names the Runs path (Copy-extract, SPEC-003)`)
	}

	// The mode rides the query on every URL paint, and the read ships once:
	// openPath and the boot paint call the same helper, so a deep link, a Back,
	// and a reload cannot drift apart (CDT-868 AC1, Copy-extract SPEC-003).
	helper := regexp.MustCompile(`(?s)function readRunsMode\(at\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if helper == nil {
		t.Fatal("app.js ships no readRunsMode URL→mode reader")
	}
	for _, want := range []string{"at.path === VIEW_PATHS.runs", "runsMode = runsModeOf(at.params)"} {
		if !strings.Contains(helper[1], want) {
			t.Errorf("readRunsMode ships no %s: the mode read is not the table's (CDT-868 AC1)", want)
		}
	}
	if got := strings.Count(js, "readRunsMode(at);"); got != 2 {
		t.Errorf("app.js reads the mode from the URL in %d paints, want 2 (CDT-868 AC1)", got)
	}
	if n := strings.Count(js, `runsMode = runsModeOf(`); n != 1 {
		t.Errorf("app.js reads the mode out of a URL in %d places, want the one helper (Copy-extract)", n)
	}

	// The run path names the detail page and its two focuses (D2).
	runPath := regexp.MustCompile(`(?m)^const RUN_PATH = (.+);$`).FindStringSubmatch(js)
	if runPath == nil {
		t.Fatal("app.js ships no RUN_PATH pattern")
	}
	for _, want := range []string{`^\/runs\/`, `([^/]+)`, `(output|events)`, `$`} {
		if !strings.Contains(runPath[1], want) {
			t.Errorf("RUN_PATH %s carries no %s: the detail page and its focuses are unmapped",
				runPath[1], want)
		}
	}
	run := regexp.MustCompile(`(?s)function runForPath\(path\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if run == nil {
		t.Fatal("app.js ships no runForPath rule")
	}
	for _, want := range []string{"RUN_PATH.exec(path)", "decodeRunID(m[1])", "m[2] || \"\""} {
		if !strings.Contains(run[1], want) {
			t.Errorf("runForPath carries no %s: the URL's run or focus is unread", want)
		}
	}

	// The router opens the detail for the run the path names, with the focus
	// it names, and opens the named view (and the named Runs view mode) for a
	// view URL.
	open := regexp.MustCompile(`(?s)function openPath\(url\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if open == nil {
		t.Fatal("app.js ships no openPath renderer")
	}
	for _, want := range []string{"runForPath(at.path)", "openDetail(run.runID, run.focus)",
		"gotoView(viewForURL(url))"} {
		if !strings.Contains(open[1], want) {
			t.Errorf("openPath carries no %s: the URL names a place the page does not open", want)
		}
	}

	// Load: the page renders from location.pathname — through its canonical
	// path — after the board's rows land so the deep link's row pick reads
	// the served run.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)refreshBoard\(\).*then\(\(\) => openFromURL\(\)\)`))

	// D2: the focus paths land on the tab they name — the session output, the
	// journal tab. CDT-870 AC8: the overlay's own tabs are the panels, so a
	// focus word maps onto a tab.
	panels := regexp.MustCompile(`(?s)const RUN_PANELS = \{(.*?)\n\};`).FindStringSubmatch(js)
	if panels == nil {
		t.Fatal("app.js ships no RUN_PANELS focus table")
	}
	for _, want := range []string{`output: "output"`, `events: "journal"`} {
		if !strings.Contains(panels[1], want) {
			t.Errorf("the focus table names no %s (SPEC-050 D2)", want)
		}
	}
	focus := regexp.MustCompile(`(?s)function focusRunPanel\(focus\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if focus == nil {
		t.Fatal("app.js ships no focusRunPanel rule")
	}
	for _, want := range []string{"RUN_PANELS[focus]", "scrollIntoView"} {
		if !strings.Contains(focus[1], want) {
			t.Errorf("focusRunPanel carries no %s: the focus path opens no panel", want)
		}
	}
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openDetail\(runID, focus = ""\) \{.*focusRunPanel\(focus\)`))
}

// AC3/AC4 (SPEC-050, CDT-867): navigation writes the URL with
// history.pushState and popstate re-renders the view, the Runs view mode, the
// Run a ticket open state, and the selected run the URL names, so a refresh, a
// back step, and a forward step land where the operator was. A redirect writes
// no entry at all (replaceState), so Back returns to the page the operator came
// from and never to the old route.
func TestNavigationWritesTheURLAndHistoryKeepsThePlace(t *testing.T) {
	js := webAsset(t, "app.js")

	// One writer, one push: every navigation lands in the browser's history,
	// query and all.
	write := regexp.MustCompile(`(?s)function writePath\(url\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if write == nil {
		t.Fatal("app.js ships no writePath writer")
	}
	for _, want := range []string{"history.pushState(", "currentURL() === url",
		"if (routingFromURL) return;"} {
		if !strings.Contains(write[1], want) {
			t.Errorf("writePath carries no %s: a navigation writes no history entry, or a "+
				"router render writes one of its own", want)
		}
	}

	// The push is the exact entry, and the depth counts only a write that
	// landed: SPEC-048's conformance lane renders the page from a file://
	// origin, where pushState throws, and the page keeps navigating in place.
	if !strings.Contains(write[1], `history.pushState({ path: url, depth: depth }, "", url);`) {
		t.Errorf("writePath pushes no URL+depth entry: %s", write[1])
	}
	pushAt := strings.Index(write[1], "history.pushState(")
	guardAt := strings.Index(write[1], "} catch (err) {")
	countAt := strings.Index(write[1], "historyDepth = depth;")
	if guardAt < 0 || pushAt < 0 || guardAt < pushAt {
		t.Error("writePath leaves the push unguarded: a refused history write stops the render")
	}
	if countAt < 0 || countAt < guardAt {
		t.Error("writePath counts a history entry the push never wrote: back keeps no place")
	}

	// Every navigation writes: the rail pick, the run pick, and the detail's
	// close all name the path they open.
	for _, want := range []struct{ what, re string }{
		{"the rail pick", `(?s)function gotoView\(view\) \{.*` +
			`writePath\(view === "runs" \? runsModePath\(runsMode\) : VIEW_PATHS\[view\]\)`},
		{"the run pick", `(?s)async function openDetail\(runID, focus = ""\) \{.*writePath\(pathForRun\(runID, pathFocusForTab\(detailTab\)\)\)`},
		{"the detail close", `(?s)function closeDetail\(writeHistory = true\) \{.*if \(writeHistory\) replaceRunPathWithList\(\);`},
		{"the dialog's toast verb", `(?s)\$\("rt-toast-open"\)\.addEventListener\("click", async \(\) => \{.*openDetail\(runID, "output"\)`},
	} {
		if !regexp.MustCompile(want.re).MatchString(js) {
			t.Errorf("%s writes no path: a navigation leaves the URL where it was", want.what)
		}
	}

	// D3: one navigation, one entry. The rail pick closes the open run without
	// writing the home path, so a rail click from /runs/A to /board costs the
	// board entry alone and back returns to the run the operator left.
	nav := regexp.MustCompile(`(?s)function gotoView\(view\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if nav == nil {
		t.Fatal("app.js ships no gotoView rule")
	}
	closeAt := strings.Index(nav[1], "closeDetail(false);")
	writeAt := strings.Index(nav[1], "writePath(view === \"runs\" ? runsModePath(runsMode) : VIEW_PATHS[view]);")
	if closeAt < 0 || writeAt < 0 || closeAt > writeAt {
		t.Errorf("the rail pick carries no closeDetail(false) before its own write: one rail "+
			"click from a run pushes two history entries and back lands on triage (%s)", nav[1])
	}
	closer := regexp.MustCompile(`(?s)function closeDetail\(writeHistory = true\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if closer == nil {
		t.Fatal("app.js ships no closeDetail rule")
	}
	if !strings.Contains(closer[1], "if (writeHistory) replaceRunPathWithList();") {
		t.Errorf("closeDetail writes the home path unconditionally: the nav's close pushes an "+
			"entry the operator never visited (%s)", closer[1])
	}

	// popstate re-renders from the URL the browser moved to — path and query —
	// and the render writes no history entry of its own.
	pop := regexp.MustCompile(`(?s)window\.addEventListener\("popstate", \(\) => \{(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if pop == nil {
		t.Fatal("app.js ships no popstate handler")
	}
	for _, want := range []string{
		"backInFlight = false;",
		"historyDepth = (history.state && history.state.depth) || 0;",
		"openFromURL();",
	} {
		if !strings.Contains(pop[1], want) {
			t.Errorf("the popstate handler carries no %s: back and forward keep no place", want)
		}
	}
	// The URL open it calls reads the query, so a back step restores the Runs
	// view mode and the Run a ticket open state with the view (AC4).
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openFromURL\(\) \{.*await openPath\(target \|\| currentURL\(\)\);`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function openPath\(url\) \{.*const open = runTicketWanted\(at\.params\);`))
	if !strings.Contains(pop[1], "backInFlight = false;") {
		t.Error("popstate leaves the page's back step in flight: every later back verb answers " +
			"from a step that already walked and never steps again")
	}

	// The URL-driven window is the paint, not the load: openPath decides the
	// destination and paints synchronously, and clears the flag in a finally, so
	// a click the operator makes while a deep link's reads are in flight is a
	// navigation of its own and writes its path (D3).
	open := regexp.MustCompile(`(?s)function openPath\(url\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if open == nil {
		t.Fatal("app.js ships no openPath renderer")
	}
	if strings.Contains(open[1], "await") {
		t.Error("openPath awaits inside the URL-driven window: a click during the detail's " +
			"reads writes no history entry, so the URL loses the operator's last place (D3)")
	}
	setAt := strings.Index(open[1], "routingFromURL = true;")
	clearAt := strings.Index(open[1], "routingFromURL = false;")
	if setAt < 0 || clearAt < 0 || clearAt < setAt {
		t.Errorf("the URL-driven window opens no flag it closes: a router render writes history "+
			"of its own, or every later navigation writes nothing (%s)", open[1])
	}
	if !strings.Contains(open[1], "} finally {") {
		t.Error("the URL-driven window has no finally: a paint that throws leaves every " +
			"later navigation writing no history entry")
	}

	// D3 + CDT-870 AC2: the overlay's own Close verb follows the operator's
	// history, so it returns to where they came from — not always the triage
	// home. Esc answers the same way.
	back := regexp.MustCompile(`\$\("detail-close"\)\.addEventListener\("click", \(\) => closeDetail\(\)\);`).
		FindStringSubmatch(js)
	if back == nil {
		t.Fatal("app.js ships no detail-close handler")
	}
	escKey := regexp.MustCompile(`(?s)document\.addEventListener\("keydown", \(ev\) => \{\s*if \(ev\.key !== "Escape"\) return;(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if escKey == nil {
		t.Fatal("app.js ships no Escape keydown handler")
	}
	for _, want := range []string{"isDetailOpen()", "backThroughHistory()", "closeDetail();"} {
		if !strings.Contains(escKey[1], want) {
			t.Errorf("the overlay's Esc verb carries no %s: back always lands on triage (D3)", want)
		}
	}
	down := regexp.MustCompile(`(?s)function backThroughHistory\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if down == nil {
		t.Fatal("app.js ships no backThroughHistory rule")
	}
	for _, want := range []string{"historyDepth > 0", "history.back();",
		"if (backInFlight) return true;", "backInFlight = true;", "historyDepth -= 1;"} {
		if !strings.Contains(down[1], want) {
			t.Errorf("backThroughHistory carries no %s: back leaves the page's history, or two "+
				"fast clicks ask for two steps and skip the entry between them", want)
		}
	}

	// D3: Escape is the detail's own back verb. With page history under the open
	// run it follows that history, so browser-Back keeps the place the operator
	// escaped from; with no page history it closes in place and stops there, so
	// the Esc that shut the overlay never reaches the card's clear verb
	// (SPEC-056 ### CDT-871 AC6).
	esc := regexp.MustCompile(`(?s)if \(ev\.key !== "Escape"\) return;(.*?)\n\}\);`).
		FindStringSubmatch(js)
	if esc == nil {
		t.Fatal("app.js ships no Escape handler")
	}
	if !regexp.MustCompile(`if \(isDetailOpen\(\) && !backThroughHistory\(\)\) \{\s*closeDetail\(\);\s*return;\s*\}`).
		MatchString(esc[1]) {
		t.Error("Escape closes the run with a fresh home entry: browser-Back re-opens the run " +
			"the operator just escaped, and the Esc that shuts the overlay must stop with it " +
			"(D3, SPEC-056 ### CDT-871 AC6)")
	}

	// The router composes paths only: it names no host, so the page never
	// leaves the origin it was served from (SPEC-050 constraint).
	for _, banned := range []string{"location.href =", "location.replace(", "location.assign("} {
		if strings.Contains(js, banned) {
			t.Errorf("the router writes %s: the router composes paths only", banned)
		}
	}
}

// AC4: the run rows in every view, the palette's run options, and the triage
// inbox's rows render <a href="/runs/{run_id}">. A click with Ctrl/Cmd or a
// middle click is never preventDefault-ed, so the browser's open-in-new-tab
// works; a plain click routes in place through the router.
func TestRunLinksAreRealAnchors(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	// The page's one run-link builder: an anchor that names the run's page.
	href := regexp.MustCompile(`(?s)function runHref\(runID\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if href == nil {
		t.Fatal("app.js ships no runHref rule")
	}
	if !strings.Contains(href[1], `pathForRun(runID, "")`) {
		t.Errorf("runHref composes no run path: %s", href[1])
	}
	link := regexp.MustCompile(`(?s)function runLink\(className, runID\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if link == nil {
		t.Fatal("app.js ships no runLink builder")
	}
	for _, want := range []string{`el("a", className)`, `classList.add("run-link")`,
		"link.href = runHref(runID)", "link.dataset.run = runID"} {
		if !strings.Contains(link[1], want) {
			t.Errorf("runLink ships no %s: the run row is no real link (D4)", want)
		}
	}

	// Every view's run row is a real link, and no row keeps the button form.
	for _, row := range []struct{ what, header string }{
		{"the triage inbox row", `inboxRow\(r\)`},
		{"the runs row", `boardRow\(r\)`},
		{"the kanban card", `kanbanCard\(r\)`},
		{"the timeline lane", `timelineLane\(r, evs, win, now\)`},
		{"the chat mention chip", `chatRunChip\(r\)`},
		{"the phone's halt card", `phoneHaltCard\(r\)`},
		{"the detail's earlier-attempt row", `renderEarlierAttempts\(d\)`},
	} {
		body := jsFuncBody(t, js, row.header)
		if !strings.Contains(body, "runLink(") {
			t.Errorf("%s renders no runLink: its run is not a real link (AC4)", row.what)
		}
		if strings.Contains(body, `el("button"`) {
			t.Errorf("%s still renders a button: the row is no <a href> (AC4)", row.what)
		}
	}

	// The digest's row is an anchor by its own form: todayLine builds `a.line`
	// and sets the href, and carries no button (AC3, AC4).
	digest := jsFuncBody(t, js, `todayLine\(className, href, r, words, tag, at\)`)
	if !strings.Contains(digest, `el("a", `) || !strings.Contains(digest, "line.href = href;") {
		t.Error(`the digest row ships no anchor: the row is no <a href> (AC3, AC4)`)
	}
	if strings.Contains(digest, `el("button"`) {
		t.Error(`the digest row renders a button: the row is no <a href> (AC3, AC4)`)
	}

	// The Console's row renderer retired with the page (CDT-868 AC5), so no
	// second run-row builder is left to lose the anchor form.
	if strings.Contains(js, "function runCard(") {
		t.Error("app.js keeps runCard: the Console's row renderer is gone (CDT-868 AC5)")
	}

	// The palette's run options retired with the overlay (CDT-869 AC9). The
	// dialog's listbox rows keep the same aria semantics on their own control:
	// role="option" and the aria-selected mark ride the row. A suggestion
	// picks a ticket into the field, so it is a button and links no run.
	rowFn := regexp.MustCompile(`(?s)function rtSuggestRow\(t, index\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if rowFn == nil {
		t.Fatal("app.js ships no rtSuggestRow renderer")
	}
	for _, want := range []string{`el("button", "rt-opt")`,
		`setAttribute("role", "option")`, `setAttribute("aria-selected"`} {
		if !strings.Contains(rowFn[1], want) {
			t.Errorf("the dialog's ticket row ships no %s: the listbox lost its role", want)
		}
	}
	if strings.Contains(rowFn[1], "runLink(") {
		t.Error("the dialog's ticket row renders a run link: a suggestion opens no run (AC3)")
	}

	// D4: the page paints the plain click; a click the browser owns — a
	// modifier key, a middle button, a right button — is never hijacked.
	plain := regexp.MustCompile(`(?s)function plainClick\(ev\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if plain == nil {
		t.Fatal("app.js ships no plainClick guard")
	}
	for _, want := range []string{"ev.button === 0", "!ev.ctrlKey", "!ev.metaKey",
		"!ev.shiftKey", "!ev.altKey"} {
		if !strings.Contains(plain[1], want) {
			t.Errorf("plainClick guards no %s: a click the browser owns is hijacked (D4)", want)
		}
	}

	// The keyboard keeps its keys: an anchor answers Enter the web's own way,
	// and the page keeps the Space key the row carried as a button.
	space := regexp.MustCompile(`(?s)document\.addEventListener\("keydown", \(ev\) => \{\s*` +
		`if \(ev\.key !== " "(.*?)\n\}\);`).FindStringSubmatch(js)
	if space == nil {
		t.Fatal(`app.js ships no Space activation for a run link: the row lost the button's key`)
	}
	for _, want := range []string{`closest("a.run-link")`, "ev.preventDefault();", "link.click();"} {
		if !strings.Contains(space[1], want) {
			t.Errorf("the Space path carries no %s: the keyboard reaches no run", want)
		}
	}
	for _, list := range []string{"inbox-list", "board-rows", "kanban-columns",
		"timeline-lanes", "chat-mentions", "summary-needs", "summary-working",
		"detail-attempt-rows"} {
		handler := regexp.MustCompile(`(?s)\$\("` + list +
			`"\)\.addEventListener\("click", (?:async )?\(ev\) => \{(.*?)\n\}\);`).
			FindStringSubmatch(js)
		if handler == nil {
			t.Errorf("app.js ships no %s click handler", list)
			continue
		}
		if !strings.Contains(handler[1], "plainClick(ev)") {
			t.Errorf("the %s click path guards no plainClick(ev): it preventDefault-ed "+
				"every click, so Ctrl/Cmd and the middle click open no new tab (AC4)", list)
		}
	}

	// The Console's second list is gone (CDT-868 AC5): the page ships no mount
	// for it and app.js ships no handler for it.
	for _, retired := range []string{`id="ticket-groups"`, `$("ticket-groups")`} {
		if strings.Contains(js, retired) || strings.Contains(webAsset(t, "index.html"), retired) {
			t.Errorf("the page keeps the Console list's %s: the second runs list is gone (CDT-868 AC5)", retired)
		}
	}

	// The anchors wear the row's box: the box the button base rule and the
	// button UA carried moves to the one shared run-link rule, so the
	// conformance geometry of the row is the shipped one.
	block := cssBlock(t, css, "a.run-link")
	for _, want := range []string{"box-sizing: border-box", "margin: 0",
		"cursor: pointer", "text-decoration: none"} {
		if !strings.Contains(block, want) {
			t.Errorf("a.run-link carries no %s: the UA anchor box lands on the row", want)
		}
	}
	// The earlier-attempt link keeps the row spacing the button base rule gave
	// it on the detail's list.
	if !strings.Contains(cssBlock(t, css, "a.attempt-link"), "margin-top: var(--s-2)") {
		t.Error("a.attempt-link loses the detail list's top margin the button base rule carried")
	}
	// The phone's 44 px tap target keeps every converted row (CDT-788).
	tap := regexp.MustCompile(`(?m)^\s*(button[^\n]*min-height: var\(--l-44\); \})$`).
		FindStringSubmatch(css)
	if tap == nil {
		t.Fatal("style.css ships no 44 px tap-target rule")
	}
	for _, sel := range []string{".board-row", ".timeline-lane", ".phone-halt-card",
		".phone-halt-act", ".rt-opt", ".rt-chip", ".run-pick", "a.line", ".attempt-link"} {
		if !strings.Contains(tap[1], sel) {
			t.Errorf("the 44 px tap-target rule sheds %s: the row loses its phone tap target", sel)
		}
	}

	// SPEC-048's witnesses read the shipped markup, so the rail witness moves
	// with the anchor conversion in this change: it measures the anchor rows.
	witness := regexp.MustCompile(
		`(?s)document\.querySelectorAll\('#chat-mentions \[data-conf="chat-run-chip"\]'\)\);(.*?)\.length;`).
		FindStringSubmatch(webSourceFile(t, filepath.Join("conformance", "geometry.js")))
	if witness == nil {
		t.Fatal("geometry.js ships no chat mention chip witness")
	}
	if !strings.Contains(witness[1], `n.tagName !== "A"`) {
		t.Error(`the chat chip witness measures no anchor row: the witness stayed on the button (AC4)`)
	}
}

// AC5: a /runs/{run_id} route whose run the API does not serve renders the
// detail page's clear "run not found" state — named copy on the page, never a
// blank pane and never the API's refusal string as chrome.
func TestAnUnknownRunReadsRunNotFound(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	// The empty state rides the page's own markup, folded until the read says
	// the run is absent: its own crumb (Runs › <id>), the heading, one line of
	// copy, and a link back to Runs.
	if !strings.Contains(page, `<section id="detail-notfound-pane" class="notfound" hidden>`) {
		t.Error(`index.html mounts no #detail-notfound-pane empty state in the run detail`)
	}
	for _, want := range []string{
		`<a id="detail-notfound-back" class="b" href="/runs">Runs</a>`,
		`<span id="detail-notfound-crumb">—</span>`,
		`<h2 id="detail-notfound-heading">Run not found</h2>`,
		`<p id="detail-notfound-copy" class="notfound-copy"></p>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html's not-found pane carries no %s", want)
		}
	}
	if strings.Contains(page, "chief: unknown run") {
		t.Error("index.html wears the API's refusal string as chrome (D5)")
	}

	// The state is a real empty state, not a half-drawn run: no verb button
	// (the header's actions fold), the header's own crumb folds, and the
	// detail body — output, steer, premise, options, activity — folds with
	// it. The pane names the id the operator followed and one line says what
	// is missing.
	show := regexp.MustCompile(`(?s)function showRunNotFound\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if show == nil {
		t.Fatal("app.js ships no showRunNotFound state")
	}
	for _, want := range []string{
		`$("detail-notfound-pane").hidden = false;`,
		`$("detail").querySelector(".actions").hidden = true;`,
		`$("detail").querySelector(".detail-head .crumbs").hidden = true;`,
		`$("detail-body").hidden = true;`,
		`$("detail-notfound-crumb").textContent = id;`,
		"`No run in the journal has the id ${id}.`",
	} {
		if !strings.Contains(show[1], want) {
			t.Errorf("the run-not-found state ships no %s: the absence is not an empty state (D5)", want)
		}
	}
	// The state stops the run's own machinery before the pane paints, so an
	// absent run never reads further.
	for _, want := range []string{"stopOutputPoll();", "outputES.close();"} {
		if !strings.Contains(show[1], want) {
			t.Errorf("the run-not-found state carries no %s: an absent run must not read on", want)
		}
	}
	if strings.Contains(show[1], "unknown run") {
		t.Error("the run-not-found state quotes the API's refusal string (D5)")
	}

	// The state's restore re-reveals the whole shell — actions, crumb, and
	// body — so the next detail opens from the page a run's own opening drew.
	found := regexp.MustCompile(`(?s)function showRunFound\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if found == nil {
		t.Fatal("app.js ships no showRunFound restore")
	}
	for _, want := range []string{
		`$("detail-notfound-pane").hidden = true;`,
		`$("detail").querySelector(".actions").hidden = false;`,
		`$("detail").querySelector(".detail-head .crumbs").hidden = false;`,
		`$("detail-body").hidden = false;`,
	} {
		if !strings.Contains(found[1], want) {
			t.Errorf("showRunFound restores no %s: the next detail opens from a folded shell", want)
		}
	}

	// The state answers the detail read's 404, and every open clears it first.
	read := regexp.MustCompile(`(?s)async function readDetail\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if read == nil {
		t.Fatal("app.js ships no readDetail read")
	}
	for _, want := range []string{"status === 404", "showRunNotFound();", "return false;"} {
		if !strings.Contains(read[1], want) {
			t.Errorf("readDetail carries no %s: an absent run renders no named state", want)
		}
	}
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openDetail\(runID, focus = ""\) \{.*if \(!\(await readDetail\(\)\)\) return;`))
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function openDetail\(runID, focus = ""\) \{.*showRunFound\(\);`))
	// The read carries the status the state keys on.
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)async function getJSON\(path\) \{.*status = res\.status`))
	// The path's id is read through a decode that never throws: a typed path
	// the browser cannot decode names no run, so the raw text rides on and the
	// API's 404 answers the named state.
	dec := regexp.MustCompile(`(?s)function decodeRunID\(raw\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if dec == nil {
		t.Fatal("app.js ships no decodeRunID reader")
	}
	for _, want := range []string{"decodeURIComponent(raw)", "return raw;"} {
		if !strings.Contains(dec[1], want) {
			t.Errorf("decodeRunID carries no %s: a malformed path leaves the page with no read", want)
		}
	}
	mustMatch(t, "app.js", js,
		regexp.MustCompile(`(?s)function runForPath\(path\) \{.*decodeRunID\(m\[1\]\)`))
	// The heading is the page's mounted copy, and the state re-words no
	// heading beside a refusal: an absent run reads one named absence.
	if strings.Contains(show[1], `"Run not found"`) {
		t.Error("app.js words the not-found heading with a literal: the pane's mounted copy names it")
	}
}

// AC6: the API read contract does not grow. Every fetch in the routed page
// stays inside the registered-verb inventory and the product board's rank is
// the one CDT-790 ships (RUN_SORT_GROUPS; proved by TestTheUIReadsOnlyTheAPI
// and TestTheRunsGroupsGiveEveryStateOneBucket over the shipped bytes). This
// pin is the router's own clause: the router adds no read and no new surface.
func TestTheRouterAddsNoAPIRead(t *testing.T) {
	js := webAsset(t, "app.js")

	// The router names no fetch target of its own: paths are the page's, the
	// facts stay the /v1 endpoints'.
	for _, m := range regexp.MustCompile(`fetch\(\s*["\x60]([^"\x60]+)["\x60]`).
		FindAllStringSubmatch(js, -1) {
		if !strings.HasPrefix(m[1], "/v1/") {
			t.Errorf("the page fetches %q: every read stays a /v1 endpoint", m[1])
		}
	}
	if n := strings.Count(js, "new EventSource("); n != 2 {
		t.Errorf("the routed page opens %d streams, want the journal's one and the pane's one", n)
	}
	// CDT-790's one rank is the shipped rank: RUN_SORT_GROUPS derives from
	// RUNS_GROUPS, and the state-word rank stays retired.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`const RUN_SORT_GROUPS = RUNS_GROUPS\.map\(\(\[key\]\) => key\);`))
	for _, retired := range []string{"const STATE_ORDER", "function stateRank"} {
		if strings.Contains(js, retired) {
			t.Errorf("app.js ships %s: CDT-790 AC1 retires the state-word rank, so the "+
				"page ships one rank (RUN_SORT_GROUPS)", retired)
		}
	}
	// The deep-link paths are the only paths the router composes.
	for _, m := range regexp.MustCompile("= `/runs/[^`]*`;").FindAllString(js, -1) {
		if !strings.Contains(m, "pathForRun(") && !strings.Contains(m, "/runs/${") {
			t.Errorf("the router composes the path %s outside pathForRun", m)
		}
	}
}

// --- SPEC-045 ### CDT-811: only the actions and text the run's state fits ---

// headerVerb is one detail-header button as app.js's gateActions renders it.
// CDT-870 AC7 (amending CDT-811 AC2) fixes the row's shape: every verb the row
// ships is PRESENT AND VISIBLE, and a verb the state, the host's route, or the
// retry budget cannot take is `live: false` with its reason in `title` — the
// same words the row prints beside it. The pane's Answer verb
// (renderDetailAnswer, SPEC-045 ### CDT-813 AC3) and the fill law
// (renderDetailVerbFill) ride it as before. The lane runs no JS runtime, so the
// proof reads the shipped verdict through the lifted gate table (the
// CDT-763-C10 J4 pattern).
type headerVerb struct {
	verb    string
	visible bool
	live    bool
	title   string
	klass   string
}

func detailHeaderVerbs(t *testing.T, js string, r chief.RunDetail) []headerVerb {
	t.Helper()
	noRetries := jsStringConst(t, js, `const NO_RETRIES_LEFT = "([^"]+)"`)
	noRoute := jsStringConst(t, js, `const NO_RESUME_ROUTE = "([^"]+)"`)
	key := jsStateKey(r.State)
	if r.Halt != nil && r.Halt.Reason == "operator_halt" {
		key = "stopped"
	}
	parked := key == "halted" && r.Halt != nil && r.Halt.Reason == "workflow_halt"
	stalledHalt := stalledHaltFold(key, r.Halt)
	gate := jsGateActions(t, js)
	// renderDetailAnswer (CDT-813 AC3, kept visible by CDT-870 AC7) gates on
	// the page's one gate-halt reader, isGateHalt — a halt whose report names
	// the workflow gate — and leads the row with the pane's verb.
	answer := headerVerb{verb: "answer", visible: true, live: parked,
		title: fmt.Sprintf("answer is not valid from %s", key)}
	if parked {
		answer.title = jsStringConst(t, js, `const ANSWER_STEER_HINT = "([^"]+)"`)
	}
	out := make([]headerVerb, 0, len(gate)+1)
	out = append(out, answer)
	for _, a := range gate {
		allowed := containsString(a.from, key) || (a.parkedHaltToo && parked) ||
			(a.stalledHaltToo && stalledHalt)
		if allowed && a.exceptParked && parked {
			allowed = false
		}
		noResumeRoute := allowed && a.needsResumeRout && !r.ResumeSupported
		if noResumeRoute {
			allowed = false
		}
		spent := a.refusesSpentBudget && retryBudgetSpentReading(r)
		if allowed && spent {
			allowed = false
		}
		// AC7's reason ladder, in the shipped order: the route, the budget,
		// then the state.
		title := ""
		if !allowed {
			switch {
			case noResumeRoute:
				title = noRoute
			case spent:
				title = noRetries
			default:
				title = fmt.Sprintf("%s is not valid from %s", a.verb, key)
			}
		}
		out = append(out, headerVerb{verb: a.verb, visible: true,
			live: allowed, title: title})
	}
	// renderDetailVerbFill (SPEC-045 ### CDT-813 AC3, the operator's render-review
	// ruling): the header's fill token rides detailFillVerb's one verb — Answer
	// for a gate halt, Resume for every other run — and leaves the other fillable
	// verb. CDT-870 AC7 widens it: the fill rides the verb only while the gate
	// keeps it live, so a refused verb never wears the primary's fill. The lane
	// mirrors the shipped fold over the shipped markup.
	fill := "resume"
	if parked {
		fill = "answer"
	}
	for i := range out {
		out[i].klass = detailVerbClass(t, out[i].verb, fill, out[i].live)
	}
	return out
}

// detailVerbClass is the class one detail-header verb paints: the class
// index.html ships for it, with the fill token "p" kept only when the verb is the
// run's fill verb (renderDetailVerbFill toggles it on the pane's two fillable
// verbs and touches nothing else).
func detailVerbClass(t *testing.T, verb, fill string, live bool) string {
	t.Helper()
	page := webAsset(t, "index.html")
	shipped := regexp.MustCompile(`id="action-` + verb + `"[^>]*class="([^"]+)"`).
		FindStringSubmatch(page)
	if shipped == nil {
		t.Fatalf("index.html ships no class for the detail header's %s verb", verb)
	}
	var tokens []string
	for _, tok := range strings.Fields(shipped[1]) {
		if tok != "p" {
			tokens = append(tokens, tok)
		}
	}
	// CDT-870 AC7: the fill rides the verb only while the gate keeps it live.
	if verb == fill && live {
		tokens = append(tokens, "p")
	}
	return strings.Join(tokens, " ")
}

// filledHeaderVerbs names the verbs a header reading paints with the artboard's
// fill — the page's primary style.
func filledHeaderVerbs(verbs []headerVerb) []string {
	var out []string
	for _, v := range verbs {
		if v.visible && containsString(strings.Fields(v.klass), "p") {
			out = append(out, v.verb)
		}
	}
	return out
}

// headerVerbOf reads one verb out of a header reading.
func headerVerbOf(verbs []headerVerb, verb string) headerVerb {
	for _, v := range verbs {
		if v.verb == verb {
			return v
		}
	}
	return headerVerb{verb: verb, title: "the header ships no such verb"}
}

// factLineReading is app.js's factLine: the facts a row carries joined by the
// shipped separator, and the facts it carries no value for left out
// (SPEC-045 ### CDT-811 AC4).
func factLineReading(t *testing.T, js string, facts []string) string {
	t.Helper()
	body := regexp.MustCompile(`(?s)function factLine\(facts\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no factLine joiner")
	}
	sep := regexp.MustCompile(`\.filter\(Boolean\)\.join\("([^"]*)"\)`).
		FindStringSubmatch(body[1])
	if sep == nil {
		t.Fatal("factLine is not the empty-dropping joiner CDT-811 AC4 pins")
	}
	kept := []string{}
	for _, f := range facts {
		if f != "" {
			kept = append(kept, f)
		}
	}
	return strings.Join(kept, sep[1])
}

// gateNameReading is app.js's gateName: the halt's gate token, named.
func gateNameReading(gate string) string {
	if gate == "" {
		return ""
	}
	return strings.ToUpper(gate[:1]) + gate[1:]
}

// gatePaneHeadingReading is app.js's workflowHaltQuestion over a served gate
// halt: the ticket's title and the gate's name through the one joiner, never
// the gate's own question string (SPEC-045 ### CDT-811 AC3).
func gatePaneHeadingReading(t *testing.T, js string, r chief.RunDetail) string {
	t.Helper()
	prefix := jsStringConst(t, js, `const APPROVAL_WAIT_PREFIX = "([^"]+)"`)
	ask := fmt.Sprintf("the %s gate asks a question", gateNameReading(r.Halt.Gate))
	if strings.HasPrefix(r.Halt.Rationale, prefix) {
		ask = fmt.Sprintf("the %s gate waits for your answer", gateNameReading(r.Halt.Gate))
	}
	return factLineReading(t, js, []string{r.Title, ask})
}

// haltProseReading is app.js's decisionWhy over a gate halt: the halt's plain
// reading, an approval-wait card's answer, and the budget clause (SPEC-045
// ### CDT-811 AC3 keeps the gate's whole rationale in this body).
func haltProseReading(t *testing.T, js string, r chief.RunDetail) string {
	t.Helper()
	prefix := jsStringConst(t, js, `const APPROVAL_WAIT_PREFIX = "([^"]+)"`)
	why := fmt.Sprintf("the %s gate asks: %s", r.Halt.Gate, r.Halt.Rationale)
	if strings.HasPrefix(r.Halt.Rationale, prefix) {
		why = fmt.Sprintf("waiting for your answer at the %s gate: %s",
			r.Halt.Gate, strings.TrimPrefix(r.Halt.Rationale, prefix))
	}
	if r.Halt.Budget > 0 {
		return fmt.Sprintf("%s (%d of %d retries left).", why,
			r.Halt.Remaining, r.Halt.Budget)
	}
	return why + "."
}

// AC1: a run whose halt has spent its retries never offers an enabled Retry on
// any surface. The budget rides the one gate — the board's allowedActionsFor
// fold and the detail header's gateActions read the same verdict — so the
// header's Retry renders visible and disabled with "no retries left" as its
// tooltip, the decision card wears the tag it already words, and no surface
// makes Retry its primary. This amends CDT-809 AC3 on the parked gate halt:
// Answer stays the recommendation and Stop stays live. The live evidence: the
// CDT-809 driver's render review found Run detail offering Retry on a run with
// 0 of 0 retries left.
func TestARunWithNoRetriesLeftNeverOffersALiveRetry(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := boardRulesFor(t, js)

	// One reader for the verdict, and the halt the operator chose is exempt by
	// name: its budget is 0 by design and its fresh attempt is the ruled
	// recovery path (CDT-763-F2 ruling T5.6).
	reader := regexp.MustCompile(`(?s)function retryBudgetSpent\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if reader == nil {
		t.Fatal("app.js ships no retryBudgetSpent reader (AC1)")
	}
	for _, want := range []string{"!!r.halt", "r.halt.retry_remaining <= 0",
		"!isStoppedByYou(r)"} {
		if !strings.Contains(reader[1], want) {
			t.Errorf("retryBudgetSpent carries no %s: the budget verdict is not the halt's own (AC1)", want)
		}
	}
	if n := strings.Count(js, "retryBudgetSpent("); n < 3 {
		t.Errorf("app.js reads the budget verdict in %d places, want the gate's two folds "+
			"and the card's tag (AC1)", n)
	}
	if got := jsStringConst(t, js, `const NO_RETRIES_LEFT = "([^"]+)"`); got != "no retries left" {
		t.Errorf("the spent budget words itself %q, want the card's own %q", got, "no retries left")
	}
	// Both folds of the one gate read it.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function allowedActionsFor\(r\) \{.*`+
			`&& !\(a\.refusesSpentBudget && retryBudgetSpent\(r\)\)\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function gateActions\(detail\) \{.*`+
			`const spentBudget = action\.refusesSpentBudget && retryBudgetSpent\(detail\);`))
	// The refused verb stays visible and wears the disabled state and the budget
	// as its reason (CDT-870 AC7 retires the hiding; CDT-809 AC3's pane stays).
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function gateActions\(detail\) \{.*`+
			`if \(allowed && spentBudget\) \{\s*\n\s*allowed = false;\s*\n\s*\}`+
			`\s*\n\s*btn\.disabled = !allowed;\s*\n\s*btn\.title = allowed \? "" : `+
			`\(noRoute \? NO_RESUME_ROUTE : \(spentBudget \? NO_RETRIES_LEFT`))
	// The decision card's tag reads the same reader and the same words.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function choiceTag\(r, c, allowed, recommended\) \{.*`+
			`c\.verb === "retry" && retryBudgetSpent\(r\)\) return NO_RETRIES_LEFT;`))

	// The detail header's verdict, in Go over the served shapes.
	gateHalt := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-811-deep-links", State: "halted:workflow_halt", Ticket: "CDT-811",
		Halt: &chief.HaltReport{Reason: "workflow_halt", Gate: "ship",
			Rationale: "Approve the ship fold before the tag?",
			Budget:    0, Remaining: 0}},
		Title:           "Chief deep links",
		ResumeSupported: true}
	verbs := detailHeaderVerbs(t, js, gateHalt)
	retry := headerVerbOf(verbs, "retry")
	if !retry.visible || retry.live || retry.title != "no retries left" {
		t.Errorf("the 0-of-0 halt's Retry renders %+v: the header keeps the button, "+
			"disabled, and words the budget as its reason (AC1)", retry)
	}
	if stop := headerVerbOf(verbs, "stop"); !stop.visible || !stop.live {
		t.Errorf("the parked halt's Stop renders %+v: Stop stays live at the halt (AC1)", stop)
	}

	// A halted run with a retry left keeps the live Retry.
	stalled := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-812-quiet", State: "halted:stalled", Ticket: "CDT-812",
		Halt: &chief.HaltReport{Reason: "stalled", Budget: 2, Remaining: 1}},
		ResumeSupported: true}
	if got := headerVerbOf(detailHeaderVerbs(t, js, stalled), "retry"); !got.visible ||
		!got.live || got.title != "" {
		t.Errorf("the run with 1 of 2 retries left renders Retry %+v: the live verb stays (AC1)", got)
	}
	// The run the operator stopped keeps its fresh attempt (ruling T5.6), and a
	// failed run carries no budget to spend.
	stopped := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-813-stopped", State: "halted:operator_halt", Ticket: "CDT-813",
		Halt: &chief.HaltReport{Reason: "operator_halt", Budget: 0, Remaining: 0}},
		ResumeSupported: true}
	if got := headerVerbOf(detailHeaderVerbs(t, js, stopped), "retry"); !got.visible || !got.live {
		t.Errorf("the run the operator stopped renders Retry %+v: the fresh attempt is "+
			"its recovery path (T5.6, AC1)", got)
	}
	failed := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-814-failed", State: "failed", Ticket: "CDT-814"},
		ResumeSupported: true}
	if got := headerVerbOf(detailHeaderVerbs(t, js, failed), "retry"); !got.visible || !got.live {
		t.Errorf("the failed run renders Retry %+v: it names no halt and spends no budget (AC1)", got)
	}

	// No surface makes Retry the primary, and no surface's verb row carries it,
	// for every run the shipped dataset shows with a spent budget.
	gate := jsGateActions(t, js)
	labels := jsChoiceLabels(t, js)
	order := jsChoiceVerbs(t, js)
	checked := 0
	for _, r := range summaryFixtureRows(t) {
		if !retryBudgetSpentReading(r) {
			continue
		}
		checked++
		b := inboxReading{row: r, key: jsStateKey(r.State)}
		for _, v := range surfaceVerbOrder(rules, b) {
			if v == "retry" {
				t.Errorf("%s: a surface draws Retry on a run with its budget spent (AC1)", r.RunID)
			}
		}
		if got := primaryLabelFor(gate, labels, order, r); got == labels["retry"] {
			t.Errorf("%s: the card's primary slot is %q on a run with its budget spent (AC1)",
				r.RunID, got)
		}
		if got := chatCardVerbs(rules, b); containsString(got, labels["retry"]) {
			t.Errorf("%s: the chat card draws Retry on a run with its budget spent (AC1)", r.RunID)
		}
		if got := consoleVerbLabels(rules, b); containsString(got, labels["retry"]) {
			t.Errorf("%s: the Console's acts row draws Retry on a run with its budget spent (AC1)",
				r.RunID)
		}
	}
	if checked == 0 {
		t.Fatal("the shipped dataset depicts no spent-budget run: AC1 pins nothing")
	}
}

// AC2: the visible-disabled Resume reading (CDT-763-C10 ruling J4) is the
// halted pane's answer and never paints a live run. A run the journal calls
// running shows Stop as the detail header's only action, and a claimed run
// reads the same way. The live evidence: the CDT-809 driver's render review
// found Resume as the primary action on a Running run's detail.
func TestARunningRunsDetailNeverOffersResume(t *testing.T) {
	js := webAsset(t, "app.js")

	// CDT-870 AC7 amends the reading: the row names no state set of its own.
	// Every verb ships visible and the row's verdict is the gate's verdict,
	// read once from the shipped gate table.
	if strings.Contains(js, "RESUME_READING_STATES") {
		t.Error("the action row keeps a second state set beside the gate table (AC7)")
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function gateActions\(detail\) \{.*`+
			`const state = detail \? gateState\(detail\) : "";.*btn\.disabled = !allowed;`))

	// A live run's header is the gate's answer alone: the verbs it admits are
	// live, and no Resume beside them. SPEC-054 AC7 adds the park to a running
	// run's answer; a claimed run records no runner to park, so it keeps Stop
	// alone. AC7: every verb of the row is visible; only the admitted ones are
	// live.
	for _, tc := range []struct{ state, want string }{
		{"running", "stop,suspend"},
		{"claimed", "stop"},
	} {
		verbs := detailHeaderVerbs(t, js, chief.RunDetail{
			RunStatus:       chief.RunStatus{RunID: "cdt-815-live", State: tc.state, Ticket: "CDT-815"},
			ResumeSupported: true})
		var shown []string
		for _, v := range verbs {
			if !v.visible {
				t.Errorf("the %s detail header hides %s: AC7 keeps every verb visible",
					tc.state, v.verb)
			}
			if v.live {
				shown = append(shown, v.verb)
			}
		}
		if strings.Join(shown, ",") != tc.want {
			t.Errorf("the %s detail header shows %v, want the live run's %q alone (AC2)",
				tc.state, shown, tc.want)
		}
		if stop := headerVerbOf(verbs, "stop"); !stop.live {
			t.Errorf("the %s detail header's Stop is %+v: the live run's primary stays "+
				"pressable (AC2)", tc.state, stop)
		}
	}

	// The halt keeps the J4 reading: the gate refused Resume, so the pane shows
	// it visible, disabled, and titled with the gate's own refusal. AC7 names
	// the refusal by its cause: the host's missing route, then the spent budget,
	// then the state word.
	for _, tc := range []struct {
		name  string
		route bool
		live  bool
		want  string
	}{
		// The gate refuses the host with no route, and AC7 names that refusal.
		{"no resume route", false, false, "no resume route"},
		// The gate admits the halt that has a route: the verb is live and
		// carries no refusal.
		{"a host with the route", true, true, ""},
	} {
		halt := chief.RunDetail{RunStatus: chief.RunStatus{
			RunID: "cdt-816-lease", State: "halted:lease_lost", Ticket: "CDT-816",
			Halt: &chief.HaltReport{Reason: "lease_lost", Budget: 1, Remaining: 1}},
			ResumeSupported: tc.route}
		got := headerVerbOf(detailHeaderVerbs(t, js, halt), "resume")
		if !got.visible || got.live != tc.live || got.title != tc.want {
			t.Errorf("the halted run's Resume renders %+v on %s: the pane keeps the "+
				"visible reading with the gate's own verdict and typed refusal "+
				"(J4, AC2, AC7)", got, tc.name)
		}
	}
}

// AC3: the Needs-you pane's heading for a run parked at a gate names the
// ticket's title and the gate, and prints the gate's internal question string
// nowhere. The full rationale — an approval-wait card's answer included
// (CDT-731 AC4/D7) — stays in the Why-it-halted body. The other states keep
// their shipped headings (proved by TestTheBoardAsksTheWorkflowHaltsQuestion).
func TestTheGateHaltPaneHeadingNamesTheTicketAndTheGate(t *testing.T) {
	js := webAsset(t, "app.js")

	// The heading composes the two facts through the one joiner, off the page's
	// own title reader, and never interpolates the card's rationale.
	head := regexp.MustCompile(`(?s)function workflowHaltQuestion\(r, card\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if head == nil {
		t.Fatal("app.js ships no workflowHaltQuestion heading (AC3)")
	}
	for _, want := range []string{"factLine([runHeading(r), ask])", "gateName(card.gate)"} {
		if !strings.Contains(head[1], want) {
			t.Errorf("the pane's heading carries no %s: the heading is not the ticket "+
				"and the gate (AC3)", want)
		}
	}
	if strings.Contains(head[1], "card.rationale}") {
		t.Error("the pane's heading interpolates the gate's rationale string (AC3)")
	}

	ask := func(gate string, rationale string) chief.RunDetail {
		return chief.RunDetail{RunStatus: chief.RunStatus{
			RunID: "cdt-811-deep-links", State: "halted:workflow_halt",
			Ticket: "CDT-811",
			Halt: &chief.HaltReport{Reason: "workflow_halt", Gate: gate,
				Rationale: rationale, Budget: 0, Remaining: 0}},
			Title: "Chief deep links"}
	}
	plain := ask("ship", "Approve the ship fold before the tag?")
	if got, want := gatePaneHeadingReading(t, js, plain),
		"Chief deep links · the Ship gate asks a question"; got != want {
		t.Errorf("the gate halt's pane heading is %q, want %q (AC3)", got, want)
	}
	if strings.Contains(gatePaneHeadingReading(t, js, plain), plain.Halt.Rationale) {
		t.Error("the pane's heading prints the gate's question string (AC3)")
	}
	// The rationale stays in the body the pane prints under the heading.
	why := haltProseReading(t, js, plain)
	if !strings.Contains(why, plain.Halt.Rationale) {
		t.Errorf("the Why-it-halted body is %q: the gate's rationale left the pane (AC3)", why)
	}

	// An approval-wait card words the heading as the wait, and its
	// answer-remainder rides the body (CDT-731 AC4/D7).
	wait := ask("ship", "approval-wait: the driver's ruling on the bump class")
	if got, want := gatePaneHeadingReading(t, js, wait),
		"Chief deep links · the Ship gate waits for your answer"; got != want {
		t.Errorf("the approval-wait heading is %q, want %q (AC3)", got, want)
	}
	if body := haltProseReading(t, js, wait); !strings.Contains(body,
		"the driver's ruling on the bump class") {
		t.Errorf("the approval-wait body is %q: the answer the card waits for left "+
			"the pane (AC3)", body)
	}

	// A run the journal gives no title reads the gate clause alone: the joiner
	// drops the absent fact, so the heading never leads on a separator.
	untitled := plain
	untitled.Title = ""
	if got, want := gatePaneHeadingReading(t, js, untitled),
		"the Ship gate asks a question"; got != want {
		t.Errorf("the title-less gate halt reads %q, want %q (AC3)", got, want)
	}
}

// AC4: no header on any screen ends with a bare separator. Every header line
// composes its facts through the one joiner that drops the facts the record
// does not carry, so the Timeline's day, run count, and node line never leave
// a trailing " ·" when the node line is empty.
func TestNoHeaderLineEndsOnABareSeparator(t *testing.T) {
	js := webAsset(t, "app.js")

	// The unit fold: the empty trailing item, the all-empty line, and the
	// full line, through the shipped joiner.
	if got, want := factLineReading(t, js,
		[]string{"Wed 25 Nov", "3 runs", ""}), "Wed 25 Nov · 3 runs"; got != want {
		t.Errorf("the header line with an empty trailing fact is %q, want %q (AC4)", got, want)
	}
	if got := factLineReading(t, js, []string{"Wed 25 Nov", "", ""}); got != "Wed 25 Nov" {
		t.Errorf("the header line with two empty facts is %q, want the one fact (AC4)", got)
	}
	if got := factLineReading(t, js, []string{"", "", ""}); got != "" {
		t.Errorf("the header line with no facts is %q, want the empty line (AC4)", got)
	}
	if got := factLineReading(t, js,
		[]string{"Wed 25 Nov", "3 runs", "chiefd · 1 node"}); got != "Wed 25 Nov · 3 runs · chiefd · 1 node" {
		t.Errorf("the full header line is %q (AC4)", got)
	}

	// The Timeline's data line composes through the joiner, and the pane's key
	// line keeps doing so.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderTimeline\(rows\) \{.*\$\("timeline-count"\)\.textContent =\s*factLine\(\[`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("decision-slug"\)\.textContent = factLine\(`))

	// No header data line hand-joins its last fact: a template literal that
	// ends on an interpolation prints a bare separator whenever that fact is
	// absent, which is the reading this AC retires.
	for _, m := range regexp.MustCompile(
		`\$\("[a-z-]+"\)\.textContent = `+"`"+`([^`+"`"+`]*)`+"`"+`;`).
		FindAllStringSubmatch(js, -1) {
		if strings.Contains(m[1], " · ") && strings.HasSuffix(m[1], "}") {
			t.Errorf("the header line %q ends on an interpolated fact: the joiner drops "+
				"an absent fact, the template leaves the separator (AC4)", m[1])
		}
	}
}

// --- The fold cascade (CDT-811 QA bounce 1) -----------------------------
//
// The page folds a box by setting its hidden attribute, and style.css states
// that fold. A component display rule that outranks the fold paints a folded
// box: the render pass caught it on the run detail's verb row, where .b's
// display rule sits after the fold at equal weight, so a running run's folded
// Retry button paints greyed. AC2 gives the running header Stop alone.
//
// The scan below is the paint-level pin. It reads the shipped page into a
// tree, matches every shipped rule against every box that can carry the
// attribute, and asks the cascade the question the engine asks: does a rule
// that folds the box win over every rule that gives it a display?

// cssCascadeRule is one selector/body pair of the shipped stylesheet, with the
// byte offset of its opening brace so the cascade follows the file.
type cssCascadeRule struct {
	selector string
	body     string
	offset   int
}

// cssNode is one element of the shipped page: its tag, the attributes the scan
// models, its place in the file, and its family.
type cssNode struct {
	tag     string
	id      string
	classes []string
	conf    string
	attrs   string
	line    int
	parent  *cssNode
	prev    *cssNode
	kids    []*cssNode
}

var (
	cssCommentRe    = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssAtomRe       = regexp.MustCompile(`\[[^\]]*\]|::?[a-z-]+(?:\([^)]*\))?|#[\w-]+|\.[\w-]+|\*|[a-zA-Z][\w-]*`)
	cssTagRe        = regexp.MustCompile(`(?is)<(/?)([a-z][a-z0-9-]*)((?:"[^"]*"|[^>"])*)>`)
	cssIDAttrRe     = regexp.MustCompile(`(?i)\bid="([^"]*)"`)
	cssClassAttrRe  = regexp.MustCompile(`(?i)\bclass="([^"]*)"`)
	cssConfAttrRe   = regexp.MustCompile(`\bdata-conf="([^"]*)"`)
	cssHiddenAttrRe = regexp.MustCompile(`(^|\s)hidden(\s|$|=)`)
	cssScriptRe     = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`)
	cssStyleRe      = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
	cssDataViewRe   = regexp.MustCompile(`\[data-view="([^"]+)"\]`)
	jsHiddenIDRe    = regexp.MustCompile(`\$\("([a-z0-9-]+)"\)\.hidden`)
	jsHiddenSelRe   = regexp.MustCompile(`querySelector\("([^"]+)"\)\.hidden`)
	jsViewFoldRe    = regexp.MustCompile(`\$\("([a-z0-9-]+)"\)\.hidden = view !== "([a-z-]+)"`)
	jsViewsRowRe    = regexp.MustCompile(`\["([\w-]+)",\s*"[\w-]+",\s*"([\w-]*)"\]`)
	jsViewsTableRe  = regexp.MustCompile(`(?s)const VIEWS = \[.*?\];`)
)

// cssVoidElements are the tags that never hold a child.
var cssVoidElements = map[string]bool{"area": true, "base": true, "br": true,
	"col": true, "embed": true, "hr": true, "img": true, "input": true,
	"link": true, "meta": true, "param": true, "source": true, "track": true,
	"wbr": true}

// cssBlanked returns the stylesheet with every comment replaced by spaces. The
// length is preserved, so a rule's byte offset still names its shipped line.
func cssBlanked(css string) string {
	out := []byte(css)
	for _, span := range cssCommentRe.FindAllStringIndex(css, -1) {
		for i := span[0]; i < span[1]; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	return string(out)
}

// cssCascadeRules returns the stylesheet's style rules in file order. An
// at-rule's own block is skipped, so a rule nested in a media or supports
// query keeps the cascade weight of its selector alone.
func cssCascadeRules(css string) []cssCascadeRule {
	type open struct {
		selector string
		offset   int
	}
	text := cssBlanked(css)
	var stack []open
	var rules []cssCascadeRule
	var cur strings.Builder
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '{':
			stack = append(stack, open{strings.TrimSpace(cur.String()), i})
			cur.Reset()
		case '}':
			body := cur.String()
			cur.Reset()
			if len(stack) == 0 {
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.selector == "" || strings.HasPrefix(top.selector, "@") {
				continue
			}
			rules = append(rules, cssCascadeRule{top.selector, body, top.offset})
		default:
			cur.WriteByte(text[i])
		}
	}
	return rules
}

// cssLine names the shipped line of a rule, counted from its opening brace in
// the comment-blanked stylesheet, whose byte offsets match the shipped file.
func cssLine(text string, offset int) int {
	return strings.Count(text[:offset], "\n") + 1
}

// cssSpecificity returns the cascade weight (ids, classes, elements) of the
// heaviest comma part of a selector. A :not() gate counts its inner attribute
// twice over, which is the strict reading: it asks a gate to win by weight,
// never by the ordering it was written to avoid.
func cssSpecificity(selector string) [3]int {
	var best [3]int
	for _, part := range strings.Split(selector, ",") {
		var s [3]int
		for _, atom := range cssAtomRe.FindAllString(part, -1) {
			switch {
			case strings.HasPrefix(atom, "#"):
				s[0]++
			case strings.HasPrefix(atom, "."), strings.HasPrefix(atom, "["):
				s[1]++
			case strings.HasPrefix(atom, ":"):
				s[1] += 1 + strings.Count(atom, "[")
			case atom == "*":
			default:
				s[2]++
			}
		}
		if cssWeighsMore(s, best) {
			best = s
		}
	}
	return best
}

// cssWeighsMore reports whether cascade weight a beats weight b outright.
func cssWeighsMore(a, b [3]int) bool {
	return a[0] > b[0] || (a[0] == b[0] &&
		(a[1] > b[1] || (a[1] == b[1] && a[2] > b[2])))
}

// cssDisplays returns the display values one rule body states.
func cssDisplays(body string) []string {
	var out []string
	for _, decl := range strings.Split(body, ";") {
		decl = strings.TrimSpace(decl)
		if !strings.HasPrefix(decl, "display:") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(decl, "display:"))
		value = strings.TrimSpace(strings.TrimSuffix(value, "}"))
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

// cssPageTree reads the shipped page into elements with their family links, in
// document order. Comments, scripts, and inline styles are blanked first, so a
// comparison inside app.js is never read as a tag.
func cssPageTree(page string) []*cssNode {
	marked := cssStyleRe.ReplaceAllString(cssScriptRe.ReplaceAllString(
		cssCommentRe.ReplaceAllString(page, ""), ""), "")
	var nodes []*cssNode
	var cur *cssNode
	for _, m := range cssTagRe.FindAllStringSubmatchIndex(marked, -1) {
		tag := strings.ToLower(marked[m[4]:m[5]])
		if marked[m[2]:m[3]] == "/" {
			for n := cur; n != nil; n = n.parent {
				if n.tag == tag {
					cur = n.parent
					break
				}
			}
			continue
		}
		n := &cssNode{tag: tag, attrs: marked[m[6]:m[7]],
			line: strings.Count(marked[:m[0]], "\n") + 1, parent: cur}
		if loc := cssIDAttrRe.FindStringSubmatchIndex(n.attrs); loc != nil {
			n.id = n.attrs[loc[2]:loc[3]]
		}
		if loc := cssClassAttrRe.FindStringSubmatchIndex(n.attrs); loc != nil {
			n.classes = strings.Fields(n.attrs[loc[2]:loc[3]])
		}
		if loc := cssConfAttrRe.FindStringSubmatchIndex(n.attrs); loc != nil {
			n.conf = n.attrs[loc[2]:loc[3]]
		}
		if cur != nil {
			if len(cur.kids) > 0 {
				n.prev = cur.kids[len(cur.kids)-1]
			}
			cur.kids = append(cur.kids, n)
		}
		nodes = append(nodes, n)
		if !cssVoidElements[n.tag] && !strings.HasSuffix(strings.TrimSpace(n.attrs), "/") {
			cur = n
		}
	}
	return nodes
}

// cssNodeLabel names an element the way the page names it: #id, then its
// classes, then its data-conf marker.
func cssNodeLabel(n *cssNode) string {
	name := ""
	if n.id != "" {
		name += "#" + n.id
	}
	for _, class := range n.classes {
		name += "." + class
	}
	if n.conf != "" {
		name += "[data-conf=" + n.conf + "]"
	}
	return name
}

// cssPartSteps splits one comma part into its compounds and the combinator that
// precedes each of them (' ', '>', '+', '~'; 0 for the first).
func cssPartSteps(part string) ([]byte, []string) {
	var combs []byte
	var compounds []string
	var cur strings.Builder
	pending := byte(0)
	depth := 0
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			compounds = append(compounds, s)
			combs = append(combs, pending)
			pending = 0
			cur.Reset()
		}
	}
	for _, r := range part {
		switch {
		case r == '[' || r == '(':
			depth++
			cur.WriteRune(r)
		case r == ']' || r == ')':
			if depth > 0 {
				depth--
			}
			cur.WriteRune(r)
		case depth == 0 && (r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '>'):
			ancestor := r == '>'
			flush()
			if ancestor {
				pending = '>'
			} else {
				pending = ' '
			}
		case depth == 0 && (r == '+' || r == '~'):
			flush()
			pending = byte(r)
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return combs, compounds
}

// cssSelectorMatches reports whether a shipped selector names one element of the
// shipped page, ancestors and all.
func cssSelectorMatches(selector string, n *cssNode) bool {
	for _, part := range strings.Split(selector, ",") {
		combs, compounds := cssPartSteps(part)
		if len(compounds) == 0 {
			continue
		}
		if cssMatchStep(compounds, combs, len(compounds)-1, n) {
			return true
		}
	}
	return false
}

// cssMatchStep matches the compounds right to left, the way an engine does.
func cssMatchStep(compounds []string, combs []byte, i int, n *cssNode) bool {
	if n == nil || !cssCompoundMatches(compounds[i], n) {
		return false
	}
	if i == 0 {
		return true
	}
	switch combs[i] {
	case '>':
		return cssMatchStep(compounds, combs, i-1, n.parent)
	case '+':
		return cssMatchStep(compounds, combs, i-1, n.prev)
	case '~':
		if n.parent == nil {
			return false
		}
		for _, sib := range n.parent.kids {
			if sib == n {
				return false
			}
			if cssMatchStep(compounds, combs, i-1, sib) {
				return true
			}
		}
		return false
	default:
		for a := n.parent; a != nil; a = a.parent {
			if cssMatchStep(compounds, combs, i-1, a) {
				return true
			}
		}
		return false
	}
}

// cssCompoundMatches reports whether one compound selector names the element. A
// state pseudo-class or an attribute the scan does not model is assumed to
// match, so the scan stays strict.
func cssCompoundMatches(compound string, n *cssNode) bool {
	for _, atom := range cssAtomRe.FindAllString(compound, -1) {
		switch {
		case strings.HasPrefix(atom, ":"):
			continue
		case strings.HasPrefix(atom, "["):
			inner := atom[1 : len(atom)-1]
			name := strings.TrimSpace(inner)
			value := ""
			if i := strings.IndexAny(name, "=~^$|*"); i >= 0 {
				value = strings.Trim(strings.TrimSpace(name[i+1:]), "\"'")
				name = strings.TrimSpace(name[:i])
			}
			if name == "hidden" {
				continue // every box the scan reads can carry it
			}
			if name != "data-conf" {
				continue
			}
			if n.conf == "" || (value != "" && n.conf != value) {
				return false
			}
		case strings.HasPrefix(atom, "."):
			if !strings.Contains(" "+strings.Join(n.classes, " ")+" ", " "+atom[1:]+" ") {
				return false
			}
		case strings.HasPrefix(atom, "#"):
			if n.id != atom[1:] {
				return false
			}
		case atom == "*":
			continue
		default:
			if !strings.EqualFold(atom, n.tag) {
				return false
			}
		}
	}
	return true
}

// cssViewGates returns the body[data-view] value app.js pairs with each folded
// box: showView writes the value and folds that view's section in one breath,
// so a rule gated on the value cannot paint the folded box.
func cssViewGates(js string) map[string]string {
	gates := map[string]string{}
	for _, m := range jsViewFoldRe.FindAllStringSubmatch(js, -1) {
		gates[m[1]] = m[2]
	}
	table := jsViewsTableRe.FindString(js)
	for _, m := range jsViewsRowRe.FindAllStringSubmatch(table, -1) {
		if m[2] != "" {
			gates[m[2]] = m[1]
		}
	}
	return gates
}

// cssRuleIsViewGated reports whether every ancestor condition of the rule's
// subject names the paired view value.
func cssRuleIsViewGated(selector string, n *cssNode, gates map[string]string) bool {
	want, ok := gates[n.id]
	if !ok || n.id == "" {
		return false
	}
	for _, part := range strings.Split(selector, ",") {
		combs, compounds := cssPartSteps(part)
		if len(compounds) < 2 || !cssMatchStep(compounds, combs, len(compounds)-1, n) {
			continue
		}
		gated := true
		for _, ancestor := range compounds[:len(compounds)-1] {
			m := cssDataViewRe.FindStringSubmatch(ancestor)
			if m == nil || m[1] != want {
				gated = false
				break
			}
		}
		if gated {
			return true
		}
	}
	return false
}

// cssFoldTargets returns every element of the shipped page that can carry the
// hidden attribute: the boxes the markup folds and the boxes app.js folds.
func cssFoldTargets(t *testing.T, page, js string) []*cssNode {
	t.Helper()
	nodes := cssPageTree(page)
	if len(nodes) < 100 {
		t.Fatalf("the fold scan read %d elements from index.html: the parser is off", len(nodes))
	}
	byID := map[string]*cssNode{}
	for _, n := range nodes {
		if n.id != "" && byID[n.id] == nil {
			byID[n.id] = n
		}
	}
	targets := map[*cssNode]bool{}
	for _, n := range nodes {
		if cssHiddenAttrRe.MatchString(n.attrs) {
			targets[n] = true
		}
	}
	for _, m := range jsHiddenIDRe.FindAllStringSubmatch(js, -1) {
		if n := byID[m[1]]; n != nil {
			targets[n] = true // mounting is pinned by TestTheServedPageMountsEveryIdTheScriptReachesFor
		}
	}
	for _, m := range jsHiddenSelRe.FindAllStringSubmatch(js, -1) {
		for _, n := range nodes {
			if cssSelectorMatches(m[1], n) {
				targets[n] = true
			}
		}
	}
	var list []*cssNode
	for _, n := range nodes {
		if targets[n] {
			list = append(list, n)
		}
	}
	if len(list) == 0 {
		t.Fatal("the fold scan finds no folded element in the shipped page")
	}
	return list
}

// AC2 (CDT-811): a folded control does not paint. For every box the page can
// fold, the scan reads the shipped cascade and asks what the engine asks: does
// a rule that folds the box win over every rule that gives it a display? The
// verb row is the case the render pass caught — a running run's header leads
// with Stop alone, so a folded Retry must leave the paint.
func TestAFoldedControlNeverPaints(t *testing.T) {
	css := webAsset(t, "style.css")
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")
	text := cssBlanked(css)
	rules := cssCascadeRules(css)
	if len(rules) < 100 {
		t.Fatalf("the fold scan read %d rules from style.css: the parser is off", len(rules))
	}

	var folds []cssCascadeRule
	for _, rule := range rules {
		if !strings.Contains(rule.selector, "[hidden]") {
			continue
		}
		for _, value := range cssDisplays(rule.body) {
			if value == "none" {
				folds = append(folds, rule)
				break
			}
		}
	}
	if len(folds) == 0 {
		t.Fatal("style.css states no [hidden] fold rule")
	}

	gates := cssViewGates(js)
	for _, n := range cssFoldTargets(t, page, js) {
		label := fmt.Sprintf("index.html:%d <%s%s>", n.line, n.tag, cssNodeLabel(n))
		reached := false
		for _, fold := range folds {
			if cssSelectorMatches(fold.selector, n) {
				reached = true
				break
			}
		}
		if !reached {
			t.Errorf("no fold rule reaches %s: the box carries the attribute and "+
				"nothing folds it in the cascade", label)
			continue
		}
		for _, rule := range rules {
			if strings.Contains(rule.selector, ":not([hidden])") {
				continue // an open rule gated on the fold cannot paint a folded box
			}
			if cssRuleIsViewGated(rule.selector, n, gates) {
				continue // app.js pairs that view value with the fold
			}
			if !cssSelectorMatches(rule.selector, n) {
				continue
			}
			weight := cssSpecificity(rule.selector)
			for _, value := range cssDisplays(rule.body) {
				if value == "none" {
					continue
				}
				beaten := false
				for _, fold := range folds {
					if !cssSelectorMatches(fold.selector, n) {
						continue
					}
					if cssWeighsMore(cssSpecificity(fold.selector), weight) ||
						(cssSpecificity(fold.selector) == weight && fold.offset > rule.offset) {
						beaten = true
						break
					}
				}
				if !beaten {
					t.Errorf("%s carries the hidden attribute and still paints: the rule at "+
						"style.css:%d (%s) states display: %s at weight %v and no fold rule outranks it (AC2)",
						label, cssLine(text, rule.offset), rule.selector, value, weight)
				}
			}
		}
	}
}

// --- SPEC-045 ### CDT-813: the phase trail, the window's lane set, the gate
// halt's Answer, and the word-boundary reason line -------------------------

// stageBarWords lifts the shipped STAGE_WORDS table.
func stageBarWords(t *testing.T, js string) []string {
	t.Helper()
	return jsStringArray(t, js, `(?s)const STAGE_WORDS = \[(.*?)\];`)
}

// ladderWords lifts the shipped TIMELINE_LADDER_WORDS table: the served phase
// ladder mapped onto the stage ladder's words. A `STAGE_WORDS[n]` value is read
// as the n-th word, the way app.js resolves it.
func ladderWords(t *testing.T, js string) map[string]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const TIMELINE_LADDER_WORDS = \{(.*?)\n\};`).
		FindStringSubmatch(js)
	if block == nil {
		t.Fatal("app.js ships no TIMELINE_LADDER_WORDS table (AC1)")
	}
	words := stageBarWords(t, js)
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w+): (?:STAGE_WORDS\[(\d+)\]|"([^"]+)")`).
		FindAllStringSubmatch(block[1], -1) {
		if m[2] != "" {
			at, err := strconv.Atoi(m[2])
			if err != nil || at < 0 || at >= len(words) {
				t.Fatalf("TIMELINE_LADDER_WORDS names the rung %q for %s, outside the six-word ladder",
					m[2], m[1])
			}
			out[m[1]] = words[at]
			continue
		}
		out[m[1]] = m[3]
	}
	if len(out) == 0 {
		t.Fatal("TIMELINE_LADDER_WORDS spells no ladder rung (AC1)")
	}
	return out
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-812 AC3 — the Stop after a ship renders shipped
// ---------------------------------------------------------------------------

// jsIconKeys lifts app.js's stateIconKey mapping: the state keys that wear each
// icon, in the table's own order. The lane ships no JS runtime, so the icon
// rule is read off the shipped reader (the same rule readInbox applies to rows).
func jsIconKeys(t *testing.T, js string) map[string]string {
	t.Helper()
	body := regexp.MustCompile(`(?s)function stateIconKey\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no stateIconKey reader")
	}
	out := map[string]string{}
	for _, m := range regexp.MustCompile(
		`if \(k === "([^"]+)"(?:\s*\|\|\s*k === "([^"]+)")?\)\s*return "([^"]+)";`).
		FindAllStringSubmatch(body[1], -1) {
		out[m[1]] = m[3]
		if m[2] != "" {
			out[m[2]] = m[3]
		}
	}
	if len(out) == 0 {
		t.Fatal("stateIconKey maps no state key to an icon")
	}
	return out
}

// AC1 (CDT-813, carrier moved by CDT-872): the phase trail is one fixed mapping
// from the served `phase` ladder (chief/board.go's currentPhase, the derived
// ladder) to the stage ladder's words. CDT-872 retires the Today working card's
// static six-segment bar, so the carrier is the Timeline lane: one box per phase
// in the lane's own order, the current phase's box marked, the run that serves no
// phase left on the lane's neutral bar. The live evidence stays the CDT-811
// render review's: a phase the page has must never read as no phase.
func TestThePhaseLadderSpellsTheRunPhaseOnTheTimelineLane(t *testing.T) {
	js := webAsset(t, "app.js")

	// One fixed mapping, in the ladder's own order: the six rungs name the six
	// stage words, and `wrap` is the rung past the ladder's last word, so the
	// whole trail reads lit and the lane gains no seventh stage word.
	ladder := ladderWords(t, js)
	words := stageBarWords(t, js)
	for _, rung := range []struct{ name, word string }{
		{"claim", "Scope"}, {"plan", "Plan"}, {"implement", "Build"},
		{"review", "Tech Lead review"}, {"qa", "QA"}, {"ship", "Ship"},
	} {
		if ladder[rung.name] != rung.word {
			t.Errorf("the ladder's %q rung spells %q, want %q (AC1)",
				rung.name, ladder[rung.name], rung.word)
		}
	}
	if ladder["wrap"] == words[len(words)-1] {
		t.Errorf("the ladder spells `wrap` %q, the ladder's last word: wrap is the rung "+
			"past it (AC1)", ladder["wrap"])
	}
	if len(words) != 6 {
		t.Errorf("the stage ladder carries %d words, want six (AC1)", len(words))
	}

	// The lane words one phase from that mapping and nothing else: the served
	// phase word first, the numeric stage's word for a record that names only
	// the number, and no word for a record that names neither.
	reader := regexp.MustCompile(`(?s)function timelinePhaseWord\(record\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if reader == nil {
		t.Fatal("app.js ships no timelinePhaseWord reader (AC1)")
	}
	for _, want := range []string{"record.phase", "record.payload && record.payload.phase",
		"TIMELINE_LADDER_WORDS[word] || word", `Number.isInteger(stage)`,
		"stage < STAGE_WORDS.length", "return STAGE_WORDS[stage];", `return "";`} {
		if !strings.Contains(reader[1], want) {
			t.Errorf("timelinePhaseWord carries no %s: the lane is not the served phase's "+
				"word, the numeric stage's word, and the wordless record (AC1)", want)
		}
	}
	// A word the ladder does not name is the record's own word, printed as it
	// stands — the fixture lane's `Tech Lead review` phase words.
	for _, tc := range []struct{ phase, want string }{
		{"claim", "Scope"}, {"implement", "Build"}, {"review", "Tech Lead review"},
		{"ship", "Ship"}, {"wrap", "Wrap"},
	} {
		if got := ladder[tc.phase]; got != tc.want {
			t.Errorf("the lane words the served phase %q %q, want %q (AC1)", tc.phase, got, tc.want)
		}
	}

	// The lane's marks: the phase the run occupies now is the box marked
	// current, the phases it passed are its own boxes, and a run the journal
	// gives no phase keeps the lane's neutral bar.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelinePhases\(r, evs, span, now\) \{.*records\.sort\(\(a, b\) => a\.at - b\.at\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelinePhases\(r, evs, span, now\) \{.*if \(!records\.length\) return \[\];`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(seg\.current\) node\.classList\.add\("cur"\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)if \(!laid\.length\) strip\.appendChild\(el\("span", "timeline-bar", stateForm\(r, "triage"\)\)\);`))
	// The stage bar retired with the Today card: no static bar rules survive it.
	for _, sel := range []string{".summary-card-steps", ".summary-card-step",
		".summary-card-steplbl", ".summary-card-step-word", ".summary-card-progress",
		".summary-card-progress-fill"} {
		if regexp.MustCompile(`(?m)^\Q` + sel + `\E \{`).MatchString(webAsset(t, "style.css")) {
			t.Errorf("style.css still ships %s: the Today digest carries no stage bar (CDT-872 AC2)", sel)
		}
	}
	if strings.Contains(js, "calm-progress") {
		t.Error(`app.js still names "calm-progress": the six-segment bar retired with the Today card (CDT-872 AC2)`)
	}
	for _, banned := range []string{"STAGE_OF", "dataset.current"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js lights a stage through %s: the highlight fails closed (ruling G2)", banned)
		}
	}
}

// cdt813TimelineRows is AC2's journal: live work, three runs that finished inside
// the last 24 hours (the CDT-811 render review's 2-to-11-hour set), one finished
// outside it, and one queued run with no event to age.
func cdt813TimelineRows(t *testing.T) []chief.RunDetail {
	t.Helper()
	base := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string {
		return base.Add(-d).Format(time.RFC3339)
	}
	return []chief.RunDetail{
		{RunStatus: chief.RunStatus{RunID: "cdt-813-live", State: "running",
			Ticket: "CDT-813", LastHeartbeatTS: at(30 * time.Minute)}},
		{RunStatus: chief.RunStatus{RunID: "cdt-813-done-2h", State: "completed",
			Ticket: "CDT-801", LastHeartbeatTS: at(2 * time.Hour)}},
		{RunStatus: chief.RunStatus{RunID: "cdt-813-done-5h", State: "completed",
			Ticket: "CDT-802", LastHeartbeatTS: at(5 * time.Hour)}},
		{RunStatus: chief.RunStatus{RunID: "cdt-813-halt-11h", State: "halted:workflow_halt",
			Ticket: "CDT-803", NeedsOperator: true,
			Halt: &chief.HaltReport{Reason: "workflow_halt", Gate: "ship", TS: at(11 * time.Hour)}}},
		{RunStatus: chief.RunStatus{RunID: "cdt-813-done-3d", State: "completed",
			Ticket: "CDT-804", LastHeartbeatTS: at(3 * 24 * time.Hour)}},
		{RunStatus: chief.RunStatus{RunID: "cdt-813-new", State: "new", Ticket: "CDT-805"}},
	}
}

// CDT-868 AC3 supersedes SPEC-045 ### CDT-813 AC2: the page's one filter is the
// Timeline's only run picker, so the lanes ARE the list's rows and the head
// counts them. The Active default governs every mode at once — a run the tab
// leaves out leaves the list, the columns, and the lanes together, which is the
// reading the operator chose.
func TestTheRunsFilterIsTheTimelinesOnlyRunPicker(t *testing.T) {
	js := webAsset(t, "app.js")

	body := regexp.MustCompile(`(?s)function renderTimeline\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no renderTimeline rule")
	}
	if !strings.Contains(body[1], "const list = runsRows(rows);") {
		t.Error("the lanes draw a row set of their own: the page's one filter governs " +
			"every mode (CDT-868 AC3)")
	}
	// The head's count is the lane set's length, so the header names what it draws.
	if !strings.Contains(body[1], "${list.length} runs") {
		t.Error("the Timeline head counts no lane set: the header leaves the runs the " +
			"view draws unnamed (CDT-868 AC3)")
	}

	// The model over the journal: the lanes are exactly the Active set, and the
	// parked halt stays in it through the served needs_operator flag — the flag
	// the page's own fold sets on a halt that still pages its operator.
	keys := jsActiveRowKeys(t, js)
	rows := cdt813TimelineRows(t)
	var lanes []string
	var dropped []string
	for _, r := range rows {
		if r.NeedsOperator || containsString(keys, jsStateKey(r.State)) {
			lanes = append(lanes, r.RunID)
			continue
		}
		dropped = append(dropped, r.RunID)
	}
	if got := strings.Join(lanes, ","); got != "cdt-813-live,cdt-813-halt-11h,cdt-813-new" {
		t.Errorf("the lanes draw %v, want the Active set the page's filter names "+
			"(CDT-868 AC3)", got)
	}
	if got := strings.Join(dropped, ","); got != "cdt-813-done-2h,cdt-813-done-5h,cdt-813-done-3d" {
		t.Errorf("the runs the shared Active filter leaves out are %v, want the three "+
			"finished runs every mode leaves together (CDT-868 AC3)", got)
	}
	// Three lanes, and the head says three.
	if n := len(lanes); n != 3 {
		t.Errorf("the lane set is %d rows, want the three the head counts (CDT-868 AC3)", n)
	}
}

// AC3: a run parked at a gate leads its Run detail with Answer, the recommendation
// the Today card already leads (CDT-809 AC3). The verb focuses the page's steer
// box — the corrections verb the page already carries — and posts nothing itself;
// Resume keeps its visible-disabled reading and Stop stays live behind it. Every
// other state keeps its shipped header, and the CDT-811 AC2 law holds: a running
// run's detail paints neither Resume nor Answer.
func TestAGateHaltsDetailHeaderLeadsWithAnswer(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")

	// The header mounts the verb, leading the group (AC3), and CDT-870 AC7
	// fixes the row's order: Answer leads, the destructive verb sits mid-row,
	// and Retry closes it as the fifth verb.
	group := regexp.MustCompile(`(?s)<div class="actions"[^>]*>(.*?)</div>`).
		FindStringSubmatch(page)
	if group == nil {
		t.Fatal("index.html mounts no detail-header action group (AC3)")
	}
	var order []string
	for _, m := range regexp.MustCompile(`id="(action-[a-z]+)"`).FindAllStringSubmatch(group[1], -1) {
		order = append(order, strings.TrimPrefix(m[1], "action-"))
	}
	if strings.Join(order, ",") != "answer,stop,resume,suspend,retry" {
		t.Errorf("the detail header's verbs are %v, want the AC7 row: Answer first, "+
			"Retry fifth (AC3, AC7)", order)
	}
	for _, want := range []string{
		`id="action-answer" type="button" class="b p"`,
		`>Answer</button>`,
	} {
		if !strings.Contains(group[1], want) {
			t.Errorf("the detail header's Answer verb carries no %s: the primary is not "+
				"the fill word the cards word (AC3)", want)
		}
	}

	// Answer is the pane's verb, never a gate verb: the ACTIONS table names it
	// nowhere, so the gate's verdict of what a run may post is unchanged.
	for _, a := range jsGateActions(t, js) {
		if a.verb == "answer" {
			t.Error("the ACTIONS gate table carries an answer verb: Answer posts the " +
				"corrections verb, never a gate verb (CDT-809 AC3, AC3)")
		}
	}

	// The pane renders it through the page's one gate-halt reader, after the gate
	// table has computed the gate's four verbs, and the press focuses the steer
	// box. AC7: the verb is never hidden — a non-gate state disables it and
	// names the refusal in the row's reason line.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDetailAnswer\(detail\) \{.*isGateHalt\(detail\).*`+
			`btn\.disabled = !gate;\s*\n\s*btn\.title = gate \? ANSWER_STEER_HINT : reason;\s*\n\s*setVerbReason\(ANSWER, reason\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)gateActions\(d\);\s*renderDetailAnswer\(d\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("action-answer"\)\.addEventListener\("click", \(\) => \{\s*`+
			`\$\("steer-text"\)\.focus\(\);`))
	hint := jsStringConst(t, js, `const ANSWER_STEER_HINT = "([^"]+)"`)
	if !strings.Contains(strings.ToLower(hint), "steer") {
		t.Errorf("the Answer verb's hint is %q: it names no steer note for the operator "+
			"to write (AC3)", hint)
	}

	// The reading: a gate halt leads with Answer, live, over a Resume the gate
	// refused and a Stop that stays pressable.
	halt := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-813-gate", State: "halted:workflow_halt", Ticket: "CDT-813",
		Halt: &chief.HaltReport{Reason: "workflow_halt", Gate: "ship",
			Rationale: "Approve the ship fold before the tag?",
			Budget:    1, Remaining: 1}},
		Title: "Chief live readings", ResumeSupported: true}
	verbs := detailHeaderVerbs(t, js, halt)
	if len(verbs) == 0 || verbs[0].verb != "answer" {
		t.Fatalf("the gate halt's header leads with %+v, want Answer first (AC3)", verbs)
	}
	if answer := verbs[0]; !answer.visible || !answer.live {
		t.Errorf("the gate halt's Answer renders %+v: the primary must be visible and "+
			"pressable (AC3)", answer)
	}
	if resume := headerVerbOf(verbs, "resume"); !resume.visible || resume.live {
		t.Errorf("the gate halt's Resume renders %+v: it keeps the visible-disabled "+
			"reading (AC3, CDT-811 AC2)", resume)
	}
	if stop := headerVerbOf(verbs, "stop"); !stop.visible || !stop.live {
		t.Errorf("the gate halt's Stop renders %+v: Stop stays live behind Answer (AC3)", stop)
	}

	// A running run's header paints neither verb live (the CDT-811 AC2 law,
	// widened to Answer): its own gate answer, the park beside Stop. A claimed
	// run records no runner to park. AC7 keeps both verbs visible-disabled.
	for _, tc := range []struct{ state, want string }{
		{"running", "stop,suspend"},
		{"claimed", "stop"},
	} {
		live := detailHeaderVerbs(t, js, chief.RunDetail{RunStatus: chief.RunStatus{
			RunID: "cdt-813-live", State: tc.state, Ticket: "CDT-813"},
			ResumeSupported: true})
		var shown []string
		for _, v := range live {
			if v.live {
				shown = append(shown, v.verb)
			}
		}
		if strings.Join(shown, ",") != tc.want {
			t.Errorf("the %s detail header shows %v, want the live run's %q (AC3)",
				tc.state, shown, tc.want)
		}
	}

	// Every other halt keeps its shipped header: no live Answer beside it.
	for _, tc := range []struct{ state, reason string }{
		{"halted:lease_lost", "lease_lost"},
		{"halted:stalled", "stalled"},
		{"halted:operator_halt", "operator_halt"},
	} {
		other := chief.RunDetail{RunStatus: chief.RunStatus{
			RunID: "cdt-813-halt", State: tc.state, Ticket: "CDT-813",
			Halt: &chief.HaltReport{Reason: tc.reason, Budget: 1, Remaining: 1}},
			ResumeSupported: true}
		if got := headerVerbOf(detailHeaderVerbs(t, js, other), "answer"); got.live {
			t.Errorf("the %s detail header paints a live Answer: the verb belongs to the gate "+
				"halt alone (AC3)", tc.state)
		}
	}
}

// AC3 (the operator's ruling on the render review, round 2): on a gate halt the
// fill — the artboard's primary style, `.b.p` — is Answer's ALONE. The pane shows
// the Resume the parked budget refuses visible-and-disabled (ruling J4), and the
// shipped fill rode the verb, so the header painted two filled primaries and the
// refused verb read as the run's action. Resume now wears the secondary class,
// the bordered look the pane's other non-primary verbs wear. The CDT-811 AC2 law
// is untouched: a running run's header paints neither Answer nor Resume, so it
// paints no fill at all. Every other run keeps the shipped fill on its
// constructive verb (ruling L2/T18) — a stall still leads with a filled Resume.
func TestAGateHaltsDetailHeaderFillsAnswerAlone(t *testing.T) {
	js := webAsset(t, "app.js")

	// The pane's one fill reading, and the fold that applies it after the gate's
	// verdict and the pane's two verb readings have landed.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function detailFillVerb\(r\) \{.*return isGateHalt\(r\) \? ANSWER : "resume";`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderDetailVerbFill\(detail\) \{.*`+
			`const fill = detailFillVerb\(detail\);.*\n\s*\}`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`btn\.classList\.toggle\("p", verb === fill && !btn\.disabled\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`gateActions\(d\);\s*renderDetailAnswer\(d\);\s*renderDetailVerbFill\(d\);`))

	// The reading: the gate halt's header paints exactly one filled verb, Answer,
	// over a Resume the gate refused and a Stop that stays live behind it.
	halt := chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-813-gate", State: "halted:workflow_halt", Ticket: "CDT-813",
		Halt: &chief.HaltReport{Reason: "workflow_halt", Gate: "ship",
			Rationale: "Approve the ship fold before the tag?",
			Budget:    1, Remaining: 1}},
		Title: "Chief live readings", ResumeSupported: true}
	verbs := detailHeaderVerbs(t, js, halt)
	if got := strings.Join(filledHeaderVerbs(verbs), ","); got != "answer" {
		t.Errorf("the gate halt's header fills %q, want the fill on Answer alone (AC3)", got)
	}
	answer := headerVerbOf(verbs, "answer")
	if answer.klass != "b p" {
		t.Errorf("the gate halt's Answer paints class %q: the primary keeps the artboard's "+
			"fill pair (AC3)", answer.klass)
	}
	resume := headerVerbOf(verbs, "resume")
	if !resume.visible || resume.live {
		t.Fatalf("the gate halt's Resume renders %+v: it keeps the visible-disabled reading "+
			"(AC3, CDT-811 AC2)", resume)
	}
	if containsString(strings.Fields(resume.klass), "p") {
		t.Errorf("the gate halt's Resume paints class %q: the refused verb wears the primary "+
			"style, and the header reads two primaries (AC3)", resume.klass)
	}
	if want := "b"; resume.klass != want {
		t.Errorf("the gate halt's Resume paints class %q, want the secondary %q (AC3)",
			resume.klass, want)
	}
	// The pane's other verbs keep their shipped look: the destructive verb stays
	// the ghost and the bordered card stays bordered.
	if stop := headerVerbOf(verbs, "stop"); stop.klass != "b g" {
		t.Errorf("the gate halt's Stop paints class %q, want the ghost %q (AC3, ruling L2)",
			stop.klass, "b g")
	}
	if retry := headerVerbOf(verbs, "retry"); containsString(strings.Fields(retry.klass), "p") {
		t.Errorf("the gate halt's Retry paints class %q: the fill is the primary's (AC3)",
			retry.klass)
	}

	// The CDT-811 AC2 law, kept as it is: a live run's header paints neither
	// Answer nor Resume — and so paints no fill at all.
	for _, state := range []string{"running", "claimed"} {
		live := detailHeaderVerbs(t, js, chief.RunDetail{RunStatus: chief.RunStatus{
			RunID: "cdt-813-live", State: state, Ticket: "CDT-813"},
			ResumeSupported: true})
		if got := filledHeaderVerbs(live); len(got) != 0 {
			t.Errorf("the %s detail header fills %v: the live run's header paints Stop alone, "+
				"so it carries no primary (AC3, CDT-811 AC2)", state, got)
		}
	}

	// The ruling is scoped to the gate halt: every other state keeps the shipped
	// fill on its constructive verb (ruling L2/T18).
	stall := detailHeaderVerbs(t, js, chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-813-stall", State: "halted:stalled", Ticket: "CDT-813",
		Halt: &chief.HaltReport{Reason: "stalled", Budget: 1, Remaining: 1}},
		Title: "Chief live readings", ResumeSupported: true})
	if got := strings.Join(filledHeaderVerbs(stall), ","); got != "resume" {
		t.Errorf("the stalled run's header fills %q, want the shipped fill on Resume (L2/T18)",
			got)
	}
}

// clipWordsReading is app.js's word-boundary clip over the shipped bound: the
// flat line, the walk back to the last whole word, and the ellipsis (SPEC-045
// ### CDT-813 AC4).
func clipWordsReading(t *testing.T, js, text string) string {
	t.Helper()
	body := regexp.MustCompile(`(?s)function clipWords\(text, max\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no clipWords fold (AC4)")
	}
	for _, want := range []string{"flat.slice(0, max)", `cut.lastIndexOf(" ")`,
		`at > 0 ? cut.slice(0, at) : cut`} {
		if !strings.Contains(body[1], want) {
			t.Errorf("clipWords carries no %s: the clip does not walk back to the last "+
				"whole word (AC4)", want)
		}
	}
	bound := regexp.MustCompile(`const SHORT_REASON_CHARS = (\d+);`).FindStringSubmatch(js)
	if bound == nil {
		t.Fatal("app.js names no SHORT_REASON_CHARS bound (AC4)")
	}
	max, err := strconv.Atoi(bound[1])
	if err != nil {
		t.Fatalf("SHORT_REASON_CHARS is %q, which the lane cannot read", bound[1])
	}
	mark := regexp.MustCompile(`\) \+ "([^"]+)";`).FindStringSubmatch(body[1])
	if mark == nil {
		t.Fatal("clipWords ends no clipped line with an ellipsis (AC4)")
	}
	flat := strings.Join(strings.Fields(text), " ")
	if len(flat) <= max {
		return flat
	}
	cut := flat[:max]
	if at := strings.LastIndex(cut, " "); at > 0 {
		cut = cut[:at]
	}
	return cut + mark[1]
}

// AC4: a shortened "Why it stopped" line cuts at a word boundary. The clip that
// bounds SHORT_REASON_CHARS walks back to the last whole word and ends on the
// ellipsis, and the run's full rationale stays one click away — the detail pane's
// Why block prints it whole. The live evidence: the CDT-811 render review found
// the line cut mid-word at "…Timeline; DOM/p.".
func TestAShortReasonCutsAtTheLastWholeWord(t *testing.T) {
	js := webAsset(t, "app.js")

	// The card's reason line rides the word-boundary fold, at the shipped bound.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function haltCause\(r\) \{.*clipWords\(card\.rationale, SHORT_REASON_CHARS\)`))

	long := "Approve the ship fold before the tag lands, because the Timeline; " +
		"DOM/progress readings changed under it"
	line := clipWordsReading(t, js, long)
	flat := strings.Join(strings.Fields(long), " ")
	mark := regexp.MustCompile(`\) \+ "([^"]+)";`).
		FindStringSubmatch(regexp.MustCompile(`(?s)function clipWords\(text, max\) \{(.*?)\n\}`).
			FindStringSubmatch(js)[1])[1]
	if !strings.HasSuffix(line, mark) {
		t.Errorf("the card's reason line %q ends on no ellipsis: the reader never learns "+
			"the rationale continues (AC4)", line)
	}
	head := strings.TrimSuffix(line, mark)
	if head == "" || len(head) >= len(flat) {
		t.Fatalf("the clipped line %q bounds nothing (AC4)", line)
	}
	if flat[len(head)] != ' ' {
		t.Errorf("the reason line %q cuts mid-word at %q: the cut is not a word "+
			"boundary (AC4)", line, flat[max(0, len(head)-8):min(len(flat), len(head)+8)])
	}
	if !strings.HasPrefix(flat, head) {
		t.Errorf("the reason line %q is no prefix of the rationale (AC4)", line)
	}

	// A word longer than the whole bound has no boundary to walk back to: the
	// line keeps its head at the bound and the ellipsis, so the card stays one
	// line.
	oneWord := strings.Repeat("x", 90)
	bound := regexp.MustCompile(`const SHORT_REASON_CHARS = (\d+);`).FindStringSubmatch(js)
	max, err := strconv.Atoi(bound[1])
	if err != nil {
		t.Fatalf("SHORT_REASON_CHARS is %q, which the lane cannot read", bound[1])
	}
	if got, want := clipWordsReading(t, js, oneWord), oneWord[:max]+mark; got != want {
		t.Errorf("the longer-than-the-bound word reads %q, want the bounded head %q (AC4)",
			got, want)
	}

	// A rationale that fits prints whole, with no ellipsis.
	short := "Approve the ship fold?"
	if got := clipWordsReading(t, js, short); got != short {
		t.Errorf("the short rationale reads %q, want it whole (AC4)", got)
	}

	// The full rationale stays one click away: the detail pane's Why block prints
	// it uncut (the CDT-811 AC3 body).
	why := haltProseReading(t, js, chief.RunDetail{RunStatus: chief.RunStatus{
		RunID: "cdt-813-gate", State: "halted:workflow_halt", Ticket: "CDT-813",
		Halt: &chief.HaltReport{Reason: "workflow_halt", Gate: "ship",
			Rationale: long, Budget: 0, Remaining: 0}}})
	if !strings.Contains(why, long) {
		t.Errorf("the Why block is %q: the gate's whole rationale left the pane (AC4)", why)
	}
}

// jsReaderBody lifts one shipped function body out of app.js.
func jsReaderBody(t *testing.T, js, name string) string {
	t.Helper()
	body := regexp.MustCompile(`(?s)function ` + name + `\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatalf("app.js ships no %s reader", name)
	}
	return body[1]
}

// AC3 + AC4: the operator's Stop on a run whose ticket already shipped words
// Shipped and wears the Completed icon, and the stopped run whose ticket is not
// shipped keeps the red Stopped word and icon. The reading is chiefd's
// (chief/ship.go reads the ship card and the master commit, and chief/board.go
// foldLiveWork serves it as `shipped`); the page carries no copy of that rule
// and no rule of its own.
func TestTheShippedStopWordsItselfShipped(t *testing.T) {
	js := webAsset(t, "app.js")

	// The fold is the served flag over the operator's own halt, and it is the
	// word and icon's only new reader: runStateKey is untouched, so the bands,
	// the groups, and the verbs keep reading the stop.
	shipped := jsReaderBody(t, js, "isShippedStop")
	for _, want := range []string{"isStoppedByYou(r)", "r.shipped === true"} {
		if !strings.Contains(shipped, want) {
			t.Errorf("isShippedStop carries no %s: the shipped stop is not the "+
				"served reading over the operator's halt (AC3)", want)
		}
	}
	render := jsReaderBody(t, js, "stateRenderKey")
	for _, want := range []string{"isShippedStop(r)", `return "shipped"`, "return runStateKey(r)"} {
		if !strings.Contains(render, want) {
			t.Errorf("stateRenderKey carries no %s: the word/icon fold is not the "+
				"board reading plus the shipped stop (AC3)", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runStateKey\(r\) \{.*isStoppedByYou\(r\).*"stopped"`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function stateForm\(r, form\) \{.*const key = stateRenderKey\(r\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function stateIconKey\(r\) \{.*const k = stateRenderKey\(r\)`))

	// The words: every screen that names the state says Shipped. The pill and
	// the bar wear the same lowercase form the shipped completed row wears.
	for _, tc := range []struct{ form, want string }{
		{"triage", "Shipped"}, {"header", "Shipped"}, {"console", "Shipped"},
		{"kanban", "Shipped"}, {"chat", "Shipped"},
		{"pill", "shipped"}, {"bar", "shipped"},
	} {
		if got := jsFormWords(t, js, tc.form)["shipped"]; got != tc.want {
			t.Errorf("STATE_FORMS.shipped %s form = %q, want %q (AC3)",
				tc.form, got, tc.want)
		}
	}
	// The Completed icon is the done mark, and the stopped mark stays red for
	// the stop that shipped nothing (the CDT-763-C4 state-word pin moves only
	// for this shipped case).
	icons := jsIconKeys(t, js)
	if got := icons["shipped"]; got != "done" {
		t.Errorf("stateIconKey wears %q for the shipped stop, want the done mark (AC3)", got)
	}
	if got := icons["stopped"]; got != "stopped" {
		t.Errorf("stateIconKey wears %q for a stopped run, want the stopped mark", got)
	}
	for _, tc := range []struct{ form, want string }{
		{"triage", "Stopped"}, {"header", "Stopped"}, {"kanban", "Stopped"},
		{"chat", "Stopped"}, {"pill", "stopped"}, {"bar", "stopped"},
	} {
		if got := jsFormWords(t, js, tc.form)["stopped"]; got != tc.want {
			t.Errorf("STATE_FORMS.stopped %s form = %q, want %q — an unshipped stop "+
				"keeps its red Stopped (AC3)", tc.form, got, tc.want)
		}
	}

	// The rows, read the way the page reads them: the halt the journal names,
	// the flag chiefd serves, and the two tables above.
	rows := []chief.RunDetail{
		{RunStatus: chief.RunStatus{RunID: "cdt-810-r2", State: "halted:operator_halt",
			Ticket: "CDT-810", Shipped: true,
			Halt: &chief.HaltReport{Reason: "operator_halt"}}},
		{RunStatus: chief.RunStatus{RunID: "cdt-811", State: "halted:operator_halt",
			Ticket: "CDT-811",
			Halt:   &chief.HaltReport{Reason: "operator_halt"}}},
	}
	for _, tc := range []struct{ id, word, icon string }{
		{"cdt-810-r2", "Shipped", "done"},
		{"cdt-811", "Stopped", "stopped"},
	} {
		var row chief.RunDetail
		for _, r := range rows {
			if r.RunID == tc.id {
				row = r
			}
		}
		key := "stopped"
		if row.Shipped && row.Halt != nil &&
			row.Halt.Reason == jsStringConst(t, js, `const OPERATOR_HALT = "([^"]+)"`) {
			key = "shipped"
		}
		if got := jsFormWords(t, js, "triage")[key]; got != tc.word {
			t.Errorf("%s words itself %q, want %q (AC3)", tc.id, got, tc.word)
		}
		if got := jsIconKeys(t, js)[key]; got != tc.icon {
			t.Errorf("%s wears the %q mark, want %q (AC3)", tc.id, got, tc.icon)
		}
	}
}

// AC3 (the SPEC-048 half): the staged lane restates the shipped reading on the
// recorded rows, and the recorded window records no shipped ticket — so every
// staged row renders exactly as its artboard draws it, including the operator
// halt the window records. The reading is chief/ship.go's: the ship card and the
// master commit, recorded by the window as provenance.shipped_tickets because a
// staged window carries no ledger file and no repository. The checker and the
// page read one rule.
func TestTheStagedLaneCarriesTheShippedReading(t *testing.T) {
	js := webSourceFile(t, "conformance/fixture-view.js")
	fx, err := os.ReadFile(filepath.Join("web", "conformance", "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Events []struct {
			RunID   string `json:"run_id"`
			Kind    string `json:"kind"`
			Payload struct {
				Reason string `json:"reason"`
				Ticket string `json:"ticket"`
			} `json:"payload"`
		} `json:"events"`
		Provenance struct {
			ShippedTickets *[]string `json:"shipped_tickets"`
		} `json:"provenance"`
	}
	if err := json.Unmarshal(fx, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.Provenance.ShippedTickets == nil {
		t.Fatal("fixture.json records no shipped reading: the staged lane folds " +
			"a shipped reading chiefd computes from data the window never recorded (AC3)")
	}
	shipped := map[string]bool{}
	for _, ticket := range *fixture.Provenance.ShippedTickets {
		shipped[ticket] = true
	}
	byRun := map[string]string{}
	for _, ev := range fixture.Events {
		if ev.Kind == "run_claimed" {
			byRun[ev.RunID] = ev.Payload.Ticket
		}
	}
	for _, ev := range fixture.Events {
		if ev.Kind != "run_halted" || ev.Payload.Reason != "operator_halt" {
			continue
		}
		ticket := byRun[ev.RunID]
		if shipped[ticket] {
			t.Errorf("the staged window records %s (ticket %s) as shipped: the "+
				"conformance page would render %s Shipped and no lane measures it (AC3)",
				ev.RunID, ticket, ev.RunID)
		}
	}
	// The staged fold's own shape: the reading is the operator halt on a ticket
	// the window recorded as shipped, and it is served as `shipped`.
	for _, want := range []string{
		`d.halt.reason === "operator_halt"`,
		"SHIPPED_TICKETS.has(d.ticket || d.run_id)",
		"if (d.shipped) r.shipped = true;",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("fixture-view.js carries no %s: the staged lane serves a board "+
				"the checker no longer reads the same way (AC3)", want)
		}
	}
}

// --- SPEC-045 ### CDT-836: the run view explains a Stalled run ----------
//
// The 2026-12-15 incident: the page read a run as Stalled while the transcript
// looked current. The truth was outside the page — a chiefd upgrade re-spawned
// the runner, the host cancelled the run's IC4 helper, and no turn ran for
// about ten hours. The four proofs below pin what the page now carries: the
// helper rows, the one not-continued line, the restart markers, and the
// Stalled badge's reason and duration. Every row is drawn from a served
// document; the page never opens the host session directory.

// AC1: the run detail lists the session's helper agents. The rows arrive
// through GET /v1/runs/{run}/subagents — chiefd reads the session tree — and
// each carries the type, the state, the description, the times, and the error
// the served row names. A state word the set does not name renders as that raw
// word (fail-closed), and an empty set with a reason names the reason.
func TestTheRunDetailListsTheSessionsHelperAgents(t *testing.T) {
	page := webAsset(t, "index.html")
	js := webAsset(t, "app.js")

	for _, want := range []string{
		`id="detail-helpers"`,
		`<ul id="detail-helper-rows" class="helpers">`,
		`aria-label="Helper agents"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the run detail ships no %s (CDT-836 AC1)", want)
		}
	}

	// The one read is the API's. No session path, no directory walk: the
	// served document is the page's only source.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)async function loadSubagents\(runID\) \{.*getJSON\(.{1}/v1/runs/\$\{encodeURIComponent\(runID\)\}/subagents.{1}\)`))
	for _, banned := range []string{".grok/sessions", ".claude/projects", "subagents/*/meta.json"} {
		if strings.Contains(js, banned) {
			t.Errorf("app.js names %q: the page reads the session tree through chiefd, "+
				"never the host directory (CDT-836 AC1)", banned)
		}
	}

	// The row is the served row: type, state, description, times, error.
	row := regexp.MustCompile(`(?s)function helperRow\(h, lastProgress\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if row == nil {
		t.Fatal("app.js ships no helperRow row builder")
	}
	for _, want := range []string{
		`h.type`, "helperStateWord(h.state)", "helperIconKey(h.state)",
		`h.description`, "helperTimes(h)", `h.error`, "helperNotContinued(h, lastProgress)",
	} {
		if !strings.Contains(row[1], want) {
			t.Errorf("the helper row carries no %s (CDT-836 AC1)", want)
		}
	}
	// The clock-and-length pair (driver ruling 2026-12-15 1b): the row prints
	// the start's clock time and the helper's length — "21:05Z · 7 min" — and
	// retires the two-age pair that named no clock and no length.
	times := regexp.MustCompile(`(?s)function helperTimes\(h\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if times == nil {
		t.Fatal("app.js ships no helperTimes time pair")
	}
	for _, want := range []string{"stallClock(h.start_ts)", "Date.parse(h.start_ts)",
		"Date.parse(h.end_ts)", "stallDurationWords"} {
		if !strings.Contains(times[1], want) {
			t.Errorf("the helper time pair carries no %s: the row prints no clock and no "+
				"length (CDT-836 AC1)", want)
		}
	}
	if strings.Contains(js, "function helperAges(") {
		t.Error("app.js still ships helperAges: the age pair retires (CDT-836 AC1)")
	}
	// The counted fold (driver ruling 2026-12-15 1a): a live run drew ~80 flat
	// rows, so the finished helpers read as one counted row per type that opens
	// on a click or the keyboard. The fold is a native details/summary pair, and
	// the head names the count.
	if collapse := regexp.MustCompile(`const HELPER_COLLAPSE = "(\w+)";`).
		FindStringSubmatch(js); collapse == nil {
		t.Fatal(`app.js names no HELPER_COLLAPSE state: the pane folds nothing (CDT-836 AC1)`)
	} else if collapse[1] != "completed" {
		t.Errorf("HELPER_COLLAPSE = %q: only a finished helper folds (CDT-836 AC1)", collapse[1])
	}
	group := regexp.MustCompile(`(?s)function helperGroupRow\(type, set, lastProgress\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if group == nil {
		t.Fatal("app.js ships no helperGroupRow counted row")
	}
	for _, want := range []string{`el("details", "helper-fold")`, `el("summary", "helper-fold-head")`,
		"`x${set.length}`", "helperRow(h, lastProgress)"} {
		if !strings.Contains(group[1], want) {
			t.Errorf("the counted helper row carries no %s: the fold prints no %s "+
				"(CDT-836 AC1)", want, want)
		}
	}
	for _, banned := range []string{"innerHTML", "insertAdjacentHTML"} {
		if strings.Contains(group[1], banned) {
			t.Errorf("the counted helper row flows host text through %s (CDT-836 AC1)", banned)
		}
	}
	// The head's marker (driver ruling 2026-12-15 18:55Z): one chevron, as an
	// element the row measures, so the head draws no second glyph beside the
	// state icon.
	if !strings.Contains(group[1], `el("span", "helper-fold-marker")`) {
		t.Error("the counted helper row ships no marker element: the head keeps a " +
			"pseudo-glyph the row cannot place (CDT-836 AC1)")
	}
	// The operator's order: the endings lead, one row each; a state word the set
	// does not name keeps its own row, so the fold never hides a word the page
	// cannot name (the fail-closed rule).
	order := regexp.MustCompile(`(?s)function helperOrder\(rows\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if order == nil {
		t.Fatal("app.js ships no helperOrder row order")
	}
	for _, want := range []string{"HELPER_ENDED.includes(h.state)", "h.state === HELPER_COLLAPSE",
		"single.push(h)", "groups.set(key, [])"} {
		if !strings.Contains(order[1], want) {
			t.Errorf("the helper order carries no %s: the fold swallows a row it cannot name "+
				"(CDT-836 AC1)", want)
		}
	}
	// The error text rides the row it describes (driver ruling 2026-12-15, AC2):
	// inside the description's own inline flow, muted, after the description.
	if !strings.Contains(row[1], `desc.appendChild(el("span", "helper-error"`) {
		t.Error("the helper's error text leaves the description span: a leading error line " +
			"reads as the heading of the rows under it (CDT-836 AC2)")
	}
	if strings.Contains(row[1], `li.appendChild(el("span", "helper-error"`) {
		t.Error("the helper row appends a leading error line of its own (CDT-836 AC2)")
	}
	css := webAsset(t, "style.css")
	if !strings.Contains(css, ".helper-error { color: var(--t3); }") {
		t.Error("the helper's error text is not muted: it reads as a row heading (CDT-836 AC2)")
	}
	if !strings.Contains(css, ".helper-note {") || !strings.Contains(css, "padding-left: var(--s-8);") {
		t.Error("the not-continued line is not indented under its row (CDT-836 AC2)")
	}
	if !strings.Contains(css, ".helper-fold > summary") {
		t.Error("style.css ships no counted-fold head rule (CDT-836 AC1)")
	}
	// The head's marker, in the sheet (driver ruling 2026-12-15 18:55Z): one
	// chevron, centred on the head's own text line, turning with the disclosure,
	// and no page-wide card chrome or second glyph around the row.
	cssFold := cssBlock(t, css, ".helper-fold")
	for _, want := range []string{"border: 0", "border-radius: 0", "background: transparent"} {
		if !strings.Contains(cssFold, want) {
			t.Errorf("the counted fold carries no %s: the fold draws the page-wide card "+
				"chrome around a row (CDT-836 AC1)", want)
		}
	}
	cssHead := cssBlock(t, css, ".helper-fold > summary")
	if !strings.Contains(cssHead, "align-items: center") {
		t.Error("the counted fold head aligns on the baseline: its marker sits above the " +
			"row text (CDT-836 AC1)")
	}
	if !strings.Contains(css, ".helper-fold > summary::before { content: none; }") {
		t.Error("the counted fold head keeps the page-wide pseudo-marker: the head draws a " +
			"chevron and a stray glyph (CDT-836 AC1)")
	}
	for _, banned := range []string{`content: "+"`, `content: "-"`} {
		if strings.Contains(css, banned) {
			t.Errorf("style.css keeps the %s disclosure glyph: a text glyph in a 6 px box reads "+
				"as an × (CDT-836 AC1)", banned)
		}
	}
	cssMark := cssBlock(t, css, ".helper-fold-marker")
	for _, want := range []string{"flex: none", "transform: rotate(-45deg)"} {
		if !strings.Contains(cssMark, want) {
			t.Errorf("the fold marker carries no %s: the head's chevron is not the system's "+
				"(CDT-836 AC1)", want)
		}
	}
	if !strings.Contains(css,
		".helper-fold[open] > .helper-fold-head .helper-fold-marker { transform: rotate(45deg); }") {
		t.Error("the open fold's marker never turns down (CDT-836 AC1)")
	}
	for _, banned := range []string{"innerHTML", "insertAdjacentHTML"} {
		if strings.Contains(row[1], banned) {
			t.Errorf("the helper row flows host text through %s: the meta row is untrusted "+
				"input (CDT-836 AC1)", banned)
		}
	}

	// The state set is the observed census, and the render is fail-closed: a
	// word the table does not name prints that word, never a guess.
	states := regexp.MustCompile(`(?s)const HELPER_STATES = \{(.*?)\}`).FindStringSubmatch(js)
	if states == nil {
		t.Fatal("app.js names no HELPER_STATES set")
	}
	for _, word := range []string{"completed", "cancelled", "failed", "running"} {
		if !strings.Contains(states[1], word+":") {
			t.Errorf("HELPER_STATES words no %q (CDT-836 AC1)", word)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`function helperStateWord\(state\) \{\s*return HELPER_STATES\[state\] \|\| state`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`function helperIconKey\(state\) \{\s*return HELPER_ICONS\[state\] \|\| "queued"`))

	// The empty set is an answer, not a blank: its reason lands in the block,
	// and the pane reads it beside the journal window.
	render := regexp.MustCompile(`(?s)function renderHelpers\(d\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if render == nil {
		t.Fatal("app.js ships no renderHelpers renderer")
	}
	for _, want := range []string{"set.reason", `item(host, set.reason)`, "block.hidden"} {
		if !strings.Contains(render[1], want) {
			t.Errorf("the helper block draws no %s (CDT-836 AC1)", want)
		}
	}
	// The rendered order (driver ruling 2026-12-15 1a): the endings lead, the
	// live rows follow, and the finished helpers arrive as counted groups.
	for _, want := range []string{"shelves.ended", "shelves.single", "shelves.groups",
		"helperGroupRow(type, group, last)"} {
		if !strings.Contains(render[1], want) {
			t.Errorf("renderHelpers draws no %s: the list keeps the host's flat order "+
				"(CDT-836 AC1)", want)
		}
	}
	// One finished helper of a type has nothing to count: it reads as a plain row
	// (driver ruling 2026-12-15 18:55Z).
	for _, want := range []string{"group.length === 1", "helperRow(group[0], last)"} {
		if !strings.Contains(render[1], want) {
			t.Errorf("renderHelpers draws no %s: a type with one finished helper opens a "+
				"fold over a single row (CDT-836 AC1)", want)
		}
	}
	detail := regexp.MustCompile(`(?s)function renderDetail\(d\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if detail == nil || !strings.Contains(detail[1], "renderHelpers(d)") {
		t.Error("renderDetail never draws the helper rows (CDT-836 AC1)")
	}

	// The served document: the read is mounted on the Chief's handler and
	// answers the empty set with its reason for a run with no session tree.
	_, c := fixtureChief(t)
	srv := httptest.NewServer(withUI(c.Handler()))
	t.Cleanup(srv.Close)
	status, body := getStatus(t, srv, "/v1/runs/CDT-672/subagents")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/runs/CDT-672/subagents = %d %s, want 200", status, body)
	}
	if !strings.Contains(string(body), `"subagents":[]`) ||
		!strings.Contains(string(body), `"reason":`) {
		t.Errorf("GET /v1/runs/CDT-672/subagents = %s, want the empty array with its reason",
			body)
	}
	// The served row shape: the Go field names are the keys the page reads.
	out := chiefGoSource(t, "output.go")
	for _, key := range []string{`json:"type"`, `json:"description"`, `json:"state"`,
		`json:"start_ts`, `json:"end_ts`, `json:"error`, `json:"subagents"`} {
		if !strings.Contains(out, key) {
			t.Errorf("chief/output.go serves no %q field: the helper rows the page draws "+
				"are not the rows the service answers (CDT-836 AC1)", key)
		}
	}
}

// AC2: a cancelled or failed helper shows with an icon and a label, and while
// the run has not continued since that helper ended the view says so in one
// line — the helper's type, its state, the age of its end, and its own error
// text, closed by the not-continued sentence. A last output after the helper's
// end renders the icon and the label only.
func TestACancelledHelperSaysTheRunHasNotContinued(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")

	line := regexp.MustCompile(`(?s)function helperNotContinued\(h, lastProgress\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if line == nil {
		t.Fatal("app.js ships no helperNotContinued reader")
	}
	body := line[1]
	// The pair it speaks for, and the two guards that keep the claim honest:
	// a helper with no end time, and a run with no progress time.
	if !strings.Contains(js, `const HELPER_ENDED = ["cancelled", "failed"];`) {
		t.Error("HELPER_ENDED names no cancelled/failed pair (CDT-836 AC2)")
	}
	for _, want := range []string{
		"HELPER_ENDED.includes(h.state)", "!h.end_ts",
		"Number.isNaN(last)", "last > end",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the not-continued line carries no %s: the reading claims a quiet "+
				"the rows do not name (CDT-836 AC2)", want)
		}
	}
	// The sentence, in the spec's own words, with the four facts.
	for _, want := range []string{
		"the run has not continued since", "h.type", "helperStateWord(h.state)",
		"fmtAgeShort(h.end_ts)", "h.error",
	} {
		if !strings.Contains(strings.ToLower(body), strings.ToLower(want)) {
			t.Errorf("the not-continued line omits %s (CDT-836 AC2)", want)
		}
	}
	if !strings.Contains(body, "The run has not continued since.") {
		t.Error("the not-continued line closes on no sentence (CDT-836 AC2)")
	}

	// The measure is the checks row, never a transcript line: the transcript
	// carries no timestamps of its own.
	render := regexp.MustCompile(`(?s)function renderHelpers\(d\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if render == nil || !strings.Contains(render[1],
		`checksById.get(d ? d.run_id : "") || {}).last_progress_ts`) {
		t.Error("the helper rows take their last output from anywhere but the checks row " +
			"(CDT-836 AC2)")
	}

	// The icon and the label ride every ended row; colour stays in the icon.
	if !strings.Contains(cssBlock(t, css, ".helper-note"), "color: var(--t2)") {
		t.Error(".helper-note is not the page's grey: the sentence is not a coloured alarm")
	}
	if !strings.Contains(cssBlock(t, css, ".helper-icon"), "display: inline-flex") {
		t.Error(".helper-icon ships no icon cell: the ended helper wears no mark")
	}
	icons := regexp.MustCompile(`(?s)const HELPER_ICONS = \{(.*?)\}`).FindStringSubmatch(js)
	if icons == nil || !strings.Contains(icons[1], "cancelled: \"stopped\"") ||
		!strings.Contains(icons[1], "failed: \"stopped\"") {
		t.Error("HELPER_ICONS wears no stop mark for the ended helpers (CDT-836 AC2)")
	}
}

// AC3: the transcript pane shows a marker row at each runner re-spawn,
// takeover, and session reload, with the time and the cause the journal names.
// The Go mirror replays the shipped fold over a synthetic journal — one marker
// per road, each with its cause — and an unmapped road keeps its kind word.

// roadWords is the pane's road vocabulary, byte for byte: the mirror asserts
// these words and the pin below refuses a JS table that names them otherwise.
var roadWords = map[string]string{
	"ROAD_RESPAWN":  "Runner restarted",
	"ROAD_ADOPT":    "Runner restarted by chiefd upgrade",
	"ROAD_TAKEOVER": "Takeover",
	"ROAD_RELOAD":   "Session reloaded",
}

// The mirror's own names for the same four words.
const (
	roadRespawn  = "Runner restarted"
	roadAdopt    = "Runner restarted by chiefd upgrade"
	roadTakeover = "Takeover"
	roadReload   = "Session reloaded"
)

func TestTheDetailJournalMarksTheRestartRoads(t *testing.T) {
	js := webAsset(t, "app.js")

	roads := regexp.MustCompile(`(?s)function detailRoads\(events\) \{(.*?)\n}`).
		FindStringSubmatch(js)
	if roads == nil {
		t.Fatal("app.js ships no detailRoads fold")
	}
	body := roads[1]
	for _, want := range []string{
		`p.effect === "agent.start"`, "startIntents > 1",
		`ev.kind === "stint_started"`,
		`ev.kind === "run_resumed"`, `p.effect === "agent.session"`,
		`/^adopted attempt (\d+)$/`,
		// The journal's stint label rides the payload's own field
		// (journal.StintPayload), so the fold must read it there.
		`p.label ||`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the road fold reads no %s: the pane loses a restart road (CDT-836 AC3)",
				want)
		}
	}
	for name, word := range roadWords {
		if !strings.Contains(js, "const "+name+" = \""+word+"\";") {
			t.Errorf("app.js words %s as anything but %q: the mirror asserts a road the "+
				"pane does not name (CDT-836 AC3)", name, word)
		}
	}

	// The cause is the journal's own named words (driver ruling 2026-12-15 3b):
	// the start intent's reason, the lease, resume, and stint label stamped at
	// the same instant. The command line the intent carries is never a cause —
	// it names what the runner ran, not why the run restarted.
	moment := regexp.MustCompile(`(?s)function roadMoment\(events\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if moment == nil {
		t.Fatal("app.js ships no roadMoment instant index")
	}
	for _, want := range []string{`ev.kind === "lease_acquired"`, `ev.kind === "run_resumed"`,
		`ev.kind === "stint_started"`, "byTs.get(ev.ts)"} {
		if !strings.Contains(moment[1], want) {
			t.Errorf("the instant index reads no %s: a road loses the rows that name it "+
				"(CDT-836 AC3)", want)
		}
	}
	cause := regexp.MustCompile(`(?s)function roadCause\(moment, payload\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if cause == nil {
		t.Fatal("app.js ships no roadCause reader")
	}
	for _, want := range []string{"intent.reason", "ROAD_CAUSE_LEASE[at.lease]",
		"ROAD_CAUSE_RESUME[at.resume]", `/^adopted attempt (\d+)$/`, "return \"\""} {
		if !strings.Contains(cause[1], want) {
			t.Errorf("the road cause reads no %s (CDT-836 AC3)", want)
		}
	}
	for _, banned := range []string{"intent.command", "intent.args", ".command"} {
		if strings.Contains(cause[1], banned) {
			t.Errorf("the road cause reads %s: the command line is not a cause "+
				"(CDT-836 AC3)", banned)
		}
	}
	for _, want := range []string{
		`const ROAD_CAUSE_LEASE = { takeover: "a new runner took the run over" };`,
		`const ROAD_CAUSE_RESUME = { stalled: "the run resumed after its stall" };`,
		"roadCause(moment.get(ev.ts), p)",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js ships no %s (CDT-836 AC3)", want)
		}
	}

	// The marker prints in the transcript, not only in the rail (driver ruling
	// 2026-12-15 3a). The pane anchors each marker on the record time the journal
	// reaches, and a host whose records name no time anchors it at the head of
	// the bounded tail, where the row's own clock names the point.
	marks := regexp.MustCompile(`(?s)function transcriptRoadMarks\(events, lines, host\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if marks == nil {
		t.Fatal("app.js ships no transcriptRoadMarks anchor")
	}
	for _, want := range []string{"detailRoads(events)", "transcriptLineTime(line, host)",
		"Number.isNaN(t) && t >= at", "idx = lines.length"} {
		if !strings.Contains(marks[1], want) {
			t.Errorf("the transcript anchor reads no %s (CDT-836 AC3)", want)
		}
	}
	marker := regexp.MustCompile(`(?s)function roadMarkerRow\(ev, road\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if marker == nil {
		t.Fatal("app.js ships no roadMarkerRow marker row")
	}
	for _, want := range []string{"out-road", "journalClock(ev.ts)", "road.word", "road.cause"} {
		if !strings.Contains(marker[1], want) {
			t.Errorf("the transcript marker carries no %s (CDT-836 AC3)", want)
		}
	}
	for _, banned := range []string{"intent.command", "intent.args"} {
		if strings.Contains(marker[1], banned) {
			t.Errorf("the transcript marker prints %s (CDT-836 AC3)", banned)
		}
	}
	output := regexp.MustCompile(`(?s)function renderOutput\(tail\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if output == nil {
		t.Fatal("app.js ships no renderOutput pane")
	}
	for _, want := range []string{"transcriptRoadMarks(detailEvents, lines, tail.host)",
		"roadMarkerRow(ev, detailRoads(detailEvents).get(ev.seq))"} {
		if !strings.Contains(output[1], want) {
			t.Errorf("the transcript pane draws no %s: the restart shows only in the rail "+
				"(CDT-836 AC3)", want)
		}
	}
	loaded := regexp.MustCompile(`(?s)async function loadEvents\(runID\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if loaded == nil || !strings.Contains(loaded[1], "detailEvents = doc.events || []") {
		t.Error("loadEvents keeps no journal window for the transcript markers (CDT-836 AC3)")
	}
	// The repaint is wholesale, so it runs only while the pane carries no
	// streamed line: the pane follows the transcript (SPEC-047 AC10).
	if loaded == nil || !strings.Contains(loaded[1],
		"streamedLines === 0) renderOutput(lastTail)") {
		t.Error("loadEvents repaints the tail over the lines the stream appended " +
			"(CDT-836 AC3 against SPEC-047 AC10)")
	}
	css := webAsset(t, "style.css")
	if !strings.Contains(css, ".output .out-road {") {
		t.Error("style.css ships no transcript marker rule (CDT-836 AC3)")
	}
	// One line per marker (driver ruling 2026-12-15 3c): the rail clips and the
	// whole reading rides the row's tooltip.
	li := cssBlock(t, css, ".events li")
	if !strings.Contains(li, "white-space: nowrap") {
		t.Error(".events li wraps a marker to three lines (CDT-836 AC3)")
	}
	body2 := cssBlock(t, css, ".events .journal-body")
	for _, want := range []string{"overflow: hidden", "text-overflow: ellipsis", "min-width: 0"} {
		if !strings.Contains(body2, want) {
			t.Errorf(".events .journal-body carries no %s: the rail row wraps (CDT-836 AC3)", want)
		}
	}
	if !strings.Contains(js, "span.title = road") {
		t.Error("the rail row carries no tooltip with its whole reading (CDT-836 AC3)")
	}

	// The window keeps the five milestones newest-wins and gains every road
	// row, so the pane shows each re-spawn, takeover, and reload in place.
	window := regexp.MustCompile(`(?s)function detailMilestones\(events\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if window == nil {
		t.Fatal("app.js ships no detailMilestones window")
	}
	for _, want := range []string{"detailRoads(events)", "!roads.has(ev.seq)",
		"roads.has(ev.seq)", "a.seq - b.seq"} {
		if !strings.Contains(window[1], want) {
			t.Errorf("the pane window carries no %s: the road rows are not in the window "+
				"(CDT-836 AC3)", want)
		}
	}
	render := regexp.MustCompile(`(?s)function renderEvents\(events\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if render == nil {
		t.Fatal("app.js ships no renderEvents renderer")
	}
	// The road's word replaces the kind word and its cause is the row's note;
	// a row with no road keeps journalEventWord's word — the fail-closed rule.
	for _, want := range []string{"roads.get(ev.seq)", "kind.textContent = road.word",
		"note = road.cause", "journalEventWord(ev)"} {
		if !strings.Contains(render[1], want) {
			t.Errorf("the pane draws no %s (CDT-836 AC3)", want)
		}
	}

	// The Go mirror of the fold, replayed over a synthetic journal: the same
	// roads, the same words, the same journal-named causes, in the pane's order.
	type ev struct {
		Seq     int64  `json:"seq"`
		Ts      string `json:"ts"`
		Kind    string `json:"kind"`
		Payload struct {
			Effect  string          `json:"effect"`
			Reason  string          `json:"reason"`
			Intent  json.RawMessage `json:"intent"`
			Outcome json.RawMessage `json:"outcome"`
			Label   string          `json:"label"`
		} `json:"payload"`
	}
	var events []ev
	if err := json.Unmarshal([]byte(cdt830RoadEvents), &events); err != nil {
		t.Fatal(err)
	}
	// The instant index the pane builds (roadMoment): the rows stamped at a
	// road's time are where its cause lives (driver ruling 2026-12-15 3b).
	type instant struct{ lease, resume, stint string }
	moments := map[string]instant{}
	for _, e := range events {
		m := moments[e.Ts]
		switch e.Kind {
		case "lease_acquired":
			m.lease = e.Payload.Reason
		case "run_resumed":
			m.resume = e.Payload.Reason
		case "stint_started":
			m.stint = e.Payload.Label
			for _, raw := range []json.RawMessage{e.Payload.Outcome, e.Payload.Intent} {
				if m.stint != "" || len(raw) == 0 {
					continue
				}
				var nested map[string]any
				if json.Unmarshal(raw, &nested) == nil {
					if s, ok := nested["label"].(string); ok {
						m.stint = s
					}
				}
			}
		}
		moments[e.Ts] = m
	}
	// roadCause mirrored: the intent's reason, then the lease, the resume, and
	// the stint label of the same instant. The command line is never a cause.
	roadCauseOf := func(at instant, intent map[string]any) string {
		if s, ok := intent["reason"].(string); ok && s != "" {
			return s
		}
		if at.lease == "takeover" {
			return "a new runner took the run over"
		}
		if at.resume == "stalled" {
			return "the run resumed after its stall"
		}
		if kept := regexp.MustCompile(`^adopted attempt (\d+)$`).FindStringSubmatch(at.stint); kept != nil {
			return "the run kept attempt " + kept[1]
		}
		if took := regexp.MustCompile(`^attempt (\d+)$`).FindStringSubmatch(at.stint); took != nil {
			return "the run took attempt " + took[1]
		}
		return ""
	}
	roads2 := map[int64]string{}
	causes := map[int64]string{}
	startIntents := 0
	var lastSession string
	var lastAttempt float64
	for _, e := range events {
		var intent, outcome map[string]any
		if len(e.Payload.Intent) > 0 {
			_ = json.Unmarshal(e.Payload.Intent, &intent)
		}
		if len(e.Payload.Outcome) > 0 {
			_ = json.Unmarshal(e.Payload.Outcome, &outcome)
		}
		if e.Kind == "side_effect" && e.Payload.Effect == "agent.start" && intent != nil {
			startIntents++
			if startIntents > 1 {
				roads2[e.Seq] = roadRespawn
				causes[e.Seq] = roadCauseOf(moments[e.Ts], intent)
			}
		}
		if e.Kind == "stint_started" {
			// The same fold app.js ships: the payload's own label wins
			// (journal.StintPayload), the nested pair is the fallback.
			label := e.Payload.Label
			if label == "" && outcome != nil {
				if s, ok := outcome["label"].(string); ok {
					label = s
				}
			}
			if label == "" && intent != nil {
				if s, ok := intent["label"].(string); ok {
					label = s
				}
			}
			if strings.HasPrefix(label, "adopted attempt ") {
				roads2[e.Seq] = roadAdopt
				causes[e.Seq] = "the run kept " + strings.TrimPrefix(label, "adopted ")
			}
		}
		if e.Kind == "run_resumed" {
			roads2[e.Seq] = roadTakeover
			causes[e.Seq] = "the run resumed from its halt"
		}
		if e.Kind == "side_effect" && e.Payload.Effect == "agent.session" {
			rec := intent
			if outcome != nil {
				rec = outcome
			}
			id, _ := rec["session_id"].(string)
			attempt, _ := rec["attempt"].(float64)
			if id != "" && lastSession != "" && id != lastSession && attempt == lastAttempt {
				roads2[e.Seq] = roadReload
				causes[e.Seq] = "session " + id
			}
			if id != "" {
				lastSession, lastAttempt = id, attempt
			}
		}
	}
	if len(roads2) != 7 {
		t.Fatalf("the synthetic journal names %d roads (%v), want the re-spawns, the "+
			"adoption stints in both label shapes, the resumed halt, and the session "+
			"reload", len(roads2), roads2)
	}
	for seq, want := range map[int64]string{
		4: roadAdopt, 5: roadRespawn, 7: roadTakeover, 9: roadReload,
		10: roadAdopt, 12: roadRespawn, 14: roadRespawn,
	} {
		if roads2[seq] != want {
			t.Errorf("road at seq %d = %q, want %q (CDT-836 AC3)", seq, roads2[seq], want)
		}
	}
	// The cause is the journal's own named words (driver ruling 2026-12-15 3b):
	// the intent's reason, the lease of the same instant, the stint label of the
	// same instant. The re-spawn at seq 12 carries only a command line, and its
	// cause is the takeover lease stamped at its instant. The re-spawn at seq 14
	// names no cause and keeps its kind word alone (fail-closed).
	for seq, want := range map[int64]string{
		4:  "the run kept attempt 1",
		5:  "the runner exited",
		7:  "the run resumed from its halt",
		9:  "session 01a2766c-0762",
		10: "the run kept attempt 3",
		12: "a new runner took the run over",
		14: "",
	} {
		if causes[seq] != want {
			t.Errorf("road at seq %d words its cause %q, want %q (CDT-836 AC3)",
				seq, causes[seq], want)
		}
	}
	for seq, cause := range causes {
		if strings.Contains(cause, "grok") || strings.Contains(cause, "--always-approve") {
			t.Errorf("road at seq %d words its cause %q: the command line is never a "+
				"cause (CDT-836 AC3)", seq, cause)
		}
	}
	// The unmapped roads: the claim, the premise, and the progress row are not
	// restarts, and the pane keeps their kind words.
	for _, seq := range []int64{1, 2, 3, 6, 8, 11, 13} {
		if _, ok := roads2[seq]; ok {
			t.Errorf("seq %d reads as a restart road: an unmapped row keeps its kind "+
				"word (CDT-836 AC3)", seq)
		}
	}
}

// cdt830RoadEvents is the synthetic journal the AC3 mirror replays: a run that
// started, adopted its attempt after the chiefd upgrade, re-spawned the runner,
// resumed from its halt, and loaded the session again on the same attempt. The
// adoption stint rides both label shapes a payload can carry — seq 4 the
// journal's own top-level label (journal.StintPayload, the shape chiefd serves)
// and seq 10 the nested outcome label — so the fold is pinned on each.
// Seqs 11-13 are the live CDT-830 shape the driver's render review named: a
// takeover lease, a re-spawn whose intent names no reason and carries only a
// command line, and the stint that opened, all stamped at one instant. Seq 14
// re-spawns at an instant that names nothing, so its road keeps its kind word.
const cdt830RoadEvents = `[
  {"seq":1,"ts":"2026-12-14T20:00:00Z","kind":"run_claimed","payload":{"ticket":"CDT-830"}},
  {"seq":2,"ts":"2026-12-14T20:00:10Z","kind":"run_started","payload":{"stall_limit_s":108,"progress_limit_s":600}},
  {"seq":3,"ts":"2026-12-14T20:01:00Z","kind":"side_effect","payload":{"effect":"agent.start","intent":{"command":"grok","args":["-p"],"attempt":1}}},
  {"seq":4,"ts":"2026-12-14T20:01:01Z","kind":"stint_started","payload":{"stint":9,"label":"adopted attempt 1"}},
  {"seq":5,"ts":"2026-12-14T21:29:45Z","kind":"side_effect","payload":{"effect":"agent.start","intent":{"command":"grok agent --always-approve stdio","args":[],"attempt":1,"reason":"the runner exited"}}},
  {"seq":6,"ts":"2026-12-14T21:29:46Z","kind":"side_effect","payload":{"effect":"agent.session","outcome":{"session_id":"01a2766c-0700","attempt":1}}},
  {"seq":7,"ts":"2026-12-14T21:40:00Z","kind":"run_resumed","payload":{"reason":"stalled"}},
  {"seq":8,"ts":"2026-12-14T21:41:00Z","kind":"run_progress","payload":{"out_time":"2026-12-14T21:29:00Z"}},
  {"seq":9,"ts":"2026-12-14T21:42:00Z","kind":"side_effect","payload":{"effect":"agent.session","outcome":{"session_id":"01a2766c-0762","attempt":1}}},
  {"seq":10,"ts":"2026-12-14T21:43:00Z","kind":"stint_started","payload":{"stint":11,"outcome":{"label":"adopted attempt 3"}}},
  {"seq":11,"ts":"2026-12-14T22:00:00Z","kind":"lease_acquired","payload":{"reason":"takeover","token":2}},
  {"seq":12,"ts":"2026-12-14T22:00:00Z","kind":"side_effect","payload":{"effect":"agent.start","intent":{"command":"grok agent --always-approve stdio","args":["stdio"],"attempt":2}}},
  {"seq":13,"ts":"2026-12-14T22:00:00Z","kind":"stint_started","payload":{"stint":2,"label":"attempt 2"}},
  {"seq":14,"ts":"2026-12-14T23:59:00Z","kind":"side_effect","payload":{"effect":"agent.start","intent":{"command":"grok agent --always-approve stdio","attempt":3}}}
]`

// AC4: the Stalled badge shows its reason and duration — the quiet since the
// last session output, the bound the run's own run_started row journaled, and
// the last output's clock time. The data is the checks reading plus the
// progress_limit_s that row now carries; isStalled stays the only trigger, and
// a run with no progress time never claims the reading.
func TestTheStalledBadgeNamesItsReasonAndDuration(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")
	chief := chiefGoSource(t, "chief.go")

	// The field joins the Check row end to end: journal state → Check → page.
	if !strings.Contains(chief, `ProgressLimitS int64 `+"`json:\"progress_limit_s,omitempty\"`") {
		t.Error("chief.Check serves no progress_limit_s: the badge needs a second read " +
			"for the bound (CDT-836 AC3/AC4)")
	}
	if !strings.Contains(chief, "ProgressLimitS: st.ProgressLimitS") {
		t.Error("chief.Checks serves no bound off the run's run_started state (CDT-836 AC4)")
	}

	line := regexp.MustCompile(`(?s)function stalledBadgeLine\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if line == nil {
		t.Fatal("app.js ships no stalledBadgeLine reader")
	}
	body := line[1]
	for _, want := range []string{
		"isStalled(r)", "c.last_progress_ts", "c.progress_limit_s",
		"No session output for", " (limit ", "Last output ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the badge line carries no %s (CDT-836 AC4)", want)
		}
	}
	// A run with no progress time never claims the reading.
	if !strings.Contains(body, "Number.isNaN(t)") {
		t.Error("the badge line reads an absent progress time: the reading claims a quiet " +
			"the run never wrote (CDT-836 AC4)")
	}
	// isStalled is the only trigger: the fold the CDT-697 AC5 ruling owns. The
	// line reads no flag of its own beside it.
	if strings.Contains(body, "c.no_progress") || strings.Contains(body, "c.stalled") {
		t.Error("the badge line re-reads the checks flags beside isStalled: the stalled " +
			"fold is the only trigger (CDT-697 AC5, CDT-836 AC4)")
	}

	// The duration ladder words the pair the spec names: "10 h 2 min",
	// "10 min", "45 s".
	dur := regexp.MustCompile(`(?s)function stallDurationWords\(seconds\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if dur == nil {
		t.Fatal("app.js ships no stallDurationWords ladder")
	}
	for _, want := range []string{"} s", "} min", "} h ", "% AGE_HOUR_S"} {
		if !strings.Contains(dur[1], want) {
			t.Errorf("the duration ladder words no %s (CDT-836 AC4)", want)
		}
	}
	if !strings.Contains(js, "function stallClock(ts) {") {
		t.Error("app.js composes no last-output clock (CDT-836 AC4)")
	}

	// The badge wears it: the detail pane's status pill prints the line and
	// the Console's badge cell carries it as its reading.
	facts := regexp.MustCompile(`(?s)function renderFacts\(d\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if facts == nil {
		t.Fatal("app.js ships no renderFacts renderer")
	}
	for _, want := range []string{"stalledBadgeLine(d)", `el("span", "stall-reason", stall)`,
		"statusWord.title = stall"} {
		if !strings.Contains(facts[1], want) {
			t.Errorf("the detail status badge draws no %s (CDT-836 AC4)", want)
		}
	}
	// CDT-868 AC5/AC7: the Console's badge cell is gone; the board card's meta
	// line carries the same reading on its tooltip.
	if !strings.Contains(js, "const stall = stalledBadgeLine(r);\n  if (stall) words.title = stall;") {
		t.Error("the board card's meta line carries no stalled reading (CDT-836 AC4, CDT-868 AC7)")
	}
	if strings.Contains(js, "if (stall) badge.title = stall;") {
		t.Error("app.js keeps the Console's badge cell: the Console page is removed (CDT-868 AC5)")
	}
	if !strings.Contains(cssBlock(t, css, ".stall-reason"), "color: var(--t2)") {
		t.Error(".stall-reason is not the page's grey: the reason line is not an alarm")
	}

	// The Board carries the same line (driver ruling 2026-12-15, AC4): the card
	// the Board opens for the run prints it on its Status row, and the board row
	// — the artboard's fixed 38 px — titles its status cell with it.
	drawer := regexp.MustCompile(`(?s)function renderBoardDrawer\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if drawer == nil {
		t.Fatal("app.js ships no renderBoardDrawer card")
	}
	for _, want := range []string{"stalledBadgeLine(r)", `el("span", "stall-reason", stall)`,
		"word.title = stall"} {
		if !strings.Contains(drawer[1], want) {
			t.Errorf("the Board's card prints no %s: the stalled reading lives only in the "+
				"run detail (CDT-836 AC4)", want)
		}
	}
	brow := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if brow == nil {
		t.Fatal("app.js ships no boardRow row builder")
	}
	if !strings.Contains(brow[1], "state.title = stall") {
		t.Error("the board row's status cell carries no stalled reading (CDT-836 AC4)")
	}
}

// CDT-859 AC2: the idle_turn finding is served beside stalled/no_progress and read
// off the same checksById fold, so it lands on the existing run card, its Board
// drawer, the board row, and the run detail — the shell gains no new page.
func TestTheIdleTurnFindingIsServedAndWornOnTheExistingCards(t *testing.T) {
	js := webAsset(t, "app.js")
	fx := webSourceFile(t, "conformance/fixture-view.js")
	chief := chiefGoSource(t, "chief.go")
	idleGo := chiefGoSource(t, "idleturn.go")

	if !strings.Contains(chief, `IdleTurn bool `+"`json:\"idle_turn\"`") {
		t.Error("chief.Check serves no idle_turn flag (SPEC-044 ### CDT-859 AC2)")
	}
	if !strings.Contains(chief, "chk.IdleTurn = c.servedIdleTurn(id)") {
		t.Error("chief.Checks serves no idle_turn reading beside stalled/no_progress " +
			"(SPEC-044 ### CDT-859 AC2)")
	}
	if !strings.Contains(idleGo, "DefaultIdleTurnBound") {
		t.Error("idleturn.go names no idle bound (SPEC-044 ### CDT-859 AC2)")
	}

	// The fold: the checks reading is the trigger, and a run the journal no
	// longer calls running never wears it.
	fold := regexp.MustCompile(`(?s)function isIdleTurn\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if fold == nil {
		t.Fatal("app.js ships no isIdleTurn fold")
	}
	for _, want := range []string{`stateKey\(r\.state\) !== "running"`, "checksById.get\\(r.run_id\\)",
		"c\\.idle_turn"} {
		if !regexp.MustCompile(want).MatchString(fold[1]) {
			t.Errorf("the idle fold carries no %s: the served flag on a running run is the "+
				"only trigger (SPEC-044 ### CDT-859 AC2)", want)
		}
	}

	// The reading's line names the bound the quiet passed and the session's own
	// last-output time, and says chiefd acts on nothing (CDT-860 owns the nudge).
	line := regexp.MustCompile(`(?s)function idleTurnBadgeLine\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if line == nil {
		t.Fatal("app.js ships no idleTurnBadgeLine reader")
	}
	for _, want := range []string{"isIdleTurn(r)", "Idle session",
		"ended a turn", "written nothing", "acts on nothing"} {
		if !strings.Contains(line[1], want) {
			t.Errorf("the idle reading carries no %s (SPEC-044 ### CDT-859 AC2)", want)
		}
	}
	// The line names the session's own reading only. The checks row's progress
	// stamp and no-progress limit are the journal's watchdog readings — a bound
	// the operator can move, and a stamp the session never wrote — so the idle
	// line names neither.
	for _, notWant := range []string{"c.last_progress_ts", "c.progress_limit_s"} {
		if strings.Contains(line[1], notWant) {
			t.Errorf("the idle reading names %s: that is the watchdog's reading, not the "+
				"session's (SPEC-044 ### CDT-859 AC2)", notWant)
		}
	}

	// The four existing render sites wear it, each beside the stalled line, on
	// the same grey token.
	boardRow := regexp.MustCompile(`(?s)function boardRow\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if boardRow == nil || !strings.Contains(boardRow[1], "idleTurnBadgeLine(r)") ||
		!strings.Contains(boardRow[1], "state.title = state.title ? `${state.title} ${idle}` : idle;") {
		t.Error("the board row's status cell carries no idle reading (SPEC-044 ### CDT-859 AC2)")
	}
	card := regexp.MustCompile(`(?s)function kanbanCard\(r\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if card == nil || !strings.Contains(card[1], "idleTurnBadgeLine(r)") ||
		!strings.Contains(card[1], "words.title = words.title ? `${words.title} ${idle}` : idle;") {
		t.Error("the run card's meta line carries no idle reading (SPEC-044 ### CDT-859 AC2)")
	}
	drawer := regexp.MustCompile(`(?s)function renderBoardDrawer\(\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if drawer == nil {
		t.Fatal("app.js ships no renderBoardDrawer card")
	}
	for _, want := range []string{"idleTurnBadgeLine(r)", `el("span", "stall-reason", idle)`,
		"word.title = word.title ? `${word.title} ${idle}` : idle;"} {
		if !strings.Contains(drawer[1], want) {
			t.Errorf("the Board's card prints no %s (SPEC-044 ### CDT-859 AC2)", want)
		}
	}
	facts := regexp.MustCompile(`(?s)function renderFacts\(d\) \{(.*?)\n\}`).FindStringSubmatch(js)
	if facts == nil {
		t.Fatal("app.js ships no renderFacts renderer")
	}
	for _, want := range []string{"idleTurnBadgeLine(d)", `el("span", "stall-reason", idle)`,
		"statusWord.title = statusWord.title ? `${statusWord.title} ${idle}` : idle;"} {
		if !strings.Contains(facts[1], want) {
			t.Errorf("the run detail's status badge draws no %s (SPEC-044 ### CDT-859 AC2)", want)
		}
	}

	// The reading wears the stalled reason's token: a quiet session is not an
	// alarm, and the shell ships no new page for it.
	if strings.Contains(js, "nav-idle") || strings.Contains(js, "view-idle") {
		t.Error("app.js gives the idle finding a page of its own (SPEC-044 ### CDT-859 AC2)")
	}
	if !strings.Contains(fx, "idle_turn: CHECKS_FLAGS.idleTurn") {
		t.Error("the conformance fixture fabricates no idle_turn checks row: the lane " +
			"cannot stage the finding (SPEC-044 ### CDT-859 AC2)")
	}
}

// --- CDT-888 AC4: the Acknowledge control -----------------------------

// ackOpenRule is the shipped page reading of one served row: the corrections the
// Chief serves as open. The open reading is the Chief's alone (SPEC-045
// ### CDT-888 AC2/AC4 — state, acknowledgment, and the progress comparison), so
// the page reads the one served field and carries no copy of the state test, the
// acknowledgment, the progress stamps, the heartbeat, or needs_operator.
func ackOpenRule(t *testing.T, js string) func(chief.RunDetail) bool {
	t.Helper()
	body := regexp.MustCompile(`(?s)function openFailures\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if body == nil {
		t.Fatal("app.js ships no openFailures rule")
	}
	for _, want := range []string{`c.open === true`} {
		if !strings.Contains(body[1], want) {
			t.Errorf("the open rule carries no %s: the control would render for a "+
				"pair the page invented (SPEC-045 ### CDT-888 AC4)", want)
		}
	}
	for _, banned := range []string{"last_heartbeat", "progress", "needs_operator",
		"queued_ts", "c.state", "acknowledged"} {
		if strings.Contains(body[1], banned) {
			t.Errorf("the open rule re-reads %s: the open reading is the server's "+
				"(SPEC-045 ### CDT-888 AC2/AC3/AC4)", banned)
		}
	}
	return func(r chief.RunDetail) bool {
		for _, c := range r.Corrections {
			if c.Open {
				return true
			}
		}
		return false
	}
}

// cdt888AckFailure is the closed pair's cause: the answer-wait bound, the shape
// the agent journals when the host never answers a steer frame's request id.
const cdt888AckFailure = "no host answer within 5m0s: the steer frame's request id " +
	"3 was never answered"

// seedCorrectionChief seeds one live run whose journal carries a closed failed
// agent.steer pair — the reading the Acknowledge control mounts on — and answers
// the chief plus the pair's intent seq so the verb's own answer can be asserted.
func seedCorrectionChief(t *testing.T, runID string) (*chief.Chief, int64) {
	t.Helper()
	t.Setenv(journal.EnvMROOT, t.TempDir())
	ctx := context.Background()
	eng, err := journal.OpenPath(ctx, filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	m := runmachine.New(eng, runID)
	token, err := m.Claim(ctx, "ui-fixture", ticketOfRunID(runID), "", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "ui-fixture", token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	seq, _, err := m.Intent(ctx, "ui-fixture", token, "agent:steer:"+runID+"#1",
		agent.EffectSteer, map[string]any{"message": "the ruling the host never took"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, "ui-fixture", token, seq, agent.EffectSteer,
		map[string]any{"delivered": false, "error": cdt888AckFailure}); err != nil {
		t.Fatal(err)
	}
	return chief.NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		chief.WithModelMap(fixtureModels{}),
		chief.WithVersion(fixtureVersion, fixtureCommit)), seq
}

// AC4: the run detail and the Needs-you row mount a small Acknowledge control
// when the served run carries an unacknowledged failed correction, and mount
// nothing when it carries none — an acknowledged pair, a queued or injected pair,
// and a run with no correction at all all stand without the control.
func TestARunWithAnUnacknowledgedFailedCorrectionCarriesAnAcknowledgeControl(t *testing.T) {
	js := webAsset(t, "app.js")
	css := webAsset(t, "style.css")
	stands := ackOpenRule(t, js)

	// The control is the page's one builder, mounted by both surfaces.
	control := regexp.MustCompile(`(?s)function ackControl\(r, className\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if control == nil {
		t.Fatal("app.js ships no ackControl builder")
	}
	for _, want := range []string{"openFailures(r)", `"Acknowledge"`, "postAcknowledge(r.run_id)"} {
		if !strings.Contains(control[1], want) {
			t.Errorf("the Acknowledge control carries no %s (SPEC-045 ### CDT-888 AC4)", want)
		}
	}
	if !strings.Contains(control[1], "return null") {
		t.Error("the Acknowledge control never answers null: a run with no open pair " +
			"would wear it (SPEC-045 ### CDT-888 AC4)")
	}
	detail := regexp.MustCompile(`(?s)function renderDetailAcknowledge\(d\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if detail == nil {
		t.Fatal("app.js ships no renderDetailAcknowledge mount")
	}
	for _, want := range []string{"ackControl(d", `.querySelector(".actions")`} {
		if !strings.Contains(detail[1], want) {
			t.Errorf("the run detail mounts no %s (SPEC-045 ### CDT-888 AC4)", want)
		}
	}
	mustMatch(t, "app.js", js, regexp.MustCompile(`gateActions\(d\);[\s\S]*?renderDetailAcknowledge\(d\);`))
	inbox := regexp.MustCompile(`(?s)function inboxRow\(r\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if inbox == nil {
		t.Fatal("app.js ships no inboxRow row builder")
	}
	if !strings.Contains(inbox[1], "ackControl(r,") {
		t.Error("the Needs-you row mounts no Acknowledge control (SPEC-045 ### CDT-888 AC4)")
	}

	// The control wears the page's verb box at the row's own scale.
	block := cssBlock(t, css, ".ack")
	for _, want := range []string{"height: var(--s-5)", "font: var(--w-400) var(--t-meta) var(--sans)"} {
		if !strings.Contains(block, want) {
			t.Errorf("the Acknowledge control carries no %s: it is not the row's small "+
				"verb (SPEC-045 ### CDT-888 AC4)", want)
		}
	}

	// The reading over the rows the Chief serves: a live run with an
	// unacknowledged failed correction stands the control, and nothing else does.
	c, seq := seedCorrectionChief(t, "cdt-888-ack-run")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	row := func() chief.RunDetail {
		t.Helper()
		_, raw := getStatus(t, srv, "/v1/runs")
		var doc struct {
			Runs []chief.RunDetail `json:"runs"`
		}
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatal(err)
		}
		for _, r := range doc.Runs {
			if r.RunID == "cdt-888-ack-run" {
				return r
			}
		}
		t.Fatal("the board serves no cdt-888-ack-run")
		return chief.RunDetail{}
	}
	served := row()
	if len(served.Corrections) != 1 || served.Corrections[0].Seq != seq {
		t.Fatalf("the row serves corrections %+v, want the failed pair at seq %d",
			served.Corrections, seq)
	}
	if served.Corrections[0].State != chief.CorrectionFailed ||
		served.Corrections[0].Acknowledged || !served.Corrections[0].Open {
		t.Fatalf("the pair serves %+v, want failed, unacknowledged, open",
			served.Corrections[0])
	}
	if !stands(served) {
		t.Error("a live run with an unacknowledged failed correction mounts no control")
	}
	acked := served
	acked.Corrections = []chief.CorrectionReport{
		{Seq: seq, State: chief.CorrectionFailed, Acknowledged: true},
	}
	if stands(acked) {
		t.Error("an acknowledged failed correction mounts the control: the reading never " +
			"clears (SPEC-045 ### CDT-888 AC4)")
	}
	// The served cleared fixture: a failed pair the run's progress moved past.
	// State stays failed and the pair stays unacknowledged; the served `open`
	// flag is false, and the control is absent — the page re-derives nothing.
	cleared := served
	cleared.Corrections = []chief.CorrectionReport{
		{Seq: seq, State: chief.CorrectionFailed, Acknowledged: false, Open: false},
	}
	if stands(cleared) {
		t.Error("a failed correction the served row clears mounts the control: the page " +
			"re-derived the open reading (SPEC-045 ### CDT-888 AC2/AC4)")
	}
	for _, state := range []string{chief.CorrectionQueued, chief.CorrectionInjected} {
		other := served
		other.Corrections = []chief.CorrectionReport{{Seq: seq, State: state}}
		if stands(other) {
			t.Errorf("a %s correction mounts the control", state)
		}
	}
	none := served
	none.Corrections = nil
	if stands(none) {
		t.Error("a run with no correction mounts the control")
	}
}

// AC4: the control posts the run's acknowledge verb with the page's own empty
// body, words the typed refusal, and refreshes the board — the refresh is what
// takes the control away, because the served pair then reads acknowledged.
func TestTheAcknowledgeControlPostsTheVerbAndClearsTheReading(t *testing.T) {
	js := webAsset(t, "app.js")
	stands := ackOpenRule(t, js)

	post := regexp.MustCompile(`(?s)async function postAcknowledge\(runID\) \{(.*?)\n\}`).
		FindStringSubmatch(js)
	if post == nil {
		t.Fatal("app.js ships no postAcknowledge flow")
	}
	mustMatch(t, "app.js", post[1], regexp.MustCompile(
		"postJSON\\(`/v1/runs/\\$\\{encodeURIComponent\\(runID\\)\\}/acknowledge`, \\{\\}\\)"))
	for _, want := range []string{"apiRefusal(res)", "await refreshBoard()",
		"await refreshSelected()"} {
		if !strings.Contains(post[1], want) {
			t.Errorf("the Acknowledge flow carries no %s (SPEC-045 ### CDT-888 AC4)", want)
		}
	}
	if strings.Contains(post[1], "res.data.error") {
		t.Error("the Acknowledge flow reads res.data.error: the refusal is apiRefusal's (T6)")
	}

	c, seq := seedCorrectionChief(t, "cdt-888-ack-live")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	// The board's row: the pair pages the operator and stands the control.
	status, raw := postBody(t, srv, "/v1/runs/cdt-888-ack-live/acknowledge", `{}`)
	if status != http.StatusAccepted {
		t.Fatalf("POST acknowledge = %d %s, want 202", status, raw)
	}
	var reply struct {
		RunID        string  `json:"run_id"`
		Acknowledged []int64 `json:"acknowledged"`
	}
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.RunID != "cdt-888-ack-live" || len(reply.Acknowledged) != 1 ||
		reply.Acknowledged[0] != seq {
		t.Fatalf("the verb answers run_id=%q acknowledged=%v, want the run and [%d]",
			reply.RunID, reply.Acknowledged, seq)
	}

	_, raw = getStatus(t, srv, "/v1/runs/cdt-888-ack-live")
	var detail chief.RunDetail
	if err := json.Unmarshal([]byte(raw), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Corrections) != 1 || !detail.Corrections[0].Acknowledged ||
		detail.Corrections[0].State != chief.CorrectionFailed {
		t.Fatalf("after the verb the pair serves %+v, want acknowledged with state failed",
			detail.Corrections[0])
	}
	if detail.NeedsOperator {
		t.Error("the acknowledged pair still needs the operator (SPEC-045 ### CDT-888 AC2)")
	}
	if stands(detail) {
		t.Error("the acknowledged pair mounts the control: the refresh would leave it up")
	}

	// The same pair's record is the durable half of the reading: one line naming
	// the run, the seq, and the stamp.
	rec, err := os.ReadFile(filepath.Join(os.Getenv(journal.EnvMROOT),
		".claude", "runs", "chief", "acknowledged.jsonl"))
	if err != nil {
		t.Fatalf("the verb wrote no acknowledgment record: %v", err)
	}
	line := strings.TrimSpace(string(rec))
	if !strings.Contains(line, `"run_id":"cdt-888-ack-live"`) ||
		!strings.Contains(line, fmt.Sprintf(`"correction_seq":%d`, seq)) {
		t.Errorf("the record line is %q, want the run and the pair's seq", line)
	}
}

// seedServedOpenChief seeds the AC3 pair on a pinned clock: two live runs, each
// with one closed failed agent.steer pair at +10s. The first has made no progress
// since, the second journals one run_progress output time 30 s later. The served
// rows are the pair AC3 counts Needs you from — one open failed correction, one
// the run's own progress cleared.
func seedServedOpenChief(t *testing.T) *chief.Chief {
	t.Helper()
	t.Setenv(journal.EnvMROOT, t.TempDir())
	t.Setenv("DEVTEAM_STALL_LIMIT", "600")
	ctx := context.Background()
	eng, err := journal.OpenPath(ctx, filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return at }
	for i, runID := range []string{"cdt-888-open-pair", "cdt-889-cleared-pair"} {
		m := runmachine.New(eng, runID)
		m.Now = clock
		token, err := m.Claim(ctx, "ui-fixture", ticketOfRunID(runID), "", "sonnet")
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Start(ctx, "ui-fixture", token, "sonnet"); err != nil {
			t.Fatal(err)
		}
		at = at.Add(10 * time.Second)
		seq, _, err := m.Intent(ctx, "ui-fixture", token, "agent:steer:"+runID+"#1",
			agent.EffectSteer, map[string]any{"message": "the ruling the host never took"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Outcome(ctx, "ui-fixture", token, seq, agent.EffectSteer,
			map[string]any{"delivered": false, "error": cdt888AckFailure}); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			at = at.Add(30 * time.Second)
			if err := m.Progress(ctx, "ui-fixture", token,
				journal.FormatTS(at)); err != nil {
				t.Fatal(err)
			}
		}
	}
	c := chief.NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		chief.WithModelMap(fixtureModels{}),
		chief.WithVersion(fixtureVersion, fixtureCommit))
	c.Now = clock
	return c
}

// AC3: the served cleared flag is what every reading counts. Two live runs serve
// the pair — one open failed correction, one progress-cleared with its state kept
// failed — and the inbox's Needs-you set and the Today view's needs set take the
// open row and drop the cleared one, with Today's needs count equal to the served
// Needs-you set. The page reads the served `needs_operator` field and the
// correction `open` field alone (inboxRulesFor and ackOpenRule refuse any copy of
// the rules), so the Acknowledge control mounts on the open row alone too.
func TestTheServedOpenFlagDrivesNeedsYouAndToday(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := summaryRulesFor(t, js)
	stands := ackOpenRule(t, js)
	c := seedServedOpenChief(t)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	rows := func(path string) []chief.RunDetail {
		t.Helper()
		_, raw := getStatus(t, srv, path)
		var doc struct {
			Runs []chief.RunDetail `json:"runs"`
		}
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatalf("%s is not the board document: %v (%s)", path, err, raw)
		}
		return doc.Runs
	}

	for _, path := range []string{"/v1/runs", "/v1/runs?digest=today"} {
		served := rows(path)
		byID := map[string]chief.RunDetail{}
		for _, r := range served {
			byID[r.RunID] = r
		}
		open, hasOpen := byID["cdt-888-open-pair"]
		cleared, hasCleared := byID["cdt-889-cleared-pair"]
		if !hasOpen || !hasCleared {
			t.Fatalf("%s serves no pair: %+v", path, served)
		}
		if len(open.Corrections) != 1 || !open.Corrections[0].Open ||
			!open.NeedsOperator {
			t.Errorf("%s serves the open run %+v, want an open failed correction and "+
				"needs_operator (SPEC-045 ### CDT-888 AC2/AC3)", path, open.Corrections)
		}
		if len(cleared.Corrections) != 1 ||
			cleared.Corrections[0].State != chief.CorrectionFailed ||
			cleared.Corrections[0].Open || cleared.NeedsOperator {
			t.Errorf("%s serves the cleared run %+v needs_operator=%v, want the failed "+
				"state kept with open:false and no needs_operator (SPEC-045 ### CDT-888 AC2/AC3)",
				path, cleared.Corrections, cleared.NeedsOperator)
		}
		if !stands(open) || stands(cleared) {
			t.Errorf("%s mounts the Acknowledge control on the wrong row: open=%v "+
				"cleared=%v (SPEC-045 ### CDT-888 AC4)", path, stands(open), stands(cleared))
		}

		// The inbox's shipped rule: Needs you is the served needs_operator set.
		var needs []string
		for _, b := range readInbox(rules.inbox, served) {
			if b.needsYou {
				needs = append(needs, b.row.RunID)
			}
		}
		if len(needs) != 1 || needs[0] != "cdt-888-open-pair" {
			t.Errorf("%s: the Needs-you set is %v, want the open pair alone "+
				"(SPEC-045 ### CDT-888 AC3)", path, needs)
		}

		// The Today view's shipped rules: the same set, counted.
		sum := readSummary(t, rules, served, time.Now().UTC())
		if len(sum.needs) != len(needs) {
			t.Errorf("%s: Today counts %d rows, the served Needs-you set carries %d "+
				"(SPEC-045 ### CDT-888 AC3)", path, len(sum.needs), len(needs))
		}
		if len(sum.needs) != 1 || sum.needs[0].RunID != "cdt-888-open-pair" {
			var got []string
			for _, r := range sum.needs {
				got = append(got, r.RunID)
			}
			t.Errorf("%s: Today's needs set is %v, want the open pair alone "+
				"(SPEC-045 ### CDT-888 AC3)", path, got)
		}
	}
}

// SPEC-063 ### CDT-861 AC8: the page words every post-release episode step, and
// the word map pairs chiefd's closed step set exactly — every step chiefd
// journals has a word, and the page words no step chiefd never journals. The
// episode's rows ride the closed `repair` kind, so the journal map's plain
// "Repair" word (TestTheJournalWordsAreAClosedMap) stays the fallback. The
// question step shares the ladder's one operator word: the map names the shared
// constant, it copies no string.
func TestThePostReleaseStepWordsPairTheClosedStepSet(t *testing.T) {
	js := webAsset(t, "app.js")
	words := jsQuotedStringMap(t, js, `(?s)const TIMELINE_RELEASE_WORDS = \{(.*?)\};`)
	questionWord := jsStringConst(t, js, `const TIMELINE_QUESTION_WORD = "([^"]*)";`)
	questionStep := jsStringConst(t, js, `const TIMELINE_QUESTION_STEP = "([^"]*)";`)
	questionTarget := chief.ReleaseTargetPrefix + questionStep
	words[questionTarget] = questionWord

	if len(words) != len(chief.ReleaseSteps) {
		t.Errorf("app.js words %d post-release steps, want the closed set's %d",
			len(words), len(chief.ReleaseSteps))
	}
	for _, step := range chief.ReleaseSteps {
		target := chief.ReleaseTargetPrefix + step
		word, ok := words[target]
		if !ok || strings.TrimSpace(word) == "" {
			t.Errorf("app.js words no post-release step %q (SPEC-063 ### CDT-861 AC8)",
				target)
		}
	}
	for target := range words {
		if !strings.HasPrefix(target, chief.ReleaseTargetPrefix) {
			t.Errorf("the post-release map carries the key %q, want the episode prefix",
				target)
		}
	}
	if !strings.Contains(js, `const TIMELINE_RELEASE_PREFIX = "postrelease:";`) {
		t.Error(`app.js ships no TIMELINE_RELEASE_PREFIX = "postrelease:"`)
	}
	// The episode's question reads the ladder's one operator word, shared by
	// constant — never a copy of the string and never a raw step token.
	shared := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(`"`+questionTarget+`"`) +
		`:\s*TIMELINE_QUESTION_WORD,`).FindString(js)
	if shared == "" {
		t.Errorf("the episode question = %q, want it to name TIMELINE_QUESTION_WORD "+
			"(SPEC-063 ### CDT-861 AC8)", words[questionTarget])
	}
	if questionWord != "Asked the operator" {
		t.Errorf("the shared operator word = %q, want the page's word", questionWord)
	}
	// The lane's mark word consults the episode table for a repair row, and both
	// step tables read one shared target lookup.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineMarkWord\(ev\) \{.*timelineReleaseWord\(ev\.payload\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineReleaseWord\(payload\) \{.*timelineTargetUnder\(\s*payload,\s*TIMELINE_RELEASE_PREFIX`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function timelineRecoveryWord\(payload\) \{.*timelineTargetUnder\(\s*payload,\s*TIMELINE_RECOVERY_PREFIX`))
	markWords := jsStringMap(t, js, `(?s)const TIMELINE_MARK_WORDS = \{(.*?)\};`)
	if markWords["repair"] == questionWord {
		t.Error("the plain repair word copies the operator question word")
	}
}

// SPEC-063 ### CDT-908 AC6: every deploy outcome chiefd journals has a plain word
// on the page, and the page words no outcome chiefd never journals. The new
// deploy readings — the tool preflight, the deploy the watch did not spawn, and
// the child's exit code — ride the closed `deploy` step and the closed `repair`
// kind, so the page's pair is the outcome table, not a new step word.
func TestTheDeployOutcomeWordsPairTheClosedOutcomeSet(t *testing.T) {
	js := webAsset(t, "app.js")
	words := jsQuotedStringMap(t, js,
		`(?s)const RELEASE_DEPLOY_OUTCOME_WORDS = \{(.*?)\};`)
	step := jsStringConst(t, js, `const RELEASE_DEPLOY_STEP = "([^"]*)";`)
	if step != "deploy" {
		t.Errorf("the deploy outcome table is keyed to step %q, want %q", step, "deploy")
	}
	if len(words) != len(chief.DeployOutcomes) {
		t.Errorf("app.js words %d deploy outcomes, want the closed set's %d",
			len(words), len(chief.DeployOutcomes))
	}
	known := map[string]bool{}
	for _, outcome := range chief.DeployOutcomes {
		known[outcome] = true
		word, ok := words[outcome]
		if !ok || strings.TrimSpace(word) == "" {
			t.Errorf("app.js words no deploy outcome %q (SPEC-063 ### CDT-908 AC6)",
				outcome)
		}
	}
	for outcome := range words {
		if !known[outcome] {
			t.Errorf("the deploy outcome table words %q, an outcome chiefd never "+
				"journals (SPEC-063 ### CDT-908 AC6)", outcome)
		}
	}
	// The CDT-908 readings are worded in the operator's words, not the token.
	for outcome, want := range map[string]string{
		"external": "outside",
		"exit":     "exit",
		"tools":    "tool",
	} {
		if !strings.Contains(strings.ToLower(words[outcome]), want) {
			t.Errorf("the %q outcome word = %q, want it to name %q", outcome,
				words[outcome], want)
		}
	}
	// The step reading consults the outcome table: one table, one word per row.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function releaseStepsReading\(steps\) \{.*releaseOutcomeWord\(`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function releaseOutcomeWord\(step, outcome\) \{.*RELEASE_DEPLOY_OUTCOME_WORDS`))
}

// releasePinRules are the shipped constants the episode renderers read: the fact
// labels, the step word table, the episode prefix, and the shared operator word.
type releasePinRules struct {
	release, tickets, steps, question string
	words                             map[string]string
	prefix                            string
	operator                          string
	// deployStep and outcomes are the deploy step's outcome word table
	// (SPEC-063 ### CDT-908 AC6).
	deployStep string
	outcomes   map[string]string
}

func releasePinRulesFor(t *testing.T, js string) releasePinRules {
	t.Helper()
	rules := releasePinRules{
		release:    jsStringConst(t, js, `const RELEASE_FACT_RELEASE = "([^"]*)";`),
		tickets:    jsStringConst(t, js, `const RELEASE_FACT_TICKETS = "([^"]*)";`),
		steps:      jsStringConst(t, js, `const RELEASE_FACT_STEPS = "([^"]*)";`),
		question:   jsStringConst(t, js, `const RELEASE_FACT_QUESTION = "([^"]*)";`),
		words:      jsQuotedStringMap(t, js, `(?s)const TIMELINE_RELEASE_WORDS = \{(.*?)\};`),
		prefix:     jsStringConst(t, js, `const TIMELINE_RELEASE_PREFIX = "([^"]*)";`),
		operator:   jsStringConst(t, js, `const TIMELINE_QUESTION_WORD = "([^"]*)";`),
		deployStep: jsStringConst(t, js, `const RELEASE_DEPLOY_STEP = "([^"]*)";`),
		outcomes: jsQuotedStringMap(t, js,
			`(?s)const RELEASE_DEPLOY_OUTCOME_WORDS = \{(.*?)\};`),
	}
	rules.words[rules.prefix+jsStringConst(t, js,
		`const TIMELINE_QUESTION_STEP = "([^"]*)";`)] = rules.operator
	return rules
}

// releaseStepWord mirrors app.js's releaseStepWord: the table's word for one
// episode step, and the step token where the table names none.
func releaseStepWord(rules releasePinRules, step string) string {
	if word, ok := rules.words[rules.prefix+step]; ok && word != "" {
		return word
	}
	return step
}

// readReleaseEpisodeFacts mirrors app.js's releaseFacts over one served episode
// row: the fact rows the run page prints, label then value, in the shipped order
// and under pair's law (a fact the record does not carry leaves the strip whole).
func readReleaseEpisodeFacts(rules releasePinRules, d chief.RunDetail) [][2]string {
	ep := d.Release
	if ep == nil || ep.Version == "" {
		return nil
	}
	var steps []string
	for _, s := range ep.Steps {
		word := releaseStepWord(rules, s.Step)
		if word == "" {
			continue
		}
		if s.Outcome != "" {
			word += ": " + releaseOutcomeWord(rules, s.Step, s.Outcome)
		}
		steps = append(steps, word)
	}
	return [][2]string{
		{rules.release, ep.Version},
		{rules.tickets, strings.Join(ep.Tickets, ", ")},
		{rules.steps, strings.Join(steps, " · ")},
		{rules.question, ep.Question},
	}
}

// releaseOutcomeWord mirrors app.js's releaseOutcomeWord: the deploy step's
// outcomes print the table's plain words, every other step prints its own token.
func releaseOutcomeWord(rules releasePinRules, step, outcome string) string {
	if step != rules.deployStep {
		return outcome
	}
	if word, ok := rules.outcomes[outcome]; ok && word != "" {
		return word
	}
	return outcome
}

// readReleaseEpisodeMeta mirrors app.js's releaseEpisodeMeta: the episode row's
// grey word — the release and its newest word.
func readReleaseEpisodeMeta(rules releasePinRules, ep *chief.ReleaseEpisode) string {
	if ep == nil || ep.Version == "" {
		return ""
	}
	if ep.Superseded {
		return ep.Version + " — " + releaseStepWord(rules, "supersede")
	}
	if ep.Question != "" {
		return ep.Version + " — " + rules.operator
	}
	if n := len(ep.Steps); n > 0 {
		return ep.Version + " — " + releaseStepWord(rules, ep.Steps[n-1].Step)
	}
	return ep.Version
}

// SPEC-063 ### CDT-861 AC8: the Chief page prints the episode's release version,
// the tickets the release shipped, the step list it walked, and the open
// question — in the pane's facts, the runs row's grey word, and the "Why it
// halted" line, not only in the API's JSON.
func TestTheChiefPageRendersTheReleaseEpisode(t *testing.T) {
	js := webAsset(t, "app.js")
	rules := releasePinRulesFor(t, js)

	// The renderers are mounted where the operator reads them.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function renderFacts\(d\) \{.*releaseFacts\(facts, d\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function runsMeta\(r\) \{.*isReleaseEpisode\(r\)\)\s*return releaseEpisodeMeta\(r\.release\)`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function decisionWhy\(r\) \{.*isReleaseEpisode\(r\)\)\s*return releaseWhy\(r\.release\)`))
	// The step words come from the one timeline table, not a second copy.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function releaseStepWord\(step\) \{.*TIMELINE_RELEASE_WORDS`))

	ep := &chief.ReleaseEpisode{
		Version: "v2.10.19", SHA: "abcdef0123456789",
		Tickets: []string{"CDT-861", "CDT-893"},
		Steps: []chief.ReleaseStep{
			{Step: "episode", Outcome: "watching"},
			{Step: "ci", Outcome: "green_foreign"},
			{Step: "hygiene", Outcome: "blocked"},
			{Step: "question"},
		},
		Question: "the release commit commits control-plane/runs.db — commit it or drop it (SPEC-063 AC5)",
	}
	rows := readReleaseEpisodeFacts(rules, chief.RunDetail{
		RunStatus: chief.RunStatus{RunID: "postrelease:v2.10.19", Release: ep},
	})
	if len(rows) != 4 {
		t.Fatalf("the episode prints %d fact rows, want four (SPEC-063 ### CDT-861 AC8)",
			len(rows))
	}
	printed := map[string]string{}
	for _, row := range rows {
		if strings.TrimSpace(row[1]) == "" {
			t.Errorf("the fact row %q prints an empty value", row[0])
		}
		printed[row[0]] = row[1]
	}
	if printed[rules.release] != "v2.10.19" {
		t.Errorf("the release fact = %q, want the episode's version", printed[rules.release])
	}
	if printed[rules.tickets] != "CDT-861, CDT-893" {
		t.Errorf("the tickets fact = %q, want both release tickets", printed[rules.tickets])
	}
	for _, want := range []string{"Release watched", "Release CI", "Release hygiene",
		"Asked the operator"} {
		if !strings.Contains(printed[rules.steps], want) {
			t.Errorf("the steps fact = %q, want it to word the step %s (AC8)",
				printed[rules.steps], want)
		}
	}
	if !strings.Contains(printed[rules.question], "control-plane/runs.db") {
		t.Errorf("the question fact = %q, want the standing question's sentence (AC8)",
			printed[rules.question])
	}

	if got := readReleaseEpisodeMeta(rules, ep); !strings.Contains(got, "v2.10.19") ||
		!strings.Contains(got, rules.operator) {
		t.Errorf("the episode row's grey word = %q, want the release and its question (AC8)",
			got)
	}
	ep.Question = ""
	ep.Superseded = true
	if got := readReleaseEpisodeMeta(rules, ep); !strings.Contains(got, "v2.10.19") ||
		!strings.Contains(got, "Superseded") {
		t.Errorf("the superseded episode's grey word = %q, want the release and the "+
			"supersede word (AC8)", got)
	}
	if rows := readReleaseEpisodeFacts(rules, chief.RunDetail{}); rows != nil {
		t.Errorf("a plain run prints %d episode facts, want none", len(rows))
	}
}

// SPEC-063 ### CDT-906 AC2: the Chief page prints the last post-release watch
// pass in plain words, read from the `release_watch` field GET /v1/version
// serves. A watch that found a release names it; a watch that found none names
// the reason it carried — the page never renders a silent watch.
func TestTheChiefPageRendersTheReleaseWatchReport(t *testing.T) {
	js := webAsset(t, "app.js")
	page := webAsset(t, "index.html")
	pin := releaseWatchPin{
		word:     jsStringConst(t, js, `const RELEASE_WATCH_WORD = "([^"]*)";`),
		noPass:   jsStringConst(t, js, `const RELEASE_WATCH_NO_PASS = "([^"]*)";`),
		noReason: jsStringConst(t, js, `const RELEASE_WATCH_NO_REASON = "([^"]*)";`),
	}

	// The reader is mounted on the served read, on an element the page mounts,
	// and a failed read renders nothing.
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`\$\("release-watch"\)\.textContent = releaseWatchWords\(v\.release_watch\);`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)function releaseWatchWords\(w\) \{.*RELEASE_WATCH_WORD`))
	mustMatch(t, "index.html", page,
		regexp.MustCompile(`<span id="release-watch" class="muted"></span>`))
	mustMatch(t, "app.js", js, regexp.MustCompile(
		`(?s)catch \(err\) \{.*\$\("release-watch"\)\.textContent = "";`))
	if regexp.MustCompile(`<span id="release-watch"[^>]*>[^<]+<`).MatchString(page) {
		t.Error("the watch line ships baked-in words: the page renders the served report")
	}

	if got := pin.words(chief.ReleaseWatchReport{}); got != pin.word+": "+pin.noPass {
		t.Errorf("the no-pass reading = %q, want the page's honest fallback (AC2)", got)
	}
	found := pin.words(chief.ReleaseWatchReport{
		Found: true, Version: "v2.10.19", SHA: "abcdef0123456789",
		Reason: "release v2.10.19 stands on refs/remotes/origin/master",
		TS:     "2026-12-22T12:00:00Z",
	})
	for _, want := range []string{pin.word, "v2.10.19", "abcdef0123456789",
		"2026-12-22T12:00:00Z"} {
		if !strings.Contains(found, want) {
			t.Errorf("the found reading = %q names no %s (AC2)", found, want)
		}
	}
	empty := chief.ReleaseWatchReport{
		Reason: "no refs/tags/v2.10.19 stands", TS: "2026-12-22T12:00:00Z"}
	missing := pin.words(empty)
	for _, want := range []string{"no release found", "no refs/tags/v2.10.19 stands",
		"2026-12-22T12:00:00Z"} {
		if !strings.Contains(missing, want) {
			t.Errorf("the no-release reading = %q names no %s (AC2)", missing, want)
		}
	}
	// A pass that named no reason and a pass that returned an error both print
	// what the record carried — never a reading the page invents.
	if got := pin.words(chief.ReleaseWatchReport{TS: "2026-12-22T12:00:00Z"}); !strings.Contains(got, pin.noReason) {
		t.Errorf("the reasonless reading = %q, want the page's fallback (AC2)", got)
	}
	empty.Error = "chief: git log refs/remotes/origin/master: exit status 128"
	if got := pin.words(empty); !strings.Contains(got, empty.Error) {
		t.Errorf("the failed pass = %q, want the pass's own error (AC2)", got)
	}
}

// releaseWatchPin mirrors app.js's releaseWatchWords over one served report: the
// footer line the page prints, in the shipped words.
type releaseWatchPin struct{ word, noPass, noReason string }

func (p releaseWatchPin) words(w chief.ReleaseWatchReport) string {
	if w.TS == "" {
		return p.word + ": " + p.noPass
	}
	if w.Found {
		at := ""
		if w.SHA != "" {
			at = " (" + w.SHA + ")"
		}
		return fmt.Sprintf("%s: release %s%s on origin/master — %s.",
			p.word, w.Version, at, w.TS)
	}
	why := w.Reason
	if why == "" {
		why = p.noReason
	}
	err := ""
	if w.Error != "" {
		err = " — the pass returned an error: " + w.Error
	}
	return fmt.Sprintf("%s: no release found — %s — %s.%s", p.word, why, w.TS, err)
}

// AC6/AC7: the release row owns its label and its Runs band, while Today's
// operator and shipped readings exclude the system watcher.
func TestCDT914ReleaseRowsUseReleaseLabelsAndExcludeToday(t *testing.T) {
	js := webAsset(t, "app.js")
	body := func(header string) string {
		t.Helper()
		re := regexp.MustCompile(`(?s)function ` + regexp.QuoteMeta(header) + `\s*\{(.*?)\n\}`)
		match := re.FindStringSubmatch(js)
		if match == nil {
			t.Fatalf("app.js ships no %s rule", header)
		}
		return match[1]
	}

	key := body("runKey(r)")
	for _, want := range []string{"isReleaseEpisode(r)", "r.release.version", "release "} {
		if !strings.Contains(key, want) {
			t.Errorf("runKey carries no %q: %s", want, key)
		}
	}
	if strings.Index(key, "r.release.version") > strings.Index(key, "r.ticket") {
		t.Error("runKey reads the ticket before the release version")
	}

	state := body("runStateKey(r)")
	for _, want := range []string{"isReleaseEpisode(r)", `return "running"`} {
		if !strings.Contains(state, want) {
			t.Errorf("runStateKey carries no %q: %s", want, state)
		}
	}
	for header, want := range map[string]string{
		"summaryFinishedRows(rows)": "isReleaseEpisode(r)",
		"dayCounts(rows, day)":      "isReleaseEpisode(r)",
	} {
		if got := body(header); !strings.Contains(got, want) {
			t.Errorf("%s does not exclude release rows: %s", header, got)
		}
	}
	suspended := regexp.MustCompile(`(?s)\["suspended", "Suspended".*?\n  \}\],`).FindString(js)
	if !strings.Contains(suspended, "isReleaseEpisode(r)") {
		t.Errorf("the Suspended band can claim a release row: %s", suspended)
	}
}

// AC7: a release episode that genuinely needs the operator stays in Today's
// halts list, headline, and phone badge. A normal watching episode stays out.
func TestCDT914SummaryNeedsKeepsGenuineReleaseEpisodes(t *testing.T) {
	js := webAsset(t, "app.js")
	needs := jsFuncBody(t, js, `summaryNeedsRows\(rows\)`)
	if got := strings.TrimSpace(needs); got != `return summaryGroupRows(rows, ["needs-you"]);` {
		t.Errorf("summaryNeedsRows over-filters release episodes: %s", got)
	}

	rules := summaryRulesFor(t, js)
	rows := []chief.RunDetail{
		{RunID: "postrelease:v2.10.20", State: "running", NeedsOperator: true,
			Release: &chief.ReleaseEpisode{Version: "v2.10.20"}},
		{RunID: "postrelease:v2.10.19", State: "running", NeedsOperator: false,
			Release: &chief.ReleaseEpisode{Version: "v2.10.19"}},
	}
	ref, err := time.Parse(time.RFC3339, summaryRefTS)
	if err != nil {
		t.Fatal(err)
	}
	reading := readSummary(t, rules, rows, ref)
	if got, want := runIDsOf(reading.needs), []string{"postrelease:v2.10.20"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the Summary needs set is %v, want %v (AC7)", got, want)
	}
	if got, want := headlineFrom(rules, len(reading.working), len(reading.needs)),
		"One run is working. One run needs a word from you."; got != want {
		t.Errorf("the Today headline reads %q, want %q (AC7)", got, want)
	}

	summary := jsFuncBody(t, js, `renderSummary\(rows\)`)
	for _, want := range []string{
		"summaryHeadline(working.length, needs.length)",
		"mobileBadgeText(needs.length)",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("renderSummary does not share the needs count for %q: %s", want, summary)
		}
	}
}
