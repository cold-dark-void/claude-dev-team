package agent

// SPEC-065 ### CDT-909: the premise turn-begin window defaults to 120 s, is
// settable from chiefd's project config, and never cancels a turn that began.
//
// Every supervision proof rides the pinned probe P-GK-PREMISE fake Grok ACP
// session (cdt884_premise_test.go's premiseEnv, premiseChildScript, and
// capture pair) with a scripted clock: the host streams the recording through
// its MCP-init frame, takes the client's premise frame, and its turn-begin
// witness lands when the proof's gate opens it, stamped on the run's own clock.
// The clock is real-aligned and moves only when the proof moves it, so a
// 120-second window is measured, not slept through.

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/projectconfig"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// AC1: the window resolves from the top-level integer `premise_turn_begin_wait_s`
// of $MROOT/.claude/dev-team/config.json. A configured positive integer is the
// bound; an absent key, a null, an empty string, and a missing file are the
// shipped default; a value the reader cannot use is the default plus one note
// that names the key — never a refused start and never a halt.
func TestThePremiseTurnBeginWindowResolvesFromTheProjectConfig(t *testing.T) {
	for _, tc := range []struct {
		name     string
		config   string
		want     time.Duration
		wantNote bool
	}{
		{name: "a configured bound is the bound in force",
			config: `{"schema": 1, "phone_sid": "ops", "premise_turn_begin_wait_s": 45}`,
			want:   45 * time.Second},
		{name: "one second is a bound",
			config: `{"premise_turn_begin_wait_s": 1}`,
			want:   time.Second},
		{name: "the daily ceiling is a bound",
			config: `{"premise_turn_begin_wait_s": 86400}`,
			want:   24 * time.Hour},
		{name: "the absent key is the default",
			config: `{"schema": 1, "linear_sync": true}`,
			want:   0},
		{name: "a null is the default",
			config: `{"premise_turn_begin_wait_s": null}`,
			want:   0},
		{name: "an empty string is the default",
			config: `{"premise_turn_begin_wait_s": ""}`,
			want:   0},
		{name: "a string bound is the default plus the note",
			config: `{"premise_turn_begin_wait_s": "fast"}`,
			want:   0, wantNote: true},
		{name: "zero is the default plus the note",
			config: `{"premise_turn_begin_wait_s": 0}`,
			want:   0, wantNote: true},
		{name: "a negative bound is the default plus the note",
			config: `{"premise_turn_begin_wait_s": -3}`,
			want:   0, wantNote: true},
		{name: "a fraction is the default plus the note",
			config: `{"premise_turn_begin_wait_s": 1.5}`,
			want:   0, wantNote: true},
		{name: "an object is the default plus the note",
			config: `{"premise_turn_begin_wait_s": {"s": 45}}`,
			want:   0, wantNote: true},
		{name: "a bound past the daily ceiling is the default plus the note",
			config: `{"premise_turn_begin_wait_s": 86401}`,
			want:   0, wantNote: true},
		{name: "a bound no duration can count is the default plus the note",
			config: `{"premise_turn_begin_wait_s": 99999999999}`,
			want:   0, wantNote: true},
		{name: "invalid JSON is the default plus the note",
			config: `{"premise_turn_begin_wait_s": 45`,
			want:   0, wantNote: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cdt909Config(t, root, tc.config)
			got, note := resolvePremiseTurnBeginWait(cdt909MROOT(root))
			if got != tc.want {
				t.Errorf("the bound resolved to %s, want %s", got, tc.want)
			}
			if (note != "") != tc.wantNote {
				t.Errorf("note = %q, want a note: %v", note, tc.wantNote)
			}
			if tc.wantNote && !strings.Contains(note, PremiseTurnBeginWaitKey) {
				t.Errorf("the note %q names no %s", note, PremiseTurnBeginWaitKey)
			}
			// The reading lands on the agent's seam: 0 is the shipped default.
			want := tc.want
			if want == 0 {
				want = DefaultPremiseTurnBeginWait
			}
			a := &Agent{PremiseTurnBeginWait: got}
			if got := a.premiseTurnBeginWait(); got != want {
				t.Errorf("premiseTurnBeginWait() = %s, want %s", got, want)
			}
		})
	}

	t.Run("a missing config file is the default, silently", func(t *testing.T) {
		got, note := resolvePremiseTurnBeginWait(cdt909MROOT(t.TempDir()))
		if got != 0 || note != "" {
			t.Errorf("the bound = %s with note %q, want the default and no note", got, note)
		}
	})

	t.Run("an unreadable config file is the default plus the note", func(t *testing.T) {
		root := t.TempDir()
		// A directory in the file's place is unreadable to every user, root
		// included — a chmod 000 file is not.
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(projectconfig.RelPath)),
			0o755); err != nil {
			t.Fatal(err)
		}
		got, note := resolvePremiseTurnBeginWait(cdt909MROOT(root))
		if got != 0 {
			t.Errorf("the bound = %s, want the default", got)
		}
		if !strings.Contains(note, PremiseTurnBeginWaitKey) {
			t.Errorf("the note %q names no %s", note, PremiseTurnBeginWaitKey)
		}
	})

	t.Run("an unreadable record root is the default plus the note", func(t *testing.T) {
		got, note := resolvePremiseTurnBeginWait(func() (string, error) {
			return "", os.ErrPermission
		})
		if got != 0 {
			t.Errorf("the bound = %s, want the default", got)
		}
		if !strings.Contains(note, PremiseTurnBeginWaitKey) {
			t.Errorf("the note %q names no %s", note, PremiseTurnBeginWaitKey)
		}
	})
}

