package hostadapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostwire"
)

// spec is one host's session contract, sourced from the capability matrix.
// The adapter realizes the host layer only through these per-host values —
// the argv and the wire frames the node agent's runner carries — never by
// exec'ing a host CLI itself (AC1).
type spec struct {
	// LaunchCommand and LaunchArgs are the headless launch of a steerable
	// session: the matrix (b) working invocation per host.
	LaunchCommand string
	LaunchArgs    []string

	// ProbedVersionMin and ProbedVersionMax are the closed interval of host
	// versions with recorded wire evidence. Empty disables the launch probe.
	ProbedVersionMin string
	ProbedVersionMax string

	// SessionIDFromLine extracts the session id from one line of the
	// session's output — the matrix AC-4 session-id source, captured at
	// start. Empty output means "not on this line".
	SessionIDFromLine func(line string) string

	// Resume is the AC-4 named resume invocation of the host, distinct
	// from the steerable launch (review B1). It is the headless route: a
	// host whose resume rides its client-opened transport names no argv
	// here (see ACPResume).
	Resume resumeSpec

	// ACPResume is the resume route of a host whose steerable transport is
	// the client's (SPEC-044 CDT-760 AC1): the resume rides the same launch
	// argv the start rides, so the argv and the handshake frames come from
	// one transport and the incident shape — a headless `-p` resume argv
	// under the ACP handshake — is not constructible. nil is the headless
	// hosts: Claude Code and omp open their session on their own transport.
	ACPResume *acpResume

	// SteerFrame encodes one correction into the host's control-message
	// wire format. The message is untrusted text: it travels as data inside
	// the frame (AGENTS.md § Code Conventions), and the node agent delivers
	// the frame at the next step boundary — never mid-turn.
	SteerFrame func(sessionID, message string, seq int) string

	// SteerFrameNeedsSession is the frameNeedsSession premise rule made data
	// (SPEC-044 CDT-695 AC2/AC3): true when the host's steer frame names the
	// session it addresses, so a frame built with no session id is
	// unaddressable. A caller keys its refusal off this value, never off a
	// hardcoded host list.
	SteerFrameNeedsSession bool

	// PremiseFrame encodes the work premise into the host's first-turn wire
	// frame (SPEC-044 CDT-665). It answers ok=false when the frame cannot
	// render yet: the ACP transport names the session in the frame, so a
	// Grok premise waits for the captured session id (probe P-GK-ACP-1).
	// nil is the matrix refusal — mini-swe, the host with no steerable
	// route.
	PremiseFrame func(sessionID, premise string, seq int) (frame string, ok bool)

	// HandshakeFrames encodes the client half of the host's session
	// transport (SPEC-044 CDT-679): the frames the node agent writes on the
	// child's stdin, in order, before the host answers anything. cwd is the
	// working directory the child inherited at spawn. nil means the host
	// opens its session on its own transport — Claude Code, omp, and
	// mini-swe name no handshake.
	HandshakeFrames func(cwd string) []string

	// LaunchFrames are written once at spawn to open or name the session.
	// Unlike HandshakeFrames they carry no handshake journal or halt contract.
	LaunchFrames func() []string

	// SessionTextFromLine extracts the session's visible text out of one
	// output line — the host's streaming-text frame, the matrix (b) row's
	// source. A chunk is a token, so the capture joins the pieces back into
	// lines (CDT-690 AC2). nil means the host's stream carries no framing to
	// decode: its lines are the session's text.
	SessionTextFromLine func(line string) string

	// SessionTailPending includes the unfinished text line on hosts whose
	// deltas do not carry a newline (omp 19.8.14).
	SessionTailPending bool

	// TurnEndFromLine extracts the ended turn out of one output line
	// (SPEC-044 CDT-812 AC1c): true for the frame the host streams when the
	// session's turn ends. nil means the host names no turn-end frame, and
	// the capture reports none — the shipped close leg stays silent for that
	// host, the CDT-671 capture-less fail-closed shape.
	TurnEndFromLine func(line string) bool

	// ToolBoundaryFromLine extracts the tool boundary out of one output line
	// (SPEC-044 CDT-828 AC1): true for the frame that names a tool the session
	// is taking, the one mid-turn boundary the client can read off the stream.
	// nil means the host names no tool frame: the correction queue has no
	// boundary to wait for on that transport, and the write stays the delivery
	// the host's probe proved (P-CC-C, P-OMP-C-C).
	ToolBoundaryFromLine func(line string) bool

	// PermissionRequestFromLine decodes one tool-call permission request out
	// of an output line (SPEC-044 ### CDT-854 AC2): the request id, the tool
	// the session asks to run, and ok. nil means the host asks its client no
	// permission — Claude Code, omp, and mini-swe stream their tool frames as
	// observations and gate nothing on an answer, so there is nothing to
	// refuse on their transports.
	PermissionRequestFromLine func(line string) (requestID int, tool string, ok bool)

	// PermissionRefusalFrame encodes the client's refusal of one permission
	// request — the cancelled outcome, the answer that stops the tool call
	// (SPEC-044 ### CDT-854 AC2). It pairs with PermissionRequestFromLine: a
	// host that asks nothing refuses nothing.
	PermissionRefusalFrame func(requestID int) string

	// TurnCancelFrame encodes the client's cancel of the session's running turn
	// (SPEC-044 ### CDT-854 AC2): the stop leg for the host that asks nothing
	// because it auto-approves every tool call, so the stream carries no ask to
	// refuse. Grok honors it — probe P-GK-ACP-5 (grok 1.0.106, probed
	// 2026-12-17, testdata/grok-acp-halt-stop-frames.jsonl): the frame lands
	// mid-turn, the in-flight `session/prompt` answers `stopReason:
	// "cancelled"`, and the session's NEXT tool call is never issued, where the
	// control (the same prompt, no cancel) runs both calls and answers
	// `stopReason: "end_turn"`. A nil frame means the transport names no
	// cancel, and the halt's stop leg writes nothing there.
	TurnCancelFrame func(sessionID string) string

	// TurnCancelFrameNeedsSession is the frameNeedsSession rule applied to the
	// halt's stop frame (SPEC-044 ### CDT-854 AC2, ### CDT-882 AC2): true when
	// the cancel frame names the session it addresses, so a frame built with no
	// captured session id is unaddressable and the stop leg writes nothing.
	// Grok's `session/cancel` carries params.sessionId — true. Claude Code's
	// stream-json `control_request` and omp's RPC `abort` address the session
	// the transport already carries and name no id — false, and the stop leg
	// does not wait on a session id those streams never answer (probe
	// P-OMP-HALT-1: the omp RPC stream answers no session frame at all).
	TurnCancelFrameNeedsSession bool

	// AskRequestFromLine decodes one `ask_user_question` request the host asks
	// its client (SPEC-059 ### CDT-883 AC1): the question the session posed, the
	// request id its answer must echo, and the tool call and session it binds
	// to. nil means the host asks its client no question — Claude Code, omp, and
	// mini-swe stream their tool frames as observations and wait on no answer,
	// so there is nothing to park on their transports.
	AskRequestFromLine func(line string) (acpwire.AskRequest, bool)

	// AskResolvedFromLine decodes the host's witness that an interaction it
	// asked for is resolved (SPEC-059 ### CDT-883 AC2): the tool call it names.
	// It is the reading the answer's pair closes on — the host's own witness that
	// it took the operator's answer, never the client's write.
	AskResolvedFromLine func(line string) (toolCallID string, ok bool)

	// AskAnswerFrame encodes the operator's answer to one parked ask — the
	// accepted-answer response of the ask's own request id (SPEC-059 ### CDT-883
	// AC2). It pairs with AskRequestFromLine and answers nothing without the
	// operator: a blank answer writes no frame, because a run that picks its own
	// option is the CDT-854 class of bug (AC3).
	AskAnswerFrame func(ask acpwire.AskRequest, answer string) (string, bool)

	// MCPInitFromLine decodes the frame that names the host's MCP init as
	// completed (SPEC-044 ### CDT-884 AC2, probe P-GK-PREMISE) — the moment the
	// first premise prompt waits for. nil means the host streams no such frame:
	// Claude Code, omp, and mini-swe name none, so their premise write keeps the
	// CDT-665 write-side closure (AC8's fail-open).
	MCPInitFromLine func(line string) bool

	// TurnBeginFromLine decodes the turn-begin witness (SPEC-044 ### CDT-884
	// AC1/AC4): the frame the host streams once a real model turn is running, the
	// reading an `agent.premise` outcome closes `delivered: true` on. nil is the
	// fail-open shape — for that host the frame write is the delivery its probe
	// proved (CDT-665, CDT-828), and the premise names no witness to wait for.
	TurnBeginFromLine func(line string) bool

	// TurnActiveFromLine closes the previous idle reading when a new turn starts
	// without becoming a premise-delivery witness.
	TurnActiveFromLine func(line string) bool

	// SteerWitnessFromLine decodes the session's echo of a prompt (SPEC-057
	// ### CDT-888 AC1(a)): the text of a live, non-replayed
	// `session/update`/`user_message_chunk`, the frame that witnesses a written
	// steer frame the host's prompt answer never reached. nil is the fail-open
	// shape — that host streams no echo of user input, so a written correction
	// keeps the answer-channel closure CDT-828 shipped.
	SteerWitnessFromLine func(line string) (string, bool)
}

