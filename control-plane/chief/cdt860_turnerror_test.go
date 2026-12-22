package chief

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-860 AC7: the turn-error ladder. The evidence is the CDT-859
// fixture session tree, extended with the host's own update stream: the
// events.jsonl turn end whose outcome is `error`, and the `updates.jsonl`
// `turn_completed` frame whose `stop_reason` is `error` and whose `error_kind`
// is the host's own token. The fixtures are the recorded live shapes — the
// ms-precision event stamp the host writes and the microsecond stamp of the
// update frame — on a temp root with an injected clock.

// cdt860HostStampMS is one stamp in the form the session event log carries it:
// millisecond precision.
func cdt860HostStampMS(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

// cdt860ErroredTurn writes the session the turn-error ladder reads: a turn, a
// tool call, and the errored turn end at the given stamp, paired in the update
// stream with the frame that names the host's own kind. An empty kind writes a
// frame with no `error_kind` at all — the arm that names nothing.
func (f *cdt859Session) cdt860ErroredTurn(at time.Time, kind string) {
	meta := ""
	if kind != "" {
		meta = fmt.Sprintf(`,"error_kind":%q`, kind)
	}
	frame := fmt.Sprintf(`{"timestamp":%d,"timestamp_us":%d,`+
		`"method":"session/update","params":{"sessionId":%q,`+
		`"update":{"sessionUpdate":"turn_completed","prompt_id":"prompt-1",`+
		`"stop_reason":"error","agent_result":"response truncated by max_tokens"%s}}}`,
		at.Unix(), at.UnixNano()/1000, f.sid, meta)
	writeFile(f.t, filepath.Join(f.dir, "updates.jsonl"), frame+"\n")
	f.events(
		cdt859EventLine(sessionEventTurnStarted, cdt860HostStampMS(at.Add(-time.Minute)), ""),
		cdt859EventLine(sessionEventToolCompleted, cdt860HostStampMS(at.Add(-30*time.Second)), "ok"),
		fmt.Sprintf(`{"ts":%q,"type":%q,"outcome":%q}`,
			cdt860HostStampMS(at), sessionEventTurnEnded, sessionOutcomeError),
	)
}

// cdt860AppendErroredTurn appends a second errored turn to the session.
func (f *cdt859Session) cdt860AppendErroredTurn(at time.Time, kind string) {
	raw, err := os.ReadFile(filepath.Join(f.dir, "updates.jsonl"))
	if err != nil {
		f.t.Fatal(err)
	}
	meta := ""
	if kind != "" {
		meta = fmt.Sprintf(`,"error_kind":%q`, kind)
	}
	frame := fmt.Sprintf(`{"timestamp":%d,"timestamp_us":%d,`+
		`"method":"session/update","params":{"sessionId":%q,`+
		`"update":{"sessionUpdate":"turn_completed","prompt_id":"prompt-2",`+
		`"stop_reason":"error","agent_result":"response truncated by max_tokens"%s}}}`,
		at.Unix(), at.UnixNano()/1000, f.sid, meta)
	writeFile(f.t, filepath.Join(f.dir, "updates.jsonl"), string(raw)+frame+"\n")
	f.appendEvent(fmt.Sprintf(`{"ts":%q,"type":%q,"outcome":%q}`,
		cdt860HostStampMS(at), sessionEventTurnEnded, sessionOutcomeError))
}

// cdt860TurnRun seeds one running Grok run on an errored-turn session at the
// given stamp and answers its start token, so a test can move the attempt's
// progress stamp.
func cdt860TurnRun(t *testing.T, eng *journal.Engine, runID string,
	erroredAt time.Time, kind string) (*cdt859Session, int64) {
	t.Helper()
	f := cdt859FixSession(t, "sess-"+runID)
	f.cdt860ErroredTurn(erroredAt, kind)
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Now = func() time.Time { return erroredAt }
	token, err := m.Claim(ctx, "node-agent-1", runID, "orchestrate", "opus")
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, "node-agent-1", token, "opus"); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	appendSeededEffect(t, eng, runID, agent.EffectStart,
		map[string]any{"command": "grok", "args": []string{"-p"}, "attempt": 1},
		fmt.Sprintf("agent:start:%s#1", runID))
	appendSeededEffect(t, eng, runID, agent.EffectSession,
		map[string]any{"session_id": f.sid, "attempt": 1},
		fmt.Sprintf("agent:session:%s#1", runID))
	return f, token
}

