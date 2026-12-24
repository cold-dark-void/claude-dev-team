// Package projectconfig reads the record root's project config —
// $MROOT/.claude/dev-team/config.json — the one file the project's shared
// settings live in (`linear_sync`, `phone_sid`, `premise_turn_begin_wait_s`;
// docs/internal/control-plane/record-ownership.md row 13).
//
// It owns the read shell and nothing else: the path, the record-root seam, the
// file read, the JSON-object decode, and the sentences a config that cannot be
// read answers. Every key keeps its own reader, validation, and policy in the
// package that owns the setting — `phone_sid` in control-plane/chief
// (SPEC-064 ### CDT-905), `premise_turn_begin_wait_s` in control-plane/agent
// (SPEC-065 ### CDT-909) — and this package writes nothing back.
//
// The record root arrives as a seam (journal.MROOT in production, a fixed
// directory in a proof), so this package imports nothing from the module.
package projectconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// RelPath is the project config under the record root. It is node state,
// git-ignored, never committed, and the one path every key's reader shares.
const RelPath = ".claude/dev-team/config.json"

// Read decodes the project config at the record root through the mroot seam.
//
// It answers the top-level object and one cause sentence, never an error value:
//
//   - a readable file: the decoded object, ""
//   - an absent file, and a file holding a bare null: a nil object, "" —
//     nothing set, which is no failure
//   - an unreadable record root, an unreadable file, and invalid JSON: a nil
//     object and the sentence naming it
//
// A nil object reads as no keys, so an absent config is each key's own off arm.
// A caller that reports a cause keeps its own words around it: chiefd names a
// broken phone channel once (SPEC-064 ### CDT-905 AC6) and the agent notes an
// unusable bound once (SPEC-065 ### CDT-909 AC1).
func Read(mroot func() (string, error)) (map[string]json.RawMessage, string) {
	root, err := mroot()
	if err != nil {
		return nil, fmt.Sprintf("the record root is unreadable: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(RelPath)))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ""
		}
		return nil, fmt.Sprintf("%s is unreadable: %v", RelPath, err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Sprintf("%s is not valid JSON: %v", RelPath, err)
	}
	return doc, ""
}

// Value answers one top-level key of a document Read here. A key the file names
// with a bare JSON null is a key the file does not carry — that is how a writer
// clears a setting — so it answers has=false.
func Value(doc map[string]json.RawMessage, key string) (json.RawMessage, bool) {
	raw, has := doc[key]
	if !has || string(raw) == "null" {
		return nil, false
	}
	return raw, true
}
