package chief

import (
	"errors"
	"fmt"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The chief's typed errors.
var (
	// ErrInvalid is a malformed route, correction, or query.
	ErrInvalid = errors.New("chief: invalid input")
	// ErrUnknownRoute is a route kind outside the closed set.
	ErrUnknownRoute = errors.New("chief: unknown route kind")
	// ErrRunExists refuses a second route onto a run id the journal
	// already carries.
	ErrRunExists = errors.New("chief: a run already exists for the ticket")
	// ErrUnknownRun names a run the journal holds no row for.
	ErrUnknownRun = errors.New("chief: unknown run")
	// ErrNotSteerable refuses a correction whose run names no host the
	// chief can derive: the correction route rides the C6 steer path, and
	// the host is the frame's encoder. The API request carries the host
	// when the chief holds no record of the start.
	ErrNotSteerable = errors.New("chief: the run names no host for a correction")
	// ErrStartUnconfirmed answers a route whose start wait expired or
	// whose caller left: the start goroutine keeps going under the chief's
	// base context, so the run may have claimed after the answer — a
	// retried route then refuses with ErrRunExists.
	ErrStartUnconfirmed = errors.New("chief: the run's start was not confirmed")
	// ErrNoPluginRoot refuses a record root that is not a dev-team
	// checkout: chiefd is deployed on a dev-team checkout and the seams
	// exec the plugin's own CLIs from it — the failure is typed and
	// visible, never a silent one.
	ErrNoPluginRoot = errors.New("chief: the record root is not a dev-team checkout")
	// ErrIllegalAutopilot is an autopilot token the plugin's own flag
	// parser refuses (SPEC-045 M3): skills/autopilot/parse-flags.sh exits 64
	// on it. It chains to ErrInvalid for the same 400 answer.
	ErrIllegalAutopilot = fmt.Errorf("%w: illegal autopilot token", ErrInvalid)
	// ErrIllegalRunOption is a tier, council-tier, or max-loc value the
	// plugin's own flag parser refuses (SPEC-046 M3):
	// skills/autopilot/parse-flags.sh exits 64 on it.
	ErrIllegalRunOption = fmt.Errorf("%w: illegal run option", ErrInvalid)
	// ErrIllegalAdvisorModel is a --with-advisor model token the plugin's own
	// advisor parser refuses (SPEC-046 M3, SPEC-039 M37):
	// skills/advisor/parse-flags.sh exits 64 on it.
	ErrIllegalAdvisorModel = fmt.Errorf("%w: illegal advisor model token", ErrInvalid)
	// ErrIllegalOptionNumber is a concurrency or budget-cap value that is not
	// an integer of at least 1 (SPEC-046 M3): the CDT-573 grammar, cited not
	// copied, and the caps' positive-integer rule with no upper ceiling
	// (SPEC-033 N14).
	ErrIllegalOptionNumber = fmt.Errorf("%w: run option is not a positive integer",
		ErrInvalid)
	// ErrOrchestrateOnlyOption is a run option a route that rides another
	// Surface carries (SPEC-046 M4, extended by SPEC-056 ### CDT-869 AC4):
	// /epic, /kickoff, and /debug take --worktree and --release alone, so the
	// option does not apply and the route refuses it by name.
	ErrOrchestrateOnlyOption = fmt.Errorf("%w: option does not apply to this workflow",
		ErrInvalid)
	// ErrIllegalWorkflow is a run workflow outside the closed set a ticket
	// route can ride (SPEC-056 ### CDT-869 AC4): the dialog's single-choice
	// field names the Surface the run rides, so anything outside RunWorkflows
	// is a malformed request. It chains to ErrInvalid for the same 400 answer.
	ErrIllegalWorkflow = fmt.Errorf("%w: illegal run workflow", ErrInvalid)
	// ErrIllegalModelSlug is a model override the plugin's own model-slug
	// grammar refuses (SPEC-056 ### CDT-869 AC4):
	// skills/model-map/slug-grammar.sh exits 1 on it.
	ErrIllegalModelSlug = fmt.Errorf("%w: illegal model override", ErrInvalid)
	// ErrNotStoppable refuses a stop of a run outside running and claimed
	// (SPEC-045 M4/AC7). The state is the reason, so it is a conflict.
	ErrNotStoppable = errors.New("chief: the run is not stoppable")
	// ErrNotResumable refuses a resume of a run that is not in a named halt
	// state, and one whose recorded host the matrix denies the resume route
	// for (SPEC-045 M5/AC7).
	ErrNotResumable = errors.New("chief: the run is not resumable")
	// ErrNotRetryable refuses a retry of a run outside failed and
	// halted:<reason> (SPEC-045 M6/AC7).
	ErrNotRetryable = errors.New("chief: the run is not retryable")
	// ErrLiveAttempt refuses a second live attempt of one ticket.
	ErrLiveAttempt = errors.New("chief: a live attempt already exists for the ticket")
	// ErrSupersededAttempt refuses recovery of an attempt the ticket family
	// has already moved beyond.
	ErrSupersededAttempt = errors.New("chief: the run is superseded by a newer attempt")
	// ErrResumeSpent refuses a resume whose halt reason has no retry budget
	// left. It chains the journal's own budget exhaustion, so the budget rule
	// stays the one replay enforces (SPEC-045 M5): halted:operator_halt
	// carries budget 0 and is never resumable — its recovery path is retry.
	ErrResumeSpent = fmt.Errorf("%w: the halt's retry budget is spent",
		journal.ErrBudgetExhausted)
	// ErrNoJournaledSession refuses a resume whose journal names no host
	// session id (SPEC-045 M5): the durable agent.session rows are the only
	// resume source, and the in-memory capture is never one.
	ErrNoJournaledSession = errors.New("chief: the run journals no host session id")
	// ErrNoSessionForSteer refuses a correction for a host whose steer frame
	// names the session it addresses, when no session id resolves anywhere:
	// the request carries none, the chief holds no capture, and the journal
	// carries no agent.session row (SPEC-044 CDT-695 AC2). CDT-673's defect
	// was the silent shape — the empty-id frame was delivered and journaled
	// delivered while the host ignored it. The refusal is named, maps to 409,
	// and lands before the steer verb, so no agent.steer intent row exists.
	ErrNoSessionForSteer = errors.New("chief: the run names no host session id to steer")
	// ErrNotAnswerable refuses an answer to a run that is not an open halt
	// (SPEC-056 ### CDT-871 AC4): the inbox opens a run the board serves
	// needs_operator with a served halt, and a ruling addressed to anything
	// else — a running run, finished history, the halt the operator chose —
	// conflicts with the run's state. The refusal writes no card and no row.
	ErrNotAnswerable = errors.New("chief: the run is not an open halt")
	// ErrNotSuspendable refuses a suspend of a run the machine cannot park
	// (SPEC-054 AC1): a claimed run records no runner to unload, and a named
	// halt names a failure a deliberate park is not (D1). The `paused` source
	// state SPEC-054 pre-authorizes for CDT-833 lands with that ticket; today
	// it answers this refusal with its state named.
	ErrNotSuspendable = errors.New("chief: the run is not suspendable")
	// ErrAlreadySuspended refuses a second suspend of a run the journal
	// already parks in `suspended` (SPEC-054 AC1): its runner is unloaded, its
	// slot is free, and only a resume moves it.
	ErrAlreadySuspended = errors.New("chief: the run is already suspended")
	// ErrSuspendBlocked refuses a suspend whose boundary report names a
	// subagent or a background shell that `session/load` cannot restore
	// (SPEC-054 AC4). The refusal names every blocker by its own name;
	// `?force=true` parks the run and records the lost items in the
	// run_suspended row.
	ErrSuspendBlocked = errors.New("chief: the run's session carries items the unload ends")
	// ErrCantWriteAckRecord refuses an acknowledgment whose record line the
	// Chief cannot append (SPEC-045 ### CDT-888 AC4). The corrections the verb
	// named stay unacknowledged and keep paging — a failed write never reads as
	// an acknowledgment. The record is the Chief's own
	// (.claude/runs/chief/acknowledged.jsonl), so the refusal is the service's
	// failure: 500, the API's one mapping for a write it could not do.
	ErrCantWriteAckRecord = errors.New("chief: the acknowledgment record is unwritable")
)
