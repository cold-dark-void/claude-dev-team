package chief

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The shared record-file helpers. Every Chief record under .claude/runs/chief/
// is an append-only JSONL file read whole on a board read and appended one line
// at a time: the phone-channel record (record-ownership.md row 15) and the
// acknowledged-corrections record (row 16). Both need the same two reads of the
// file — a line reader that tolerates the crash window, and an append writer
// that never tears a line — so both live here once.
//
// Each caller keeps its own error surface: the helpers answer a jsonlOpError
// that names the failed step, and the caller wraps it in the typed error its
// verb answers (ErrCantWriteAckRecord for the acknowledgment verb, a
// `chief: …` error for the page record).

// jsonlOpError names the step of a record write that failed and the file it
// failed on. A caller wraps it in its own typed error.
type jsonlOpError struct {
	// Op is the step: "encode", "create", "open", "append", "sync".
	Op   string
	Path string
	Err  error
}

func (e *jsonlOpError) Error() string {
	return e.Op + " " + e.Path + ": " + e.Err.Error()
}

func (e *jsonlOpError) Unwrap() error { return e.Err }

// splitJSONLLines answers a record's readable lines: every non-empty line,
// trimmed. A torn last line is dropped by the decoder that refuses it, which is
// the rule every record's reader applies (the ledger walkers included, so
// chief/readmodel.go's card reader shares it here).
func splitJSONLLines(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

// readJSONL reads one append-only record file and decodes every line it can.
// A torn last line — the crash window between a write and the next — is
// dropped with the rest of the file kept, which is the shape every record's
// design tolerates. A missing record is an empty record, not an error.
func readJSONL[T any](path string) ([]T, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []T
	for _, line := range splitJSONLLines(string(raw)) {
		var rec T
		if jsonUnmarshal([]byte(line), &rec) != nil {
			continue
		}
		out = append(out, rec)
	}
	return out, nil
}

// appendJSONL appends every record as one line of the file in a single write,
// opening with O_CREATE|O_WRONLY|O_APPEND at 0644 and syncing. The lines are
// built into one buffer first, so a verb that acknowledges a batch writes the
// whole batch or none of it — a failure partway can never leave the earlier
// lines of the batch appended. O_APPEND is what keeps two concurrent appends
// from tearing each other's lines.
func appendJSONL[T any](path string, recs []T) error {
	if len(recs) == 0 {
		return nil
	}
	var buf bytes.Buffer
	for _, rec := range recs {
		raw, err := jsonMarshal(rec)
		if err != nil {
			return &jsonlOpError{Op: "encode", Path: path, Err: err}
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return &jsonlOpError{Op: "create", Path: filepath.Dir(path), Err: err}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return &jsonlOpError{Op: "open", Path: path, Err: err}
	}
	defer f.Close()
	if _, err := f.Write(buf.Bytes()); err != nil {
		return &jsonlOpError{Op: "append", Path: path, Err: err}
	}
	if err := f.Sync(); err != nil {
		return &jsonlOpError{Op: "sync", Path: path, Err: err}
	}
	return nil
}

// recordWriteError is how a caller words a record failure it re-types: the
// helper's step and file, with the caller's own prefix around it.
func recordWriteError(prefix string, err error) error {
	return fmt.Errorf("%s: %w", prefix, err)
}