// The ACP request ids of the client handshake, pinned to the recorded probe
// transcript (P-GK-ACP-1): initialize answers id 0, session/new answers id 1.
// The capture reads the session/new answer — and its error — by that id.
const (
	acpInitializeRequestID = 0
	acpSessionNewRequestID = 1

	// acpSessionLoadRequestID is the request id of the resume handshake's
	// load frame (SPEC-044 CDT-760, probe P-GK-ACP-4). The load frame takes
	// the place of `session/new` in the handshake, but it is a request of its
	// own: JSON-RPC ids are client-chosen and the host's answers echo the id
	// the client sent — P-GK-ACP-1 answered initialize id 0 and session/new
	// id 1, and the recorded P-GK-ACP-4 load frame sent id 1 and its answer
	// echoed id 1. The load route names its own id so the capture reads a
	// refused load as the load frame's refusal, never as a session/new one
	// (SPEC-044 CDT-807 AC1).
	acpSessionLoadRequestID = 2
)

// acpSessionFrame is the session frame of one client-opened transport: the
// method the host answers and the request id the route sends it with. The
// start's `session/new` and the resume's `session/load` are two frames with
// two ids (SPEC-044 CDT-807 AC1), so a spawn names the frame its handshake
// writes and the capture reads that frame's answer — and its refusal — by
// that id.
type acpSessionFrame struct {
	method string
	id     int
}

var (
	// acpNewSessionFrame is the start's session frame (probe P-GK-ACP-1). Its
	// method is acpwire's, so the frame this route sends and the route name
	// every consumer quotes are one string (SPEC-003 copy-extract).
	acpNewSessionFrame = acpSessionFrame{method: acpwire.SessionNewFrame, id: acpSessionNewRequestID}
	// acpLoadSessionFrame is the session frame of the resume's load route
	// (probe P-GK-ACP-4).
	acpLoadSessionFrame = acpSessionFrame{method: acpwire.SessionLoadFrame, id: acpSessionLoadRequestID}
)

// resumeSpec is the AC-4 named resume invocation of one host: a distinct
// headless invocation, not the steerable launch. The resume flags live on
// the headless route the matrix names — `grok agent stdio` accepts no
// resume flags (`grok agent stdio --help`: only --debug, --debug-file,
// --leader-socket, -h), so appending them to the steerable launch would die
// at argv parse (CDT-648 review B1).
type resumeSpec struct {
	// Command is the host CLI of the resume invocation.
	Command string
	// ByID resumes one captured session id: the matrix AC-4 flag plus the
	// headless output mode that carries the session id.
	ByID func(id string) []string
	// Continue resumes the newest session in the working directory; nil
	// when the host's matrix row names no steerable continue path.
	Continue []string
	// Fork resumes into a new session id; nil when the host names no fork
	// path, and nil for Grok, whose resume rides the ACP transport
	// (SPEC-044 CDT-760 AC1: the ACP transport names no fork-resume).
	Fork func(id string) []string
}

// acpResume is the resume route of a host whose steerable transport is the
// client's (SPEC-044 CDT-760 AC1). The route names no argv: the resume spawns
// the host's launch argv, so the frames it writes are the frames that argv
// answers.
type acpResume struct {
	// LoadHandshake renders the handshake that loads one captured session
	// id. The AC3 probe record decides whether the route writes it
	// (ACPLoadConfirmed); nil when the host's transport names no load method.
	LoadHandshake func(sessionID string) func(cwd string) []string

	// LoadedSessionID is the session-id source of the load transport — the
	// frame the load route answers (SPEC-044 CDT-760 AC2).
	LoadedSessionID func(line string) string
}

// resumeSpawn is one resolved resume: the command, the argv, the client
// handshake, and the session-id source — all of ONE transport (SPEC-044
// CDT-760 AC1). resumeSpawnOf is the only builder, and each route it returns
// takes every field from one host transport, so no caller can pair a headless
// argv with the ACP frames.
type resumeSpawn struct {
	Command string
	Args    []string

	// Handshake is the client half of the transport the argv starts; nil on
	// a host that opens its session on its own transport.
	Handshake func(cwd string) []string

	// SessionIDFromLine is the session-id source of the frame this route's
	// transport answers.
	SessionIDFromLine func(line string) string

	// SessionFrame names the session frame this route's handshake writes and
	// the id it carries (SPEC-044 CDT-807 AC1): the capture of this spawn
	// reads that frame's refusal by that id. A route on the host's own
	// transport writes no handshake and names the start's frame.
	SessionFrame acpSessionFrame
}

// loadsSession reports whether this route loads a captured session back over the
// transport. It is the route the continue prompt of SPEC-054 AC8 rides: the
// session that comes back is the one whose in-flight work the unload ended.
func (s resumeSpawn) loadsSession() bool {
	return s.SessionFrame.method == acpLoadSessionFrame.method
}

