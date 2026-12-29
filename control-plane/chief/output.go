package chief

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

// The bounds of the output tail (SPEC-045 M7): the line bound defaults to 200
// and never exceeds 1000, and the read never carries more than 64 KiB.
const (
	DefaultOutputLines = 200
	MaxOutputLines     = 1000
	OutputByteCap      = 64 << 10
)

// The bounds of the helper-agent read (SPEC-045 ### CDT-836 AC1): the row
// count, the bytes one meta.json may carry, and the clip of the two free-text
// fields. A session's helper count is bounded by the host, not by this reader,
// so the cap keeps one answer inside one page's worth of rows.
const (
	MaxSubagents        = 200
	SubagentMetaByteCap = 1 << 20
	SubagentDescRunes   = 200
	SubagentErrRunes    = 300
)

// OutputTail is one bounded tail of a run's host transcript (SPEC-045 AC3).
// An absent or unreadable transcript is an explicit empty result: Lines is
// empty and Reason names why. It is never an error — the detail view polls
// this read, and a session that has not written its first line is normal.
type OutputTail struct {
	Host string `json:"host"`
	// SessionID is the journaled host session id the tail is read by.
	SessionID string `json:"session_id,omitempty"`
	// Source is the transcript file the tail came from. Empty when there is
	// no file to read.
	Source string `json:"source,omitempty"`
	// Truncated is true when the answer is not the whole transcript: the
	// line bound, the byte cap, or both cut content.
	Truncated bool     `json:"truncated"`
	Lines     []string `json:"lines"`
	Reason    string   `json:"reason,omitempty"`
}

// transcriptRoots locates the host transcript trees: the user's home (where
// every host writes its session state) and the working directory the node's
// host sessions run in (the transcript trees are keyed by it). Package seams:
// the tests point them at a fixture home, and the service reads the real ones.
// grokOutputUpdate is the recorded ACP update frame used to clock a Grok
// transcript record. TimestampUs stays optional: an update without the host's
// microsecond stamp cannot supply a time.
type grokOutputUpdate struct {
	TimestampUs *int64 `json:"timestamp_us"`
	Params      struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			ToolCallID    string `json:"toolCallId"`
			Status        string `json:"status"`
			Content       struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	} `json:"params"`
}

type grokOutputRecord struct {
	Type       string `json:"type"`
	ToolCallID string `json:"tool_call_id"`
	ToolCalls  []struct {
		ID string `json:"id"`
	} `json:"tool_calls"`
	Summary []struct {
		Text string `json:"text"`
	} `json:"summary"`
	Content   json.RawMessage `json:"content"`
	Timestamp json.RawMessage `json:"timestamp"`
}

// readGrokOutputUpdates reads the update stream beside a Grok transcript. The
// file is the host's record, not a clock synthesized by chiefd.
func readGrokOutputUpdates(transcriptPath string) ([]grokOutputUpdate, error) {
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(transcriptPath), sessionUpdatesFile))
	if err != nil {
		return nil, err
	}
	var updates []grokOutputUpdate
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var update grokOutputUpdate
		if jsonUnmarshal([]byte(line), &update) == nil {
			updates = append(updates, update)
		}
	}
	return updates, nil
}

// grokOutputTimestamp applies make-snapshot.py's correlation: tool-call id
// first, then the exact reasoning/assistant text for chunk updates. The last
// matching host update wins, and no timestamp is invented when none matches.
func grokOutputTimestamp(record grokOutputRecord, updates []grokOutputUpdate) string {
	toolID := record.ToolCallID
	if toolID == "" && len(record.ToolCalls) > 0 {
		toolID = record.ToolCalls[0].ID
	}
	wantedText := ""
	if record.Type == "reasoning" && len(record.Summary) > 0 {
		wantedText = record.Summary[0].Text
	} else if record.Type == "assistant" && toolID == "" && len(record.Content) > 0 {
		_ = jsonUnmarshal(record.Content, &wantedText)
	}
	var chosen *grokOutputUpdate
	for i := range updates {
		update := &updates[i]
		params := update.Params.Update
		matched := false
		if toolID != "" && params.ToolCallID == toolID {
			if record.Type == "tool_result" {
				matched = params.SessionUpdate == "tool_call_update" && params.Status == "completed"
			} else {
				matched = params.SessionUpdate == "tool_call"
			}
		} else if wantedText != "" &&
			(params.SessionUpdate == "agent_thought_chunk" || params.SessionUpdate == "agent_message_chunk") &&
			params.Content.Text == wantedText {
			matched = true
		}
		if matched {
			chosen = update
		}
	}
	if chosen == nil || chosen.TimestampUs == nil {
		return ""
	}
	return time.UnixMicro(*chosen.TimestampUs).UTC().Format("2006-01-02T15:04:05.000Z")
}