// AC1: agent construction carries the configured window, and a value it cannot
// use starts the node on the shipped default with exactly one line naming the
// key on the agent's note channel.
func TestANewAgentCarriesTheConfiguredPremiseTurnBeginWindow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		config   string
		want     time.Duration
		wantNote bool
	}{
		{name: "the configured bound rides the agent",
			config: `{"schema": 1, "premise_turn_begin_wait_s": 45}`,
			want:   45 * time.Second},
		{name: "the absent key rides the 120 s default",
			config: `{"schema": 1}`,
			want:   DefaultPremiseTurnBeginWait},
		{name: "an unusable value rides the default with the note",
			config: `{"premise_turn_begin_wait_s": "fast"}`,
			want:   DefaultPremiseTurnBeginWait, wantNote: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cdt909Config(t, root, tc.config)
			t.Setenv("DEVTEAM_MROOT", root)
			t.Setenv(EnvRunner, string(RunnerNative))
			a, err := New()
			if err != nil {
				t.Fatalf("agent.New: %v", err)
			}
			if got := a.premiseTurnBeginWait(); got != tc.want {
				t.Errorf("the agent's bound = %s, want %s", got, tc.want)
			}
		})
	}

	t.Run("the unusable value prints one line naming the key", func(t *testing.T) {
		root := t.TempDir()
		cdt909Config(t, root, `{"premise_turn_begin_wait_s": "fast"}`)
		t.Setenv("DEVTEAM_MROOT", root)
		t.Setenv(EnvRunner, string(RunnerNative))
		out := cdt909CaptureStderr(t, func() {
			if _, err := New(); err != nil {
				t.Errorf("agent.New: %v", err)
			}
		})
		lines := 0
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, PremiseTurnBeginWaitKey) {
				lines++
			}
		}
		if lines != 1 {
			t.Errorf("the note names %s on %d lines of %q, want exactly one",
				PremiseTurnBeginWaitKey, lines, out)
		}
	})
}

