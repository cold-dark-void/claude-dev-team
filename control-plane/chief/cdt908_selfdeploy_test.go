package chief

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// SPEC-063 ### CDT-908 AC1/AC2/AC3 — the deploy child's environment and record
// ---------------------------------------------------------------------------
//
// The node's chiefd unit carries
// PATH=/home/devteam/.grok/bin:/home/devteam/.local/bin:/usr/local/bin:/usr/bin
// with KillMode=control-group (SPEC-063 § "CDT-908 service PATH, cgroup, log,
// and external deploy"): a setup.sh child started from that service finds
// neither /usr/sbin (this node's `go`) nor $HOME/bin (this node's `docker`), and
// dies with the unit it was spawned from. These pins run the real lookup over
// real directories and the real argv the seam builds; no systemd unit and no
// setup.sh start here — the throwaway-unit proof is the CDT-908 lane's.

// cdt908ServicePATH is the unit's service PATH, verbatim from the spec's
// scope-time reading of the live unit.
const cdt908ServicePATH = "/home/devteam/.grok/bin:/home/devteam/.local/bin:" +
	"/usr/local/bin:/usr/bin"

// cdt908LoginOnlyTool writes one executable into one directory and returns the
// dir — the fixture's "a required tool exists only in a login-only directory".
func cdt908LoginOnlyTool(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return dir
}

// withRequiredTools swaps the required-tool set for one pin and restores it.
func withRequiredTools(t *testing.T, tools ...string) {
	t.Helper()
	saved := deployRequiredTools
	t.Cleanup(func() { deployRequiredTools = saved })
	deployRequiredTools = tools
}

