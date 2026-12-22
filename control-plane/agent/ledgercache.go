package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The ledger memo (SPEC-062 AC2/AC3).
//
// The supervision loop reads the run's ticket ledger set on every 100 ms poll
// tick (workflowEnd → terminalCard) and the watch's scans read it on every
// serve. The ledgers are the plugin's append-only decision-card files
// (SPEC-033 M13), so a file whose size and mtime have not moved carries the
// cards it carried a moment ago: the memo parses each file once per change of
// its on-disk state, the same signal masterRefState gives for the master ref
// (SPEC-044 ### CDT-822 AC2) and storeStampTime gives for the ticket store
// (SPEC-045 ### CDT-789).
//
// The memo moves no answer. A card the plugin appended moves the file's size
// (the ledger is append-only, so a new line is more bytes), the next read sees
// the moved state, re-parses, and that card is the terminal card of that tick.

// LedgerFile is one decision-card ledger of a ticket's set: its path and the
// on-disk state its parsed cards were read under. A ledger the directory names
// no stat for is the absent ledger, and an absent ledger is no verdict.
//
// The pair (Size, MTime) is the memo key the reader that walks a ticket's ledger
// set keys on, in this package (terminalCard, on every 100 ms poll tick) and in
// the Chief's read model (chief.ledgerCards, on every board row). One shape for
// both readers is the extraction SPEC-003 asks for: the walk, the order rule, and
// the state signal live here once.
type LedgerFile struct {
	Path  string
	Size  int64
	MTime time.Time
}

// FileState is one file's on-disk state: its size and modification time, and
// false for a file that cannot be stated — no file, a directory. A memo keyed on
// this pair re-reads the file on every call when the state is unavailable, so the
// memo never widens or narrows an answer.
func FileState(path string) (int64, time.Time, bool) {
	info, err := os.Stat(path)
	if err != nil || info == nil || info.IsDir() {
		return 0, time.Time{}, false
	}
	return info.Size(), info.ModTime(), true
}

// entryState is a directory listing's own stat for one entry. A listing that
// answers no stat is the no-state pair: the reader reads the file every call,
// the un-memoized shape.
func entryState(e os.DirEntry) (int64, time.Time) {
	info, err := e.Info()
	if err != nil || info == nil {
		return 0, time.Time{}
	}
	return info.Size(), info.ModTime()
}

// LedgerSetIn is the ticket's ledger set inside dir: the ticket's own ledger
// (own) plus every nested child ledger the epic walker writes beside it — the
// <ticket>-*.jsonl prefix shape — with each file's on-disk state.
//
// The order is pinned (SPEC-044 CDT-751 AC5b), not the listing's incidental one:
// the child ledgers in lexicographic name order, the ticket's own ledger last, so
// the last-card-wins rule resolves a cross-file tie in favour of the ticket's own
// file. The set never widens past the prefix, so a neighbouring ticket's ledger
// (CDT-8155 beside CDT-815) is never in it. A directory that cannot be listed
// answers the own ledger alone, stated: an absent ledger is no verdict.
//
// The caller owns dir and own — each reader resolves them through its own root
// (journal.MROOT here, the Chief's record root in chief.cardLedgerSet) and guards
// the ticket id with its own shape rule before it names a path.
func LedgerSetIn(dir, ticket, own string) []LedgerFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		size, mtime, _ := FileState(own)
		return []LedgerFile{{Path: own, Size: size, MTime: mtime}}
	}
	prefix := ticket + "-"
	var children []os.DirEntry
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".jsonl") {
			children = append(children, e)
		}
	}
	sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
	set := make([]LedgerFile, 0, len(children)+1)
	for _, e := range children {
		size, mtime := entryState(e)
		set = append(set, LedgerFile{Path: filepath.Join(dir, e.Name()), Size: size, MTime: mtime})
	}
	// The ticket's own ledger last. The listing carries it too, so the stat that
	// gives its state is the same scan.
	size, mtime, _ := FileState(own)
	return append(set, LedgerFile{Path: own, Size: size, MTime: mtime})
}

// parsedLedger is one file's memoized parse: its on-disk state and its readable
// card lines, each with the 0-based line number it sits on in the file — the
// position the halt leg's consumed memory keys on (SPEC-044 CDT-814).
type parsedLedger struct {
	size  int64
	mtime time.Time
	lines []ledgerCardLine
}

// ledgerCardLine is one readable line of a ledger: its position in the file and the
// card it parses to.
type ledgerCardLine struct {
	line int
	card autopilotCard
}

// ledgerMemoBound bounds the memo. One entry per ledger file a process has
// read; past the bound the whole memo is dropped, which costs the next read of
// each file its parse and costs no answer.
const ledgerMemoBound = 4096

var (
	ledgerMemoMu sync.Mutex
	ledgerMemo   = map[string]parsedLedger{}
)

// ledgerSet is the ticket's ledger set with each file's on-disk state: the set
// and order LedgerSetIn answers, resolved through this package's record root.
func ledgerSet(ticket string) ([]LedgerFile, error) {
	own, err := cardPath(ticket)
	if err != nil {
		return nil, err
	}
	mroot, err := journal.MROOT()
	if err != nil {
		return nil, err
	}
	return LedgerSetIn(filepath.Join(mroot, autopilotRelPath), ticket, own), nil
}

// cards is the file's parsed lines, memoized on its on-disk state. A file the
// memo cannot key (no size, no mtime) and a file it cannot read answer the
// lines it parses now, so the memo never widens or narrows an answer.
func (f LedgerFile) cards() []ledgerCardLine {
	if f.Size == 0 && f.MTime.IsZero() {
		return parseLedger(f.Path)
	}
	ledgerMemoMu.Lock()
	defer ledgerMemoMu.Unlock()
	got, ok := ledgerMemo[f.Path]
	if ok && got.size == f.Size && got.mtime.Equal(f.MTime) {
		return got.lines
	}
	lines := parseLedger(f.Path)
	if len(ledgerMemo) >= ledgerMemoBound {
		ledgerMemo = map[string]parsedLedger{}
	}
	ledgerMemo[f.Path] = parsedLedger{size: f.Size, mtime: f.MTime, lines: lines}
	return lines
}

// parseLedger reads one ledger and answers its readable lines with their
// positions. An unreadable file answers no lines — the same smaller walk
// terminalCard takes today — and a corrupt line is skipped, never fatal
// (control-plane/chief/halts.go's torn-last-line rule).
func parseLedger(path string) []ledgerCardLine {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []ledgerCardLine
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var card autopilotCard
		if json.Unmarshal([]byte(line), &card) != nil {
			continue
		}
		out = append(out, ledgerCardLine{line: i, card: card})
	}
	return out
}

// resetLedgerMemo drops the memo. It is the test seam the SPEC-062 proofs use
// to prove the memo invalidates on a card the plugin appended.
func resetLedgerMemo() {
	ledgerMemoMu.Lock()
	defer ledgerMemoMu.Unlock()
	ledgerMemo = map[string]parsedLedger{}
}