// resumeSpawnOf resolves one resume request into one spawn, given the host's
// recorded ACP load verdict. The matrix gates the route before this runs
// (Adapter.Resume); every refusal it can name lands here, before the node
// agent sees the spawn.
//
// The verdict travels as this argument (SPEC-044 CDT-807 AC4): Adapter.Resume
// reads the recorded matrix record and hands it in, so the route reads no
// package state of its own and a caller can resolve a route under any record.
//
// A host with an ACPResume route re-spawns its launch argv and writes the
// handshake of that transport: `session/load` with the captured id when the
// AC3 probe record confirms the method, the start's `session/new` handshake
// when it does not — the AC1 fallback, whose first prompt is the run's
// premise row (CDT-665 M16). A host with no ACP route rides the AC-4 named
// headless invocation and writes no frames.
func resumeSpawnOf(req ResumeRequest, load ACPProbe) (resumeSpawn, error) {
	sp, err := specOf(req.Host)
	if err != nil {
		return resumeSpawn{}, err
	}
	if sp.ACPResume != nil {
		return acpResumeSpawn(req, sp, load)
	}
	rs := sp.Resume
	switch {
	case req.Continue && rs.Continue != nil:
		return headlessResumeSpawn(sp, append([]string(nil), rs.Continue...)), nil
	case req.Continue:
		return resumeSpawn{}, refusalOf(req.Host, CapResume,
			fmt.Sprintf("%s names no steerable continue-resume invocation; the AC-4 row names "+
				"the flag only parenthetically on its interactive route", req.Host))
	case req.Fork && rs.Fork != nil:
		if req.SessionID == "" {
			return resumeSpawn{}, ErrNoSessionID
		}
		return headlessResumeSpawn(sp, rs.Fork(req.SessionID)), nil
	case req.Fork:
		return resumeSpawn{}, refusalOf(req.Host, CapResume,
			fmt.Sprintf("%s names no fork-resume path in the matrix", req.Host))
	default:
		if req.SessionID == "" {
			return resumeSpawn{}, ErrNoSessionID
		}
		if rs.ByID == nil {
			// Fail closed: a host with no headless resume argv never gets
			// one synthesized here — that is the mixed-transport shape.
			return resumeSpawn{}, refusalOf(req.Host, CapResume,
				fmt.Sprintf("%s names no headless resume invocation: its resume rides "+
					"the transport its steerable launch rides (SPEC-044 CDT-760)", req.Host))
		}
		return headlessResumeSpawn(sp, rs.ByID(req.SessionID)), nil
	}
}

// headlessResumeSpawn is one resolved spawn on a host's own transport: the
// AC-4 argv, no client handshake, and the host's start-time session-id
// source — the frame that route prints its session id on.
func headlessResumeSpawn(sp spec, args []string) resumeSpawn {
	return resumeSpawn{Command: sp.Resume.Command, Args: args,
		SessionIDFromLine: sp.SessionIDFromLine,
		// No client handshake rides this route, so no frame of its own is
		// sent; naming the start's frame keeps the capture's reading defined.
		SessionFrame: acpNewSessionFrame}
}

// acpResumeSpawn is one resolved spawn on the client-opened transport
// (SPEC-044 CDT-760 AC1/AC3): the launch argv, so the argv and the handshake
// agree by construction. The load verdict `load` is the caller's record
// (SPEC-044 CDT-807 AC4) — this builder reads no package state.
func acpResumeSpawn(req ResumeRequest, sp spec, load ACPProbe) (resumeSpawn, error) {
	switch {
	case req.Continue:
		return resumeSpawn{}, refusalOf(req.Host, CapResume,
			"the ACP transport names no continue-resume: the resume loads one captured "+
				"session id (SPEC-044 CDT-760 AC1)")
	case req.Fork:
		return resumeSpawn{}, refusalOf(req.Host, CapResume,
			"the ACP transport names no fork-resume: the resume loads one captured "+
				"session id (SPEC-044 CDT-760 AC1)")
	}
	if req.SessionID == "" {
		return resumeSpawn{}, ErrNoSessionID
	}
	args := append([]string(nil), sp.LaunchArgs...)
	if _, _, confirmed := ACPLoadConfirmed(load); confirmed &&
		sp.ACPResume.LoadHandshake != nil {
		return resumeSpawn{Command: sp.LaunchCommand, Args: args,
			Handshake:         sp.ACPResume.LoadHandshake(req.SessionID),
			SessionIDFromLine: sp.ACPResume.LoadedSessionID,
			// The route writes session/load under its own request id, and its
			// capture reads that frame's refusal by that id (CDT-807 AC1).
			SessionFrame: acpLoadSessionFrame}, nil
	}
	// The AC1 fallback: no confirmed load method, so the resume opens a new
	// ACP session with the start's handshake and the run's premise row is
	// that session's first prompt. An assumed handshake is never the answer.
	return resumeSpawn{Command: sp.LaunchCommand, Args: args,
		Handshake:         handshakeFramesOf(req.Host),
		SessionIDFromLine: sp.SessionIDFromLine,
		SessionFrame:      acpNewSessionFrame}, nil
}

// omniJSON builds one compact JSON object from ordered key/value pairs. A
// value that is already JSON (json.RawMessage) is embedded verbatim. The
// steer encoders use it so untrusted text never reaches a shell or a command
// line — it is marshalled as data or not at all.
func omniJSON(pairs ...any) string {
	var b strings.Builder
	b.WriteByte('{')
	for i := 0; i < len(pairs); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(pairs[i])
		b.Write(k)
		b.WriteByte(':')
		switch v := pairs[i+1].(type) {
		case json.RawMessage:
			b.Write(v)
		case []any:
			inner := make([]string, 0, len(v))
			for _, e := range v {
				inner = append(inner, encodeValue(e))
			}
			b.WriteByte('[')
			b.WriteString(strings.Join(inner, ","))
			b.WriteByte(']')
		default:
			b.WriteString(encodeValue(v))
		}
	}
	b.WriteByte('}')
	return b.String()
}

// encodeValue marshals one JSON value, passing pre-encoded JSON through.
func encodeValue(v any) string {
	if raw, ok := v.(json.RawMessage); ok {
		return string(raw)
	}
	out, _ := json.Marshal(v)
	return string(out)
}

// streamJSONUserFrame is Claude Code's stdin frame on the stream-json route:
// a user message, absorbed at the next step boundary as a correction
// (P-CC-C) and read as the prompt as the session's first turn (CDT-665). The
// frame names no session.
func streamJSONUserFrame(_, message string, _ int) string {
	return omniJSON("type", "user", "message", json.RawMessage(omniJSON(
		"role", "user",
		"content", []any{json.RawMessage(omniJSON("type", "text", "text", message))})))
}

// grokPromptFrame is Grok's ACP session/prompt frame (JSON-RPC): the second
// prompt merges into the running turn (P-GK-CTR-3c) and the first prompt
// opens the session (CDT-665). The transport names the session in the frame,
// and the id arrives in the session/new response (probe P-GK-ACP-1), so the
// premise rides the tick that captures it.
func grokPromptFrame(sessionID, message string, seq int) string {
	return omniJSON(
		"jsonrpc", "2.0",
		"id", seq,
		"method", "session/prompt",
		"params", json.RawMessage(omniJSON(
			"sessionId", sessionID,
			"prompt", []any{json.RawMessage(omniJSON("type", "text", "text", message))})))
}

// EnvGrokSkillNamespace names the plugin namespace the premise's leading slash
// command is qualified with (SPEC-044 ### CDT-884 AC7). "none" leaves the command
// bare; any other value is the namespace, verbatim. Unset, the namespace is
// resolved from what the host has installed (grokSkillNamespace).
const EnvGrokSkillNamespace = "DEVTEAM_GROK_SKILL_NAMESPACE"

