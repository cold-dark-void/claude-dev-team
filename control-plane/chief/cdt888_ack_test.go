package chief

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The SPEC-045 ### CDT-888 AC4 proof: the operator acknowledges a failed
// correction with POST /v1/runs/{run}/acknowledge, the acknowledgment lands in
// the Chief's append-only record, the read surface gains the additive
// acknowledged flag with the state kept, and a repeat changes nothing.

// cdt888AckPath is the record's path under the fixture's temp root. The record
// is the one the Chief names: `ackRelPath`.
func cdt888AckPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(os.Getenv("DEVTEAM_MROOT"), filepath.FromSlash(ackRelPath))
}

// cdt888AckLine is one record line as the fixture reads it back.
type cdt888AckLine struct {
	RunID         string `json:"run_id"`
	CorrectionSeq int64  `json:"correction_seq"`
	TS            string `json:"ts"`
}

// cdt888AckLines reads the record; a missing record is no lines.
func cdt888AckLines(t *testing.T) []cdt888AckLine {
	t.Helper()
	raw, err := os.ReadFile(cdt888AckPath(t))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []cdt888AckLine
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec cdt888AckLine
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("the record carries a line that is not JSON: %q", line)
		}
		out = append(out, rec)
	}
	return out
}

// cdt888AckAnswer is the verb's 202 answer.
type cdt888AckAnswer struct {
	RunID        string  `json:"run_id"`
	Acknowledged []int64 `json:"acknowledged"`
}