// AC2: a healthy slow start is not halted. A turn-begin witness that lands 30 s
// after the premise frame write — on the 120 s default and on a configured
// bound — closes the pair `delivered: true` with its stamp, writes no
// `delivered: false` outcome, and halts nothing.
func TestAPremiseThatBeginsItsTurnLateIsNotHalted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bound time.Duration
		at    time.Duration
	}{
		{name: "30 s on the 120 s default", bound: 0, at: 30 * time.Second},
		{name: "30 s inside a configured 45 s bound", bound: 45 * time.Second,
			at: 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const runID = "CDT-909"
			r := startCDT909Run(t, runID, tc.bound)
			t.Cleanup(func() { r.close(t, runID) })

			waitsFor(t, "the premise frame write", func() bool {
				return len(r.prompts(t)) == 1
			})
			r.advance(tc.at)
			r.gate.open()

			waitsFor(t, "the premise pair closing on the late witness", func() bool {
				return premisePairClosed(t, r.eng, runID, `"delivered":true`)
			})
			e := premisePair(t, r.eng, runID)
			if !strings.Contains(string(e.Outcome), `"turn_begin_ts":"`) {
				t.Errorf("outcome %s closes delivered:true with no turn-begin stamp",
					e.Outcome)
			}
			if strings.Contains(string(e.Outcome), `"no_turn_begin"`) {
				t.Errorf("outcome %s records a no-turn stall on a begun turn", e.Outcome)
			}
			if n := countEffectRows(t, r.eng, runID, EffectPremise); n != 2 {
				t.Errorf("agent.premise rows = %d, want the one closed pair", n)
			}
			// The window is still open past the witness: the run rides on, it
			// reads running, and nothing halts it.
			r.advance(tc.at)
			time.Sleep(4 * pollInterval)
			if st := state(t, r.eng, runID); st.Name() != "running" {
				t.Errorf("state = %s, want running: a begun turn is no halt", st.Name())
			}
		})
	}
}

// AC3/AC4: a host that never begins a turn still halts, and at the deadline in
// force — the pair closes `delivered: false` with `no_turn_begin` and the bound's
// seconds, the halt names the same bound, and the checks reading carries it.
func TestAPremiseThatNeverBeginsHaltsAtTheDeadlineInForce(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bound     time.Duration
		wantS     int64
		wantBound string
	}{
		{name: "the 120 s default", bound: 0, wantS: 120, wantBound: "2m0s"},
		{name: "a configured 45 s bound", bound: 45 * time.Second, wantS: 45,
			wantBound: "45s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const runID = "CDT-909"
			r := startCDT909Run(t, runID, tc.bound)
			t.Cleanup(func() { r.close(t, runID) })

			waitsFor(t, "the premise frame write", func() bool {
				return len(r.prompts(t)) == 1
			})
			// Not before the deadline: well inside the window the pair is open
			// and the run reads running.
			r.advance(time.Duration(tc.wantS) * time.Second / 2)
			time.Sleep(3 * pollInterval)
			if st := state(t, r.eng, runID); st.Name() != "running" {
				t.Fatalf("state = %s before the deadline, want running", st.Name())
			}
			if !premisePair(t, r.eng, runID).Pending() {
				t.Fatalf("the premise pair closed %s before the deadline",
					premisePair(t, r.eng, runID).Outcome)
			}

			// At the deadline.
			r.advance(time.Duration(tc.wantS)*time.Second + time.Second)
			waitsFor(t, "the run halting on the premise that never began its turn",
				func() bool {
					return state(t, r.eng, runID).Name() ==
						"halted:"+run.ReasonPremiseUndelivered
				})
			e := premisePair(t, r.eng, runID)
			if e.Pending() || !strings.Contains(string(e.Outcome), `"delivered":false`) {
				t.Fatalf("premise pair = %+v, want the closed no-turn record", e)
			}
			if !strings.Contains(string(e.Outcome), `"no_turn_begin":true`) ||
				!strings.Contains(string(e.Outcome), `"turn_begin_wait_s":`) {
				t.Errorf("outcome %s names no no-turn reading with its bound", e.Outcome)
			}
			var out struct {
				TurnBeginWS int64  `json:"turn_begin_wait_s"`
				Error       string `json:"error"`
			}
			if err := json.Unmarshal(e.Outcome, &out); err != nil {
				t.Fatal(err)
			}
			if out.TurnBeginWS != tc.wantS {
				t.Errorf("turn_begin_wait_s = %d, want the bound in force (%d)",
					out.TurnBeginWS, tc.wantS)
			}
			// AC4: the record names the bound it used, never another number.
			if !strings.Contains(out.Error, "no model turn began within "+tc.wantBound) {
				t.Errorf("the cause %q names no bound %s", out.Error, tc.wantBound)
			}
			if strings.Contains(out.Error, "10s") {
				t.Errorf("the cause %q names the retired 10 s bound", out.Error)
			}
			st := state(t, r.eng, runID)
			if st.Halt == nil || !strings.Contains(st.Halt.Detail,
				"no model turn began within "+tc.wantBound) {
				t.Errorf("the halt detail %v names no bound %s", st.Halt, tc.wantBound)
			}
			cause, waitS, ok := st.PremiseNoTurn()
			if !ok || waitS != tc.wantS ||
				!strings.Contains(cause, "no model turn began within "+tc.wantBound) {
				t.Errorf("PremiseNoTurn = (%q, %d, %v), want the named cause at %d s",
					cause, waitS, ok, tc.wantS)
			}
			if n := countEffectRows(t, r.eng, runID, EffectPremise); n != 2 {
				t.Errorf("agent.premise rows = %d, want the one closed pair", n)
			}
		})
	}
}

