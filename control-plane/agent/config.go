package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter/hostset"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/projectconfig"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
)

// EnvRunner overrides the runner selection outright, the $LINEAR_SYNC
// per-invocation override of skills/backlog/linear-gate.sh.
const EnvRunner = "DEVTEAM_RUNNER"

// configRelPath is the node config under $MROOT. It carries the per-node
// runner selection. .gitignore carries the same pattern: it is node state,
// never committed.
const configRelPath = ".claude/dev-team/node.json"

// PremiseTurnBeginWaitKey is the top-level integer key of the premise's
// turn-witness window, in whole seconds ≥ 1 (SPEC-065 ### CDT-909 AC1). It is
// named here so the diagnostic and the docs name the same key the reader reads.
const PremiseTurnBeginWaitKey = "premise_turn_begin_wait_s"

// maxPremiseTurnBeginWaitSeconds is the ceiling of the same key: one day. A
// premise window is a startup bound, and a value past a day is a mis-set knob,
// so it takes the invalid-value note. The ceiling also keeps the seconds →
// duration multiply inside int64 nanoseconds: unbounded, the multiply wraps
// silently to a negative bound.
const maxPremiseTurnBeginWaitSeconds = int64(24 * 60 * 60)

// RunnerType names a runner the node can select. The set is closed; the
// native runner is the first built and the default once a selection exists.
type RunnerType string

// RunnerNative is the native runner: the agent session is a process on the
// node's own OS, using the installed host CLIs and their logins.
const RunnerNative RunnerType = "native"

// RunnerContainer is the container runner: the agent session is one
// container per run, with the run's worktree bind-mounted at its host path.
// The node agent holds the Docker socket — the only component that does —
// and the session container never sees it (control-plane/agent/container.go).
const RunnerContainer RunnerType = "container"

// KnownRunners is the closed selection set, in selection order. The native
// runner stays first and remains the default once a selection exists.
var KnownRunners = []RunnerType{RunnerNative, RunnerContainer}

// ValidRunner reports whether t names a runner the node can run.
func ValidRunner(t RunnerType) bool {
	for _, v := range KnownRunners {
		if v == t {
			return true
		}
	}
	return false
}

// RunnerTypeList is the closed selection set, for a status surface.
func RunnerTypeList() []string {
	parts := make([]string, 0, len(KnownRunners))
	for _, r := range KnownRunners {
		parts = append(parts, string(r))
	}
	return parts
}

// Selection sources, reported by Config.Source.
const (
	SourceEnv      = "env"
	SourceNodeConf = "node.json"
	SourceNone     = "none"
)

// Config is the resolved node configuration. A Config with an empty Runner
// starts no run: the fail-closed rule.
type Config struct {
	// Runner is the selected runner, or "" when the node has none.
	Runner RunnerType
	// Command is the host CLI the runner spawns per run slot, when the node
	// config names one. The start verb's --command overrides it.
	Command string
	// Source is where the selection came from: env, node.json, or none.
	Source string
	// Raw is the selection value exactly as read, before the closed-set
	// check. A status surface shows it, so a typo is visible.
	Raw string
	// Path is the config file consulted.
	Path string
	// PremiseTurnBeginWait is the premise's turn-witness window read from the
	// project config beside node.json; 0 is the shipped default
	// (DefaultPremiseTurnBeginWait). SPEC-065 ### CDT-909 AC1.
	PremiseTurnBeginWait time.Duration
	// PremiseTurnBeginWaitNote is the one diagnostic a premise-bound reading
	// that resolved to the default owes the operator; "" is a clean reading.
	PremiseTurnBeginWaitNote string
}

// Selected reports whether the node has a runner selection.
func (c Config) Selected() bool { return c.Runner != "" }

// Load resolves the node config: the runner key of
// $MROOT/.claude/dev-team/node.json, overridden by $DEVTEAM_RUNNER. It is the
// C7 pattern of skills/backlog/linear-gate.sh: first hit wins, one reader, and
// every unrecognised value resolves to no selection — a node that cannot name
// a runner starts no run. This package is the key's single reader. The
// command key of the config stands under either source: the env override
// selects the runner, the node config still names the host CLI.
//
// The record root comes through the mroot seam — journal.MROOT in production, a
// fixed directory in a proof. Load is also the single reader of the project
// config's `premise_turn_begin_wait_s` beside node.json (SPEC-065 ### CDT-909
// AC1): that reading never refuses a selection, and a value it cannot use
// resolves to the default with the one note the caller prints.
func Load(getenv func(string) string, mroot func() (string, error)) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if mroot == nil {
		mroot = journal.MROOT
	}
	mrootDir, err := mroot()
	if err != nil {
		return Config{}, err
	}
	path := filepath.Join(mrootDir, configRelPath)

	cfg := Config{Path: path, Source: SourceNone}
	cfg.PremiseTurnBeginWait, cfg.PremiseTurnBeginWaitNote = resolvePremiseTurnBeginWait(mroot)
	raw, cmd, err := readNodeConfig(path)
	if err != nil {
		// An unreadable or malformed config is a node with no selection, the
		// C7 ruling (junk resolves off). The raw text stays visible so a
		// status surface can show why.
		cfg.Raw = raw
		return cfg, nil
	}
	cfg.Raw, cfg.Command = raw, cmd
	if ValidRunner(RunnerType(raw)) {
		cfg.Runner = RunnerType(raw)
		cfg.Source = SourceNodeConf
	}

	if envRaw := strings.TrimSpace(getenv(EnvRunner)); envRaw != "" {
		cfg.Raw, cfg.Source = envRaw, SourceEnv
		if ValidRunner(RunnerType(envRaw)) {
			cfg.Runner = RunnerType(envRaw)
		} else {
			cfg.Runner = ""
		}
	}
	return cfg, nil
}

