package chief

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/projectconfig"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The CDT-905 phone-channel proofs (SPEC-064 § "### CDT-905", AC1/AC5/AC6).
//
// Since 2026-12-17 every halt page chiefd sent failed: the service stamps no
// session env, Chief's sid was empty, and the intercom CLI exited 2 naming no
// session id — 3,054,906 record lines, zero delivered pages. SPEC-064 gives
// chiefd an explicit setting (the `phone_sid` string in
// $MROOT/.claude/dev-team/config.json), an off default that calls the CLI
// nothing and records nothing, and a one-time "phone channel not configured"
// report in place of the per-halt retry.
//
// These proofs run the real intercom seam — no WithPhone injection — against a
// fake skills/intercom/intercom.sh planted under the record root, so the argv
// the CLI receives is the reading. INTERCOM_SID and CLAUDE_SESSION_ID carry
// noise in every case: the setting alone names the sid.

// cdt905NoiseSids are the env values that must never reach the page argv.
const (
	cdt905NoiseIntercom = "env-noise-intercom-sid"
	cdt905NoiseClaude   = "env-noise-claude-sid"
	cdt905SettingSid    = "operator-phone-1"
)

// cdt905NoSessionErr is the live incident's CLI refusal (SPEC-064 Overview):
// exit 2 naming no session id.
const cdt905NoSessionErr = "intercom: no session id — pass --sid S, or set " +
	"INTERCOM_SID / CLAUDE_SESSION_ID (no transcript dir found)"

// cdt905InvalidSidErr is the CLI's other configuration refusal (SPEC-064 AC6):
// exit 2 on a sid it will not accept, the exact line
// skills/intercom/common.sh ir_resolve_sid answers.
const cdt905InvalidSidErr = "intercom: invalid --sid 'not a sid' " +
	"(allowed: letters, digits, dot, dash, underscore)"

// cdt905Root plants the fake plugin + record root: the record root doubles as
// the plugin root (WithPluginRoot), so the seam execs the fixture
// skills/intercom/intercom.sh planted here. rc is the fixture's exit code and
// stderr its refusal line ("" is a clean silence).
func cdt905Root(t *testing.T, rc int, stderr string) (root, log string) {
	t.Helper()
	root = os.Getenv("DEVTEAM_MROOT")
	if root == "" {
		t.Fatal("the record root is unset — call newEngine first")
	}
	log = filepath.Join(t.TempDir(), "intercom-argv.log")
	t.Setenv("CHIEF_SEAM_LOG", log)
	path := filepath.Join(root, "skills", "intercom", "intercom.sh")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/usr/bin/env bash\nprintf '%%s\\n' \"$*\" >> \"$CHIEF_SEAM_LOG\"\n"+
		"printf %%s %q >&2\nexit %d\n", stderr+"\n", rc)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return root, log
}

// cdt905Config writes the record root's project config verbatim.
func cdt905Config(t *testing.T, body string) {
	t.Helper()
	path := filepath.Join(os.Getenv("DEVTEAM_MROOT"), filepath.FromSlash(projectconfig.RelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// cdt905Chief builds a chief over the real phone seam: no WithPhone, so
// Chief.New resolves the channel from the record root and intercomPhone pages.
func cdt905Chief(t *testing.T, eng *journal.Engine, root string,
	report *bytes.Buffer) *Chief {
	t.Helper()
	t.Setenv("INTERCOM_SID", cdt905NoiseIntercom)
	t.Setenv("CLAUDE_SESSION_ID", cdt905NoiseClaude)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}),
		WithPluginRoot(root), WithReport(report))
	c.StartWait = 5 * time.Second
	return c
}

// cdt905Calls counts the intercom invocations the fixture recorded.
func cdt905Calls(t *testing.T, log string) []string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read the intercom argv log: %v", err)
	}
	out := []string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

// cdt905RecordBytes is the page record's byte count (0 for no record).
func cdt905RecordBytes(t *testing.T) int64 {
	t.Helper()
	path := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "runs", "chief", "notified.jsonl")
	st, err := os.Stat(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatalf("stat the page record: %v", err)
	}
	return st.Size()
}

// cdt905ReportCount counts the operator lines carrying the spec's exact phrase.
func cdt905ReportCount(buf *bytes.Buffer) int {
	n := 0
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "phone channel not configured") {
			n++
		}
	}
	return n
}

