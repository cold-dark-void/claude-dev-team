package chief

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// cdt914Seed writes the same repair rows a restarted watch would fold.
func cdt914Seed(t *testing.T, f *cdt861Fix, rel releaseRef, rows ...cdt861Row) {
	t.Helper()
	for _, row := range rows {
		if _, _, err := f.c.journalReleaseStep(f.ctx, ReleaseStepRequest{
			Episode: rel, Step: row.step, Outcome: row.outcome,
			KeyDetail: row.key, Detail: "seeded " + row.step + "/" + row.outcome,
		}); err != nil {
			t.Fatalf("seed %s/%s on %s: %v", row.step, row.outcome, rel.Version, err)
		}
	}
}

func cdt914CompletedOutcome(t *testing.T, f *cdt861Fix, runID, want string) {
	t.Helper()
	st := f.episodeState(runID)
	if !st.Terminal || st.Name() != "completed" {
		t.Fatalf("%s state = %s, want completed (terminal=%v)", runID, st.Name(), st.Terminal)
	}
	var result struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal(st.Result, &result); err != nil {
		t.Fatalf("%s completion result is unreadable: %v", runID, err)
	}
	if result.Outcome != want {
		t.Errorf("%s outcome = %q, want %q", runID, result.Outcome, want)
	}
	rs, ok := f.runRow(runID)
	if !ok || rs.State != "completed" {
		t.Errorf("%s served row = %+v, want state completed", runID, rs)
	}
}

// AC1: the supersede row closes its episode once, and a later release writes
// neither another supersede row nor any other row to the terminal run.
func TestCDT914SupersedeClosesEpisodeOnce(t *testing.T) {
	f := cdt861Release(t)
	old := releaseRef{Version: cdt861PrevVersion, SHA: cdt861PrevSHA}
	oldID := releaseEpisodeRunID(old.Version)
	cdt914Seed(t, f, old, cdt861Row{step: stepEpisode, outcome: "watching"})

	newer := releaseRef{Version: cdt861Version, SHA: cdt861SHA}
	if err := f.c.supersedeOlderEpisodes(f.ctx, newer); err != nil {
		t.Fatalf("supersede older episodes: %v", err)
	}
	cdt914CompletedOutcome(t, f, oldID, "superseded")
	if n := f.stepCount(oldID, stepSupersede, "superseded"); n != 1 {
		t.Errorf("supersede rows = %d, want one", n)
	}

	before := len(eventsOf(t, f.eng, oldID))
	later := releaseRef{Version: "v2.10.20", SHA: strings.Repeat("c", 40)}
	if err := f.c.supersedeOlderEpisodes(f.ctx, later); err != nil {
		t.Fatalf("later supersede pass: %v", err)
	}
	if got := len(eventsOf(t, f.eng, oldID)); got != before {
		t.Errorf("terminal episode rows grew from %d to %d", before, got)
	}
	if n := f.stepCount(oldID, stepSupersede, "superseded"); n != 1 {
		t.Errorf("supersede rows after a later release = %d, want one", n)
	}
}

// AC1: a clear record that has not closed yet still takes the newer release's
// supersede row, so the terminal outcome is superseded rather than complete.
func TestCDT914SupersedeClosesClearEpisode(t *testing.T) {
	f := cdt861Release(t)
	old := releaseRef{Version: cdt861PrevVersion, SHA: cdt861PrevSHA}
	oldID := releaseEpisodeRunID(old.Version)
	cdt914Seed(t, f, old,
		cdt861Row{step: stepEpisode, outcome: "watching"},
		cdt861Row{step: stepClear, outcome: "complete", key: "complete"})

	newer := releaseRef{Version: cdt861Version, SHA: cdt861SHA}
	if err := f.c.supersedeOlderEpisodes(f.ctx, newer); err != nil {
		t.Fatalf("supersede clear episode: %v", err)
	}
	if n := f.stepCount(oldID, stepSupersede, "superseded"); n != 1 {
		t.Errorf("supersede rows = %d, want one", n)
	}
	cdt914CompletedOutcome(t, f, oldID, "superseded")
}