func stampGrokOutputLine(line string, updates []grokOutputUpdate) string {
	var record grokOutputRecord
	if jsonUnmarshal([]byte(line), &record) != nil || record.Timestamp != nil {
		return line
	}
	stamp := grokOutputTimestamp(record, updates)
	if stamp == "" {
		return line
	}
	trimmed := strings.TrimRight(line, " \t\r\n")
	if !strings.HasSuffix(trimmed, "}") {
		return line
	}
	return trimmed[:len(trimmed)-1] + `,"timestamp":"` + stamp + `"}`
}

func stampGrokOutputLines(transcriptPath string, lines []string) []string {
	updates, err := readGrokOutputUpdates(transcriptPath)
	if err != nil {
		return lines
	}
	for i, line := range lines {
		lines[i] = stampGrokOutputLine(line, updates)
	}
	return lines
}

type transcriptRoots struct {
	home func() (string, error)
	cwd  func() (string, error)
}

var outputRoots = transcriptRoots{home: os.UserHomeDir, cwd: os.Getwd}

// RunOutput reads the tail of one run's host transcript, read-only
// (SPEC-045 M7). The host comes from the run's recorded start argv and the
// session id from its journaled agent.session rows — never from the
// in-memory capture, which a restart loses. lines <= 0 takes
// DefaultOutputLines; the bound never exceeds MaxOutputLines, and the read
// never exceeds OutputByteCap bytes. An unknown run is the typed error; an
// absent transcript is the empty result.
func (c *Chief) RunOutput(ctx context.Context, runID string, lines int) (OutputTail, error) {
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return OutputTail{}, err
	}
	if len(events) == 0 {
		return OutputTail{}, fmt.Errorf("%w: %s", ErrUnknownRun, runID)
	}
	host, _, _ := detailFold(events)
	// The session-id fold is takeover.go's — the newest agent.session row,
	// its outcome payload first and its intent payload after. One extra
	// journal read on a loopback poll is cheaper than a second copy of it.
	sessionID, err := c.takeoverSessionID(ctx, runID)
	if err != nil {
		return OutputTail{}, err
	}

	bound := boundOutputLines(lines)
	if host == "" {
		return emptyTail(host, sessionID,
			"the run's start record names no known host command: there is no transcript layout to read"), nil
	}
	if sessionID == "" {
		return emptyTail(host, sessionID,
			"the journal names no host session id for the run"), nil
	}
	path, reason := transcriptLocate(host, sessionID)
	if path == "" {
		return emptyTail(host, sessionID, reason), nil
	}
	got, truncated, err := tailFile(path, bound)
	if err != nil {
		return emptyTail(host, sessionID,
			fmt.Sprintf("the transcript at %s is unreadable: %v", path, err)), nil
	}
	if host == hostadapter.HostOmp {
		got = decodeOmp(got)
	}
	if host == hostadapter.HostGrok {
		got = stampGrokOutputLines(path, got)
	}
	return OutputTail{
		Host: string(host), SessionID: sessionID, Source: path,
		Truncated: truncated, Lines: got,
	}, nil
}

