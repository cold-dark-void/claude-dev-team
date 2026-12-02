// Command seed writes journal rows for the C7 live walk (CDT-716-C7, test
// support only — it ships in no product package). It opens the run database
// the same way chiefd does ($DEVTEAM_RUN_DB, else $DEVTEAM_MROOT/.claude/runs/
// run.db) and appends real rows through the engine's own append path, so every
// row the walk injects is a row the journal would accept from a runner.
//
// The kinds are journal.AllKinds; the side-effect payload is journal.Effect, so
// the host fold and the session-id fold read the walk's rows exactly as they
// read a live agent's.
//
// Usage:
//
//	seed --run RUN --kind KIND [--payload JSON]     append one row, print its seq
//	seed --run RUN --start COMMAND                  append the agent.start pair
//	seed --run RUN --session ID                     append the agent.session pair
//	seed --dump                                     print every row: seq kind run_id
//
// Flags:
//
//	--db PATH       journal file (default $DEVTEAM_RUN_DB)
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

func main() {
	var (
		db      = flag.String("db", "", "journal file (default $DEVTEAM_RUN_DB)")
		runID   = flag.String("run", "", "run the row belongs to")
		kind    = flag.String("kind", "", "journal kind (journal.AllKinds)")
		payload = flag.String("payload", "{}", "payload JSON object")
		start   = flag.String("start", "", "append the agent.start pair naming this command")
		session = flag.String("session", "", "append the agent.session pair naming this id")
		dump    = flag.Bool("dump", false, "print every row as seq, kind, run_id and exit")
	)
	flag.Parse()

	ctx := context.Background()
	path, err := dbPath(*db)
	if err != nil {
		die(err)
	}
	eng, err := journal.OpenPath(ctx, path)
	if err != nil {
		die(err)
	}
	defer func() { _ = eng.Close() }()

	if *dump {
		events, err := eng.AllEvents(ctx)
		if err != nil {
			die(err)
		}
		for _, ev := range events {
			fmt.Printf("%d\t%s\t%s\n", ev.Seq, ev.Kind, ev.RunID)
		}
		return
	}

	if *runID == "" {
		die(fmt.Errorf("seed: --run is required"))
	}
	switch {
	case *session != "":
		appendEffectPair(ctx, eng, *runID, agent.EffectSession,
			json.RawMessage(`{"session_id":`+quote(*session)+`}`))
	case *start != "":
		appendEffectPair(ctx, eng, *runID, agent.EffectStart,
			json.RawMessage(`{"command":`+quote(*start)+`}`))
	default:
		appendOne(ctx, eng, *runID, journal.Kind(*kind), *payload)
	}
}

// dbPath is chiefd's resolution: the flag, then the engine's own rule.
func dbPath(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	return journal.Resolve()
}

func appendOne(ctx context.Context, eng *journal.Engine, runID string,
	kind journal.Kind, payload string) {
	var doc any
	if err := json.Unmarshal([]byte(payload), &doc); err != nil {
		die(fmt.Errorf("seed: --payload is not JSON: %w", err))
	}
	ev, err := journal.NewEvent(runID, kind, doc)
	if err != nil {
		die(err)
	}
	seq, err := eng.Append(ctx, ev)
	if err != nil {
		die(err)
	}
	fmt.Printf("%d\t%s\n", seq, kind)
}

// appendEffectPair writes the intent row and the outcome row that closes it:
// the shape the agent writes, because the chief's folds read the outcome first
// and the intent after (chief.takeoverSessionID, chief.detailFold).
func appendEffectPair(ctx context.Context, eng *journal.Engine, runID, effect string,
	raw json.RawMessage) {
	key := pairKey(runID, effect, raw)
	intent, err := json.Marshal(journal.Effect{Effect: effect, Intent: raw})
	if err != nil {
		die(err)
	}
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, json.RawMessage(intent))
	if err != nil {
		die(err)
	}
	ev.IdempotencyKey = key
	seq, err := eng.Append(ctx, ev)
	if err != nil {
		die(err)
	}
	outcome, err := json.Marshal(journal.Effect{Effect: effect, Intent: raw,
		Outcome: raw, IntentSeq: seq})
	if err != nil {
		die(err)
	}
	ev2, err := journal.NewEvent(runID, journal.KindSideEffect, json.RawMessage(outcome))
	if err != nil {
		die(err)
	}
	ev2.IdempotencyKey = key + ":outcome"
	seq2, err := eng.Append(ctx, ev2)
	if err != nil {
		die(err)
	}
	fmt.Printf("%d\t%d\t%s\n", seq, seq2, effect)
}

// pairKey names the pair. The journal requires a key on an intent row; the
// walk's rows carry the payload so two sessions of one run never collide.
func pairKey(runID, effect string, raw json.RawMessage) string {
	sum := fnv.New32a()
	_, _ = sum.Write(raw)
	return fmt.Sprintf("walk:%s:%s:%08x", runID, effect, sum.Sum32())
}

func quote(s string) string {
	raw, err := json.Marshal(s)
	if err != nil {
		die(err)
	}
	return string(raw)
}

func die(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// filepath is referenced by the engine's own path rule; the import stays
// reachable for a future --db that resolves relative to $MROOT.
var _ = filepath.Join
