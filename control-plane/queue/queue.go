package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// Effect names of the queue's journal-first verbs, namespaced under
// run.RoleQueue. Each intent row lands inside one fencing-token-checked
// transaction; each outcome row closes it (AC6). The wait pair is the one
// pair that stays open on purpose: its pending intent IS the waiting state,
// and its outcome lands when the wait ends — granted true when a later
// grant admits the runner, granted false and released true when a release
// ends the wait first.
const (
	EffectGrant = "slot.grant"
	EffectWait  = "slot.wait"
	// The fold names the release row too (journal.EffectSlotRelease): the
	// close of a parked run lands it from the parked halt (SPEC-044
	// CDT-731 AC7). One source of truth, so the two cannot drift.
	EffectRelease = journal.EffectSlotRelease
)

// AllEffects is the closed effect set of the queue, in contract order.
var AllEffects = []string{EffectGrant, EffectWait, EffectRelease}

// slotEventsSQL is the one ledger read: every side-effect row in the
// journal, in seq order. It runs inside the grant transaction (read-your-
// writes on the same connection), so the accounting and the append commit
// together.
const slotEventsSQL = `SELECT seq, ts, run_id, kind, payload_json, idempotency_key
    FROM events WHERE kind = 'side_effect' ORDER BY seq ASC`

// mroot resolves the Model-map root, overridable so a test can point the
// layer scan at a fixture directory instead of the real $MROOT.
type mrootFunc func() (string, error)

func defaultMroot() (string, error) { return journal.MROOT() }

// layer paths, relative to the root. The same three layers, in the same
// precedence order, skills/model-map/resolve-model.sh reads (SPEC-037 M11):
// local > repo > global. First hit wins per key.
var layerRelPaths = []struct {
	rel  string
	name string
}{
	{".claude/dev-team/models.local.json", "local"},
	{".claude/dev-team/models.json", "repo"},
}

// globalRelPath is the global layer, under $HOME.
const globalRelPath = ".claude/dev-team/models.json"

// modelMapLayer is one readable, JSON-object Model-map layer. The loader is
// shared by cap resolution and the session-wait reader so both see the same
// local > repo > global files and skip unreadable or non-object layers alike.
type modelMapLayer struct {
	file string
	doc  map[string]json.RawMessage
}

func modelMapLayers(root, home string) []modelMapLayer {
	files := make([]string, 0, len(layerRelPaths)+1)
	for _, l := range layerRelPaths {
		files = append(files, filepath.Join(root, l.rel))
	}
	if home != "" {
		files = append(files, filepath.Join(home, globalRelPath))
	}
	layers := make([]modelMapLayer, 0, len(files))
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		doc, ok := decodeModelMapDocument(raw)
		if !ok {
			continue
		}
		layers = append(layers, modelMapLayer{file: file, doc: doc})
	}
	return layers
}

// ResolveHostSessionWait reads one host's fresh-session wait bound from the
// Model-map layers, local > repo > global. The first layer naming the host
// wins, exactly as host_run_limit does. Absent, null, and empty entries use the
// supplied host default; an invalid value uses that default and one diagnostic
// naming HostSessionWaitKey. This reader never refuses a start.
func ResolveHostSessionWait(mroot func() (string, error), home func() string,
	host string, defaultSeconds int) (int, string) {
	if mroot == nil {
		mroot = defaultMroot
	}
	if home == nil {
		home = func() string { return os.Getenv("HOME") }
	}
	note := func(file, cause string) string {
		return fmt.Sprintf("queue: %s.%s in %s is %s; using the host default",
			HostSessionWaitKey, host, file, cause)
	}
	root, err := mroot()
	if err != nil {
		return defaultSeconds, note("Model-map root", "could not be resolved: "+err.Error())
	}
	for _, layer := range modelMapLayers(root, strings.TrimSpace(home())) {
		entry := hostSessionWaitFromDoc(layer.doc, host)
		if !entry.named {
			continue
		}
		if entry.malformed {
			return defaultSeconds, note(layer.file, "is not an object of integer seconds")
		}
		value := strings.TrimSpace(string(entry.raw))
		if value == "null" || value == `""` {
			return defaultSeconds, ""
		}
		var seconds int
		if err := json.Unmarshal(entry.raw, &seconds); err != nil || seconds < 1 {
			return defaultSeconds, note(layer.file, "is not an integer >= 1")
		}
		return seconds, ""
	}
	return defaultSeconds, ""
}

