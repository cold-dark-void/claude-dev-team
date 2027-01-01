package chief

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
)

// Handler returns the Chief's one interface (AC6): the HTTP API the web UI
// consumes. Every verb the Chief offers is here — there is no CLI verb and
// no second interface. The routes:
//
//	POST /v1/route                       route work to a Surface (AC1)
//	POST /v1/runs/{run}/corrections      queue one correction (AC4, SPEC-044 ### CDT-828)
//	GET  /v1/runs/{run}/corrections      the correction queue, read-only
//	                                     (SPEC-057 CDT-855-C2 AC5)
//	POST /v1/runs/{run}/acknowledge      acknowledge the run's failed corrections
//	                                     (SPEC-045 ### CDT-888 AC4)
//	POST /v1/runs/{run}/answer           rule one open halt (SPEC-056 ### CDT-871 AC4)
//	POST /v1/runs/{run}/stop             the operator halt (SPEC-045 AC2)
//	POST /v1/runs/{run}/suspend          the operator park (SPEC-054 AC1)
//	POST /v1/runs/{run}/resume           the same-run continuation (AC2)
//	POST /v1/runs/{run}/retry            a new attempt of the ticket (AC2)
//	GET  /v1/runs                        run status, from the journal (AC2)
//	GET  /v1/runs/{run}                  one run's status
//	GET  /v1/runs/{run}/events           the run's journal rows (SPEC-045 AC3)
//	GET  /v1/runs/{run}/output?lines=N   the run's bounded transcript tail (AC3)
//	GET  /v1/runs/{run}/output/stream    the run's transcript as one SSE feed (SPEC-047 M3)
//	GET  /v1/runs/{run}/subagents        the run's helper agents, from the host
//	                                     session tree (SPEC-045 ### CDT-836 AC1)
//	GET  /v1/model?agent=<agent>         the Model map preflight (AC4)
//	GET  /v1/tickets                     the open backlog store items, read-only
//	                                     (SPEC-056 ### CDT-869 AC3)
//	GET  /v1/queue                       the C5 slot ledger (AC2)
//	GET  /v1/checks                      the per-run integrity reading (AC2)
//	GET  /v1/standup                     the stand-up report (AC2)
//	GET  /v1/halts                       named halts, reason + retry budget (AC5)
//	GET  /v1/graph                       the C3 lifecycle graph (AC3)
//	GET  /v1/version                     the served build identity (SPEC-043 CDT-678 AC1)
//	GET  /v1/stream                      the journal as one SSE feed (SPEC-047 M1)
func (c *Chief) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/route", c.apiRoute)
	mux.HandleFunc("GET /v1/runs", c.apiRuns)
	mux.HandleFunc("GET /v1/runs/{runID}", c.apiRun)
	mux.HandleFunc("GET /v1/runs/{runID}/events", c.apiRunEvents)
	mux.HandleFunc("GET /v1/runs/{runID}/output", c.apiRunOutput)
	mux.HandleFunc("GET /v1/runs/{runID}/output/stream", c.apiRunOutputStream)
	mux.HandleFunc("GET /v1/runs/{runID}/subagents", c.apiRunSubagents)
	mux.HandleFunc("GET /v1/runs/{runID}/corrections", c.apiRunCorrections)
	mux.HandleFunc("GET /v1/runs/{runID}/decisions", c.apiRunDecisions)
	mux.HandleFunc("POST /v1/runs/{runID}/corrections", c.apiCorrect)
	mux.HandleFunc("POST /v1/runs/{runID}/acknowledge", c.apiAcknowledge)
	mux.HandleFunc("POST /v1/runs/{runID}/answer", c.apiAnswer)
	mux.HandleFunc("POST /v1/runs/{runID}/stop", c.apiStop)
	mux.HandleFunc("POST /v1/runs/{runID}/suspend", c.apiSuspend)
	mux.HandleFunc("POST /v1/runs/{runID}/resume", c.apiResume)
	mux.HandleFunc("POST /v1/runs/{runID}/retry", c.apiRetry)
	mux.HandleFunc("GET /v1/model", c.apiModel)
	mux.HandleFunc("GET /v1/tickets", c.apiTickets)
	mux.HandleFunc("GET /v1/queue", c.apiQueue)
	mux.HandleFunc("GET /v1/checks", c.apiChecks)
	mux.HandleFunc("GET /v1/standup", c.apiStandup)
	mux.HandleFunc("GET /v1/halts", c.apiHalts)
	mux.HandleFunc("GET /v1/graph", c.apiGraph)
	mux.HandleFunc("GET /v1/version", c.apiVersion)
	mux.HandleFunc("GET /v1/stream", c.apiStream)
	return mux
}

