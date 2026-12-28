package agent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

type cdt952Capture struct {
	mu      sync.Mutex
	pending string
	id      string
	idle    bool
	named   bool
	ends    int
	turnTS  string
}

func (c *cdt952Capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending += string(p)
	for {
		i := strings.IndexByte(c.pending, '\n')
		if i < 0 {
			break
		}
		line := c.pending[:i]
		c.pending = c.pending[i+1:]
		c.read(line)
	}
	return len(p), nil
}

func (c *cdt952Capture) read(line string) {
	var frame struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Data    struct {
			SessionID string `json:"sessionId"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return
	}
	switch {
	case frame.Type == "response" && frame.Command == "get_state":
		c.id = frame.Data.SessionID
	case frame.Type == "agent_start":
		c.idle, c.named = false, true
	case frame.Type == "agent_end":
		c.idle, c.named = true, true
		c.ends++
		c.turnTS = journal.FormatTS(time.Now().UTC())
	}
}

func (c *cdt952Capture) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id
}

func (c *cdt952Capture) Idle() (bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.idle, c.named
}

func (c *cdt952Capture) ToolBoundary() (string, bool) { return "", true }

func (c *cdt952Capture) TurnEndTS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turnTS
}

func (c *cdt952Capture) TurnEnded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ends > 0
}

func (c *cdt952Capture) endCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ends
}

// CDT-952 AC2 and AC4: get_state journals the session before any turn;
// agent_end opens the correction gate, whose steer write closes delivered and
// whose own agent_end restores idle. No request id exists on either RPC frame.
func TestCDT952OmpLaunchSessionAndCorrectionClosure(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	dir := t.TempDir()
	frames := filepath.Join(dir, "frames.jsonl")
	release := filepath.Join(dir, "release")
	t.Setenv("CDT952_FRAMES", frames)
	t.Setenv("CDT952_RELEASE", release)

	script := `
(
  while [ ! -f "$CDT952_RELEASE" ]; do sleep 0.05; done
  printf '%s\n' \
    '{"type":"agent_start"}' \
    '{"type":"turn_start"}' \
    '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"PONG"}}' \
    '{"type":"turn_end"}' \
    '{"type":"agent_end"}' \
    '{"type":"prompt_result","id":2,"status":"completed"}'
) &
watcher=$!
trap 'kill "$watcher" 2>/dev/null; wait "$watcher" 2>/dev/null' EXIT INT TERM
while IFS= read -r line || [ -n "$line" ]; do
  printf '%s\n' "$line" >>"$CDT952_FRAMES" || exit 1
  case "$line" in
    *'"type":"get_state"'*)
      printf '%s\n' '{"id":1,"type":"response","command":"get_state","success":true,"data":{"sessionId":"01a2ba0d-c563-74cd-8873-3dbc6aff3232"}}'
      ;;
    *'"type":"prompt"'*)
      printf '%s\n' '{"id":2,"type":"response","command":"prompt","success":true}'
      ;;
    *'"type":"steer"'*)
      printf '%s\n' \
        '{"id":3,"type":"response","command":"steer","success":true}' \
        '{"type":"agent_start"}' \
        '{"type":"turn_start"}' \
        '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"DONE"}}' \
        '{"type":"turn_end"}' \
        '{"type":"agent_end"}'
      ;;
  esac