// AC5: a witness that lands between the tick that read the capture and the
// halt's stop is the delivery. The pair closes `delivered: true` with the stamp,
// the child is never stopped, no `premise_undelivered` halt is written, and once
// the witness landed the premise-bound path stops nothing for the rest of the run.
func TestATurnBeginThatLandsBeforeTheStopIsHonoured(t *testing.T) {
	const runID = "CDT-909"
	const bound = 45 * time.Second
	r := startCDT909Run(t, runID, bound)
	t.Cleanup(func() { r.close(t, runID) })
	// The witness lands on the reading that follows the first reading taken past
	// the bound: the bound's own read answers nothing, the halt leg's read — the
	// last one before the stop — answers the turn that began.
	r.gate.armOnSecondPastBoundRead()

	waitsFor(t, "the premise frame write", func() bool {
		return len(r.prompts(t)) == 1
	})
	r.advance(bound + 500*time.Millisecond)

	waitsFor(t, "the premise pair closing on the halt leg's witness read", func() bool {
		return premisePairClosed(t, r.eng, runID, `"delivered":true`)
	})
	e := premisePair(t, r.eng, runID)
	if !strings.Contains(string(e.Outcome), `"turn_begin_ts":"`) {
		t.Errorf("outcome %s closes delivered:true with no turn-begin stamp", e.Outcome)
	}
	if n := countEffectRows(t, r.eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want the one closed pair", n)
	}
	// No halt, and no stop: the child the premise bound never cancelled is alive.
	if st := state(t, r.eng, runID); st.Name() != "running" {
		t.Errorf("state = %s, want running", st.Name())
	}
	r.assertChildAlive(t)

	// Once the witness landed the premise-bound path sends no stop for the rest
	// of the run: the window is long past, the ticks keep coming, and the session
	// is still its own.
	r.advance(10 * time.Minute)
	time.Sleep(6 * pollInterval)
	if st := state(t, r.eng, runID); st.Name() != "running" {
		t.Errorf("state = %s after the window closed, want running: a begun turn "+
			"is never cancelled by the premise bound", st.Name())
	}
	r.assertChildAlive(t)
	if got := r.prompts(t); len(got) != 1 {
		t.Errorf("the session received %d prompt frames, want the one write: %v",
			len(got), got)
	}
	if _, _, ok := state(t, r.eng, runID).PremiseNoTurn(); ok {
		t.Error("the run reads a no-turn stall on a premise that took its turn")
	}
}

// cdt909Run is one CDT-909 supervision: the CDT-884 fake Grok ACP session in its
// silent mode (it takes the premise frame and streams no witness of its own), a
// gate that lands the witness on the proof's reading, and a scripted clock the
// proof advances, so a 120 s window is measured in moves and not in sleeps.
type cdt909Run struct {
	*premiseRun
	runID string
	gate  *cdt909Gate
	clock *cdt909Clock
}

