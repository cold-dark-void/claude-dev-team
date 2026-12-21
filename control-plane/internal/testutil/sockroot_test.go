package testutil

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// deepTmpdir is a council-shaped temp root: the verify recipe sets TMPDIR to a
// mktemp -d "$CACHE_DIR/verify.XXXXXX" directory, tens of bytes deep, and every
// fixture path inherits that depth.
func deepTmpdir(t *testing.T) string {
	t.Helper()
	deep := filepath.Join(t.TempDir(), "council-cache-ABCDEFGH", "verify.ABCDEFGH",
		"nested-verify-directory", "one-more-nested-directory")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	return deep
}

// SPEC-060 CDT-866 AC2: the root comes from the shortest writable temp root, so
// a deep $TMPDIR never reaches the socket path, and the socket binds.
func TestSocketRootFitsTheSockaddrUnLimitUnderADeepTmpdir(t *testing.T) {
	deep := deepTmpdir(t)
	t.Setenv("TMPDIR", deep)

	dir := SocketRoot(t, "shim.sock", "live.sock")
	if strings.HasPrefix(dir, deep) {
		t.Errorf("the socket root %q rides the deep $TMPDIR %q", dir, deep)
	}
	sock := filepath.Join(dir, "live.sock")
	if len(sock) >= MaxSocketPathLen {
		t.Fatalf("socket path %q is %d bytes, the sockaddr_un limit is %d",
			sock, len(sock), MaxSocketPathLen)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("bind %s (%d bytes): %v", sock, len(sock), err)
	}
	_ = l.Close()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat the socket root: %v", err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Errorf("the socket root mode = %v, want 0700", fi.Mode().Perm())
	}
}

// The sweep's MROOT-shaped fixtures bind at shim.SocketPath, which carries the
// whole record root: the root reserves the shim store's width, pinned to the
// production builder by the shim suite, so a fixture's run id never outgrows it.
func TestShimRecordRootKeepsTheRunSocketBindable(t *testing.T) {
	t.Setenv("TMPDIR", deepTmpdir(t))
	root := ShimRecordRoot(t)
	t.Setenv("DEVTEAM_MROOT", root)

	for _, runID := range []string{"r-live", "CDT-829", "orchestrate-CDT-874-C5-AC1"} {
		fits, path := shim.SocketPathFits(runID)
		if !fits {
			t.Errorf("SocketPathFits(%q) = %s, want bindable under root %q", runID, path, root)
			continue
		}
		if _, err := shim.MakeRunDir(runID); err != nil {
			t.Errorf("create the run dir of %q: %v", runID, err)
			continue
		}
		l, err := net.Listen("unix", path)
		if err != nil {
			t.Errorf("bind %s (%d bytes): %v", path, len(path), err)
			continue
		}
		_ = l.Close()
	}
}

// The fail-closed half of AC2: when nothing fits, the helper names the
// condition instead of handing back a path that cannot bind.
func TestSocketRootRefusesWhenNoRootFits(t *testing.T) {
	_, err := socketRoot(2 * MaxSocketPathLen)
	if err == nil {
		t.Fatal("a socket wider than the limit answered a root")
	}
	if !strings.Contains(err.Error(), "no writable temp root fits a unix socket") {
		t.Errorf("refusal = %v, want it to name the unbindable temp root", err)
	}
}
