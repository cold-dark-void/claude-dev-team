// CDT-959 served-page driver. The shell lane owns chiefd and Chromium; this
// script creates an isolated browser context, blocks the journal stream during
// first paint, and reads the painted DOM through the DevTools protocol.
"use strict";

import {createPage, sleep, visibleHelper, geometryHelper} from "./test-chief-cdp.js";

const [origin, debugPort, path, widthText, waitText, mode = "page"] = process.argv.slice(2);
const width = Number(widthText || 1440);
const waitMs = Number(waitText || 2000);
const deadline = setTimeout(() => {
  console.error("CDT-959 browser driver exceeded its 45 s deadline");
  process.exit(2);
}, 45000);

const {browser, browserCall, context, page, call} = await createPage(debugPort, {
  timeoutMs: 5000,
  missingTargetMessage: "the isolated Chromium target did not appear",
});
const events = [];
const paused = new Map();
let runsResponse = null;
let runsRequests = 0;

page.addEventListener("message", (event) => {
  const msg = JSON.parse(event.data);
  if (msg.method === "Network.requestWillBeSent" &&
      msg.params.request.url === `${origin}/v1/runs`) {
    runsRequests += 1;
  }
  if (msg.method === "Fetch.requestPaused") {
    const request = msg.params.request;
    if (request.url.includes("/v1/stream")) {
      paused.set(msg.params.requestId, msg.params);
      events.push({ method: "CDT959.streamBlocked", params: { request } });
    } else {
      call("Fetch.continueRequest", { requestId: msg.params.requestId }).catch(() => {});
    }
    return;
  }
  if (msg.method === "Network.responseReceived") {
    const response = msg.params.response;
    if (response.status >= 400) {
      events.push({ method: "CDT959.resourceError", params: { url: response.url, status: response.status } });
    }
    if (response.url.endsWith("/v1/runs") && !runsResponse) runsResponse = msg.params.requestId;
  }
  if (["Runtime.exceptionThrown", "Runtime.consoleAPICalled", "Log.entryAdded"].includes(msg.method)) {
    events.push(msg);
  }
});

