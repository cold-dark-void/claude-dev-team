package chief

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
			if got := c.shipCardForTicket("CDT-815"); got != tc.want {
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
		if !c.shipCardForTicket("CDT-815") {
			t.Error("the child ledger's ship card read as no ship, want the set read")
		}
	})
	t.Run("a neighbour's ledger is no ship", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		plantShipCards(t, "CDT-8155", shipCardLine("ship-choice", "merge"))
		if c.shipCardForTicket("CDT-815") {
			t.Error("CDT-8155's ship card answered CDT-815: the set widened past the prefix")
		}
	})
	t.Run("a ticket outside the safe shape reads no card", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		plantShipCards(t, "x", shipCardLine("ship-choice", "merge"))
		for _, bad := range []string{"", "../x", "CDT 815", "CDT-815/x", "."} {
			if c.shipCardForTicket(bad) {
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