// AC1: the deploy child finds every tool it needs under the unit's service PATH.
// The child's PATH is the service PATH plus the login dirs it lacks, and the
// proof is a tool that exists in no directory of the service PATH — $HOME/bin,
// where this node's docker stands.
func TestTheDeployChildFindsEveryToolUnderTheServicePath(t *testing.T) {
	home := t.TempDir()
	loginOnly := filepath.Join(home, "bin")
	if err := os.MkdirAll(loginOnly, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", loginOnly, err)
	}
	// `docker` is this node's login-only tool; `chiefctl` is its fixture twin, so
	// the pin holds on a host that carries go and git in /usr/bin.
	for _, tool := range []string{"docker", "chiefctl"} {
		path := filepath.Join(loginOnly, tool)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	withRequiredTools(t, "docker", "chiefctl")

	// The pre-fix reading, named as the control: under the unit's own PATH the
	// child resolves neither tool, and setup.sh dies on `command not found`.
	underServicePATH := missingTools(cdt908ServicePATH, pathIsExec)
	if strings.Join(underServicePATH, ",") != "docker,chiefctl" {
		t.Fatalf("tools unresolved under the service PATH = %v, want docker and chiefctl "+
			"(the CDT-908 defect, AC1)", underServicePATH)
	}

	childPATH := loginEquivalentPath(cdt908ServicePATH, home, pathIsDir)
	if missing := missingTools(childPATH, pathIsExec); len(missing) > 0 {
		t.Errorf("tools unresolved under the child's PATH = %v, want none (AC1)", missing)
	}
	// The login dirs are appended: the unit's own dirs keep precedence, so a tool
	// the service already resolves is never shadowed by a login-shell copy.
	if !strings.HasPrefix(childPATH, cdt908ServicePATH) {
		t.Errorf("the child's PATH = %q, want the service PATH first (AC1)", childPATH)
	}
	// A login dir already on PATH is named once, and a dir that does not exist is
	// never named at all.
	if got := loginEquivalentPath(cdt908ServicePATH+":"+home+"/bin", home, pathIsDir); strings.Count(got, home+"/bin") != 1 {
		t.Errorf("the child's PATH = %q, want one entry for an existing login dir (AC1)",
			got)
	}
	if got := loginEquivalentPath("/usr/bin", filepath.Join(home, "absent"), pathIsDir); strings.Contains(got, "absent") {
		t.Errorf("the child's PATH = %q, want no entry for a directory that is absent",
			got)
	}
	// A non-executable file on PATH is no tool: preflight.sh's reading.
	withRequiredTools(t, "docker")
	dir := cdt908LoginOnlyTool(t, "docker")
	if err := os.Chmod(filepath.Join(dir, "docker"), 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if missing := missingTools(cdt908ServicePATH+":"+dir, pathIsExec); len(missing) != 1 ||
		missing[0] != "docker" {
		t.Errorf("the non-executable file resolved as a tool: missing = %v (AC1)", missing)
	}
}

// AC1: the spawn supplies that PATH to the child, so setup.sh resolves docker,
// go, systemctl, and curl by name with no login shell behind it.
func TestTheDeploySeamHandsTheChildALoginEquivalentPath(t *testing.T) {
	root := t.TempDir()
	mroot := t.TempDir()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "bin"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", cdt908ServicePATH)
	var child deployChild
	d := &setupDeploy{
		root:    func() (string, error) { return root, nil },
		mroot:   func() (string, error) { return mroot, nil },
		httpURL: defaultVersionURL,
		start:   func(_ context.Context, c deployChild) error { child = c; return nil },
		dirIs:   pathIsDir,
	}
	if _, err := d.Spawn(context.Background(),
		DeployRelease{Version: cdt908Version, SHA: cdt908SHA}); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	var path string
	for _, e := range child.env {
		if rest, found := strings.CutPrefix(e, "PATH="); found {
			path = rest
		}
	}
	if path == "" {
		t.Fatalf("the child's environment names no PATH: %v (AC1)", child.env)
	}
	if !strings.HasPrefix(path, cdt908ServicePATH) ||
		!strings.Contains(path, filepath.Join(home, "bin")) {
		t.Errorf("the child's PATH = %q, want the service PATH plus %s/bin (AC1)",
			path, home)
	}
}

// AC3/AC2: the child starts in a transient systemd user unit — outside
// dev-team-chiefd.service's cgroup — with stdout and stderr appended to the
// release's deploy log and its exit code stamped for the leg to read after the
// restart. The argv is the proof: the lane runs it against a throwaway unit.
func TestTheDeploySpawnArgvStartsATransientUnitWithTheDeployLog(t *testing.T) {
	child := deployChild{
		unit: "dev-team-chief-deploy-v2.10.19",
		dir:  "/record",
		log:  "/record/.claude/runs/chief/deploy/v2.10.19.log",
		exit: "/record/.claude/runs/chief/deploy/v2.10.19.exit",
		env:  []string{"PATH=/usr/bin:" + "/home/devteam/bin"},
		argv: []string{"timeout", "900", "bash", "/checkout/skills/control-plane/setup.sh"},
	}
	got := strings.Join(deployUnitArgv(child), "\n")
	for _, want := range []string{
		"systemd-run", "--user", "--collect",
		"--unit=dev-team-chief-deploy-v2.10.19",
		"--property=StandardOutput=append:/record/.claude/runs/chief/deploy/v2.10.19.log",
		"--property=StandardError=append:/record/.claude/runs/chief/deploy/v2.10.19.log",
		"--setenv=" + deployExitEnv +
			"=/record/.claude/runs/chief/deploy/v2.10.19.exit",
		"--setenv=PATH=/usr/bin:/home/devteam/bin",
		// The unit starts in the record root: a transient user unit starts in
		// $HOME, where no control-plane/go.mod resolves (AC1/AC3).
		"--property=WorkingDirectory=/record",
		"--",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the systemd-run argv names no %q (AC2/AC3):\n%s", want, got)
		}
	}
	// The child's argv rides behind `--` as argv, never as assembled shell text.
	if !strings.Contains(got, "bash\n-c\n"+deployChildScript) {
		t.Errorf("the child argv = %q, want the wrapper that stamps the exit code", got)
	}
	for _, token := range child.argv {
		if !strings.Contains(got, token) {
			t.Errorf("the systemd-run argv loses the child token %q (AC2)", token)
		}
	}
	if strings.Contains(deployChildScript, "/home/devteam/bin") ||
		strings.Contains(deployChildScript, child.log) {
		t.Error("the wrapper script embeds a value that belongs in argv")
	}
	// A child with no argv, no unit, and no log starts nothing.
	if err := startDetachedUnit(context.Background(), deployChild{}); err == nil {
		t.Error("an empty deploy child started")
	}
	// A record root that names no directory names no WorkingDirectory: the
	// property is absent, never an empty value systemd would refuse.
	if got := strings.Join(deployUnitArgv(deployChild{
		unit: "u", log: "/l", exit: "/e", argv: []string{"true"},
	}), "\n"); strings.Contains(got, "WorkingDirectory") {
		t.Errorf("the argv names a working directory it was never given:\n%s", got)
	}
	// systemd parses a property by word: a value with whitespace names a path the
	// unit will not open, so the spawn refuses it.
	for _, bad := range []deployChild{
		{unit: "u", log: "/a b/c.log", exit: "/e", argv: []string{"true"}},
		{unit: "u", log: "/l", exit: "/e", dir: "/a b", argv: []string{"true"}},
	} {
		if err := startDetachedUnit(context.Background(), bad); err == nil {
			t.Errorf("a deploy child with a whitespace path started: %+v", bad)
		}
	}
}

// AC1/AC3: the spawn hands the child the record root as both its working
// directory and its checkout anchor — $DEVTEAM_CP_MROOT for preflight.sh's
// checkout check and $DEVTEAM_MROOT for setup.sh's journal, plugin root, and pid
// file. Without them the install resolves no control-plane/go.mod under the
// transient unit's $HOME cwd and refuses with rc=63 before the build.
func TestTheDeploySpawnCarriesTheCheckoutRootIntoTheChild(t *testing.T) {
	root := t.TempDir()
	mroot := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", cdt908ServicePATH)
	t.Setenv("DEVTEAM_RUN_DB", filepath.Join(mroot, ".claude", "runs", "run.db"))
	var child deployChild
	d := &setupDeploy{
		root:    func() (string, error) { return root, nil },
		mroot:   func() (string, error) { return mroot, nil },
		httpURL: defaultVersionURL,
		start:   func(_ context.Context, c deployChild) error { child = c; return nil },
		dirIs:   pathIsDir,
	}
	if _, err := d.Spawn(context.Background(),
		DeployRelease{Version: cdt908Version, SHA: cdt908SHA}); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if child.dir != mroot {
		t.Errorf("the child starts in %q, want the record root %q (AC1/AC3)",
			child.dir, mroot)
	}
	for _, want := range []string{
		deployCpMrootEnv + "=" + mroot,
		deployMrootEnv + "=" + mroot,
		"DEVTEAM_RUN_DB=" + filepath.Join(mroot, ".claude", "runs", "run.db"),
	} {
		var found bool
		for _, e := range child.env {
			found = found || e == want
		}
		if !found {
			t.Errorf("the child's environment names no %q: %v (AC1)", want, child.env)
		}
	}
	// The argv carries the working directory the unit will start in.
	got := strings.Join(deployUnitArgv(child), "\n")
	if !strings.Contains(got, "--property=WorkingDirectory="+mroot) {
		t.Errorf("the systemd-run argv names no working directory in the record root "+
			"(AC3):\n%s", got)
	}
	// With no service database named, the child names none: setup.sh falls back
	// to $MROOT/.claude/runs/run.db.
	t.Setenv("DEVTEAM_RUN_DB", "  ")
	child = deployChild{}
	if _, err := d.Spawn(context.Background(),
		DeployRelease{Version: cdt908Version, SHA: cdt908SHA}); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	for _, e := range child.env {
		if strings.HasPrefix(e, "DEVTEAM_RUN_DB=") {
			t.Errorf("an unset service database was forwarded: %v (AC1)", child.env)
		}
	}
}

// AC1: one login-path policy, two implementations. The Go dirs and units.sh's
// lists are the same policy — bash cannot source Go and the plugin ships no
// shared data file, so the parity is pinned here (SPEC-003 copy-extract).
func TestTheLoginPathPolicyPairsTheShellLookup(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("the test cannot name its own file")
	}
	units, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "..", "..",
		"skills", "control-plane", "units.sh"))
	if err != nil {
		t.Fatalf("read units.sh: %v", err)
	}
	homeDirs := shellPathList(string(units), "CP_LOGIN_HOME_PATH_DIRS")
	systemDirs := shellPathList(string(units), "CP_LOGIN_SYSTEM_PATH_DIRS")
	if len(homeDirs) == 0 || len(systemDirs) == 0 {
		t.Fatalf("units.sh names no login path list: home=%v system=%v",
			homeDirs, systemDirs)
	}
	var wantHome []string
	for _, d := range homeDirs {
		rest, found := strings.CutPrefix(d, "$HOME/")
		if !found {
			t.Fatalf("the shell's home dir %q is not named under $HOME", d)
		}
		wantHome = append(wantHome, rest)
	}
	if strings.Join(wantHome, ",") != strings.Join(loginHomePathDirs, ",") {
		t.Errorf("the shell's home dirs = %v, Go names %v — one policy, two "+
			"implementations (AC1)", wantHome, loginHomePathDirs)
	}
	if strings.Join(systemDirs, ",") != strings.Join(loginSystemPathDirs, ",") {
		t.Errorf("the shell's system dirs = %v, Go names %v (AC1)",
			systemDirs, loginSystemPathDirs)
	}
	// The shell list drives the shell's lookup: with HOME expanded, cp_extend_path
	// appends exactly the dirs loginPathDirs names.
	if got := strings.Join(loginPathDirs("$HOME"), ","); got !=
		strings.Join(append(append([]string(nil), homeDirs...), systemDirs...), ",") {
		t.Errorf("loginPathDirs = %s, the shell lists %s (AC1)", got, homeDirs)
	}
}

