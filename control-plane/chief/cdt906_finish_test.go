package chief

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-063 ### CDT-906 AC3 (and SPEC-044 ### CDT-859 AC3): the shipped close
// reads the same local tag the post-release watch reads — refs/tags/vX.Y.Z peeled
// to a commit that equals the origin/master commit naming the ticket. A missing
// tag, and a tag that stands on another commit, complete nothing.
//
// The fixtures are the release push's real shape (cdt906_releasewatch_test.go):
// a bare origin and a default-config clone of it, so the remote-tracking tag
// namespace these reads no longer use stays empty.

const cdt906CloseSubject = "feat: v2.10.11 — idle turn finding (CDT-859)"

// cdt906CloseRepo makes the record root a clone whose origin/master carries the
// release commit, and stands the local tag at the commit the caller names —
// the release commit, a commit origin never carried, or no tag at all.
func cdt906CloseRepo(t *testing.T, version, tagAt string) string {
	t.Helper()
	repo := cdt906ReleaseRepo(t, cdt906CloseSubject, "")
	switch tagAt {
	case "":
	case "release":
		repo.tagAtCommit(t, version, repo.release)
	default:
		repo.tagAtCommit(t, version, tagAt)
	}
	return repo.release
}

// AC3: the tag commit equal to the origin/master commit ships the run, and the
// evidence names the local tag ref.
func TestTheShippedCloseReadsTheLocalTagCommit(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	// The repository first: it moves the record root, and the ship card the
	// close reads lives under that root.
	sha := cdt906CloseRepo(t, "v2.10.11", "release")
	cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionMerge, "auto",
		journal.FormatTS(turnEnd.Add(-time.Minute)))

	closer := &cdt859Closer{}
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	calls := cdt859RecordGit(c)
	c.FinishRun = closer.CompleteFinished

	found, err := c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Finished != agent.SignalShipped {
		t.Fatalf("findings = %+v, want the shipped close", found)
	}
	callsOf := closer.recorded()
	if len(callsOf) != 1 {
		t.Fatalf("close calls = %d, want one", len(callsOf))
	}
	res := callsOf[0].res
	if res.Commit != sha {
		t.Errorf("commit = %q, want the origin/master release commit %s", res.Commit, sha)
	}
	for _, want := range []string{"ship-choice decision=merge", "v2.10.11",
		"refs/tags/v2.10.11", "CDT-859"} {
		if !strings.Contains(res.Matched, want) {
			t.Errorf("evidence %q names no %s (AC3)", res.Matched, want)
		}
	}
	joined := strings.Join(*calls, "\n")
	for _, banned := range []string{"ls-remote", "fetch", "pull", "push"} {
		if strings.Contains(joined, banned) {
			t.Errorf("the release read ran %q:\n%s", banned, joined)
		}
	}
	if strings.Contains(joined, "refs/remotes/origin/tags") {
		t.Errorf("the close read the remote-tracking tag namespace:\n%s", joined)
	}
}

// AC3: a tag that stands on a commit other than the origin/master commit naming
// the ticket completes nothing, and a missing tag completes nothing.
func TestTheShippedCloseRefusesATagOffTheReleaseCommit(t *testing.T) {
	turnEnd := cdt859Stamp(0)
	late := turnEnd.Add(DefaultIdleTurnBound + time.Minute)

	t.Run("the tag stands on another commit", func(t *testing.T) {
		eng := newEngine(t)
		seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		repo := cdt906ReleaseRepo(t, cdt906CloseSubject, "")
		ahead := repo.commitAhead(t, "ahead.md")
		repo.tagAtCommit(t, "v2.10.11", ahead)
		cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionMerge, "auto",
			journal.FormatTS(turnEnd.Add(-time.Minute)))
		assertNoClose(t, eng, turnEnd, late)
	})

	t.Run("no tag stands", func(t *testing.T) {
		eng := newEngine(t)
		seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		cdt906CloseRepo(t, "v2.10.11", "")
		cdt859ShipCard(t, "CDT-859", "CDT-859", cardDecisionMerge, "auto",
			journal.FormatTS(turnEnd.Add(-time.Minute)))
		assertNoClose(t, eng, turnEnd, late)
	})
}

// The path the fixture writes is the clone's own tree, never the record root the
// test's temp dir holds: the pin keeps that true, so the close reads a real
// repository.
func TestTheShippedCloseRepoIsTheRecordRoot(t *testing.T) {
	repo := cdt906ReleaseRepo(t, cdt906CloseSubject, "v2.10.11")
	if got := filepath.Base(repo.root); got != "clone" {
		t.Fatalf("the record root = %q, want the fixture clone", got)
	}
	if out := cdt859Git(t, repo.root, "for-each-ref", "refs/remotes/origin/tags"); strings.TrimSpace(out) != "" {
		t.Fatalf("the clone carries remote-tracking tags:\n%s", out)
	}
	if out := cdt859Git(t, repo.root, "for-each-ref", "refs/tags"); !strings.Contains(out, "refs/tags/v2.10.11") {
		t.Fatalf("the clone carries no local release tag:\n%s", out)
	}
}