// AC1: the off default. An absent phone_sid (the key is not there at all) makes
// zero intercom calls and appends zero bytes for a halted run and a post-release
// question, leaves HaltReport.Notified false, and consults no env sid — the
// noise values above appear in no argv.
func TestCDT905AC1OffDefaultPagesNothing(t *testing.T) {
	eng := newEngine(t)
	root, log := cdt905Root(t, 0, "")
	cdt905Config(t, `{"schema": 1, "linear_sync": false}`)
	var report bytes.Buffer
	c := cdt905Chief(t, eng, root, &report)
	seedHalt(t, eng, "r1", run.ReasonOperatorHalt, "the operator stopped it")

	ctx := context.Background()
	halts, err := c.ScanHalts(ctx)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(halts) != 1 || halts[0].Notified {
		t.Fatalf("halts = %+v, want the halt reported and Notified false", halts)
	}
	if err := c.pageReleaseQuestion(ctx, releaseRef{Version: "v9.9.9"}, 7,
		"the deploy needs the operator"); err != nil {
		t.Fatalf("the question page: %v", err)
	}
	if _, err := c.ScanHalts(ctx); err != nil {
		t.Fatalf("re-scan: %v", err)
	}
	if calls := cdt905Calls(t, log); len(calls) != 0 {
		t.Errorf("intercom calls = %q, want zero on the off channel", calls)
	}
	if n := cdt905RecordBytes(t); n != 0 {
		t.Errorf("the page record holds %d bytes, want zero appends", n)
	}
	if n := cdt905ReportCount(&report); n != 0 {
		t.Errorf("the off channel wrote %d report lines, want the silence: %s", n, report.String())
	}
}

// AC1: an empty phone_sid is off too — the same zero-call, zero-append reading.
func TestCDT905AC1EmptySettingIsOff(t *testing.T) {
	eng := newEngine(t)
	root, log := cdt905Root(t, 0, "")
	cdt905Config(t, `{"schema": 1, "linear_sync": true, "phone_sid": ""}`)
	var report bytes.Buffer
	c := cdt905Chief(t, eng, root, &report)
	seedHalt(t, eng, "r1", run.ReasonOperatorHalt, "the operator stopped it")

	if _, err := c.ScanHalts(context.Background()); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if calls := cdt905Calls(t, log); len(calls) != 0 {
		t.Errorf("intercom calls = %q, want zero for the empty setting", calls)
	}
	if n := cdt905RecordBytes(t); n != 0 {
		t.Errorf("the page record holds %d bytes, want zero appends", n)
	}
}

// The grammar contract chiefd's reader shares with the intercom CLI's
// ir_sane_sid (skills/intercom/common.sh), which the setup writer delegates to.
// The two live in different languages, so the accept/reject set is pinned here:
// the class, the leading dot, the `..` traversal, and the 128-char bound must
// answer the same way on both sides, or the writer stores a sid the reader
// calls broken (SPEC-064 § "Setting home and shape").
func TestCDT905PhoneSIDGrammar(t *testing.T) {
	long128 := strings.Repeat("x", 128)
	long129 := strings.Repeat("x", 129)
	for _, tc := range []struct {
		sid  string
		want bool
	}{
		{"ops-session-1", true},
		{"A.b-c_9", true},
		{long128, true},
		{"", false},
		{".", false},
		{"..", false},
		{".hidden", false},
		{"a..b", false},
		{"../escape", false},
		{"has/slash", false},
		{"has space", false},
		{"has\ttab", false},
		{long129, false},
	} {
		if got := phoneSIDUsable(tc.sid); got != tc.want {
			t.Errorf("phoneSIDUsable(%q) = %v, want %v", tc.sid, got, tc.want)
		}
	}
}

// AC1 + the delivered record: a halt the record already answers keeps
// Notified true when the channel later goes off — the gate speaks to a page the
// halt no longer needs — and the off process calls the CLI nothing and appends
// nothing. A chief that starts with the key absent over an empty record is the
// other arm: Notified false, zero calls, zero appends (the clean-start proof
// above).
func TestCDT905AC1DeliveredHaltStaysNotifiedWhenTheChannelGoesOff(t *testing.T) {
	eng := newEngine(t)
	root, log := cdt905Root(t, 0, "")
	cdt905Config(t, `{"schema": 1, "phone_sid": "`+cdt905SettingSid+`"}`)
	var first bytes.Buffer
	c := cdt905Chief(t, eng, root, &first)
	seedHalt(t, eng, "r1", run.ReasonOperatorHalt, "the operator stopped it")

	ctx := context.Background()
	halts, err := c.ScanHalts(ctx)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(halts) != 1 || !halts[0].Notified {
		t.Fatalf("halts = %+v, want the configured channel to page it once", halts)
	}
	calls := cdt905Calls(t, log)
	if len(calls) != 1 {
		t.Fatalf("intercom calls = %q, want one page", calls)
	}
	before := cdt905RecordBytes(t)
	if before == 0 {
		t.Fatal("the delivered pair is not in the page record")
	}

	// The setting goes off; a fresh process reads that at startup.
	cdt905Config(t, `{"schema": 1, "linear_sync": true}`)
	var second bytes.Buffer
	off := cdt905Chief(t, eng, root, &second)
	halts, err = off.ScanHalts(ctx)
	if err != nil {
		t.Fatalf("scan over the off channel: %v", err)
	}
	if len(halts) != 1 || !halts[0].Notified {
		t.Fatalf("halts = %+v, want the delivered halt to read Notified true off the record", halts)
	}
	if calls := cdt905Calls(t, log); len(calls) != 1 {
		t.Errorf("intercom calls = %q, want the delivered halt to page nothing again", calls)
	}
	if n := cdt905RecordBytes(t); n != before {
		t.Errorf("the page record grew from %d to %d bytes, want no append", before, n)
	}
	if n := cdt905ReportCount(&second); n != 0 {
		t.Errorf("the off channel wrote %d report lines over a delivered halt: %s", n, second.String())
	}
}