// cdt860Progress moves the attempt's durable progress stamp.
func cdt860Progress(t *testing.T, eng *journal.Engine, runID string, token int64, at time.Time) {
	t.Helper()
	m := run.New(eng, runID)
	m.Now = func() time.Time { return at }
	if err := m.Progress(context.Background(), "node-agent-1", token,
		journal.FormatTS(at)); err != nil {
		t.Fatalf("progress %s: %v", runID, err)
	}
}

// turnErrorChief is the ladder's chief on a fixed clock the test moves.
func turnErrorChief(t *testing.T, eng *journal.Engine, seam *fakeAgent,
	now func() time.Time) *Chief {
	t.Helper()
	c := newTestChief(t, eng, seam, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Now = now
	c.gitRun = func(_ context.Context, _ string, _ ...string) (string, error) {
		return "", fmt.Errorf("test: no git in this fixture")
	}
	return c
}

// turnErrorRows folds the turn-error steps out of one run's replay.
func turnErrorRows(t *testing.T, eng *journal.Engine, runID string) []RecoveryStep {
	t.Helper()
	var out []RecoveryStep
	for _, s := range recoveryStepsOf(stateOfRun(t, eng, runID)) {
		if s.Ladder == LadderTurnError {
			out = append(out, s)
		}
	}
	return out
}

// AC7: one qualifying errored turn gets one resume correction carrying the
// exact AC7 sentence, through the shipped correction path; a re-tick of the
// same episode writes nothing; the second qualifying error with no durable
// progress between asks the operator once and stops. No second correction, no
// halt, no budget spent.
func TestTurnErrorLadderSendsOneResumeCorrectionThenAsks(t *testing.T) {
	eng := newEngine(t)
	first := cdt859Stamp(0)
	at := first.Add(5 * time.Minute)
	f, _ := cdt860TurnRun(t, eng, "CDT-860-TE", first, "max_tokens")
	seam := &fakeAgent{}
	c := turnErrorChief(t, eng, seam, func() time.Time { return at })
	ctx := context.Background()

	steps, err := c.ScanTurnErrors(ctx)
	if err != nil {
		t.Fatalf("ScanTurnErrors: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepResumeCorrection {
		t.Fatalf("the first pass = %+v, want the one resume-correction step", steps)
	}
	if steps[0].Episode != journal.FormatTS(first) {
		t.Errorf("the episode = %q, want the ms-precision host stamp folded to the "+
			"record's canonical form %q", steps[0].Episode, journal.FormatTS(first))
	}
	if steps[0].Kind != "max_tokens" {
		t.Errorf("the kind = %q, want the host's own token", steps[0].Kind)
	}
	if TurnErrorResumeMessage != "Resume from your last step. Continue." {
		t.Errorf("the resume sentence drifted from the ticket's text: %q",
			TurnErrorResumeMessage)
	}
	frames := seam.steered()
	if len(frames) != 1 || !strings.Contains(frames[0], TurnErrorResumeMessage) {
		t.Fatalf("steer frames = %v, want the one AC7 sentence %q",
			frames, TurnErrorResumeMessage)
	}
	rows := turnErrorRows(t, eng, "CDT-860-TE")
	if len(rows) != 1 || rows[0].Step != stepResumeCorrection {
		t.Fatalf("the record carries %+v, want the one correction row", rows)
	}

	// A re-tick of the same episode is silent, across a fresh Chief too.
	if steps, err = c.ScanTurnErrors(ctx); err != nil {
		t.Fatal(err)
	} else if len(steps) != 0 {
		t.Errorf("the re-tick re-sent the episode: %+v", steps)
	}
	c2 := turnErrorChief(t, eng, seam, func() time.Time { return at })
	if steps, err = c2.ScanTurnErrors(ctx); err != nil {
		t.Fatal(err)
	} else if len(steps) != 0 {
		t.Errorf("the restarted chief re-sent the episode: %+v", steps)
	}

	// The second qualifying error, with no durable progress between: the
	// correction is spent, so the operator is asked, once, and the ladder stops.
	second := first.Add(30 * time.Minute)
	f.cdt860AppendErroredTurn(second, "max_tokens_truncation")
	at = second.Add(5 * time.Minute)
	c3 := turnErrorChief(t, eng, seam, func() time.Time { return at })
	steps, err = c3.ScanTurnErrors(ctx)
	if err != nil {
		t.Fatalf("the second error: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepQuestion {
		t.Fatalf("the second error = %+v, want the question step", steps)
	}
	if frames = seam.steered(); len(frames) != 1 {
		t.Errorf("the second error sent %d corrections, want no second correction: %v",
			len(frames), frames)
	}
	for i := 0; i < 2; i++ {
		if steps, err = c3.ScanTurnErrors(ctx); err != nil {
			t.Fatal(err)
		}
		if len(steps) != 0 {
			t.Errorf("the ladder spoke past its question: %+v", steps)
		}
	}
	rows = turnErrorRows(t, eng, "CDT-860-TE")
	if len(rows) != 2 || rows[1].Step != stepQuestion {
		t.Fatalf("the record carries %+v, want the correction and the question", rows)
	}

	// The question is served, and nothing was halted: the ladder corrects and
	// asks, and the retry budget is the operator's road, not this ladder's.
	srv := httptest.NewServer(c3.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/runs/CDT-860-TE"))
	for _, want := range []string{`"needs_operator":true`, `"operator_question"`} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /v1/runs/{run} carries no %s: %s", want, body)
		}
	}
	st := stateOfRun(t, eng, "CDT-860-TE")
	if st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want the run still running", st.Name())
	}
	if st.Halt != nil {
		t.Errorf("the ladder landed a halt: %+v", st.Halt)
	}
}

// AC7's progress clause: durable progress newer than the first error's turn end
// is the record's word that the correction bought a step, so the next
// qualifying error is a new episode with its own correction — the question is
// reserved for the pair that showed no progress at all.
func TestTurnErrorLadderSendsANewCorrectionAfterProgress(t *testing.T) {
	eng := newEngine(t)
	first := cdt859Stamp(0)
	at := first.Add(5 * time.Minute)
	f, token := cdt860TurnRun(t, eng, "CDT-860-TE-PROG", first, "max_tokens")
	seam := &fakeAgent{}
	c := turnErrorChief(t, eng, seam, func() time.Time { return at })
	ctx := context.Background()
	if steps, err := c.ScanTurnErrors(ctx); err != nil || len(steps) != 1 {
		t.Fatalf("the first pass = %+v (%v), want the one correction", steps, err)
	}

	mid := first.Add(10 * time.Minute)
	cdt860Progress(t, eng, "CDT-860-TE-PROG", token, mid)

	second := first.Add(20 * time.Minute)
	f.cdt860AppendErroredTurn(second, "max_tokens")
	at = second.Add(time.Minute)
	c2 := turnErrorChief(t, eng, seam, func() time.Time { return at })
	steps, err := c2.ScanTurnErrors(ctx)
	if err != nil {
		t.Fatalf("the second error: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepResumeCorrection {
		t.Fatalf("the second error after progress = %+v, want a new correction", steps)
	}
	if frames := seam.steered(); len(frames) != 2 {
		t.Errorf("steer frames = %d, want the pair of corrections", len(frames))
	}
	rows := turnErrorRows(t, eng, "CDT-860-TE-PROG")
	if len(rows) != 2 || rows[1].Step != stepResumeCorrection {
		t.Fatalf("the record carries %+v, want two correction rows", rows)
	}
	for _, r := range rows {
		if r.Episode == journal.FormatTS(first) || r.Episode == journal.FormatTS(second) {
			continue
		}
		t.Errorf("a row names an episode the session never had: %+v", r)
	}
}

// AC7's fail-closed arms: an errored turn whose kind the reading does not list,
// an errored turn with no readable kind, an update frame outside the pairing
// window, an absent update stream, an ordinary completed turn, and a session a
// helper is still running all trigger nothing.
func TestTurnErrorLadderStaysSilentOnItsNegativeArms(t *testing.T) {
	cases := []struct {
		name string
		// arm writes the session tree after the run's session is seeded.
		arm  func(t *testing.T, f *cdt859Session, at time.Time)
		kind string
	}{
		{"an unlisted kind", func(_ *testing.T, f *cdt859Session, at time.Time) {
			f.cdt860ErroredTurn(at, "loop-guard")
		}, "loop-guard"},
		{"no kind at all", func(_ *testing.T, f *cdt859Session, at time.Time) {
			f.cdt860ErroredTurn(at, "")
		}, ""},
		{"a frame outside the pairing window", nil, ""},
		{"no update stream", func(_ *testing.T, f *cdt859Session, at time.Time) {
			f.cdt860ErroredTurn(at, "max_tokens")
			if err := os.Remove(filepath.Join(f.dir, "updates.jsonl")); err != nil {
				f.t.Fatalf("remove the update stream: %v", err)
			}
		}, "max_tokens"},
		{"a completed turn", func(_ *testing.T, f *cdt859Session, at time.Time) {
			f.turnEndedIdle(at)
		}, ""},
		{"a helper still running", func(_ *testing.T, f *cdt859Session, at time.Time) {
			f.cdt860ErroredTurn(at, "max_tokens")
			f.subagent("sub-1", "running")
		}, "max_tokens"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			at0 := cdt859Stamp(0)
			f := cdt859FixSession(t, "sess-NEG")
			switch tc.name {
			case "a frame outside the pairing window":
				// The events turn end and the update frame are 40 s apart — the
				// kind of the turn the reading cannot pair.
				f.cdt860ErroredTurn(at0, "max_tokens")
				writeFile(t, filepath.Join(f.dir, "updates.jsonl"),
					fmt.Sprintf(`{"timestamp":%d,"timestamp_us":%d,`+
						`"method":"session/update","params":{"sessionId":%q,`+
						`"update":{"sessionUpdate":"turn_completed",`+
						`"stop_reason":"error","error_kind":"max_tokens"}}}`,
						at0.Add(40*time.Second).Unix(),
						at0.Add(40*time.Second).UnixNano()/1000, f.sid)+"\n")
			default:
				tc.arm(t, f, at0)
			}
			ctx := context.Background()
			m := run.New(eng, "CDT-860-NEG")
			m.Now = func() time.Time { return at0 }
			token, err := m.Claim(ctx, "node-agent-1", "CDT-860-NEG", "orchestrate", "opus")
			if err != nil {
				t.Fatalf("claim: %v", err)
			}
			if err := m.Start(ctx, "node-agent-1", token, "opus"); err != nil {
				t.Fatalf("start: %v", err)
			}
			appendSeededEffect(t, eng, "CDT-860-NEG", agent.EffectStart,
				map[string]any{"command": "grok", "args": []string{"-p"}, "attempt": 1},
				"agent:start:CDT-860-NEG#1")
			appendSeededEffect(t, eng, "CDT-860-NEG", agent.EffectSession,
				map[string]any{"session_id": f.sid, "attempt": 1},
				"agent:session:CDT-860-NEG#1")

			seam := &fakeAgent{}
			c := turnErrorChief(t, eng, seam,
				func() time.Time { return at0.Add(5 * time.Minute) })
			steps, err := c.ScanTurnErrors(ctx)
			if err != nil {
				t.Fatalf("ScanTurnErrors: %v", err)
			}
			if len(steps) != 0 {
				t.Fatalf("the arm ran a step: %+v", steps)
			}
			if rows := turnErrorRows(t, eng, "CDT-860-NEG"); len(rows) != 0 {
				t.Fatalf("the record carries %+v, want nothing", rows)
			}
			if frames := seam.steered(); len(frames) != 0 {
				t.Fatalf("the arm sent a correction: %v", frames)
			}
			if st := stateOfRun(t, eng, "CDT-860-NEG"); st.Status != journal.StatusRunning {
				t.Errorf("state = %s, want the run untouched", st.Name())
			}
		})
	}
}