// ResolveHostSessionWaitDuration is the duration form of the same reader for
// the agent's sub-second test seam. A zero integer result means the host
// default, so the caller's exact duration (including a fractional second) is
// preserved; a configured positive integer always wins.
func ResolveHostSessionWaitDuration(mroot func() (string, error), home func() string,
	host string, defaultWait time.Duration) (time.Duration, string) {
	seconds, note := ResolveHostSessionWait(mroot, home, host, 0)
	if seconds == 0 {
		return defaultWait, note
	}
	return time.Duration(seconds) * time.Second, note
}

// Queue is the run queue over one journal (CDT-649). It reuses the C2 run
// machine for every write — the lease, the fencing token, and the replay
// check are the machine's — and adds no state of its own: the slot ledger
// is the replay of the journal's slot effects (AC6).
type Queue struct {
	eng *journal.Engine
	// mroot resolves the Model-map root. Tests inject a fixture directory.
	mroot mrootFunc
	// home resolves the global layer. Tests inject a fixture directory.
	home func() string
	// getenv resolves COUNCIL_CONCURRENCY. Defaults to os.Getenv.
	getenv func(string) string
	// slots is the derived slot-ledger fold state (SPEC-055 AC4): the folded
	// ledger with the seq it was folded to, so a status read decodes only the
	// rows appended since the last fold. Guarded by slots.mu.
	slots slotFold
}

// slotFold is the queue's derived ledger: the folded holds plus the seq high-
// water they were folded to. mu serialises the roll-forward with the serving
// read, so a reader never walks a map another read is folding onto.
type slotFold struct {
	mu     sync.Mutex
	cursor int64
	holds  map[string]*hold
}

// resetLocked drops the derived ledger. A failed roll-forward and a regressed
// seq both take it, so the next fold rebuilds from the journal — the
// fail-closed path the full read answers.
func (sf *slotFold) resetLocked() {
	sf.cursor = 0
	sf.holds = nil
}

// New returns a queue over eng.
func New(eng *journal.Engine) *Queue {
	return &Queue{
		eng:    eng,
		mroot:  defaultMroot,
		home:   func() string { return os.Getenv("HOME") },
		getenv: os.Getenv,
	}
}

// GrantKey is the idempotency key of one grant attempt, derived inside the
// grant transaction: one per release count, because a release is the only
// thing that separates two grants of one runner. A replay re-derives the
// same key from the same ledger and finds the row it recorded, so a
// kill-and-replay grants a slot exactly once (AC6).
func GrantKey(runID, runner string, releases int) string {
	return key("slot.grant", runID, runner, fmt.Sprint(releases))
}

// WaitKey is the idempotency key of one wait attempt, derived inside the
// transaction: one per wait count, because each refused grant records one
// wait and the grant that ends the wait closes it.
func WaitKey(runID, runner string, waits int) string {
	return key("slot.wait", runID, runner, fmt.Sprint(waits))
}

// ReleaseKey is the idempotency key of one release attempt, derived inside
// the transaction: one per release count, because a release→re-grant→release
// cycle is two releases, not one — without the count the second release
// reuses the first release's key, the append reads it as a replay, and the
// runner never leaves SlotHeld. A replay re-derives the key it recorded, so
// a release lands exactly once (AC6).
func ReleaseKey(runID, runner string, releases int) string {
	return key("slot.release", runID, runner, fmt.Sprint(releases))
}

// key builds one idempotency key, namespaced under run.RoleQueue.
func key(parts ...string) string {
	return strings.Join(append([]string{run.RoleQueue}, parts...), ":")
}