done
`
	cap := &cdt952Capture{}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	runID := "CDT-952-OMP"
	req := startReq(runID, script)
	req.Premise = "Reply with exactly PONG."
	req.PremiseFrame = func(_, premise string, _ int) (string, bool) {
		raw, _ := json.Marshal(struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}{Type: "prompt", Message: premise})
		return string(raw), true
	}
	req.LaunchFrames = func() []string {
		return []string{`{"id":1,"type":"get_state"}`}
	}
	done := supervise(t, a, eng, req)
	waitRunner(t, eng, runID)
	waitFor(t, eng, runID, func(st *journal.State) bool {
		e, ok := st.EffectByKey("agent:session:" + runID + "#1")
		return ok && !e.Pending()
	}, "the launch get_state session pair")
	if got := cap.endCount(); got != 0 {
		t.Fatalf("agent_end frames before session journal = %d, want 0", got)
	}

	waitFor(t, eng, runID, func(st *journal.State) bool {
		e, ok := st.EffectByKey("agent:premise:" + runID + "#1")
		return ok && !e.Pending()
	}, "the prompt premise pair")
	if got := cap.endCount(); got != 0 {
		t.Fatalf("agent_end frames before release = %d, want 0", got)
	}
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var sessionOutcome, premiseIntent int64
	for _, row := range rows {
		var effect struct {
			Effect    string `json:"effect"`
			IntentSeq int64  `json:"intent_seq"`
		}
		if json.Unmarshal(row.Payload, &effect) != nil {
			continue
		}
		if effect.Effect == EffectSession && effect.IntentSeq != 0 {
			sessionOutcome = row.Seq
		}
		if effect.Effect == EffectPremise && effect.IntentSeq == 0 {
			premiseIntent = row.Seq
		}
	}
	if sessionOutcome == 0 || premiseIntent == 0 || sessionOutcome >= premiseIntent {
		t.Errorf("session outcome seq = %d, premise intent seq = %d; want session first", sessionOutcome, premiseIntent)
	}

	if err := os.WriteFile(release, []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, eng, runID, func(*journal.State) bool {
		idle, named := cap.Idle()
		return named && idle && cap.endCount() == 1
	}, "the prompt agent_end idle reading")

	steer := `{"type":"steer","message":"Reply with exactly DONE."}`
	if err := a.Steer(context.Background(), eng, runID, steer); err != nil {
		t.Fatalf("Steer: %v", err)
	}
	waitFor(t, eng, runID, func(st *journal.State) bool {
		e, ok := st.EffectByKey("agent:steer:" + runID + "#1")
		return ok && !e.Pending()
	}, "the steer write-side outcome")
	waitFor(t, eng, runID, func(*journal.State) bool {
		idle, named := cap.Idle()
		return named && idle && cap.endCount() == 2
	}, "the steer agent_end idle reading")

	e := steerPair(t, eng, runID, 1)
	var outcome struct {
		Delivered bool `json:"delivered"`
		RequestID *int `json:"request_id"`
	}
	if err := json.Unmarshal(e.Outcome, &outcome); err != nil {
		t.Fatal(err)
	}
	if !outcome.Delivered || outcome.RequestID != nil {
		t.Errorf("steer outcome = %s, want delivered true with no request id", e.Outcome)
	}
	raw, err := os.ReadFile(frames)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("written frames = %q, want get_state, prompt, steer", lines)
	}
	for i, want := range []string{"get_state", "prompt", "steer"} {
		var frame struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &frame); err != nil {
			t.Fatal(err)
		}
		if frame.Type != want {
			t.Errorf("frame %d type = %q, want %q", i, frame.Type, want)
		}
	}
	select {
	case err := <-done:
		t.Fatalf("supervision ended early: %v", err)
	default:
	}
}

// CDT-952 AC4: a correction posted after agent_start but before agent_end
// stays queued; the agent_end boundary is what releases its steer write.
func TestCDT952OmpMidTurnCorrectionWaitsForAgentEnd(t *testing.T) {
	const runID = "CDT-952-MID-TURN"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	cap := &cdt952Capture{named: true, turnTS: journal.FormatTS(time.Now().Add(-time.Hour))}
	a.registerRunner(runID, Native{Stdout: cap, Stderr: io.Discard})
	frame := `{"type":"steer","message":"mid-turn correction"}`
	if _, _, err := m.Intent(context.Background(), a.owner(), *token,
		"agent:steer:"+runID+"#1", EffectSteer, map[string]any{"message": frame}); err != nil {
		t.Fatal(err)
	}
	if err := appendSteerLine(runID, 1, frame); err != nil {
		t.Fatal(err)
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	var sd steerDelivery
	if done, err := a.deliverSteers(context.Background(), m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("mid-turn deliverSteers = (%v,%v), want (false,nil)", done, err)
	}
	if got := proc.got(); len(got) != 0 {
		t.Fatalf("mid-turn frames = %q, want none before agent_end", got)
	}
	if e := steerPair(t, eng, runID, 1); !e.Pending() {
		t.Fatalf("mid-turn correction closed early: %s", e.Outcome)
	}

	cap.read(`{"type":"agent_end"}`)
	if done, err := a.deliverSteers(context.Background(), m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("boundary deliverSteers = (%v,%v), want (false,nil)", done, err)
	}
	if got := proc.got(); len(got) != 1 || got[0] != frame {
		t.Fatalf("boundary frames = %q, want the steer frame", got)
	}
	if e := steerPair(t, eng, runID, 1); e.Pending() {
		t.Fatal("boundary correction remained queued")
	}
}

// CDT-952 AC5: the existing repair kind carries one durable warning per run,
// even when a later attempt presents the same unverified host again.
func TestCDT952HostVersionWarningIsIdempotent(t *testing.T) {
	const runID = "CDT-952-VERSION"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	req := StartRequest{HostVersionUnverified: "omp/19.8.15"}
	for i := 0; i < 2; i++ {
		if err := a.journalHostVersionUnverified(context.Background(), m, *token, req); err != nil {
			t.Fatalf("journal warning %d: %v", i, err)
		}
	}
	if got := rowsByKind(t, eng, runID, journal.KindRepair); got != 1 {
		t.Fatalf("repair rows = %d, want 1", got)
	}
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Kind != journal.KindRepair {
			continue
		}
		var payload journal.RepairPayload
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Action != "host_version_unverified" || !strings.Contains(payload.Observation, "omp/19.8.15") {
			t.Errorf("repair payload = %+v, want host_version_unverified for omp/19.8.15", payload)
		}
	}
	req.HostVersionUnverified = ""
	if err := a.journalHostVersionUnverified(context.Background(), m, *token, req); err != nil {
		t.Fatal(err)
	}
	if got := rowsByKind(t, eng, runID, journal.KindRepair); got != 1 {
		t.Errorf("repair rows after verified launch = %d, want 1", got)
	}
}
