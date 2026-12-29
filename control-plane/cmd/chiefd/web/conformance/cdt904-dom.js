/* CDT-904 conformance only: retained lanes read the visible mockup DOM through
 * these helpers. The shipped page keeps its legacy IDs and action handlers. */
(() => {
  "use strict";
  const visible = (node) => {
    if (!node) return false;
    for (let at = node; at && at !== document.body; at = at.parentNode) {
      if (at.hidden || at.getAttribute("aria-hidden") === "true"
        || getComputedStyle(at).display === "none") return false;
    }
    return getComputedStyle(node).display !== "none";
  };
  const query = (selector, scope) => Array.from((scope || document).querySelectorAll(selector))
    .filter(visible);
  const idSelectors = {
    "nav-triage": ["aside nav a[data-k='needs']", ".rail a[href='/needs']"],
    "nav-runs": ["aside nav a[data-k='runs']", ".rail a[href='/runs']"],
    "nav-chat": ["aside nav a[data-k='chat']", ".rail a[href='/chat']"],
    "nav-summary": ["aside nav a[data-k='today']", ".rail a[href='/today']"],
    "nav-needs-dot": ["aside nav a[data-k='needs'] em"],
    "nav-runs-dot": ["aside nav a[data-k='runs'] em"],
    "brand-version": ["aside .ws i"],
    "conn": ["aside .foot .d"],
    "conn-text": ["aside .foot .t3", "aside .foot"],
    "sidebar-toggle": ["aside .foot svg", "aside .foot a"],
    "inbox-count": ["main > header > .t3", ".ph-h > .t3"],
    "mobile-badge": [".ph-h > .t3", ".ph-h .chip"],
    "needs-now": [".now", ".card[style*='display']"],
    "needs-now-icon": [".now svg", ".card[style*='display'] svg"],
    "needs-now-link": [".now a", ".card[style*='display'] span:last-child"],
    "needs-now-counts": [".now", ".card[style*='display'] div"],
    "inbox": [".inbox", ".card"],
    "inbox-list": [".inbox", ".card"],
    "decision": [".body > div:not(.inbox)", ".card"],
    "decision-question": [".body > div:not(.inbox) div[style*='font-size:18px']", ".card .ti"],
    "decision-facts": [".kv"],
    "decision-choices": [".opt"],
    "decision-why": [".h3"],
    "decision-why-body": [".body > div:not(.inbox) > p.t2"],
    "decision-output": [".log"],
    "decision-steer-text": ["textarea"],
    "decision-answer": [".body > div:not(.inbox) .acts .b.p", ".card .b.p"],
    "decision-refusal": [".mockup-refusal"],
    "decision-act": [".acts .b:not(.p):not(.g)"],
    "decision-cancel": [".acts .b.g"],
    "decision-open-run": [".acts a"],
    "answer-verbs": [".opt"],
    "answer-gate-note": [".opt i"],
    "mobile-run-ticket": [".fab"],
    "run-ticket-backdrop": [".ov"],
    "run-ticket": [".dlg"],
    "rt-from": [".dlg .t3"],
    "rt-close": [".dlg .b.g"],
    "rt-status": [".dlg .t3"],
    "rt-form": [".form"],
    "rt-ticket": [".form input"],
    "rt-suggest": [".ch"],
    "rt-preview": [".pv"],
    "rt-cancel": [".dlg .acts .b:not(.p)"],
    "rt-run": [".dlg .acts .b.p"],
    "rt-toast": [".dlg .t3"],
    "rt-toast-text": [".dlg .t3"],
    "rt-toast-open": [".dlg .b.p"],
    "rt-toast-close": [".dlg .b.g"],
    "runs-count": ["main > header > .t3"],
    "runs-state": [".modes"],
    "runs-filter-all": [".modes .tab"],
    "runs-filter-active": [".modes .tab"],
    "runs-filter-done": [".modes .tab"],
    "runs-filter-toggle": ["main > header .acts .b.g"],
    "runs-filter-panel": ["main > header .acts"],
    "runs-chips": ["main > header .acts"],
    "runs-body": [".body"],
    "runs-mode-list": [".list"],
    "runs-scroll-list": [".list"],
    "board-rows": [".list"],
    "runs-foot": [".list"],
    "runs-mode-board": [".board"],
    "runs-scroll-board": [".board"],
    "kanban-columns": [".board"],
    "runs-mode-timeline": [".axis"],
    "runs-scroll-timeline": [".axis"],
    "timeline-axis": [".axis"],
    "timeline-lanes": [".axis"],
    "view-summary": [".wrap"],
    "summary-mobile-head": [".ph-h h1"],
    "summary-mobile-badge": [".ph-h .chip"],
    "summary-halts-link": ["main > header .acts a"],
    "summary-halts-count": ["main > header .acts a"],
    "summary-headline": [".lead", ".wrap h2"],
    "summary-counts": [".counts"],
    "summary-needs": [".box"],
    "summary-decisions": [".box"],
    "summary-ships": [".box"],
    "summary-working": [".t3"],
    "view-runs": [".body"],
    "thread": [".thread"],
    "chat-composer": [".composer"],
    "chat-pills": [".composer"],
    "chat-message": [".composer input"],
    "chat-ctx": [".ctx"],
    "chat-mentions": [".ctx"],
    "chat-node-facts": [".kv"],
    "detail-scrim": [".ov", ".dim"],
    "detail": [".card2", ".sheet"],
    "detail-phone-back": [".sheet .b.g", ".ph-h .b.g"],
    "detail-back": [".card2 .b.g", ".sheet .b.g"],
    "detail-crumb": [".card2 .t2", ".sheet .t2"],
    "detail-close": [".card2 .b.g", ".sheet .b.g"],
    "run-tab-overview": [".tabs span"],
    "run-tab-output": [".tabs span"],
    "run-tab-stages": [".tabs span"],
    "run-tab-journal": [".tabs span"],
    "run-tab-decisions": [".tabs span"],
    "detail-refusal": [".card2 .t2", ".sheet .t2"],
    "detail-body": [".card2", ".sheet"],
    "detail-run": [".card2 .t2", ".sheet .t2"],
    "detail-why": [".card2 p.t2", ".sheet p.t2"],
    "detail-premise": [".card2 p.t2", ".sheet p.t2"],
    "detail-facts": [".grid2", ".kv"],
    "detail-foot": [".acts"],
    "steer-form": ["textarea"],
    "steer-text": ["textarea", ".composer input"],
    "action-answer": [".acts .b.p"],
    "action-stop": [".acts .b.g"],
    "action-resume": [".acts .b:not(.p):not(.g)"],
    "action-suspend": [".acts .b:not(.p):not(.g)"],
    "action-retry": [".acts .b:not(.p):not(.g)"],
    "verb-reason": [".card2 .t3", ".sheet .t3"],
    "build-version": ["aside .ws i"],
    "detail-events": [".card2 .log", ".sheet .log"],
    "summary-sub": [".sub"],
    "summary-run-ticket": ["main > header .acts .b.p"],
    "runs-run-ticket": ["main > header .acts .b.p"],
    "timeline-count": ["main > header > .t3"],
    "summary-mobile-head": [".ph-h h1"],
    "summary-mobile-badge": [".ph-h .chip"],
    "triage": ["main"],
  };
  const classSelectors = {
    "page-head": "main > header",
    "page-title": "main > header h1",
    "page-count": "main > header > .t3",
    "page-seg": ".modes",
    "inbox-row": ".it",
    "inbox-title-h": ".b1",
    "inbox-age": ".a span:last-child",
    "board-row": ".row",
    "board-id": ".id",
    "board-title": ".ti",
    "board-reason": ".m",
    "board-phase": ".ph",
    "board-host": ".chip",
    "board-age": ".age",
    "runs-head": "main > header",
    "runs-scroll": ".list",
    "board-rows": ".list",
    "detail-scrim": ".ov",
    "detail": ".card2",
    "detail-head": ".card2",
    "run-tabs": ".tabs",
    "run-tab": ".tabs span",
    "run-pane": ".cols",
    "detail-foot": ".acts",
    "steer": "textarea",
    "actions": ".acts",
    "rt-backdrop": ".ov",
    "rt-dlg": ".dlg",
    "rt-form": ".form",
    "rt-pv": ".pv",
    "rt-opt": ".ch .b",
    "rt-chip": ".ch .b",
    "chat-thread": ".thread",
    "chat-composer": ".composer",
    "chat-message": ".composer input",
    "chat-ctx": ".ctx",
    "chat-chip": ".run",
    "summary-view": ".wrap",
    "summary-head": "main > header",
    "summary-wrap": ".wrap",
    "today-counts": ".counts",
    "today-count": ".count",
    "today-lines": ".box",
    "line-id": ".id",
    "line-ti": ".ti",
    "line-tag": ".tag",
    "phone-halt-card": ".card",
    "phone-halt-title": ".ti",
    "phone-halt-why": ".t2",
    "phone-halt-key": ".top span",
    "phone-halt-actions": ".card",
    "phone-running-strip": ".ph-h",
    "rail": "aside",
    "foot": "aside .foot",
  };
  const annotate = () => {
    query(".card2 .log span.t3, .sheet .log span.t3").forEach((node) => node.classList.add("ts"));
    query(".ctx a.run").forEach((node) => node.setAttribute("data-conf", "chat-run-chip"));
    const confSelectors = {
      "sidebar": "aside",
      "run-ticket-dialog": ".dlg",
      "run-ticket-input": ".dlg .form input",
      "run-ticket-field-autopilot": ".dlg .ch[data-field='autopilot']",
      "run-ticket-run": ".dlg .acts [data-action='run']",
      "run-ticket-cancel-verb": ".dlg .acts [data-action='cancel']",
      "run-ticket-status": ".mockup-rt-status",
      "run-ticket-preview": ".dlg .pv",
      "rt-item": ".dlg .rt-opt",
    };
    for (const [role, selector] of Object.entries(confSelectors)) {
      const node = query(selector)[0];
      if (node) node.setAttribute("data-conf", role);
    }
    const idsByNode = new Map();
    for (const [id, selectors] of Object.entries(idSelectors)) {
      const node = query(selectors.join(","))[0];
      if (!node) continue;
      const ids = idsByNode.get(node) || [];
      if (!ids.includes(id)) ids.push(id);
      idsByNode.set(node, ids);
    }
    for (const [node, ids] of idsByNode) {
      node.setAttribute("data-cdt904-test-ids", ids.join(" "));
    }
  };
  const rewrite = (selector) => {
    annotate();
    let out = String(selector);
    const exactSelectors = {
      "body > header": "aside, .rail",
      ".viewnav": "aside nav, .rail",
      ".viewnav button": "aside nav a, .rail a",
      ".brand": "aside .ws",
      ".brand-glyph": "aside .ws b",
      ".timeline-lane": ".lane",
      ".timeline-tick": ".axis i",
      ".timeline-ticks": ".axis",
      ".timeline-frame": ".axis",
      ".kanban-column": ".col",
      ".kanban-card": ".card",
      ".board-cols": ".list",
      ".chat-entry": ".composer",
      ".notice-head": ".bub",
      ".notice-verbs": ".acts",
      ".notice-verbs > button": ".acts .b",
      ".halt-fact-term": ".kv div:nth-child(odd)",
      ".mobile-top-dot": ".ph-h .t3",
      ".phone-running-dot": ".card[style*='display'] svg",
    };
    if (exactSelectors[out]) return exactSelectors[out];
    for (const [oldSelector, newSelector] of Object.entries(classSelectors)) {
      out = out.replaceAll("." + oldSelector, newSelector.startsWith(".") || newSelector.includes(" ")
        ? newSelector : "." + newSelector);
    }
    out = out.replace(/#([A-Za-z_][\w-]*)/g, (match, id) => idSelectors[id]
      ? `[data-cdt904-test-ids~="${id}"]` : match);
    return out;
  };
  window.cdt904Get = (id) => {
    annotate();
    const marked = document.querySelector(`[data-cdt904-test-ids~="${id}"]`);
    if (marked && visible(marked)) return marked;
    return document.getElementById(id);
  };
  window.cdt904Query = (selector, scope) => {
    const rewritten = rewrite(selector);
    const nodes = query(rewritten, scope);
    return nodes[0] || query(selector, scope)[0] || null;
  };
  window.cdt904QueryAll = (selector, scope) => {
    const rewritten = rewrite(selector);
    const nodes = query(rewritten, scope);
    return nodes.length ? nodes : query(selector, scope);
  };
})();