// cdt888Acknowledge posts the verb and decodes its answer.
func cdt888Acknowledge(t *testing.T, srv *httptest.Server, runID string) cdt888AckAnswer {
	t.Helper()
	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/acknowledge", `{}`)
	if status != http.StatusAccepted {
		t.Fatalf("POST /v1/runs/%s/acknowledge = %d %s, want 202", runID, status, body)
	}
	var got cdt888AckAnswer
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// cdt888FailedSeq is the seq of the queue's failed pair.
func cdt888FailedSeq(t *testing.T, srv *httptest.Server, runID string) int64 {
	t.Helper()
	for _, c := range correctionsOf(t, srv, runID) {
		if c.State == CorrectionFailed {
			return c.Seq
		}
	}
	t.Fatalf("the queue carries no failed correction: %+v",
		correctionsOf(t, srv, runID))
	return 0
}

// cdt888QueueCorrections seeds the queued and injected pairs the verb ignores
// beside the fixture's failed one, and returns their seqs.
func cdt888QueueCorrections(t *testing.T, f *cdt888Fixture, runID string) (queued, injected int64) {
	t.Helper()
	q, _, err := f.m.Intent(f.ctx, f.owner, f.token, "agent:steer:"+runID+"#2",
		agent.EffectSteer, map[string]any{"message": "queued, not failed"})
	if err != nil {
		t.Fatal(err)
	}
	in, _, err := f.m.Intent(f.ctx, f.owner, f.token, "agent:steer:"+runID+"#3",
		agent.EffectSteer, map[string]any{"message": "the host took this one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Outcome(f.ctx, f.owner, f.token, in, agent.EffectSteer,
		map[string]any{"delivered": true, "injected": true, "request_id": 7,
			"at": journal.FormatTS(f.at.Add(time.Second))}); err != nil {
		t.Fatal(err)
	}
	return q, in
}

// cdt888SecondFailure journals a second failed pair — the later correction AC4
// names, which reads unacknowledged after an earlier acknowledge.
func cdt888SecondFailure(t *testing.T, f *cdt888Fixture, runID string) int64 {
	t.Helper()
	f.move(time.Minute)
	seq, _, err := f.m.Intent(f.ctx, f.owner, f.token, "agent:steer:"+runID+"#4",
		agent.EffectSteer, map[string]any{"message": "the correction that failed later"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Outcome(f.ctx, f.owner, f.token, seq, agent.EffectSteer,
		map[string]any{"delivered": false, "error": cdt888Failure}); err != nil {
		t.Fatal(err)
	}
	return seq
}

// journalSeq is the journal's seq high-water mark — the counter a verb that
// writes no journal row leaves alone.
func (f *cdt888Fixture) journalSeq() int64 {
	seq, err := journal.MaxSeq(context.Background(), f.eng)
	if err != nil {
		f.t.Fatal(err)
	}
	return seq
}

// AC4 + AC2: the verb acknowledges the run's failed unacknowledged corrections,
// appends one record line each, answers 202 with their seqs, serves the additive
// acknowledged flag on every read surface with the state kept, and clears the
// needs_operator reading. The queued and injected pairs stand untouched.
func TestAcknowledgeAnswersTheFailedSeqsAndClearsTheReading(t *testing.T) {
	const runID = "CDT-888-ack"
	f := cdt888Run(t, runID, 270*time.Second)
	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()

	queued, injected := cdt888QueueCorrections(t, f, runID)
	failedSeq := cdt888FailedSeq(t, srv, runID)
	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Fatal("a fresh failed correction reads needs_operator = false before the acknowledge")
	}

	got := cdt888Acknowledge(t, srv, runID)
	if got.RunID != runID {
		t.Errorf("the answer names run_id %q, want %q", got.RunID, runID)
	}
	if len(got.Acknowledged) != 1 || got.Acknowledged[0] != failedSeq {
		t.Fatalf("acknowledged = %v, want the one failed pair [%d]", got.Acknowledged, failedSeq)
	}

	lines := cdt888AckLines(t)
	if len(lines) != 1 {
		t.Fatalf("the record carries %d lines, want one: %+v", len(lines), lines)
	}
	if lines[0].RunID != runID || lines[0].CorrectionSeq != failedSeq {
		t.Errorf("the record line = %+v, want %s seq %d", lines[0], runID, failedSeq)
	}
	if _, err := journal.ParseTS(lines[0].TS); err != nil {
		t.Errorf("the record line's ts %q is not the record's UTC shape: %v", lines[0].TS, err)
	}

	// The additive flag on all three surfaces, with the state kept.
	surfaces := map[string][]apiCorrection{
		"GET /v1/runs/{id}":             correctionsOf(t, srv, runID),
		"GET /v1/runs/{id}/corrections": cdt857RouteCorrections(t, srv, runID),
		"GET /v1/runs":                  cdt857ListCorrections(t, srv, runID),
	}
	for name, cs := range surfaces {
		bySeq := map[int64]apiCorrection{}
		for _, c := range cs {
			bySeq[c.Seq] = c
		}
		failed, ok := bySeq[failedSeq]
		if !ok {
			t.Fatalf("%s carries no entry for the failed pair %d: %+v", name, failedSeq, cs)
		}
		if failed.State != CorrectionFailed {
			t.Errorf("%s serves the acknowledged correction as %q, want failed: %+v",
				name, failed.State, failed)
		}
		if !failed.Acknowledged {
			t.Errorf("%s serves the failed correction unacknowledged: %+v", name, failed)
		}
		for _, other := range []int64{queued, injected} {
			if c, ok := bySeq[other]; ok && c.Acknowledged {
				t.Errorf("%s marks the %s correction %d acknowledged: %+v",
					name, c.State, other, c)
			}
		}
	}
	for _, row := range []RunStatus{cdt888Served(t, f.c)[runID], cdt888Detail(t, f.c, runID)} {
		if row.NeedsOperator {
			t.Errorf("needs_operator = true after the acknowledge: %+v", row)
		}
	}
}

// AC4: a repeat acknowledge answers 202 with an empty list, writes no duplicate
// line, and changes no state.
func TestAcknowledgeIsIdempotent(t *testing.T) {
	const runID = "CDT-888-ack-twice"
	f := cdt888Run(t, runID, 270*time.Second)
	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()

	first := cdt888Acknowledge(t, srv, runID)
	if len(first.Acknowledged) != 1 {
		t.Fatalf("the first acknowledge = %+v, want the one failed pair", first)
	}
	before := cdt888AckLines(t)
	beforeQueue := correctionsOf(t, srv, runID)
	beforeSeq := f.journalSeq()

	second := cdt888Acknowledge(t, srv, runID)
	if len(second.Acknowledged) != 0 {
		t.Errorf("the repeat acknowledged %v, want an empty list", second.Acknowledged)
	}
	if after := cdt888AckLines(t); len(after) != len(before) {
		t.Errorf("the repeat wrote %d record lines, want the %d kept", len(after), len(before))
	}
	afterQueue := correctionsOf(t, srv, runID)
	if len(afterQueue) != len(beforeQueue) {
		t.Fatalf("the repeat moved the queue: before=%+v after=%+v", beforeQueue, afterQueue)
	}
	for i := range beforeQueue {
		if afterQueue[i].State != beforeQueue[i].State ||
			afterQueue[i].Acknowledged != beforeQueue[i].Acknowledged {
			t.Errorf("the repeat moved correction %d: before=%+v after=%+v",
				i+1, beforeQueue[i], afterQueue[i])
		}
	}
	if seq := f.journalSeq(); seq != beforeSeq {
		t.Errorf("the acknowledge wrote journal rows: seq %d, was %d", seq, beforeSeq)
	}
}

// AC4: a run with no failed correction answers 202 with an empty list and writes
// nothing — no record line, and no record at all. A queued pair is not a failed
// one, so the verb leaves it alone.
func TestAcknowledgeWritesNothingWhenNoCorrectionStands(t *testing.T) {
	const runID = "CDT-888-ack-none"
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()
	const owner = "chief-cdt888"
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	// The injected pair closed, and a pair still open: neither is a failed
	// correction.
	seq, _, err := m.Intent(ctx, owner, token, "agent:steer:"+runID+"#1",
		agent.EffectSteer, map[string]any{"message": "the host took this one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, agent.EffectSteer,
		map[string]any{"delivered": true, "injected": true, "request_id": 4}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Intent(ctx, owner, token, "agent:steer:"+runID+"#2",
		agent.EffectSteer, map[string]any{"message": "queued"}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	got := cdt888Acknowledge(t, srv, runID)
	if len(got.Acknowledged) != 0 {
		t.Errorf("acknowledged = %v, want an empty list", got.Acknowledged)
	}
	if lines := cdt888AckLines(t); len(lines) != 0 {
		t.Errorf("the record carries %d lines, want none written", len(lines))
	}
}

// AC4: an unknown run answers the typed 404 the other run verbs answer, and
// writes no record.
func TestAcknowledgeOfAnUnknownRunAnswersTyped404(t *testing.T) {
	f := cdt888Run(t, "CDT-888-ack-404", 270*time.Second)
	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()

	status, body := postStatus(t, srv, "/v1/runs/CDT-888-ghost/acknowledge", `{}`)
	if status != http.StatusNotFound {
		t.Errorf("POST /v1/runs/CDT-888-ghost/acknowledge = %d %s, want 404", status, body)
	}
	if !strings.Contains(string(body), "unknown run") {
		t.Errorf("the 404 body = %s, want the typed ErrUnknownRun message", body)
	}
	if lines := cdt888AckLines(t); len(lines) != 0 {
		t.Errorf("the refused verb wrote %d record lines, want none", len(lines))
	}
}

// AC4: a later failed correction on the same run reads unacknowledged and pages
// again.
func TestALaterFailedCorrectionPagesAgainAfterAnAcknowledge(t *testing.T) {
	const runID = "CDT-888-ack-later"
	f := cdt888Run(t, runID, 270*time.Second)
	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()

	first := cdt888Acknowledge(t, srv, runID)
	if len(first.Acknowledged) != 1 {
		t.Fatalf("the acknowledge = %+v, want the one failed pair", first)
	}
	if row := cdt888Served(t, f.c)[runID]; row.NeedsOperator {
		t.Fatalf("needs_operator = true after the acknowledge: %+v", row)
	}

	later := cdt888SecondFailure(t, f, runID)
	bySeq := map[int64]apiCorrection{}
	for _, c := range correctionsOf(t, srv, runID) {
		bySeq[c.Seq] = c
	}
	if !bySeq[first.Acknowledged[0]].Acknowledged {
		t.Errorf("the acknowledged pair reads unacknowledged after the later failure: %+v", bySeq)
	}
	next, ok := bySeq[later]
	if !ok {
		t.Fatalf("the later pair %d is not served: %+v", later, bySeq)
	}
	if next.Acknowledged {
		t.Errorf("the later failed pair reads acknowledged: %+v", next)
	}
	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("the later failed correction reads needs_operator = false: %+v", row)
	}
}

// cdt888BlockRecordWrite makes the record path a directory: appendJSONL's
// OpenFile(path, O_CREATE|O_WRONLY|O_APPEND, …) then fails EISDIR for every UID.
// A mode bit is not a failure under UID 0, which is the UID the CI image runs
// `go test` as (SPEC-060 ### CDT-893 AC1). The fail-fast probe names a fixture
// that the running UID can write, so the test never passes vacuously.
func cdt888BlockRecordWrite(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		_ = f.Close()
		t.Fatalf("uid %d opened the record path %s for append: the fixture blocks no write",
			os.Getuid(), path)
	}
}

// AC4: a record-write failure answers an error and leaves the correction
// unacknowledged, so the run keeps paging.
func TestAcknowledgeWithAnUnwritableRecordAnswersAnError(t *testing.T) {
	const runID = "CDT-888-ack-ro"
	f := cdt888Run(t, runID, 270*time.Second)
	cdt888BlockRecordWrite(t, cdt888AckPath(t))

	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()
	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/acknowledge", `{}`)
	if status >= 200 && status < 300 {
		t.Fatalf("the verb answered %d %s on a record it cannot write, want an error",
			status, body)
	}
	for _, c := range correctionsOf(t, srv, runID) {
		if c.State == CorrectionFailed && c.Acknowledged {
			t.Errorf("a failed correction serves acknowledged after the write failed: %+v", c)
		}
	}
	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("the run stopped paging after the record write failed: %+v", row)
	}
}

// AC4: an unreadable record fails toward paging — the reading never treats a set
// it cannot read as an empty one. The record path is a directory, so os.ReadFile
// fails for every UID, UID 0 included (SPEC-060 ### CDT-893 AC3); the probe names
// a fixture the running UID can read, so the test never passes vacuously.
func TestAcknowledgeWithAnUnreadableRecordKeepsPaging(t *testing.T) {
	const runID = "CDT-888-ack-000"
	f := cdt888Run(t, runID, 270*time.Second)
	path := cdt888AckPath(t)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Fatalf("uid %d read the record path %s: the fixture blocks no read",
			os.Getuid(), path)
	}

	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()
	for _, c := range correctionsOf(t, srv, runID) {
		if c.State == CorrectionFailed && c.Acknowledged {
			t.Errorf("a failed correction serves acknowledged off a record that cannot be read: %+v", c)
		}
	}
	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("an unreadable record cleared the reading: %+v", row)
	}
}

// AC4: the record's torn last line is the crash window the record's design
// tolerates — the whole lines it carries stand, and the pair the torn line names
// keeps paging.
func TestAcknowledgeToleratesATornRecordLine(t *testing.T) {
	const runID = "CDT-888-ack-torn"
	f := cdt888Run(t, runID, 270*time.Second)
	srv := httptest.NewServer(f.c.Handler())
	defer srv.Close()

	acked := cdt888Acknowledge(t, srv, runID)
	if len(acked.Acknowledged) != 1 {
		t.Fatalf("the acknowledge = %+v", acked)
	}
	later := cdt888SecondFailure(t, f, runID)
	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Fatalf("the later failure does not page: %+v", row)
	}
	path := cdt888AckPath(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	torn := `{"run_id":"` + runID + `","correction_seq":` + strconv.FormatInt(later, 10) +
		`,"ts":"2026-12-20T12:0`
	if err := os.WriteFile(path, append(raw, torn...), 0o644); err != nil {
		t.Fatal(err)
	}
	if row := cdt888Served(t, f.c)[runID]; !row.NeedsOperator {
		t.Errorf("the torn line cleared the reading of the pair it names: %+v", row)
	}
	for _, c := range correctionsOf(t, srv, runID) {
		if c.Seq == later && c.Acknowledged {
			t.Errorf("the torn line marked the later pair acknowledged: %+v", c)
		}
	}
}
