// CDT-904 conformance only: read the painted mockup DOM from the live snapshot.
// Legacy nodes supply action state; visible mockup nodes supply content and geometry.
(() => {
  "use strict";

  const G5 = {
    today: "Today names ships, decisions, and open halts. The full runs list is on the Runs page.",
    chatnote: "Runs has the full list; this panel names only runs in the thread.",
    chatsub: "Drives tickets to done, autopilot auto",
    ruling: "Write the ruling the run records on its next stint",
    steer: "Steer the session at its next step"
  };

  function visible(n) {
    if (!n) return false;
    if (n.hidden || n.getAttribute("aria-hidden") === "true") return false;
    let p = n;
    while (p && p !== document.body) {
      if (p.hidden || p.getAttribute("aria-hidden") === "true") return false;
      const cs = getComputedStyle(p);
      if (cs.display === "none" || cs.visibility === "hidden") return false;
      p = p.parentElement;
    }
    const r = n.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  }

  const all = (selector, scope) => Array.from((scope || document).querySelectorAll(selector))
    .filter(visible);
  const one = (selector, scope) => all(selector, scope)[0] || null;
  const text = (n) => n ? n.textContent.replace(/\s+/g, " ").trim() : null;
  const legacy = (id) => document.getElementById(id);
  const screen = () => (window.__conf && window.__conf.screen) || "";
  const isScreen = (...names) => names.includes(screen());

  // Hidden action buttons remain readable when their visible parent is painted.
  const paintedDescendants = (root, selector) => {
    if (!root) return [];
    return Array.from(root.querySelectorAll(selector)).filter((n) => visible(n)
      || (n.parentElement && visible(n.parentElement)));
  };

  function box(sel) {
    return all(sel).map((n) => ({
      sel: sel,
      id: n.id || "",
      cls: n.className || "",
      text: text(n),
      shown: visible(n)
    }));
  }

  function boxReadings() {
    const out = [];
    [".box", ".log", ".pv", ".board-log", ".today-now", ".board-det-out",
      ".decision-support"].forEach((sel) => box(sel).forEach((b) => out.push(b)));
    return out;
  }

  function emptyBoxes() {
    return boxReadings().filter((b) => b.shown && b.text === "");
  }

  function g5Readings() {
    const html = document.body.innerText || "";
    const out = {};
    Object.keys(G5).forEach((k) => { out[k] = html.indexOf(G5[k]) >= 0; });
    return out;
  }

  function ageCell(n) {
    const row = n.closest("[data-mockup-run], [data-run]");
    return { run: row ? row.getAttribute("data-mockup-run") || row.getAttribute("data-run") || "" : "",
      text: text(n) };
  }

  function ages() {
    const out = [];
    all(".row .age, .it .a span:last-child, .chat-chip-age")
      .forEach((n) => out.push(ageCell(n)));
    return out;
  }

  function zeroM() {
    let n = 0;
    all("body *").forEach((e) => {
      if (e.children.length === 0 && e.textContent.trim() === "0m") n += 1;
    });
    return n;
  }

  function railFoot() {
    const foot = one("aside .foot");
    const toggle = one("aside .foot svg");
    const version = one("aside .ws i");
    const now = screen() === "Needs" ? one(".now") : null;
    const lines = [
      [".rail-foot-row", foot, true],
      ["#conn", one("aside .foot .d"), false],
      ["#conn-text", foot, false],
      ["#brand-version", version, false],
      ["#sidebar-toggle", toggle, false],
      ["#needs-now", now, true],
      ["#needs-now-counts", now, false],
      ["#rail-status", legacy("rail-status"), false],
      ["#rail-node", legacy("rail-node"), false],
      ["#timeline-count", legacy("timeline-count"), false]
    ];
    return lines.map(([sel, n, line]) => {
      if (!n) return { sel: sel, shown: false, line: line };
      const r = n.getBoundingClientRect();
      return { sel: sel, shown: visible(n), line: line,
        left: Math.round(r.left * 100) / 100,
        top: Math.round(r.top * 100) / 100,
        h: Math.round(r.height * 100) / 100,
        clipped: n.scrollWidth > n.clientWidth + 1,
        text: text(n) };
    });
  }

  const needsPane = () => {
    if (!isScreen("Needs", "PhoneNeeds")) return null;
    const inbox = one(".inbox");
    return all(".body > div").find((n) => n !== inbox && !n.classList.contains("inbox")) || null;
  };

  function paneReadings() {
    const detail = isScreen("Detail", "PhoneDetail");
    const pane = detail ? one(".card2, .sheet") : needsPane();
    const ta = one("textarea", pane);
    const acts = one(".acts", pane);
    const actionNodes = paintedDescendants(acts, "[data-mockup-value], [data-action]");
    const footMap = { answer: "decision-answer", resume: "decision-act",
      suspend: "decision-suspend", stop: "decision-cancel", open: "decision-open-run" };
    const footShown = actionNodes.filter((n) => visible(n))
      .map((n) => footMap[n.dataset.mockupValue || n.dataset.value || n.dataset.action])
      .filter(Boolean).join(",");
    const primary = one(".acts .b.p", pane) || one(".acts [data-action]", pane);
    const log = one(".log", pane);
    const choices = all(".opt", pane);
    const cardVerbs = choices.map((n) => ({
      verb: n.dataset.verb || "",
      shown: visible(n),
      disabled: n.disabled === true || n.getAttribute("aria-disabled") === "true",
      label: text(n)
    }));
    const verbs = detail ? paintedDescendants(pane, ".acts [data-action]").map((b) => ({
      id: `action-${b.dataset.action || b.dataset.mockupValue || ""}`,
      disabled: b.disabled === true || b.getAttribute("aria-disabled") === "true",
      hidden: b.hidden === true,
      title: b.title || "", label: text(b)
    })) : actionNodes.map((b) => ({
      id: b.id || b.dataset.mockupValue || b.dataset.action || "",
      disabled: b.disabled === true || b.getAttribute("aria-disabled") === "true",
      hidden: b.hidden === true, title: b.title || "", label: text(b)
    }));
    return {
      rulingShown: visible(ta),
      rulingPlaceholder: ta ? ta.getAttribute("placeholder") : null,
      answerDisabled: primary ? primary.disabled === true
        || primary.getAttribute("aria-disabled") === "true" : null,
      footShown: footShown,
      steerPlaceholder: ta ? ta.getAttribute("placeholder") : null,
      reason: detail ? text(one(".mockup-verb-reason, .verb-reason", pane)) || ""
        : text(one(".verb-reason", pane)) || "",
      acts: verbs,
      cards: choices.map((n) => ({ sel: ".opt", cls: n.className || "", text: text(n), shown: visible(n) })),
      cardVerbs: cardVerbs,
      actShown: visible(primary),
      outShown: visible(log),
      outLines: log ? log.children.length : 0,
      pickerShown: visible(ta) && choices.length > 0,
      gateNote: text(one(".mockup-refusal", pane)) || ""
    };
  }

  function titleReading(n, stripSeparator) {
    if (!n) return null;
    const cs = getComputedStyle(n);
    const lh = parseFloat(cs.lineHeight) || 0;
    const r = n.getBoundingClientRect();
    const range = document.createRange();
    range.selectNodeContents(n);
    const rects = Array.from(range.getClientRects())
      .filter((x) => x.height > 0 && x.width > 0).length;
    const raw = text(n) || "";
    const value = stripSeparator ? raw.replace(/^—\s*/, "") : raw;
    return {
      text: value,
      chars: value.length,
      lines: rects > 0 ? rects : (lh > 0 ? Math.round((r.height / lh) * 100) / 100 : 0),
      ellip: cs.textOverflow === "ellipsis",
      clipped: n.scrollWidth > n.clientWidth + 1
    };
  }

  function detailReadings() {
    const card = one(".card2, .sheet");
    if (!card) return { open: false, head: null, crumb: null, titleNodes: 0,
      fields: 0, facts: 0, factsText: "", fieldsText: "", events: 0, stages: 0, decisions: 0,
      answerHeadingShown: false, answerInputShown: false, heartbeat: "", outputRowStyles: [], outputRows: [] };
    const answerHeading = Array.from(card.querySelectorAll(".h3"))
      .find((n) => /Answer the gate/.test(text(n) || ""));
    const gridForExtras = one(".grid2, .kv", card);
    const stateLabel = gridForExtras ? Array.from(gridForExtras.children)
      .find((n) => text(n) === "State") : null;
    const stateValue = stateLabel ? stateLabel.nextElementSibling : null;
    const heartbeatLabel = gridForExtras ? Array.from(gridForExtras.children)
      .find((n) => text(n) === "Heartbeat") : null;
    const heartbeatValue = heartbeatLabel ? heartbeatLabel.nextElementSibling : null;
    const logForExtras = one(".log", card);
    const outputRowStyles = logForExtras ? Array.from(logForExtras.children).map((n) => {
      const cs = getComputedStyle(n);
      const rect = n.getBoundingClientRect();
      return { whiteSpace: cs.whiteSpace, textOverflow: cs.textOverflow,
        height: Math.round(rect.height * 100) / 100,
        lineHeight: parseFloat(cs.lineHeight) || 0 };
    }) : [];
    const outputRows = logForExtras ? Array.from(logForExtras.children).map((n) => ({
      text: text(n), time: n.dataset.time || "",
    })) : [];
    const head = card.firstElementChild;
    const spans = head ? Array.from(head.querySelectorAll("span")) : [];
    const key = spans[2] || null;
    const subject = spans[3] || null;
    const grid = one(".grid2", card);
    const log = one(".log", card);
    const facts = grid ? grid.children.length : 0;
    return {
      open: visible(card),
      head: titleReading(subject, true),
      crumb: titleReading(key, false),
      titleNodes: subject && visible(subject) ? 1 : 0,
      fields: facts,
      facts: facts,
      factsText: text(grid) || "",
      fieldsText: text(gridForExtras) || "",
      actionsText: text(one(".acts", card)) || "",
      events: log ? log.children.length : 0,
      logStyle: log ? {
        background: getComputedStyle(log).backgroundColor,
        colorScheme: getComputedStyle(log).colorScheme,
        scrollbarColor: getComputedStyle(log).scrollbarColor,
        scrollbarWidth: getComputedStyle(log).scrollbarWidth
      } : null,
      stages: 0,
      decisions: 0,
      answerHeadingShown: visible(answerHeading),
      answerInputShown: visible(one("textarea", card)),
      stateValue: text(stateValue) || "",
      heartbeat: text(heartbeatValue) || "",
      outputRowStyles: outputRowStyles,
      outputRows: outputRows,
      outputHeading: (() => {
        const heading = Array.from(card.querySelectorAll(".h3"))
          .find((n) => /Session output/.test(text(n) || ""));
        const acts = one(".acts", card);
        const hr = heading && heading.getBoundingClientRect();
        const ar = acts && acts.getBoundingClientRect();
        return heading ? { marginTop: getComputedStyle(heading).marginTop,
          gap: hr && ar ? hr.top - ar.bottom : null } : null;
      })()
    };
  }

  function footOverlap(host, childSel, labelRe) {
    if (!host) return null;
    const foot = Array.from(host.children).find((n) => labelRe.test(text(n) || ""));
    if (!foot) return false;
    const fr = foot.getBoundingClientRect();
    return all(childSel, host).some((child) => {
      const cr = child.getBoundingClientRect();
      return fr.left < cr.right && fr.right > cr.left && fr.top < cr.bottom && fr.bottom > cr.top;
    });
  }

  function timelineLaneReadings() {
    if (!isScreen("Timeline")) return [];
    return all(".lane").map((lane) => {
      const track = one(".tr, .timeline-track", lane);
      const nodes = track ? all("u, .timeline-seg, .timeline-bar, .timeline-word", track) : [];
      const quietNode = track && all(".timeline-quiet", track)[0];
      const quiet = text(quietNode) || nodes.map(text).find((value) =>
        /unreadable|not started yet/i.test(value || "")) || "";
      const who = one(".who", lane);
      const whoSpans = who ? all("span", who) : [];
      const whoBox = who ? who.getBoundingClientRect() : null;
      const whoStyle = who ? getComputedStyle(who) : null;
      const keyBox = whoSpans[0] ? whoSpans[0].getBoundingClientRect() : null;
      const keyStyle = whoSpans[0] ? getComputedStyle(whoSpans[0]) : null;
      const subjectBox = whoSpans[1] ? whoSpans[1].getBoundingClientRect() : null;
      return {
        run: lane.dataset.mockupRun || lane.dataset.run || text(one(".timeline-ticket", lane)) || "",
        key: text(one(".timeline-ticket", lane)) || text(whoSpans[0]) || "",
        subject: text(one(".timeline-subject", lane)) || text(whoSpans[1]) || "",
        keyX: keyBox ? Math.round(keyBox.x * 100) / 100 : null,
        keyW: keyBox ? Math.round(keyBox.width * 100) / 100 : null,
        keyTip: whoSpans[0] ? whoSpans[0].getAttribute("title") || "" : "",
        keyWs: keyStyle ? keyStyle.whiteSpace : "",
        keyEll: keyStyle ? keyStyle.textOverflow : "",
        keyOverflow: keyStyle ? keyStyle.overflow : "",
        subjectX: subjectBox ? Math.round(subjectBox.x * 100) / 100 : null,
        subjectW: subjectBox ? Math.round(subjectBox.width * 100) / 100 : null,
        subjectClient: whoSpans[1] ? whoSpans[1].clientWidth : null,
        subjectScroll: whoSpans[1] ? whoSpans[1].scrollWidth : null,
        subjectWhiteSpace: whoSpans[1] ? getComputedStyle(whoSpans[1]).whiteSpace : "",
        subjectRight: subjectBox ? Math.round(subjectBox.right * 100) / 100 : null,
        whoW: whoBox ? Math.round(whoBox.width * 100) / 100 : null,
        whoRight: whoBox ? Math.round(whoBox.right * 100) / 100 : null,
        whoPadRight: whoStyle ? parseFloat(whoStyle.paddingRight) || 0 : null,
        nodes: nodes.map((node) => {
          const rect = node.getBoundingClientRect();
          return { text: text(node), phase: node.dataset.phase || "",
            mark: node.dataset.mark || "", synthetic: node.dataset.synthetic === "true",
            current: node.classList.contains("cur") || node.classList.contains("open"),
            w: Math.round(rect.width * 100) / 100,
            x: Math.round(rect.x * 100) / 100 };
        }),
        outcomes: track ? all(".timeline-outcome", track).map((node) => ({
          text: text(node), barStart: Number(node.dataset.barStart) || 0,
          barEnd: Number(node.dataset.barEnd) || 0,
          left: node.style.left, width: node.getBoundingClientRect().width
        })) : [],
        quiet: quiet
      };
    });
  }

  function ownText(node) {
    return Array.from(node.childNodes || []).filter((n) => n.nodeType === 3)
      .map((n) => n.nodeValue || "").join("").trim();
  }

  function ownRects(node) {
    const range = document.createRange();
    const out = [];
    for (const child of Array.from(node.childNodes || [])) {
      if (child.nodeType !== 3 || !(child.nodeValue || "").trim()) continue;
      range.selectNodeContents(child);
      out.push(...Array.from(range.getClientRects()).filter((r) => r.width > 0 && r.height > 0));
    }
    return out;
  }

  function timelineLabelIssues() {
    const issues = [];
    for (const lane of all(".lane")) {
      const track = one(".tr, .timeline-track", lane);
      if (!track) continue;
      const tr = track.getBoundingClientRect();
      const kept = [];
      for (const node of all("u, .timeline-seg, .timeline-bar, .timeline-word, .timeline-outcome", track)) {
        const word = ownText(node);
        if (!word) continue;
        const style = getComputedStyle(node);
        const pad = (parseFloat(style.paddingLeft) || 0) + (parseFloat(style.paddingRight) || 0);
        const available = node.clientWidth - pad;
        const canvas = document.createElement("canvas").getContext("2d");
        if (canvas) canvas.font = style.font || `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
        const width = canvas ? canvas.measureText(word).width : node.scrollWidth;
        if (width > Math.max(0, available) + 1) issues.push({ run: lane.dataset.mockupRun || "", word, kind: "fit" });
        const rects = ownRects(node);
        for (const rect of rects) {
          if (rect.left < tr.left - 0.5 || rect.right > tr.right + 0.5) {
            issues.push({ run: lane.dataset.mockupRun || "", word, kind: "containment" });
          }
          for (const prior of kept) {
            for (const other of prior.rects) {
              if (rect.left < other.right - 0.5 && rect.right > other.left + 0.5
                && rect.top < other.bottom - 0.5 && rect.bottom > other.top + 0.5) {
                issues.push({ run: lane.dataset.mockupRun || "", word, kind: "overlap" });
              }
            }
          }
        }
        kept.push({ rects });
      }
    }
    return issues;
  }

  function timelineGeometryIssues() {
    const issues = [];
    for (const lane of all(".lane")) {
      const track = one(".tr, .timeline-track", lane);
      if (!track) continue;
      const tr = track.getBoundingClientRect();
      if (tr.width <= 0) continue;
      for (const node of all("u, .timeline-strip, .timeline-seg, .timeline-bar, .timeline-outcome", track)) {
        const rect = node.getBoundingClientRect();
        if (rect.left < tr.left - 1 || rect.right > tr.right + 1) {
          issues.push({ run: lane.dataset.mockupRun || lane.dataset.run || "",
            tag: node.tagName, cls: node.className,
            left: rect.left, right: rect.right, trackLeft: tr.left, trackRight: tr.right });
        }
      }
    }
    return issues;
  }

  function timelineStyleIssues() {
    const issues = [];
    const dark = document.body.classList.contains("dark");
    const muted = dark ? ["rgb(44, 44, 49)"] : ["rgb(226, 226, 230)"];
    for (const node of all(".lane .tr u, .lane .timeline-seg, .lane .timeline-bar")) {
      if (node.dataset.mark || node.classList.contains("susp")
        || node.classList.contains("timeline-edge")) continue;
      const background = getComputedStyle(node).backgroundColor;
      if (!muted.includes(background)) {
        issues.push({ run: laneRun(node), background });
      }
    }
    return issues;
  }

  function laneRun(node) {
    const lane = node.closest(".lane");
    return lane ? lane.dataset.mockupRun || lane.dataset.run || "" : "";
  }

  function chatSpacingReading() {
    const ctx = one(".ctx");
    if (!ctx) return null;
    const chips = all("a.run", ctx);
    const kv = one(".kv", ctx);
    const last = chips[chips.length - 1];
    const first = kv && kv.children[0];
    return {
      gap: last && first ? first.getBoundingClientRect().top - last.getBoundingClientRect().bottom : null,
      marginTop: kv ? getComputedStyle(kv).marginTop : null,
      slots: kv ? text(Array.from(kv.children).find((n, i) => i % 2 === 1 && /in use|granted|released/.test(text(n) || ""))) : ""
    };
  }

  function regions() {
    const inbox = one(".inbox");
    const list = one(".list");
    const board = one(".board");
    const axis = one(".axis");
    const pane = needsPane();
    const wrap = one(".wrap");
    const boxes = wrap ? all(":scope > .box", wrap) : [];
    const working = boxes[3] || null;
    const todayQuiet = wrap && !boxes.length ? text(wrap) : null;
    const quiet = one(".list > p.t3, .board > p.t3, .axis > p.t3");
    const ctxKv = one(".ctx .kv");
    const kvNodes = ctxKv ? Array.from(ctxKv.children).filter(visible) : [];
    const chatKv = kvNodes.map((n, i) => {
      const r = n.getBoundingClientRect();
      return { tag: i % 2 === 0 ? "DT" : "DD", t: text(n),
        x: Math.round(r.x * 100) / 100, w: Math.round(r.width * 100) / 100 };
    });
    const premise = one(".card2 p.t2, .sheet p.t2");
    return {
      inbox: isScreen("Needs", "PhoneNeeds") ? text(inbox) : null,
      needsRows: isScreen("Needs", "PhoneNeeds") ? all(".it").map((row) => ({
        run: row.dataset.mockupRun || "", meta: text(one(".c", row)) || "",
        age: text(one(".a span:last-child", row)) || ""
      })) : [],
      inboxCount: isScreen("Needs", "PhoneNeeds") ? text(one("main > header > .t3")) : null,
      board: text(list || board),
      boardNone: text(quiet),
      boardNoneShown: visible(quiet),
      kanban: text(board),
      boardFooterOverlap: isScreen("Kanban") ? footOverlap(board, ".card", /runs ·/) : null,
      boardScrollable: (() => {
        if (!isScreen("Kanban") || !board) return null;
        return /(auto|scroll)/.test(getComputedStyle(board).overflowY);
      })(),
      timelineNone: text(one(".axis > p.t3")),
      timeline: isScreen("Timeline") ? text(axis) : null,
      timelineLanes: isScreen("Timeline") ? all(".lane").length : null,
      timelineLaneReadings: timelineLaneReadings(),
      timelineExpected: isScreen("Timeline") && typeof runsRows === "function"
        && typeof runs !== "undefined" ? (() => {
          const axisNode = one(".axis");
          const start = axisNode && Number(axisNode.dataset.windowStart);
          const end = axisNode && Number(axisNode.dataset.windowEnd);
          if (!start || !end || typeof timelineOverlapsWindow !== "function") return runsRows(runs).length;
          const win = { start, end };
          return runsRows(runs).filter((r) => timelineOverlapsWindow(
            r, (typeof timelineEvts !== "undefined" && timelineEvts.get(r.run_id)) || [], win, Date.now())).length;
        })() : null,
      phaseExpected: isScreen("Runs") && typeof runsRows === "function"
        && typeof phaseCell === "function" && typeof runs !== "undefined"
        ? runsRows(runs).filter((r) => (phaseCell(r) || "").startsWith("phase ")).length : null,
      timelineWindow: isScreen("Timeline") ? {
        choice: one("[data-timeline-window]") ? one("[data-timeline-window]").value : "",
        start: axis && axis.dataset.windowStart ? Number(axis.dataset.windowStart) : null,
        end: axis && axis.dataset.windowEnd ? Number(axis.dataset.windowEnd) : null,
        ticks: axis ? all("i, .timeline-tick", axis).map(text) : []
      } : null,
      timelineBoundaryProbe: isScreen("Timeline") && typeof timelineAlignedWindow === "function" ? (() => {
        const now = Date.parse("2026-12-29T05:00:00Z");
        const win = timelineAlignedWindow([], now, "24h");
        return { start: win.start, end: win.end, nowPct: timelinePct(now, win),
          ticks: timelineTicks(win).map((tick) => tick.at) };
      })() : null,
      timelineLabelIssues: isScreen("Timeline") ? timelineLabelIssues() : [],
      timelineGeometryIssues: isScreen("Timeline") ? timelineGeometryIssues() : [],
      timelineStyleIssues: isScreen("Timeline") ? timelineStyleIssues() : [],
      timelineFooterOverlap: isScreen("Timeline") ? footOverlap(axis, ".lane", /lanes ·/) : null,
      decision: isScreen("Needs", "PhoneNeeds") ? text(pane) : null,
      todayWorking: isScreen("Today", "PhoneToday") ? (working ? text(working) : todayQuiet) : null,
      todayHead: isScreen("Today", "PhoneToday") ? text(one(".lead")) : null,
      todayCounts: isScreen("Today", "PhoneToday") ? text(one(".counts")) : null,
      todayStats: isScreen("Today", "PhoneToday") ? all(".count").map((box) => {
        const label = one("span", box);
        const reading = label ? titleReading(label) : null;
        const rect = box.getBoundingClientRect();
        return { label: text(label), lines: reading ? reading.lines : null,
          x: Math.round(rect.x), y: Math.round(rect.y), w: Math.round(rect.width) };
      }) : null,
      phoneHeader: isScreen("PhoneNeeds", "PhoneToday", "PhoneRuns", "PhoneChat") ? (() => {
        const node = document.querySelector(".ph-h .t3");
        return { text: text(node), shown: visible(node) };
      })() : null,
      todayShowAll: isScreen("Today", "PhoneToday") ? (() => {
        const link = one(".today-show-all");
        return link && visible(link) ? text(link) : null;
      })() : null,
      todayShowAllShown: isScreen("Today", "PhoneToday") ? (() => {
        const link = one(".today-show-all");
        return !!(link && visible(link));
      })() : null,
      todayHalts: isScreen("Today", "PhoneToday") ? text(boxes[0]) : null,
      todayDecisions: isScreen("Today", "PhoneToday") ? text(boxes[1]) : null,
      todayShips: isScreen("Today", "PhoneToday") ? text(boxes[2]) : null,
      runsHeader: isScreen("Runs", "Kanban", "Timeline") ? text(one("main > header > .t3")) : null,
      ticketCount: typeof ticketRows === "function" && typeof runs !== "undefined"
        && Array.isArray(runs) ? ticketRows(runs).length : null,
      chatThread: isScreen("Chat", "PhoneChat") ? text(one(".thread")) : null,
      chatEmpty: isScreen("Chat") ? (() => {
        const hint = one(".chat-empty");
        return hint && visible(hint) ? text(hint) : null;
      })() : null,
      chatMetas: isScreen("Chat", "PhoneChat") ? all(".msg .meta").map(text) : [],
      chatBubbles: isScreen("Chat") ? all(".thread .msg .bub").map(text) : [],
      chatMessages: isScreen("Chat", "PhoneChat") ? all(".thread .msg").length : 0,
      phoneChat: isScreen("PhoneChat") ? (() => {
        const thread = one(".thread");
        const composer = one(".composer");
        const tr = thread && thread.getBoundingClientRect();
        const cr = composer && composer.getBoundingClientRect();
        const rail = one(".rail");
        const rr = rail && rail.getBoundingClientRect();
        return {
          messages: thread ? all(".msg", thread).length : 0,
          cards: thread ? all(".card", thread).length : 0,
          paddingBottom: thread ? getComputedStyle(thread).paddingBottom : "",
          composerTop: cr ? cr.top : null,
          composerBottom: cr ? cr.bottom : null,
          composerLeft: cr ? cr.left : null,
          composerRight: cr ? cr.right : null,
          composerHeight: cr ? cr.height : null,
          railTop: rr ? rr.top : null,
          railHeight: rr ? rr.height : null,
          lastMessageBottom: thread && all(".msg", thread).length
            ? all(".msg", thread).pop().getBoundingClientRect().bottom : null,
          threadBottom: tr ? tr.bottom : null,
          overflowY: thread ? getComputedStyle(thread).overflowY : "",
          bubbles: thread ? all(".msg .bub", thread).map((node) => text(node)) : [],
          metas: thread ? all(".msg .meta", thread).map((node) => text(node)) : [],
          hint: thread ? (() => { const h = one(".chat-empty", thread); return h && visible(h) ? text(h) : ""; })() : "",
          hintTop: thread ? (() => { const h = one(".chat-empty", thread); return h ? h.getBoundingClientRect().top : null; })() : null,
          hintBottom: thread ? (() => { const h = one(".chat-empty", thread); return h ? h.getBoundingClientRect().bottom : null; })() : null,
          chips: thread ? all("a.run", thread).map((node) => node.dataset.mockupRun || text(node)) : []
        };
      })() : null,
      rootColorScheme: getComputedStyle(document.documentElement).colorScheme,
      chatMentions: isScreen("Chat", "PhoneChat") ? text(one(".ctx")) : null,
      chatSpacing: isScreen("Chat") ? chatSpacingReading() : null,
      premise: isScreen("Detail", "PhoneDetail") ? text(premise) : null,
      premiseCls: isScreen("Detail", "PhoneDetail") && premise ? premise.className : null,
      chatNodeHead: isScreen("Chat", "PhoneChat") && one(".ctx")
        ? text(Array.from(one(".ctx").children).find((n) => text(n) === "Node")) || null : null,
      chatHeads: [],
      chatHeader: isScreen("Chat", "PhoneChat") ? text(one("main > header > .t3")) : null,
      chatFoot: isScreen("Chat", "PhoneChat") ? text(one("aside .foot")) : null,
      chatNodeRows: chatKv.filter((n) => n.tag === "DT").map((n) => n.t),
      chatNodeValues: chatKv.filter((n) => n.tag === "DD").map((n) => n.t),
      chatKv: chatKv,
      phoneCards: isScreen("PhoneNeeds", "PhoneToday", "PhoneRuns") ? all(".card").map((n) => text(n)) : null
    };
  }

  function runsList() {
    const phone = document.body.dataset.screen === "mobile" || isScreen("PhoneRuns", "PhoneDetail");
    const list = phone ? one("div[style*='overflow-y']") || one(".list") : one(".list");
    const rowClass = phone ? "card" : "row";
    const head = one("main > header");
    const cell = (row, sel) => {
      const n = one(sel, row);
      if (!n) return null;
      const r = n.getBoundingClientRect();
      return { x: Math.round(r.x * 100) / 100, w: Math.round(r.width * 100) / 100,
        t: text(n), chips: n.querySelectorAll(".chip").length,
        shown: visible(n), sw: n.scrollWidth, cw: n.clientWidth };
    };
    const subjectBox = (row) => {
      const n = one(".ti", row);
      if (!n) return null;
      const cs = getComputedStyle(n);
      const lh = parseFloat(cs.lineHeight) || 0;
      const r = n.getBoundingClientRect();
      const range = document.createRange();
      range.selectNodeContents(n);
      const boxes = Array.from(range.getClientRects())
        .filter((x) => x.height > 0 && x.width > 0);
      const t = text(n) || "";
      return { t: t, tip: n.getAttribute("title") || "", chars: t.length,
        plines: boxes.length, lh: lh,
        lines: boxes.length > 0 ? boxes.length : (lh > 0 ? Math.round((r.height / lh) * 100) / 100 : 0),
        lw: boxes.length ? Math.round(boxes[boxes.length - 1].width * 100) / 100 : 0,
        ell: cs.textOverflow, ws: cs.whiteSpace, ow: cs.overflowWrap,
        ovx: cs.overflowX, sw: n.scrollWidth, cw: n.clientWidth,
        h: Math.round(r.height * 100) / 100 };
    };
    const keyBox = (row) => {
      const n = one(".id", row);
      if (!n) return null;
      const cs = getComputedStyle(n);
      return { t: text(n) || "", tip: n.getAttribute("title") || "",
        ws: cs.whiteSpace, ell: cs.textOverflow, ovx: cs.overflowX };
    };
    const rows = list ? Array.from(list.children).filter((n) => n.classList.contains(rowClass) && visible(n)) : [];
    const none = list ? one(":scope > p.t3", list) : null;
    const nb = none ? none.getBoundingClientRect() : null;
    const noneRange = none ? document.createRange() : null;
    if (noneRange) noneRange.selectNodeContents(none);
    const noneRects = noneRange ? Array.from(noneRange.getClientRects()).filter((q) => q.width > 0) : [];
    const h1 = head ? one("h1", head) : null;
    const h1b = h1 ? h1.getBoundingClientRect() : null;
    const lb = list ? list.getBoundingClientRect() : null;
    const hb = head ? head.getBoundingClientRect() : null;
    const foot = list ? Array.from(list.children).find((n) => !n.classList.contains("row")
      && !n.classList.contains("grp") && /click a row|^[0-9]+ runs ·/.test(text(n) || "")) : null;
    return {
      labels: [], labelCells: [],
      noneX: nb ? Math.round(nb.x * 100) / 100 : null,
      noneW: nb ? Math.round(nb.width * 100) / 100 : null,
      noneShown: visible(none), noneTextX: noneRects.length ? Math.round(noneRects[0].x * 100) / 100 : null,
      headTitleX: h1b ? Math.round(h1b.x * 100) / 100 : null,
      colsX: null, colsW: null,
      listX: lb ? Math.round(lb.x * 100) / 100 : null,
      listW: lb ? Math.round(lb.width * 100) / 100 : null,
      headX: hb ? Math.round(hb.x * 100) / 100 : null,
      headW: hb ? Math.round(hb.width * 100) / 100 : null,
      drawer: !!one(".det"),
      groups: list ? Array.from(list.children).filter((n) => n.classList.contains("grp") && visible(n))
        .map((n) => text(n)) : [],
      phone: phone,
      rows: rows.map((r) => ({
        key: text(one(".id", r)) || r.dataset.mockupRun || text(one(".top span", r)) || "",
        run: r.dataset.mockupRun || r.dataset.run || "",
        title: text(one(".ti", r)) || "",
        group: (() => {
          let prior = r.previousElementSibling;
          while (prior && !prior.classList.contains("grp")) prior = prior.previousElementSibling;
          return prior ? text(prior) : "";
        })(),
        state: (() => {
          const top = one(".top span:last-child", r);
          if (top) return text(top);
          const id = r.dataset.mockupRun || r.dataset.run || "";
          const source = (typeof runs !== "undefined" && Array.isArray(runs) ? runs : [])
            .find((candidate) => candidate.run_id === id);
          return source ? stateForm(source, "triage") : r.dataset.state || "";
        })(),
        keyBox: keyBox(r), subject: subjectBox(r), rowH: Math.round(r.getBoundingClientRect().height * 100) / 100,
        reason: cell(r, ".m"), phase: cell(r, ".ph"), host: cell(r, ".chip"), age: cell(r, ".age"),
        tag: cell(r, ".tag"), when: cell(r, ".t3")
      })),
      foot: text(foot) || "", footShown: visible(foot),
      vw: window.innerWidth, cw: document.documentElement.clientWidth
    };
  }

  function overlayVerbs() {
    const card = one(".card2, .sheet");
    return paintedDescendants(card, ".acts [data-action]").map((b) => ({
      id: `action-${b.dataset.action || b.dataset.mockupValue || ""}`,
      disabled: b.disabled === true || b.getAttribute("aria-disabled") === "true",
      hidden: b.hidden === true, title: b.title || "", label: text(b)
    }));
  }

  function factTerms() {
    const pane = needsPane();
    const kv = one(".kv", pane);
    return kv ? Array.from(kv.children).filter((n, i) => i % 2 === 0 && visible(n)).map(text) : [];
  }

  function radioReading() {
    const card = one(".opt.on");
    if (card) {
      const cs = getComputedStyle(card);
      return { outline: cs.boxShadow !== "none" ? `ring ${cs.boxShadow}`
        : cs.outlineStyle === "none" ? "none" : `${cs.outlineStyle} ${cs.outlineWidth} ${cs.outlineColor}`,
      accent: cs.accentColor, cardBorder: cs.borderTopColor };
    }
    const n = legacy("answer-verbs") && legacy("answer-verbs").querySelector("input:checked");
    if (!n) return null;
    const cs = getComputedStyle(n);
    const cardNode = n.closest(".answer-verb");
    const ccs = cardNode ? getComputedStyle(cardNode) : null;
    return { outline: cs.outlineStyle === "none" ? "none"
      : `${cs.outlineStyle} ${cs.outlineWidth} ${cs.outlineColor}`,
    accent: cs.accentColor, cardBorder: ccs ? ccs.borderTopColor : null };
  }

  function boardCardReadings() {
    if (!isScreen("Kanban")) return [];
    return all(".board .col").map((col) => ({
      group: text(one("h4", col)) || "",
      cards: all(".card", col).map((card) => {
        const title = one(".ti", card);
        const cardBox = card.getBoundingClientRect();
        const titleBox = title ? title.getBoundingClientRect() : null;
        const range = title ? document.createRange() : null;
        if (range) range.selectNodeContents(title);
        const titleRects = range ? Array.from(range.getClientRects()) : [];
        return {
          run: card.dataset.mockupRun || "",
          title: text(title) || "",
          state: text(one(".bot", card)) || "",
          why: text(one(".why", card)) || "",
          overflowWrap: title ? getComputedStyle(title).overflowWrap : "",
          wordBreak: title ? getComputedStyle(title).wordBreak : "",
          whiteSpace: title ? getComputedStyle(title).whiteSpace : "",
          cardRight: Math.round(cardBox.right * 100) / 100,
          titleRight: titleBox ? Math.round(titleBox.right * 100) / 100 : null,
          textRight: titleRects.length ? Math.round(Math.max(...titleRects.map((r) => r.right)) * 100) / 100 : null,
          titleScroll: title ? title.scrollWidth : null,
          titleClient: title ? title.clientWidth : null,
          actions: paintedDescendants(one(".why", card), "[data-mockup-action]")
            .map((n) => n.dataset.mockupValue || text(n)).filter(Boolean)
        };
      })
    }));
  }

  function todaySections() {
    const wrap = one(".wrap");
    if (!wrap) return [];
    return Array.from(wrap.children).filter((n) => n.classList.contains("sh") && visible(n)).map((head) => {
      const boxNode = head.nextElementSibling;
      const lineNodes = boxNode ? Array.from(boxNode.children)
        .filter((n) => n.classList.contains("line") && visible(n)) : [];
      const empty = !!(boxNode && one("p.t3", boxNode));
      const items = lineNodes.map((line) => {
        const tag = one(".tag", line);
        const when = one(".t3", line);
        const tagRect = tag ? tag.getBoundingClientRect() : null;
        const whenRect = when ? when.getBoundingClientRect() : null;
        const lineRect = line.getBoundingClientRect();
        return { id: text(one(".id", line)) || "", title: text(one(".ti", line)) || "",
          run: line.dataset.mockupRun || line.dataset.run || "", tag: text(tag) || "", time: text(when) || "",
          icons: line.querySelectorAll("svg").length,
          tagX: tagRect ? Math.round(tagRect.x * 100) / 100 : null,
          tagW: tagRect ? Math.round(tagRect.width * 100) / 100 : null,
          tagRight: tagRect ? Math.round(tagRect.right * 100) / 100 : null,
          lineRight: Math.round(lineRect.right * 100) / 100,
          timeX: whenRect ? Math.round(whenRect.x * 100) / 100 : null };
      });
      const headRect = head.getBoundingClientRect();
      const boxRect = boxNode ? boxNode.getBoundingClientRect() : null;
      return { label: text(head) || "", box: !!boxNode, rows: lineNodes.length, empty: empty,
        top: Math.round(headRect.top), bottom: boxRect ? Math.round(boxRect.bottom) : null,
        items: items,
        words: `${text(head) || ""} ${text(boxNode) || ""}`.trim().length };
    });
  }

  function focusReading() {
    const a = document.activeElement;
    if (!a || a === document.body) return { id: "body", inDetail: false };
    const detail = a.closest && a.closest(".card2, .sheet, .dlg");
    return { id: a.id || a.tagName.toLowerCase(), inDetail: !!detail };
  }

  function report(id, value) {
    const docs = [document];
    if (window.parent !== window) {
      try {
        if (window.parent.document && window.parent.document.body) docs.push(window.parent.document);
      } catch (err) { /* cross-origin frame: report at home */ }
    }
    for (const doc of docs) {
      const old = doc.getElementById(id);
      if (old) old.parentNode.removeChild(old);
      const pre = doc.createElement("pre");
      pre.id = id;
      pre.style.display = "none";
      pre.textContent = value;
      doc.body.appendChild(pre);
    }
  }

  function emit() {
    const doc = {
      vw: window.innerWidth, vh: window.innerHeight,
      screen: screen(), scenario: (window.__live && window.__live.scenario) || "",
      clock: (window.__live && window.__live.provenance && window.__live.provenance.clock) || "",
      recorded: (window.__live && window.__live.provenance && window.__live.provenance.recorded) || "",
      now: new Date().toISOString(), regions: regions(), pane: paneReadings(),
      boxes: boxReadings(), emptyBoxes: emptyBoxes(), g5: g5Readings(), ages: ages(),
      zeroM: zeroM(), rail: railFoot(), detail: detailReadings(), runs: runsList(),
      verbs: overlayVerbs(), facts: factTerms(), radio: radioReading(),
      today: todaySections(), boardCards: boardCardReadings(), focus: focusReading(),
      stateReadings: (typeof runs !== "undefined" && Array.isArray(runs) ? runs : []).map((r) => ({
        run: r.run_id, group: runGroupKey(r), state: stateRenderKey(r),
        form: stateForm(r, "triage"),
        forms: ["triage", "pill", "header", "console", "kanban", "bar", "chat"]
          .map((form) => stateForm(r, form))
      }))
    };
    report("live-rows", JSON.stringify(doc).replace(/</g, "\\u003c"));
    const fault = legacy("conformance-error");
    report("live-fault", fault ? fault.textContent : "");
  }

  const native = window.__liveNative || window;
  let tries = 0;
  function ready() {
    const n = one(".inbox, .list, .thread, .wrap, .card2, .sheet");
    const value = n && text(n);
    if (!n || !value) return false;
    const scenario = window.__live && window.__live.scenario;
    return scenario === "flight" || !/^(Loading…|Reading runs…)/.test(value);
  }
  let showallClicked = false;
  function poll() {
    tries += 1;
    const scenario = window.__live && window.__live.scenario;
    if (scenario === "showall" && !showallClicked) {
      if (!ready() && tries < 120) { native.setTimeout(poll, 25); return; }
      const link = one(".today-show-all");
      if (link) link.click();
      showallClicked = true;
      native.setTimeout(poll, 25);
      return;
    }
    if (scenario === "showall" && showallClicked) {
      const box = one(".today-show-all") && one(".today-show-all").closest(".box");
      const n = box ? all(".line", box).length : 0;
      if (n <= 5 && tries < 120) { native.setTimeout(poll, 25); return; }
      emit();
      return;
    }
    if (scenario === "flight" || ready() || tries >= 120) { emit(); return; }
    native.setTimeout(poll, 25);
  }
  window.addEventListener("load", poll);
})();