// capsAdmit applies the node, model, and host caps to one folded ledger.
func capsAdmit(l map[string]*hold, req Request, c caps) bool {
	var heldCount, modelCount, hostCount int
	gk := MatchKey(req.Model)
	for _, id := range sortedHolds(l) {
		h := l[id]
		if h == nil || h.state != SlotHeld {
			continue
		}
		heldCount++
		if h.grantKey == gk {
			modelCount++
		}
		if h.host == req.Host {
			hostCount++
		}
	}
	if c.Concurrency > 0 && heldCount >= c.Concurrency {
		return false
	}
	if c.ModelCap > 0 && modelCount >= c.ModelCap {
		return false
	}
	if c.HostCap > 0 && hostCount >= c.HostCap {
		return false
	}
	return true
}

func makeGrantIntent(runner, model, grantKey, host string, c caps) grantIntent {
	return grantIntent{Runner: runner, Model: model, GrantKey: grantKey,
		ModelCap: c.ModelCap, Host: host, HostCap: c.HostCap}
}

func appendGrantOutcomes(ctx context.Context, tx *journal.Tx, runID string,
	seq int64, created bool, runner string, pendingWait *journal.RecordedEffect) error {
	if !created {
		return nil
	}
	if err := appendOutcome(ctx, tx, runID, seq, EffectGrant,
		grantOutcome{Runner: runner}); err != nil {
		return err
	}
	if pendingWait != nil {
		return appendOutcome(ctx, tx, runID, pendingWait.Seq, EffectWait,
			waitOutcome{Runner: runner, Granted: true})
	}
	return nil
}

// Grant decides a runner's slot request (AC1, AC2): all three caps must
// admit it.
//
// The ledger is the journal's slot effects, folded inside the same
// BEGIN IMMEDIATE transaction the intent commits in, so the accounting and
// the grant are one atomic step: two queues cannot both grant past a cap,
// and a kill-and-replay re-derives the grant it recorded — a slot is never
// granted twice (AC6).
//
// When the runner waits (granted=false), the pending slot.wait intent is
// the waiting state (AC2); a later grant closes it with granted true, and a
// release closes it with granted false and released true (§ the wait-close
// rule in the package doc).
func (q *Queue) Grant(ctx context.Context, owner string, token int64, req Request) (granted bool, err error) {
	if err := req.validate(); err != nil {
		return false, err
	}
	// Every grant call is also one admission tick for existing waiters.
	admitted, err := q.AdmitWaiting(ctx)
	if err != nil {
		return false, err
	}
	// The caps are resolved outside the transaction: the Model map is a
	// config read (SPEC-037 M11), not a journal read, and the resolved pair
	// is what the intent records.
	c, err := q.resolveCaps(req)
	if err != nil {
		return false, err
	}
	gk := MatchKey(req.Model)

	// pendingWait carries the open wait the grant will close, when the
	// runner waited first (§ the wait-close rule). landed names the effect
	// the decision chose: a landed wait stays pending by design.
	var pendingWait *journal.RecordedEffect
	var landed string

	_, _, err = run.New(q.eng, req.RunID).IntentWhenKeyed(ctx, owner, token,
		func(st *journal.State, d journal.Doer) (string, string, any, bool, error) {
			l, err := nodeLedger(ctx, d)
			if err != nil {
				return "", "", nil, false, err
			}
			id := req.RunID + "\x00" + req.Runner
			if h, held := l[id]; held && h.state == SlotHeld {
				// The runner holds the slot: the replay case re-derives the
				// grant it recorded and records nothing.
				granted = true
				return "", "", nil, false, nil
			}

			// All three caps must admit the grant; any one alone makes the
			// runner wait (AC2). The node cap counts every held runner on
			// the node; the model cap counts the held runners whose grant
			// key matches this request's; the host cap counts the held
			// runners on this request's host (CDT-721-C4).
			admit := capsAdmit(l, req, c)
			// One grant call is one admission tick: when AdmitWaiting granted an
			// older waiter, this request yields even if caps remain. It receives
			// no second grant in the same call.
			if admitted {
				admit = false
			}
			granted = admit
			if !admit {
				// The runner waits — but one pending wait is enough: a
				// re-issued grant while the runner already waits re-derives
				// the refusal and records nothing.
				if h, present := l[id]; present && h.state == SlotWaiting {
					return "", "", nil, false, nil
				}
				// A fresh wait attempt. The idempotency key is one per wait
				// count, so two waits never share a key.
				waits := countIntents(l, id, EffectWait)
				landed = EffectWait
				return EffectWait, WaitKey(req.RunID, req.Runner, waits),
					waitIntent{Runner: req.Runner, Model: req.Model, GrantKey: gk,
						Host: req.Host}, true, nil
			}

			// The grant lands. A pending wait for this runner closes with it.
			if h, present := l[id]; present && h.state == SlotWaiting {
				for _, e := range l[id].waits {
					if e.Pending() {
						pendingWait = &e
						break
					}
				}
			}
			releases := countIntents(l, id, EffectRelease)
			landed = EffectGrant
			return EffectGrant, GrantKey(req.RunID, req.Runner, releases),
				makeGrantIntent(req.Runner, req.Model, gk, req.Host, c), true, nil
		},
		func(ctx context.Context, tx *journal.Tx, seq int64, created bool) error {
			// A landed wait stays pending on purpose: its outcome is the
			// waiting end — granted true when a later grant admits the
			// runner, granted false and released true when a release ends
			// the wait first (§ the wait-close rule).
			if landed == EffectWait {
				return nil
			}
			return appendGrantOutcomes(ctx, tx, req.RunID, seq, created, req.Runner, pendingWait)
		})
	return granted, err
}