// decodeOmp renders the assistant text of omp message records. A tail with no
// message records keeps its raw lines for older layouts and partial writes.
func decodeOmp(lines []string) []string {
	out := make([]string, 0, len(lines))
	foundMessage := false
	for _, raw := range lines {
		var record struct {
			Type    string `json:"type"`
			Message struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if jsonUnmarshal([]byte(raw), &record) != nil || record.Type != "message" {
			continue
		}
		foundMessage = true
		if record.Message.Role == "assistant" {
			out = append(out, recordContentLines(record.Message.Content)...)
		}
	}
	if !foundMessage {
		return lines
	}
	return out
}

// boundOutputLines clamps a requested line count to the tail's bounds.
func boundOutputLines(lines int) int {
	if lines <= 0 {
		return DefaultOutputLines
	}
	if lines > MaxOutputLines {
		return MaxOutputLines
	}
	return lines
}

// emptyTail is the explicit empty result of SPEC-045 M7.
func emptyTail(host hostadapter.Host, sessionID, reason string) OutputTail {
	return OutputTail{Host: string(host), SessionID: sessionID,
		Lines: []string{}, Reason: reason}
}

// SubagentRow is one helper agent the host session's subagent tree carries
// (SPEC-045 ### CDT-836 AC1). The fields are the host's own words: State is
// the status word the meta row carries, copied verbatim, so a word the state
// set does not name reaches the page as that word (the fail-closed rule).
type SubagentRow struct {
	SubagentID  string `json:"subagent_id"`
	Type        string `json:"type"`
	Description string `json:"description"`
	State       string `json:"state"`
	StartTS     string `json:"start_ts,omitempty"`
	EndTS       string `json:"end_ts,omitempty"`
	Error       string `json:"error,omitempty"`
}

// SubagentSet is one bounded read of a run's helper agents. Like OutputTail it
// is never an error for a tree the host does not carry: Subagents is empty and
// Reason names why. Subagents is never nil, so the page renders an empty set
// without a null check.
type SubagentSet struct {
	Host string `json:"host"`
	// SessionID is the journaled host session id the tree is read by.
	SessionID string `json:"session_id,omitempty"`
	// Source is the subagent directory the rows came from. Empty when there
	// is no directory to read.
	Source string `json:"source,omitempty"`
	// Truncated is true when the answer is not the whole tree: the row bound
	// cut rows, or a meta row was too large to read.
	Truncated bool          `json:"truncated"`
	Subagents []SubagentRow `json:"subagents"`
	Reason    string        `json:"reason,omitempty"`
}

// RunSubagents reads one run's helper agents, read-only
// (SPEC-045 ### CDT-836 AC1). The host and the session id are folded the way
// RunOutput folds them — the host from the run's start record, the session id
// from its journaled agent.session rows — and the tree is the session's own
// subagents directory. An unknown run is the typed error; a tree the host does
// not carry is the explicit empty result with its reason.
func (c *Chief) RunSubagents(ctx context.Context, runID string) (SubagentSet, error) {
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return SubagentSet{}, err
	}
	if len(events) == 0 {
		return SubagentSet{}, fmt.Errorf("%w: %s", ErrUnknownRun, runID)
	}
	host, _, _ := detailFold(events)
	sessionID, err := c.takeoverSessionID(ctx, runID)
	if err != nil {
		return SubagentSet{}, err
	}
	if host == "" {
		return emptySubagents(host, sessionID,
			"the run's start record names no known host command: there is no session tree to read"), nil
	}
	if sessionID == "" {
		return emptySubagents(host, sessionID,
			"the journal names no host session id for the run"), nil
	}
	dir, reason := subagentsLocate(host, sessionID)
	if dir == "" {
		return emptySubagents(host, sessionID, reason), nil
	}
	rows, truncated, unreadable, err := readSubagents(dir)
	if err != nil {
		return emptySubagents(host, sessionID,
			fmt.Sprintf("the subagent tree at %s is unreadable: %v", dir, err)), nil
	}
	set := SubagentSet{Host: string(host), SessionID: sessionID, Source: dir,
		Truncated: truncated || unreadable > 0, Subagents: rows}
	if unreadable > 0 {
		set.Reason = fmt.Sprintf("%d subagent meta row(s) under %s were unreadable",
			unreadable, dir)
	}
	return set, nil
}

// emptySubagents is the explicit empty result of SPEC-045 ### CDT-836 AC1.
func emptySubagents(host hostadapter.Host, sessionID, reason string) SubagentSet {
	return SubagentSet{Host: string(host), SessionID: sessionID,
		Subagents: []SubagentRow{}, Reason: reason}
}

