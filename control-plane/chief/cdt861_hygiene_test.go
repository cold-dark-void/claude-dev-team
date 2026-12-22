package chief

import (
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// SPEC-063 ### CDT-861 AC5 — the release hygiene check
// ---------------------------------------------------------------------------

// AC5: the release commit's full changed-path list against the hygiene predicate.
// Every match opens a needs-operator question naming the paths and blocks the
// deploy.
func TestTheReleaseHygieneCheckNamesEveryResiduePath(t *testing.T) {
	residue := []string{
		"control-plane/chief/journal.db",
		".claude/runs/chief/notified.jsonl",
		"docs/render/CDT-861-board.PNG",
		"shots/Home.png",
		"control-plane/cmd/chiefd/store.DB",
	}
	f := cdt861Release(t)
	f.git.paths = append([]string{"control-plane/chief/board.go"}, residue...)

	f.scan()
	detail, ok := f.stepDetail(cdt861Episode, stepHygiene, "residue")
	if !ok {
		t.Fatal("the hygiene leg journaled no residue step (AC5)")
	}
	for _, path := range residue {
		if !strings.Contains(detail, path) {
			t.Errorf("hygiene step = %q, want it to name %s (AC5)", detail, path)
		}
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok {
		t.Fatal("the board carries no episode row")
	}
	if !rs.NeedsOperator {
		t.Error("the residue served no needs_operator row (AC5)")
	}
	for _, path := range residue {
		if !strings.Contains(rs.OperatorQuestion, path) {
			t.Errorf("question = %q, want it to name %s (AC5)", rs.OperatorQuestion, path)
		}
	}
	if !strings.Contains(rs.OperatorQuestion, "release hygiene blocks the deploy") {
		t.Errorf("question = %q, want it to name the block", rs.OperatorQuestion)
	}
	// The deploy and every later leg are blocked.
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want the deploy blocked (AC5)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepPlugin, "verified"); ok {
		t.Error("the plugin leg ran past a hygiene block")
	}
	// One page for the one question, across every later tick.
	for i := 0; i < 3; i++ {
		f.move(stepTickCDT861)
		f.scan()
	}
	if pages := f.phone.recorded(); len(pages) != 1 {
		t.Errorf("pages = %v, want exactly one (AC8)", pages)
	}
	if n := f.stepCount(cdt861Episode, stepQuestion, ""); n != 1 {
		t.Errorf("question rows = %d, want one (AC8)", n)
	}

	// The residue is dropped from the release: the leg answers clean, the
	// question clears, and the deploy goes.
	f.git.paths = []string{"control-plane/chief/board.go"}
	f.move(stepTickCDT861)
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepHygiene, "clean"); !ok {
		t.Error("the clean re-read journaled no clean step (AC5)")
	}
	rs, _ = f.runRow(cdt861Episode)
	if rs.NeedsOperator || rs.OperatorQuestion != "" {
		t.Errorf("episode row = %+v, want the question cleared (AC8)", rs)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the deploy after the clear", n)
	}
}

// AC5: the predicate itself — `\.db`, `.claude/runs`, `\.png`, case-insensitive —
// over the full path list, with the near misses it must not flag.
func TestTheReleaseHygienePredicate(t *testing.T) {
	cases := []struct {
		name  string
		paths []string
		want  []string
	}{
		{"a database file", []string{"control-plane/runs.db"},
			[]string{"control-plane/runs.db"}},
		{"the run journal directory", []string{".claude/runs/chief/board.json"},
			[]string{".claude/runs/chief/board.json"}},
		{"a render", []string{"docs/render/861.png"}, []string{"docs/render/861.png"}},
		{"case-insensitive spellings",
			[]string{"A.DB", "x/.Claude/Runs/y", "Shot.PNG"},
			[]string{"A.DB", "x/.Claude/Runs/y", "Shot.PNG"}},
		{"every residue of one commit",
			[]string{"a.db", "clean.go", ".claude/runs/x", "b.PNG"},
			[]string{"a.db", ".claude/runs/x", "b.PNG"}},
		{"the sqlite side files of a committed journal",
			[]string{"control-plane/run.db-wal", "x.db-shm", "y.db-journal"},
			[]string{"control-plane/run.db-wal", "x.db-shm", "y.db-journal"}},
		{"a residue path with a suffix past the extension",
			[]string{"shots/foo.png.bak", "state/local.dbx", "backup/.claude/runs.tar"},
			[]string{"shots/foo.png.bak", "state/local.dbx", "backup/.claude/runs.tar"}},
		{"a clean release", []string{"control-plane/chief/board.go",
			"skills/release/SKILL.md", "docs/plan.md", "notes-db-extract.md"}, nil},
		{"no paths", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hygieneViolations(tc.paths)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("hygieneViolations(%v) = %v, want %v", tc.paths, got, tc.want)
			}
		})
	}
}

// AC5: an unreadable changed-path list is not a clean release. The leg blocks and
// asks, and the deploy never starts.
func TestTheReleaseHygieneReadFailsClosed(t *testing.T) {
	cases := []struct {
		name  string
		paths []string
	}{
		{"the diff read is empty", nil},
		{"the diff read is blank lines", []string{"", "  "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cdt861Release(t)
			f.git.paths = tc.paths
			f.scan()
			if _, ok := f.stepDetail(cdt861Episode, stepHygiene, "unreadable"); !ok {
				t.Error("the unreadable path list journaled no unreadable step (AC5)")
			}
			if _, ok := f.stepDetail(cdt861Episode, stepHygiene, "clean"); ok {
				t.Error("the unreadable path list read as clean (AC5)")
			}
			rs, _ := f.runRow(cdt861Episode)
			if !rs.NeedsOperator {
				t.Error("the unreadable read served no needs_operator row (AC5)")
			}
			if n := f.deploy.spawnCalls(); n != 0 {
				t.Errorf("setup.sh spawns = %d, want the deploy blocked", n)
			}
		})
	}
}