func startCDT909Run(t *testing.T, runID string, bound time.Duration) *cdt909Run {
	t.Helper()
	reads := premiseEnv(t)
	clock := cdt909Now()
	gate := &cdt909Gate{premiseCapture: &premiseCapture{acpCapture: &acpCapture{}},
		clock: clock.now}
	a := &Agent{Runner: Native{Stdout: gate, Stderr: io.Discard},
		Now:                  clock.now,
		PremiseTurnBeginWait: bound}
	req := startReq(runID, premiseChildScript("silent"))
	req.Ticket = runID
	req.Premise = premiseText
	req.PremiseFrame = acpPremiseFrame
	req.Handshake = acpHandshakeFrames
	eng := newEngine(t)
	return &cdt909Run{
		premiseRun: &premiseRun{eng: eng, a: a, cap: gate.premiseCapture, reads: reads,
			done: supervise(t, a, eng, req)},
		runID: runID,
		gate:  gate,
		clock: clock,
	}
}

// advance moves the run's clock, the only way its window ages.
func (r *cdt909Run) advance(d time.Duration) { r.clock.advance(d) }

// assertChildAlive proves the premise-bound path sent no stop: the session the
// proof never cancelled is still running.
func (r *cdt909Run) assertChildAlive(t *testing.T) {
	t.Helper()
	rec, err := readPIDFile(r.runID)
	if err != nil {
		t.Fatalf("the run's pidfile: %v", err)
	}
	if rec.RunnerPID <= 0 || probePID(rec.RunnerPID) == processDead {
		t.Errorf("the session the witness delivered is dead: the halt stopped a "+
			"begun turn (pid %d)", rec.RunnerPID)
	}
}

// cdt909Gate is the pinned capture's witness seam: it decodes the recording's
// MCP-init frame through the CDT-884 capture and answers the turn-begin witness
// when the proof opens it, stamped on the run's own clock — a witness the stream
// carried before the frame write is no witness for it, and the stamp the pair
// closes on is the one the capture read.
type cdt909Gate struct {
	*premiseCapture
	clock func() time.Time

	mu       sync.Mutex
	landed   bool
	pastRead int
	pastMode bool
	beginTS  string
}

// open lands the witness from this moment on.
func (g *cdt909Gate) open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.landed = true
}

// armOnSecondPastBoundRead lands the witness on the reading that follows the
// first reading taken past the bound. One reading per tick feeds the closed pair,
// and the halt leg's re-read is the next one, so this is the witness that lands
// between the bound's read and the stop (SPEC-065 ### CDT-909 AC5).
func (g *cdt909Gate) armOnSecondPastBoundRead() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pastMode = true
}

// PremiseWitness is the capture contract (agent.PremiseWitnessSource).
func (g *cdt909Gate) PremiseWitness() (mcpInitTS, turnBeginTS string, named bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	mcpTS, _, _ := g.premiseCapture.PremiseWitness()
	if g.pastMode {
		if g.pastRead >= 1 {
			g.landed = true
		}
		g.pastRead++
	}
	if g.landed && g.beginTS == "" {
		g.beginTS = journal.FormatTS(g.clock())
	}
	return mcpTS, g.beginTS, true
}

// cdt909Clock is the scripted clock: real-aligned at construction, moved only by
// the proof. The supervision, its journal stamps, and the capture's witness stamp
// all read it, so one clock measures the window.
type cdt909Clock struct {
	mu sync.Mutex
	at time.Time
}

func cdt909Now() *cdt909Clock {
	return &cdt909Clock{at: time.Now().UTC()}
}

func (c *cdt909Clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *cdt909Clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// cdt909Config writes the project config the proof names.
func cdt909Config(t *testing.T, root, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(projectconfig.RelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// cdt909MROOT is the record-root seam pinned to one directory.
func cdt909MROOT(root string) func() (string, error) {
	return func() (string, error) { return root, nil }
}

// cdt909CaptureStderr runs one call with os.Stderr redirected, and answers what
// it printed.
func cdt909CaptureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out := os.Stderr
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		buf, _ := io.ReadAll(r)
		done <- string(buf)
	}()
	fn()
	os.Stderr = out
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return <-done
}