// grokSkillNamespaces is the preference order of the plugin channels, and
// grokSkillCommands the plugin slash commands the control plane routes as a
// premise. Only these words are qualified: a host command (`/help`, `/compact`,
// any word that names no dev-team skill) travels untouched, and qualifying it
// would be a rewrite the CLI never asked for.
var (
	grokSkillNamespaces = []string{"dev-team-edge", "dev-team"}
	grokSkillCommands   = map[string]bool{
		"orchestrate": true, "kickoff": true, "epic": true, "debug": true,
		"brainstorm": true,
	}
)

// grokSkillNamespace resolves the namespace the premise's slash command is
// qualified with (SPEC-044 ### CDT-884 AC7). The CLI resolves a bare slash word
// across every installed plugin, and with the plugin installed on two channels
// the word is ambiguous: the probe's bare `/orchestrate …` prompt was answered
// locally, in 329 ms, by `/orchestrate names more than one skill; run
// /dev-team-edge:orchestrate or /dev-team:orchestrate.` with no model turn at all
// (recorded: testdata/grok-acp-premise-slash-hint-frames.jsonl), before
// `mcp_init_completed` and after it alike. The namespaced word names one skill:
// the probe's same prompt sent as `/dev-team-edge:orchestrate …` started turn 0
// (recorded: testdata/grok-acp-premise-frames.jsonl, with `turn_started`
// `turn_number: 0` 1.0 s after `mcp_init_completed` in the host's events.jsonl).
//
// $DEVTEAM_GROK_SKILL_NAMESPACE wins. Otherwise the first channel the host has
// installed wins, edge first (the channel the control plane's runs ride — AGENTS.md
// § Pre-release arc scheme). A host with neither installed gets "" and the bare
// command: a namespace the CLI does not know is a prompt that resolves to nothing,
// which is worse than the ambiguity it cures.
func grokSkillNamespace() string {
	if v := strings.TrimSpace(os.Getenv(EnvGrokSkillNamespace)); v != "" {
		if v == "none" {
			return ""
		}
		return v
	}
	installed := installedSkillNamespaces()
	for _, name := range grokSkillNamespaces {
		if installed[name] {
			return name
		}
	}
	return ""
}

// installedSkillNamespaces names the plugin namespaces this user's host has,
// read from the two install registries: the Grok install registry's plugins keys
// (~/.grok/installed-plugins/registry.json) and the Claude plugin-cache channel
// directories (~/.claude/plugins/cache/cold-dark-void/<ns>). A missing file, an
// unreadable home, and a body that is not the recorded shape all answer the
// namespaces the readable sources named — the resolution never fails a prompt.
func installedSkillNamespaces() map[string]bool {
	out := map[string]bool{}
	home, err := os.UserHomeDir()
	if err != nil {
		return out
	}
	var reg struct {
		Repos map[string]struct {
			Plugins map[string]json.RawMessage `json:"plugins"`
		} `json:"repos"`
	}
	if raw, err := os.ReadFile(filepath.Join(home,
		filepath.FromSlash(".grok/installed-plugins/registry.json"))); err == nil &&
		json.Unmarshal(raw, &reg) == nil {
		for _, repo := range reg.Repos {
			for ns := range repo.Plugins {
				out[ns] = true
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join(home,
		filepath.FromSlash(".claude/plugins/cache/cold-dark-void"))); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				out[e.Name()] = true
			}
		}
	}
	return out
}

// grokPremisePrompt renders a run's premise onto the prompt form the probe pins
// (SPEC-044 ### CDT-884 AC7): a premise that opens with a plugin slash command in
// its bare form gets the resolved namespace, so the CLI resolves it to the one
// skill and starts a model turn instead of answering it locally. The premise text
// itself travels whole — only the command word is qualified. A premise opening
// with any other text, one whose word is a host command (not a dev-team skill),
// one already namespaced, and every premise on a host that resolves no namespace
// travel untouched.
func grokPremisePrompt(premise, namespace string) string {
	if namespace == "" || !strings.HasPrefix(premise, "/") {
		return premise
	}
	word := premise[1:]
	if i := strings.IndexAny(word, " \t\r\n"); i >= 0 {
		word = word[:i]
	}
	if !grokSkillCommands[word] {
		return premise
	}
	return "/" + namespace + ":" + premise[1:]
}

// grokPremiseFrame is the premise's first-turn frame: the ACP prompt frame
// carrying the probe-pinned prompt form (Agent.deliverPrompt writes frames the
// host's spec renders, so the form lives here and not in the agent).
func grokPremiseFrame(sessionID, premise string, seq int) string {
	return grokPromptFrame(sessionID, grokPremisePrompt(premise, grokSkillNamespace()), seq)
}

// grokHandshakeFrames is the client half of Grok's ACP transport (SPEC-044
// CDT-679 AC1, probe P-GK-ACP-1): `initialize`, `notifications/initialized`,
// and `session/new` naming the working directory. The agent answers nothing
// before them, so a spawn that writes no handshake idles forever.
//
// The client capabilities are the P-GK-CTR-3c adapter constraint:
// `terminal: false`. With terminal capability the agent issues `terminal/*`
// client requests the node agent never answers, and the turn stalls
// (P-GK-CTR-3b, the recorded failed variant); the `fs` cells are the probe's
// — the node agent answers no client request at all.
func grokHandshakeFrames(cwd string) []string {
	return append(acpInitializeFrames(),
		omniJSON("jsonrpc", "2.0", "id", acpSessionNewRequestID, "method", acpwire.SessionNewFrame,
			"params", json.RawMessage(omniJSON("cwd", cwd, "mcpServers", []any{}))))
}

// acpInitializeFrames is the half of Grok's ACP handshake that every spawn
// writes before its session frame — the start's `session/new` and the resume's
// `session/load` alike open the session behind this pair, so the two routes
// share the bytes the host requires and cannot drift apart.
func acpInitializeFrames() []string {
	return []string{
		omniJSON("jsonrpc", "2.0", "id", acpInitializeRequestID, "method", "initialize",
			"params", json.RawMessage(omniJSON(
				"protocolVersion", 1,
				"clientCapabilities", json.RawMessage(omniJSON(
					"terminal", false,
					"fs", json.RawMessage(omniJSON(
						"readTextFile", false, "writeTextFile", false))))))),
		omniJSON("jsonrpc", "2.0", "method", "notifications/initialized"),
	}
}

// grokLoadHandshakeFrames is the resume half of Grok's ACP transport (SPEC-044
// CDT-760 AC1, probe P-GK-ACP-4, grok 1.0.106, probed 2026-12-11): the
// initialize pair, then the `session/load` request that re-opens one captured
// session in the cwd the child inherited. The probe sent these three frames to
// a session whose process was dead and the agent answered the load with a
// result (no JSON-RPC error) that names the session at
// `result._meta.sessionId`; the initialize result advertises the method as
// `agentCapabilities.loadSession: true`.
//
// The loaded session idles until its next `session/prompt` — the steer route —
// so a resume that lands here is steerable, and a run whose premise row is
// still pending gets that row as this session's first prompt (CDT-665 M16).
//
// The route sends the load frame under its own request id, not the id the probe
// happened to choose: the answer echoes the client's id, so the id is the
// client's to pick, and the client picks one distinct from `session/new`'s so
// each route reads its own refusal (SPEC-044 CDT-807 AC1).
func grokLoadHandshakeFrames(sessionID string) func(cwd string) []string {
	return func(cwd string) []string {
		return append(acpInitializeFrames(),
			omniJSON("jsonrpc", "2.0", "id", acpSessionLoadRequestID, "method", acpwire.SessionLoadFrame,
				"params", json.RawMessage(omniJSON(
					"sessionId", sessionID,
					"cwd", cwd,
					"mcpServers", []any{}))))
	}
}

