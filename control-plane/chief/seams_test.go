package chief

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// argvRecorder is a stub script the seams exec: it records its argv as one
// line, so a test can hold the exact call the seam made, and prints one
// canned stdout line.
func argvStub(stdout string) string {
	return `#!/usr/bin/env bash
printf '%s\n' "$*" >> "$CHIEF_SEAM_LOG"
printf '%s\n' ` + stdout + `
`
}

// plantSeam writes the stub script at a fixture plugin root and returns the
// root and the log path.
func plantSeam(t *testing.T, rel, stdout string) (string, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(argvStub(stdout)), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "argv.log")
	t.Setenv("CHIEF_SEAM_LOG", log)
	return root, log
}

// The ticket seam execs the plugin's own ticket verbs as argv — one call per
// record, the store root the backlog rule names, the slug from the verbs'
// own output.
func TestTicketCLIExecsThePluginVerbs(t *testing.T) {
	root, log := plantSeam(t, "skills/backlog/ticket.sh", "'Added: /store/dark-launch.md'")
	store := t.TempDir()
	seat := &ticketCLI{
		root:  func() (string, error) { return root, nil },
		store: func() (string, error) { return store, nil },
	}
	rec, err := seat.Create(context.Background(), TicketRequest{
		Kind: "ticket", Title: "Dark launch", Problem: "the premise"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if rec.Slug != "dark-launch" || rec.Path != "/store/dark-launch.md" {
		t.Errorf("record = %+v, want the slug from the verbs' output", rec)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	argv := string(raw)
	for _, want := range []string{
		"create", "--root " + store, "--title Dark launch", "--problem the premise",
	} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q", argv, want)
		}
	}
	if strings.Contains(argv, "--kind") {
		t.Errorf("a plain ticket record passes no kind: %q", argv)
	}

	// A child record rides the epic frontmatter of the store's own shape.
	if _, err := seat.Create(context.Background(), TicketRequest{
		Kind: "child", Title: "Child one", Problem: "p",
		EpicParent: "dark-launch", ChildID: "C1"}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(log)
	argv = strings.Split(string(raw), "\n")[1]
	for _, want := range []string{"--kind child", "--epic-parent dark-launch", "--child-id C1"} {
		if !strings.Contains(argv, want) {
			t.Errorf("child argv %q lacks %q", argv, want)
		}
	}
}

// The real ticket verbs write the store: the seam is the plugin's own CLI,
// not a reimplementation of it.
func TestTicketCLIRunsTheRealVerbs(t *testing.T) {
	root, err := os.MkdirTemp("", "chief-store-*")
	if err != nil {
		t.Fatal(err)
	}
	// The store's lock dir sits under .claude/, which a real $MROOT carries.
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVTEAM_MROOT", root)
	seat := &ticketCLI{
		root:  func() (string, error) { return "../..", nil },
		store: func() (string, error) { return root, nil },
	}
	rec, err := seat.Create(context.Background(), TicketRequest{
		Kind: "ticket", Title: "Chief Seams Test", Problem: "the premise"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "backlog", rec.Slug+".md")); err != nil {
		t.Fatalf("the store holds no record: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "backlog.md")); err != nil {
		t.Fatalf("the store index is missing: %v", err)
	}
}

// The Model map seam resolves through resolve-model.sh: a map hit is the
// script's own output, an empty resolution is the Tier default, and an
// unnamed agent never execs the script.
func TestModelMapResolution(t *testing.T) {
	t.Run("a map hit is the script output", func(t *testing.T) {
		root, log := plantSeam(t, "skills/model-map/resolve-model.sh", "'sonnet'")
		m := &bashModelMap{root: func() (string, error) { return root, nil }}
		model, source, err := m.Resolve(context.Background(), "ic5")
		if err != nil {
			t.Fatal(err)
		}
		if model != "sonnet" || source != "map" {
			t.Errorf("model = %q/%q, want sonnet/map", model, source)
		}
		raw, _ := os.ReadFile(log)
		if !strings.Contains(string(raw), "ic5") {
			t.Errorf("argv %q lacks the agent", raw)
		}
	})
	t.Run("an empty resolution is the tier default", func(t *testing.T) {
		root, _ := plantSeam(t, "skills/model-map/resolve-model.sh", "''")
		m := &bashModelMap{root: func() (string, error) { return root, nil }}
		model, source, err := m.Resolve(context.Background(), "ic5")
		if err != nil {
			t.Fatal(err)
		}
		if model != tierDefaultModel() || source != "tier-default" {
			t.Errorf("model = %q/%q, want the tier default", model, source)
		}
	})
	t.Run("an unnamed agent never execs the script", func(t *testing.T) {
		root, log := plantSeam(t, "skills/model-map/resolve-model.sh", "''")
		m := &bashModelMap{root: func() (string, error) { return root, nil }}
		model, source, err := m.Resolve(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		if model != tierDefaultModel() || source != "tier-default" {
			t.Errorf("model = %q/%q, want the tier default", model, source)
		}
		if _, err := os.Stat(log); err == nil {
			t.Error("the script ran for an unnamed agent")
		}
	})
	t.Run("the real script falls back to the tier default with no layers", func(t *testing.T) {
		// CDT-656 hermeticity: the fixture is its own git checkout with the
		// REAL resolve-model.sh + mappable-names.sh copied in and no
		// `.claude/dev-team` layer — the script's MROOT rule follows the git
		// common dir, so against the live worktree it would read the shared
		// store's local Model map layer and see a map hit on a DRI machine.
		// The map-hit cases are the script's own suite; the seam only execs
		// the real script on a layer-free fixture (AC3: the tier default).
		root := t.TempDir()
		if err := exec.Command("git", "-C", root, "init", "-q").Run(); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "skills/model-map"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"resolve-model.sh", "mappable-names.sh"} {
			src, err := os.ReadFile(filepath.Join("../..", "skills/model-map", f))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "skills/model-map", f), src, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("HOME", root)
		// The script's MROOT rule follows `git rev-parse --git-common-dir`
		// from the PROCESS cwd, and bash() execs without a Dir override —
		// chdir into the fixture so the lookup lands on the layer-free
		// checkout, never the shared worktree store.
		t.Chdir(root)
		m := &bashModelMap{root: func() (string, error) { return root, nil }}
		model, source, err := m.Resolve(context.Background(), "ic5")
		if err != nil {
			t.Fatalf("resolve-model.sh: %v", err)
		}
		if model != tierDefaultModel() || source != "tier-default" {
			t.Errorf("model = %q/%q, want the tier default", model, source)
		}
	})
}

// The phone seam pages through the intercom CLI's own send verb — one argv
// value, the sid pinned when the chief carries one.
func TestIntercomPageExecsTheSendVerb(t *testing.T) {
	root, log := plantSeam(t, "skills/intercom/intercom.sh", "'/state/outbox/q1.json'")
	p := &intercomPhone{root: func() (string, error) { return root, nil },
		sid: "ops-session"}
	if err := p.Page(context.Background(), "r1",
		"run r1 halted: stalled — no heartbeat for 2s (retry budget 2, 2 remaining)"); err != nil {
		t.Fatalf("page: %v", err)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	argv := string(raw)
	for _, want := range []string{"send", "--sid ops-session",
		"run r1 halted: stalled — no heartbeat for 2s (retry budget 2, 2 remaining)"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q", argv, want)
		}
	}
	// The message is one argv value, never an assembled shell string.
	if !strings.Contains(argv, "\n") {
		t.Error("the recorder should hold one line per call")
	}
}

// --- SPEC-046 AC2: the run-option and advisor-token seams (M3) ------------

// The options seam execs skills/autopilot/parse-flags.sh as argv with the
// composed tokens of the present fields: the tier, council-tier, and max-loc
// vocabularies stay the script's, and its exit-64 refusal is the seam's typed
// refusal. An empty option set execs nothing.
func TestOptionSeamExecsThePluginParser(t *testing.T) {
	t.Run("the present tokens ride one argv", func(t *testing.T) {
		root, log := plantSeam(t, "skills/autopilot/parse-flags.sh", "''")
		v := &bashOptionFlags{root: func() (string, error) { return root, nil }}
		err := v.Validate(context.Background(), routeOptions{
			Tier: "light", CouncilTier: "skip", MaxLoc: "800", Concurrency: "4",
			WithAdvisor: "model.1", Autopilot: "patch",
			WallclockCap: "2700", IterationCap: "25"})
		if err != nil {
			t.Fatalf("validate: %v", err)
		}
		raw, err := os.ReadFile(log)
		if err != nil {
			t.Fatalf("the parser never ran: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 1 {
			t.Fatalf("parser calls = %q, want one exec for the option set", raw)
		}
		// Only the parser's own vocabulary composes: concurrency, the advisor
		// token, and the caps are checked elsewhere (SPEC-046 M3/M5).
		if want := "--tier=light --council-tier=skip --max-loc=800"; lines[0] != want {
			t.Errorf("argv = %q, want %q", lines[0], want)
		}
	})
	t.Run("an empty option set execs nothing", func(t *testing.T) {
		root, log := plantSeam(t, "skills/autopilot/parse-flags.sh", "''")
		v := &bashOptionFlags{root: func() (string, error) { return root, nil }}
		if err := v.Validate(context.Background(), routeOptions{}); err != nil {
			t.Fatalf("validate: %v", err)
		}
		if _, err := os.Stat(log); !os.IsNotExist(err) {
			t.Errorf("the parser ran for an empty option set (stat: %v)", err)
		}
	})
	t.Run("the parser's exit 64 is a typed refusal", func(t *testing.T) {
		root, _ := plantAutopilotParser(t, 64)
		v := &bashOptionFlags{root: func() (string, error) { return root, nil }}
		err := v.Validate(context.Background(), routeOptions{Tier: "Standard"})
		if !errors.Is(err, ErrIllegalRunOption) {
			t.Fatalf("err = %v, want ErrIllegalRunOption", err)
		}
	})
	t.Run("the real parser admits its own vocabulary", func(t *testing.T) {
		v := &bashOptionFlags{root: func() (string, error) { return "../..", nil }}
		ctx := context.Background()
		sets := []routeOptions{
			{Tier: "light", CouncilTier: "skip", MaxLoc: "1"},
			{Tier: "standard", CouncilTier: "light", MaxLoc: "unbound"},
			{Tier: "full", CouncilTier: "full", MaxLoc: "1200"},
		}
		for _, opts := range sets {
			if err := v.Validate(ctx, opts); err != nil {
				t.Errorf("options %+v: %v", opts, err)
			}
		}
	})
	t.Run("the real parser refuses a value outside its vocabulary", func(t *testing.T) {
		v := &bashOptionFlags{root: func() (string, error) { return "../..", nil }}
		ctx := context.Background()
		sets := []routeOptions{
			{Tier: "skip"}, {Tier: "Standard"}, {CouncilTier: "standard"},
			{CouncilTier: "off"}, {MaxLoc: "0"}, {MaxLoc: "-8"}, {MaxLoc: "UNBOUND"},
			{MaxLoc: "unbound "}, {Tier: "light", CouncilTier: "ultra"},
		}
		for _, opts := range sets {
			if err := v.Validate(ctx, opts); !errors.Is(err, ErrIllegalRunOption) {
				t.Errorf("options %+v err = %v, want ErrIllegalRunOption", opts, err)
			}
		}
	})
}

// The advisor seam execs skills/advisor/parse-flags.sh as argv with the flag
// form the token names: the model-token grammar is the plugin's own
// (SPEC-039 M37), including the reserved null and --clear tokens.
func TestAdvisorSeamExecsThePluginAdvisorParser(t *testing.T) {
	t.Run("the flag form rides the token", func(t *testing.T) {
		root, log := plantSeam(t, "skills/advisor/parse-flags.sh",
			`'{"enabled":true,"source":"flag"}'`)
		v := &bashAdvisorFlags{root: func() (string, error) { return root, nil }}
		ctx := context.Background()
		if err := v.Validate(ctx, advisorOn); err != nil {
			t.Fatalf("bare: %v", err)
		}
		if err := v.Validate(ctx, "swift-x/model.1"); err != nil {
			t.Fatalf("model: %v", err)
		}
		raw, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		argv := string(raw)
		if !strings.Contains(argv, "--with-advisor\n") {
			t.Errorf("argv %q lacks the valueless --with-advisor for the bare token", argv)
		}
		if !strings.Contains(argv, "--with-advisor=swift-x/model.1") {
			t.Errorf("argv %q lacks the model token", argv)
		}
	})
	t.Run("the parser's exit 64 is a typed refusal", func(t *testing.T) {
		root, _ := plantAutopilotParser(t, 64)
		v := &bashAdvisorFlags{root: func() (string, error) { return root, nil }}
		if err := v.Validate(context.Background(), "null"); !errors.Is(err, ErrIllegalAdvisorModel) {
			t.Fatalf("err = %v, want ErrIllegalAdvisorModel", err)
		}
	})
	t.Run("the real parser admits its own grammar", func(t *testing.T) {
		v := &bashAdvisorFlags{root: func() (string, error) { return "../..", nil }}
		ctx := context.Background()
		for _, token := range []string{advisorOn, "opus", "swift-x/model.1+@_~-", "a:b@c"} {
			if err := v.Validate(ctx, token); err != nil {
				t.Errorf("token %q: %v", token, err)
			}
		}
	})
	t.Run("the real parser refuses a reserved or malformed token", func(t *testing.T) {
		v := &bashAdvisorFlags{root: func() (string, error) { return "../..", nil }}
		ctx := context.Background()
		for _, token := range []string{"null", "--clear", "a..b", "bad model",
			"mo|del", "mod;el", "tu*r"} {
			if err := v.Validate(ctx, token); !errors.Is(err, ErrIllegalAdvisorModel) {
				t.Errorf("token %q err = %v, want ErrIllegalAdvisorModel", token, err)
			}
		}
	})
}

// The CI seam decodes the envelope `gh run view --json jobs` really writes: the
// job rows under the `jobs` key, the fields the watch reads, and the step rows it
// does not read. The bare array is `gh run list`'s shape alone — a jobs decode
// that expects it fails every production read, and the CI leg then classifies
// nothing and reads a conclusion it cannot see (SPEC-063 ### CDT-861 AC2, AC4).
func TestTheCISeamDecodesTheGhJobsEnvelope(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "gh-run-view-jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	w := &ghCIWatch{gh: func(_ context.Context, args ...string) (string, error) {
		argv = args
		return string(raw), nil
	}}
	jobs, err := w.Jobs(context.Background(), "5001")
	if err != nil {
		t.Fatalf("jobs: %v", err)
	}
	if strings.Join(argv, " ") != "run view 5001 --json jobs" {
		t.Errorf("argv = %v, want the jobs read", argv)
	}
	if len(jobs) != 2 {
		t.Fatalf("jobs = %+v, want the two rows gh named", jobs)
	}
	if jobs[0].DatabaseID != "74120938211" || jobs[0].Name != "Go tests" ||
		jobs[0].Status != "completed" || jobs[0].Conclusion != "failure" {
		t.Errorf("first job = %+v, want the failed Go suite", jobs[0])
	}
	if jobs[1].DatabaseID != "74120938344" || jobs[1].Conclusion != "success" {
		t.Errorf("second job = %+v, want the succeeded lane", jobs[1])
	}

	// The array shape belongs to `gh run list`. This read refuses it under its
	// own label, so the leg reports the unreadable detail it read.
	arr := &ghCIWatch{gh: func(context.Context, ...string) (string, error) {
		return `[{"databaseId":1,"name":"Go tests","status":"completed",` +
			`"conclusion":"failure"}]`, nil
	}}
	if _, err := arr.Jobs(context.Background(), "5001"); err == nil ||
		!strings.Contains(err.Error(), "gh run view") {
		t.Errorf("array decode err = %v, want the labelled decode refusal", err)
	}
	// The envelope with no jobs is the empty set, not a refusal.
	empty := &ghCIWatch{gh: func(context.Context, ...string) (string, error) {
		return `{"jobs":[]}`, nil
	}}
	if jobs, err := empty.Jobs(context.Background(), "5001"); err != nil || len(jobs) != 0 {
		t.Errorf("empty envelope = (%+v, %v), want no jobs and no error", jobs, err)
	}
}
