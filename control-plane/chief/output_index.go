package chief

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
)

// P95Bound applies the CI load allowance to a performance-gate budget. The
// shared helper caps the load/CPU scaling at 4x; local runs use the base bound.
func P95Bound(base time.Duration) time.Duration {
	if os.Getenv("CI") == "" {
		return base
	}
	return testutil.LoadBound(base)
}

// P95OverBudget applies the same CI-scaled bound as the production gate.
func P95OverBudget(reading, base time.Duration) bool {
	return reading >= P95Bound(base)
}

type grokOutputStamp struct {
	timestampUs  int64
	hasTimestamp bool
	order        uint64
}

type grokOutputChunkStamp struct {
	stamp      grokOutputStamp
	toolCallID string
}

type grokOutputChunkStamps struct {
	best      grokOutputChunkStamp
	second    grokOutputChunkStamp
	hasBest   bool
	hasSecond bool
}

// grokOutputUpdateIndex retains correlation keys and their last host stamps,
// never decoded updates or raw JSONL lines. offset names the next unread byte;
// skipFirst marks an offset in the middle of a line fragment.
type grokOutputUpdateIndex struct {
	offset        int64
	lastSize      int64
	info          os.FileInfo
	skipFirst     bool
	order         uint64
	updateVisits  uint64
	recordLookups uint64

	toolCalls   map[string]grokOutputStamp
	toolResults map[string]grokOutputStamp
	chunks      map[string]grokOutputChunkStamps
}

var (
	grokOutputIndexMu    sync.Mutex
	grokOutputIndexFiles = map[string]*grokOutputUpdateIndex{}
	grokOutputReadAt     = func(f *os.File, buf []byte, off int64) (int, error) {
		return f.ReadAt(buf, off)
	}
)

func newGrokOutputUpdateIndex() *grokOutputUpdateIndex {
	return &grokOutputUpdateIndex{
		toolCalls:   map[string]grokOutputStamp{},
		toolResults: map[string]grokOutputStamp{},
		chunks:      map[string]grokOutputChunkStamps{},
	}
}

func withGrokOutputIndex(path string, fn func(*grokOutputUpdateIndex)) error {
	grokOutputIndexMu.Lock()
	defer grokOutputIndexMu.Unlock()
	idx, err := readGrokOutputUpdateIndexLocked(path)
	if err != nil {
		return err
	}
	fn(idx)
	return nil
}

// readGrokOutputUpdatesIncremental is the compatibility slice view of the
// incremental index. Request paths use the index directly.
func readGrokOutputUpdatesIncremental(transcriptPath string) ([]grokOutputUpdate, error) {
	var updates []grokOutputUpdate
	err := withGrokOutputIndex(transcriptPath, func(idx *grokOutputUpdateIndex) {
		updates = idx.updates()
	})
	if err != nil {
		return nil, err
	}
	return updates, nil
}

func stampGrokOutputLinesIncremental(transcriptPath string, lines []string) []string {
	_ = withGrokOutputIndex(transcriptPath, func(idx *grokOutputUpdateIndex) {
		for i, line := range lines {
			lines[i] = stampGrokOutputLineIndexed(line, idx)
		}
	})
	return lines
}

func stampGrokOutputFramesIncremental(frames []outputEvent, path string) {
	_ = withGrokOutputIndex(path, func(idx *grokOutputUpdateIndex) {
		for i := range frames {
			if frames[i].name != "" {
				continue
			}
			var frame outputLineFrame
			if jsonUnmarshal(frames[i].data, &frame) != nil {
				continue
			}
			stamped := stampGrokOutputLineIndexed(frame.Line, idx)
			if stamped == frame.Line {
				continue
			}
			frames[i].data, _ = json.Marshal(outputLineFrame{Line: stamped})
		}
	})
}