// ompSteerFrame is omp's RPC steer command (P-OMP-C-C): it enters the
// steering queue and is delivered at the step boundary. The command names no
// session.
func ompSteerFrame(_, message string, _ int) string {
	return omniJSON("type", "steer", "message", message)
}

// ompPromptFrame is omp's first-turn RPC command (P-OMP-CDT-952-1, omp/19.8.14,
// probed 2026-12-27). Corrections keep ompSteerFrame.
func ompPromptFrame(_, message string, _ int) string {
	return omniJSON("type", "prompt", "message", message)
}

// ompLaunchFrames names the RPC session without starting a turn. The response
// carries data.sessionId; ready carries no id.
func ompLaunchFrames() []string {
	return []string{omniJSON("id", 1, "type", "get_state")}
}

// ContentTextBlocks is the plane's one content-block decoder: it reads the session
// text out of one content value of the shapes the hosts write — a plain string, a
// single content block ({"type":"text","text":"…"}), an array of such blocks, or
// nothing at all. A non-text block (a tool call, an image, a thought) carries no
// session text and contributes nothing, and a value in none of these shapes answers
// nothing. The blocks answer separately so a reader that needs each block's own
// line breaks — the chief's transcript read (SPEC-044 ### CDT-859 AC3b) — keeps
// them; the capture's reading joins them (contentText).
func ContentTextBlocks(raw json.RawMessage) []string {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []string{text}
	}
	var block struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &block) == nil {
		if block.Type == "text" {
			return []string{block.Text}
		}
		return nil
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	out := make([]string, 0, len(blocks))
	for _, blk := range blocks {
		if blk.Type == "text" {
			out = append(out, blk.Text)
		}
	}
	return out
}

// contentText is the capture's reading of one content value: the decoded text
// blocks joined with nothing between them, because the frame's chunks are tokens
// of one reply (CDT-690). The shapes are ContentTextBlocks' — the decoder the
// chief's transcript read shares, so the plane decodes a content value once.
func contentText(raw json.RawMessage) string {
	return strings.Join(ContentTextBlocks(raw), "")
}

// acpMessageText is Grok's session-text source on the ACP transport (matrix (b):
// `grok agent stdio` streams session/update, and the Steer probe record shows
// the reply arriving as agent_message_chunk pieces — "STEP" + "-" + "DONE").
// The text of one chunk is a token, so the capture joins the chunks back into
// lines. A tool_call update, a thought chunk, and any frame that is not an
// agent-message chunk carry no session text: the banner the plugin prints is
// the assistant's reply, never a tool transcript.
//
// A frame the host marks replay carries no session text either
// (params._meta.isReplay: true, the marker the P-GK-ACP-4 load probe recorded):
// during a `session/load` the host replays the captured session, and the text
// of the stint that already ran is not this run's text — a resumed run's
// banner tail carries only the resumed stint's own lines, so a replayed banner
// can never complete it (SPEC-044 CDT-807 AC2). The suppression rides the
// host's marker, never a window of time: a mid-work takeover whose premise
// pair is closed lands no first prompt, and its live text is live from the
// first frame.
func acpMessageText(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return ""
	}
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Update struct {
				SessionUpdate string          `json:"sessionUpdate"`
				Content       json.RawMessage `json:"content"`
			} `json:"update"`
			Meta struct {
				IsReplay bool `json:"isReplay"`
			} `json:"_meta"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return ""
	}
	if frame.Method != "session/update" ||
		frame.Params.Update.SessionUpdate != "agent_message_chunk" ||
		frame.Params.Meta.IsReplay {
		return ""
	}
	return contentText(frame.Params.Update.Content)
}

// acpPermissionRequest is Grok's tool-call permission request on the ACP
// transport (SPEC-044 ### CDT-854 AC2): the JSON-RPC request `session/request_
// permission` that asks the client to allow one tool call. It is the one frame
// on this transport whose answer decides whether a tool runs — the client caps
// of this adapter (terminal:false, fs:false) close the other client requests,
// so this is the halt's stop point. The frame's id is the request id the answer
// must echo; the tool name is `params.toolCall.title`, the human-readable name
// of the call.
//
// A notification (no id), a response, and every other method answer ok=false.
// An id of 0 is a real ask: this client sends its own `initialize` as id 0
// (acpInitializeRequestID), so JSON-RPC id 0 is legal and the capture keys the
// unanswered state on a flag, never on the id (CDT-854 review 2).
func acpPermissionRequest(line string) (int, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return 0, "", false
	}
	var frame struct {
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Params struct {
			ToolCall struct {
				Title string `json:"title"`
			} `json:"toolCall"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return 0, "", false
	}
	if frame.Method != "session/request_permission" || frame.ID == nil || *frame.ID < 0 {
		return 0, "", false
	}
	return *frame.ID, frame.Params.ToolCall.Title, true
}

// acpPermissionRefusalFrame is the client's refusal of one ACP permission
// request: the `cancelled` outcome, the answer that leaves the tool call
// unrun (SPEC-044 ### CDT-854 AC2). It answers the request's own id, which is
// how the agent binds one refusal to one tool call.
func acpPermissionRefusalFrame(requestID int) string {
	return omniJSON(
		"jsonrpc", "2.0",
		"id", requestID,
		"result", json.RawMessage(omniJSON(
			"outcome", json.RawMessage(omniJSON("outcome", "cancelled")))))
}

// acpTurnCancelFrame is the client's cancel of one ACP session's running turn
// (SPEC-044 ### CDT-854 AC2, probe P-GK-ACP-5): a notification, so it carries
// no id, and it names the session the turn belongs to. The agent answers the
// in-flight `session/prompt` with `stopReason: "cancelled"` and issues no
// further tool call, which is the halt's stop on the auto-approving transport.
func acpTurnCancelFrame(sessionID string) string {
	return omniJSON(
		"jsonrpc", "2.0",
		"method", "session/cancel",
		"params", json.RawMessage(omniJSON("sessionId", sessionID)))
}

// acpAskAnswerFrame is the client's answer to one parked `ask_user_question`
// (SPEC-059 ### CDT-883 AC2, probe P-GK-ASK-2, recorded in
// testdata/grok-acp-ask-frames.jsonl): the JSON-RPC response to the ask's own
// request id, carrying the `accepted` outcome and the operator's answer keyed by
// each question's text. The frame answers the request the agent is blocked on,
// so the answer is that tool call's result on the SAME session — the probe shows
// the tool returning `User has answered your questions: "<question>"="<answer>"`
// and the session continuing its turn (`stopReason: "end_turn"`). It is not a
// `session/prompt`: a prompt is a new turn, never the result the blocked call
// waits for.
//
// The operator's text answers every question of the parked ask — the tool's own
// answer form is a map keyed by question, and the probe recorded one question per
// ask. It is carried verbatim: an option label the host offered and free typed
// text are both the value, so the host accepts either (the recording pins both).
//
// A blank answer writes nothing: the run never answers its own ask, and no
// accepted frame lands without the operator's ruling (AC3).
func acpAskAnswerFrame(ask acpwire.AskRequest, answer string) (string, bool) {
	text := strings.TrimSpace(answer)
	if text == "" || len(ask.Questions) == 0 {
		return "", false
	}
	answers := make(map[string]string, len(ask.Questions))
	for _, q := range ask.Questions {
		answers[q.Question] = text
	}
	// The host's own bytes carry no HTML escapes, and json.Marshal adds them;
	// the encoder is turned off so an operator's answer reaches the host as
	// written.
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(answers); err != nil {
		return "", false
	}
	raw := json.RawMessage(strings.TrimSuffix(b.String(), "\n"))
	return omniJSON(
		"jsonrpc", "2.0",
		"id", ask.RequestID,
		"result", json.RawMessage(omniJSON(
			"outcome", acpwire.AskOutcomeAccepted,
			"answers", raw))), true
}

// ompTextDelta is omp's session-text source: the delta of one streamed
// text_delta event (matrix (b) P-OMP-C-B: `--mode json` streamed
// {"type":"message_update","assistantMessageEvent":{"type":"text_delta",
// "delta":"PONG"}}; `--mode rpc` carries the same events on its JSONL stream).
// The message_end frame repeats the finished text, so reading only the deltas
// keeps one copy of every line in the tail.
func ompTextDelta(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return ""
	}
	var frame struct {
		Type                  string `json:"type"`
		AssistantMessageEvent struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
		} `json:"assistantMessageEvent"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return ""
	}
	if frame.Type != "message_update" ||
		frame.AssistantMessageEvent.Type != "text_delta" {
		return ""
	}
	return frame.AssistantMessageEvent.Delta
}