// Release gives one held runner's slot back (AC6). A release of a waiting
// runner closes the open wait pair with granted false and released true
// before it records the release (§ the wait-close rule).
func (q *Queue) Release(ctx context.Context, owner string, token int64, req Request) error {
	if err := req.validate(); err != nil {
		return err
	}
	// pendingWait carries the open wait the release will close, when the
	// runner was still waiting (§ the wait-close rule).
	var pendingWait *journal.RecordedEffect

	_, _, err := run.New(q.eng, req.RunID).IntentWhenKeyed(ctx, owner, token,
		func(st *journal.State, d journal.Doer) (string, string, any, bool, error) {
			l, err := nodeLedger(ctx, d)
			if err != nil {
				return "", "", nil, false, err
			}
			id := req.RunID + "\x00" + req.Runner
			h, present := l[id]
			if !present {
				// Nothing to release. A replay finds its own release row and
				// stops here; a first call for an unknown runner refused.
				return "", "", nil, false, nil
			}
			if h.state == SlotWaiting {
				for _, e := range h.waits {
					if e.Pending() {
						pendingWait = &e
						break
					}
				}
			}
			if h.state == SlotReleased {
				// The runner already gave its slot back.
				return "", "", nil, false, nil
			}
			// A fresh release attempt. The idempotency key is one per
			// release count, so a release→re-grant→release cycle never
			// shares a key between its two releases.
			releases := countIntents(l, id, EffectRelease)
			return EffectRelease, ReleaseKey(req.RunID, req.Runner, releases),
				releaseIntent{Runner: req.Runner, Model: req.Model}, true, nil
		},
		func(ctx context.Context, tx *journal.Tx, seq int64, created bool) error {
			if !created {
				return nil
			}
			if pendingWait != nil {
				// Close the open wait pair with granted false and released
				// true: the runner left the queue before it was granted
				// (§ the wait-close rule).
				if err := appendOutcome(ctx, tx, req.RunID, pendingWait.Seq, EffectWait,
					waitOutcome{Runner: req.Runner, Released: true}); err != nil {
					return err
				}
			}
			// The release's outcome closes its own intent in the same
			// transaction (AC6).
			return appendOutcome(ctx, tx, req.RunID, seq, EffectRelease,
				releaseOutcome{Runner: req.Runner})
		})
	return err
}

// ReleaseHeld closes every held slot of one run inside a transaction the caller
// already holds (SPEC-044 CDT-838 AC1). run.Machine calls it from the halt,
// complete, and fail verbs, so the release rows and the state row commit
// together: no lost best-effort release, no crash between the two writes, and
// no failed call can leave a held slot on a run whose state moved on.
//
// The contract is the ledger's own row: the runner and the model ride the grant
// the fold read back, and a held row whose grant named no host still releases —
// a slot closes on what the ledger carries, never skipped because a field the
// grant predates is missing.
//
// released is false when the ledger carries no held or waiting row for the run:
// nothing was granted or the slot is already closed. cause names the state the
// caller is writing (halted:<reason>, completed, failed) and rides the release
// intent, so the ledger says why the slot closed. No new event kind.
func (q *Queue) ReleaseHeld(ctx context.Context, tx *journal.Tx, runID,
	cause string) (bool, error) {
	l, err := nodeLedger(ctx, tx)
	if err != nil {
		return false, err
	}
	return releaseHolds(ctx, tx, l, runID, cause)
}

