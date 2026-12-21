package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// ---------------------------------------------------------------------------
// SPEC-057 CDT-855-C1 AC2 — the steer request-id space survives a chiefd restart
// ---------------------------------------------------------------------------

// cdt855RestartRunID is the run the restart proof drives.
const cdt855RestartRunID = "grok-cdt-855-restart"

// cdt855HeldFloor is the highest request id the ACP client handshake writes
// (initialize 0, session/new 1, session/load 2 — SPEC-057 CDT-855-C1 AC2). The
// handshake ids are written to the child and never journaled, so the proof
// names them in the id set every steer id must sit above.
const cdt855HeldFloor = 2

// cdt855RFiles names the two seam files the test reads: every frame the fake
// Grok session consumes lands as one line of frames, in the order the session
// took it (the premise, the resume's continue prompt, then each steer), and
// phase records one line per spawn that opened its session and reached its tool
// boundary.
type cdt855RFiles struct {
	frames, phase string
}

func cdt855RSetEnv(t *testing.T) cdt855RFiles {
	t.Helper()
	dir := t.TempDir()
	f := cdt855RFiles{
		frames: filepath.Join(dir, "frames.txt"),
		phase:  filepath.Join(dir, "phase.txt"),
	}
	t.Setenv("CDT855R_FRAMES", f.frames)
	t.Setenv("CDT855R_PHASE", f.phase)
	// The seam's child counts its spawns in this file, so it can tell its first
	// spawn (carried the premise) from the resume's spawn (carries the continue
	// prompt).
	t.Setenv("CDT855R_SPAWNS", filepath.Join(dir, "spawns.txt"))
	return f
}

// cdt855RHostCLI writes the fake Grok host CLI: an executable named grok, so
// the run's spawn record names a host the adapter can launch and resume
// (hostByCommand reads the command's base name), whose body is the seam script
// the test hands it through the environment.
func cdt855RHostCLI(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "grok")
	body := "#!/bin/sh\nexec sh -c \"$CDT855R_SCRIPT\"\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CDT855R_SCRIPT", script)
	return path
}

// cdt855RSeam is the CDT-855 restart seam: the ACP client over the real node
// agent, spawning the fake host CLI as the run's host process.
type cdt855RSeam struct {
	hostadapter.Client
	hostCLI string
}

func (s *cdt855RSeam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = s.hostCLI, nil
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

// cdt855RChief builds one chiefd over the restart seam. Each call carries its
// own adapter and node agent, as two chiefd processes on one journal do.
func cdt855RChief(t *testing.T, eng *journal.Engine, runID, hostCLI string) *Chief {
	t.Helper()
	a := &agent.Agent{Runner: agent.Native{Stderr: io.Discard}}
	seam := &cdt855RSeam{Client: hostadapter.Client{A: a}, hostCLI: hostCLI}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: runID}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 20 * time.Second
	return c
}

// cdt855RScript is the fake Grok ACP session of the restart proof. Each spawn:
// the client handshake in, the session answer naming the session, the spawn's
// prompt frame (the premise of the first spawn, the resume's continue prompt of
// the next) appended to $CDT855R_FRAMES, then a tool-call stream that keeps the
// boundary gate open, then one stdin frame line per correction — appended to
// the same file and answered on its own request id, as the CDT-855 seam answers.
func cdt855RScript() string {
	return `n=0; if [ -f "$CDT855R_SPAWNS" ]; then n=$(cat "$CDT855R_SPAWNS"); fi; ` +
		`n=$((n+1)); printf '%s\n' "$n" > "$CDT855R_SPAWNS"; ` +
		acpHandshakeDrain +
		// The session answer replies to the id the spawn's own handshake
		// asked with: session/new (1) on the first spawn, session/load (2)
		// on the resume's.
		`sid=1; if [ "$n" != 1 ]; then sid=2; fi; ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"` + grokSeamSessionID + `"}}\n' "$sid"; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT855R_FRAMES"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt855ToolOpen + `'; ` +
		`printf 'ready %s\n' "$n" >> "$CDT855R_PHASE"; ` +
		`( while :; do printf '%s\n' '` + cdt855ToolDone + `'; sleep 0.2; done ) & ` +
		`while read s; do printf '%s\n' "$s" >> "$CDT855R_FRAMES"; ` +
		`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; ` +
		`done; sleep 20`
}

// cdt855RLines is the trimmed non-empty line list of one seam file.
func cdt855RLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read %s: %v", path, err)
	}
	var out []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}

