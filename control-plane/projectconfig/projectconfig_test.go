package projectconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The read shell every key's reader rides: the path, the record-root seam, the
// decode, and the three causes. The per-key policy — `phone_sid` broken in
// chief, `premise_turn_begin_wait_s` defaulted in the agent — is proved in each
// reader's own suite (SPEC-064 ### CDT-905, SPEC-065 ### CDT-909).

// writeRoot plants one record root holding body at RelPath (body "" writes no
// file at all) and answers the seam pinned to it.
func writeRoot(t *testing.T, body string) func() (string, error) {
	t.Helper()
	root := t.TempDir()
	if body != "" {
		path := filepath.Join(root, filepath.FromSlash(RelPath))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return func() (string, error) { return root, nil }
}

func TestTheProjectConfigReadsTheRecordRootsFile(t *testing.T) {
	t.Run("a readable file decodes its top-level keys", func(t *testing.T) {
		doc, cause := Read(writeRoot(t, `{"schema": 1, "phone_sid": "ops", "x": 45}`))
		if cause != "" {
			t.Fatalf("the reading answered the cause %q, want a clean read", cause)
		}
		for _, key := range []string{"schema", "phone_sid", "x"} {
			if _, has := Value(doc, key); !has {
				t.Errorf("the document carries no %q key: %+v", key, doc)
			}
		}
	})

	t.Run("an absent file is nothing set, not a failure", func(t *testing.T) {
		doc, cause := Read(writeRoot(t, ""))
		if cause != "" || doc != nil {
			t.Errorf("the reading = %+v with cause %q, want no document and no cause",
				doc, cause)
		}
	})

	t.Run("a file holding a bare null is nothing set", func(t *testing.T) {
		doc, cause := Read(writeRoot(t, "null"))
		if cause != "" || doc != nil {
			t.Errorf("the reading = %+v with cause %q, want no document and no cause",
				doc, cause)
		}
	})

	t.Run("an unreadable file names the path", func(t *testing.T) {
		// A directory in the file's place is unreadable to every user, root
		// included — a chmod 000 file is not.
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(RelPath)), 0o755); err != nil {
			t.Fatal(err)
		}
		_, cause := Read(func() (string, error) { return root, nil })
		if !strings.Contains(cause, RelPath) || !strings.Contains(cause, "is unreadable") {
			t.Errorf("the cause %q names no unreadable %s", cause, RelPath)
		}
	})

	t.Run("invalid JSON names the path", func(t *testing.T) {
		_, cause := Read(writeRoot(t, `{ not json`))
		if !strings.Contains(cause, RelPath) || !strings.Contains(cause, "is not valid JSON") {
			t.Errorf("the cause %q names no invalid JSON in %s", cause, RelPath)
		}
	})

	t.Run("an unreadable record root names the seam", func(t *testing.T) {
		_, cause := Read(func() (string, error) { return "", os.ErrPermission })
		if !strings.Contains(cause, "the record root is unreadable") {
			t.Errorf("the cause %q names no unreadable record root", cause)
		}
	})
}

func TestAKeyNamedWithABareNullIsAbsent(t *testing.T) {
	doc, cause := Read(writeRoot(t, `{"phone_sid": null, "runner": "native"}`))
	if cause != "" {
		t.Fatalf("the reading answered the cause %q, want a clean read", cause)
	}
	if raw, has := Value(doc, "phone_sid"); has || raw != nil {
		t.Errorf("a null key answers %s with has=true, want an absent key", raw)
	}
	if raw, has := Value(doc, "runner"); !has || string(raw) != `"native"` {
		t.Errorf("Value(runner) = %s, %v, want the raw value and has=true", raw, has)
	}
	if _, has := Value(doc, "no_such_key"); has {
		t.Error("a key the file never names answers has=true")
	}
}
