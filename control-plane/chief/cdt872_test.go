package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// CDT-872 AC2 (SPEC-056 § "### CDT-872"): Today is a digest of served rows.
// The lane paints it; these pins prove the readings it paints exist and answer
// from the record — the version token the release commit subject names, the
// lifecycle rows the day counts fold from, and the day's decision cards.

// releaseSubject is the master subject of a release fold that names the ticket
// and the version it shipped — the shape the live master carries
// ("feat: v2.10.9 — … (CDT-883)").
func releaseSubject(version, ticket string) string {
	return fmt.Sprintf("feat: %s — The board serves the shipped stop (%s).", version, ticket)
}

// AC2: the master-log reader returns the version token of the release commit
// that names the ticket. A subject that names no version is a release with no
// version, and a master that names no such commit is no release at all.
func TestTheMasterReleaseReadingReturnsTheVersionToken(t *testing.T) {
	cases := []struct {
		name        string
		ticket      string
		subjects    []string
		wantVersion string
		wantNamed   bool
	}{
		{"the fold subject names the ticket and its version", "CDT-815",
			[]string{releaseSubject("v2.9.54", "CDT-811"), releaseSubject("v2.9.55", "CDT-815")},
			"v2.9.55", true},
		{"the newest fold wins", "CDT-815",
			[]string{releaseSubject("v2.9.55", "CDT-815"), releaseSubject("v2.9.60", "CDT-815")},
			"v2.9.60", true},
		{"the version rides the subject without a v", "CDT-815",
			[]string{"feat: 2.10.1 — The board serves it (CDT-815)."}, "2.10.1", true},
		{"a pre-release version is the version", "CDT-815",
			[]string{"feat: v2.0.0-pre.12 — The arc lands (CDT-815)."}, "v2.0.0-pre.12", true},
		{"a subject with no version names no version", "CDT-815",
			[]string{"feat: The board serves it (CDT-815)."}, "", true},
		{"a longer id is no release", "CDT-815",
			[]string{releaseSubject("v2.9.55", "CDT-8151")}, "", false},
		{"a subject with no id is no release", "CDT-815",
			[]string{"feat: v2.9.55 — The board serves it."}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{},
				&fakeModels{}, &fakePhone{})
			masterRepoWithFolds(t, tc.subjects...)
			got := c.masterReleaseForTicket(tc.ticket)
			if got.Named != tc.wantNamed || got.Version != tc.wantVersion {
				t.Errorf("masterReleaseForTicket(%q) = %+v, want {%q %v}",
					tc.ticket, got, tc.wantVersion, tc.wantNamed)
			}
		})
	}
	t.Run("no repository names no release", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		if got := c.masterReleaseForTicket("CDT-815"); got.Named || got.Version != "" {
			t.Errorf("masterReleaseForTicket with no repository = %+v, want the empty release", got)
		}
	})
	t.Run("a ticket outside the safe shape names no release", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		masterRepoWithFolds(t, releaseSubject("v2.9.55", "CDT-815"))
		for _, bad := range []string{"", "CDT-815 --output", "../x"} {
			if got := c.masterReleaseForTicket(bad); got.Named || got.Version != "" {
				t.Errorf("masterReleaseForTicket(%q) = %+v, want the ticket guard", bad, got)
			}
		}
	})
	t.Run("the verdict cache answers the version beside the verdict", func(t *testing.T) {
		eng := newEngine(t)
		c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
		seam := &countGitSeam{}
		c.gitRun = seam.run
		masterRepoWithFolds(t, releaseSubject("v2.9.55", "CDT-815"))
		for i := 0; i < 4; i++ {
			if got := c.masterReleaseForTicket("CDT-815"); got.Version != "v2.9.55" {
				t.Fatalf("read %d = %+v, want v2.9.55", i, got)
			}
		}
		if n := seam.calls.Load(); n != 1 {
			t.Errorf("four version reads started %d git processes, want 1", n)
		}
	})
}

// seedShipRelease leaves the ticket's two ship signals standing: the ship-choice
// card in its ledger and the release commit on master that names it and the
// version it shipped (SPEC-044 ### CDT-812 AC1's pair).
func seedShipRelease(t *testing.T, ticket, version string) {
	t.Helper()
	plantShipCard(t, ticket, "ship-choice", "merge")
	masterRepoWithFolds(t, releaseSubject(version, ticket))
}