// AC1/AC2: a newer release still supersedes a clear record whose question is
// open; the supersede outcome clears that question and closes the episode.
func TestCDT914SupersedeOverridesClearQuestion(t *testing.T) {
	f := cdt861Release(t)
	old := releaseRef{Version: cdt861PrevVersion, SHA: cdt861PrevSHA}
	oldID := releaseEpisodeRunID(old.Version)
	cdt914Seed(t, f, old,
		cdt861Row{step: stepEpisode, outcome: "watching"},
		cdt861Row{step: stepClear, outcome: "complete", key: "complete"},
		cdt861Row{step: stepQuestion, outcome: stepHygiene, key: "question#1"})

	newer := releaseRef{Version: cdt861Version, SHA: cdt861SHA}
	if err := f.c.supersedeOlderEpisodes(f.ctx, newer); err != nil {
		t.Fatalf("supersede questioned clear episode: %v", err)
	}
	if n := f.stepCount(oldID, stepSupersede, "superseded"); n != 1 {
		t.Errorf("supersede rows = %d, want one", n)
	}
	cdt914CompletedOutcome(t, f, oldID, "superseded")
}

// AC2: clear/complete closes through one committed lifecycle batch. The clear
// repair row is separate; no claimed or running state is committed on its own.
func TestCDT914ClearClosesInOneLifecycleTransaction(t *testing.T) {
	f := cdt861Release(t)
	rel := releaseRef{Version: cdt861Version, SHA: cdt861SHA}
	rows := append(cdt861PreSpawnRows(), cdt861Row{step: stepVersionCheck, outcome: "ok", key: "ok"})
	cdt914Seed(t, f, rel, rows...)

	var batches [][]journal.Event
	f.eng.SetCommitHook(func(events []journal.Event) {
		batches = append(batches, append([]journal.Event(nil), events...))
		f.c.observeCommit(events)
	})
	t.Cleanup(func() { f.eng.SetCommitHook(f.c.observeCommit) })
	var out []ReleaseStep
	if err := f.c.clearReleaseEpisode(f.ctx, rel, f.stepsOf(cdt861Episode), &out); err != nil {
		t.Fatalf("clear finished episode: %v", err)
	}
	cdt914CompletedOutcome(t, f, cdt861Episode, "complete")

	var terminalBatch []journal.Event
	for _, batch := range batches {
		lifecycle := 0
		for _, event := range batch {
			switch event.Kind {
			case journal.KindRunClaimed, journal.KindRunStarted, journal.KindRunCompleted:
				lifecycle++
			}
		}
		if lifecycle != 0 && lifecycle != 3 {
			t.Errorf("committed lifecycle batch has %d rows, want zero or three", lifecycle)
		}
		if len(batch) == 3 && batch[0].Kind == journal.KindRunClaimed &&
			batch[1].Kind == journal.KindRunStarted && batch[2].Kind == journal.KindRunCompleted {
			terminalBatch = batch
		}
	}
	if terminalBatch == nil {
		t.Fatal("no single transaction committed claim, start, and completion")
	}
	for _, event := range terminalBatch {
		if event.RunID != cdt861Episode {
			t.Errorf("lifecycle event run id = %q, want %q", event.RunID, cdt861Episode)
		}
	}
}

