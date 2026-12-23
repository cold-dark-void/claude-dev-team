// Package sessiontree resolves the on-disk session tree a host writes: the
// layout, the path guards, and the size read every session-tree consumer
// shares (SPEC-044 ### CDT-859 AC1, ### CDT-889 AC1). The Chief reads it for a
// run's transcript, helper agents, and liveness; the Agent reads it to size a
// `session/load` reload bound. Both ride the one resolver here.
package sessiontree

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Grok is the host whose session tree this package resolves; the host names
// travel as plain strings so an agent that never imports the host adapter can
// read the tree too.
const Grok = "grok"

// Roots locates the host session trees: the user's home (where every host
// writes its session state) and the working directory the runs share (the
// trees are keyed by it). Callers pass their own pair, so a test points the
// read at a fixture home and the service reads the real ones.
type Roots struct {
	Home func() (string, error)
	Cwd  func() (string, error)
}

// Default is the real pair: the process home and the process working directory.
var Default = Roots{Home: os.UserHomeDir, Cwd: os.Getwd}

// MaxTreeFiles bounds the size walk: a tree with more files than this reports
// the bytes of the first MaxTreeFiles of them, so one size read is bounded work
// and never an unbounded walk of a host tree.
const MaxTreeFiles = 4096

// SanitizeSessionID keeps a journaled session id usable as a path segment:
// the id comes from host output, so anything that can name a parent directory,
// a separator, or a glob pattern is refused.
func SanitizeSessionID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\*?[]`) {
		return ""
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '.' || r == '_' || r == '-') {
			return ""
		}
	}
	return id
}

// URLPathEscape is the Grok sessions key: the cwd percent-encoded, with every
// separator as %2F ("/home/u" is "%2Fhome%2Fu").
func URLPathEscape(cwd string) string { return strings.ReplaceAll(cwd, "/", "%2F") }

// Within reports whether path sits at or under root. Both sides are made
// absolute and cleaned, so a cwd that carries a ".." segment cannot escape the
// host's session tree.
func Within(root, path string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	return absPath == absRoot ||
		strings.HasPrefix(absPath, absRoot+string(os.PathSeparator))
}

// GrokPath resolves one path under the Grok session tree this read pins:
//
//	~/.grok/sessions/<url-encoded cwd>/<session id>/<parts…>
//
// It is the guard block every Grok session read shares — the sanitized id, the
// readable roots, the Grok layout, and the `Within` check on the session root —
// so the transcript, the helper-agent tree, the session directory, and the
// reload-bound size read never carry copies of it. `tree` names the tree in the
// host reason and `pathName` names the resolved path in the escape reason, so
// each read answers in its own words. An empty path is the reason answer: a
// missing, unreadable, or escaping tree is a reason, never an error.
func GrokPath(host, sessionID, tree, pathName string, roots Roots,
	parts ...string) (path, reason string) {
	id := SanitizeSessionID(sessionID)
	if id == "" {
		return "", fmt.Sprintf("the journaled session id %q is not a usable path segment", sessionID)
	}
	home, err := roots.Home()
	if err != nil {
		return "", fmt.Sprintf("the host home directory is unreadable: %v", err)
	}
	cwd, err := roots.Cwd()
	if err != nil {
		return "", fmt.Sprintf("the working directory is unreadable: %v", err)
	}
	if host != Grok {
		return "", fmt.Sprintf("%s carries no %s in the layout this read pins", host, tree)
	}
	root := filepath.Join(home, ".grok", "sessions")
	path = filepath.Join(append([]string{root, URLPathEscape(cwd), id}, parts...)...)
	if !Within(root, path) {
		return "", fmt.Sprintf("the resolved %s %s escapes %s", pathName, path, root)
	}
	return path, ""
}

// GrokSessionDir is one Grok session's own directory, resolved through the
// shared guards with the session tree's own reason words.
func GrokSessionDir(host, sessionID string, roots Roots) (dir, reason string) {
	return GrokPath(host, sessionID, "session tree", "session directory", roots)
}

// TreeStat is the standing check every Grok session-tree read shares: the
// resolved directory exists and is a directory. `tree` names the tree in the
// missing answer and `pathName` names the path in the not-a-directory answer,
// so the session directory and the helper-agent tree each answer in their own
// words (SPEC-003 copy-extract, the CDT-859 re-review). An empty path is the
// reason answer: a missing tree is a reason, never an error.
func TreeStat(dir, tree, pathName string) (string, string) {
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Sprintf("no %s at %s: %v", tree, dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Sprintf("the %s %s is not a directory", pathName, dir)
	}
	return dir, ""
}

// SessionDirBytes is the on-disk size of one resolved session tree: the bytes
// of its regular files, counted to MaxTreeFiles. The size is monotone in what
// the host has written, so a bigger session never reads as smaller. An
// unreadable tree is the error answer — the caller names it and falls back to
// its own default (SPEC-044 ### CDT-889 AC1).
func SessionDirBytes(dir string) (int64, error) {
	var total int64
	count := 0
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		if count++; count >= MaxTreeFiles {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}