// grokSessionPath resolves one path under the Grok session tree this read pins:
//
//	~/.grok/sessions/<url-encoded cwd>/<session id>/<parts…>
//
// It is the Chief's seam on the shared session-tree resolver
// (`control-plane/sessiontree`), which owns the guard block every Grok session
// read shares — the sanitized id, the readable roots, the Grok layout, and the
// escape check on the session root — so the transcript, the helper-agent tree,
// the session directory here, and the agent's reload-bound size read ride one
// resolver (SPEC-044 ### CDT-889 AC1). `tree` names the tree in the host reason
// and `pathName` names the resolved path in the escape reason, so each read
// answers in its own words. An empty path is the reason answer: a missing,
// unreadable, or escaping tree is a reason, never an error.
func grokSessionPath(host hostadapter.Host, sessionID, tree, pathName string,
	parts ...string) (path, reason string) {
	return sessiontree.GrokPath(string(host), sessionID, tree, pathName,
		sessiontree.Roots{Home: outputRoots.home, Cwd: outputRoots.cwd}, parts...)
}

// grokSessionDir is one Grok session's own directory, resolved through the shared
// guards with the session tree's own reason words (SPEC-044 ### CDT-859 AC1).
func grokSessionDir(host hostadapter.Host, sessionID string) (string, string) {
	return sessiontree.GrokSessionDir(string(host), sessionID,
		sessiontree.Roots{Home: outputRoots.home, Cwd: outputRoots.cwd})
}

// grokSessionTreeStat is the standing check every Grok session-tree read shares:
// the resolved directory exists and is a directory. `tree` names the tree in the
// missing answer and `pathName` names the path in the not-a-directory answer, so
// the session directory and the helper-agent tree each answer in their own words
// (SPEC-003 copy-extract, the CDT-859 re-review). An empty path is the reason
// answer: a missing tree is a reason, never an error.
func grokSessionTreeStat(dir, tree, pathName string) (string, string) {
	return sessiontree.TreeStat(dir, tree, pathName)
}

// subagentsLocate resolves the helper-agent directory of one host session and
// answers the reason there is none. The layout is the one the AC's status
// census is drawn from — the Grok session tree:
//
//	grok  ~/.grok/sessions/<url-encoded cwd>/<id>/subagents/<subagent id>/meta.json
//
// The guards are grokSessionPath's, so the tree, the transcript, and the session
// directory resolve once. The other two hosts keep their own session trees; the
// shared resolver names that fact as the reason, so an operator learns the
// reading is bounded by the layout, not by the run. The seams are
// transcriptLocate's, so a fixture home points both reads.
func subagentsLocate(host hostadapter.Host, sessionID string) (string, string) {
	dir, reason := grokSessionPath(host, sessionID,
		"subagents/<id>/meta.json tree", "subagent directory", "subagents")
	if dir == "" {
		return "", reason
	}
	return grokSessionTreeStat(dir, "subagent tree", "subagent path")
}

// subagentMetaFile is one meta.json as the host writes it. Only the fields the
// AC names are decoded; the prompt and the model fields are not read into the
// answer.
type subagentMetaFile struct {
	SubagentID   string `json:"subagent_id"`
	SubagentType string `json:"subagent_type"`
	Description  string `json:"description"`
	Status       string `json:"status"`
	StartedAt    string `json:"started_at"`
	CompletedAt  string `json:"completed_at"`
	Error        string `json:"error"`
}

