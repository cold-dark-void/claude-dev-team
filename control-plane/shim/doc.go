// Package shim is the per-run process supervisor of SPEC-044 CDT-829: the
// containerd-shim shape, one short-lived supervisor process per run.
//
// The word shim here is a process supervisor, not the glossary's Deprecation
// stub: CONTEXT.md lists "shim" as an avoided alias for a command file that
// prints its replacement. Nothing in this package is a command file. The
// distinction is restated wherever the word appears in this package.
//
// Why it exists: the unit's KillMode=control-group kills every process in the
// chiefd cgroup on restart, and chiefd holds the ACP stdio pipes, so a
// restart takes a live run's session client with it. The shim answers both
// halves: chiefd launches it inside its own transient systemd scope, so the
// shim and the runner it owns live outside chiefd's cgroup, and the shim
// exposes one local Unix socket per run that a restarted chiefd reconnects to
// and reattaches through as the session's client (SPEC-044 CDT-829 AC1/AC2).
//
// The socket contract (AC7): one socket under the run store's per-run
// directory, mode 0600 in a 0700 directory, no network listener, one pinned
// protocol version (ProtocolVersion), and only the run's stdio stream plus the
// stop/steer verbs and the boundary report of SPEC-054 AC4. No credential
// crosses it — the spawn spec, which is the only thing that carries the run's
// environment, travels on the shim's stdin pipe at launch and is never written
// to disk.
package shim