// ReleaseSwept releases the held slots of one run from the queue's own
// transaction, the takeover sweep's path (SPEC-044 CDT-838 AC2). The run's lease
// is not presented: the sweep acts on a run whose supervision has ended, and the
// release row moves no state of the run, so there is nothing for a fencing token
// to protect. The run's replayed state names the cause.
//
// The state test rides inside the transaction. The sweep reads the ledger and
// the state outside, and a run can move between those reads and this write:
// ifState re-reads the run over the rows the write lock already holds, and the
// release is refused when the run no longer qualifies, so a run the operator
// resumed in that window keeps its slot.
func (q *Queue) ReleaseSwept(ctx context.Context, runID, cause string,
	ifState func(*journal.State) bool) (bool, error) {
	var released bool
	err := q.eng.Transact(ctx, func(tx *journal.Tx) error {
		if ifState != nil {
			events, err := tx.Events(ctx, runID)
			if err != nil {
				return err
			}
			st, err := journal.Replay(events)
			if err != nil {
				return err
			}
			if !ifState(st) {
				return nil
			}
		}
		l, err := nodeLedger(ctx, tx)
		if err != nil {
			return err
		}
		ok, err := releaseHolds(ctx, tx, l, runID, cause)
		released = ok
		return err
	})
	return released, err
}

// releaseHolds appends one release pair per held or waiting runner of runID, in
// the ledger's own order, over the ledger l the caller folded inside tx. The key
// is ReleaseKey's own derivation, so a replay of the same write finds its row
// and the slot closes exactly once.
func releaseHolds(ctx context.Context, tx *journal.Tx, l map[string]*hold,
	runID, cause string) (bool, error) {
	return releaseHoldsMode(ctx, tx, l, runID, cause, false)
}

func releaseHoldsMode(ctx context.Context, tx *journal.Tx, l map[string]*hold,
	runID, cause string, rawMode bool) (bool, error) {
	writeOutcome := appendOutcome
	if rawMode {
		writeOutcome = appendOutcomeRaw
	}
	released := false
	for _, id := range sortedHolds(l) {
		holder, runner, ok := strings.Cut(id, "\x00")
		if !ok || holder != runID || l[id] == nil {
			continue
		}
		h := l[id]
		if h.state != SlotHeld && h.state != SlotWaiting {
			continue
		}
		var pendingWait *journal.RecordedEffect
		if h.state == SlotWaiting {
			for i := range h.waits {
				if h.waits[i].Pending() {
					pendingWait = &h.waits[i]
					break
				}
			}
		}
		raw, err := jsonMarshal(releaseIntent{Runner: runner, Model: h.model, Cause: cause})
		if err != nil {
			return false, err
		}
		ev, err := journal.NewEvent(runID, journal.KindSideEffect,
			journal.Effect{Effect: EffectRelease, Intent: raw})
		if err != nil {
			return false, err
		}
		ev.IdempotencyKey = ReleaseKey(runID, runner, h.releases)
		var seq int64
		var created bool
		if rawMode {
			seq, _, err = tx.AppendIdempotent(ctx, ev)
		} else {
			seq, created, err = tx.AppendChecked(ctx, ev)
		}
		if err != nil {
			return false, err
		}
		if !created && !rawMode {
			// The row was already recorded: its outcome pair is on the ledger.
			// Continue so another runner held by the same run is not skipped.
			released = true
			continue
		}
		if pendingWait != nil {
			if err := writeOutcome(ctx, tx, runID, pendingWait.Seq, EffectWait,
				waitOutcome{Runner: runner, Released: true}); err != nil {
				return false, err
			}
		}
		if err := writeOutcome(ctx, tx, runID, seq, EffectRelease,
			releaseOutcome{Runner: runner}); err != nil {
			return false, err
		}
		released = true
	}
	return released, nil
}