// nodeConfigFile is the closed config shape: the runner selection and the
// host CLI command. An unknown key is a broken file, not an extension (the
// spool.parseLine rule).
type nodeConfigFile struct {
	Runner  string `json:"runner"`
	Command string `json:"command"`
}

// readNodeConfig returns the runner value and the command of the node config.
// A missing file is a node with no selection, not an error. raw is the text
// that was read, for the status surface.
func readNodeConfig(path string) (raw, command string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", nil
		}
		return "", "", fmt.Errorf("agent: read %s: %w", path, err)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var cfg nodeConfigFile
	if err := dec.Decode(&cfg); err != nil {
		return strings.TrimSpace(string(data)), "", fmt.Errorf("agent: %s is not a valid node config: %w", path, err)
	}
	return cfg.Runner, cfg.Command, nil
}

// resolvePremiseTurnBeginWait reads the premise's turn-witness window from the
// project config at the record root (SPEC-065 ### CDT-909 AC1): the top-level
// integer `premise_turn_begin_wait_s`, whole seconds ≥ 1 and within one day. The
// mroot argument is the record-root seam — journal.MROOT in production, a fixed
// directory in a proof.
//
// The file read, the decode, and the causes a config that cannot be read answer
// are the shared shell (control-plane/projectconfig, the same one
// control-plane/chief reads `phone_sid` through); this package owns the key, its
// validation, and its policy.
//
// It answers the bound and one diagnostic note, and it never answers an error:
// an absent file, an absent key, a null, and an empty string answer the default
// (0, "") — the value Agent.premiseTurnBeginWait resolves to
// DefaultPremiseTurnBeginWait from. An unreadable record root, an unreadable
// file, invalid JSON, a non-integer, a value below 1, and a value past the
// one-day ceiling answer the default plus one note naming the key. A chiefd that
// cannot read its own bound supervises on the shipped one: this reading refuses
// no start and halts no run.
func resolvePremiseTurnBeginWait(mroot func() (string, error)) (time.Duration, string) {
	doc, cause := projectconfig.Read(mroot)
	if cause != "" {
		return 0, premiseTurnBeginWaitNote(cause)
	}
	raw, has := projectconfig.Value(doc, PremiseTurnBeginWaitKey)
	if !has || string(raw) == `""` {
		return 0, ""
	}
	var seconds int64
	if err := json.Unmarshal(raw, &seconds); err != nil {
		return 0, premiseTurnBeginWaitNote("the value is not an integer number of seconds")
	}
	if seconds < 1 {
		return 0, premiseTurnBeginWaitNote(
			fmt.Sprintf("the value %d is below the one second it must be at", seconds))
	}
	if seconds > maxPremiseTurnBeginWaitSeconds {
		return 0, premiseTurnBeginWaitNote(fmt.Sprintf(
			"the value %d is past the one-day ceiling of %d seconds",
			seconds, maxPremiseTurnBeginWaitSeconds))
	}
	return time.Duration(seconds) * time.Second, ""
}

// premiseTurnBeginWaitNote is the one diagnostic line a premise-bound reading
// that resolved to the default owes the operator (SPEC-065 ### CDT-909 AC1).
func premiseTurnBeginWaitNote(cause string) string {
	return fmt.Sprintf("agent: %s of %s is ignored — %s; the premise turn-begin window "+
		"stays %s (SPEC-065 ### CDT-909)", PremiseTurnBeginWaitKey, projectconfig.RelPath,
		cause, DefaultPremiseTurnBeginWait)
}

// DefaultGrokSessionWait is the fresh session/new bound for Grok. Other hosts
// keep DefaultPremiseSessionWait; session/load keeps its own sized bound.
const DefaultGrokSessionWait = 120 * time.Second

// HostSessionWaitDefault is the fresh session/new default for one host. The
// version endpoint and the start path both call it so Grok's 120 s default has
// one home; session/load keeps its own sized bound.
func HostSessionWaitDefault(host string) time.Duration {
	if host == string(hostset.HostGrok) {
		return DefaultGrokSessionWait
	}
	return DefaultPremiseSessionWait
}

// startSessionWait resolves the fresh session/new bound for one start. The
// shared queue reader owns Model-map precedence and invalid-value policy. An
// explicit PremiseSessionWait is the test/default seam and takes precedence
// over the map, including Grok's 120 s default; a session/load start returns 0
// so reloadBoundOf alone sizes it.
func (a *Agent) startSessionWait(req StartRequest) time.Duration {
	if req.SessionRoute == sessionLoadFrameName {
		return 0
	}
	if a.PremiseSessionWait > 0 {
		return a.PremiseSessionWait
	}
	wait, note := queue.ResolveHostSessionWaitDuration(journal.MROOT,
		func() string { return os.Getenv("HOME") }, req.Host, HostSessionWaitDefault(req.Host))
	a.noteSessionWait(note)
	return wait
}

// noteSessionWait prints at most one Model-map wait diagnostic per Agent. The
// reading is best-effort: a bad bound never refuses a start.
func (a *Agent) noteSessionWait(note string) {
	if note == "" {
		return
	}
	a.sessionNoteMu.Lock()
	defer a.sessionNoteMu.Unlock()
	if a.sessionNote != "" {
		return
	}
	a.sessionNote = note
	out := a.Diagnostics
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintln(out, note)
}

// noteSessionWaitConfig surfaces an invalid stored wait at construction, just
// like the premise turn-begin config note, without making construction fail.
func (a *Agent) noteSessionWaitConfig() {
	for _, host := range hostset.Hosts {
		_ = a.startSessionWait(StartRequest{Host: string(host)})
	}
}
