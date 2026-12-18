package chief

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// gitInMroot runs git in the test's $MROOT with the identity the test owns, and
// answers trimmed stdout. The agent suite's gitIn is the shape this mirrors
// (SPEC-044 ### CDT-812 AC1b's proofs).
func gitInMroot(t *testing.T, args ...string) string {
	t.Helper()
	base := []string{"-C", os.Getenv("DEVTEAM_MROOT"), "-c", "user.name=CDT-812",
		"-c", "user.email=cdt812@test.invalid", "-c", "commit.gpgsign=false"}
	out, err := exec.Command("git", append(base, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// masterRepoWithFolds makes the test's $MROOT a git repository whose master
// carries one commit per subject, newest last — the release-fold subjects the
// live master carries for shipped tickets.
func masterRepoWithFolds(t *testing.T, subjects ...string) {
	t.Helper()
	gitInMroot(t, "init", "-q", "-b", "master")
	for i, subject := range subjects {
		path := filepath.Join(os.Getenv("DEVTEAM_MROOT"), fmt.Sprintf("fold-%d", i))
		if err := os.WriteFile(path, []byte(subject+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitInMroot(t, "add", "--", path)
		gitInMroot(t, "commit", "-q", "-m", subject)
	}
}

// foldSubject is the master subject a shipped ticket's release fold writes.
func foldSubject(ticket string) string {
	return fmt.Sprintf("fix: v2.9.28 — Chief serves the shipped stop (%s). "+
		"The reading reads the ship card and the master fold.", ticket)
}

// shipCardLine is one ship-choice card of the ticket's ledger: the gate the
// card asked at, the verdict, and the writer's stamp — the keys the shipped
// reading takes (SPEC-044 ### CDT-812 AC3).
func shipCardLine(gate, decision string) string {
	return `{"ts":"2026-12-11T09:00:00Z","gate":"` + gate +
		`","decision":"` + decision + `"}` + "\n"
}

// plantShipCard writes one card into the ticket's own ledger under the test's
// $MROOT — the file skills/autopilot/append-card.sh owns (SPEC-033 M13).
func plantShipCard(t *testing.T, ticket, gate, decision string) {
	t.Helper()
	plantShipCards(t, ticket, shipCardLine(gate, decision))
}

// plantShipCards writes raw ledger lines into the ticket's own ledger.
func plantShipCards(t *testing.T, ticket string, lines ...string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "autopilot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ticket+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// AC3 (SPEC-044 ### CDT-812): the ship card is the ticket's ledger read for a
// ship verdict — ticket-scoped history, so no attempt boundary bounds it. Any
// ship-choice card with a ship verdict counts; a ledger that never carried one
// answers none.
func TestTheShipCardReadingIsTheTicketsLedger(t *testing.T) {
	cases := []struct {
		name  string
		cards []string
		want  bool
	}{
		{"the merge verdict", []string{shipCardLine("ship-choice", "merge")}, true},
		{"the proceed verdict", []string{shipCardLine("ship-choice", "proceed")}, true},
		{"a ship card under a later halt card", []string{
			shipCardLine("ship-choice", "merge"),
			`{"ts":"2026-12-11T10:00:00Z","gate":"bc7","decision":"halt"}` + "\n"}, true},
		{"an old stamp is still the ticket's history", []string{
			`{"ts":"2026-01-01T00:00:00Z","gate":"ship-choice","decision":"merge"}` + "\n"}, true},
		{"a halt card is no ship", []string{
			`{"ts":"2026-12-11T09:00:00Z","gate":"bc7","decision":"halt"}` + "\n"}, false},
		{"another gate's proceed card is no ship", []string{
			shipCardLine("plan-approve", "proceed")}, false},
		{"a ship gate with a non-ship verdict is no ship", []string{
			shipCardLine("ship-choice", "reroute-epic")}, false},
		{"no card at all", nil, false},
		{"an empty ledger", []string{"\n"}, false},
		{"a corrupt line is skipped, the ship stands", []string{
			`{"decision":"merge","gate":` + "\n",
			shipCardLine("ship-choice", "merge")}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
			if tc.cards != nil {
				plantShipCards(t, "CDT-815", tc.cards...)
			}
			if got := c.shipCardForTicket(context.Background(), "CDT-815", nil); got != tc.want {
				t.Errorf("shipCardForTicket = %v, want %v", got, tc.want)
			}
		})
	}
}

// AC3: the ship card is read from the ticket's ledger set — the nested child
// ledgers an epic walker writes beside it count, and a neighbouring ticket's
// ledger never does (the CDT-731 set). A ticket outside the safe shape reads
// nothing.
func TestTheShipCardReadingReadsTheLedgerSetAndGuardsTheTicket(t *testing.T) {
	t.Run("the child ledger's ship card is the ticket's", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		plantShipCards(t, "CDT-815-child", shipCardLine("ship-choice", "merge"))
		if !c.shipCardForTicket(context.Background(), "CDT-815", nil) {
			t.Error("the child ledger's ship card read as no ship, want the set read")
		}
	})
	t.Run("a neighbour's ledger is no ship", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		plantShipCards(t, "CDT-8155", shipCardLine("ship-choice", "merge"))
		if c.shipCardForTicket(context.Background(), "CDT-815", nil) {
			t.Error("CDT-8155's ship card answered CDT-815: the set widened past the prefix")
		}
	})
	t.Run("a ticket outside the safe shape reads no card", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		plantShipCards(t, "x", shipCardLine("ship-choice", "merge"))
		for _, bad := range []string{"", "../x", "CDT 815", "CDT-815/x", "."} {
			if c.shipCardForTicket(context.Background(), bad, nil) {
				t.Errorf("shipCardForTicket(%q) read a ship, want the ticket guard", bad)
			}
		}
	})
}

// AC3: the master reading is the ticket's release fold, matched on a word
// boundary and fail-closed.
func TestTheMasterCommitReadingIsWordBounded(t *testing.T) {
	cases := []struct {
		name     string
		ticket   string
		subjects []string
		want     bool
	}{
		{"the fold subject names the ticket", "CDT-815",
			[]string{foldSubject("CDT-811"), foldSubject("CDT-815")}, true},
		{"the bare id in parentheses", "CDT-815",
			[]string{"feat: v2.9.28 — The board serves the shipped stop (CDT-815)."}, true},
		{"a longer id is no match", "CDT-815",
			[]string{"feat: v2.9.28 — The board serves it (CDT-8151)."}, false},
		{"a glued id is no match", "CDT-815",
			[]string{"feat: v2.9.28 — Ship XCDT-815 today."}, false},
		{"a subject with no id", "CDT-815",
			[]string{"feat: v2.9.28 — The board serves the shipped stop."}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{},
				&fakeModels{}, &fakePhone{})
			masterRepoWithFolds(t, tc.subjects...)
			if got := c.masterCommitForTicket(tc.ticket); got != tc.want {
				t.Errorf("masterCommitForTicket(%q) = %v, want %v", tc.ticket, got, tc.want)
			}
		})
	}
	t.Run("no repository fails closed", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		if c.masterCommitForTicket("CDT-815") {
			t.Error("masterCommitForTicket read a commit with no repository")
		}
	})
	t.Run("an empty master fails closed", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		gitInMroot(t, "init", "-q", "-b", "master")
		if c.masterCommitForTicket("CDT-815") {
			t.Error("masterCommitForTicket read a commit on an empty master")
		}
	})
	t.Run("a ticket outside the safe shape reads no commit", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		masterRepoWithFolds(t, foldSubject("CDT-815"))
		for _, bad := range []string{"", "CDT-815 --output", "../x"} {
			if c.masterCommitForTicket(bad) {
				t.Errorf("masterCommitForTicket(%q) read a commit, want the ticket guard", bad)
			}
		}
	})
}