// apiRoute serves POST /v1/route.
func (c *Chief) apiRoute(w http.ResponseWriter, r *http.Request) {
	var req RouteRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, err)
		return
	}
	res, err := c.Route(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// apiTickets serves GET /v1/tickets: the open items of the plugin-owned
// backlog store — id, title, state — that the Run a ticket dialog suggests
// (SPEC-056 ### CDT-869 AC3). The verb is read-only: the control plane owns no
// ticket record, and POST /v1/route stays the only write. A store the seam
// cannot read answers the empty set with a 200, never a 500, so the dialog
// opens with no suggestions and its form stays submittable.
func (c *Chief) apiTickets(w http.ResponseWriter, r *http.Request) {
	ts, err := c.openTickets.Open(r.Context())
	if err != nil {
		// The read is a suggestion source: the page has no answer for a
		// failure, so the degradation is the empty set.
		ts = nil
	}
	if ts == nil {
		// The list surface is an empty set, never a null.
		ts = []TicketSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tickets": ts})
}

// apiRuns serves GET /v1/runs: the board rows — the replayed status plus the
// detail fields the run detail view and the ticket grouping read (SPEC-045
// AC3/AC5), the composed command and the budget caps in effect included
// (SPEC-046 M9).
func (c *Chief) apiRuns(w http.ResponseWriter, r *http.Request) {
	// Capture the cursor before copying rows. A fold landing during Details
	// then cannot move the cursor past the rows this response served.
	seq := c.boardCursor()
	if max, maxErr := journal.MaxSeq(r.Context(), c.eng); maxErr == nil && (seq == 0 || seq > max) {
		seq = max
	}
	runs, err := c.Details(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if len(runs) > 0 && seq == 0 {
		writeError(w, fmt.Errorf("chief: snapshot sequence unavailable"))
		return
	}
	// The digest gate (SPEC-056 ### CDT-872 AC2): the Today page asks for the
	// day's decision cards with the rows; every other read stays the plain board
	// read and pays no ledger walk.
	if wantsTodayDigest(r.URL.Query()) {
		c.fillTodayDigest(r.Context(), runs, c.now())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runs": runs, "seq": seq,
	})
}

// apiRun serves GET /v1/runs/{runID}: one run's detail. The run options in
// effect — the composed command and the two caps — ride the same journal fold
// (SPEC-046 M9).
func (c *Chief) apiRun(w http.ResponseWriter, r *http.Request) {
	rs, err := c.Detail(r.Context(), r.PathValue("runID"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

// apiRunEvents serves GET /v1/runs/{runID}/events: the run's full journal row
// list (SPEC-045 AC3). The rows are the closed event set as the journal
// carries them — the detail view renders them, it never re-derives state.
func (c *Chief) apiRunEvents(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("runID")
	events, err := c.eng.Events(r.Context(), runID)
	if err != nil {
		writeError(w, err)
		return
	}
	if len(events) == 0 {
		writeError(w, fmt.Errorf("%w: %s", ErrUnknownRun, runID))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run_id": runID, "events": events})
}

// apiRunOutput serves GET /v1/runs/{runID}/output?lines=N: the bounded tail
// of the run's host transcript, read-only (SPEC-045 AC3). An absent
// transcript answers 200 with an empty tail and its reason.
func (c *Chief) apiRunOutput(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("lines")
	lines := 0
	if raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, fmt.Errorf("%w: lines must be an integer: %v", ErrInvalid, err))
			return
		}
		lines = n
	}
	tail, err := c.RunOutput(r.Context(), r.PathValue("runID"), lines)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tail)
}

// apiRunSubagents serves GET /v1/runs/{runID}/subagents: the run's helper
// agents, read from the host session tree through chiefd
// (SPEC-045 ### CDT-836 AC1). A tree the host does not carry answers 200 with
// an empty set and its reason, never an error — the detail view draws the rows
// it is given.
func (c *Chief) apiRunSubagents(w http.ResponseWriter, r *http.Request) {
	set, err := c.RunSubagents(r.Context(), r.PathValue("runID"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}

// apiModel serves GET /v1/model?agent=<agent>: the Model map preflight
// (SPEC-045 AC4) through the same ModelResolver seam a route rides — one copy
// of the map, and a read that writes nothing.
func (c *Chief) apiModel(w http.ResponseWriter, r *http.Request) {
	agentName := r.URL.Query().Get("agent")
	model, source, err := c.models.Resolve(r.Context(), agentName)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"agent": agentName, "model": model, "source": source,
	})
}

// apiRunCorrections serves GET /v1/runs/{runID}/corrections: the run's
// correction queue, read-only (SPEC-057 CDT-855-C2 AC5). The projection is the
// one GET /v1/runs/{runID} serves in its corrections array — Chief.Corrections
// and the board row both fold off chief.correctionReports — so the route and
// the array agree by construction, entry for entry. The read writes no journal
// row and moves no correction state: POST /v1/runs/{runID}/corrections stays the
// only write, and a terminal run answers the closed reading (failed, run ended),
// never queued.
func (c *Chief) apiRunCorrections(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("runID")
	cs, err := c.Corrections(r.Context(), runID)
	if err != nil {
		writeError(w, err)
		return
	}
	if cs == nil {
		// The list surface is an empty set, never a null: the run exists and
		// carries no correction.
		cs = []CorrectionReport{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"run_id": runID, "corrections": cs})
}

// apiRunDecisions serves GET /v1/runs/{runID}/decisions: the run's decision
// cards, read-only (SPEC-056 ### CDT-870 AC6). The projection is
// Chief.RunDecisions — the ticket's ledger set filtered to the run — so the
// decisions tab and the ledger agree entry for entry. An absent ledger answers
// 200 with an empty list, never a null; an unknown run answers 404 and an
// unsafe ticket id 400 through the API's typed errors. The read writes no
// journal row and no ledger line: skills/autopilot/append-card.sh stays the
// only writer.
func (c *Chief) apiRunDecisions(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("runID")
	cs, err := c.RunDecisions(r.Context(), runID)
	if err != nil {
		writeError(w, err)
		return
	}
	if cs == nil {
		cs = []DecisionCard{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"run_id": runID, "decisions": cs})
}

// apiCorrect serves POST /v1/runs/{runID}/corrections. The 202 answers
// state:"queued" — the state the verb actually reached: the correction is on
// the journal's agent.steer intent row, and the injection into the host session
// happens later, at the next tool boundary inside the turn or the next turn end
// (SPEC-044 ### CDT-828 AC1). The running state of every correction reads on
// the detail surface: RunStatus.corrections on GET /v1/runs and
// GET /v1/runs/{runID}, and on GET /v1/runs/{runID}/corrections
// (chief.correctionReports).
func (c *Chief) apiCorrect(w http.ResponseWriter, r *http.Request) {
	var req CorrectRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, err)
		return
	}
	req.RunID = r.PathValue("runID")
	if err := c.Correct(r.Context(), req); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": req.RunID,
		"state": CorrectionQueued})
}

