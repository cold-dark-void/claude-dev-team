package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// ---------------------------------------------------------------------------
// SPEC-063 ### CDT-906 — the post-release watch's tag namespace and report
// ---------------------------------------------------------------------------
//
// The fixtures are the real thing: a bare origin, a plain clone of it on this
// node's default git config, and a release pushed into it with `git push origin
// master` plus `git push origin v<X.Y.Z>`. That push writes refs/tags/vX.Y.Z and
// refs/remotes/origin/master and never refs/remotes/origin/tags/vX.Y.Z, so these
// pins run on the namespace a real release leaves behind, with no fetch refspec
// added by hand. The CI, plugin, and deploy legs ride cdt861's seams: nothing
// here starts `gh`, the plugin CLI, setup.sh, or a network call.

const (
	cdt906Version = "v2.10.19"
	// cdt906Subject is the release fold's subject: the version token and the
	// ticket the release shipped.
	cdt906Subject = "fix: v2.10.19 — Chief reads its own release tag (CDT-906)."
	// cdt906Episode is the episode the release opens.
	cdt906Episode = "postrelease:v2.10.19"
)

// cdt906Repo is one real repository pair: the bare origin and the clone that is
// the record root, with the release commit's full SHA.
type cdt906Repo struct {
	origin  string
	root    string
	release string
}

// cdt906ReleaseRepo builds the pair, pushes master, and pushes the tag when
// version is not empty. The fixture asserts the two facts the ticket names: the
// clone carries git's default head-only fetch refspec, and its
// refs/remotes/origin/tags/ namespace is empty — the refspec that fills it is
// never added (AC1).
func cdt906ReleaseRepo(t *testing.T, subject, version string) *cdt906Repo {
	t.Helper()
	base := t.TempDir()
	r := &cdt906Repo{origin: filepath.Join(base, "origin.git"),
		root: filepath.Join(base, "clone")}
	cdt859Git(t, base, "init", "-q", "--bare", "-b", "master", r.origin)
	cdt859Git(t, base, "clone", "-q", r.origin, r.root)
	if err := os.WriteFile(filepath.Join(r.root, "watch.md"),
		[]byte(subject+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cdt859Git(t, r.root, "add", "watch.md")
	cdt859Git(t, r.root, "commit", "-q", "-m", subject)
	r.release = cdt859Git(t, r.root, "rev-parse", "HEAD")
	cdt859Git(t, r.root, "push", "-q", "origin", "master")
	if version != "" {
		cdt859Git(t, r.root, "tag", version)
		cdt859Git(t, r.root, "push", "-q", "origin", version)
	}
	if spec := cdt859Git(t, r.root, "config", "--get", "remote.origin.fetch"); spec !=
		"+refs/heads/*:refs/remotes/origin/*" {
		t.Fatalf("remote.origin.fetch = %q, want git's default head-only refspec", spec)
	}
	if out := cdt859Git(t, r.root, "for-each-ref", "refs/remotes/origin/tags"); strings.TrimSpace(out) != "" {
		t.Fatalf("the clone carries remote-tracking tags, want the empty namespace:\n%s", out)
	}
	t.Setenv("DEVTEAM_MROOT", r.root)
	return r
}

// tagAtCommit stands the tag at one commit of the clone, the way a tag made by
// hand lands: locally, with no push.
func (r *cdt906Repo) tagAtCommit(t *testing.T, version, sha string) {
	t.Helper()
	cdt859Git(t, r.root, "tag", "-f", version, sha)
}

// commitAhead adds one commit that never reaches origin and answers its SHA:
// the commit a tag can stand on while origin/master carries the release elsewhere.
func (r *cdt906Repo) commitAhead(t *testing.T, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, name),
		[]byte("ahead of origin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cdt859Git(t, r.root, "add", name)
	cdt859Git(t, r.root, "commit", "-q", "-m", "chore: a commit origin never carried")
	return cdt859Git(t, r.root, "rev-parse", "HEAD")
}

// cdt906Watch is one release on origin/master over one journal, with the CI,
// plugin, and deploy legs on cdt861's seams and the git reads on the real
// repository.
type cdt906Watch struct {
	t      *testing.T
	repo   *cdt906Repo
	eng    *journal.Engine
	c      *Chief
	ci     *cdt861CI
	plugin *cdt861Plugin
	deploy *cdt861Deploy
	ctx    context.Context
}

func cdt906Release(t *testing.T, subject, version string) *cdt906Watch {
	t.Helper()
	w := &cdt906Watch{t: t, ctx: context.Background()}
	// The journal first, then the repository: the fixture moves the record root
	// to the clone, and the git reads follow it.
	w.eng = newEngine(t)
	w.repo = cdt906ReleaseRepo(t, subject, version)
	w.ci = &cdt861CI{runs: []CiRun{{
		DatabaseID: "5001", HeadSHA: w.repo.release, Status: "completed",
		Conclusion: "success", URL: cdt861RunURL,
	}}}
	w.plugin = &cdt861Plugin{installed: strings.TrimPrefix(cdt906Version, "v")}
	w.deploy = &cdt861Deploy{ver: DeployVersion{
		Commit: w.repo.release, PluginVersion: cdt906Version}}
	w.c = NewWithAdapter(w.eng, &hostadapter.Adapter{Agent: &fakeAgent{}},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}),
		WithCIWatch(w.ci), WithPluginUpdate(w.plugin), WithSelfDeploy(w.deploy))
	w.c.StartWait = 5 * time.Second
	return w
}