// readSubagents reads one subagent directory: at most MaxSubagents subagent
// directories, each carrying a meta.json. os.ReadDir sorts by name, so the
// bound keeps the lexically-last MaxSubagents ids; the host names each
// subagent directory with a time-sortable id, so that set is the newest
// MaxSubagents helpers. Rows come back in start order (the oldest first), so
// the page's rows read as a timeline. truncated names the row bound;
// unreadable counts the meta rows this read refused.
func readSubagents(dir string) (rows []SubagentRow, truncated bool, unreadable int, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, 0, err
	}
	var named []string
	for _, e := range entries {
		// Only a real directory carrying its own meta.json is a helper row:
		// a side file, and a symlink, are not (os.ReadDir reports a symlink as
		// a non-directory entry).
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name(), "meta.json")); err != nil {
			continue
		}
		named = append(named, e.Name())
	}
	if len(named) > MaxSubagents {
		truncated = true
		named = named[len(named)-MaxSubagents:]
	}
	rows = []SubagentRow{}
	for _, name := range named {
		row, err := readSubagentMeta(filepath.Join(dir, name, "meta.json"), name)
		if err != nil {
			unreadable++
			continue
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].StartTS != rows[j].StartTS {
			return rows[i].StartTS < rows[j].StartTS
		}
		return rows[i].SubagentID < rows[j].SubagentID
	})
	return rows, truncated, unreadable, nil
}

// readSubagentMeta decodes one meta.json. The read is bounded: a file larger
// than SubagentMetaByteCap is refused (a truncated JSON document decodes to
// nothing), and the two free-text fields are clipped to their caps. The file
// opens read-only and is never written.
func readSubagentMeta(path, dirName string) (SubagentRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return SubagentRow{}, err
	}
	defer func() { _ = f.Close() }()
	// One byte past the cap is enough to name an over-cap file, and it keeps
	// the read bounded without a stat-then-read window.
	buf, err := io.ReadAll(io.LimitReader(f, SubagentMetaByteCap+1))
	if err != nil {
		return SubagentRow{}, err
	}
	if int64(len(buf)) > SubagentMetaByteCap {
		return SubagentRow{}, fmt.Errorf("the meta file is larger than the %d byte bound",
			SubagentMetaByteCap)
	}
	var meta subagentMetaFile
	if err := jsonUnmarshal(buf, &meta); err != nil {
		return SubagentRow{}, err
	}
	id := meta.SubagentID
	if id == "" {
		id = dirName
	}
	return SubagentRow{
		SubagentID:  id,
		Type:        meta.SubagentType,
		Description: clipRunes(meta.Description, SubagentDescRunes),
		State:       meta.Status,
		StartTS:     meta.StartedAt,
		EndTS:       meta.CompletedAt,
		Error:       clipRunes(meta.Error, SubagentErrRunes),
	}, nil
}

// clipRunes cuts a host string to n runes so one long prompt line cannot
// outrun the answer. A cut string says it was cut.
func clipRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	if n <= 1 {
		return "…"
	}
	return strings.TrimRight(string(runes[:n-1]), " \t\n") + "…"
}

// transcriptLocate resolves the transcript file of one host session and
// answers the reason there is none. The layouts are the ones the capability
// matrix's probe records pin (SPEC-045 M7):
//
//	claude-code  ~/.claude/projects/<cwd with non-alphanumerics as ->/<id>.jsonl
//	grok         ~/.grok/sessions/<url-encoded cwd>/<id>/chat_history.jsonl
//	omp          ~/.omp/agent/sessions/<cwd slug>/<ts>_<id>.jsonl
//
// The omp layout is the one the probe record P-OMP-C-A pins: the transcript
// filename is the session's start timestamp and the session id joined by "_",
// so the id is the filename's suffix, not its stem — the glob is "*_<id>.jsonl".
// The same stem appears as a sibling directory (the session's side files), so
// the glob stays restricted to the .jsonl file.
func transcriptLocate(host hostadapter.Host, sessionID string) (string, string) {
	id := sanitizeSessionID(sessionID)
	if id == "" {
		return "", fmt.Sprintf("the journaled session id %q is not a usable path segment", sessionID)
	}
	home, err := outputRoots.home()
	if err != nil {
		return "", fmt.Sprintf("the host home directory is unreadable: %v", err)
	}
	cwd, err := outputRoots.cwd()
	if err != nil {
		return "", fmt.Sprintf("the working directory is unreadable: %v", err)
	}

	var root, path string
	switch host {
	case hostadapter.HostClaudeCode:
		root = filepath.Join(home, ".claude", "projects")
		path = filepath.Join(root, claudeProjectSlug(cwd), id+".jsonl")
	case hostadapter.HostGrok:
		// The shared Grok resolver: the same guards, the same layout, the same
		// reason block the session directory and the helper tree read.
		gPath, reason := grokSessionPath(host, id,
			"chat_history.jsonl transcript", "transcript path", "chat_history.jsonl")
		if gPath == "" {
			return "", reason
		}
		root = filepath.Join(home, ".grok", "sessions")
		path = gPath
	case hostadapter.HostOmp:
		root = filepath.Join(home, ".omp", "agent", "sessions")
		dir := filepath.Join(root, ompSessionSlug(home, cwd))
		path = newestOmpTranscript(dir, id)
		if path == "" {
			return "", fmt.Sprintf("no omp transcript for session %s under %s", id, dir)
		}
	default:
		return "", fmt.Sprintf("%s names no transcript layout in the capability matrix", host)
	}

	if !within(root, path) {
		return "", fmt.Sprintf("the resolved transcript path %s escapes %s", path, root)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Sprintf("no transcript at %s: %v", path, err)
	}
	if info.IsDir() {
		return "", fmt.Sprintf("the transcript path %s is a directory", path)
	}
	return path, ""
}

