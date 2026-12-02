// CDT-716-C6 fixtures (SPEC-047 M11): the /v1 documents and the stream frames
// the stub fetch serves. The shapes are the API's own — chief.RunStatus,
// chief.RunDetail, chief.OutputTail, chief.Check, the C3 lifecycle graph — and
// the SPEC-047 frame shapes: a journal frame {seq,run_id,kind,ts,payload}, an
// output line {line}, and the named "session" boundary event (carry 6).
(() => {
  "use strict";

  const SEED = "CDT-716-seed";
  const LIVE = "CDT-716-live";

  // The board's rows: the seed run before the emitted frame, and the new row
  // the refetch carries after it (AC10).
  const runsBefore = {
    runs: [{
      run_id: SEED, state: "running", ticket: "CDT-716", workflow: "orchestrate",
      model: "sonnet", owner: "node-a", stint: 1,
      last_heartbeat_ts: "2026-12-02T12:00:00Z", phase: "Triage", slot: "held",
      queue_position: 0, runner_type: "claude-code"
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
      last_progress_ts: "2026-12-02T12:00:00Z", no_progress: false, repairs: 0
    }]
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

  // The kinds ride the journal's closed set (journal.AllKinds).
  const events = {
    run_id: SEED,
    events: [
      { seq: 1, run_id: SEED, kind: "run_claimed", ts: "2026-12-02T11:59:00Z",
        payload: { owner: "node-a", token: 1 } },
      { seq: 2, run_id: SEED, kind: "run_started", ts: "2026-12-02T12:00:00Z",
        payload: { host: "grok" } }
    ]
  };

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
        ["/v1/runs/" + SEED + "/output"]: output
      };
      return Object.prototype.hasOwnProperty.call(docs, url) ? docs[url] : undefined;
    }
  };
})();