// countGitSeam is the master-log subprocess seam of the cost proofs: it counts
// the git processes the reading starts and answers the real read (SPEC-044
// ### CDT-822 AC4).
type countGitSeam struct {
	calls atomic.Int32
}

func (g *countGitSeam) run(ctx context.Context, root string, args ...string) (string, error) {
	g.calls.Add(1)
	return gitOutput(ctx, root, args...)
}

// AC4 (SPEC-044 ### CDT-822): a board of N runs starts no more than one git
// process per change of the master ref, and none between two changes, however
// large N is. AC2's poll rule rides the same proof: the run of a ticket the
// master does not name yet reads unshipped, and reads shipped on the poll after
// the release fold lands.
func TestTheBoardReadsTheMasterLogOncePerMasterChange(t *testing.T) {
	const runs = 40
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seam := &countGitSeam{}
	c.gitRun = seam.run

	masterRepoWithFolds(t, foldSubject("CDT-815"))
	plantShipCard(t, "CDT-815", "ship-choice", "merge")
	plantShipCard(t, "CDT-900", "ship-choice", "merge")
	for i := 0; i < runs; i++ {
		seedLiveWorkRun(t, eng, fmt.Sprintf("ship-run-%02d", i), "CDT-815",
			"halted", run.ReasonOperatorHalt, nil)
	}
	// The ticket whose release fold has not landed yet.
	seedLiveWorkRun(t, eng, "next-run", "CDT-900", "halted", run.ReasonOperatorHalt, nil)

	// Three serves: 3*(N+1) per-ticket reads, one git process.
	for serve := 1; serve <= 3; serve++ {
		byID := servedRuns(t, c)
		if got := seam.calls.Load(); got != 1 {
			t.Errorf("serve %d: the board started %d git processes, want 1 — the cache "+
				"is keyed on the master ref, not on the row", serve, got)
		}
		if !byID["ship-run-00"].Shipped {
			t.Errorf("serve %d: the shipped halt reads unshipped — the cache moved an answer", serve)
		}
		if byID["next-run"].Shipped {
			t.Errorf("serve %d: a ticket the master names nothing for reads shipped", serve)
		}
	}

	// The release fold for CDT-900 lands: the next serve refreshes exactly once
	// and that run reads shipped.
	gitInMroot(t, "commit", "-q", "--allow-empty", "-m", foldSubject("CDT-900"))
	byID := servedRuns(t, c)
	if got := seam.calls.Load(); got != 2 {
		t.Errorf("after the master moved the board started %d git processes, want 2 (one refresh)", got)
	}
	if !byID["next-run"].Shipped {
		t.Error("the ticket the new fold names reads unshipped — the cache never saw the ref move")
	}
	// No further change: the polls after it start nothing at all.
	for i := 0; i < 3; i++ {
		servedRuns(t, c)
	}
	if got := seam.calls.Load(); got != 2 {
		t.Errorf("between two master changes the board started %d git processes, want 2 — "+
			"an unchanged ref must read no log", got)
	}
}

