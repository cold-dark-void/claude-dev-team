package hostadapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
)

// CDT-884 (SPEC-044 ### CDT-884): the Grok ACP premise closes on a turn-begin
// witness, not on the frame write. Every assertion here is read off the probe
// P-GK-PREMISE recording (grok 1.0.116 (d45bc0d81417), probed 2026-12-20):
//
//   - testdata/grok-acp-premise-frames.jsonl — the arm (a) the probe picked: the
//     handshake, the MCP-init frames, `_x.ai/mcp_initialized`, then ONE
//     `session/prompt` in the namespaced prompt form, then the turn-begin witness
//     and the turn's frames. Recording notes: the probe's noisy
//     announcements/models/settings/queue frames and the 74 KB
//     `available_commands_update` frames are dropped, the `agent_message_chunk`
//     frames keep their text without their `_meta`, and the session/new answer
//     keeps its session id and current model only. The prompt response carries
//     `stopReason: "cancelled"` because the probe killed the child mid-turn — the
//     recording is the probe's, not a curated transcript.
//   - testdata/grok-acp-premise-slash-hint-frames.jsonl — the same run shape with
//     the bare `/orchestrate …` premise: the CLI answered it locally
//     (`/orchestrate names more than one skill; …`, elapsed 329 ms) and the
//     session started no model turn.
//   - testdata/grok-acp-premise-host-events.jsonl — that session's own
//     events.jsonl: `mcp_init_completed` and `turn_started` with
//     `turn_number: 0` 1.0 s after it. The probe wrote it from a session whose
//     prompt was written after `_x.ai/mcp_initialized` — the live shape of arm
//     (a), and AC3's evidence.

const (
	premiseFramesFile     = "grok-acp-premise-frames.jsonl"
	premiseHintFramesFile = "grok-acp-premise-slash-hint-frames.jsonl"
	premiseHostEventsFile = "grok-acp-premise-host-events.jsonl"
)

// indexesOf returns the 1-based line numbers of the frames a decoder names.
func indexesOf(lines []string, decodes func(string) bool) []int {
	var out []int
	for i, l := range lines {
		if decodes(l) {
			out = append(out, i+1)
		}
	}
	return out
}

// premiseWitnessLine is the recording's turn-begin witness line, read through the
// Grok spec's own decoder. The CDT-679 integration child streams that one frame so
// the premise pair it opens closes delivered (SPEC-044 ### CDT-884 AC1/AC4).
func premiseWitnessLine(t *testing.T) string {
	t.Helper()
	return premiseSingleLine(t, specs[HostGrok].TurnBeginFromLine, "turn-begin")
}

// premiseMCPInitLine is the recording's MCP-init completion line, named the same
// way. The CDT-679 integration child streams it so the premise's first prompt
// rides it on arm (a) instead of waiting out the bounded hold (SPEC-044
// ### CDT-884 AC2).
func premiseMCPInitLine(t *testing.T) string {
	t.Helper()
	return premiseSingleLine(t, specs[HostGrok].MCPInitFromLine, "MCP-init")
}

func premiseSingleLine(t *testing.T, decodes func(string) bool, what string) string {
	t.Helper()
	if decodes == nil {
		t.Fatalf("the Grok spec names no %s decoder", what)
	}
	idx := indexesOf(fixtureFrames(t, premiseFramesFile), decodes)
	if len(idx) != 1 {
		t.Fatalf("the pinned recording carries %d %s frames, want the one: %v",
			len(idx), what, idx)
	}
	return fmt.Sprint(idx[0])
}

