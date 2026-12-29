// CDT-714 T3 fixture view (SPEC-048 M10/AC8): the /v1 documents the staged
// live page reads, folded from the recorded journal rows in fixture.json —
// recorded rows only, never an invented one. The folds mirror chiefd's own
// readers for the kinds this window carries: the board row and the detail
// doc (chief/status, chief/detail.go detailOf), the queue slot state
// (queue/ledger.go), and the checks reading, whose flags the window cannot
// assert (no run_progress and no repair rows exist in it). The stream frames
// are the rows themselves. The stub reads window.__fixtures.lookup(path)
// with the query stripped, exactly as the stream harness's stub.js does.
(() => {
  "use strict";

  const conf = window.__conf || {};
  const fx = conf.fixture || {};
  const events = Array.isArray(fx.events) ? fx.events : [];
  const identity = (fx.provenance && fx.provenance.derived) || {};
  const chatRows = (fx.provenance && fx.provenance.chat) || [];
  const transcripts = (fx.provenance && fx.provenance.transcript) || {};
  const subagentSets = (fx.provenance && fx.provenance.subagents) || {};
  const decisionSets = (fx.provenance && fx.provenance.decisions) || {};
  const HOST_BY_COMMAND = { claude: "claude-code", grok: "grok", omp: "omp" };

  // The card question sentence is read by the page's one reader,
  // readHaltQuestion (web/halt-question.js), which the harness loads before
  // this file — the staged page and the shipped page carry no second copy of
  // the format.

  // attemptFromRunID (chief/detail.go): 1 for a plain slug, N for "-r<N>".
  function attemptOf(runID) {
    const i = runID.lastIndexOf("-r");
    if (i < 0) return 1;
    const tail = runID.slice(i + 2);
    const n = parseInt(tail, 10);
    return n >= 2 && String(n) === tail ? n : 1;
  }

  // LIFECYCLE_KINDS is the closed set chief/digest.go counts a day of, and
  // LIFECYCLE_BOUND is chief's lifecycleBound: the newest rows survive. The
  // staged fold mirrors the served fold (chief/boardcache.go's fold appends the
  // lifecycle rows it decodes), so the Today digest's four counts read the
  // window's own rows and the page never authors a figure
  // (SPEC-056 ### CDT-872 AC2).
  const LIFECYCLE_KINDS = new Set(["run_claimed", "run_started", "run_halted",
    "run_resumed", "run_suspended", "run_completed", "run_failed"]);
  const LIFECYCLE_BOUND = 64;

  // TODAY_CARDS is this window's day-card reading: the decision cards the
  // artboard depicts, recorded by the window in provenance.today_cards and
  // keyed by ticket. chiefd reads them at serve time off the ticket's ledger
  // set and narrows them to the day (chief/digest.go, SPEC-056 ### CDT-872
  // AC2); a staged window carries no ledger file, so it reads the recorded
  // cards and narrows them the same way — by the UTC date the stamp names, on
  // the recorded clock's day.
  const TODAY_CARDS = (fx.provenance && fx.provenance.today_cards) || {};
  const DIGEST_DAY = ((fx.provenance && fx.provenance.clock) || "").slice(0, 10);

  // The staged release fold mirrors chief/releasewatch.go's releaseEpisodeOf:
  // repair rows supply the episode identity, steps, supersede reading, and the
  // open question. A row outside the postrelease family or without a step is
  // not an episode and is skipped.
  const RELEASE_PREFIX = "postrelease:";
  const RELEASE_CLEARING_OUTCOMES = new Set(["green", "green_foreign",
    "clean", "verified", "foreign", "resumed", "moved", "ok", "complete"]);
  const RELEASE_CLEARING_STEP = {
    classify: "ci", rerun: "ci", version_check: "liveness", resume: "liveness",
  };
  const DEPLOY_CONDITION_CLEARING = {
    checkout: { step: "deploy", outcomes: ["checkout", "fast-forwarded"] },
    spawn: { step: "deploy", outcomes: ["spawned"] },
    suspend: { step: "deploy", outcomes: ["spawned"] },
    version: { step: "version_check", outcomes: ["ok"] },
    resume: { step: "resume", outcomes: ["resumed"] },
    liveness: { step: "liveness", outcomes: ["moved"] },
    tools: { step: "deploy", outcomes: ["tools"] },
    child: { step: "version_check", outcomes: ["ok"] },
  };

  function releaseRowsFromEvents(rows) {
    const out = [];
    for (const ev of rows) {
      if (ev.kind !== "repair") continue;
      const p = ev.payload || {};
      if (typeof p.target !== "string" || p.target.length <= RELEASE_PREFIX.length
          || !p.target.startsWith(RELEASE_PREFIX)) continue;
      let obs;
      try {
        obs = JSON.parse(p.observation || "");
      } catch (_) {
        continue;
      }
      if (!obs || !obs.step) continue;
      out.push({ obs, ts: ev.ts, seq: ev.seq });
    }
    return out;
  }

  function releaseStepFromRow(row) {
    const obs = row.obs;
    const step = { step: obs.step, ts: row.ts, seq: row.seq };
    for (const [key, value] of [["episode", obs.version],
      ["outcome", obs.outcome], ["detail", obs.detail], ["key_detail", obs.key]]) {
      if (value) step[key] = value;
    }
    return step;
  }

  function releaseNewestStep(steps, name) {
    let best = null;
    for (const step of steps) {
      if (step.step === name && (!best || step.seq > best.seq)) best = step;
    }
    return best;
  }

  function deployConditionOf(key) {
    const base = String(key || "").replace(/#[^#]*$/, "");
    return base.startsWith("deploy:") ? base.slice("deploy:".length) : "";
  }

  function releaseQuestionClearing(question) {
    if (question.outcome === "deploy") {
      const clearing = DEPLOY_CONDITION_CLEARING[deployConditionOf(question.key_detail)];
      if (clearing) return clearing;
    }
    const step = RELEASE_CLEARING_STEP[question.outcome] || question.outcome;
    return { step, outcomes: null };
  }

  function releaseQuestionOf(steps) {
    let question = null;
    for (const step of steps) {
      if (step.step === "question" && (!question || step.seq > question.seq)) {
        question = step;
      }
    }
    if (!question) return null;
    const clearing = releaseQuestionClearing(question);
    for (const step of steps) {
      if (step.seq <= question.seq || step.step !== clearing.step) continue;
      if (clearing.outcomes === null) {
        if (RELEASE_CLEARING_OUTCOMES.has(step.outcome)) return null;
      } else if (clearing.outcomes.includes(step.outcome)) {
        return null;
      }
    }
    return releaseNewestStep(steps, "supersede") ? null : question;
  }

  function releaseEpisodeFromEvents(rows) {
    const recorded = releaseRowsFromEvents(rows);
    if (!recorded.length) return null;
    const steps = recorded.map(releaseStepFromRow);
    let first = {};
    for (const row of recorded) {
      if (!first.version && row.obs.version) first = row.obs;
    }
    const ep = { version: first.version || "", sha: first.sha || "" };
    if (first.tickets && first.tickets.length) ep.tickets = first.tickets;
    if (steps.length) ep.steps = steps;
    if (releaseNewestStep(steps, "supersede")) ep.superseded = true;
    const question = releaseQuestionOf(steps);
    if (question) ep.operator_question = question.detail;
    return ep;
  }

  // One fold per run: the replayed board row (journal.State for the kinds
  // the window carries) plus the detail fields detailOf folds onto it.
  function foldRun(rows) {
    const d = { run_id: rows[0].run_id, state: "", stint: 0, halt: null,
      lifecycle: [] };
    const start = {}; // the newest run_started row's caps and limits
    for (const ev of rows) {
      const p = ev.payload || {};
      if (LIFECYCLE_KINDS.has(ev.kind)) {
        d.lifecycle.push({ kind: ev.kind, ts: ev.ts });
        if (d.lifecycle.length > LIFECYCLE_BOUND) d.lifecycle.shift();
      }
      if (ev.kind === "run_claimed") {
        d.state = "claimed";
        d.owner = p.owner; d.ticket = p.ticket;
        d.workflow = p.workflow; d.model = p.model;
      } else if (ev.kind === "lease_acquired") {
        d.owner = p.owner;
      } else if (ev.kind === "run_started") {
        d.state = "running";
        start.stall_limit_s = p.stall_limit_s || 0;
        start.progress_limit_s = p.progress_limit_s || 0;
        start.wallclock_cap_s = p.wallclock_cap_s || 0;
        start.iteration_cap_s = p.iteration_cap_s || 0;
        if (p.model) d.model = p.model;
      } else if (ev.kind === "stint_started") {
        d.stint = p.stint || d.stint;
      } else if (ev.kind === "heartbeat") {
        d.last_heartbeat_ts = ev.ts;
      } else if (ev.kind === "run_progress") {
        d.last_progress_ts = ev.ts;
        // CDT-763-F2 ruling T5.10: the phase the artboards depict rides the
        // run_progress row (the fixture's phase source; the live chiefd
        // derives the phase from the journal and the ticket's ledger set —
        // SPEC-044 ### CDT-816 — so a fixture row records its own phase).
        // stage is the conformance-only fill index (the STAGE_WORDS slot,
        // 0-based) — the fill readers consume it at the theme wave; the field
        // lands now so the source is one row.
        if (p.phase) d.phase = p.phase;
        if (p.stage !== undefined) d.stage = p.stage;
      } else if (ev.kind === "run_halted") {
        d.state = "halted:" + p.reason;
        // haltReport (chief/chief.go): the terminal card writes its question
        // into the workflow halt's detail — its BC, its gate, its rationale —
        // and chiefd parses all three with the one detail reader and serves
        // them on the halt report (SPEC-056 ### CDT-871 AC2). The staged fold
        // reads the same sentence with the page's one JavaScript reader, so the
        // staged page reads the fields live chiefd serves; a halt no card wrote
        // carries none of them, which is the explicit absence reading the card
        // prints.
        const q = readHaltQuestion(p.detail);
        d.halt = { run_id: d.run_id, seq: ev.seq, reason: p.reason,
          detail: p.detail || "", retry_budget: p.retry_budget || 0,
          retry_remaining: p.retry_remaining || 0, ts: ev.ts, notified: false };
        if (q) {
          d.halt.blocking_condition = q.bc;
          d.halt.gate = q.gate;
          d.halt.rationale = q.rationale;
        }
      } else if (ev.kind === "run_completed") {
        d.state = "completed";
        d.completedSeq = ev.seq;
      } else if (ev.kind === "run_failed") {
        d.state = "failed";
      } else if (ev.kind === "side_effect") {
        if (p.effect === "slot.grant" && p.outcome) d.slotState = "held";
        if (p.effect === "slot.wait" && !p.outcome) {
          d.slotState = "waiting";
          // The refused grant's host (CDT-721-C5): the slot.wait row's own
          // payload names it, the way the queue ledger's Slot.Host does.
          d.slotHost = p.slot_host || "";
        }
        if (p.effect === "slot.wait" && p.outcome) d.slotState = "";
        if (p.effect === "slot.release") d.slotState = "released";
        if (p.effect === "agent.start" && !p.intent_seq && p.intent
          && (HOST_BY_COMMAND[String(p.intent.command || "")]
            || p.intent.runner === "native")) {
          // The native probe spawns no host CLI: its intent names the
          // runner type, and the board reads that reading (CDT-763-C4
          // ruling D2a, chief/detail.go detailFold).
          d.host = HOST_BY_COMMAND[String(p.intent.command || "")]
            || "native";
        }
        if (p.effect === "agent.premise") {
          const raw = p.outcome || p.intent || {};
          if (raw.premise) d.premise = raw.premise;
        }
        if (p.effect === "ticket.title") {
          // CDT-763-C3: the title the workflow's Step 1 journaled — the
          // detail fold's order (chief/detail.go): the outcome closes the
          // effect without naming a title, so the intent's title stands.
          const raw = p.outcome || p.intent || {};
          if (raw.title) d.title = raw.title;
        }
      }
    }
    d.release = releaseEpisodeFromEvents(rows);
    d.wallclock_cap_s = start.wallclock_cap_s;
    d.iteration_cap_s = start.iteration_cap_s;
    d.stall_limit_s = start.stall_limit_s;
    d.progress_limit_s = start.progress_limit_s;
    // The attempt is the run id's, exactly as chief/detail.go folds it
    // (Attempt: attemptFromRunID(rs.RunID), SPEC-045 M2). The agent.start
    // intent's own attempt field is the node agent's retry counter, which the
    // M2 allocation can outgrow — a live journal row for `-r6` can name 2 —
    // so reading it here would make the lane answer the detail's Attempt fact
    // and the R1 newest-attempt fold with a number chiefd never serves.
    d.attempt = attemptOf(d.run_id);
    d.newestTS = rows.length ? rows[rows.length - 1].ts : "";
    return d;
  }

  // Group the rows by run, in recorded order — the order the board lists.
  const byRun = new Map();
  for (const ev of events) {
    if (!byRun.has(ev.run_id)) byRun.set(ev.run_id, []);
    byRun.get(ev.run_id).push(ev);
  }
  const folded = [];
  for (const rows of byRun.values()) folded.push(foldRun(rows));

  // SERVED_PHASE is this window's current-phase reading (fixture.json
  // provenance.served_phase): the phase chiefd folds onto the run ROW at serve
  // time from the journal state and the ticket's decision-card ledger set
  // (chief/board.go currentPhase, SPEC-044 ### CDT-816) and serves at the TOP
  // level (chief.RunStatus.Phase, omitempty). A live run_progress payload
  // carries no phase at all, so a staged window that only restated the payload
  // words would never exercise that shape: the recorded entries name the rung
  // past the window's last payload row, and the stage index moves with it.
  const SERVED_PHASE = (fx.provenance && fx.provenance.served_phase) || {};
  for (const d of folded) {
    const served = SERVED_PHASE[d.run_id];
    if (!served || !served.phase) continue;
    d.phase = served.phase;
    if (served.stage !== undefined) d.stage = served.stage;
  }

  // CDT-788: the live-work fold chief/board.go's foldLiveWork serves on
  // /v1/runs, restated on the recorded rows so the staged page reads the four
  // served fields (superseded_by, resolved_by, archived, needs_operator) and
  // the page never carries its own copy of the rule.
  //
  // The serve clock is provenance.clock — the instant this window was recorded
  // and the instant stream/stub.js pins Date.now to. A wall clock would archive
  // every halt in a window recorded weeks ago, so the fold answers the board
  // the driver saw at recording time.
  const ARCHIVE_MS = 7 * 24 * 60 * 60 * 1000;
  const SERVE_MS = Date.parse((fx.provenance && fx.provenance.clock) || "");

  // liveWorkKey (chief.board.go): the ticket, else the run id with its
  // "-rN" attempt tail cut.
  function liveWorkKey(d) {
    if (d.ticket) return d.ticket;
    const i = d.run_id.lastIndexOf("-r");
    return i > 0 ? d.run_id.slice(0, i) : d.run_id;
  }

  // CHECKS_FLAGS is this window's checks reading, the one provenance records
  // (fixture.json provenance.checks_flags): the running row's phase rides the
  // run_progress row the artboard depicts, and the halted row is a journal
  // halt, so no run in the window is quiet. chiefd computes /v1/checks and the
  // board's needs_operator from one reading (chief/checks.go, chief/board.go
  // quietReading), so the staged fold takes the running row's page-flag from
  // these same two flags — one rule, one answer, on both documents.
  const CHECKS_FLAGS = { stalled: false, noProgress: false, idleTurn: false };

  // SHIPPED_TICKETS is this window's shipped reading: the tickets whose ship
  // card and master commit stood when the window was recorded
  // (fixture.json provenance.shipped_tickets). chiefd derives it at serve time
  // from .claude/autopilot/<ticket>.jsonl and `git log master`
  // (chief/ship.go, SPEC-044 ### CDT-812 AC3); the staged lane reads the
  // recorded list, because a staged window carries no ledger file and no
  // repository. web_test.go pins this reading against chief/ship.go so the two
  // lanes cannot drift.
  const SHIPPED_TICKETS = new Set(
    (fx.provenance && fx.provenance.shipped_tickets) || []);

  // SHIPPED_RELEASES is the same window's release reading: the version token
  // and the commit stamp of the master release commit that names the ticket
  // (fixture.json provenance.shipped_releases). chiefd reads both off
  // `git log master` at serve time (chief/ship.go's masterReleaseForTicket,
  // SPEC-056 ### CDT-872 AC2); the staged lane reads the recorded answer, on
  // the same ground SHIPPED_TICKETS stands on.
  const SHIPPED_RELEASES = (fx.provenance && fx.provenance.shipped_releases) || {};

  function archivedRow(d) {
    return d.state.indexOf("halted") === 0 && Number.isFinite(SERVE_MS)
      && !Number.isNaN(Date.parse(d.newestTS))
      && (SERVE_MS - Date.parse(d.newestTS)) > ARCHIVE_MS;
  }

  // CDT-956 AC1: the newest live-or-result row carries the ticket. Completed
  // and shipped stops are results; every other live arm is the shared isLiveRow
  // reader loaded from halt-question.js, with archivedRow supplied explicitly.
  function carrierRow(d) {
    const halted = d.state.indexOf("halted") === 0;
    if (d.state === "completed"
        || (halted && SHIPPED_TICKETS.has(d.ticket || d.run_id))) return true;
    return isLiveRow(d, archivedRow(d));
  }

  // liveWorkNewer (chief/board.go): highest attempt, newest journal event, then run id.
  function newerAttempt(a, b) {
    if (a.attempt !== b.attempt) return a.attempt > b.attempt;
    if (a.newestTS !== b.newestTS) return a.newestTS > b.newestTS;
    return a.run_id > b.run_id;
  }

  // The fold: group by ticket, name the newest live-or-result carrier, resolve the halts a
  // later completion follows, archive the halted rows 7 days idle, and set
  // needs_operator on what is left.
  const groups = new Map();
  for (const d of folded) {
    const key = liveWorkKey(d);
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(d);
  }
  for (const group of groups.values()) {
    let newest = group[0];
    let carrier = null;
    for (const d of group) {
      if (newerAttempt(d, newest)) {
        newest = d;
      }
      if (carrierRow(d) && (carrier === null || newerAttempt(d, carrier))) {
        carrier = d;
      }
    }
    if (carrier !== null) newest = carrier;
    for (const d of group) {
      const halted = d.state.indexOf("halted") === 0;
      if (d === newest) d.supersededBy = "";
      else d.supersededBy = newest.run_id;
      if (halted && d.halt) {
        let resolver = null;
        for (const o of group) {
          if (o.completedSeq > d.halt.seq
              && (resolver === null || o.completedSeq < resolver.completedSeq)) {
            resolver = o;
          }
        }
        if (resolver) d.resolvedBy = resolver.run_id;
      }
      d.archived = archivedRow(d);
      // The shipped stop (chief/board.go foldLiveWork, SPEC-044 CDT-812 AC3):
      // the halt the operator chose on a ticket that carries the ship card and
      // the master fold. The journal row stays run_halted with reason
      // operator_halt — the fold serves a reading, the page words it Shipped
      // beside the Completed icon.
      d.shipped = halted && !!d.halt && d.halt.reason === "operator_halt"
        && SHIPPED_TICKETS.has(d.ticket || d.run_id);
      // liveWorkNeeds (chief/board.go): a halt pages the operator unless the
      // operator chose it; a running row pages on its quiet reading; every
      // other state, failed included, is terminal history.
      const pages = halted ? d.halt.reason !== "operator_halt"
        : CHECKS_FLAGS.stalled || CHECKS_FLAGS.noProgress;
      d.needsOperator = pages && !d.supersededBy && !d.resolvedBy && !d.archived;
      if (d.release && d.release.operator_question && !d.release.superseded) {
        d.needsOperator = true;
      }
    }
  }

  // The board row: the status the board reads, slot state strongest-first
  // (waiting outranks held, per queue.slotState). The detail fields the real
  // /v1/runs rows carry ride along (CDT-763-C12 C3 QA F3): premise (the
  // title-over-premise precedence inboxTitle reads), the attempt number
  // (the `· attempt N` suffix, omitted for a first attempt like the Go
  // `attempt,omitempty` tag), and the refused grant's slot_host (the
  // CDT-721-C5 spawn-slot reading).
  function boardRow(d) {
    const r = { run_id: d.run_id, state: d.state, ticket: d.ticket,
      workflow: d.workflow, model: d.model, owner: d.owner, stint: d.stint,
      last_heartbeat_ts: d.last_heartbeat_ts };
    if (d.host) r.host = d.host;
    if (d.title) r.title = d.title;
    if (d.premise) r.premise = d.premise;
    // The served row's phase (chief.RunStatus.Phase, omitempty) and the
    // conformance-only stage index (T5.10).
    if (d.phase) r.phase = d.phase;
    if (d.stage !== undefined) r.stage = d.stage;
    if (d.attempt > 1) r.attempt = d.attempt;
    if (d.halt) r.halt = d.halt;
    if (d.slotState) r.slot = d.slotState;
    if (d.slotState === "waiting" && d.slotHost) r.slot_host = d.slotHost;
    // The host rule chiefd serves (chief.go: a run that waits for a spawn
    // slot has no start record yet, so the refused grant's host stands in).
    // The staged fold left it out, so the queued row wore no host chip and
    // the Console's host cell stayed empty where runs.html:17 and
    // console.html draw the host (CDT-763-F2 QA F4).
    if (!r.host && d.slotState === "waiting" && d.slotHost) r.host = d.slotHost;
    // The resume route (CDT-763-F2 QA F3): chiefd's /v1/runs answers with
    // chief.Details() (chief/api.go), so a real board row carries
    // resume_supported (chief/detail.go reads it off the host). A hosted run
    // has a route; the staged row says the same, or every board-row surface
    // drops Resume and the needs pane prints the no-route tag.
    if (d.host) r.resume_supported = true;
    // The live-work fields chiefd serves on every board row (CDT-788 AC1,
    // chief/board.go foldLiveWork): superseded_by, resolved_by and archived
    // are omitempty, needs_operator always rides. The page reads these and
    // carries no copy of the rule.
    if (d.supersededBy) r.superseded_by = d.supersededBy;
    if (d.resolvedBy) r.resolved_by = d.resolvedBy;
    if (d.archived) r.archived = true;
    if (d.shipped) r.shipped = true;
    // The release the window recorded beside the shipped flag: the version token
    // the master commit names and that commit's own stamp, the two fields the
    // Today digest's ships band reads (chief/ship.go's masterReleaseForTicket,
    // SPEC-056 ### CDT-872 AC2). A ship whose commit names no version serves the
    // stamp alone — the row keeps its place and the version cell is absent.
    if (d.shipped) {
      const rel = SHIPPED_RELEASES[d.ticket || d.run_id] || {};
      if (rel.version) r.shipped_version = rel.version;
      if (rel.ts) r.shipped_ts = rel.ts;
    }
    // The post-release episode reading chiefd serves on the same row.
    if (d.release) {
      r.release = d.release;
      if (d.release.operator_question && !d.release.superseded) {
        r.operator_question = d.release.operator_question;
      }
    }
    // The lifecycle rows chiefd serves beside the board row (chief/boardcache.go,
    // SPEC-056 ### CDT-872 AC2): the set is omitempty, so a run the window
    // records no lifecycle row for carries none.
    if (d.lifecycle.length) r.lifecycle = d.lifecycle;
    // The day's decision cards, the digest read's own field (chief/digest.go's
    // fillTodayDigest): the ticket's recorded cards, narrowed to the day the
    // recorded clock names.
    if (d.ticket && TODAY_CARDS[d.ticket]) {
      const cards = TODAY_CARDS[d.ticket].cards || [];
      const today = cards.filter((c) => String(c.ts).slice(0, 10) === DIGEST_DAY);
      if (today.length) r.today_cards = today;
    }
    r.needs_operator = !!d.needsOperator;
    return r;
  }

  // The detail doc: the board row plus detailOf's folds (the host the start
  // record names, the newest agent.premise row's premise, the title the
  // ticket.title rows name, the attempt the run id names, the caps the
  // run_started row journals).
  function detailRow(d) {
    const r = Object.assign(boardRow(d), {
      premise: d.premise || "", host: d.host || "",
      attempt: d.attempt, resume_supported: d.host ? true : false,
      wallclock_cap_s: d.wallclock_cap_s, iteration_cap_s: d.iteration_cap_s
    });
    if (d.title) r.title = d.title;
    return r;
  }

  // The store's open items the Run a ticket dialog lists (SPEC-056
  // ### CDT-869 AC3): the tickets the fixture's runs name, with the row's own
  // title and a store state word. chiefd serves the same shape off the
  // ticket-store seam; the page ships no list of its own.
  function ticketDocs() {
    const seen = new Set();
    const tickets = [];
    for (const d of folded) {
      if (!d.ticket || seen.has(d.ticket)) continue;
      seen.add(d.ticket);
      tickets.push({ id: d.ticket, title: d.title || d.ticket,
        state: d.storeState || "Ready In Sprint" });
    }
    return { tickets };
  }

  const docs = {
    "/v1/runs": { runs: folded.map(boardRow) },
    "/v1/tickets": ticketDocs(),
    "/v1/halts": { halts: folded.filter((d) => d.halt).map((d) => d.halt) },
    "/v1/queue": { slots: folded.filter((d) => d.slotState).map((d) => ({
      run_id: d.run_id, runner: d.run_id, state: d.slotState,
      model: d.model || "", grant_key: d.model || "", host_cap: 1 })) },
    // The checks reading the window records (see CHECKS_FLAGS): the same two
    // flags the board's needs_operator fold takes for a running row, so the
    // two documents never answer with two rules.
    "/v1/checks": { checks: folded.map((d) => {
      const c = { run_id: d.run_id, state: d.state, stalled: CHECKS_FLAGS.stalled,
        no_progress: CHECKS_FLAGS.noProgress, idle_turn: CHECKS_FLAGS.idleTurn,
        last_progress_ts: d.last_progress_ts || "", repairs: 0 };
      // progress_limit_s is omitempty on the served row (chief.Check): a run
      // that carries no bound serves no key (SPEC-045 ### CDT-836 AC4).
      if (d.progress_limit_s) c.progress_limit_s = d.progress_limit_s;
      return c;
    }) },
    "/v1/graph": conf.graph || { vertices: [], edges: [] },
    "/v1/version": identity.version || {},
    "/v1/model": identity.model_default || {},
    // The thread the journal records (CDT-753-C6): the chat rows the fixture
    // carries, in the order the operator's screen shows them. chiefd proper
    // serves no /v1/chat — the thread is the page's own session — so this key
    // exists only for the staged page.
    "/v1/chat": { messages: chatRows }
  };

  window.__fixtures = {
    runID: (fx.provenance && fx.provenance.pick) || "",
    lookup(url) {
      const runDoc = /^\/v1\/runs\/([^/]+)(\/events|\/output|\/subagents|\/decisions)?$/.exec(url);
      if (runDoc) {
        const rows = byRun.get(decodeURIComponent(runDoc[1]));
        if (!rows) return undefined;
        if (runDoc[2] === "/events") {
          return { run_id: runDoc[1], events: rows };
        }
        if (runDoc[2] === "/decisions") {
          // The decision cards chiefd reads off the ticket's ledger set
          // (chief.RunDecisions, SPEC-056 ### CDT-870 AC6). The window records
          // the cards the artboard depicts in provenance.decisions, keyed by
          // run; a run with none answers the empty list the service serves for
          // a ticket with no ledger — the tab's explicit empty reading.
          const d = decisionSets[runDoc[1]];
          return { run_id: runDoc[1], decisions: (d && d.cards) || [] };
        }
        if (runDoc[2] === "/subagents") {
          // The helper agents chiefd reads off the host session tree
          // (chief.SubagentSet). The fixture records the rows the artboard
          // depicts in provenance.subagents, keyed by run; a run with none
          // answers the explicit empty set with its reason, the answer the
          // service gives for a tree it does not carry (CDT-836 AC1).
          const s = subagentSets[runDoc[1]];
          if (s) {
            return { host: s.host || "", session_id: s.session_id || "",
              source: s.source || "", truncated: !!s.truncated,
              subagents: s.subagents || [], reason: s.reason || "" };
          }
          return { host: "", subagents: [], truncated: false,
            reason: "the fixture session tree carries no helper rows" };
        }
        if (runDoc[2] === "/output") {
          // The tail reads the host's transcript, outside the journal. The
          // fixture carries the transcript the artboard's tail shows in
          // provenance.transcript, keyed by run; a run with none answers the
          // empty tail the API serves.
          const t = transcripts[runDoc[1]];
          if (t) {
            return { host: t.host || "", lines: t.lines || [],
              truncated: !!t.truncated };
          }
          return { host: "", lines: [], truncated: false };
        }
        return detailRow(folded.find((d) => d.run_id === runDoc[1]));
      }
      return Object.prototype.hasOwnProperty.call(docs, url) ? docs[url] : undefined;
    }
  };

  // seam:typed-string begin
  // The typed string the Run a ticket dialog's field carries (CDT-753-C6 wave
  // 5b ruling Q1, CDT-759 defdcc8b, retargeted to the dialog by CDT-869 AC3):
  // the seam types provenance.ticket_query, so the staged suggestion list
  // answers the same tickets the board draws.
  //
  // Ordering (CDT-753-C6-17): the page's own rtOpen() repaints the list on open
  // and the store read lands once per load, so writing the string once after one
  // open is a claim about who writes last. The seam is a standing guarantee
  // instead: it re-asserts the string on every mutation of the overlay, and a
  // write is confirmed only by the page's own filter — the field carries the
  // string and every row the list shows answers it. A confirmed overlay sets
  // body[data-run-ticket-seam]="typed"; the driver's settle flag
  // (body[data-conf-done], which measure.js sets with the measurement) is the
  // read time, and an unfiltered list at that moment is a fault on the page's
  // own fault channel, never a silent row delta.
  const ticketQuery = (fx.provenance && fx.provenance.ticket_query) || "";
  if (conf.screen === "RunTicket" && ticketQuery) {
    const backdrop = document.getElementById("run-ticket-backdrop");
    const input = document.getElementById("rt-ticket");
    if (!backdrop || !input) {
      // A seam with no target is a harness fault, never a silent skip.
      const pre = document.createElement("pre");
      pre.id = "conformance-error";
      pre.textContent = "seam: the staged page carries no dialog backdrop or ticket field";
      document.body.appendChild(pre);
    } else {
      const q = ticketQuery.trim().toLowerCase();
      const fault = (text) => {
        const seen = document.getElementById("conformance-error");
        const pre = seen || document.createElement("pre");
        if (!seen) pre.id = "conformance-error";
        pre.textContent = seen && seen.textContent ? seen.textContent + "; " + text : text;
        if (!seen) document.body.appendChild(pre);
      };
      // The filter, restated from rtMatches (app.js): every suggestion row's
      // own words carry the string, and the field carries it.
      const chips = () => Array.from(backdrop.querySelectorAll('[data-conf="rt-item"]'));
      const filtered = () => !backdrop.hidden
        && input.value.trim().toLowerCase() === q
        && chips().length > 0
        && chips().every((c) => c.textContent.trim().toLowerCase().includes(q));
      const confirm = () => {
        if (filtered()) document.body.dataset.runTicketSeam = "typed";
        else delete document.body.dataset.runTicketSeam;
      };
      // A standing observer needs a ceiling: a field the page keeps clearing
      // past the budget is a fault the read-time assertion names, never a
      // repaint loop.
      const WRITE_BUDGET = 24;
      let writes = 0;
      new MutationObserver(() => {
        if (!backdrop.hidden && input.value !== ticketQuery
            && writes < WRITE_BUDGET) {
          writes += 1;
          input.value = ticketQuery;
          // The page's own input verb: its listener refilters the served list.
          input.dispatchEvent(new Event("input", { bubbles: true }));
        }
        confirm();
      }).observe(backdrop, { attributes: true, attributeFilter: ["hidden"],
        childList: true, subtree: true, characterData: true });
      new MutationObserver(() => {
        if (!document.body.dataset.confDone) return;
        if (filtered()) return;
        fault('seam: the measured list is not the typed filter "' + ticketQuery
          + '" (field="' + input.value + '", chips=' + chips().length
          + ', open=' + (backdrop.hidden ? "no" : "yes") + ")");
      }).observe(document.body, { attributes: true, attributeFilter: ["data-conf-done"] });
      confirm();
    }
  }
  // seam:typed-string end
})();