// apiAcknowledge serves POST /v1/runs/{runID}/acknowledge (SPEC-045 ### CDT-888
// AC4): the operator's acknowledgment of the run's failed corrections. The body
// is not read — the verb is run-level and acknowledges every currently failed,
// unacknowledged correction. 202 names the seqs it acknowledged, an empty list
// when none stood, and the acknowledged flag then rides every read surface that
// serves the queue. An unknown run answers the typed 404 the other run verbs
// answer; a record the Chief cannot write answers its typed error and leaves the
// corrections unacknowledged.
func (c *Chief) apiAcknowledge(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("runID")
	seqs, err := c.Acknowledge(r.Context(), runID)
	if err != nil {
		writeError(w, err)
		return
	}
	if seqs == nil {
		// The list surface is an empty set, never a null.
		seqs = []int64{}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"run_id": runID, "acknowledged": seqs})
}

// apiAnswer serves POST /v1/runs/{runID}/answer (SPEC-056 ### CDT-871 AC4): the
// card's ruling on an open halt. 202 names the answer's journal seq, the card's
// verdict, and the run's new state. A malformed ruling is a typed 400, an
// unknown run the typed 404 the other run verbs answer, and a run that is not
// an open halt a typed 409; every refusal writes no card and no journal row.
func (c *Chief) apiAnswer(w http.ResponseWriter, r *http.Request) {
	var req AnswerRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, err)
		return
	}
	req.RunID = r.PathValue("runID")
	res, err := c.Answer(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, res)
}

