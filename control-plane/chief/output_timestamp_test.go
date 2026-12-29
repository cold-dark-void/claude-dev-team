package chief

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

const timestampFixtureToolResult = `{"type":"tool_result","tool_call_id":"call-1","content":"exit: 0"}`

func writeTimestampFixture(t *testing.T, home string) string {
	t.Helper()
	path := grokTranscriptPath(home, outputSession)
	writeFile(t, path, timestampFixtureToolResult+"\n")
	writeFile(t, filepath.Join(filepath.Dir(path), sessionUpdatesFile), strings.Join([]string{
		`{"timestamp_us":1700000000123456,"params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"call-1","status":"completed"}}}`,
	}, "\n")+"\n")
	return path
}

func TestGrokOutputTailUsesRecordedUpdateTimestamp(t *testing.T) {
	home := useGrokRoots(t)
	writeTimestampFixture(t, home)
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedHostedRun(t, eng, "r-timestamp-tail", "r-timestamp-tail", "grok", outputSession, "the premise")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	tail := getTail(t, srv, "/v1/runs/r-timestamp-tail/output")
	if len(tail.Lines) != 1 {
		t.Fatalf("tail lines = %d, want one", len(tail.Lines))
	}
	want := `{"type":"tool_result","tool_call_id":"call-1","content":"exit: 0","timestamp":"2023-11-14T22:13:20.123Z"}`
	if tail.Lines[0] != want {
		t.Errorf("tail line = %s, want recorded timestamp %s", tail.Lines[0], want)
	}
}

func TestGrokOutputStreamUsesRecordedUpdateTimestamp(t *testing.T) {
	home := useGrokRoots(t)
	writeTimestampFixture(t, home)
	eng := newEngine(t)
	_, srv := outputStreamChief(t, eng, WithStreamPoll(5*1000000))
	seedHostedRun(t, eng, "r-timestamp-stream", "r-timestamp-stream", "grok", outputSession, "the premise")

	r := openOutputStream(t, srv, "r-timestamp-stream", "")
	wantLine := `{"type":"tool_result","tool_call_id":"call-1","content":"exit: 0","timestamp":"2023-11-14T22:13:20.123Z"}`
	if got, want := r.next(t), wantLineFrame(int64(len(timestampFixtureToolResult)+1), wantLine); got != want {
		t.Errorf("stream frame = %q, want %q", got, want)
	}
}

func TestGrokOutputLinesWithoutRecordedUpdatesDoNotInventTimestamp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat_history.jsonl")
	got := stampGrokOutputLines(path, []string{timestampFixtureToolResult})
	if len(got) != 1 || got[0] != timestampFixtureToolResult {
		t.Fatalf("lines = %q, want the original line without an invented timestamp", got)
	}
}