// AC3: startup repair closes both finished shapes, skips an active episode and
// a clear record with a standing question, and writes nothing on a second boot.
func TestCDT914StartupRepairIsIdempotentAndSkipsActive(t *testing.T) {
	f := cdt861Release(t)
	superseded := releaseRef{Version: "v2.10.16", SHA: strings.Repeat("a", 40)}
	cleared := releaseRef{Version: "v2.10.17", SHA: strings.Repeat("b", 40)}
	questioned := releaseRef{Version: cdt861PrevVersion, SHA: cdt861PrevSHA}
	active := releaseRef{Version: cdt861Version, SHA: cdt861SHA}
	cdt914Seed(t, f, superseded,
		cdt861Row{step: stepEpisode, outcome: "watching"},
		cdt861Row{step: stepSupersede, outcome: "superseded", key: "v2.10.18"})
	cdt914Seed(t, f, cleared,
		cdt861Row{step: stepEpisode, outcome: "watching"},
		cdt861Row{step: stepClear, outcome: "complete", key: "complete"})
	cdt914Seed(t, f, questioned,
		cdt861Row{step: stepEpisode, outcome: "watching"},
		cdt861Row{step: stepClear, outcome: "complete", key: "complete"},
		cdt861Row{step: stepQuestion, outcome: stepHygiene, key: "question#1"})
	cdt914Seed(t, f, active, cdt861Row{step: stepEpisode, outcome: "watching"})

	if err := f.c.RepairReleaseEpisodes(f.ctx); err != nil {
		t.Fatalf("startup repair: %v", err)
	}
	cdt914CompletedOutcome(t, f, releaseEpisodeRunID(superseded.Version), "superseded")
	cdt914CompletedOutcome(t, f, releaseEpisodeRunID(cleared.Version), "complete")
	for _, rel := range []releaseRef{questioned, active} {
		if got := f.stateOf(releaseEpisodeRunID(rel.Version)); got != "new" {
			t.Errorf("%s state = %s, want new", rel.Version, got)
		}
	}

	ids := []string{
		releaseEpisodeRunID(superseded.Version), releaseEpisodeRunID(cleared.Version),
		releaseEpisodeRunID(questioned.Version), releaseEpisodeRunID(active.Version),
	}
	before := make(map[string]int, len(ids))
	for _, id := range ids {
		before[id] = len(eventsOf(t, f.eng, id))
	}
	if err := f.c.RepairReleaseEpisodes(f.ctx); err != nil {
		t.Fatalf("second startup repair: %v", err)
	}
	for _, id := range ids {
		if got := len(eventsOf(t, f.eng, id)); got != before[id] {
			t.Errorf("second repair added rows to %s: %d -> %d", id, before[id], got)
		}
	}
}

// AC4: a terminal current episode is a no-op pass, including the deploy wait
// that a non-terminal episode would journal while another run is pushing.
func TestCDT914TerminalPassWritesNoLaterRow(t *testing.T) {
	f := cdt861Release(t)
	rel := releaseRef{Version: cdt861Version, SHA: cdt861SHA}
	cdt914Seed(t, f, rel,
		cdt861Row{step: stepEpisode, outcome: "watching"},
		cdt861Row{step: stepClear, outcome: "complete", key: "complete"})
	if err := f.c.RepairReleaseEpisodes(f.ctx); err != nil {
		t.Fatalf("repair terminal fixture: %v", err)
	}
	f.seedRun("CDT-861", "CDT-861")
	plantShipCard(t, "CDT-861", "ship-choice", "proceed")
	f.git.origin = []cdt861Commit{{SHA: cdt861PrevSHA, Subject: "previous release"}}
	f.git.local = []cdt861Commit{{SHA: cdt861SHA, Subject: foldSubject("CDT-861")}}

	before := len(eventsOf(t, f.eng, cdt861Episode))
	if _, err := f.c.runDeployLeg(f.ctx, rel); err != nil {
		t.Fatalf("deploy leg over terminal episode: %v", err)
	}
	if _, err := f.c.ScanReleaseWatch(f.ctx); err != nil {
		t.Fatalf("watch pass over terminal episode: %v", err)
	}
	if got := len(eventsOf(t, f.eng, cdt861Episode)); got != before {
		t.Errorf("terminal pass added rows: %d -> %d", before, got)
	}
	if n := f.stepCount(cdt861Episode, stepWaitingRelease, ""); n != 0 {
		t.Errorf("waiting_release rows on terminal episode = %d, want zero", n)
	}
}