// AC1: a release pushed with default git config from a real clone is detected —
// the tag's own namespace, refs/tags/vX.Y.Z, peeled to the origin/master commit.
// The pre-fix lookup read refs/remotes/origin/tags/, which this push leaves
// empty, and reported no release.
func TestThePostReleaseWatchDetectsThePushedLocalTag(t *testing.T) {
	w := cdt906Release(t, cdt906Subject, cdt906Version)
	calls := cdt859RecordGit(w.c)

	rel, reason, ok := w.c.newestRelease(w.ctx)
	if !ok {
		t.Fatalf("the watch resolved no release: %q", reason)
	}
	if rel.Version != cdt906Version || rel.SHA != w.repo.release {
		t.Errorf("the release = %+v, want %s at %s", rel, cdt906Version, w.repo.release)
	}
	if len(rel.Tickets) != 1 || rel.Tickets[0] != "CDT-906" {
		t.Errorf("the release tickets = %v, want the ticket its subject names",
			rel.Tickets)
	}
	rep, err := w.c.ScanReleaseWatch(w.ctx)
	if err != nil {
		t.Fatalf("the post-release pass: %v", err)
	}
	if rep.RunID != cdt906Episode {
		t.Errorf("report = %+v, want the episode %s", rep, cdt906Episode)
	}
	if _, found := w.stepDetail(cdt906Episode, stepEpisode, "watching"); !found {
		t.Error("the pass opened no episode for the pushed release (AC1)")
	}

	joined := strings.Join(*calls, "\n")
	for _, banned := range []string{"ls-remote", "fetch", "pull", "push"} {
		if strings.Contains(joined, banned) {
			t.Errorf("the release read ran %q on the watch cadence:\n%s", banned, joined)
		}
	}
	for _, want := range []string{originMasterRefPath,
		releaseTagRefPrefix + cdt906Version} {
		if !strings.Contains(joined, want) {
			t.Errorf("no git call read %s:\n%s", want, joined)
		}
	}
}