// newestOmpTranscript picks the transcript of one omp session. The filenames
// start with the session's ISO-8601 start timestamp, so the lexical maximum
// is the newest — a resumed session keeps its original transcript name.
func newestOmpTranscript(dir, id string) string {
	// The id is sanitized before it reaches the glob, so no pattern
	// metacharacter can travel in it.
	matches, err := filepath.Glob(filepath.Join(dir, "*_"+id+".jsonl"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	sort.Strings(matches)
	return matches[len(matches)-1]
}

// sanitizeSessionID keeps a journaled session id usable as a path segment:
// the id comes from host output, so anything that can name a parent
// directory, a separator, or a glob pattern is refused.
func sanitizeSessionID(id string) string { return sessiontree.SanitizeSessionID(id) }

// claudeProjectSlug is Claude Code's project directory name for a cwd: every
// non-alphanumeric character becomes "-", so a dot in a path segment costs a
// second dash ("/home/u/.claude" is "-home-u--claude").
func claudeProjectSlug(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// urlPathEscape is the Grok sessions key: the cwd percent-encoded, with every
// separator as %2F ("/home/u" is "%2Fhome%2Fu").
func urlPathEscape(cwd string) string { return sessiontree.URLPathEscape(cwd) }

// ompSessionSlug is the omp sessions directory name for a cwd: the home
// prefix is dropped and every separator becomes "-", so a cwd inside the home
// is "-vibes-proj" and one outside it keeps its full path "-tmp-probe".
func ompSessionSlug(home, cwd string) string {
	if rel := strings.TrimPrefix(cwd, home); rel != cwd && strings.HasPrefix(rel, "/") {
		cwd = rel
	}
	return strings.ReplaceAll(cwd, "/", "-")
}

// within reports whether path sits at or under root. Both sides are made
// absolute and cleaned, so a cwd that carries a ".." segment cannot escape
// the host's transcript tree.
func within(root, path string) bool { return sessiontree.Within(root, path) }

// tailFile reads the last lines of one file, bounded by the line count and by
// OutputByteCap. The file is opened read-only: the tail never writes, and a
// file that cannot be opened is the caller's empty result.
func tailFile(path string, maxLines int) ([]string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}

	truncated := false
	var start int64
	if size := info.Size(); size > OutputByteCap {
		start = size - OutputByteCap
		truncated = true
	}
	buf := make([]byte, info.Size()-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		// A file that shrank between the stat and the read answers with the
		// bytes it has (io.EOF); anything else is a real read failure the
		// caller turns into its empty result.
		return nil, false, err
	}
	buf = buf[:n]
	if start > 0 {
		// The window starts mid-line: drop the partial line it cut, so every
		// returned line is a whole record.
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		} else {
			buf = nil
		}
	}

	text := strings.TrimSuffix(string(buf), "\n")
	if strings.TrimSpace(text) == "" {
		return []string{}, truncated, nil
	}
	linesOut := strings.Split(text, "\n")
	if len(linesOut) > maxLines {
		linesOut = linesOut[len(linesOut)-maxLines:]
		truncated = true
	}
	return linesOut, truncated, nil
}