// claimTicket claims a run whose ticket field is the one the test names —
// takeoverTicket's claim is the takeover fixture's, and these readings read the
// ticket the row carries.
func claimTicket(t *testing.T, eng *journal.Engine, runID, ticket string) (*run.Machine, int64) {
	t.Helper()
	m := run.New(eng, runID)
	token, err := m.Claim(context.Background(), takeoverOwner, ticket,
		takeoverWorkflow, takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	return m, token
}

// seedHaltedShippedRun leaves one halted run whose ticket carries the ship pair
// — the row the served shipped reading marks Shipped.
func seedHaltedShippedRun(t *testing.T, eng *journal.Engine, runID, ticket, version string) {
	t.Helper()
	m, token := claimTicket(t, eng, runID, ticket)
	if err := m.Start(context.Background(), takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	if err := m.Halt(context.Background(), takeoverOwner, token, "operator_halt", "the operator stopped it"); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}
	seedShipRelease(t, ticket, version)
}

// AC2: the row of a shipped ticket serves the version its release commit
// names, beside the served shipped reading, and the commit's own stamp — the
// day the ship landed, which the Today digest buckets by. A release commit
// whose subject names no version is a ship with no version: the row keeps its
// ship and its day and serves no version (the honest absence AC2 names).
func TestTheServedRowCarriesTheShippedVersion(t *testing.T) {
	cases := []struct {
		name        string
		subject     string
		wantVersion string
	}{
		{"the subject names the version",
			releaseSubject("v2.9.54", "CDT-815"), "v2.9.54"},
		{"the subject names no version",
			"fix: Chief serves the shipped stop (CDT-815).", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
			m, token := claimTicket(t, eng, "CDT-815", "CDT-815")
			if err := m.Start(context.Background(), takeoverOwner, token, takeoverModel); err != nil {
				t.Fatalf("start: %v", err)
			}
			if err := m.Halt(context.Background(), takeoverOwner, token,
				"operator_halt", "the operator stopped it"); err != nil {
				t.Fatalf("halt: %v", err)
			}
			plantShipCard(t, "CDT-815", "ship-choice", "merge")
			masterRepoWithFolds(t, tc.subject)
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)
			body := string(get(t, srv, "/v1/runs"))
			var doc struct {
				Runs []struct {
					RunID          string `json:"run_id"`
					Shipped        bool   `json:"shipped"`
					ShippedVersion string `json:"shipped_version"`
					ShippedTS      string `json:"shipped_ts"`
				} `json:"runs"`
			}
			if err := json.Unmarshal([]byte(body), &doc); err != nil {
				t.Fatalf("runs payload: %v\n%s", err, body)
			}
			if len(doc.Runs) != 1 {
				t.Fatalf("runs = %s, want one row", body)
			}
			row := doc.Runs[0]
			if !row.Shipped {
				t.Fatalf("row = %+v, want the shipped reading", row)
			}
			if row.ShippedVersion != tc.wantVersion {
				t.Errorf("shipped_version = %q, want %q", row.ShippedVersion, tc.wantVersion)
			}
			// The ship day is the release commit's own stamp in the record's UTC
			// form, and the commit the test writes is today's — the day the
			// digest reads.
			if _, err := time.Parse("2006-01-02T15:04:05Z", row.ShippedTS); err != nil {
				t.Fatalf("shipped_ts = %q, want the record's UTC form: %v", row.ShippedTS, err)
			}
			if day := row.ShippedTS[:10]; day != digestDay(time.Now()) {
				t.Errorf("shipped_ts day = %s, want the digest's day %s",
					day, digestDay(time.Now()))
			}
		})
	}
}

// AC2: a row whose ticket is not a shipped one carries no version — the
// reading never borrows a version from a neighbouring subject.
func TestTheServedRowCarriesNoVersionForAnUnshippedTicket(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedRunning(t, eng, "CDT-816")
	masterRepoWithFolds(t, releaseSubject("v2.9.54", "CDT-815"))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/runs"))
	if strings.Contains(body, "shipped_version") {
		t.Errorf("runs = %s, want no shipped_version on an unshipped row", body)
	}
}