// ompSessionID reads the headless session record and the RPC get_state
// response. P-OMP-CDT-952-1 (omp/19.8.14, probed 2026-12-27) recorded no
// session frame on RPC; ready names no id, while the response carries
// data.sessionId. Recorded streams: testdata/omp-rpc-*-19.8.14.jsonl.
func ompSessionID() func(string) string {
	headless := typedSessionID("id", "session", "")
	return func(line string) string {
		if id := headless(line); id != "" {
			return id
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			return ""
		}
		var frame struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Data    struct {
				SessionID string `json:"sessionId"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(trimmed), &frame) != nil ||
			frame.Type != "response" || frame.Command != "get_state" {
			return ""
		}
		return frame.Data.SessionID
	}
}

// streamJSONAssistantText is Claude Code's session-text source on the
// stream-json route (matrix (b) P-CC-B): the text blocks of one assistant
// message event, the same content shape the route's user frame carries
// (matrix § Claude Code AC-1: {"type":"user","message":{"content":[{"type":
// "text","text":"…"}]}}).
func streamJSONAssistantText(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return ""
	}
	var frame struct {
		Type    string `json:"type"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil || frame.Type != "assistant" {
		return ""
	}
	return contentText(frame.Message.Content)
}

// frameIgnoresSession adapts a frame builder whose frame names no session to
// the premise contract: it renders on the first tick.
func frameIgnoresSession(build func(sessionID, message string, seq int) string) func(string, string, int) (string, bool) {
	return func(sessionID, message string, seq int) (string, bool) {
		return build(sessionID, message, seq), true
	}
}

// frameNeedsSession adapts a frame builder that names the session to the
// premise contract: the premise is the session's first turn, so a frame with
// no id to name is not renderable — the node agent retries on the next poll
// tick (SPEC-044 CDT-665 AC1).
func frameNeedsSession(build func(sessionID, message string, seq int) string) func(string, string, int) (string, bool) {
	return func(sessionID, message string, seq int) (string, bool) {
		if sessionID == "" {
			return "", false
		}
		return build(sessionID, message, seq), true
	}
}

// specs is the per-host contract table. Every field cites the matrix row or
// probe that fixes it.
var specs = map[Host]spec{
	// Claude Code 2.1.325 — matrix (b) P-CC-B working invocation; AC-4
	// resume `claude -p --resume <session-id>` with the id from the
	// stream-json system/init event; steer P-CC-C (stream-json user
	// message, absorbed_mid_turn at the next step boundary). The AC-4 row
	// names `-c/--continue` only parenthetically on the interactive route,
	// so no steerable continue invocation is encoded here.
	HostClaudeCode: {
		LaunchCommand: "claude",
		LaunchArgs: []string{
			"-p", "--verbose",
			"--input-format", "stream-json",
			"--output-format", "stream-json",
			"--include-hook-events",
			"--replay-user-messages",
		},
		SessionIDFromLine: typedSessionID("session_id", "system", "init"),
		Resume: resumeSpec{
			Command: "claude",
			ByID:    func(id string) []string { return []string{"-p", "--resume", id} },
		},
		SteerFrame:   streamJSONUserFrame,
		PremiseFrame: frameIgnoresSession(streamJSONUserFrame),
		// streamJSONUserFrame names no session, so a correction needs no id
		// (AC3).
		SteerFrameNeedsSession: false,
		// The stream-json assistant message is the session's printed text —
		// the route the plugin's banner lands in (CDT-690 AC2).
		SessionTextFromLine: streamJSONAssistantText,
		// The `result` event is the session's ended turn, and the assistant
		// message carrying a `tool_use` block is the mid-turn tool boundary
		// (SPEC-044 ### CDT-882 AC1, probe P-CC-HALT-1).
		TurnEndFromLine:      hostwire.StreamJSONTurnEnd,
		ToolBoundaryFromLine: hostwire.StreamJSONToolBoundary,
		// The stream-json `control_request` interrupt is the frame the halt's
		// stop leg writes: probe P-CC-HALT-1 (claude 2.1.352, 2026-12-20) sent
		// it 2 s into the first tool call and the in-flight call returned as
		// stopped, the turn closed `terminal_reason: "aborted_tools"`, and the
		// session's second tool call never ran — where the control recording,
		// same prompt, ran both calls and closed `"completed"`.
		TurnCancelFrame: hostwire.StreamJSONInterruptFrame,
		// The frame addresses the session the stream already is, so the stop
		// leg waits on no id (AC2).
		TurnCancelFrameNeedsSession: false,
	},

	// Grok 1.0.92 / 1.0.106 — ACP transport (`grok agent --always-approve
	// stdio`) is the streaming conversational route the steer probes ran on
	// (P-GK native + P-GK-CTR-3c); the single-turn `-p` route has no mid-run
	// injection surface (matrix (b)). The matrix AC-4 Grok entry is the ACP
	// route (SPEC-044 CDT-760, probe P-GK-ACP-4): the resume re-spawns this
	// same launch argv and its handshake loads the captured session with
	// `session/load`, whose response names the session at
	// `result._meta.sessionId` (`acpLoadedSessionID`). The headless
	// invocation the AC-4 row once named (`grok -p --output-format json
	// --resume <id>`, probe P-GK-CTR-2, with `-c/--continue` and
	// `--fork-session`) is no adapter route: that argv speaks no ACP, so
	// under the client handshake it answered nothing and the takeover of a
	// Grok run halted handshake_failed (the 2026-12-04 incident), it drops
	// `--always-approve`, and a session opened there is not steerable.
	HostGrok: {
		LaunchCommand:     "grok",
		LaunchArgs:        []string{"agent", "--always-approve", "stdio"},
		SessionIDFromLine: acpSessionID(),
		// No headless resume argv: the resume rides ACP, and the refusals
		// that name these absences are what keep the transports apart.
		Resume: resumeSpec{Command: "grok"},
		ACPResume: &acpResume{
			LoadHandshake:   grokLoadHandshakeFrames,
			LoadedSessionID: acpLoadedSessionID(),
		},
		// ACP session/prompt (JSON-RPC) is both frames: the second prompt
		// merges into the running turn (P-GK-CTR-3c) — delivered at the next
		// step boundary, never a separate turn — and the first prompt opens
		// the session (CDT-665). Over the ACP transport the session id
		// arrives in the session/new response frame, which `acpSessionID`
		// reads (CDT-661), so a live ACP session is capture-named and both
		// frames can name it.
		SteerFrame:   grokPromptFrame,
		PremiseFrame: frameNeedsSession(grokPremiseFrame),
		// grokPromptFrame names params.sessionId, so the steer frame addresses
		// one session (AC2).
		SteerFrameNeedsSession: true,
		// ACP is client-driven: these three frames open the session whose
		// id the capture reads and the premise names (CDT-679 AC1).
		HandshakeFrames: grokHandshakeFrames,
		// The agent_message_chunk stream is the session's printed text, the
		// surface the plugin's banner is written on (CDT-690 AC2).
		SessionTextFromLine: acpMessageText,
		// The extension channel's turn_completed frame is the session's ended
		// turn, the signal the shipped close leg reads (CDT-812 AC1c).
		TurnEndFromLine: acpwire.TurnEndFrame,
		// The tool frames of the session/update stream are the session's tool
		// boundary, the mid-turn boundary a queued correction rides
		// (SPEC-044 CDT-828 AC1).
		ToolBoundaryFromLine: acpwire.ToolBoundaryFrame,
		// `session/request_permission` is the one frame on this transport whose
		// answer decides whether a tool runs — the halt's stop point
		// (SPEC-044 ### CDT-854 AC2).
		PermissionRequestFromLine: acpPermissionRequest,
		PermissionRefusalFrame:    acpPermissionRefusalFrame,
		// `grok agent --always-approve stdio` answers every tool call itself
		// (probes P-GK-ACP-5 and P-GK-ASK-1: zero `session/request_permission`
		// frames on the production argv and none without the flag either), so
		// the halt's stop leg on this transport cancels the turn: the frame the
		// probe proved the agent honors mid-turn.
		TurnCancelFrame: acpTurnCancelFrame,
		// `session/cancel` carries params.sessionId, so it addresses one
		// session and the stop leg needs the captured id (SPEC-044 ### CDT-882
		// AC2, mirroring SteerFrameNeedsSession above).
		TurnCancelFrameNeedsSession: true,
		// `ask_user_question` is the one frame on this transport whose answer is
		// a question, not a permission (SPEC-059 ### CDT-883, probe P-GK-ASK-2):
		// the agent asks `_x.ai/ask_user_question` and leaves the tool call open
		// until its client answers, so the ask parks the run as a Needs-you halt
		// and the operator's ruling answers it on the same session.
		AskRequestFromLine:  acpwire.AskRequestFrame,
		AskAnswerFrame:      acpAskAnswerFrame,
		AskResolvedFromLine: acpwire.AskResolvedToolCallID,
		// `_x.ai/mcp_initialized` is the session's MCP init completed — the moment
		// the premise's first prompt waits for (SPEC-044 ### CDT-884 AC2, probe
		// P-GK-PREMISE arm (a)): the read-only sessions show the first prompt
		// answered locally before/around it, and the probe's prompt written once
		// after it started turn 0.
		MCPInitFromLine: acpwire.MCPInitFrame,
		// `session/update` / `session_info_update` is the turn-begin witness the
		// capture can read: the frame the probe's two model turns streamed 2–3 s
		// into the turn and its local slash-command replies streamed never
		// (CDT-884 AC1/AC4/AC7). `turn_started` itself rides only the host's
		// events.jsonl, so it is no witness for this client. It is a side-effect
		// frame — the host streams it because a turn derived a title — and the
		// probe ran no resume, so its re-emission on a resumed/titled session is
		// UNVERIFIED; such a session closes `delivered: false` at the bound.
		TurnBeginFromLine: acpwire.TurnBeginFrame,
		// The same stream's `user_message_chunk` is the session's echo of a
		// prompt: the live, non-replayed frame that witnesses a written
		// correction the prompt response never answered (SPEC-057 ### CDT-888
		// AC1(a)). The recorded `session/load` stream replays the premise under
		// `_meta.isReplay: true`, and that replay names nothing the client
		// wrote after it (probe P-GK-ACP-4).
		SteerWitnessFromLine: acpwire.UserMessageEcho,
	},

	// omp — RPC mode is the steerable route (P-OMP-C-C: the
	// {"type":"steer"} command); AC-4 resume `-r, --resume=<value>` (by id
	// prefix, session path, or picker) or `-c, --continue` for the previous
	// session — one option, one spelling (review B2) — riding the P-OMP-C-A
	// probe invocation `omp -p --mode json -r <id>`; the session id comes
	// from the {"type":"session","id":…} frame.
	HostOmp: {
		LaunchCommand:     "omp",
		LaunchArgs:        []string{"--mode", "rpc"},
		ProbedVersionMin:  "18.7.0",
		ProbedVersionMax:  "19.8.14",
		SessionIDFromLine: ompSessionID(),
		Resume: resumeSpec{
			Command:  "omp",
			ByID:     func(id string) []string { return []string{"-p", "--mode", "json", "-r", id} },
			Continue: []string{"-p", "--mode", "json", "--continue"},
		},
		SteerFrame:   ompSteerFrame,
		PremiseFrame: frameIgnoresSession(ompPromptFrame),
		LaunchFrames: ompLaunchFrames,
		// ompSteerFrame names no session, so a correction needs no id (AC3).
		SteerFrameNeedsSession: false,
		// The streamed text_delta events are the session's printed text on the
		// RPC route the launch rides (CDT-690 AC2). omp 19.8.14 deltas carry no
		// newline, so the unfinished tail is visible before agent_end.
		SessionTextFromLine: ompTextDelta,
		SessionTailPending:  true,
		// `prompt_result` and `agent_end` are terminal turn frames; the
		// `tool_execution_start` event is the mid-turn tool boundary
		// (SPEC-044 ### CDT-882 AC3 and ### CDT-952 AC1).
		TurnEndFromLine:      hostwire.OmpTurnEnd,
		TurnActiveFromLine:   hostwire.OmpTurnBegin,
		ToolBoundaryFromLine: hostwire.OmpToolBoundary,
		// The RPC `abort` command is the frame the halt's stop leg writes:
		// probe P-OMP-HALT-1 (omp/19.8.3, 2026-12-20) sent it 2 s into the
		// first tool call and the in-flight call closed, the host answered
		// `{"command":"abort","success":true}`, the turn closed on
		// `prompt_result` with `status: "aborted"` plus `session_settled`, and
		// the session's second tool call never ran — where the control
		// recording, same prompt, ran both calls and closed `"completed"`.
		TurnCancelFrame: hostwire.OmpAbortFrame,
		// The RPC route answers no session frame at all (probe P-OMP-HALT-1:
		// zero `{"type":"session"}` lines in both recordings), so the stop leg
		// cannot wait on a captured id.
		TurnCancelFrameNeedsSession: false,
	},

	// mini-swe — documentation-only host: no streaming route, no resume
	// flag, no steer mechanism (matrix mini-swe rows; T-06). The adapter
	// refuses every route; the spec exists so the closed host set has one
	// row per host.
	HostMiniSwe: {},
}

// specOf returns the contract of one host. An unknown host is a named error.
func specOf(h Host) (spec, error) {
	if !ValidHost(h) {
		return spec{}, fmt.Errorf("%w: %q is not one of %s", ErrUnknownHost, h, hostList())
	}
	return specs[h], nil
}

// SteerFrameNeedsSession reports whether one host's steer frame names the
// session it addresses (SPEC-044 CDT-695 AC2/AC3). It is the spec-table read
// of the frameNeedsSession premise rule, so a caller — the chief's correction
// path — keys its refusal off the host's contract, never off a hardcoded host
// list. An unknown host answers false: specOf names it as an error and no
// spec exists to read. That is not a licence to steer an unknown host with no
// id — an unknown host cannot steer at all, and Adapter.Steer's route() and
// specOf refusals stay the fail-closed gate.
func SteerFrameNeedsSession(h Host) bool {
	sp, err := specOf(h)
	if err != nil {
		return false
	}
	return sp.SteerFrameNeedsSession
}

// sessionIDField returns a line parser that reads a JSON object and returns
// the string value of the named field. It is the shared shape of the three
// matrix session-id sources: Claude Code's stream-json system/init
// ("session_id"), Grok's headless json result ("sessionId"), and omp's
// session frame ("id"). A line that is not such an object yields "".
func sessionIDField(field string) func(string) string {
	return func(line string) string {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			return ""
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			return ""
		}
		raw, ok := obj[field]
		if !ok {
			return ""
		}
		var id string
		if err := json.Unmarshal(raw, &id); err != nil {
			return ""
		}
		return id
	}
}

// acpSessionID returns the Grok session-id source of both Grok routes: the
// headless json result's top-level "sessionId", and the ACP transport's
// response frame, where the id rides the result object
// (`{"jsonrpc":"2.0","id":…,"result":{"sessionId":"…"}}`).
//
// The ACP half is probe P-GK-ACP-1 (grok 1.0.92, 2026-11-24), reproduced by
// probe P-GK-ACP-2 the same day: the session/new response is the frame that
// names the id, and the initialize response carries none (its result is
// protocolVersion, agentCapabilities, authMethods, and `_meta.agentId` only) —
// so the matcher reads `result.sessionId` from any response frame and needs no
// method-name match. ACP notification frames carry the id as
// `params.sessionId`, and the probe names it in a `session/setup` notification
// (frame 7) before the response answers (frame 17, `id: 1`); reading
// notifications stays out of scope — a frame with an `id` is the answer the
// session is opened by, a notification is progress.
//
// Recorded transcript: testdata/grok-acp-session-frames.jsonl — the probe's
// first four frames (initialize response, two session/setup notifications, the
// session/new response).
func acpSessionID() func(string) string {
	field := sessionIDField("sessionId")
	return func(line string) string {
		if id := field(line); id != "" {
			return id
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			return ""
		}
		var frame map[string]json.RawMessage
		if json.Unmarshal([]byte(trimmed), &frame) != nil {
			return ""
		}
		raw, ok := frame["result"]
		if !ok {
			return ""
		}
		return field(string(raw))
	}
}

// acpLoadedSessionID returns the session-id source of the ACP load transport
// (SPEC-044 CDT-760 AC2, probe P-GK-ACP-4): the `session/load` response names
// the session it re-opened at `result._meta.sessionId`, and its result carries
// no top-level `sessionId` — the shape `acpSessionID` reads, which is why the
// resume route names its own source. As on the start transport, only a frame
// with an `id` answers the session: the replay frames the load streams carry
// `params.sessionId` and stay progress. The base source is kept for a host
// whose load answer does carry result.sessionId.
//
// Recorded transcript: testdata/grok-acp-session-load-frames.jsonl — the
// probe's initialize result, one replayed session/update frame, and the
// session/load response.
func acpLoadedSessionID() func(string) string {
	response := acpSessionID()
	return func(line string) string {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			return ""
		}
		var frame struct {
			ID     *int `json:"id"`
			Result struct {
				Meta struct {
					SessionID string `json:"sessionId"`
				} `json:"_meta"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(trimmed), &frame) == nil && frame.ID != nil &&
			frame.Result.Meta.SessionID != "" {
			return frame.Result.Meta.SessionID
		}
		return response(line)
	}
}

// typedSessionID returns a line parser like sessionIDField but gated on the
// frame type (and subtype when non-empty). It pins the parser to the exact
// frame the matrix names — Claude Code's stream-json system/init event and
// omp's {"type":"session"} frame — so an unrelated "id" field on another
// frame never stands in for the session id.
func typedSessionID(field, typeName, subtype string) func(string) string {
	inner := sessionIDField(field)
	return func(line string) string {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			return ""
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
			return ""
		}
		var t string
		if raw, ok := obj["type"]; ok {
			_ = json.Unmarshal(raw, &t)
		}
		if t != typeName {
			return ""
		}
		if subtype != "" {
			var sub string
			if raw, ok := obj["subtype"]; ok {
				_ = json.Unmarshal(raw, &sub)
			}
			if sub != subtype {
				return ""
			}
		}
		return inner(trimmed)
	}
}

// ompVersionObservation returns the repair observation for an unverified omp
// launch. The closed range is the recorded evidence interval, not a compatibility
// promise: a newer or older host still launches and is named for review.
func ompVersionObservation(sp spec, output string, probeErr error) string {
	if sp.ProbedVersionMin == "" || sp.ProbedVersionMax == "" {
		return ""
	}
	trimmed := strings.TrimSpace(output)
	if probeErr != nil {
		return fmt.Sprintf("omp --version failed: %v (output %q)", probeErr, trimmed)
	}
	version, ok := parseOmpVersion(trimmed)
	if !ok {
		return fmt.Sprintf("omp --version output %q is not omp/x.y.z", trimmed)
	}
	if !ompVersionInRange(version, sp.ProbedVersionMin, sp.ProbedVersionMax) {
		return fmt.Sprintf("omp/%d.%d.%d is outside the probed range %s–%s",
			version[0], version[1], version[2], sp.ProbedVersionMin, sp.ProbedVersionMax)
	}
	return ""
}

func parseOmpVersion(output string) ([3]int, bool) {
	var version [3]int
	parts := strings.Split(output, "/")
	if len(parts) != 2 || parts[0] != "omp" {
		return version, false
	}
	numbers := strings.Split(parts[1], ".")
	if len(numbers) != 3 {
		return version, false
	}
	for i, number := range numbers {
		value, err := strconv.Atoi(number)
		if err != nil || value < 0 {
			return [3]int{}, false
		}
		version[i] = value
	}
	return version, true
}

func ompVersionInRange(version [3]int, min, max string) bool {
	low, ok := parseOmpVersion("omp/" + min)
	if !ok {
		return false
	}
	high, ok := parseOmpVersion("omp/" + max)
	if !ok {
		return false
	}
	for i := 0; i < 3; i++ {
		if version[i] < low[i] {
			return false
		}
		if version[i] > low[i] {
			break
		}
	}
	for i := 0; i < 3; i++ {
		if version[i] > high[i] {
			return false
		}
		if version[i] < high[i] {
			break
		}
	}
	return true
}