// AC4: concurrent board reads of one ref state start one git process between
// them, which is the mutex over the refresh (SPEC-044 ### CDT-822 AC2).
func TestConcurrentMasterReadsShareOneLog(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seam := &countGitSeam{}
	c.gitRun = seam.run
	masterRepoWithFolds(t, foldSubject("CDT-815"), foldSubject("CDT-811"))

	const readers = 8
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !c.masterCommitForTicket("CDT-811") {
				t.Error("a concurrent read answered no commit")
			}
			if c.masterCommitForTicket("CDT-900") {
				t.Error("a concurrent read answered a commit the master does not name")
			}
		}()
	}
	wg.Wait()
	if got := seam.calls.Load(); got != 1 {
		t.Errorf("%d concurrent reads started %d git processes, want 1", readers, got)
	}
}

// AC2: a ref state that cannot be read takes the shipped fail-closed read — one
// read per call, no cache, and a git refusal is still no commit.
func TestAnUnreadableRefStateReadsWithoutTheCache(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seam := &countGitSeam{}
	c.gitRun = seam.run
	// No repository at all: no ref file, no packed-refs, so no state to key on.
	for i := 0; i < 3; i++ {
		if c.masterCommitForTicket("CDT-815") {
			t.Fatal("the uncached path read a commit with no repository")
		}
	}
	if got := seam.calls.Load(); got != 3 {
		t.Errorf("the uncached path started %d git processes, want 3 (one read per call)", got)
	}
	if state, ok := masterRefStateOf(os.Getenv("DEVTEAM_MROOT")); ok {
		t.Fatalf("masterRefStateOf found state %+v with no repository", state)
	}
}

// AC2: the production ref shape — master packed into packed-refs, the state the
// record root this service runs on carries — refreshes on the release fold. The
// fold writes a loose ref, which moves the key, so the ticket reads Shipped on
// the next read.
func TestThePackedMasterRefMovesTheCacheKey(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seam := &countGitSeam{}
	c.gitRun = seam.run
	masterRepoWithFolds(t, foldSubject("CDT-815"))
	gitInMroot(t, "pack-refs", "--all")
	if _, err := os.Stat(filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".git",
		"refs", "heads", "master")); !os.IsNotExist(err) {
		t.Fatal("pack-refs left a loose master ref — the proof needs the packed shape")
	}
	if c.masterCommitForTicket("CDT-900") {
		t.Fatal("the packed master named a ticket it does not carry")
	}
	gitInMroot(t, "commit", "-q", "--allow-empty", "-m", foldSubject("CDT-900"))
	if !c.masterCommitForTicket("CDT-900") {
		t.Error("the release fold on a packed master left the ticket unshipped")
	}
	if got := seam.calls.Load(); got != 2 {
		t.Errorf("the packed-ref reading started %d git processes, want 2 (one per ref state)", got)
	}
}