// AC5: a configured channel passes `--sid <phone_sid>` verbatim on every page.
// One halt is one page: the record closes delivered, HaltReport.Notified reads
// true, and no later scan re-pages it. A second halt pages its own once. The
// post-release question carries the same sid, and no env sid is ever passed.
func TestCDT905AC5ConfiguredChannelPinsTheSettingSid(t *testing.T) {
	eng := newEngine(t)
	root, log := cdt905Root(t, 0, "")
	cdt905Config(t, `{"schema": 1, "linear_sync": false, "phone_sid": "`+cdt905SettingSid+`"}`)
	var report bytes.Buffer
	c := cdt905Chief(t, eng, root, &report)
	seedHalt(t, eng, "r1", run.ReasonOperatorHalt, "the operator stopped it")

	ctx := context.Background()
	halts, err := c.ScanHalts(ctx)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(halts) != 1 || !halts[0].Notified {
		t.Fatalf("halts = %+v, want the halt paged once", halts)
	}
	calls := cdt905Calls(t, log)
	if len(calls) != 1 {
		t.Fatalf("intercom calls = %q, want exactly one page", calls)
	}
	for _, want := range []string{"send", "--sid " + cdt905SettingSid, "run r1 halted: operator_halt"} {
		if !strings.Contains(calls[0], want) {
			t.Errorf("argv %q lacks %q", calls[0], want)
		}
	}
	for _, noise := range []string{cdt905NoiseIntercom, cdt905NoiseClaude} {
		if strings.Contains(calls[0], noise) {
			t.Errorf("argv %q carries the env sid %q — the setting alone names the sid", calls[0], noise)
		}
	}
	raw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "runs", "chief", "notified.jsonl"))
	if err != nil {
		t.Fatalf("read the page record: %v", err)
	}
	if !strings.Contains(string(raw), `"delivered":true`) {
		t.Errorf("the page record %s carries no delivered outcome", raw)
	}

	// The delivered outcome is the dedupe: a re-scan pages nothing.
	if _, err := c.ScanHalts(ctx); err != nil {
		t.Fatalf("re-scan: %v", err)
	}
	if calls := cdt905Calls(t, log); len(calls) != 1 {
		t.Errorf("intercom calls = %q after a re-scan, want the delivered halt to stay paged once", calls)
	}

	// A second halt pages its own once, with the same pinned sid.
	seedHalt(t, eng, "r2", run.ReasonWorkflowHalt, "the workflow halted")
	if _, err := c.ScanHalts(ctx); err != nil {
		t.Fatalf("scan over the second halt: %v", err)
	}
	calls = cdt905Calls(t, log)
	if len(calls) != 2 {
		t.Fatalf("intercom calls = %q, want one page per halt", calls)
	}
	if !strings.Contains(calls[1], "--sid "+cdt905SettingSid) ||
		!strings.Contains(calls[1], "run r2 halted: workflow_halt") {
		t.Errorf("the second page %q is not the pinned-sid page of r2", calls[1])
	}

	// The post-release question carries the same sid.
	if err := c.pageReleaseQuestion(ctx, releaseRef{Version: "v9.9.9"}, 7,
		"the deploy needs the operator"); err != nil {
		t.Fatalf("the question page: %v", err)
	}
	calls = cdt905Calls(t, log)
	if len(calls) != 3 {
		t.Fatalf("intercom calls = %q, want the question page as the third", calls)
	}
	if !strings.Contains(calls[2], "--sid "+cdt905SettingSid) ||
		!strings.Contains(calls[2], "release v9.9.9 needs the operator") {
		t.Errorf("the question page %q lacks the pinned sid", calls[2])
	}
}