// apiStop serves POST /v1/runs/{runID}/stop: the operator halt (SPEC-045 AC2).
// 202 carries the halt the journal now names; a state that cannot take the
// action answers its typed refusal (AC7).
func (c *Chief) apiStop(w http.ResponseWriter, r *http.Request) {
	res, err := c.Stop(r.Context(), r.PathValue("runID"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, res)
}

// apiSuspend serves POST /v1/runs/{runID}/suspend: the operator park
// (SPEC-054 AC1). 202 carries the park the journal now names. `?force=true`
// answers the boundary report by recording the items the unload ends (AC4);
// the blocker refusal, the state refusals, and the terminal refusal each
// answer their own typed conflict (AC1, AC7).
func (c *Chief) apiSuspend(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	force := q.Get("force")
	if force != "" && force != "true" && force != "false" {
		writeError(w, fmt.Errorf("%w: force=%q is not true or false", ErrInvalid, force))
		return
	}
	res, err := c.Suspend(r.Context(), r.PathValue("runID"), force == "true")
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, res)
}

// apiResume serves POST /v1/runs/{runID}/resume: the same-run continuation
// through the resume seam (SPEC-045 AC2). 202 names the run it resumed; the
// spent budget, the host with no resume route, and the journal with no session
// id each answer their own refusal (AC7).
func (c *Chief) apiResume(w http.ResponseWriter, r *http.Request) {
	res, err := c.Resume(r.Context(), r.PathValue("runID"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, res)
}

// apiRetry serves POST /v1/runs/{runID}/retry: a new run at the ticket's next
// attempt (SPEC-045 AC2). The body is optional — `{"host":"grok"}` names the
// host, empty derives it from the old run's start record — and the answer is
// the new run id.
func (c *Chief) apiRetry(w http.ResponseWriter, r *http.Request) {
	var req RetryRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, err)
		return
	}
	res, err := c.Retry(r.Context(), r.PathValue("runID"), req.Host)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// apiQueue serves GET /v1/queue.
func (c *Chief) apiQueue(w http.ResponseWriter, r *http.Request) {
	slots, err := c.Queue.Slots(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"slots": slots})
}

// apiChecks serves GET /v1/checks.
func (c *Chief) apiChecks(w http.ResponseWriter, r *http.Request) {
	checks, err := c.Checks(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"checks": checks})
}

// apiStandup serves GET /v1/standup.
func (c *Chief) apiStandup(w http.ResponseWriter, r *http.Request) {
	up, err := c.Standup(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, up)
}

// apiHalts serves GET /v1/halts. The read is pure: the pages are the watch
// loop's work, never a side effect of a GET.
func (c *Chief) apiHalts(w http.ResponseWriter, r *http.Request) {
	halts, err := c.Halts(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"halts": halts})
}

// apiGraph serves GET /v1/graph: the C3 lifecycle graph the board draws —
// the validated graph data of control-plane/lifecycle, from the committed
// file, never a second copy and never a rendering. The run's current
// position rides the run rows (the state field names the run-state vertex);
// the board marks it on the drawing.
func (c *Chief) apiGraph(w http.ResponseWriter, r *http.Request) {
	g, err := c.Graph()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// apiVersion serves GET /v1/version: the identity stamped into this binary at
// build time (SPEC-043 CDT-678 AC1). The version and commit are the binary's
// own, never a file read, so the answer names the code that is running — what
// the verify row and the web UI show. An unstamped binary answers
// DefaultVersion ("dev") and an empty commit. plugin_version is the one
// exception: it names the plugin the running chiefd serves, and the plugin
// updates under a live process, so it is read from the manifest at
// $MROOT/.claude-plugin/plugin.json (SPEC-045 ### CDT-789 AC4) — chiefd's own
// stamp stays chiefd-only. A manifest the process cannot read answers the
// empty string, and the page renders no plugin version (the honest-blank law).
// started_unix_ms is when this Chief was built, so the Console's status bar can
// print the uptime it was served (CDT-763-C8 ruling H2). hostname is the node
// this process runs on (os.Hostname, CDT-763-F2 ruling T5.7) — the rail's foot
// words it. release_watch is the last post-release watch pass's report — the
// release it found, or the plain reason it found none (SPEC-063 ### CDT-906
// AC2) — so a watch that finds nothing is visible from here. The read writes
// nothing.
func (c *Chief) apiVersion(w http.ResponseWriter, r *http.Request) {
	waits, waitNote := c.sessionWaitsInForce()
	writeJSON(w, http.StatusOK, map[string]any{
		"version": c.version, "commit": c.commit,
		"plugin_version":    c.pluginVersion(),
		"started_unix_ms":   c.started.UnixMilli(),
		"hostname":          c.hostname,
		"release_watch":     c.LastReleaseWatch(),
		"session_wait_s":    waits,
		"session_wait_note": waitNote,
	})
}

// sessionWaitsInForce is the shared Model-map reader's answer for every known
// host. The endpoint is read-only: an invalid entry still answers the host
// default and carries one keyed note beside the numeric bounds.
func (c *Chief) sessionWaitsInForce() (map[string]int, string) {
	waits := make(map[string]int, len(hostadapter.Hosts))
	note := ""
	home := func() string {
		h, _ := defaultHome()
		return h
	}
	for _, host := range hostadapter.Hosts {
		defaultSeconds := int(agent.HostSessionWaitDefault(string(host)).Seconds())
		seconds, n := queue.ResolveHostSessionWait(c.mroot, home, string(host), defaultSeconds)
		waits[string(host)] = seconds
		if note == "" && n != "" {
			note = n
		}
	}
	return waits, note
}

// pluginVersion reads the version the plugin manifest carries — the plugin
// version the rail names beside chiefd's. The read is the mroot seam's, the
// same root the store read rides (SPEC-045 M8), and it writes nothing. A
// missing manifest, an unreadable one, and a manifest with no version all
// answer the empty string.
func (c *Chief) pluginVersion() string {
	root, err := c.mroot()
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "plugin.json"))
	if err != nil {
		return ""
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if jsonUnmarshal(raw, &manifest) != nil {
		return ""
	}
	return manifest.Version
}