// appendOutcome appends one outcome row inside the transaction that recorded
// the intent it closes (AC6). The row is checked against the replay, so an
// outcome for an intent that already carries one is refused before it lands.
func appendOutcome(ctx context.Context, tx *journal.Tx, runID string, intentSeq int64,
	effect string, outcome any) error {
	return appendOutcomeMode(ctx, tx, runID, intentSeq, effect, outcome, false)
}

func appendOutcomeMode(ctx context.Context, tx *journal.Tx, runID string, intentSeq int64,
	effect string, outcome any, rawMode bool) error {
	if rawMode {
		events, err := tx.Events(ctx, runID)
		if err != nil {
			return err
		}
		for _, existing := range events {
			if existing.Kind != journal.KindSideEffect {
				continue
			}
			var ef journal.Effect
			if json.Unmarshal(existing.Payload, &ef) == nil && ef.IntentSeq == intentSeq && ef.Effect == effect {
				return nil
			}
		}
	}
	raw, err := jsonMarshal(outcome)
	if err != nil {
		return err
	}
	ev, err := journal.NewEvent(runID, journal.KindSideEffect,
		journal.Effect{Effect: effect, Outcome: raw, IntentSeq: intentSeq})
	if err != nil {
		return err
	}
	if rawMode {
		_, _, err = tx.AppendIdempotent(ctx, ev)
	} else {
		_, _, err = tx.AppendChecked(ctx, ev)
	}
	return err
}

// jsonMarshal renders a payload.
func jsonMarshal(v any) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return raw, nil
}

// resolveCaps reads the three caps for one request: the node concurrency
// setting (the COUNCIL_CONCURRENCY env layer, then the top-level
// "concurrency" key of the Model map, local > repo > global — the
// resolve-concurrency.sh chain), the per-model-endpoint cap named for the
// request's match key (§ the match key), and the per-host run limit named
// for the request's host (§ the three caps, CDT-721-C4).
func (q *Queue) resolveCaps(req Request) (caps, error) {
	var c caps
	// Layer 1 of the concurrency setting: the env var the Spawn concurrency
	// cap exports (CDT-573). Empty counts as unset.
	if raw := strings.TrimSpace(q.getenv("COUNCIL_CONCURRENCY")); raw != "" {
		n, err := parseCap(raw)
		if err != nil {
			return caps{}, fmt.Errorf("%w: COUNCIL_CONCURRENCY: %v", ErrConfig, err)
		}
		c.Concurrency = n
	}
	root, err := q.mroot()
	if err != nil {
		return caps{}, err
	}
	for _, layer := range modelMapLayers(root, strings.TrimSpace(q.home())) {
		file, doc := layer.file, layer.doc
		// The node concurrency setting, layer 2: the top-level
		// "concurrency" key (CDT-573), the resolve-concurrency.sh shape.
		if c.Concurrency == 0 {
			n, err := concurrencyFromDoc(doc, file)
			if err != nil {
				return caps{}, err
			}
			c.Concurrency = n
		}
		// The per-model-endpoint cap: the first layer that carries a cap
		// for the match key wins, local > repo > global — the Model-map
		// precedence (SPEC-037 M11). The lookup is exact: the match key's
		// own row, else the "tier-default" row. The tier token of a slug's
		// family never stands in for the slug (§ the match key).
		if c.ModelCap == 0 {
			slots, err := modelSlotsFromDoc(doc, file)
			if err != nil {
				return caps{}, err
			}
			gk := MatchKey(req.Model)
			if n, ok := slots[gk]; ok {
				c.ModelCap = n
			} else if gk != "tier-default" {
				if n, ok := slots["tier-default"]; ok {
					c.ModelCap = n
				}
			}
		}
		// The per-host run limit (CDT-721-C4): the first layer that carries
		// a cap for the request's host wins, local > repo > global — the
		// model_slots precedence. The lookup is exact on the host name: a
		// layer that names other hosts names no cap for this one.
		if c.HostCap == 0 {
			limits, err := hostSlotsFromDoc(doc, file)
			if err != nil {
				return caps{}, err
			}
			if n, ok := limits[req.Host]; ok {
				c.HostCap = n
			}
		}
		if c.Concurrency != 0 && c.ModelCap != 0 && c.HostCap != 0 {
			break // all three caps resolved; later layers cannot raise them
		}
	}
	// The shipped per-host defaults: a host no layer names falls back on
	// the CDT-721-C4 AC1 row. An unknown host keeps the queue's unbounded
	// convention (0).
	if c.HostCap == 0 {
		if n, ok := defaultHostCaps[req.Host]; ok {
			c.HostCap = n
		}
	}
	return c, nil
}

