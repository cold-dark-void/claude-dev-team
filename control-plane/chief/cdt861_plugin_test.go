package chief

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// SPEC-063 ### CDT-861 AC6 — the plugin update
// ---------------------------------------------------------------------------

// errCDT861Clone is the clone/timeout refusal AC6 buys retries for, and
// errCDT861PluginOther is a refusal of another kind, which retries get none.
var (
	errCDT861Clone  = errors.New("plugin update failed: timeout cloning the marketplace repo")
	errCDT861Plugin = errors.New("plugin update failed: manifest is not valid JSON")
)

// AC6: the seam runs the two verbs in the spec's own words, the second with the
// clone-timeout env, and reads the installed version out of the plugin record.
func TestThePluginSeamRunsThePinnedCommands(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude", "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := `{"version":2,"plugins":{"dev-team-edge@cold-dark-void":` +
		`[{"version":"2.10.19","installPath":"/cache/dev-team-edge/2.10.19"}]}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "plugins",
		"installed_plugins.json"), []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}

	var argv [][]string
	var envs [][]string
	p := &pluginCLI{
		home: func() (string, error) { return home, nil },
		run: func(_ context.Context, env []string, args ...string) (string, error) {
			argv = append(argv, args)
			envs = append(envs, env)
			return "", nil
		},
	}
	ctx := context.Background()
	if err := p.MarketplaceUpdate(ctx); err != nil {
		t.Fatalf("marketplace update: %v", err)
	}
	if err := p.UpdatePlugin(ctx); err != nil {
		t.Fatalf("plugin update: %v", err)
	}
	if len(argv) != 2 {
		t.Fatalf("plugin verbs = %d, want two", len(argv))
	}
	if got := strings.Join(argv[0], " "); got != "claude plugin marketplace update cold-dark-void" {
		t.Errorf("verb 1 = %q, want the marketplace update of the named marketplace", got)
	}
	if got := strings.Join(argv[1], " "); got != "claude plugin update dev-team-edge@cold-dark-void" {
		t.Errorf("verb 2 = %q, want the update of the named plugin", got)
	}
	if len(envs[0]) != 0 {
		t.Errorf("verb 1 env = %v, want none", envs[0])
	}
	if strings.Join(envs[1], ",") != "CLAUDE_CODE_PLUGIN_GIT_TIMEOUT_MS=500000" {
		t.Errorf("verb 2 env = %v, want the 500 s clone timeout (AC6)", envs[1])
	}

	got, err := p.InstalledVersion(ctx)
	if err != nil || got != "2.10.19" {
		t.Errorf("installed version = %q (err %v), want 2.10.19 from the plugin record",
			got, err)
	}

	// A record with no entry for the plugin is unreadable, never an empty version.
	if err := os.WriteFile(filepath.Join(home, ".claude", "plugins",
		"installed_plugins.json"), []byte(`{"version":2,"plugins":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.InstalledVersion(ctx); err == nil {
		t.Error("the missing plugin record read as an installed version")
	}

	// AC6: a record that names two versions of the plugin names no current one.
	// The leg reads one version, so an ambiguous record is an error, never the
	// first entry.
	two := `{"version":2,"plugins":{"dev-team-edge@cold-dark-void":` +
		`[{"version":"2.10.19","scope":"user","installPath":"/cache/2.10.19"},` +
		`{"version":"2.10.18","scope":"project","installPath":"/cache/2.10.18"}]}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "plugins",
		"installed_plugins.json"), []byte(two), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = p.InstalledVersion(ctx)
	if err == nil {
		t.Fatal("the two-version record read as one installed version")
	}
	for _, want := range []string{"2.10.19", "2.10.18", "no single current version"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the ambiguity error = %q, want it to name %s", err, want)
		}
	}
	// The same version in two scopes is one version: the record is unambiguous.
	same := `{"version":2,"plugins":{"dev-team-edge@cold-dark-void":` +
		`[{"version":"2.10.19","scope":"user","installPath":"/cache/2.10.19"},` +
		`{"version":"2.10.19","scope":"project","installPath":"/other/2.10.19"}]}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "plugins",
		"installed_plugins.json"), []byte(same), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := p.InstalledVersion(ctx); err != nil || got != "2.10.19" {
		t.Errorf("installed version = %q (err %v), want 2.10.19 from a two-scope record",
			got, err)
	}
}

// AC6: with CI green and hygiene clean the leg runs the marketplace update, the
// plugin update, and the installed-version check against the release version —
// each journaled once.
func TestThePluginUpdateVerifiesTheInstalledVersion(t *testing.T) {
	f := cdt861Release(t)
	f.scan()

	marketplace, updates := f.plugin.calls()
	if marketplace != 1 || updates != 1 {
		t.Errorf("plugin verbs = %d marketplace, %d update, want one of each",
			marketplace, updates)
	}
	for _, want := range []string{"marketplace", "attempt:1", "verified"} {
		if n := f.stepKeyCount(cdt861Episode, stepPlugin, want); n != 1 {
			t.Errorf("plugin rows keyed %s = %d, want one", want, n)
		}
	}
	detail, ok := f.stepDetail(cdt861Episode, stepPlugin, "verified")
	if !ok || !strings.Contains(detail, "2.10.19") {
		t.Errorf("verified step = %q, want it to name the installed version (AC6)", detail)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepQuestion, ""); ok {
		t.Error("a verified plugin opened a question")
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the deploy after the verified plugin", n)
	}

	// A second tick and a rebooted chiefd run no verb twice.
	f.move(stepTickCDT861)
	f.scan()
	f.reboot()
	f.scan()
	if marketplace, updates = f.plugin.calls(); marketplace != 1 || updates != 1 {
		t.Errorf("plugin verbs after a reboot = %d marketplace, %d update, want one of "+
			"each (AC1)", marketplace, updates)
	}
}

// AC6: clone errors retry to three attempts in total, every one journaled, and
// the third failure opens a needs-operator question and blocks the deploy.
func TestThePluginUpdateRetriesCloneErrorsThreeTimesThenAsks(t *testing.T) {
	f := cdt861Release(t)
	f.plugin.mu.Lock()
	// The refusals leave the install at the pre-release version: the standing
	// question's condition is the installed record, so it must say the install
	// is not the release.
	f.plugin.installed = "2.10.18"
	f.plugin.updateErrs = []error{errCDT861Clone, errCDT861Clone, errCDT861Clone}
	f.plugin.mu.Unlock()

	for i := 0; i < 4; i++ {
		f.scan()
		f.move(stepTickCDT861)
	}

	_, updates := f.plugin.calls()
	if updates != 3 {
		t.Errorf("plugin update calls = %d, want exactly three attempts (AC6)", updates)
	}
	if n := f.stepCount(cdt861Episode, stepPlugin, "refused"); n != 3 {
		t.Errorf("journaled refusals = %d, want one per attempt (AC6)", n)
	}
	var keys []string
	for _, s := range f.stepsOf(cdt861Episode) {
		if s.Step == stepPlugin && s.Outcome == "refused" {
			keys = append(keys, s.KeyDetail)
		}
	}
	if strings.Join(keys, ",") != "attempt:1,attempt:2,attempt:3" {
		t.Errorf("attempt keys = %v, want the three numbered attempts (AC6)", keys)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator after the third failure", rs)
	}
	if !strings.Contains(rs.OperatorQuestion, "3") ||
		!strings.Contains(rs.OperatorQuestion, "clone") {
		t.Errorf("question = %q, want it to name the spent clone retries (AC6)",
			rs.OperatorQuestion)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want the deploy blocked (AC6)", n)
	}
	if pages := f.phone.recorded(); len(pages) != 1 {
		t.Errorf("pages = %v, want exactly one (AC8)", pages)
	}
}

// AC6: a non-clone error blocks at once — no retry budget applies to it.
func TestANonClonePluginErrorBlocksAtOnce(t *testing.T) {
	f := cdt861Release(t)
	f.plugin.mu.Lock()
	f.plugin.installed = "2.10.18"
	f.plugin.updateErrs = []error{errCDT861Plugin}
	f.plugin.mu.Unlock()

	for i := 0; i < 3; i++ {
		f.scan()
		f.move(stepTickCDT861)
	}
	if _, updates := f.plugin.calls(); updates != 1 {
		t.Errorf("plugin update calls = %d, want one: a non-clone error retries nothing "+
			"(AC6)", updates)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepPlugin, "blocked"); !ok {
		t.Error("the non-clone refusal journaled no blocked step (AC6)")
	}
	rs, _ := f.runRow(cdt861Episode)
	if !rs.NeedsOperator || !strings.Contains(rs.OperatorQuestion, "non-clone error") {
		t.Errorf("episode row = %+v, want a question naming the non-clone error (AC6)", rs)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want the deploy blocked", n)
	}
}

// AC6: the leg verifies the installed version equals the release version. A
// mismatch and an unreadable record both block with a question.
func TestThePluginUpdateChecksTheInstalledVersionAgainstTheRelease(t *testing.T) {
	cases := []struct {
		name         string
		installed    string
		installedErr error
		want         string
	}{
		{"an older install", "2.10.18", nil, "2.10.18"},
		{"an unreadable record", "", errors.New("no such file"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cdt861Release(t)
			f.plugin.mu.Lock()
			f.plugin.installed = tc.installed
			f.plugin.installedErr = tc.installedErr
			f.plugin.mu.Unlock()

			f.scan()
			if _, ok := f.stepDetail(cdt861Episode, stepPlugin, "verified"); ok {
				t.Error("the leg journaled a verified step without the version proof (AC6)")
			}
			rs, ok := f.runRow(cdt861Episode)
			if !ok || !rs.NeedsOperator {
				t.Fatalf("episode row = %+v, want needs_operator (AC6)", rs)
			}
			if tc.want != "" && !strings.Contains(rs.OperatorQuestion, tc.want) {
				t.Errorf("question = %q, want it to name the installed version %s",
					rs.OperatorQuestion, tc.want)
			}
			if !strings.Contains(rs.OperatorQuestion, "plugin update blocks") {
				t.Errorf("question = %q, want it to name the block", rs.OperatorQuestion)
			}
			if n := f.deploy.spawnCalls(); n != 0 {
				t.Errorf("setup.sh spawns = %d, want the deploy blocked (AC6)", n)
			}
		})
	}
}

// AC6: the marketplace verb's own refusal blocks the leg — the plugin update is
// never run on a marketplace the update did not refresh.
func TestTheMarketplaceRefusalBlocksThePluginLeg(t *testing.T) {
	f := cdt861Release(t)
	f.plugin.mu.Lock()
	f.plugin.marketplaceErr = errors.New("marketplace update failed: not a git repository")
	f.plugin.mu.Unlock()

	f.scan()
	if _, updates := f.plugin.calls(); updates != 0 {
		t.Errorf("plugin update calls = %d, want none after the marketplace refusal", updates)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepPlugin, "refused"); !ok {
		t.Error("the marketplace refusal journaled no refused step")
	}
	rs, _ := f.runRow(cdt861Episode)
	if !rs.NeedsOperator {
		t.Error("the marketplace refusal served no needs_operator row")
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want the deploy blocked", n)
	}
}

// AC8: the plugin block clears when its condition clears. The standing question
// asked about the installed record, so a later tick re-reads it, and the install
// that answers the release version journals the `plugin/verified` row — the same
// clearing row a fresh leg writes. The refused verb is never re-run: the episode
// spent its attempts, and the question pages exactly once.
func TestThePluginBlockClearsWhenTheInstallAnswersTheRelease(t *testing.T) {
	f := cdt861Release(t)
	f.plugin.mu.Lock()
	f.plugin.installed = "2.10.18"
	f.plugin.updateErrs = []error{errCDT861Plugin}
	f.plugin.mu.Unlock()

	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepQuestion, stepPlugin); !ok {
		t.Fatal("the plugin refusal opened no question (AC6)")
	}
	_, updates := f.plugin.calls()

	// The operator installs the release by hand: the record answers 2.10.19.
	f.plugin.mu.Lock()
	f.plugin.installed = "2.10.19"
	f.plugin.mu.Unlock()
	f.move(stepTickCDT861)
	f.scan()

	if _, ok := f.stepDetail(cdt861Episode, stepPlugin, "verified"); !ok {
		t.Fatal("the repaired install journaled no verified row (AC8)")
	}
	if _, open := releaseQuestionOf(f.stepsOf(cdt861Episode)); open {
		t.Error("the plugin question stood open after the install answered (AC8)")
	}
	rs, _ := f.runRow(cdt861Episode)
	if rs.NeedsOperator {
		t.Error("the cleared plugin question still serves needs_operator (AC8)")
	}
	if _, updates2 := f.plugin.calls(); updates2 != updates {
		t.Errorf("plugin update calls = %d, want the refused verb unrun under the "+
			"standing question (AC6)", updates2)
	}
	if pages := f.phone.recorded(); len(pages) != 1 {
		t.Errorf("pages = %v, want exactly one across the clear (AC8)", pages)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the deploy after the clear (AC8)", n)
	}
}
func TestThePluginRetryBoundAndCloneReading(t *testing.T) {
	if DefaultPluginUpdateTries != 3 {
		t.Errorf("the default retry bound = %d, want three attempts", DefaultPluginUpdateTries)
	}
	for _, d := range []string{"timeout cloning the marketplace repo",
		"fatal: cannot clone", "git timeout after 500000ms", "clone timed out"} {
		if !isCloneError(d) {
			t.Errorf("isCloneError(%q) = false, want the clone family", d)
		}
	}
	for _, d := range []string{"manifest is not valid JSON", "permission denied",
		"HTTP 504 Gateway Time-out calling the registry", "context deadline exceeded"} {
		if isCloneError(d) {
			t.Errorf("isCloneError(%q) = true, want a non-clone refusal", d)
		}
	}
}