func readGrokOutputUpdateIndexLocked(transcriptPath string) (*grokOutputUpdateIndex, error) {
	path := filepath.Join(filepath.Dir(transcriptPath), sessionUpdatesFile)
	f, err := os.Open(path)
	if err != nil {
		delete(grokOutputIndexFiles, path)
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		delete(grokOutputIndexFiles, path)
		return nil, err
	}

	idx := grokOutputIndexFiles[path]
	reset := idx == nil || !os.SameFile(idx.info, info) ||
		info.Size() < idx.offset || info.Size() < idx.lastSize ||
		(info.Size() == idx.lastSize && !idx.info.ModTime().Equal(info.ModTime()))
	if reset {
		idx = newGrokOutputUpdateIndex()
		grokOutputIndexFiles[path] = idx
	}
	if !reset && info.Size() == idx.lastSize && os.SameFile(idx.info, info) &&
		idx.info.ModTime().Equal(info.ModTime()) {
		return idx, nil
	}

	start, skipFirst := idx.offset, idx.skipFirst
	if reset {
		start = info.Size() - OutputByteCap
		if start < 0 {
			start = 0
		}
		skipFirst = start > 0
		if start > 0 {
			var previous [1]byte
			n, readErr := grokOutputReadAt(f, previous[:], start-1)
			if n == 1 && (readErr == nil || errors.Is(readErr, io.EOF)) {
				skipFirst = previous[0] != '\n'
			}
		}
	}
	if start < info.Size() {
		next, nextSkip, err := idx.readRange(f, start, info.Size(), skipFirst)
		if err != nil {
			delete(grokOutputIndexFiles, path)
			return nil, err
		}
		idx.offset, idx.skipFirst = next, nextSkip
	}
	idx.info = info
	idx.lastSize = info.Size()
	return idx, nil
}

