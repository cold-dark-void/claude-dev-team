package testutil

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// MaxSocketPathLen is the sockaddr_un limit: a unix socket path at or past it
// cannot be bound or dialed. shim.maxSocketPathLen is the production reading of
// the same limit; this is the fixture's, kept here so the helper stands alone.
const MaxSocketPathLen = 108

// socketRootPrefix keeps the generated directory name short.
const socketRootPrefix = "sk"

// shimRecordRootRunID is the run id ShimRecordRoot reserves room for: longer
// than any run id a fixture names (the <ticket>.<suffix> and <slug>-<n> shapes).
const shimRecordRootRunID = "0123456789012345678901234567890123"

// shimStoreRel is the shim root under a record root — the fixture's mirror of
// shim.storeRelPath. testutil cannot import shim (the shim suite imports
// testutil), so TestShimSocketSuffixMatchesTheShimBuilder in the shim suite
// pins this copy to the production builder.
const shimStoreRel = ".claude/runs/shim"

// ShimSocketSuffix is the path shim.SocketPath binds below a record root:
// <root>/.claude/runs/shim/<run id>/shim.sock. A fixture whose socket comes
// from the shim reserves this width, since the path carries the whole root.
func ShimSocketSuffix(runID string) string {
	return filepath.Join(shimStoreRel, runID, "shim.sock")
}

// SocketRoot returns a fresh private directory that carries a unix socket at
// <root>/<suffix> under the sockaddr_un limit for ANY $TMPDIR length. It is the
// one socket-root fixture under control-plane/**: a fixture that binds under
// t.TempDir() inherits $TMPDIR's depth, and the council's verify recipe sets
// TMPDIR to a 43-byte directory, so Go's per-test directory pushes the socket
// path past 108 bytes and net.Listen fails "bind: invalid argument" while the
// readiness loop dials to its deadline.
//
// Candidates are tried shortest-first, so the answer is the shortest writable
// temp root; a root whose probe socket of the reserved width will not bind is
// removed and the next candidate is tried. When none fits the test fails with
// the named message — never a silent long path.
//
// suffixes names every socket the fixture binds below the root and the longest
// of them reserves the space. The directory is created 0700 (the mode the
// sockets need) and is removed on the test's cleanup.
func SocketRoot(t *testing.T, suffixes ...string) string {
	t.Helper()
	reserve := 0
	for _, s := range suffixes {
		if n := len(strings.Trim(s, "/")); n > reserve {
			reserve = n
		}
	}
	dir, err := socketRoot(reserve)
	if err != nil {
		t.Fatalf("testutil: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// ShimRecordRoot is the record root of a fixture whose socket comes from
// shim.SocketPath: that path carries the whole record root
// (<root>/.claude/runs/shim/<run id>/shim.sock), so a deep $TMPDIR is what
// pushes it over the limit.
func ShimRecordRoot(t *testing.T) string {
	t.Helper()
	return SocketRoot(t, ShimSocketSuffix(shimRecordRootRunID))
}

// socketRoot answers a fresh private directory under the shortest writable temp
// root that leaves room for a socket name of reserve bytes below it. The
// candidate list is finite and no candidate is retried, so the loop ends on
// every path; a directory that fails the probe is removed before the next one.
func socketRoot(reserve int) (string, error) {
	// The probe's name is a width stand-in, not the name the fixture binds: it
	// reserves reserve bytes plus the ".sock" tail, so the answer is a root that
	// is at least 5 bytes roomier than the suffix the caller named.
	probe := strings.Repeat("s", reserve) + ".sock"
	tried := make([]string, 0, 5)
	for _, cand := range tempRoots() {
		tried = append(tried, cand)
		dir, err := os.MkdirTemp(cand, socketRootPrefix)
		if err != nil {
			continue // the candidate is absent or not writable
		}
		if len(dir)+1+len(probe) < MaxSocketPathLen {
			path := filepath.Join(dir, probe)
			ln, lerr := net.Listen("unix", path)
			if lerr == nil {
				_ = ln.Close()
				_ = os.Remove(path)
				return dir, nil
			}
		}
		_ = os.RemoveAll(dir)
	}
	return "", fmt.Errorf("no writable temp root fits a unix socket: %d bytes are "+
		"needed below the root, the sockaddr_un limit is %d; tried %s",
		len(probe), MaxSocketPathLen, strings.Join(tried, ", "))
}

// tempRoots lists the candidate temp roots, shortest first: the process temp
// dir, its top component (the shape os.TempDir answers under a deep $TMPDIR),
// then the standard short temp roots. Duplicates are dropped; a host without
// one of the standard roots simply fails to create a directory there.
func tempRoots() []string {
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		for _, e := range out {
			if e == p {
				return
			}
		}
		out = append(out, p)
	}
	td := filepath.Clean(os.TempDir())
	add(td)
	if i := strings.Index(td[1:], "/"); i >= 0 {
		add(td[:1+i])
	}
	add("/tmp")
	add("/dev/shm")
	add("/var/tmp")
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) < len(out[j]) })
	return out
}
