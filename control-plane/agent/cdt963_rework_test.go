package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

func cdt963TranscriptPathForTest(t *testing.T, home, host, sessionID string) string {
	t.Helper()
	const cwd = "/work"
	var path string
	switch host {
	case "grok":
		path = filepath.Join(home, ".grok", "sessions", sessiontree.URLPathEscape(cwd), sessionID, "chat_history.jsonl")
	case "claude-code":
		path = filepath.Join(home, ".claude", "projects", "-work", sessionID+".jsonl")
	case "omp":
		path = filepath.Join(home, ".omp", "agent", "sessions", "-work", "2026-12-30T00-00-00-000Z_"+sessionID+".jsonl")
	default:
		t.Fatalf("unknown host %q", host)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func cdt963WriteTranscriptRecord(t *testing.T, path string, record map[string]any) {
	t.Helper()
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// MUST/CDT-963 AC5: the session-held reading covers every transcript layout
// pinned by the host capability matrix, while assistant records stay inert.
func TestCDT963SessionCorrectionHeldHostLayouts(t *testing.T) {
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	const sessionID = "sess-963"
	const message = "apply the host correction"
	const tag = "[correction_seq=99]"
	const stamp = "2026-12-30T00:00:00Z"
	for _, host := range []string{"grok", "claude-code", "omp"} {
		t.Run(host, func(t *testing.T) {
			path := cdt963TranscriptPathForTest(t, home, host, sessionID)
			var record map[string]any
			switch host {
			case "grok":
				record = map[string]any{"type": "user", "content": []any{map[string]any{"type": "text", "text": message + " " + tag}}, "timestamp": stamp}
			case "claude-code":
				record = map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": message + " " + tag}}}, "timestamp": stamp}
			case "omp":
				record = map[string]any{"type": "message", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": message + " " + tag}}}, "timestamp": stamp}
			}
			cdt963WriteTranscriptRecord(t, path, record)
			gotStamp, held := SessionCorrectionHeld(host, sessionID, roots, tag, message)
			if !held || gotStamp != stamp {
				t.Fatalf("SessionCorrectionHeld(%s) = (%q, %v), want (%q, true)", host, gotStamp, held, stamp)
			}

			assistant := map[string]any{"type": "assistant", "content": message + " " + tag, "timestamp": stamp}
			if host != "grok" {
				assistant = map[string]any{"type": "message", "message": map[string]any{"role": "assistant", "content": message + " " + tag}, "timestamp": stamp}
			}
			cdt963WriteTranscriptRecord(t, path, assistant)
			if _, held := SessionCorrectionHeld(host, sessionID, roots, tag, message); held {
				t.Fatalf("assistant output witnessed %s correction", host)
			}
		})
	}
}

// MUST/CDT-963 AC5: an unchanged transcript is read once, and a file change
// invalidates the cached delivery reading.
func TestCDT963SessionCorrectionHeldCachesUnchangedTranscript(t *testing.T) {
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	const sessionID = "sess-cache"
	path := cdt963TranscriptPathForTest(t, home, "grok", sessionID)
	cdt963WriteTranscriptRecord(t, path, map[string]any{
		"type": "user", "content": []any{map[string]any{"type": "text", "text": "cached correction [correction_seq=101]"}},
	})
	a := &Agent{SessionRoots: roots}
	reads := 0
	a.readFile = func(path string) ([]byte, error) {
		reads++
		return os.ReadFile(path)
	}
	for i := 0; i < 2; i++ {
		if _, held := a.sessionCorrectionHeldCached("run-cache", "grok", sessionID, roots, "[correction_seq=101]", "cached correction"); !held {
			t.Fatalf("cached read %d did not witness the correction", i+1)
		}
	}
	if reads != 1 {
		t.Fatalf("unchanged transcript reads = %d, want one", reads)
	}
	cdt963WriteTranscriptRecord(t, path, map[string]any{
		"type": "assistant", "content": "cached correction [correction_seq=101]",
	})
	if _, held := a.sessionCorrectionHeldCached("run-cache", "grok", sessionID, roots, "[correction_seq=101]", "cached correction"); held {
		t.Fatal("changed transcript kept a stale delivery witness")
	}
	if reads != 2 {
		t.Fatalf("changed transcript reads = %d, want two", reads)
	}
}

// MUST/CDT-963 AC5: a transcript record without a host stamp uses the
// agent's injected clock, never the process wall clock.
func TestCDT963SessionCorrectionHeldUsesInjectedClock(t *testing.T) {
	home := t.TempDir()
	roots := sessiontree.Roots{
		Home: func() (string, error) { return home, nil },
		Cwd:  func() (string, error) { return "/work", nil },
	}
	const sessionID = "sess-clock"
	path := cdt963TranscriptPathForTest(t, home, "grok", sessionID)
	cdt963WriteTranscriptRecord(t, path, map[string]any{
		"type": "user", "content": []any{map[string]any{"type": "text", "text": "clock correction [correction_seq=100]"}},
	})
	fixed := time.Date(2026, 12, 30, 1, 2, 3, 0, time.UTC)
	got, held := sessionCorrectionHeldWithClock("grok", sessionID, roots, "[correction_seq=100]", "clock correction", func() time.Time { return fixed })
	if !held || got != "2026-12-30T01:02:03Z" {
		t.Fatalf("injected-clock stamp = (%q, %v), want (2026-12-30T01:02:03Z, true)", got, held)
	}
}