// shellPathList reads one single-quoted shell list of paths out of units.sh.
func shellPathList(text, name string) []string {
	i := strings.Index(text, name+"='")
	if i < 0 {
		return nil
	}
	tail := text[i+len(name)+2:]
	end := strings.Index(tail, "'")
	if end < 0 {
		return nil
	}
	return strings.Fields(tail[:end])
}

// AC1: the tool policy covers every tool AC1 names. A tool with no fallback in
// setup.sh blocks a missing lookup; a tool AC1 names that the script covers with
// a documented fallback is named in the row and blocks nothing, and the host-
// resolved toolchain is called out by name.
func TestTheDeployToolPolicyNamesEveryToolAC1Names(t *testing.T) {
	for _, tool := range []string{"docker", "go", "systemctl", "curl", "jq",
		"sqlite3", "timeout", "bash", "git"} {
		var covered bool
		for _, r := range deployToolPolicy {
			covered = covered || r.tool == tool
		}
		if !covered {
			t.Errorf("the tool policy names no %q, which AC1 lists (AC1/AC4)", tool)
		}
	}
	if got := strings.Join(deployToolNames(true), ","); got !=
		strings.Join(deployRequiredTools, ",") {
		t.Errorf("the blocking half = %q, the preflight requires %q (AC4)",
			got, deployRequiredTools)
	}
	if got := strings.Join(deployToolNames(false), ","); got !=
		strings.Join(deployFallbackTools, ",") {
		t.Errorf("the named half = %q, the preflight names %q (AC1)",
			got, deployFallbackTools)
	}
	// Every named tool states the fallback it runs on, and the host-resolved
	// toolchain is distinguished from the blocking set.
	for _, tool := range deployFallbackTools {
		if strings.TrimSpace(deployFallbackFor(tool)) == "" {
			t.Errorf("%q is named without a fallback (AC1)", tool)
		}
	}
	note := deployFallbackFor("go")
	if !strings.Contains(note, "image") {
		t.Errorf("the host-resolved toolchain reading = %q, want the pinned image "+
			"the build runs in (AC1)", note)
	}
	if strings.Contains(deployFallbackFor("docker"), "x") ||
		deployFallbackFor("docker") != "" {
		t.Error("docker is a blocking tool and names no fallback (AC4)")
	}
}