async function reading() {
  const result = await call("Runtime.evaluate", {
    expression: `(() => {
      ${visibleHelper}
      const aside = Array.from(document.querySelectorAll("body > aside")).find(visible) || null;
      const toggle = aside && aside.querySelector('[data-mockup-action="rail-toggle"], #sidebar-toggle');
      const section = aside && aside.querySelector(".nav-sec, .sec");
      const foot = aside && aside.querySelector(".rail-foot, .foot");
      const workspace = aside && aside.querySelector(".ws, .brand");
      const text = document.body ? document.body.innerText : "";
      const runsValue = typeof runs !== "undefined" && Array.isArray(runs) ? runs : [];
      const digestValue = typeof todayDigestRows !== "undefined" && Array.isArray(todayDigestRows) ? todayDigestRows : [];
      return {
        url: location.href,
        text,
        loadingCount: (text.match(/Loading…|Reading runs…/g) || []).length,
        runIds: runsValue.map((r) => r.run_id),
        digestRunIds: digestValue.map((r) => r.run_id),
        expectedNeeds: runsValue.filter((r) => r.needs_operator === true).length,
        countValues: Array.from(document.querySelectorAll(".today-count-n, .counts .count b"))
          .map((n) => n.textContent.trim()),
        rail: aside ? {
          width: aside.getBoundingClientRect().width,
          state: document.body.dataset.rail || "",
          workspaceVisible: visible(workspace),
          navText: aside.querySelector("nav") ? aside.querySelector("nav").innerText : "",
          navFontSizes: aside.querySelector("nav") ? getComputedStyle(aside.querySelector("nav")).fontSize : "",
          labelFontSizes: Array.from(aside.querySelectorAll("nav a")).map((n) => getComputedStyle(n).fontSize),
          sectionText: section ? section.textContent.trim() : "",
          sectionDisplay: section ? getComputedStyle(section).display : "",
          footVisible: visible(foot),
          footText: foot ? foot.innerText : "",
          footFontSize: foot ? getComputedStyle(foot).fontSize : "",
          toggleVisible: visible(toggle),
          ariaExpanded: toggle ? toggle.getAttribute("aria-expanded") : null,
          stored: localStorage.getItem("chief.sidebar")
        } : null,
        fonts: document.fonts ? Array.from(document.fonts).map((f) => ({family: f.family, status: f.status})) : []
      };
    })()`,
    returnByValue: true,
  });
  if (result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
  return result.result.value;
}

function hasPaintedRows(value) {
  return value && value.loadingCount === 0 &&
    (value.runIds.length > 0 || value.digestRunIds.length > 0);
}

async function waitForPaint(reload = false) {
  const started = Date.now();
  if (reload) await call("Page.reload", { ignoreCache: true });
  else await call("Page.navigate", { url: origin + path });
  let value = null;
  let elapsed = Date.now() - started;
  while (elapsed <= waitMs) {
    try {
      value = await reading();
    } catch (err) {
      value = null;
    }
    elapsed = Date.now() - started;
    if (hasPaintedRows(value) || elapsed > waitMs) break;
    await sleep(50);
  }
  return { value, paintMs: elapsed, painted: hasPaintedRows(value), runsRequests };
}

async function waitForStream() {
  const deadline = Date.now() + 2000;
  while (Date.now() < deadline) {
    if (events.some((e) => e.method === "CDT959.streamBlocked")) return;
    await sleep(25);
  }
}

async function snapshotSequence() {
  if (!runsResponse) return null;
  try {
    const body = await call("Network.getResponseBody", { requestId: runsResponse });
    const doc = JSON.parse(body.body);
    return typeof doc.seq === "number" ? doc.seq : null;
  } catch (err) {
    return null;
  }
}

async function clickToggle() {
  await call("Runtime.evaluate", {
    expression: `(() => {
      const aside = Array.from(document.querySelectorAll("body > aside")).find((n) => {
        const r = n.getBoundingClientRect();
        return r.width > 0 && getComputedStyle(n).display !== "none" && !n.hidden;
      });
      const toggle = aside && aside.querySelector('[data-mockup-action="rail-toggle"], #sidebar-toggle');
      if (!toggle) return false;
      toggle.dispatchEvent(new MouseEvent("click", {bubbles: true, cancelable: true, view: window}));
      return true;
    })()`,
    returnByValue: true,
  });
  await sleep(150);
}

async function evaluate(expression) {
  const result = await call("Runtime.evaluate", {
    expression, returnByValue: true, awaitPromise: true,
  });
  if (result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
  return result.result.value;
}

function visibleExpression(selector) {
  return `(() => {
    const n = document.querySelector(${JSON.stringify(selector)});
    ${visibleHelper}
    return visible(n);
  })()`;
}

async function waitFor(expression, timeout = 7000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    try { if (await evaluate(expression)) return true; } catch (err) { /* navigation */ }
    await sleep(50);
  }
  return false;
}

async function waitSelector(selector, timeout = 7000) {
  return waitFor(visibleExpression(selector), timeout);
}

async function click(selector) {
  return evaluate(`(() => {
    const nodes = Array.from(document.querySelectorAll(${JSON.stringify(selector)}));
    ${visibleHelper}
    const n = nodes.find(visible) || nodes[0];
    if (!n) return false;
    n.dispatchEvent(new MouseEvent("click", {bubbles: true, cancelable: true, view: window, button: 0}));
    return true;
  })()`);
}

async function clickText(selector, word) {
  return evaluate(`(() => {
    const nodes = Array.from(document.querySelectorAll(${JSON.stringify(selector)}));
    const n = nodes.find((node) => node.textContent.includes(${JSON.stringify(word)}));
    if (!n) return false;
    n.dispatchEvent(new MouseEvent("click", {bubbles: true, cancelable: true, view: window, button: 0}));
    return true;
  })()`);
}

async function escapeKey() {
  return evaluate(`document.dispatchEvent(new KeyboardEvent("keydown", {
    key: "Escape", bubbles: true, cancelable: true, view: window
  }))`);
}

async function navigate(path, selector) {
  await call("Page.navigate", { url: origin + path });
  return waitSelector(selector, 10000);
}

async function interactionState() {
  return evaluate(`(() => {
    ${visibleHelper}
    const card = visible(document.querySelector(".card2")) ? document.querySelector(".card2") : null;
    const dialog = visible(document.querySelector(".dlg[data-cdt904-ticket='dialog']"))
      ? document.querySelector(".dlg[data-cdt904-ticket='dialog']") : null;
    const selected = card ? Array.from(card.querySelectorAll(".tabs [data-tab]"))
      .filter((n) => n.classList.contains("on") || n.getAttribute("aria-selected") === "true")
      .map((n) => n.dataset.tab) : [];
    const board = document.querySelector(".board");
    const timeline = document.querySelector(".axis");
    const halt = document.querySelector(".it.sel");
    const log = card ? card.querySelector(".log") : null;
    const logVisible = !!(log && visible(log));
    const headings = card ? Array.from(card.querySelectorAll(".h3"))
      .filter(visible).map((n) => n.textContent.trim()) : [];
    const rows = {
      output: logVisible ? log.querySelectorAll(".line").length : 0,
      stages: logVisible ? log.querySelectorAll(".stage").length : 0,
      journal: logVisible ? log.querySelectorAll('[data-conf="journal-row"]').length : 0,
      decisions: logVisible ? log.querySelectorAll(".decision").length : 0,
    };
    rows.overview = rows.output;
    const factsNode = card ? card.querySelector(".grid2") : null;
    const facts = factsNode && visible(factsNode) ? factsNode.querySelectorAll(":scope > div").length : 0;
    const sourceDecisions = document.querySelectorAll("#detail-decisions .decision").length;
    return {
      url: location.pathname + location.search,
      history: history.length,
      view: document.body.dataset.view || "",
      mode: document.body.dataset.runsMode || "",
      runsMode: typeof runsMode !== "undefined" ? runsMode : "",
      detail: !!card,
      ticket: !!dialog,
      selected,
      text: card ? card.innerText : "",
      boardPainted: visible(board),
      timelinePainted: visible(timeline),
      boardScroll: board ? board.scrollTop : null,
      timelineScroll: timeline ? timeline.scrollTop : null,
      timelineScrollLeft: timeline ? timeline.scrollLeft : null,
      timelineScrollWidth: timeline ? timeline.scrollWidth : null,
      timelineClientWidth: timeline ? timeline.clientWidth : null,
      legacyTimelineScrollLeft: document.querySelector("#runs-scroll-timeline")
        ? document.querySelector("#runs-scroll-timeline").scrollLeft : null,
      runsScrollTimeline: typeof runsScroll !== "undefined" ? runsScroll.timeline : null,
      logVisible,
      headings,
      rows,
      sourceDecisions,
      facts,
      logText: log ? log.innerText : "",
      halt: halt ? halt.innerText : ""
    };
  })()`);
}

async function openFirstRun() {
  if (!await click(".row")) return false;
  return waitSelector(".card2");
}

async function openTicket() {
  if (!await click("main > header [data-mockup-action='ticket']")) return false;
  return waitSelector(".dlg[data-cdt904-ticket='dialog']");
}

async function openNeedsDetail() {
  if (!await click(".it")) return false;
  await sleep(150);
  if (!await clickText(".acts a", "Open run")) return false;
  return waitSelector(".card2");
}

async function interaction(mode) {
  if (mode === "today-layout") {
    return evaluate(`(() => {
      ${visibleHelper}
      return Array.from(document.querySelectorAll(".line .id")).filter(visible).map((node) => {
        const box = node.getBoundingClientRect();
        const style = getComputedStyle(node);
        const row = node.closest(".line");
        return {text: node.textContent.trim(), run: row && row.dataset.mockupRun || "",
          width: box.width, height: box.height, lineHeight: parseFloat(style.lineHeight) || 0,
          whiteSpace: style.whiteSpace, textOverflow: style.textOverflow,
          scrollWidth: node.scrollWidth, clientWidth: node.clientWidth};
      });
    })()`);
  }
  if (mode === "board-layout") {
    return evaluate(`(() => {
      ${visibleHelper}
      ${geometryHelper}
      const board = document.querySelector(".board");
      const columns = board ? Array.from(board.querySelectorAll(":scope > .col")).filter(visible) : [];
      const cards = Array.from(document.querySelectorAll(".board .card[data-mockup-run]")).map((card) => {
        const run = runs.find((r) => r.run_id === card.dataset.mockupRun);
        const why = card.querySelector(".why");
        const actions = card.querySelector(".card-actions");
        const labels = (root) => root ? Array.from(root.querySelectorAll("a, button, [data-mockup-action]"))
          .map((node) => node.textContent.trim()).filter(Boolean) : [];
        const phone = run ? phoneHaltActions(run) : null;
        return {run:card.dataset.mockupRun, group:run ? runGroupKey(run) : "", why:why ? box(why) : null,
          actions:actions ? box(actions) : null, actionParent:actions && actions.parentElement
            ? actions.parentElement.className : "", labels:labels(actions || why),
          inlineLabels:labels(why), phoneLabels:phone ? labels(phone) : [],
          expectedVerbs:run ? cardActionVerbs(run) : []};
      });
      return {columns:columns.map(box), cards,
        gaps:columns.slice(1).map((node, i) => node.getBoundingClientRect().x
          - columns[i].getBoundingClientRect().right)};
    })()`);
  }
  if (mode === "chrome") {
    const pages = [];
    for (const path of ["/today", "/runs?view=list", "/runs?view=board", "/runs?view=timeline", "/chat", "/needs"]) {
      await navigate(path, "main > header");
      await sleep(250);
      pages.push(await evaluate(`(() => {
        ${visibleHelper}
        const header = Array.from(document.querySelectorAll("main > header")).find(visible);
        if (!header) return {path:location.pathname + location.search, missing:true};
        const links = Array.from(header.querySelectorAll("a")).filter(visible).map((node) => ({
          text:node.textContent.trim(), href:node.getAttribute("href") || "",
          decoration:getComputedStyle(node).textDecorationLine,
          back:node.hasAttribute("data-back") || /Needs you/.test(node.textContent)
        }));
        const groups = Array.from(header.querySelectorAll(".page-seg, [data-runs-modes]")).filter(visible);
        return {path:location.pathname + location.search, links, groups:groups.length,
          modeLabels:groups.flatMap((group) => Array.from(group.querySelectorAll("[data-runs-mode]"))
            .map((node) => node.textContent.trim()))};
      })()`));
    }
    await navigate("/runs?view=list", ".row");
    await evaluate(`openDetail("CDT-959HALT")`);
    await waitSelector(".card2");
    await sleep(250);
    const detail = await evaluate(`(() => {
      const card = document.querySelector(".card2");
      const head = card && card.firstElementChild;
      const tabs = card ? Array.from(card.querySelectorAll(".tabs [data-tab]"))
        .map((node) => node.textContent.trim()) : [];
      const headText = head ? head.innerText : "";
      return {headText, idCount:(headText.match(/CDT-959HALT/g) || []).length, tabs};
    })()`);
    return {pages, detail};
  }
  if (mode === "reasons") {
    const page = await evaluate(`(() => {
      const id = "CDT-959REASON";
      const rows = [];
      const selectors = ".today-halt .line-ti, .today-halt .ti, .inbox-meta, .phone-halt-why, .it .c, .card .t2, .line .ti";
      for (const node of document.querySelectorAll(selectors)) {
        const box = node.getBoundingClientRect();
        const style = getComputedStyle(node);
        if (box.width <= 0 || box.height <= 0 || style.display === "none" || style.visibility === "hidden") continue;
        const row = node.closest("[data-mockup-run], [data-run], a[href*='/runs/']");
        const href = row ? row.getAttribute("href") || "" : "";
        const match = href.match(/\\/runs\\/([^/?#]+)/);
        const rowID = row && (row.dataset.mockupRun || row.dataset.run || (match && match[1]));
        if (rowID !== id) continue;
        rows.push({text: node.innerText, height: box.height,
          lineHeight: parseFloat(style.lineHeight) || 0, whiteSpace: style.whiteSpace});
      }
      return {url: location.pathname + location.search, rows};
    })()`);
    await call("Page.navigate", {url: `${origin}/runs/CDT-959REASON`});
    const detailReady = await waitFor(`(() => {
      const nodes = Array.from(document.querySelectorAll(".card2, .sheet, #detail"));
      return nodes.some((node) => {
        const box = node.getBoundingClientRect();
        const text = node.textContent || "";
        return box.width > 0 && box.height > 0 && getComputedStyle(node).display !== "none"
          && text.includes("Why it stopped") && text.includes("CDT-959 full rationale:");
      });
    })()`, 10000);
    const detail = await evaluate(`(() => {
      const nodes = Array.from(document.querySelectorAll(".card2, .sheet, #detail"));
      const node = nodes.find((n) => {
        const box = n.getBoundingClientRect();
        return box.width > 0 && box.height > 0 && getComputedStyle(n).display !== "none";
      });
      if (!node) return {text: "", premise: "", detailWhy: ""};
      const premise = node.querySelector("p.t2.premise");
      const detailWhy = node.querySelector(".cdt959-detail-why p.t2")
        || (node.classList.contains("sheet") ? node.querySelector("p.t2") : null);
      const reading = (n) => n ? n.textContent.replace(/\\s+/g, " ") : "";
      return {text: reading(node), premise: reading(premise), detailWhy: reading(detailWhy)};
    })()`);
    return {page, detailReady, detail};
  }
  if (mode === "facts") {
    const readFacts = (selector) => evaluate(`(() => {
      ${visibleHelper}
      const nodes = Array.from(document.querySelectorAll(${JSON.stringify(selector)}));
      const node = nodes.find(visible);
      if (!node) return {facts: {}, text: ""};
      const grid = node.matches(".grid2, .kv") ? node : node.querySelector(".grid2, .kv");
      const facts = {};
      if (grid) {
        const cells = Array.from(grid.children);
        for (let i = 0; i + 1 < cells.length; i += 2) {
          facts[cells[i].textContent.trim()] = cells[i + 1].textContent.replace(/\\s+/g, " ").trim();
        }
      }
      return {facts, text: node.textContent.replace(/\\s+/g, " ").trim()};
    })()`);
    let pane = {facts: {}, text: ""};
    if (width > 640) {
      await click('[data-mockup-run="CDT-959REASON"]');
      for (const marker of ["facts=1", "facts=2"]) {
        await evaluate(`document.querySelector("#decision-facts")?.remove();
          history.replaceState({}, "", "/needs?${marker}");
          if (window.__cdt904Schedule) window.__cdt904Schedule(); true`);
        await sleep(250);
      }
      pane = await readFacts(".body > div:not(.inbox)");
    }
    await call("Page.navigate", {url: `${origin}/runs/CDT-959REASON`});
    await waitFor(`(() => {
      const nodes = Array.from(document.querySelectorAll(".card2, .sheet, #detail"));
      return nodes.some((node) => {
        const box = node.getBoundingClientRect();
        return box.width > 0 && box.height > 0 && getComputedStyle(node).display !== "none"
          && node.textContent.includes("Why it stopped");
      });
    })()`, 10000);
    const detail = await readFacts(".card2, .sheet, #detail");
    return {pane, detail};
  }
  if (mode === "detail") {
    const opened = await openFirstRun() ? await interactionState() : null;
    await click(".card2 .h3");
    await sleep(100);
    const inside = await interactionState();
    await click(".ov");
    const outsideClosed = await waitFor(`!(${visibleExpression(".card2")})`);
    const outside = await interactionState();
    await openFirstRun();
    await escapeKey();
    const escClosed = await waitFor(`!(${visibleExpression(".card2")})`);
    return { opened, inside, outside, outsideClosed, escClosed };
  }
  if (mode === "ticket") {
    await openTicket();
    await click(".dlg input");
    await sleep(100);
    const inside = await interactionState();
    await click(".ov[data-cdt904-ticket='backdrop']");
    const backdropClosed = await waitFor(`!(${visibleExpression(".dlg[data-cdt904-ticket='dialog']")})`);
    await openTicket();
    await escapeKey();
    const escClosed = await waitFor(`!(${visibleExpression(".dlg[data-cdt904-ticket='dialog']")})`);
    await navigate("/runs?view=list", ".row");
    await openFirstRun();
    await openTicket();
    await escapeKey();
    await sleep(150);
    const dialogFirst = await interactionState();
    await escapeKey();
    await sleep(250);
    const overlaySecond = await interactionState();
    return { inside, backdropClosed, escClosed, dialogFirst, overlaySecond };
  }
  if (mode === "needs") {
    await click(".it");
    await sleep(150);
    const before = await interactionState();
    if (!await clickText(".acts a", "Open run")) throw new Error("Needs you Open run is missing");
    if (!await waitSelector(".card2")) throw new Error("Needs you detail did not open");
    const opened = await interactionState();
    await click(".card2 .h3");
    await sleep(100);
    const inside = await interactionState();
    await click(".ov");
    const outsideClosed = await waitFor(`!(${visibleExpression(".card2")})`);
    await sleep(250);
    const outside = await interactionState();
    await openNeedsDetail();
    await escapeKey();
    const escClosed = await waitFor(`!(${visibleExpression(".card2")})`);
    await sleep(250);
    const escaped = await interactionState();
    return { before, opened, inside, outside, outsideClosed, escClosed, escaped };
  }
  if (mode === "tabs") {
    await evaluate(`openDetail("CDT-959TABS")`);
    await waitSelector(".card2");
    await waitFor(`document.querySelector("#detail-output")?.textContent.includes("CDT-959 output witness")`, 3000);
    await sleep(150);
    const shape = await evaluate("window.RUN_TABS.map((row) => [row[0], row[3]])");
    const expected = Object.fromEntries(shape);
    const names = shape.map((row) => row[0]);
    const base = await interactionState();
    const overviewOK = (state) => !!state && state.logVisible && state.rows.output > 0
      && state.facts > 0 && state.headings.length === 2
      && state.headings[0] === expected.overview && state.headings[1] === expected.output
      && state.logText.includes("CDT-959 output witness");
    const tabs = [];
    const order = [...names.filter((name) => name !== "overview"), "overview"];
    for (const tab of order) {
      await click(`.tabs [data-tab='${tab}']`);
      if (tab === "decisions") {
        await waitFor(`document.querySelectorAll("#detail-decisions .decision").length > 0`, 3000);
      }
      const rowSelector = {
        overview: ".log .line", output: ".log .line", stages: ".log .stage",
        journal: '.log [data-conf="journal-row"]', decisions: ".log .decision",
      }[tab];
      await waitFor(`(() => {
        const log = document.querySelector(".card2 .log");
        return log && !log.hidden && log.querySelector(${JSON.stringify(rowSelector)}) !== null;
      })()`, 2500);
      const selected = await interactionState();
      let returned = null;
      if (tab !== "overview") {
        await click(".tabs [data-tab='overview']");
        await waitFor(`(() => {
          const log = document.querySelector(".card2 .log");
          return log && !log.hidden && log.querySelector(".line") !== null;
        })()`, 2500);
        returned = await interactionState();
      }
      let contentOK = false;
      if (tab === "overview") contentOK = overviewOK(selected);
      else {
        contentOK = selected.logVisible && selected.rows[tab] > 0
          && selected.headings.length === 1 && selected.headings[0] === expected[tab];
        if (tab === "decisions") contentOK = contentOK && selected.sourceDecisions > 0;
      }
      tabs.push({
        tab, selected, returned,
        contentOK,
        returnedOK: !returned || overviewOK(returned),
        urlSame: selected.url === base.url && (!returned || returned.url === base.url),
        historySame: selected.history === base.history && (!returned || returned.history === base.history),
      });
    }
    return { base, baseOK: overviewOK(base), labels: await evaluate(`Array.from(document.querySelectorAll(".card2 .tabs [data-tab]")).map((node) => node.textContent.trim())`), tabs };
  }
  if (mode === "geometry" || mode === "geometry-collapsed") {
    if (mode === "geometry-collapsed") await clickToggle();
    await openFirstRun();
    await waitFor(`typeof detailRun !== "undefined" && !!detailRun`);
    await click(".tabs [data-tab='output']");
    await sleep(150);
    const before = await evaluate(`(() => {
      ${geometryHelper}
      const card = document.querySelector(".card2");
      const log = card && card.querySelector(".log");
      if (!card || !log) return null;
      fillTranscript(log, "transcript row ");
      return measureGeometry(card, log, false);
    })()`);
    const after = await evaluate(`(() => {
      ${geometryHelper}
      return scrollLog(document.querySelector(".card2 .log"));
    })()`);
    await click(".tabs [data-tab='overview']");
    await sleep(150);
    const overviewBefore = await evaluate(`(() => {
      ${geometryHelper}
      const card = document.querySelector(".card2");
      const log = card && card.querySelector(".log");
      if (!card || !log) return null;
      fillTranscript(log, "overview transcript row ");
      return measureGeometry(card, log, true);
    })()`);
    const overviewAfter = await evaluate(`(() => {
      ${geometryHelper}
      return scrollLog(document.querySelector(".card2 .log"));
    })()`);
    return { before, after, overviewBefore, overviewAfter };
  }
  if (mode === "board" || mode === "timeline") {
    const selector = mode === "board" ? ".card" : ".lane";
    let setup = null;
    if (mode === "timeline") {
      setup = await evaluate(`(() => {
        const style = document.createElement("style");
        style.dataset.cdt959TimelineOverflow = "true";
        style.textContent = ".axis .lane{min-width:1800px}";
        document.head.appendChild(style);
        const scroller = document.querySelector(".axis");
        if (!scroller) return null;
        scroller.scrollLeft = 120;
        return {left: scroller.scrollLeft, scrollWidth: scroller.scrollWidth,
          clientWidth: scroller.clientWidth};
      })()`);
    } else {
      await evaluate(`(() => {
        const n = document.querySelector(".board");
        if (n) n.scrollTop = 120;
      })()`);
    }
    const before = await interactionState();
    await click(selector);
    const opened = await waitSelector(".card2") ? await interactionState() : null;
    await escapeKey();
    const closed = await waitFor(`!(${visibleExpression(".card2")})`)
      ? await interactionState() : null;
    return { before, opened, closed, setup };
  }
  throw new Error(`unknown interaction mode ${mode}`);
}

try {
  await call("Runtime.enable");
  await call("Log.enable");
  await call("Network.enable");
  await call("Page.enable");
  await call("Fetch.enable", { patterns: [{ urlPattern: "*", requestStage: "Request" }] });
  await call("Emulation.setDeviceMetricsOverride", {
    width, height: 900, deviceScaleFactor: 1, mobile: false,
  });
  if (mode !== "page" && mode !== "sidebar") {
    const readySelector = mode === "reasons" || mode === "facts" || mode === "today-layout" ? '[data-mockup-run="CDT-959REASON"]'
      : mode === "board" || mode === "board-layout" ? ".card"
      : mode === "timeline" ? ".lane" : mode === "needs" ? ".it"
      : mode === "chrome" ? "main > header" : ".row";
    await call("Page.navigate", { url: origin + path });
    if (!await waitSelector(readySelector, 10000)) {
      throw new Error(`interaction page did not paint ${readySelector}`);
    }
    const result = await interaction(mode);
    console.log(JSON.stringify(result));
    for (const requestId of paused.keys()) {
      await call("Fetch.continueRequest", { requestId }).catch(() => {});
    }
    page.close();
    await browserCall("Target.disposeBrowserContext", { browserContextId: context.browserContextId });
    browser.close();
    clearTimeout(deadline);
    process.exit(0);
  }
  const firstPaint = await waitForPaint();
  await waitForStream();
  const initial = firstPaint.value;
  if (!initial) throw new Error("the page produced no DOM reading");
  const snapshotSeq = await snapshotSequence();
  const output = {
    initial, snapshotSeq,
    paintMs: firstPaint.paintMs,
    painted: firstPaint.painted,
    bootRunsRequests: firstPaint.runsRequests,
    resourceErrors: events.filter((e) => e.method === "CDT959.resourceError")
      .map((e) => e.params),
    streamURLs: events.filter((e) => e.method === "CDT959.streamBlocked")
      .map((e) => e.params.request.url),
    scriptErrors: events.filter((e) =>
      e.method === "Runtime.exceptionThrown" ||
      (e.method === "Runtime.consoleAPICalled" && e.params.type === "error") ||
      (e.method === "Log.entryAdded" && e.params.entry.source === "javascript" && e.params.entry.level === "error")),
  };
  if (mode === "sidebar") {
    await clickToggle();
    output.collapsed = await reading();
    output.collapsedReload = (await waitForPaint(true)).value;
    await clickToggle();
    output.expandedAgain = await reading();
    output.expandedReload = (await waitForPaint(true)).value;
  }
  console.log(JSON.stringify(output));
  for (const requestId of paused.keys()) {
    await call("Fetch.continueRequest", { requestId }).catch(() => {});
  }
  page.close();
  await browserCall("Target.disposeBrowserContext", { browserContextId: context.browserContextId });
  browser.close();
  clearTimeout(deadline);
  process.exit(0);
} catch (err) {
  console.error(err && err.stack ? err.stack : String(err));
  process.exit(2);
}
