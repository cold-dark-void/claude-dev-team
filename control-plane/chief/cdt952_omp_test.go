package chief

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// CDT-952 AC3: once the journal names the omp session, the bounded output
// endpoint renders assistant message text and the SSE endpoint follows the
// same transcript records from their byte offsets.
func TestCDT952OmpTranscriptOutput(t *testing.T) {
	const sessionID = "01a2ba0d-c563-74cd-8873-3dbc6aff3232"
	eng := newEngine(t)
	home := t.TempDir()
	useTranscriptRoots(t, home, outputCwd)
	_, srv := outputStreamChief(t, eng, WithStreamPoll(5*time.Millisecond))
	seedHostedRun(t, eng, "r-omp-952", "r-omp-952", "omp", sessionID, "work")

	userPONG := `{"type":"message","message":{"role":"user","content":[{"type":"text","text":"Reply PONG"}]}}`
	assistantPONG := `{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"PONG"}]}}`
	userDONE := `{"type":"message","message":{"role":"user","content":[{"type":"text","text":"Reply DONE"}]}}`
	assistantDONE := `{"type":"message","message":{"role":"assistant","content":[{"type":"thinking","thinking":"not visible"},{"type":"text","text":"DONE"}]}}`
	path := filepath.Join(home, ".omp", "agent", "sessions", "-home-malcolm-proj",
		"2026-12-28T00-29-54-404Z_"+sessionID+".jsonl")
	writeFile(t, path, userPONG+"\n"+assistantPONG+"\n"+userDONE+"\n"+assistantDONE+"\n")

	tail := getTail(t, srv, "/v1/runs/r-omp-952/output")
	if tail.SessionID != sessionID || tail.Source != path || tail.Reason != "" {
		t.Errorf("output identity = %+v, want omp session %s at %s", tail, sessionID, path)
	}
	if want := []string{"PONG", "DONE"}; !reflect.DeepEqual(tail.Lines, want) {
		t.Errorf("output lines = %q, want assistant text %q", tail.Lines, want)
	}

	r := openOutputStream(t, srv, "r-omp-952", "")
	firstOffset := int64(len(userPONG) + 1)
	if got := r.next(t); got != wantLineFrame(firstOffset, userPONG) {
		t.Errorf("first stream frame = %q, want raw omp record at %d", got, firstOffset)
	}
	secondOffset := firstOffset + int64(len(assistantPONG)+1)
	if got := r.next(t); got != wantLineFrame(secondOffset, assistantPONG) {
		t.Errorf("second stream frame = %q, want raw omp record at %d", got, secondOffset)
	}
	r.close()
}
