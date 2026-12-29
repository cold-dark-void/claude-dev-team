// Package hostset owns the closed host set shared by the agent and hostadapter
// packages. hostadapter imports agent, so this leaf package keeps the canonical
// list available to both without an import cycle.
package hostset

// Host is one agent host of the capability matrix.
type Host string

// The matrix hosts, in matrix order.
const (
	HostClaudeCode Host = "claude-code"
	HostGrok       Host = "grok"
	HostOmp        Host = "omp"
	HostMiniSwe    Host = "mini-swe"
)

// Hosts is the closed host set, in matrix order.
var Hosts = []Host{HostClaudeCode, HostGrok, HostOmp, HostMiniSwe}