// decodeBody reads one JSON request body. An empty body is an empty object,
// so a query verb's callers need no body at all.
func decodeBody(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%w: request body is not JSON: %v", ErrInvalid, err)
	}
	return nil
}

// writeJSON writes one JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// statusOf maps the typed errors to the API's status codes.
func statusOf(err error) int {
	switch {
	case errors.Is(err, ErrInvalid), errors.Is(err, ErrUnknownRoute),
		errors.Is(err, hostadapter.ErrUnknownHost),
		errors.Is(err, hostadapter.ErrUnsupportedCapability),
		errors.Is(err, journal.ErrInvalid):
		return http.StatusBadRequest
	case errors.Is(err, ErrUnknownRun), errors.Is(err, ErrNotSteerable):
		return http.StatusNotFound
	case errors.Is(err, ErrStartUnconfirmed):
		return http.StatusGatewayTimeout
	// The lease and terminal-state refusals and the operator actions' state
	// refusals (SPEC-045 AC7) are all conflicts with the run's current state.
	// The ticket route's refusals are not listed here: they chain to
	// ErrInvalid above, which is their one mapping — the autopilot token
	// (SPEC-045 M3) and the run options, advisor model token, and epic-option
	// refusals (SPEC-046 M3/M4) included.
	case errors.Is(err, ErrRunExists), errors.Is(err, agent.ErrRunning),
		errors.Is(err, journal.ErrLeaseHeld), errors.Is(err, journal.ErrTerminalState),
		errors.Is(err, journal.ErrStaleToken), errors.Is(err, journal.ErrNotOwner),
		errors.Is(err, ErrNotSuspendable), errors.Is(err, ErrAlreadySuspended),
		errors.Is(err, ErrSuspendBlocked),
		errors.Is(err, ErrNotResumable), errors.Is(err, ErrNotAnswerable),
		errors.Is(err, ErrNotRetryable), errors.Is(err, ErrLiveAttempt), errors.Is(err, ErrSupersededAttempt),
		errors.Is(err, ErrNoJournaledSession), errors.Is(err, ErrNoSessionForSteer),
		errors.Is(err, ErrNotStoppable), errors.Is(err, journal.ErrBudgetExhausted):
		return http.StatusConflict
	// The stream registry cap (SPEC-047 M6) is a temporary overload, not a
	// malformed request and not a conflict with a run's state: the client may
	// get a slot when one closes. The stream's pre-frame journal read failure
	// (SPEC-044 CDT-808 AC7) is the same kind of temporary: the reconnect
	// retries the read.
	case errors.Is(err, ErrStreamCap), errors.Is(err, ErrStreamJournal):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// writeError writes one JSON error response. The typed errors name their
// cause; the message carries no more than the error already does.
func writeError(w http.ResponseWriter, err error) {
	writeJSON(w, statusOf(err), map[string]any{
		"error": strings.TrimSpace(err.Error()),
	})
}