// cdt855RAwaitFrames waits until the session has consumed n frame lines and
// answers the id of each.
func cdt855RAwaitFrames(t *testing.T, frames string, n int) []int {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		lines := cdt855RLines(t, frames)
		if len(lines) >= n {
			ids := make([]int, 0, len(lines))
			for _, l := range lines {
				ids = append(ids, cdt855FrameID(t, l))
			}
			return ids
		}
		if time.Now().After(deadline) {
			t.Fatalf("the session consumed %d frame lines, want %d: %q", len(lines), n, lines)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// cdt855RAwaitPhase waits for the n-th spawn to open its session, record its
// runner, and reach its tool boundary.
func cdt855RAwaitPhase(t *testing.T, f cdt855RFiles, runID string, n int) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if len(cdt855RLines(t, f.phase)) >= n && runReady(runID) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("spawn %d of run %s never reached its tool boundary: phase=%q ready=%v",
				n, runID, cdt855RLines(t, f.phase), runReady(runID))
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// cdt855RJournalIDs collects every JSON-RPC request id the run's journal rows
// carry: the id a steer intent's frame names, the request_id a steer outcome
// names, and the attempt a start/premise/continue row names — the id of the
// prompt frame that spawn wrote. Each id maps to the row that named it.
func cdt855RJournalIDs(t *testing.T, eng *journal.Engine, runID string) map[int]string {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[int]string{}
	for _, ev := range rows {
		var payload any
		if json.Unmarshal(ev.Payload, &payload) != nil {
			continue
		}
		cdt855RWalkIDs(payload, string(ev.Kind)+"#"+strconv.FormatInt(ev.Seq, 10), out)
	}
	return out
}

// cdt855RWalkIDs collects the id/attempt/request_id numbers of one decoded
// journal payload, and the id of any frame carried as a string — a steer intent
// row carries its frame as its message text.
func cdt855RWalkIDs(v any, path string, out map[int]string) {
	switch n := v.(type) {
	case map[string]any:
		for k, val := range n {
			switch val := val.(type) {
			case float64:
				if k == "id" || k == "attempt" || k == "request_id" {
					out[int(val)] = path + "." + k
				}
			case string:
				if id := agent.FrameRequestID(val); id > 0 {
					out[id] = path + "." + k
				}
			default:
				cdt855RWalkIDs(val, path+"."+k, out)
			}
		}
	case []any:
		for i, val := range n {
			cdt855RWalkIDs(val, fmt.Sprintf("%s[%d]", path, i), out)
		}
	}
}

// cdt855RMarkHandshake adds the handshake ids to one id set: the ACP client
// writes request ids 0/1/2 to the child and journals none, so the proof names
// the floor by hand, keeping the attribution of any row that named it too.
func cdt855RMarkHandshake(ids map[int]string) {
	const floor = "the ACP handshake's request ids 0/1/2"
	if who, ok := ids[cdt855HeldFloor]; ok {
		ids[cdt855HeldFloor] = who + " + " + floor
		return
	}
	ids[cdt855HeldFloor] = floor
}

// TestSteerRequestIDSpaceSurvivesTheChiefdRestart proves the AC2 restart clause
// (SPEC-057 CDT-855-C1 AC2) end to end on one journal:
//
//  1. a Grok run journals its premise frame (whose id is the attempt) and, over
//     an operator suspend+resume, its continue frame (the next attempt) and one
//     delivered steer frame — three frame kinds, three ids;
//  2. chiefd restarts: a fresh Chief over a fresh host adapter and a fresh node
//     agent on the SAME journal, holding no in-memory record of the run, so the
//     run's request-id space can only come from the replayed journal;
//  3. the first steer written after the restart carries an id above every frame
//     id journaled before it — the handshake ids, the premise and continue
//     attempts, and the pre-restart steer id;
//  4. the second steer after the restart carries an id distinct from the first
//     post-restart steer's and from every journaled id.
//
// Hermetic: the fake Grok ACP seam, a temp root, and an ephemeral HTTP server —
// never a live chiefd, a live journal, or ~/.chiefd.
func TestSteerRequestIDSpaceSurvivesTheChiefdRestart(t *testing.T) {
	const runID = cdt855RestartRunID
	eng := newEngineWideStall(t)
	files := cdt855RSetEnv(t)
	hostCLI := cdt855RHostCLI(t, cdt855RScript())
	ctx := context.Background()

	// Chiefd #1: the process that runs the session before the restart.
	live := cdt855RChief(t, eng, runID, hostCLI)
	liveSrv := httptest.NewServer(live.Handler())
	defer liveSrv.Close()

	res, err := live.Route(ctx, RouteRequest{
		Kind: "defect", Title: "CDT-855 restart id space", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.RunID != runID {
		t.Fatalf("run id = %q, want %q", res.RunID, runID)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		if isRunning(t, eng, runID) && runReady(runID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	awaitJournaledSession(t, live, runID)
	cdt855RAwaitPhase(t, files, runID, 1)
	// The premise frame the session consumed, and the id it carries (attempt 1).
	premiseID := cdt855RAwaitFrames(t, files.frames, 1)[0]
	// Cross the stamp second of the frames journaled so far, so a later intent
	// row stamps strictly after the boundary frames the capture holds.
	time.Sleep(1100 * time.Millisecond)

	// The continue frame: the operator's park and the operator's resume re-spawn
	// the session, which loads back with the SPEC-054 AC8 continue prompt — the
	// run's second journaled prompt frame, at the next attempt.
	if _, err := live.Suspend(ctx, runID, false); err != nil {
		t.Fatalf("suspend the run: %v", err)
	}
	deadline = time.Now().Add(20 * time.Second)
	for {
		if st := stateOfRun(t, eng, runID); st.Name() == "suspended" && !runReady(runID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the parked run never unloaded its runner: state=%s ready=%v",
				stateOfRun(t, eng, runID).Name(), runReady(runID))
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := live.Resume(ctx, runID); err != nil {
		t.Fatalf("resume the parked run: %v", err)
	}
	cdt855RAwaitPhase(t, files, runID, 2)
	continueID := cdt855RAwaitFrames(t, files.frames, 2)[1]
	time.Sleep(1100 * time.Millisecond)

	// One correction delivered and answered before the restart: the run's first
	// steer frame, whose id the restarted counter must not reuse.
	if status, body := postStatus(t, liveSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-R-PRE-855"}`); status != 202 {
		t.Fatalf("POST correction 1 = %d %s, want 202", status, body)
	}
	cdt855WaitCorrections(t, liveSrv, runID, 1, CorrectionInjected)
	preRestartSteerID := cdt855RAwaitFrames(t, files.frames, 3)[2]
	if preRestartSteerID == premiseID || preRestartSteerID == continueID {
		t.Fatalf("the pre-restart steer id %d collides with a prompt frame id (%d, %d)",
			preRestartSteerID, premiseID, continueID)
	}

	// The restart: a fresh Chief, a fresh adapter, and a fresh node agent over
	// the same journal — the state a restarted chiefd has. Nothing about this
	// run's request-id space is in its memory.
	restarted := cdt855RChief(t, eng, runID, hostCLI)
	if _, ok := runRecordOf(restarted, runID); ok {
		t.Fatal("the restarted chief holds an in-memory record of the run: " +
			"the replayed-journal seeding is not what allocated the id")
	}
	restartedSrv := httptest.NewServer(restarted.Handler())
	defer restartedSrv.Close()

	// Every frame id the journal carries at the moment of the restart.
	journaled := cdt855RJournalIDs(t, eng, runID)
	cdt855RMarkHandshake(journaled)
	maxJournaled := 0
	for id := range journaled {
		if id > maxJournaled {
			maxJournaled = id
		}
	}
	t.Logf("journaled frame ids at the restart = %v (max %d)", journaled, maxJournaled)

	// Steer 2: the first frame the restarted chiefd writes.
	if status, body := postStatus(t, restartedSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-R-POST1-855"}`); status != 202 {
		t.Fatalf("POST correction 2 = %d %s, want 202", status, body)
	}
	cdt855WaitCorrections(t, restartedSrv, runID, 2, CorrectionInjected)
	post1 := cdt855RAwaitFrames(t, files.frames, 4)[3]

	// Steer 3: the second frame the restarted chiefd writes.
	if status, body := postStatus(t, restartedSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-R-POST2-855"}`); status != 202 {
		t.Fatalf("POST correction 3 = %d %s, want 202", status, body)
	}
	cdt855WaitCorrections(t, restartedSrv, runID, 3, CorrectionInjected)
	post2 := cdt855RAwaitFrames(t, files.frames, 5)[4]

	t.Logf("ids: premise=%d continue=%d pre-restart steer=%d; post-restart steers=%d,%d",
		premiseID, continueID, preRestartSteerID, post1, post2)

	if post1 <= maxJournaled {
		t.Errorf("the first steer after the restart carries request id %d, want above every "+
			"journaled frame id (max %d of %v) (AC2 restart clause)", post1, maxJournaled, journaled)
	}
	if post2 <= maxJournaled || post2 <= post1 {
		t.Errorf("the second steer after the restart carries request id %d, want above every "+
			"journaled frame id (max %d) and above the first post-restart steer (%d) (AC2)",
			post2, maxJournaled, post1)
	}
	if post1 == post2 {
		t.Errorf("the two post-restart steers reuse request id %d (AC2)", post1)
	}
	for _, pair := range [][2]int{
		{post1, premiseID}, {post1, continueID}, {post1, preRestartSteerID},
		{post2, premiseID}, {post2, continueID}, {post2, preRestartSteerID},
	} {
		if pair[0] == pair[1] {
			t.Errorf("post-restart steer id %d collides with a pre-restart frame id %d (AC2)",
				pair[0], pair[1])
		}
	}
	if post1 <= cdt855HeldFloor || post2 <= cdt855HeldFloor {
		t.Errorf("post-restart steer ids %d, %d: want above the handshake ids 0/1/2 (AC2)",
			post1, post2)
	}

	// The ids the session consumed are ids the journal records: the restart
	// clause is about the journaled id space, not only the wire bytes.
	after := cdt855RJournalIDs(t, eng, runID)
	for _, id := range []int{premiseID, continueID, preRestartSteerID, post1, post2} {
		if _, ok := after[id]; !ok {
			t.Errorf("frame id %d is not carried by the run's journal rows: %v", id, after)
		}
	}
	// The queue survived the restart: every correction closed injected.
	if got := correctionsOf(t, restartedSrv, runID); len(got) != 3 {
		t.Errorf("corrections = %+v, want the three injected entries", got)
	} else {
		for _, c := range got {
			if c.State != CorrectionInjected {
				t.Errorf("correction %+v, want injected", c)
			}
		}
	}
}