// AC1/AC2/AC7: the Grok spec names the two frames the premise's delivery is
// measured against, and the pinned recording carries them in the arm (a) order —
// MCP init completed, then the one prompt, then the turn-begin witness.
func TestTheGrokSpecNamesTheWitnessAndTheRecordingCarriesThemInArmAOrder(t *testing.T) {
	sp := specs[HostGrok]
	if sp.MCPInitFromLine == nil {
		t.Fatal("the Grok spec names no MCP-init decoder: the premise's first " +
			"prompt has no frame to wait for")
	}
	if sp.TurnBeginFromLine == nil {
		t.Fatal("the Grok spec names no turn-begin decoder: the premise would close " +
			"on the frame write, the CDT-884 defect")
	}
	lines := fixtureFrames(t, premiseFramesFile)

	mcp := indexesOf(lines, sp.MCPInitFromLine)
	witness := indexesOf(lines, sp.TurnBeginFromLine)
	if len(mcp) != 1 {
		t.Fatalf("the recording carries %d MCP-init frames, want the one "+
			"_x.ai/mcp_initialized (lines %v)", len(mcp), mcp)
	}
	if len(witness) != 1 {
		t.Fatalf("the recording carries %d turn-begin frames, want the one "+
			"session_info_update (lines %v)", len(witness), witness)
	}
	prompt := 0
	for i, l := range lines {
		if strings.Contains(l, `"method":"session/prompt"`) {
			prompt = i + 1
			break
		}
	}
	if prompt == 0 {
		t.Fatal("the recording carries no session/prompt frame")
	}
	if !(mcp[0] < prompt && prompt < witness[0]) {
		t.Errorf("the recording's order is MCP-init %d, prompt %d, witness %d: arm (a) "+
			"is the prompt written after MCP init completed and its witness after the write",
			mcp[0], prompt, witness[0])
	}
}

// AC7: the locally answered slash hint is not a turn-begin. The pinned hint
// recording — prompt echo of the local resolver, one agent_message_chunk, the
// extension channel's turn_completed, and the prompt response with a stopReason —
// carries the MCP-init frame and no turn-begin witness at all.
func TestTheLocalSlashHintRecordingCarriesNoTurnBeginWitness(t *testing.T) {
	sp := specs[HostGrok]
	lines := fixtureFrames(t, premiseHintFramesFile)
	if n := len(indexesOf(lines, sp.TurnBeginFromLine)); n != 0 {
		t.Errorf("the local-hint recording decodes %d turn-begin frames, want 0: a local "+
			"reply is no model turn", n)
	}
	if n := len(indexesOf(lines, sp.MCPInitFromLine)); n != 1 {
		t.Errorf("the local-hint recording decodes %d MCP-init frames, want the one "+
			"the hint raced past", n)
	}
	// The shape the witness must refuse is in that recording: a message chunk and
	// the ended-turn frames are there, and none of them is a witness.
	var chunks, ends int
	for _, l := range lines {
		if acpwire.TurnEndFrame(l) {
			ends++
		}
		if strings.Contains(l, `"sessionUpdate":"agent_message_chunk"`) {
			chunks++
		}
	}
	if chunks == 0 || ends == 0 {
		t.Fatalf("the hint recording lost its shape: %d message chunks, %d turn-end frames",
			chunks, ends)
	}
}

// AC1/AC7: the witness decoder is the frame the probe pinned and nothing else —
// a message chunk, a tool frame, an MCP progress frame, the extension channel's
// turn_completed, and a prompt response all name no turn begin.
func TestTheTurnBeginDecoderRefusesEveryOtherFrame(t *testing.T) {
	notWitness := []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s",` +
			`"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text",` +
			`"text":"/orchestrate names more than one skill"}}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s",` +
			`"update":{"sessionUpdate":"tool_call","toolCallId":"call_1"}}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s",` +
			`"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text",` +
			`"text":"/orchestrate CDT-884"}}}}`,
		`{"jsonrpc":"2.0","method":"_x.ai/mcp/init_progress","params":{"total":1,` +
			`"connected":0,"sessionId":"s"}}`,
		`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"s",` +
			`"update":{"sessionUpdate":"turn_completed","stop_reason":"end_turn"}}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"stopReason":"end_turn"}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s",` +
			`"update":{"sessionUpdate":"available_commands_update","availableCommands":[]}}}`,
		`not json`,
		``,
	}
	for _, l := range notWitness {
		if acpwire.TurnBeginFrame(l) {
			t.Errorf("the witness decoder named a non-turn frame: %s", l)
		}
	}
	witness := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s",` +
		`"update":{"sessionUpdate":"session_info_update","title":"CDT-884 Premise"}}}`
	if !acpwire.TurnBeginFrame(witness) {
		t.Error("the witness decoder refused the frame the probe recorded")
	}
}