// AC6: a page the CLI rejects as a configuration failure is reported once per
// chiefd process. Both of the CLI's configuration refusals are covered — exit 2
// naming no session id (`INTERCOM_SID`/`CLAUDE_SESSION_ID` absent, the live
// incident) and exit 2 naming a sid it refuses (`invalid --sid`) — and for each
// the CLI is called at most once across two undelivered halts and repeated
// scans, the record gains at most one pair, and the operator line carrying
// `phone channel not configured` appears exactly once.
func TestCDT905AC6ConfigFailureReportsOnceNoRetry(t *testing.T) {
	for _, tc := range []struct{ name, refusal string }{
		{"no session id", cdt905NoSessionErr},
		{"invalid --sid", cdt905InvalidSidErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			root, log := cdt905Root(t, 2, tc.refusal)
			cdt905Config(t, `{"schema": 1, "phone_sid": "`+cdt905SettingSid+`"}`)
			var report bytes.Buffer
			c := cdt905Chief(t, eng, root, &report)
			seedHalt(t, eng, "r1", run.ReasonOperatorHalt, "the operator stopped it")
			seedHalt(t, eng, "r2", run.ReasonWorkflowHalt, "the workflow halted")

			ctx := context.Background()
			for i := 0; i < 3; i++ {
				if _, err := c.ScanHalts(ctx); err != nil {
					t.Fatalf("scan %d: %v", i, err)
				}
			}
			calls := cdt905Calls(t, log)
			if len(calls) > 1 {
				t.Errorf("intercom calls = %q, want at most one: the channel stops paging per halt", calls)
			}
			if n := cdt905ReportCount(&report); n != 1 {
				t.Errorf("the operator channel carries %d lines naming the unconfigured phone channel, want exactly 1: %s",
					n, report.String())
			}
			if !strings.Contains(report.String(), "phone channel not configured") {
				t.Errorf("the report %q lacks the spec's phrase", report.String())
			}
			raw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
				".claude", "runs", "chief", "notified.jsonl"))
			if err != nil {
				t.Fatalf("read the page record: %v", err)
			}
			lines := 0
			for _, line := range strings.Split(string(raw), "\n") {
				if strings.TrimSpace(line) != "" {
					lines++
				}
			}
			if lines > 2 {
				t.Errorf("the page record holds %d lines, want at most one intent/outcome pair:\n%s", lines, raw)
			}
			// The question page stops too.
			if err := c.pageReleaseQuestion(ctx, releaseRef{Version: "v9.9.9"}, 8,
				"the deploy needs the operator"); err != nil {
				t.Fatalf("the question page: %v", err)
			}
			if calls := cdt905Calls(t, log); len(calls) > 1 {
				t.Errorf("intercom calls = %q after the question page, want the stop to hold", calls)
			}
		})
	}
}

// AC6: a setting chiefd cannot read is a configuration failure at read time.
// A malformed setting pages nothing at all (zero CLI calls, zero record bytes)
// and is named once; every scan after it stays silent.
func TestCDT905AC6MalformedSettingPagesNothingAndReportsOnce(t *testing.T) {
	for _, body := range []string{
		`{"schema": 1, "phone_sid": 42}`,
		`{ not json`,
		`{"schema": 1, "phone_sid": "not a usable sid"}`,
		`{"schema": 1, "phone_sid": "../escape"}`,
	} {
		t.Run(body, func(t *testing.T) {
			eng := newEngine(t)
			root, log := cdt905Root(t, 0, "")
			cdt905Config(t, body)
			var report bytes.Buffer
			c := cdt905Chief(t, eng, root, &report)
			seedHalt(t, eng, "r1", run.ReasonOperatorHalt, "the operator stopped it")
			seedHalt(t, eng, "r2", run.ReasonWorkflowHalt, "the workflow halted")

			ctx := context.Background()
			for i := 0; i < 3; i++ {
				if _, err := c.ScanHalts(ctx); err != nil {
					t.Fatalf("scan %d: %v", i, err)
				}
			}
			if err := c.pageReleaseQuestion(ctx, releaseRef{Version: "v9.9.9"}, 9,
				"the deploy needs the operator"); err != nil {
				t.Fatalf("the question page: %v", err)
			}
			if calls := cdt905Calls(t, log); len(calls) != 0 {
				t.Errorf("intercom calls = %q, want zero: a broken setting behaves as off", calls)
			}
			if n := cdt905RecordBytes(t); n != 0 {
				t.Errorf("the page record holds %d bytes, want zero appends", n)
			}
			if n := cdt905ReportCount(&report); n != 1 {
				t.Errorf("the operator channel carries %d lines naming the unconfigured phone channel, want exactly 1: %s",
					n, report.String())
			}
		})
	}
}
