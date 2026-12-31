// CDT-716-C6 fixtures (SPEC-047 M11): the /v1 documents and the stream frames
// the stub fetch serves. The shapes are the API's own — chief.RunStatus,
// chief.RunDetail, chief.OutputTail, chief.Check, the C3 lifecycle graph — and
// the SPEC-047 frame shapes: a journal frame {seq,run_id,kind,ts,payload}, an
// output line {line}, and the named "session" boundary event (carry 6).
(() => {
  "use strict";

  const SEED = "CDT-716-seed";
  const LIVE = "CDT-716-live";
  const STALL = "CDT-716-stall";

  // The board's rows: the seed run before the emitted frame, and the new row
  // the refetch carries after it (AC10).
  const runsBefore = {
    runs: [{
      run_id: SEED, state: "running", ticket: "CDT-716", workflow: "orchestrate",
      model: "sonnet", owner: "node-a", stint: 1,
      last_heartbeat_ts: "2026-12-02T12:00:00Z", phase: "Triage", slot: "held",
      queue_position: 0, runner_type: "claude-code"
    }, {
      // A running run whose checks row says stalled: the Board card's reading
      // (SPEC-045 ### CDT-836 AC4).
      run_id: STALL, state: "running", ticket: "CDT-836", workflow: "orchestrate",
      model: "sonnet", owner: "node-a", stint: 1,
      last_heartbeat_ts: "2026-12-02T11:00:00Z", phase: "Implement",
      runner_type: "claude-code"
    }]
  };
  const runsAfter = {
    runs: runsBefore.runs.concat([{
      run_id: LIVE, state: "claimed", ticket: "CDT-716", workflow: "orchestrate",
      model: "sonnet", owner: "node-b", stint: 1,
      last_heartbeat_ts: "2026-12-02T12:00:01Z", phase: "Triage",
      runner_type: "claude-code"
    }])
  };

  const checks = {
    checks: [{
      run_id: SEED, state: "running", stalled: false,
      last_progress_ts: "2026-12-02T12:00:00Z", no_progress: false,
      progress_limit_s: 600, repairs: 0
    }, {
      run_id: STALL, state: "running", stalled: true,
      last_progress_ts: "2026-12-02T11:00:00Z", no_progress: true,
      progress_limit_s: 600, repairs: 0
    }]
  };

  // The pane's helper agents (chief.SubagentSet), read off the host session
  // tree by chiefd (SPEC-045 ### CDT-836 AC1). Two completed helpers of one
  // type and one the host cancelled: the cancelled row leads, and the finished
  // pair folds into one counted row — "ic5 x2 completed" (AC1, driver ruling
  // 2026-12-15 1a). The run takes no turn after the cancel, so the row also
  // carries the not-continued sentence (AC2).
  const subagents = {
    host: "grok", session_id: "s-716",
    source: "/home/operator/.grok/sessions/%2Fhome%2Foperator/s-716/subagents",
    truncated: false,
    subagents: [
      { subagent_id: "h-1", type: "ic5", description: "Design the read",
        state: "completed", start_ts: "2026-12-02T11:50:00Z",
        end_ts: "2026-12-02T11:58:00Z" },
      { subagent_id: "h-3", type: "ic5", description: "Design the stream",
        state: "completed", start_ts: "2026-12-02T11:30:00Z",
        end_ts: "2026-12-02T11:35:00Z" },
      { subagent_id: "h-2", type: "ic4", description: "Implement the read",
        state: "cancelled", start_ts: "2026-12-02T11:58:00Z",
        end_ts: "2026-12-02T12:01:00Z",
        error: "interrupted by process restart" },
      // One finished helper of its type: the pane draws it as a plain row, so
      // the fold is for a set the count is worth (SPEC-045 ### CDT-836 AC1,
      // driver ruling 2026-12-15 18:55Z).
      { subagent_id: "h-4", type: "ic4", description: "Patch the read",
        state: "completed", start_ts: "2026-12-02T11:20:00Z",
        end_ts: "2026-12-02T11:26:00Z" }
    ]
  };

  // The pane's bounded tail (chief.OutputTail). The line is plain text, so
  // decodeTranscript renders it as the record the host wrote (CDT-674 AC4).
  const output = {
    host: "grok", session_id: "s-716",
    source: "/home/operator/.grok/sessions/s-716.jsonl", truncated: false,
    lines: ["tail-line-one: the pane opens on the bounded tail"]
  };

  const detail = {
    run_id: SEED, state: "running", ticket: "CDT-716", workflow: "orchestrate",
    model: "sonnet", owner: "node-a", stint: 1,
    last_heartbeat_ts: "2026-12-02T12:00:00Z", phase: "Triage", slot: "held",
    runner_type: "claude-code", premise: "Output mode: terse", host: "grok",
    attempt: 1, resume_supported: true
  };

  // The kinds ride the journal's closed set (journal.AllKinds). Seqs 3 and 4
  // are the two runner starts: the second is the re-spawn the transcript marks,
  // and its own intent names the cause (SPEC-045 ### CDT-836 AC3). The tail's
  // line carries no timestamp, so the marker anchors at the head of the bounded
  // tail, where the row's own clock names the point.
  const events = {
    run_id: SEED,
    events: [
      { seq: 1, run_id: SEED, kind: "run_claimed", ts: "2026-12-02T11:59:00Z",
        payload: { owner: "node-a", token: 1 } },
      { seq: 2, run_id: SEED, kind: "run_started", ts: "2026-12-02T12:00:00Z",
        payload: { host: "grok" } },
      { seq: 3, run_id: SEED, kind: "side_effect", ts: "2026-12-02T12:00:05Z",
        payload: { effect: "agent.start",
          intent: { command: "grok agent --always-approve stdio",
            args: ["stdio"], attempt: 1 } } },
      { seq: 4, run_id: SEED, kind: "side_effect", ts: "2026-12-02T12:02:00Z",
        payload: { effect: "agent.start",
          intent: { command: "grok agent --always-approve stdio",
            args: ["stdio"], attempt: 2, reason: "the runner exited" } } }
    ]
  };

  // The stalled run's card reads its own log tail (the det pane's tail line),
  // so the lane answers that read too.
  const stallTail = {
    host: "grok", session_id: "s-716-stall",
    source: "/home/operator/.grok/sessions/s-716-stall.jsonl", truncated: false,
    lines: ["stall-tail-one: the session has been quiet since the last turn"]
  };

  // Opening the stalled run now uses the run-detail route. Serve its complete
  // detail/events/subagents reads beside the existing output tail (CDT-791 AC3).
  const stallDetail = {
    run_id: STALL, state: "running", ticket: "CDT-836", workflow: "orchestrate",
    model: "sonnet", owner: "node-a", stint: 1,
    last_heartbeat_ts: "2026-12-02T11:00:00Z", phase: "Implement",
    runner_type: "claude-code", host: "grok", attempt: 1, resume_supported: true
  };
  const stallEvents = { run_id: STALL, events: [] };
  const stallSubagents = { subagents: [] };

  const graph = {
    graph: "lifecycle", schema_version: "1", title: "The lifecycle graph",
    vertices: [
      { id: "Triage", kind: "workflow-phase", label: "Triage", order: 1 },
      { id: "running", kind: "run-state", label: "Running", order: 2 },
      { id: "claimed", kind: "run-state", label: "Claimed", order: 3 }
    ],
    edges: [{ id: "e1", from: "Triage", to: "running", event: "run_started",
      kind: "gate", label: "start" }]
  };

  // The board stage the /v1/runs read answers with. The driver moves it to
  // "after" before it delivers the journal frame, so the coalesced refetch
  // carries the new row (AC10) with no timing dependence.
  let stage = "before";

  window.__fixtures = {
    runID: SEED,
    liveID: LIVE,
    stallID: STALL,
    // The frames the stub EventSource delivers.
    journalFrame: JSON.stringify({ seq: 3, run_id: LIVE, kind: "run_claimed",
      ts: "2026-12-02T12:00:01Z", payload: { owner: "node-b", token: 2 } }),
    lineFrame: JSON.stringify({
      line: "streamed-line-two: the stream appends a transcript record"
    }),
    setStage(next) {
      stage = next;
    },
    // One lookup per read. The stub strips the query before it calls, so
    // /v1/model?agent=… and …/output?lines=200 land here on their paths.
    lookup(url) {
      const docs = {
        "/v1/runs": stage === "after" ? runsAfter : runsBefore,
        "/v1/halts": { halts: [] },
        "/v1/queue": { slots: [] },
        "/v1/checks": checks,
        "/v1/graph": graph,
        "/v1/version": { version: "2.9.4", commit: "c8b0783" },
        "/v1/model": { model: "sonnet", source: "the tier default" },
        ["/v1/runs/" + SEED]: detail,
        ["/v1/runs/" + SEED + "/events"]: events,
        ["/v1/runs/" + SEED + "/output"]: output,
        ["/v1/runs/" + SEED + "/subagents"]: subagents,
        ["/v1/runs/" + STALL]: stallDetail,
        ["/v1/runs/" + STALL + "/events"]: stallEvents,
        ["/v1/runs/" + STALL + "/subagents"]: stallSubagents,
        ["/v1/runs/" + STALL + "/output"]: stallTail
      };
      return Object.prototype.hasOwnProperty.call(docs, url) ? docs[url] : undefined;
    }
  };
})();