// readRange parses complete lines and a valid unterminated final JSON record.
// An incomplete final line stays at its starting offset for the next append.
func (idx *grokOutputUpdateIndex) readRange(f *os.File, start, size int64, skipFirst bool) (int64, bool, error) {
	var pending []byte
	pos := start
	lineStart := start
	boundary := !skipFirst
	sawNewline := false

	for pos < size {
		want := size - pos
		if want > OutputByteCap {
			want = OutputByteCap
		}
		buf := make([]byte, int(want))
		n, readErr := grokOutputReadAt(f, buf, pos)
		if n > 0 {
			pending = append(pending, buf[:n]...)
			pos += int64(n)
			for {
				i := bytes.IndexByte(pending, '\n')
				if i < 0 {
					break
				}
				pendingStart := pos - int64(len(pending))
				if skipFirst && !sawNewline {
					sawNewline = true
				} else {
					idx.addLine(pending[:i])
				}
				lineStart = pendingStart + int64(i+1)
				boundary = true
				pending = pending[i+1:]
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return 0, false, readErr
		}
		if n == 0 {
			return 0, false, io.ErrNoProgress
		}
	}

	if len(pending) > 0 && (!skipFirst || sawNewline) && idx.addLine(pending) {
		lineStart = pos
		boundary = true
	}
	return lineStart, !boundary, nil
}

func (idx *grokOutputUpdateIndex) addLine(line []byte) bool {
	if len(bytes.TrimSpace(line)) == 0 {
		return false
	}
	var update grokOutputUpdate
	if jsonUnmarshal(line, &update) != nil {
		return false
	}
	idx.updateVisits++
	idx.order++
	idx.addUpdate(update, idx.order)
	return true
}

func (idx *grokOutputUpdateIndex) addUpdate(update grokOutputUpdate, order uint64) {
	params := update.Params.Update
	stamp := grokOutputStamp{order: order}
	if update.TimestampUs != nil {
		stamp.timestampUs = *update.TimestampUs
		stamp.hasTimestamp = true
	}
	switch params.SessionUpdate {
	case "tool_call":
		if params.ToolCallID != "" {
			idx.toolCalls[params.ToolCallID] = stamp
		}
	case "tool_call_update":
		if params.ToolCallID != "" && params.Status == "completed" {
			idx.toolResults[params.ToolCallID] = stamp
		}
	case "agent_thought_chunk", "agent_message_chunk":
		if params.Content.Text != "" {
			idx.addChunk(params.Content.Text, params.ToolCallID, stamp)
		}
	}
}

// Keep the newest two tool-call ids per exact chunk text. A record excludes at
// most one id, so the second entry preserves the full scan's last-match rule.
func (idx *grokOutputUpdateIndex) addChunk(text, toolCallID string, stamp grokOutputStamp) {
	entry := grokOutputChunkStamps{}
	if current, ok := idx.chunks[text]; ok {
		entry = current
	}
	candidate := grokOutputChunkStamp{stamp: stamp, toolCallID: toolCallID}
	switch {
	case !entry.hasBest:
		entry.best, entry.hasBest = candidate, true
	case entry.best.toolCallID == toolCallID:
		entry.best = candidate
	case entry.hasSecond && entry.second.toolCallID == toolCallID:
		if stamp.order > entry.best.stamp.order {
			entry.second = entry.best
			entry.best = candidate
		} else {
			entry.second = candidate
		}
	case stamp.order > entry.best.stamp.order:
		entry.second = entry.best
		entry.hasSecond = true
		entry.best = candidate
	case !entry.hasSecond || stamp.order > entry.second.stamp.order:
		entry.second, entry.hasSecond = candidate, true
	}
	idx.chunks[text] = entry
}

func grokOutputRecordKeys(record grokOutputRecord) (string, string) {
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
	return toolID, wantedText
}

func grokOutputTimestampIndexed(record grokOutputRecord, idx *grokOutputUpdateIndex) string {
	idx.recordLookups++
	toolID, wantedText := grokOutputRecordKeys(record)
	var chosen grokOutputStamp
	found := false
	if toolID != "" {
		var candidate grokOutputStamp
		var ok bool
		if record.Type == "tool_result" {
			candidate, ok = idx.toolResults[toolID]
		} else {
			candidate, ok = idx.toolCalls[toolID]
		}
		if ok {
			chosen, found = candidate, true
		}
	}
	if wantedText != "" {
		if entry, ok := idx.chunks[wantedText]; ok {
			candidate := entry.best
			hasCandidate := entry.hasBest
			if toolID != "" && entry.hasBest && entry.best.toolCallID == toolID {
				candidate, hasCandidate = entry.second, entry.hasSecond
			}
			if hasCandidate && (!found || candidate.stamp.order > chosen.order) {
				chosen, found = candidate.stamp, true
			}
		}
	}
	if !found || !chosen.hasTimestamp {
		return ""
	}
	return time.UnixMicro(chosen.timestampUs).UTC().Format("2006-01-02T15:04:05.000Z")
}

func stampGrokOutputLineIndexed(line string, idx *grokOutputUpdateIndex) string {
	return stampGrokOutputLineWith(line, func(record grokOutputRecord) string {
		return grokOutputTimestampIndexed(record, idx)
	})
}

type grokOutputUpdateOrder struct {
	order  uint64
	update grokOutputUpdate
}

func (idx *grokOutputUpdateIndex) updates() []grokOutputUpdate {
	ordered := make([]grokOutputUpdateOrder, 0, len(idx.toolCalls)+len(idx.toolResults)+len(idx.chunks)*2)
	add := func(stamp grokOutputStamp, sessionUpdate, id, status, text string) {
		var update grokOutputUpdate
		if stamp.hasTimestamp {
			us := stamp.timestampUs
			update.TimestampUs = &us
		}
		update.Params.Update.SessionUpdate = sessionUpdate
		update.Params.Update.ToolCallID = id
		update.Params.Update.Status = status
		update.Params.Update.Content.Text = text
		ordered = append(ordered, grokOutputUpdateOrder{order: stamp.order, update: update})
	}
	for id, stamp := range idx.toolCalls {
		add(stamp, "tool_call", id, "", "")
	}
	for id, stamp := range idx.toolResults {
		add(stamp, "tool_call_update", id, "completed", "")
	}
	for text, entry := range idx.chunks {
		if entry.hasBest {
			add(entry.best.stamp, "agent_message_chunk", entry.best.toolCallID, "", text)
		}
		if entry.hasSecond {
			add(entry.second.stamp, "agent_message_chunk", entry.second.toolCallID, "", text)
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].order < ordered[j].order })
	out := make([]grokOutputUpdate, 0, len(ordered))
	for _, item := range ordered {
		out = append(out, item.update)
	}
	return out
}