// AC1/AC2: every arm that resolves no release reports its own reason, records
// it, and runs no leg.
func TestThePostReleaseWatchNamesWhyItFoundNoRelease(t *testing.T) {
	cases := []struct {
		name string
		// build moves the fixture after the release push.
		build   func(w *cdt906Watch)
		subject string
		version string
		want    string
	}{
		{
			name:    "no version-bearing commit on origin/master",
			subject: "fix: Chief reads its own release tag (CDT-906).",
			version: cdt906Version,
			want:    reasonNoVersionCommit,
		},
		{
			name:    "no refs/tags/vX.Y.Z stands",
			subject: cdt906Subject,
			version: "",
			want:    "no " + releaseTagRefPrefix + cdt906Version + " stands",
		},
		{
			name:    "the tag commit is not on origin/master",
			subject: cdt906Subject,
			version: cdt906Version,
			build: func(w *cdt906Watch) {
				// The tag stands on a commit origin/master never carried.
				ahead := w.repo.commitAhead(w.t, "ahead.md")
				w.repo.tagAtCommit(w.t, cdt906Version, ahead)
			},
			want: "is not the " + originMasterRefPath + " commit",
		},
		{
			name:    "the git read is unreadable",
			subject: cdt906Subject,
			version: cdt906Version,
			build: func(w *cdt906Watch) {
				dir := t.TempDir()
				w.c.mroot = func() (string, error) { return dir, nil }
			},
			want: "unreadable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := cdt906Release(t, tc.subject, tc.version)
			if tc.build != nil {
				tc.build(w)
			}
			rep, err := w.c.ScanReleaseWatch(w.ctx)
			if err != nil {
				t.Fatalf("the post-release pass: %v", err)
			}
			if rep.RunID != "" {
				t.Errorf("report = %+v, want no episode", rep)
			}
			if !strings.Contains(rep.Reason, tc.want) {
				t.Errorf("the pass reason = %q, want it to name %q (AC2)",
					rep.Reason, tc.want)
			}
			last := w.c.LastReleaseWatch()
			if last.Found || last.Version != "" || last.SHA != "" {
				t.Errorf("the recorded report = %+v, want no release found (AC2)", last)
			}
			if !strings.Contains(last.Reason, tc.want) {
				t.Errorf("the recorded reason = %q, want it to name %q (AC2)",
					last.Reason, tc.want)
			}
			if last.TS == "" {
				t.Error("the recorded report carries no pass timestamp (AC2)")
			}
			if n := countRows(t, w.eng, cdt906Episode, journal.KindRepair, ""); n != 0 {
				t.Errorf("episode rows = %d, want none: a pass with no release runs no leg",
					n)
			}
			if n := len(w.ci.rerunCalls()); n != 0 {
				t.Errorf("rerun calls = %d, want none", n)
			}
			if _, updates := w.plugin.calls(); updates != 0 {
				t.Errorf("plugin update calls = %d, want none", updates)
			}
			if n := w.deploy.spawnCalls(); n != 0 {
				t.Errorf("setup.sh spawns = %d, want none", n)
			}
		})
	}
}

// AC2: GET /v1/version serves the last pass's report — the honest no-pass
// reading, the found release, and a pass that returned an error. No pass is
// discarded unrecorded.
func TestTheVersionEndpointServesTheLastReleaseWatchPass(t *testing.T) {
	w := cdt906Release(t, cdt906Subject, cdt906Version)
	srv := httptest.NewServer(w.c.Handler())
	t.Cleanup(srv.Close)

	var doc struct {
		ReleaseWatch struct {
			Found   bool   `json:"found"`
			Version string `json:"version"`
			SHA     string `json:"sha"`
			Reason  string `json:"reason"`
			Error   string `json:"error"`
			TS      string `json:"ts"`
		} `json:"release_watch"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/version"), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.ReleaseWatch.Found || doc.ReleaseWatch.TS != "" ||
		!strings.Contains(doc.ReleaseWatch.Reason, "no pass") {
		t.Errorf("release_watch before any pass = %+v, want the honest no-pass reading "+
			"(AC2)", doc.ReleaseWatch)
	}

	if _, err := w.c.ScanReleaseWatch(w.ctx); err != nil {
		t.Fatalf("the post-release pass: %v", err)
	}
	if err := json.Unmarshal(get(t, srv, "/v1/version"), &doc); err != nil {
		t.Fatal(err)
	}
	if !doc.ReleaseWatch.Found || doc.ReleaseWatch.Version != cdt906Version ||
		doc.ReleaseWatch.SHA != w.repo.release || doc.ReleaseWatch.TS == "" {
		t.Errorf("release_watch after the pass = %+v, want the found release with its "+
			"stamp (AC2)", doc.ReleaseWatch)
	}

	// A pass that returns an error is recorded with it: the closed journal makes
	// the episode unjournalable, and the report carries the refusal.
	if err := w.eng.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.c.ScanReleaseWatch(w.ctx); err == nil {
		t.Fatal("the pass on a closed journal answered no error")
	}
	if err := json.Unmarshal(get(t, srv, "/v1/version"), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.ReleaseWatch.Error == "" {
		t.Errorf("release_watch after the failed pass = %+v, want the pass's error "+
			"recorded (AC2)", doc.ReleaseWatch)
	}
}

// stepDetail reads one episode step's detail out of the replayed journal.
func (w *cdt906Watch) stepDetail(runID, step, outcome string) (string, bool) {
	w.t.Helper()
	detail, found := "", false
	for _, s := range releaseStepsOf(cdt906State(w.t, w.eng, runID)) {
		if s.Step == step && (outcome == "" || s.Outcome == outcome) {
			detail, found = s.Detail, true
		}
	}
	return detail, found
}

// cdt906State replays one run and fails the test on a refusal.
func cdt906State(t *testing.T, eng *journal.Engine, runID string) *journal.State {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatalf("replay %s: %v", runID, err)
	}
	return st
}