// AC1: the preflight's named half answers the fallback tools with no lookup — the
// reading the row records, never the reading that blocks.
func TestTheNamedToolPreflightNamesTheUnresolvedFallbackTool(t *testing.T) {
	dir := t.TempDir()
	for _, tool := range []string{"jq", "sqlite3"} {
		path := filepath.Join(dir, tool)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	missing := missingNamedTools(dir, pathIsExec)
	if strings.Join(missing, ",") != "go,curl" {
		t.Errorf("named preflight = %v, want go and curl in the policy's order (AC1)",
			missing)
	}
	// A login dir's curl answers the curl lookup; go stays named.
	login := t.TempDir()
	if err := os.WriteFile(filepath.Join(login, "curl"),
		[]byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := missingNamedTools(dir+":"+login, pathIsExec); len(got) != 1 ||
		got[0] != "go" {
		t.Errorf("named preflight with a login curl = %v, want only go (AC1)", got)
	}
	// No required tool is ever part of this answer: the blocking half is a
	// separate reading.
	for _, tool := range missingNamedTools("", pathIsExec) {
		for _, need := range deployRequiredTools {
			if tool == need {
				t.Errorf("the named half answers a blocking tool: %v (AC4)", tool)
			}
		}
	}
	notes := deployFallbackNotes([]string{"go", "curl"})
	if !strings.Contains(notes, "pinned image") || !strings.Contains(notes, "wget") {
		t.Errorf("the row names no fallbacks: %q (AC1)", notes)
	}
	// The built-in reading resolves the fallback tools on this node through the
	// login-equivalent PATH, and names nothing that blocks.
	if got := deployNamedToolPreflight(); len(got) > 0 {
		t.Logf("the fallback tools unresolved on this node: %v (named, never a block)",
			got)
	}
}

// AC1: an empty service PATH yields no empty PATH element — an empty entry is the
// current working directory, which is never a tool dir the policy names.
func TestTheLoginEquivalentPathNamesNoEmptyElement(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "bin"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for _, base := range []string{"", ":", "::"} {
		got := loginEquivalentPath(base, home, pathIsDir)
		if strings.HasPrefix(got, ":") || strings.HasSuffix(got, ":") ||
			strings.Contains(got, "::") {
			t.Errorf("loginEquivalentPath(%q, …) = %q, want no empty element (AC1)",
				base, got)
		}
		if got != "" && !pathInList(got, filepath.Join(home, "bin")) {
			t.Errorf("loginEquivalentPath(%q, …) = %q, want the home dir named",
				base, got)
		}
	}
}

// AC4: a probe that outlives the bound is the unreadable reading it is — every
// required tool is named, so the leg asks and starts no child. The bound is the
// shipped 60 s; the pin names a short one.
func TestTheToolPreflightBoundNamesEveryRequiredTool(t *testing.T) {
	withRequiredTools(t, "docker", "git")
	slow := func() []string {
		time.Sleep(2 * time.Second)
		return nil
	}
	missing := deployToolsUnderBound(context.Background(), slow,
		20*time.Millisecond, deployRequiredTools)
	if strings.Join(missing, ",") != "docker,git" {
		t.Errorf("a probe past the bound = %v, want every required tool named (AC4)",
			missing)
	}
	if got := deployToolsUnderBound(context.Background(),
		func() []string { return []string{"git"} }, time.Second,
		deployRequiredTools); strings.Join(got, ",") != "git" {
		t.Errorf("a probe inside the bound = %v, want its own answer (AC4)", got)
	}
	if got := deployToolsUnderBound(context.Background(), nil, time.Second,
		deployRequiredTools); got != nil {
		t.Errorf("no probe = %v, want no reading", got)
	}
}

// AC2: the exit stamp is the record the leg reads after its own unit restarts.
// No stamp is no exit code; a stamp that is no integer proves nothing.
func TestTheDeployExitStampIsTheRecordAfterTheRestart(t *testing.T) {
	mroot := t.TempDir()
	d := &setupDeploy{
		root:    func() (string, error) { return t.TempDir(), nil },
		mroot:   func() (string, error) { return mroot, nil },
		httpURL: defaultVersionURL,
	}
	exit, err := d.Exit(context.Background(), cdt908Version)
	if err != nil || exit.Recorded {
		t.Errorf("exit with no stamp = %+v, %v, want no recorded code (AC2)", exit, err)
	}
	path := deployExitPath(mroot, cdt908Version)
	if want := filepath.Join(mroot, ".claude", "runs", "chief", "deploy",
		"v2.10.19.exit"); path != want {
		t.Errorf("exit stamp = %q, want %q (AC2)", path, want)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("124\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	exit, err = d.Exit(context.Background(), cdt908Version)
	if err != nil || !exit.Recorded || exit.Code != 124 {
		t.Errorf("exit = %+v, %v, want the timeout's 124 (AC2)", exit, err)
	}
	if err := os.WriteFile(path, []byte("not-a-code\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := d.Exit(context.Background(), cdt908Version); err == nil {
		t.Error("a stamp that is no integer answered as an exit code (AC2)")
	}
}

// AC4: the built-in preflight names the required tool that resolves in no
// directory of the child's environment — the reading that blocks a deploy before
// any run is suspended and before setup.sh starts. The fixture names are ones no
// login system dir can carry, so the pin is hermetic on a node with no systemctl
// and on a host that carries docker in /usr/bin (the G-02 image, CDT-908 CI).
func TestTheDeployToolPreflightNamesTheUnresolvedTool(t *testing.T) {
	fixtures := []string{"cdt908fx", "cdt908fy"}
	withRequiredTools(t, fixtures...)
	dir := t.TempDir()
	for _, tool := range fixtures {
		path := filepath.Join(dir, tool)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", dir)
	if missing := deployToolPreflight(); len(missing) > 0 {
		t.Errorf("preflight = %v, want every tool resolved from PATH=%s", missing, dir)
	}
	// The tools move into a login-only dir: the same lookup under the service
	// PATH resolves them, and under a PATH without them names them.
	login := filepath.Join(home, "bin")
	if err := os.MkdirAll(login, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for _, tool := range fixtures {
		if err := os.Rename(filepath.Join(dir, tool), filepath.Join(login, tool)); err != nil {
			t.Fatalf("move %s: %v", tool, err)
		}
	}
	t.Setenv("PATH", cdt908ServicePATH)
	if missing := deployToolPreflight(); len(missing) > 0 {
		t.Errorf("preflight = %v, want the login dir's %s resolved (AC1/AC4)",
			missing, strings.Join(fixtures, " and "))
	}
	t.Setenv("HOME", filepath.Join(home, "absent"))
	missing := deployToolPreflight()
	if want := strings.Join(fixtures, ","); strings.Join(missing, ",") != want {
		t.Errorf("preflight = %v, want %s named as unresolved (AC4)", missing, want)
	}
}

const (
	cdt908Version = "v2.10.19"
	cdt908SHA     = cdt861SHA
)

// AC3/AC1: the production argv starts a real transient user unit, the child runs
// in the record root, resolves the checkout the environment anchors, appends its
// output to the release's deploy log, and stamps its exit code. This is the
// shipped `startDetachedUnit` path, not a hand-written unit: the lane runs it as
// a row. It owns one unit named dev-team-chief-deploy-v0.0.0-cdt908 and stops it
// on cleanup; it never touches dev-team-chiefd.service.
func TestTheDeployChildStartsInARealTransientUnit(t *testing.T) {
	if _, err := exec.LookPath("systemd-run"); err != nil {
		t.Skip("systemd-run is absent, so no transient unit can start")
	}
	if err := exec.Command("systemctl", "--user", "is-system-running").Run(); err != nil {
		t.Skip("no running systemd user manager")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "control-plane"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control-plane", "go.mod"),
		[]byte("module probe\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rec := deployRecordFor(dir, "v0.0.0")
	if err := os.MkdirAll(filepath.Dir(rec.LogPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	child := deployChild{
		unit: deployUnitName("v0.0.0") + "-cdt908",
		dir:  dir,
		log:  rec.LogPath,
		exit: rec.ExitPath,
		env: []string{
			deployCpMrootEnv + "=" + dir,
			deployMrootEnv + "=" + dir,
			"PATH=" + loginEquivalentPath(os.Getenv("PATH"),
				os.Getenv("HOME"), pathIsDir),
		},
		// The probe reads exactly what preflight.sh's checkout check reads.
		argv: []string{"sh", "-c", `pwd
ls -f "$DEVTEAM_CP_MROOT/control-plane/go.mod"
printf 'mroot=%s\n' "$DEVTEAM_MROOT"`},
	}
	startCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := startDetachedUnit(startCtx, child); err != nil {
		t.Fatalf("the production argv started no unit: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(),
			30*time.Second)
		defer stopCancel()
		cmd := exec.CommandContext(stopCtx, "systemctl", "--user", "stop", child.unit)
		_ = cmd.Run()
	})
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(rec.ExitPath); err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	exit, err := (&setupDeploy{
		root:  func() (string, error) { return dir, nil },
		mroot: func() (string, error) { return dir, nil },
	}).Exit(context.Background(), "v0.0.0")
	if err != nil || !exit.Recorded {
		t.Fatalf("the child stamped no exit code in %s: %+v, %v (AC2)",
			rec.ExitPath, exit, err)
	}
	if exit.Code != 0 {
		t.Errorf("the child exited %d, want 0 (AC3)", exit.Code)
	}
	raw, err := os.ReadFile(rec.LogPath)
	if err != nil {
		t.Fatalf("read the deploy log: %v", err)
	}
	logText := string(raw)
	for _, want := range []string{dir, "control-plane/go.mod", "mroot=" + dir} {
		if !strings.Contains(logText, want) {
			t.Errorf("the deploy log names no %q, so the unit started with neither "+
				"the record root as cwd nor the checkout anchor in its env: %s (AC1/AC3)",
				want, logText)
		}
	}
}

// AC4: the probes share the leg's budget. A probe that starts with only part of
// the bound left answers inside what is left — it never starts a fresh full
// window behind the checkout reads, which is how the combined path can otherwise
// outlive AC4's bound.
func TestTheToolPreflightHonoursTheLegsRemainingDeadline(t *testing.T) {
	withRequiredTools(t, "docker", "git")
	slow := func() []string {
		time.Sleep(10 * time.Second)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	missing := deployToolsUnderBound(ctx, slow, time.Hour, deployRequiredTools)
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("the probe waited %s, want the leg's 30 ms deadline, not a fresh "+
			"hour (AC4)", took)
	}
	if strings.Join(missing, ",") != "docker,git" {
		t.Errorf("a probe the deadline closed = %v, want every required tool named (AC4)",
			missing)
	}
	// The named half obeys the same deadline and names nothing: no tool is blocked
	// on a reading the budget closed.
	started = time.Now()
	if got := deployToolsUnderNamed(ctx, slow, time.Hour); got != nil {
		t.Errorf("the named probe past the deadline = %v, want no reading (AC1)", got)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("the named probe waited %s, want the closed deadline (AC1)", took)
	}
	// A probe that answers inside the remaining budget answers for itself.
	if got := deployToolsUnderBound(context.Background(),
		func() []string { return []string{"git"} }, time.Second,
		deployRequiredTools); strings.Join(got, ",") != "git" {
		t.Errorf("a probe inside the budget = %v, want its own answer (AC4)", got)
	}
}
