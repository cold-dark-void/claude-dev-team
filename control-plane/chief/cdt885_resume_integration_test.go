package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
)

// cdt885ResumeScript keeps the first turn open so the two corrections stay
// queued. The resume loads the same session, takes one continue prompt, and
// witnesses that prompt's turn before recording any duplicate frame.
func cdt885ResumeScript() string {
	return `n=0; if [ -f "$CDT860_SPAWNS" ]; then n=$(wc -l < "$CDT860_SPAWNS"); fi; ` +
		`n=$((n+1)); printf 'spawn %s\n' "$n" >> "$CDT860_SPAWNS"; ` +
		acpHandshakeDrain +
		`sid=1; if [ "$n" != 1 ]; then sid=2; fi; ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"` + grokSeamSessionID + `"}}\n' "$sid"; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT860_FRAMES"; ` +
		`if [ "$n" = 1 ]; then ` + acpTurnBeginAnswer +
		`printf 'ready 1\n' >> "$CDT860_PHASE"; sleep "$CDT860_FIRST_LIFETIME"; exit 0; fi; ` +
		`sleep "$CDT860_WITNESS_DELAY"; msg=$(printf '%s' "$p" | sed 's/.*"text":"\([^"]*\)".*/\1/'); ` +
		`echo='{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"'$msg'"}}}}'; ` +
		`printf '%s\n' "$echo"; ` +
		`turn='{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"session_info_update"}}}'; ` +
		`printf '%s\n' "$turn"; ` +
		`printf 'ready 2\n' >> "$CDT860_PHASE"; ` +
		`timeout "$CDT860_DUPLICATE_WAIT" sh -c 'while read r || [ -n "$r" ]; do printf "%s\n" "$r" >> "$CDT860_FRAMES"; done' || true; ` +
		`printf 'ready 3\n' >> "$CDT860_PHASE"; while read line || [ -n "$line" ]; do :; done`
}

// MUST/CDT-885 AC6: a resume carries both queued corrections in one ordered
// prompt, witnesses one shared turn, and writes no second prompt for either.
func TestCDT885ResumeACPCarriesQueuedCorrectionsWithoutDuplicate(t *testing.T) {
	const runID = "CDT-885-RESUME-ACP"
	eng := newEngineWideStall(t)
	files := cdt860S118Env(t)
	hostCLI := cdt860S118HostCLI(t, cdt885ResumeScript())
	t.Setenv("CDT860_WITNESS_DELAY", strconv.FormatFloat(cdtTestLoadBound(100*time.Millisecond).Seconds(), 'f', 6, 64))
	t.Setenv("CDT860_DUPLICATE_WAIT", strconv.FormatFloat(cdtTestLoadBound(2*time.Second).Seconds(), 'f', 6, 64))
	t.Setenv("CDT860_FIRST_LIFETIME", strconv.FormatFloat(cdtTestLoadBound(20*time.Second).Seconds(), 'f', 6, 64))
	wait := cdtTestLoadBound(time.Second)
	c, seam := cdt860S118Chief(t, eng, runID, hostCLI, wait)
	seam.A.SteerQueueWait = wait
	seam.A.PremiseTurnBeginWait = wait
	seam.A.SteerAnswerWait = wait
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), cdtTestLoadBound(2*time.Second))
		defer cancel()
		_ = seam.A.Stop(ctx, eng, runID, 0)
		ended := seam.supervisionEnd(runID)
		if ended == nil {
			return
		}
		select {
		case <-ended:
		case <-ctx.Done():
			t.Errorf("run supervision did not end during cleanup: state=%s ready=%v",
				stateOfRun(t, eng, runID).Name(), runReady(runID))
		}
	})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "CDT-885 resume ACP", Text: "the defect premise",
		Host: hostadapter.HostGrok,
	})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.RunID != runID {
		t.Fatalf("run id = %s, want %s", res.RunID, runID)
	}
	cdt860AwaitPhase(t, files, 1)
	awaitJournaledSession(t, c, runID)
	unloaded := seam.supervisionEnd(runID)
	if unloaded == nil {
		t.Fatal("run supervision did not start")
	}

	for _, message := range []string{"first queued correction", "second queued correction"} {
		cdt885PostCorrection(t, srv, runID, message)
	}
	cdt855WaitCorrections(t, srv, runID, 2, CorrectionQueued)

	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/suspend?force=true", `{}`)
	if status != 202 {
		t.Fatalf("POST suspend = %d %s, want 202", status, body)
	}
	timedOut := false
	select {
	case <-unloaded:
	case <-time.After(cdtTestLoadBound(10 * time.Second)):
		timedOut = true
	}
	st := stateOfRun(t, eng, runID)
	if timedOut || st.Name() != "suspended" || runReady(runID) {
		t.Fatalf("run never unloaded: state=%s ready=%v", st.Name(), runReady(runID))
	}

	status, body = postStatus(t, srv, "/v1/runs/"+runID+"/resume", `{}`)
	if status != 202 {
		t.Fatalf("POST resume = %d %s, want 202", status, body)
	}
	cdt860AwaitPhase(t, files, 2)

	deadline := time.Now().Add(cdtTestLoadBound(12 * time.Second))
	for {
		got := correctionsOf(t, srv, runID)
		if len(got) == 2 {
			allInjected := true
			for _, correction := range got {
				if correction.State != CorrectionInjected {
					allInjected = false
				}
			}
			if allInjected {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("resume corrections never all injected: %+v", correctionsOf(t, srv, runID))
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Wait for the fake child's bounded duplicate-observation window to close.
	cdt860AwaitPhase(t, files, 3)
	raw, err := os.ReadFile(files.frames)
	if err != nil {
		t.Fatal(err)
	}
	var frames []grokPrompt
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var frame grokPrompt
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("recorded frame is not JSON: %v (%q)", err, line)
		}
		frames = append(frames, frame)
	}
	var resumeText string
	for _, frame := range frames {
		if frame.Method != "session/prompt" || frame.Params.SessionID != grokSeamSessionID {
			continue
		}
		for _, block := range frame.Params.Prompt {
			if strings.Contains(block.Text, "first queued correction") &&
				strings.Contains(block.Text, "second queued correction") {
				if resumeText != "" {
					t.Fatalf("more than one resume prompt carries both corrections: %s", raw)
				}
				resumeText = block.Text
			}
		}
	}
	if resumeText == "" {
		t.Fatalf("no resume prompt carries both corrections: %s", raw)
	}
	first := strings.Index(resumeText, "first queued correction")
	second := strings.Index(resumeText, "second queued correction")
	if first < 0 || second < 0 || second <= first {
		t.Fatalf("resume prompt %q does not carry both corrections in order", resumeText)
	}
	for _, message := range []string{"first queued correction", "second queued correction"} {
		if count := strings.Count(string(raw), message); count != 1 {
			t.Errorf("recorded prompts carry %q %d times, want one prompt and no duplicate", message, count)
		}
	}
	if strings.Contains(resumeText, `{"jsonrpc"`) {
		t.Errorf("resume prompt contains a serialized wire frame: %q", resumeText)
	}
}