// AC2: the MCP-init decoder names the completion frame and refuses its
// precursors — the progress frame with connected 0, the per-server status, and
// the merged servers_updated frame.
func TestTheMCPInitDecoderNamesCompletionAlone(t *testing.T) {
	if !acpwire.MCPInitFrame(`{"jsonrpc":"2.0","method":"_x.ai/mcp_initialized",` +
		`"params":{"sessionId":"s","mcpToolCount":74,"elapsedMs":530}}`) {
		t.Error("the decoder refused the probe's mcp_initialized frame")
	}
	for _, l := range []string{
		`{"jsonrpc":"2.0","method":"_x.ai/mcp/init_progress","params":{"total":1,` +
			`"connected":1,"sessionId":"s"}}`,
		`{"jsonrpc":"2.0","method":"_x.ai/mcp/server_status","params":{"sessionId":"s",` +
			`"name":"linear","status":"ready"}}`,
		`{"jsonrpc":"2.0","method":"_x.ai/mcp/servers_updated","params":{"mcpServers":[]}}`,
		`{"jsonrpc":"2.0","method":"_x.ai/mcp_initialized","params":{}}`,
	} {
		if acpwire.MCPInitFrame(l) {
			t.Errorf("the decoder named a progress frame: %s", l)
		}
	}
}