// AC2: the day counts fold from the run's own lifecycle rows, so the digest
// names the rows the journal carries and nothing else.
func TestTheServedRowCarriesTheLifecycleRows(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	m, token := claim(t, eng, "CDT-817")
	if err := m.Start(context.Background(), takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := m.Halt(context.Background(), takeoverOwner, token, "workflow_halt", "the gate has no consensus"); err != nil {
		t.Fatalf("halt: %v", err)
	}
	if err := m.Resume(context.Background(), takeoverOwner, token); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if err := m.Complete(context.Background(), takeoverOwner, token, map[string]any{"done": true}, nil); err != nil {
		t.Fatalf("complete: %v", err)
	}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/runs"))
	var doc struct {
		Runs []struct {
			RunID     string `json:"run_id"`
			Lifecycle []struct {
				Kind string `json:"kind"`
				TS   string `json:"ts"`
			} `json:"lifecycle"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("runs payload: %v\n%s", err, body)
	}
	if len(doc.Runs) != 1 {
		t.Fatalf("runs = %s, want one row", body)
	}
	var kinds []string
	for _, r := range doc.Runs[0].Lifecycle {
		kinds = append(kinds, r.Kind)
		if r.TS == "" {
			t.Errorf("lifecycle row %+v carries no timestamp", r)
		}
	}
	want := strings.Join([]string{
		string(journal.KindRunClaimed), string(journal.KindRunStarted),
		string(journal.KindRunHalted), string(journal.KindRunResumed),
		string(journal.KindRunCompleted)}, " ")
	if got := strings.Join(kinds, " "); got != want {
		t.Errorf("lifecycle = %s, want %s", got, want)
	}
}

// cardLineAt is one ledger line with a stamp the digest reads.
func cardLineAt(ts, gate, decision string) string {
	return `{"ts":"` + ts + `","gate":"` + gate + `","decision":"` + decision +
		`","decided_by":"operator","actor":"claude-opus-driver","run_id":"CDT-818"}` + "\n"
}

// digestClock is the digest fixture's clock: 12:00Z on the UTC day the Chief's
// clock reads. The day the digest serves is a clock reading, so the fixture's
// clock and its card stamps are the one pinned instant — a card stamped "two
// hours ago" off the wall clock lands on the day before when the suite runs in
// a UTC day's first two hours, and the digest serves no card.
func digestClock() time.Time {
	return time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour)
}

// dayStamp is a ledger stamp at an offset from the clock the Chief reads.
func dayStamp(now time.Time, offset time.Duration) string {
	return now.Add(offset).Format("2006-01-02T15:04:05Z")
}

// seedRunningAt leaves one running run on the ticket the test names.
func seedRunningAt(t *testing.T, eng *journal.Engine, runID, ticket string) {
	t.Helper()
	m, token := claimTicket(t, eng, runID, ticket)
	if err := m.Start(context.Background(), takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
}

// AC2: the day's decision cards ride the runs read only when the read asks for
// the digest, and they carry the gate, the verb, the stamp, and the decider the
// digest row prints.
func TestTheDigestReadServesTheDaysDecisionCards(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "CDT-818"},
		&fakeModels{}, &fakePhone{})
	noon := digestClock()
	c.Now = func() time.Time { return noon }
	seedRunningAt(t, eng, "CDT-818", "CDT-818")
	plantShipCards(t, "CDT-818",
		cardLineAt(dayStamp(noon, -2*time.Hour), "plan-approve", "approve"),
		cardLineAt(dayStamp(noon, -48*time.Hour), "ship-choice", "merge"))
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	var doc struct {
		Runs []struct {
			RunID      string         `json:"run_id"`
			TodayCards []DecisionCard `json:"today_cards"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Runs) != 1 || len(doc.Runs[0].TodayCards) != 0 {
		t.Fatalf("the plain runs read carries the day's cards: %s", string(get(t, srv, "/v1/runs")))
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs?digest=today"), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Runs) != 1 || len(doc.Runs[0].TodayCards) != 1 {
		t.Fatalf("digest read = %s, want the day's one card", string(get(t, srv, "/v1/runs?digest=today")))
	}
	card := doc.Runs[0].TodayCards[0]
	if card.Gate != "plan-approve" || card.Decision != "approve" ||
		card.DecidedBy != "operator" {
		t.Errorf("today card = %+v, want the plan-approve approve card the operator wrote", card)
	}
}

// AC2: the digest read is the same board read — a run the journal carries no
// ledger for answers no cards, and the read writes nothing.
func TestTheDigestReadAnswersEmptyLedgersWithNoCards(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedRunning(t, eng, "CDT-819")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/runs?digest=today"))
	if strings.Contains(body, "today_cards\":[") {
		t.Errorf("digest read = %s, want no cards for a ticket with no ledger", body)
	}
	rows, err := eng.Events(context.Background(), "CDT-819")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("the digest read left the run with no journal rows")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "autopilot")); err == nil {
		t.Error("the digest read wrote a ledger directory")
	}
}