// Preflight is the pre-claim config check (CDT-721-C4): the request
// validation and the full caps resolution of a grant, with no journal
// touch. A caller runs it before it writes any row, so a configuration that
// fails closed refuses the run before the journal carries it — the
// SPEC-046 M3 refusal-order shape.
func (q *Queue) Preflight(req Request) error {
	if err := req.validate(); err != nil {
		return err
	}
	_, err := q.resolveCaps(req)
	return err
}

// Slots is the status-surface read (AC2): every runner in the queue, in
// (run_id, runner) order, with its state. The waiting state is a queue-level
// status on a live runner, not a run state — no lifecycle-graph vertex is
// needed (CDT-642).
//
// The fold is derived state (SPEC-055 AC4): the ledger rolls forward through
// the journal's read-side cursor, so a warm read decodes only the slot rows
// appended since the last fold. A roll-forward that fails resets the cache
// and answers from the full read, and a seq that has regressed (a fresh
// journal under the same engine) is dropped before any row folds onto a
// cached hold — the cache never widens or delays an answer, and the served
// rows are the rows the full fold of the same journal answers.
func (q *Queue) Slots(ctx context.Context) ([]Slot, error) {
	sf := &q.slots
	sf.mu.Lock()
	defer sf.mu.Unlock()
	l, err := q.ledgerLocked(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Slot, 0, len(l))
	for _, id := range sortedHolds(l) {
		h := l[id]
		runID, runner, _ := strings.Cut(id, "\x00")
		out = append(out, Slot{
			RunID: runID, Runner: runner, State: h.state,
			Model: h.model, GrantKey: h.grantKey, ModelCap: h.modelCap,
			Host: h.host,
		})
	}
	return out, nil
}

// ledgerLocked is the queue's slot ledger, rolled forward to the journal's
// tail. The seq high-water check (the events rowid is AUTOINCREMENT, so the
// aggregate is O(1)) answers for an unchanged journal; a journal that grew
// reads its tail once and folds it onto the cached holds. Callers hold
// slots.mu.
func (q *Queue) ledgerLocked(ctx context.Context) (map[string]*hold, error) {
	sf := &q.slots
	max, err := journal.MaxSeq(ctx, q.eng)
	if err != nil {
		sf.resetLocked()
		return q.foldAllLocked(ctx)
	}
	if sf.cursor > max {
		// A fresh journal under the same engine: the cached holds describe the
		// journal that is gone.
		sf.resetLocked()
	}
	if sf.cursor == max && sf.holds != nil {
		return sf.holds, nil
	}
	if sf.holds == nil {
		sf.holds = map[string]*hold{}
	}
	evs, err := q.eng.EventsAfter(ctx, sf.cursor)
	if err != nil {
		sf.resetLocked()
		return q.foldAllLocked(ctx)
	}
	foldOnto(sf.holds, evs)
	// The cursor is the last folded row's seq: rows appended between the max
	// read and the tail read fold on the next read, never twice.
	if len(evs) > 0 {
		sf.cursor = evs[len(evs)-1].Seq
	}
	return sf.holds, nil
}

// foldAllLocked is the full ledger read the derived cache replaced — the
// fail-closed path. It re-seeds the cache so the next read rides the cursor.
func (q *Queue) foldAllLocked(ctx context.Context) (map[string]*hold, error) {
	events, err := q.eng.AllEvents(ctx)
	if err != nil {
		return nil, err
	}
	sf := &q.slots
	sf.holds = fold(events)
	sf.cursor = 0
	if len(events) > 0 {
		sf.cursor = events[len(events)-1].Seq
	}
	return sf.holds, nil
}