// AC1/AC2: the capture reads both readings off the stream the run rides — the
// MCP-init stamp lands with the frame and the turn-begin stamp lands with its
// frame, and before it the reading names "no turn begun", never a guess.
func TestTheCaptureReadsTheMCPInitStampThenTheTurnBeginStamp(t *testing.T) {
	lines := fixtureFrames(t, premiseFramesFile)
	c := NewCapture(HostGrok)
	mcpLine, witnessLine := 0, 0
	for i, l := range lines {
		if specs[HostGrok].MCPInitFromLine(l) {
			mcpLine = i
		}
		if specs[HostGrok].TurnBeginFromLine(l) {
			witnessLine = i
			break
		}
	}
	if mcpLine == 0 || witnessLine == 0 {
		t.Fatalf("the recording names no witness pair (mcp %d, witness %d)", mcpLine, witnessLine)
	}
	for _, l := range lines[:mcpLine+1] {
		if _, err := c.Write([]byte(l + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	initTS, beginTS, named := c.PremiseWitness()
	if !named || initTS == "" {
		t.Fatalf("PremiseWitness = (%q, %q, %v), want the MCP-init stamp the frame "+
			"landed on", initTS, beginTS, named)
	}
	if beginTS != "" {
		t.Errorf("PremiseWitness witness = %q, want \"\": the host names the witness "+
			"and none has landed", beginTS)
	}
	for _, l := range lines[mcpLine+1 : witnessLine+1] {
		if _, err := c.Write([]byte(l + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	_, beginTS, named = c.PremiseWitness()
	if !named || beginTS == "" {
		t.Fatalf("PremiseWitness = (%q, %v), want the witness stamp", beginTS, named)
	}
	if beginTS < initTS {
		t.Errorf("the witness stamp %s precedes the MCP-init stamp %s", beginTS, initTS)
	}
}

// AC8: a host whose spec names no witness keeps the shipped write-side closure —
// its capture answers ("" ,false) for both readings, so the premise names no wait
// on its transport.
func TestAHostThatNamesNoWitnessAnswersTheReadingsFailOpen(t *testing.T) {
	for _, h := range []Host{HostClaudeCode, HostOmp, HostMiniSwe} {
		sp := specs[h]
		if sp.TurnBeginFromLine != nil || sp.MCPInitFromLine != nil {
			t.Errorf("%s names a premise witness frame; CDT-884 AC8 pins it to the "+
				"write-side closure", h)
		}
		c := NewCapture(h)
		if mcp, begin, named := c.PremiseWitness(); named || mcp != "" || begin != "" {
			t.Errorf("%s PremiseWitness = (%q, %q, %v), want (\"\", \"\", false)",
				h, mcp, begin, named)
		}
	}
}

// AC2/AC7: the premise's prompt form. A bare plugin slash command is answered
// locally by the CLI's resolver and starts no model turn, so the premise's command
// word travels namespaced and the premise text travels whole. A host command
// (`/help`), an unknown word, an already-namespaced word, plain text, and every
// premise on a host that resolves no namespace all travel untouched — and a
// correction (the steer frame) is text the session already speaks, never rewritten.
func TestTheGrokPremisePromptQualifiesOnlyAPluginCommand(t *testing.T) {
	for _, word := range []string{"orchestrate", "kickoff", "epic", "debug", "brainstorm"} {
		premise := "/" + word + " CDT-884 --tier=light: the premise text"
		want := "/dev-team-edge:" + premise[1:]
		if got := grokPremisePrompt(premise, "dev-team-edge"); got != want {
			t.Errorf("grokPremisePrompt(%q) = %q, want %q", premise, got, want)
		}
	}
	for _, premise := range []string{
		"/help",
		"/compact CDT-884",
		"/not-a-skill CDT-884",
		"/dev-team:orchestrate CDT-884",
		"Fix the redirect: the premise reaches the first turn.",
		"/ leading slash with no command word",
	} {
		if got := grokPremisePrompt(premise, "dev-team-edge"); got != premise {
			t.Errorf("grokPremisePrompt(%q) rewrote it as %q", premise, got)
		}
	}
	// No resolved namespace is the stable-channel host with neither channel
	// installed: the bare command travels, because a namespace the CLI does not
	// know resolves to nothing.
	for _, premise := range []string{"/orchestrate CDT-884", "/help"} {
		if got := grokPremisePrompt(premise, ""); got != premise {
			t.Errorf("with no namespace, %q became %q", premise, got)
		}
	}
	// The frame the Grok spec renders carries the resolved form, and the steer
	// frame never rewrites a correction.
	t.Setenv(EnvGrokSkillNamespace, "dev-team-edge")
	frame, ok := specs[HostGrok].PremiseFrame("sess-1", "/orchestrate CDT-884 --tier=light", 1)
	if !ok {
		t.Fatal("the Grok premise frame refused a premise it can render")
	}
	if !strings.Contains(frame, `"text":"/dev-team-edge:orchestrate CDT-884 --tier=light"`) {
		t.Errorf("the premise frame is %s, want the namespaced prompt form the probe pins",
			frame)
	}
	steer := specs[HostGrok].SteerFrame("sess-1", "/orchestrate CDT-884 --tier=light", 7)
	if !strings.Contains(steer, `"text":"/orchestrate CDT-884 --tier=light"`) {
		t.Errorf("the steer frame rewrote a correction: %s", steer)
	}
}

// AC7: the namespace is resolved from what the host has installed, never assumed.
// $DEVTEAM_GROK_SKILL_NAMESPACE wins; else edge beats stable; a host with neither
// installed resolves to "" and its premise keeps the bare command.
func TestTheSkillNamespaceResolvesTheInstalledChannel(t *testing.T) {
	const registry = `{"version":1,"repos":{"claude-dev-team-edb5dd31":{` +
		`"plugins":{"%s":{"version":"2.10.10"}}}}}`
	for _, tc := range []struct {
		name     string
		registry string
		cache    []string
		want     string
	}{
		{name: "edge registry", registry: "dev-team-edge", want: "dev-team-edge"},
		{name: "stable registry", registry: "dev-team", want: "dev-team"},
		{name: "both channels", registry: "dev-team", cache: []string{"dev-team-edge"},
			want: "dev-team-edge"},
		{name: "cache stable only", cache: []string{"dev-team"}, want: "dev-team"},
		{name: "nothing installed", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.registry != "" {
				dir := filepath.Join(home, ".grok", "installed-plugins")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				body := fmt.Sprintf(registry, tc.registry)
				if err := os.WriteFile(filepath.Join(dir, "registry.json"),
					[]byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for _, ns := range tc.cache {
				dir := filepath.Join(home, ".claude", "plugins", "cache",
					"cold-dark-void", ns)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("HOME", home)
			// The install scan is the only input a table row may depend on: an
			// exported operator/CI namespace would win over it.
			t.Setenv(EnvGrokSkillNamespace, "")
			if got := grokSkillNamespace(); got != tc.want {
				t.Errorf("grokSkillNamespace() = %q, want %q", got, tc.want)
			}
		})
	}
}

// The env override names the namespace a node routes on, wins over the install
// scan, and `none` is the operator's "leave the command bare".
func TestTheSkillNamespaceEnvOverrideWins(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "plugins", "cache", "cold-dark-void",
		"dev-team-edge")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv(EnvGrokSkillNamespace, "dev-team")
	if got := grokSkillNamespace(); got != "dev-team" {
		t.Errorf("the override = %q, want dev-team over the installed edge", got)
	}
	t.Setenv(EnvGrokSkillNamespace, "none")
	if got := grokSkillNamespace(); got != "" {
		t.Errorf("the `none` override = %q, want the bare command", got)
	}
}

// AC2/AC7 end to end on the real host spec: the frame the fake Grok session
// really consumes is the namespaced prompt form, carrying the whole premise. The
// agent package's own proofs render their frame seam, so this is the pin that the
// production spec.PremiseFrame is what reaches the child's stdin.
func TestTheIntegrationPremiseFrameCarriesTheNamespacedCommand(t *testing.T) {
	const runID = "run-acp-884"
	const premise = "/orchestrate CDT-884 --tier=light: the premise the turn carries"
	eng, _, promptOut := startGrokACP(t, runID, "CDT-884", premise, "dev-team-edge")

	want := "/dev-team-edge:" + premise[1:]
	if got := grokPromptFrameOf(t, promptOut).text(t); got != want {
		t.Errorf("the session consumed %q, want the namespaced form %q", got, want)
	}
	row := effectRow(t, eng, runID, "agent:premise:"+runID+"#1")
	if !strings.Contains(string(row.Outcome), `"delivered":true`) ||
		!strings.Contains(string(row.Outcome), `"turn_begin_ts":"`) {
		t.Errorf("premise outcome %s, want delivered true on the witness stamp",
			row.Outcome)
	}
}

// AC3: the host's own recording of the arm (a) run pairs `mcp_init_completed`
// with `turn_started` at `turn_number: 0`, and the witness the capture reads
// belongs to that turn — the probe's live check, pinned beside the frames.
func TestTheHostRecordingPairsMCPInitCompletedWithTurnZero(t *testing.T) {
	lines := fixtureFrames(t, premiseHostEventsFile)
	initAt, turnAt, turnNumber := 0, 0, -1
	for i, l := range lines {
		var ev struct {
			Type       string `json:"type"`
			TurnNumber *int   `json:"turn_number"`
		}
		if json.Unmarshal([]byte(l), &ev) != nil {
			t.Fatalf("host event %d is not JSON: %s", i+1, l)
		}
		switch ev.Type {
		case "mcp_init_completed":
			initAt = i + 1
		case "turn_started":
			turnAt = i + 1
			if ev.TurnNumber != nil {
				turnNumber = *ev.TurnNumber
			}
		}
	}
	if initAt == 0 || turnAt == 0 || turnAt <= initAt {
		t.Fatalf("the host recording is mcp_init_completed at %d and turn_started at %d, "+
			"want the turn begun after MCP init", initAt, turnAt)
	}
	if turnNumber != 0 {
		t.Errorf("turn_started carries turn_number %d, want 0: the premise is turn 0",
			turnNumber)
	}
}
