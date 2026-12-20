package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The record modes of the systemd-run stand-in: what the script appends to its
// record file for every invocation.
const (
	// SystemdRunQuiet records nothing — the fixture only has to exec the command.
	SystemdRunQuiet = ""
	// SystemdRunRecordArgv appends every argument of every invocation, one per
	// line, so a test reads the argv the launcher was given.
	SystemdRunRecordArgv = "argv"
	// SystemdRunRecordUnit appends the unit it was asked to create: one
	// `SCOPE <unit>` line per launch and one `RUN <unit>` line for the
	// launcher's availability probe, which carries no `--` and scopes nothing.
	SystemdRunRecordUnit = "unit"
)

// SystemdRun writes the systemd-run stand-in as <dir>/systemd-run (dir is
// created) and answers the script's path. It answers the launcher's
// availability probe and execs the command after the `--` separator, so the
// whole launch path — the probe, the unit argv, the spec on the pipe — runs
// with no systemd manager and scopes no process. record is the file the script
// appends to and mode its record shape; SystemdRunQuiet records nothing.
func SystemdRun(t *testing.T, dir, record, mode string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create %s: %v", dir, err)
	}
	head := ""
	probe := "  exit 0"
	tail := ""
	switch mode {
	case SystemdRunQuiet:
	case SystemdRunRecordArgv:
		head = fmt.Sprintf("printf '%%s\\n' \"$@\" >> '%s'\n", record)
	case SystemdRunRecordUnit:
		probe = fmt.Sprintf("  printf 'RUN %%s\\n' \"$unit\" >> '%s'\n  exit 0", record)
		tail = fmt.Sprintf("printf 'SCOPE %%s\\n' \"$unit\" >> '%s'\n", record)
	default:
		t.Fatalf("unknown systemd-run record mode %q", mode)
	}
	script := filepath.Join(dir, "systemd-run")
	body := fmt.Sprintf(`#!/bin/sh
# The shared systemd-run stand-in: it records what it was asked to create, then
# execs the command after the -- separator. The launcher's availability probe
# carries no --, so it answers the probe and scopes nothing.
%sunit=''
while [ $# -gt 0 ]; do
  case "$1" in
    --unit=*) unit=${1#--unit=} ;;
    --) shift; break ;;
  esac
  shift
done
if [ $# -eq 0 ]; then
%s
fi
%sexec "$@"
`, head, probe, tail)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write the fixture systemd-run: %v", err)
	}
	return script
}
