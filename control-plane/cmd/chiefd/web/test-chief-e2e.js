// CDT-960 served-page CDP driver. The shell lane owns chiefd and Chromium;
// this file owns bounded browser readings, named journeys, and failure artifacts.
"use strict";

import {execFileSync} from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import {createPage, fetchJSON, sleep, visibleHelper} from "./test-chief-cdp.js";

const [origin, debugPortText, artifactDir] = process.argv.slice(2);
const debugPort = Number(debugPortText);
const knownFail = new Map(JSON.parse(fs.readFileSync(
  new URL("./test-chief-e2e-known-fail.json", import.meta.url), "utf8",
)).map((entry) => [entry.case, entry]));
const only = process.env.CHIEF_E2E_ONLY || "";
const results = [];
import runJourneys from "./test-chief-e2e-journeys.js";
const pages = ["/today", "/runs?view=list", "/runs?view=board", "/runs?view=timeline", "/chat", "/needs"];
const runID = "E2E-RUNNING";
const runTicket = "CDT-960-RUN";
const haltID = "E2E-HALT";
const haltTicket = "CDT-960-HALT";
const seedBin = process.env.CHIEF_E2E_SEED || "";
const seedDB = process.env.CHIEF_E2E_DB || "";

if (!origin || !debugPort || !artifactDir) {
  console.error("usage: test-chief-e2e.js ORIGIN DEBUG_PORT ARTIFACT_DIR");
  process.exit(64);
}
fs.mkdirSync(artifactDir, {recursive: true});
const deadline = setTimeout(() => {
  console.error("CDT-960 browser driver exceeded its 8 min deadline");
  process.exit(2);
}, 480000);

// emitRunEvent appends a real journal row through the target tree's seeder so
// a running run keeps emitting while the browser walks its tabs.
function emitRunEvent(run, kind, payload) {
  if (!seedBin || !seedDB) throw new Error("seeder environment CHIEF_E2E_SEED/CHIEF_E2E_DB is missing");
  execFileSync(seedBin, ["--db", seedDB, "--run", run, "--kind", kind, "--payload", JSON.stringify(payload)],
    {stdio: "ignore"});
}

function assert(condition, message) {
  if (!condition) throw new Error(message);
}

// One browser-side preamble is injected into each evaluation. The product DOM
// stays untouched; these helpers only select and dispatch on the served page.
const browserDom = `
${visibleHelper}
const findVisible = (selector) => Array.from(document.querySelectorAll(selector)).find(visible) || null;
const clickNode = (n) => {
  if (!n) return false;
  if (typeof n.click === "function") n.click();
  else n.dispatchEvent(new MouseEvent("click", {bubbles:true,cancelable:true,view:window}));
  return true;
};
const clickSelector = (selector) => clickNode(findVisible(selector));
const clippedText = (root) => {
  if (!root) return [];
  const nodes = [root, ...root.querySelectorAll("*")];
  return nodes.filter((n) => visible(n) && Array.from(n.childNodes).some((c) => c.nodeType === 3 && c.textContent.trim())
    && (n.scrollWidth > n.clientWidth + 1 || n.scrollHeight > n.clientHeight + 1)
    && (getComputedStyle(n).overflowX !== "visible" || getComputedStyle(n).overflowY !== "visible"
      || getComputedStyle(n).textOverflow === "ellipsis"))
    .map((n) => ({tag:n.tagName, text:(n.textContent || "").trim().slice(0,120),
      scrollWidth:n.scrollWidth, clientWidth:n.clientWidth, scrollHeight:n.scrollHeight, clientHeight:n.clientHeight}));
};
`;

function urlPathname(url) {
  try {
    return new URL(String(url || ""), origin).pathname;
  } catch (_) {
    return "";
  }
}

function paeth(a, b, c) {
  const p = a + b - c;
  const pa = Math.abs(p - a);
  const pb = Math.abs(p - b);
  const pc = Math.abs(p - c);
  return pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
}

function decodePng(buffer) {
  assert(buffer.subarray(0, 8).equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])), "capture is not a PNG");
  let offset = 8;
  let width = 0;
  let height = 0;
  let colorType = 0;
  const idat = [];
  while (offset + 12 <= buffer.length) {
    const length = buffer.readUInt32BE(offset);
    const type = buffer.subarray(offset + 4, offset + 8).toString("ascii");
    const data = buffer.subarray(offset + 8, offset + 8 + length);
    if (type === "IHDR") {
      width = data.readUInt32BE(0);
      height = data.readUInt32BE(4);
      assert(data[8] === 8 && (data[9] === 2 || data[9] === 6) && data[12] === 0,
        `unsupported PNG shape: depth=${data[8]} color=${data[9]} interlace=${data[12]}`);
      colorType = data[9];
    } else if (type === "IDAT") idat.push(data);
    offset += length + 12;
    if (type === "IEND") break;
  }
  assert(width > 0 && height > 0 && idat.length, "PNG has no image data");
  const bpp = colorType === 6 ? 4 : 3;
  const stride = width * bpp;
  const raw = zlib.inflateSync(Buffer.concat(idat));
  assert(raw.length === height * (stride + 1), `unexpected PNG byte count ${raw.length}`);
  const pixels = Buffer.alloc(height * stride);
  for (let y = 0; y < height; y += 1) {
    const filter = raw[y * (stride + 1)];
    for (let x = 0; x < stride; x += 1) {
      const value = raw[y * (stride + 1) + 1 + x];
      const left = x >= bpp ? pixels[y * stride + x - bpp] : 0;
      const up = y > 0 ? pixels[(y - 1) * stride + x] : 0;
      const upLeft = y > 0 && x >= bpp ? pixels[(y - 1) * stride + x - bpp] : 0;
      let predictor = 0;
      if (filter === 1) predictor = left;
      else if (filter === 2) predictor = up;
      else if (filter === 3) predictor = Math.floor((left + up) / 2);
      else if (filter === 4) predictor = paeth(left, up, upLeft);
      else assert(filter === 0, `unsupported PNG filter ${filter}`);
      pixels[y * stride + x] = (value + predictor) & 255;
    }
  }
  return {width, height, bpp, pixels};
}

async function makePage(width = 1440, height = 900, pauseStream = true, options = {}) {
  const {browser, browserCall, context, target, page, call} = await createPage(debugPort);
  const errors = [];
  const requests = [];
  const requestURLs = new Map();
  const fontURLs = [];
  const streamURLs = [];
  const paused = new Map();
  const heldRuns = new Map();
  let currentPath = "";
  page.addEventListener("message", (event) => {
    const msg = JSON.parse(event.data);
    if (msg.method === "Page.frameNavigated" && msg.params.frame && !msg.params.frame.parentId) {
      currentPath = urlPathname(msg.params.frame.url);
    }
    if (msg.method === "Page.navigatedWithinDocument") {
      currentPath = urlPathname(msg.params.url);
    }
    if (msg.method === "Network.requestWillBeSent") {
      const url = msg.params.request.url;
      requests.push(url);
      requestURLs.set(msg.params.requestId, url);
      if (url.includes("/v1/stream")) streamURLs.push(url);
    }
    if (msg.method === "Fetch.requestPaused") {
      if (msg.params.request.url === `${origin}/v1/runs` && session.holdRuns) {
        heldRuns.set(msg.params.requestId, msg.params.request);
      } else if (msg.params.request.url.includes("/v1/stream")) paused.set(msg.params.requestId, msg.params.requestId);
      else call("Fetch.continueRequest", {requestId: msg.params.requestId}).catch(() => {});
      return;
    }
    if (msg.method === "Network.responseReceived") {
      const response = msg.params.response;
      if (response.status >= 400) {
        errors.push({kind: "http", url: response.url, status: response.status, page: currentPath});
      }
    }
    if (msg.method === "Network.loadingFailed" && !msg.params.canceled) {
      errors.push({kind: "network", url: requestURLs.get(msg.params.requestId) || "",
        text: msg.params.errorText || "request failed", page: currentPath});
    }
    if (msg.method === "Network.requestWillBeSent" && /\.woff2(?:$|\?)/.test(msg.params.request.url)) {
      fontURLs.push(msg.params.request.url);
    }
    if (msg.method === "Runtime.exceptionThrown") {
      errors.push({kind: "exception", text: JSON.stringify(msg.params.exceptionDetails), page: currentPath});
    }
    if (msg.method === "Runtime.consoleAPICalled" && msg.params.type === "error") {
      const values = msg.params.args.map((a) => a.value || a.description || "");
      const text = values.join(" ");
      const url = values.find((value) => String(value).startsWith("http")) || "";
      errors.push({kind: "console", text, url, page: currentPath});
    }
    if (msg.method === "Log.entryAdded" && msg.params.entry.level === "error") {
      errors.push({kind: "log", text: msg.params.entry.text, url: msg.params.entry.url || "", page: currentPath});
    }
  });
  await call("Runtime.enable");
  await call("Log.enable");
  await call("Network.enable");
  await call("Page.enable");
  await call("Emulation.setDeviceMetricsOverride", {
    width, height, deviceScaleFactor: 1, mobile: width <= 640,
  });
  const session = {
    browser, browserCall, context, page, call, errors, requests, requestURLs, fontURLs, streamURLs, width, height,
    holdRuns:!!options.holdRuns, heldRuns,
    async evaluate(expression) {
      const result = await call("Runtime.evaluate", {
        expression, returnByValue: true, awaitPromise: true,
      });
      if (result.exceptionDetails) {
        if (process.env.CHIEF_E2E_DEBUG) console.error(expression);
        throw new Error(JSON.stringify(result.exceptionDetails));
      }
      return result.result ? result.result.value : undefined;
    },
    async navigate(pathname, wait = 2200) {
      const started = Date.now();
      await call("Page.navigate", {url: origin + pathname});
      let firstPaint = {loading: true, painted: false, elapsed: 2000};
      while (Date.now() - started <= 2000) {
        try {
          const reading = await this.evaluate(`(() => {
            ${browserDom}
            const rows = Array.from(document.querySelectorAll('[data-mockup-run], [data-run], .line, .msg, .kanban-card, .timeline-lane, .it, .row, .card, .lane'))
              .filter(visible).length;
            const text = document.body ? document.body.innerText : "";
            const loading = /Loading…|Loading\\.\\.\\.|Reading runs…/.test(text);
            const atTarget = location.origin === ${JSON.stringify(origin)}
              && location.pathname + location.search === ${JSON.stringify(pathname)};
            return {url: location.href, readyState: document.readyState, rows, loading,
              painted: atTarget && !loading && rows > 0};
          })()`);
          firstPaint = {...reading, elapsed: Date.now() - started};
          if (reading.painted) break;
        } catch (_) {}
        await sleep(50);
      }
      this.firstPaint = firstPaint;
      const remaining = wait - (Date.now() - started);
      if (remaining > 0) await sleep(remaining);
    },
    async reload(wait = 2200) {
      await call("Page.reload", {ignoreCache: true});
      await sleep(wait);
    },
    async pauseStream() {
      await call("Fetch.enable", {patterns: [{urlPattern: "*", requestStage: "Request"}]});
    },
    async releaseRunSnapshot() {
      this.holdRuns = false;
      for (const requestId of heldRuns.keys()) {
        await call("Fetch.continueRequest", {requestId}).catch(() => {});
      }
      heldRuns.clear();
    },
    async state() {
      return this.evaluate(`(async () => {
        ${browserDom}
        // Resolve font faces before capturing nodes that chiefd may replace.
        let fonts = [];
        if (document.fonts) {
          await Promise.allSettled([document.fonts.load("12px Inter"), document.fonts.load("12px Mono")]);
          await Promise.race([document.fonts.ready, new Promise((resolve) => setTimeout(resolve, 500))]);
          fonts = Array.from(document.fonts).map((f) => ({family:f.family,status:f.status}));
        }
        const all = (selector) => Array.from(document.querySelectorAll(selector));
        const first = (selector) => all(selector).find(visible) || null;
        const detail = first("#detail, .detail, .card2, .sheet, [role='dialog'][aria-label='Run detail']");
        const rail = first("body > aside, aside, .rail");
        const header = first("header, .ph-h");
        const output = first("#detail-output, .output, .log");
        const dialog = first("#run-ticket-backdrop, #run-ticket, .rt-dlg, .dlg, [role='dialog'][aria-label='Run a ticket'], [data-conf='run-ticket-dialog']");
        const candidates = (selector) => all(selector).map((n) => ({tag:n.tagName,className:n.className || "",hidden:n.hidden,
          rect:rect(n),text:(n.textContent || "").slice(0,100)}));
        const rect = (n) => n ? {left:n.getBoundingClientRect().left,top:n.getBoundingClientRect().top,
          right:n.getBoundingClientRect().right,bottom:n.getBoundingClientRect().bottom,
          width:n.getBoundingClientRect().width,height:n.getBoundingClientRect().height} : null;
        const toggle = rail && rail.querySelector('[data-mockup-action="rail-toggle"], [data-mockup-action="rail"], [data-mockup-action="sidebar"], #sidebar-toggle, [data-action="rail-toggle"], .foot svg, button[title*="sidebar"], button[title*="Collapse"], button[title*="Expand"]');
        const workspace = rail && rail.querySelector('.ws, .brand');
        const section = rail && rail.querySelector('.nav-sec, .sec');
        const foot = rail && rail.querySelector('.rail-foot, .foot');
        const nav = rail && rail.querySelector('nav');
        return {
          url: location.href,
          text: document.body ? document.body.innerText.slice(0, 4000) : "",
          loading: /Loading…|Loading\\.\\.\\.|Reading runs…/.test(document.body ? document.body.innerText : ""),
          detailOpen: !!detail || document.body.dataset.runDetail === "open",
          detail: rect(detail),
          detailCandidates: candidates("#detail, .detail, .card2, .sheet, [role='dialog'][aria-label='Run detail']"),
          detailText: detail ? detail.innerText.slice(0, 12000) : "",
          dialogCandidates: candidates("#run-ticket-backdrop, #run-ticket, .rt-dlg, .dlg, [role='dialog'][aria-label='Run a ticket'], [data-conf='run-ticket-dialog']"),
          railCandidates: candidates("body > aside, aside, .rail"),
          detailTab: detail ? detail.dataset.runTab || "" : "",
          overviewVisible: !!first("#run-pane-overview") || !!first(".tabs [data-tab='overview'].on"),
          activeTab: (first(".run-tab[aria-selected='true'], .tabs [data-tab].on, [role='tab'][aria-selected='true']") || {}).dataset ?
            (first(".run-tab[aria-selected='true'], .tabs [data-tab].on, [role='tab'][aria-selected='true']") || {}).dataset.runTab ||
            (first(".run-tab[aria-selected='true'], .tabs [data-tab].on, [role='tab'][aria-selected='true']") || {}).dataset.tab || "" : "",
          rail: rail ? {rect:rect(rail), state:document.body.dataset.rail || "",
            ariaExpanded:toggle ? toggle.getAttribute("aria-expanded") : null,
            stored:localStorage.getItem("chief.sidebar"), toggleVisible:toggle ? visible(toggle) : false,
            workspaceVisible:workspace ? visible(workspace) : false,
            navText:nav ? nav.innerText : "",
            labelFontSizes:nav ? Array.from(nav.querySelectorAll('a')).map((n) => getComputedStyle(n).fontSize) : [],
            sectionDisplay:section ? getComputedStyle(section).display : "missing",
            footVisible:foot ? visible(foot) : false,
            footText:foot ? foot.innerText : "", clipped:clippedText(rail)} : null,
          railAudit: rail ? (() => {
            const bounds = rail.getBoundingClientRect();
            const links = Array.from(rail.querySelectorAll("nav a, nav button")).filter(visible);
            const linkData = links.map((node) => {
              const r = node.getBoundingClientRect();
              const icon = node.querySelector("svg");
              const ir = icon ? icon.getBoundingClientRect() : null;
              const badge = node.querySelector("em.nav-count");
              const br = badge ? badge.getBoundingClientRect() : null;
              return {key:node.dataset.k || node.id || "", left:r.left, top:r.top,
                right:r.right, bottom:r.bottom, width:r.width, height:r.height,
                iconX:ir ? ir.left + ir.width / 2 : null,
                title:node.getAttribute("title") || "", aria:node.getAttribute("aria-label") || "",
                badge:badge ? {text:badge.textContent.trim(), visible:visible(badge),
                  position:getComputedStyle(badge).position,
                  left:br.left, top:br.top, right:br.right, bottom:br.bottom} : null};
            });
            const descendants = [rail, ...rail.querySelectorAll("*")].filter(visible);
            const escapes = descendants.filter((node) => {
              const r = node.getBoundingClientRect();
              return r.left < bounds.left - 1 || r.right > bounds.right + 1;
            }).map((node) => ({tag:node.tagName, className:node.className || "",
              left:node.getBoundingClientRect().left, right:node.getBoundingClientRect().right}));
            const labels = Array.from(rail.querySelectorAll(".nav-label, .nav-sec, .sec, .ws span, .ws i"))
              .filter(visible).map((node) => node.textContent.trim());
            const toggleNode = rail.querySelector('[data-mockup-action="rail-toggle"], #sidebar-toggle, [data-action="rail-toggle"], .foot svg');
            const tr = toggleNode ? toggleNode.getBoundingClientRect() : null;
            const brandMark = rail.querySelector(".ws b, .brand-glyph");
            return {scrollWidth:rail.scrollWidth, clientWidth:rail.clientWidth,
              scrollHeight:rail.scrollHeight, clientHeight:rail.clientHeight,
              escapes, labels, links:linkData,
              toggle:tr ? {x:tr.left + tr.width / 2, y:tr.top + tr.height / 2,
                visible:visible(toggleNode), aria:toggleNode.getAttribute("aria-expanded")} : null,
              brandMark:brandMark ? visible(brandMark) : false};
          })() : null,
          main: rect(first("main")),
          header: header ? {rect:rect(header),scrollWidth:header.scrollWidth,clientWidth:header.clientWidth,
            clipped:clippedText(header)} : null,
          dialogOpen: !!dialog,
          dark: !!(document.body.classList.contains("dark") || document.documentElement.classList.contains("dark")),
          theme: (() => {
            const s = getComputedStyle(document.body);
            return {app:s.getPropertyValue("--app").trim(), side:s.getPropertyValue("--side").trim(),
              text:s.getPropertyValue("--t1").trim(), background:s.backgroundColor, color:s.color};
          })(),
          horizontal: document.documentElement.scrollWidth > document.documentElement.clientWidth,
          scrollWidth: document.documentElement.scrollWidth,
          clientWidth: document.documentElement.clientWidth,
          fonts,
          output: output ? {rect:rect(output),scrollHeight:output.scrollHeight,clientHeight:output.clientHeight,
            overflowY:getComputedStyle(output).overflowY,scrollTop:output.scrollTop,text:output.innerText.slice(0,500)} : null,
          runIds: Array.from(new Set(all('[data-mockup-run], [data-run], [data-run-pick], a[href^="/runs/"]')
            .filter(visible).map((n) => {
              const match = (n.getAttribute("href") || "").match(/\\/runs\\/([^/?#]+)/);
              return n.dataset.mockupRun || n.dataset.run || n.dataset.runPick || (match && match[1]);
            }).filter(Boolean))),
        };
      })()`);
    },
    async click(selector) {
      const clicked = await this.evaluate(`(() => {
        ${browserDom}
        return clickSelector(${JSON.stringify(selector)});
      })()`);
      assert(clicked, `click target not visible: ${selector}`);
      await sleep(250);
    },
    async clickIfVisible(selector) {
      return this.evaluate(`(() => {
        ${browserDom}
        return clickSelector(${JSON.stringify(selector)});
      })()`);
    },
    async clickText(selector, pattern, flags = "i") {
      const clicked = await this.evaluate(`(() => {
        ${browserDom}
        const re = new RegExp(${JSON.stringify(pattern)}, ${JSON.stringify(flags)});
        const n = Array.from(document.querySelectorAll(${JSON.stringify(selector)}))
          .find((x) => visible(x) && re.test(x.textContent || x.getAttribute("aria-label") || ""));
        return clickNode(n);
      })()`);
      await sleep(250);
      return clicked;
    },
    async openRunTicket() {
      const opened = await this.clickText('button, [role="button"], [data-mockup-action="ticket"]', "Run a ticket");
      await sleep(350);
      return opened;
    },
    async scrollOutput() {
      return this.evaluate(`(() => {
        ${browserDom}
        const n = findVisible('#detail-output, .output, .log');
        if (!n) return false;
        n.scrollTop = n.scrollHeight;
        return n.scrollTop > 0;
      })()`);
    },
    async assertPaint(name) {
      const shot = await call("Page.captureScreenshot", {format:"png", captureBeyondViewport:false});
      const buffer = Buffer.from(shot.data, "base64");
      const image = decodePng(buffer);
      assert(image.width === this.width && image.height === this.height,
        `${name} paint frame is ${image.width}x${image.height}, want ${this.width}x${this.height}`);
      fs.writeFileSync(path.join(artifactDir, `paint-${name.replace(/[^A-Za-z0-9_.-]/g, "_")}.png`), buffer);
      const color = (x, y) => {
        const at = (y * image.width + x) * image.bpp;
        return `${image.pixels[at]},${image.pixels[at + 1]},${image.pixels[at + 2]}`;
      };
      const counts = new Map();
      const stepX = Math.max(1, Math.floor(image.width / 40));
      const stepY = Math.max(1, Math.floor(image.height / 40));
      for (let y = 0; y < image.height; y += stepY) {
        for (let x = 0; x < image.width; x += stepX) {
          const value = color(x, y);
          counts.set(value, (counts.get(value) || 0) + 1);
        }
      }
      const background = Array.from(counts.entries()).sort((a, b) => b[1] - a[1])[0][0];
      let rightEdge = 0;
      let bottomEdge = 0;
      for (let y = 0; y < image.height; y += 3) {
        if (color(image.width - 1, y) !== background) rightEdge += 1;
      }
      for (let x = 0; x < image.width; x += 3) {
        if (color(x, image.height - 1) !== background) bottomEdge += 1;
      }
      assert(counts.size > 1, `${name} paint is a blank frame`);
      assert(rightEdge > 0, `${name} paint has a blank/cut right edge`);
      assert(bottomEdge > 0, `${name} paint has a blank/cut bottom edge`);
    },
    async clickVisible(selector) {
      const point = await this.evaluate(`(() => {
        ${browserDom}
        const n = findVisible(${JSON.stringify(selector)});
        if (!n) return null;
        const r = n.getBoundingClientRect();
        return {x:r.left + r.width / 2, y:r.top + r.height / 2};
      })()`);
      if (!point) return false;
      await call("Input.dispatchMouseEvent", {type:"mousePressed", ...point, button:"left", clickCount:1});
      await call("Input.dispatchMouseEvent", {type:"mouseReleased", ...point, button:"left", clickCount:1});
      await sleep(350);
      return true;
    },
    async clickRun(id, ticket, mode = "list") {
      if (mode === "needs") {
        const selected = await this.evaluate(`(() => {
          ${browserDom}
          const n = Array.from(document.querySelectorAll('[data-mockup-run]'))
            .find((x) => visible(x) && x.dataset.mockupRun === ${JSON.stringify(id)});
          return clickNode(n);
        })()`);
        assert(selected, `no Needs-you row for ${id}`);
        await sleep(500);
        const opened = await this.evaluate(`(() => {
          ${browserDom}
          const n = Array.from(document.querySelectorAll('[data-mockup-action="open-run"], [data-mockup-action="open"], [data-mockup-action="action"][data-mockup-value="open"], #decision-open-run, a[href^="/runs/"]'))
            .find((x) => visible(x) &&
              (x.dataset.mockupRun === ${JSON.stringify(id)} ||
               (x.getAttribute("href") || "").includes("/runs/${id}") ||
               /Open run|Open the run page/i.test(x.textContent || "")));
          return clickNode(n);
        })()`);
        assert(opened, `no Needs-you Open run action for ${id}`);
        await sleep(1800);
        return;
      }
      const clicked = await this.evaluate(`(() => {
        ${browserDom}
        const id = ${JSON.stringify(id)}, ticket = ${JSON.stringify(ticket)};
        const exact = Array.from(document.querySelectorAll('[data-run-pick], [data-run], [data-mockup-run], a[href]'))
          .find((n) => visible(n) && (n.dataset.runPick === id || n.dataset.run === id || n.dataset.mockupRun === id ||
            (n.getAttribute('href') || '').includes('/runs/' + id)));
        if (exact) {
          clickNode(exact);
          return 'exact';
        }
        const candidates = Array.from(document.querySelectorAll('.row, .kanban-card, .it, .timeline-lane, [data-run-pick]'))
          .filter(visible).filter((n) => n.textContent.includes(id) || n.textContent.includes(ticket));
        if (candidates.length) {
          clickNode(candidates[candidates.length - 1]);
          return 'row';
        }
        const open = Array.from(document.querySelectorAll('#decision-open-run, a, button'))
          .find((n) => visible(n) && /Open run|Open the run page/i.test(n.textContent));
        if (open) {
          clickNode(open);
          return 'open';
        }
        return '';
      })()`);
      assert(clicked, `no ${mode} opener for ${id}/${ticket}`);
      await sleep(1800);
    },
    async keyEscape() {
      await call("Input.dispatchKeyEvent", {type:"keyDown", key:"Escape", code:"Escape", windowsVirtualKeyCode:27});
      await call("Input.dispatchKeyEvent", {type:"keyUp", key:"Escape", code:"Escape", windowsVirtualKeyCode:27});
      await sleep(500);
    },
    async outsideClick() {
      const point = await this.evaluate(`(() => {
        ${browserDom}
        const d = findVisible('#detail, .detail, .card2, .sheet, [role="dialog"][aria-label="Run detail"]');
        if (!d) return null; const r=d.getBoundingClientRect();
        let x=r.left-12, y=Math.max(2, r.top+20);
        if (x<2) { x=r.right+12; y=Math.max(2, r.top+20); }
        if (x>innerWidth-2) { x=Math.max(2,r.left-12); y=Math.max(2,r.bottom+12); }
        return {x:Math.max(1,Math.min(innerWidth-1,x)),y:Math.max(1,Math.min(innerHeight-1,y))};
      })()`);
      assert(point, "run detail has no outside point");
      await call("Input.dispatchMouseEvent", {type:"mousePressed", x:point.x, y:point.y, button:"left", clickCount:1});
      await call("Input.dispatchMouseEvent", {type:"mouseReleased", x:point.x, y:point.y, button:"left", clickCount:1});
      await sleep(600);
    },
    async capture(name, error, state) {
      const base = path.join(artifactDir, name.replace(/[^A-Za-z0-9_.-]/g, "_"));
      try {
        const shot = await call("Page.captureScreenshot", {format:"png", captureBeyondViewport:false});
        fs.writeFileSync(`${base}.png`, Buffer.from(shot.data, "base64"));
      } catch (captureError) {
        fs.writeFileSync(`${base}.capture-error.txt`, String(captureError));
      }
      fs.writeFileSync(`${base}.console.json`, JSON.stringify({error:String(error),state,firstPaint:this.firstPaint,httpAndScriptErrors:this.errors,fontURLs:this.fontURLs,streamURLs:this.streamURLs}, null, 2));
    },
    async dispose() {
      await this.releaseRunSnapshot();
      for (const requestId of paused.keys()) {
        try { await call("Fetch.failRequest", {requestId, errorReason:"Aborted"}); } catch (_) {}
      }
      paused.clear();
      try { await browserCall("Target.closeTarget", {targetId:target.targetId}); } catch (_) {}
      try { await browserCall("Target.disposeBrowserContext", {browserContextId:context.browserContextId}); } catch (_) {}
      try { page.close(); } catch (_) {}
      try { browser.close(); } catch (_) {}
    },
  };
  if (pauseStream) await session.pauseStream();
  return session;
}

function hardFailures(session, state) {
  const errors = session.errors;
  const failures = errors.map((e) => `${e.kind}${e.page ? ` on ${e.page}` : ""}: ${e.url || ""} ${e.status || ""} ${e.text || ""}`);
  if (state && state.loading) failures.push("Loading…/Reading runs… remains visible after 2 s");
  if (session.firstPaint && (!session.firstPaint.painted || session.firstPaint.loading)) {
    failures.push(`first paint did not paint rows within 2 s: ${JSON.stringify(session.firstPaint)}`);
  }
  const uncursoredStreams = session.streamURLs.filter((url) => !/[?&]after=[1-9][0-9]*/.test(url));
  if (uncursoredStreams.length) {
    failures.push(`journal stream opened without the snapshot cursor: ${uncursoredStreams.join(", ")}`);
  }
  if (state) {
    if (!state.fonts.length) failures.push("no declared @font-face faces were readable");
    const badFonts = state.fonts.filter((f) => f.status !== "loaded");
    if (badFonts.length) failures.push(`font faces not loaded: ${JSON.stringify(badFonts)}`);
  }
  const badFontURLs = session.fontURLs.filter((url) => !url.startsWith(`${origin}/static/fonts/`));
  if (badFontURLs.length) failures.push(`font requests outside /static/fonts/: ${badFontURLs.join(", ")}`);
  return failures;
}

async function waitFor(session, predicate, timeout = 6000) {
  const end = Date.now() + timeout;
  let last;
  while (Date.now() < end) {
    try {
      last = await session.state();
      if (predicate(last)) return last;
    } catch (error) {
      last = {error:String(error)};
    }
    await sleep(150);
  }
  throw new Error(`state deadline exceeded; last=${JSON.stringify(last)}`);
}

async function runCase(name, fn, options = {}) {
  if (only && !name.includes(only)) return;
  let session;
  let state;
  try {
    session = await makePage(options.width || 1440, options.height || 900, options.pauseStream !== false, options);
    if (options.path) await session.navigate(options.path, options.wait || 2200);
    await fn(session);
    // Let the final navigation's responses reach the CDP listeners before
    // deciding that the case had no failed requests.
    await sleep(250);
    state = await session.state();
    const hard = hardFailures(session, state);
    if (hard.length) {
      const error = new Error(hard.join(" | "));
      error.hardFailures = true;
      throw error;
    }
    results.push({name, status:"PASS"});
    console.log(`PASS ${name}`);
  } catch (error) {
    try { state = state || (session ? await session.state() : null); } catch (_) {}
    const entry = knownFail.get(name);
    const message = String(error && error.message ? error.message : error);
    const failureParts = error && error.hardFailures ? message.split(" | ") : [message];
    let collectionFailed = false;
    if (entry && !(error && error.hardFailures)) {
      try {
        const collected = hardFailures(session, state);
        for (const failure of collected) failureParts.push(...String(failure).split(" | "));
      } catch (_) {
        collectionFailed = true;
      }
    }
    const matcher = entry ? new RegExp(entry.match) : null;
    const status = matcher && !collectionFailed && failureParts.every((part) => matcher.test(part)) ? "KNOWN-FAIL CDT-959" : "FAIL";
    results.push({name, status, error:String(error && error.stack ? error.stack : error)});
    console.log(`${status} ${name}: ${message}`);
    if (session) await session.capture(name, error, state);
  } finally {
    if (session) await session.dispose();
  }
}

async function smoke(pathname) {
  const name = `smoke-${pathname.replace(/[^A-Za-z0-9]/g, "-")}`;
  await runCase(name, async (session) => {
    const state = await session.state();
    assert(!state.loading, `loading placeholder on ${pathname}`);
    if (pathname.startsWith("/runs")) {
      assert(state.runIds.length > 0, `no API runs painted on ${pathname}`);
      assert(state.text.includes("CDT-960"), `fixture ticket missing on ${pathname}`);
    }
    if (pathname === "/needs") assert(state.text.includes("CDT-960-HALT"), "halt fixture missing on Needs you");
    if (pathname === "/today") assert(state.text.includes("CDT-960"), "fixture ticket missing on Today");
  }, {path:pathname, pauseStream:false});
}

async function openFrom(pathname, mode) {
  await runCase(`open-${mode}`, async (session) => {
    const id = mode === "needs" ? haltID : runID;
    const ticket = mode === "needs" ? haltTicket : runTicket;
    await session.navigate(pathname);
    await session.clickRun(id, ticket, mode);
    const state = await waitFor(session, (s) => s.detailOpen && s.text.includes(ticket));
    assert(state.detailOpen, `detail did not open from ${mode}`);
  });
}

async function closeCase(name, action) {
  await runCase(name, async (session) => {
    await session.navigate("/runs?view=list");
    await session.clickRun(runID, runTicket, "list");
    await waitFor(session, (s) => s.detailOpen);
    await action(session);
    const state = await waitFor(session, (s) => !s.detailOpen);
    assert(!state.detailOpen, `${name} left the detail open`);
  });
}

async function main() {
  for (const pathname of pages) await smoke(pathname);

  for (const pathname of ["/today", "/runs?view=list"]) {
    await runCase(`first-paint-stream-replay-${pathname.replace(/[^A-Za-z0-9]/g, "-")}`, async (session) => {
      const state = await session.state();
      assert(!state.loading, `Loading… remains visible after stream replay on ${pathname}`);
    }, {path: pathname, pauseStream: false});
  }

  await runCase("api-runs-visible", async (session) => {
    const api = await fetchJSON(`${origin}/v1/runs`);
    const iconResponse = await fetch(`${origin}/favicon.ico`);
    const iconBytes = Buffer.from(await iconResponse.arrayBuffer());
    assert(iconResponse.status === 200, `GET /favicon.ico = ${iconResponse.status}, want 200`);
    assert(iconBytes.subarray(0, 4).equals(Buffer.from([0, 0, 1, 0]))
      && iconBytes.includes(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])),
    "GET /favicon.ico did not return PNG-in-ICO bytes");
    for (const pathname of ["/runs?view=list", "/runs?view=board", "/runs?view=timeline", "/today", "/needs"]) {
      await session.navigate(pathname);
      if (pathname.startsWith("/runs")) await session.click("#runs-filter-all, [data-filter='all']").catch(() => {});
      const state = await session.state();
      const expected = pathname.startsWith("/runs") ? api.runs
        : pathname === "/today" ? api.runs.filter((r) => r.needs_operator === true || r.shipped === true)
          : api.runs.filter((r) => r.needs_operator === true);
      const missing = expected.filter((r) => !state.runIds.includes(r.run_id));
      assert(missing.length === 0, `API runs missing from ${pathname}: ${missing.map((r) => r.run_id).join(", ")}`);
    }
    assert(!session.errors.some((e) => urlPathname(e.url) === "/favicon.ico" || /favicon\.ico/.test(String(e.text || ""))),
      `favicon error in resource checks: ${JSON.stringify(session.errors)}`);
  }, {path:"/runs?view=list", pauseStream:false});

  await runCase("today-runs-counts-match-api", async (session) => {
    const readCounts = () => session.evaluate(`(() => {
      ${browserDom}
      const number = (node) => node && /^\\d+$/.test(node.textContent.trim())
        ? Number(node.textContent.trim()) : null;
      const header = findVisible("main > header");
      const tiles = Array.from(document.querySelectorAll(".count")).filter(visible)
        .map((node) => number(node.querySelector("b")));
      return {
        railNeeds:number(document.querySelector("aside nav a[data-k='needs'] em")),
        railRuns:number(document.querySelector("aside nav a[data-k='runs'] em")),
        headerHalts:number(header && header.querySelector(".acts a[href='/needs'] em")),
        headerRuns:header && header.querySelector(":scope > .t3")
          ? header.querySelector(":scope > .t3").textContent.trim() : null,
        tiles,
        rows:Array.from(document.querySelectorAll(".row")).filter(visible).length,
        cards:Array.from(document.querySelectorAll(".card")).filter(visible).length
      };
    })()`);
    const today = await readCounts();
    const api = await fetchJSON(`${origin}/v1/runs`);
    const expected = await session.evaluate(`(() => {
      const rows = ${JSON.stringify(api.runs)};
      const folded = ticketRows(rows);
      return {all:folded.length,
        needs:folded.filter((r) => runGroupKey(r) === "needs-you").length,
        active:folded.filter((r) => isActiveRow(r)).length};
    })()`);
    assert(today.railNeeds === expected.needs,
      `Today sidebar Needs you ${today.railNeeds}, API ${expected.needs}`);
    assert(today.railRuns === expected.active,
      `Today sidebar Runs ${today.railRuns}, API active ${expected.active}`);
    assert(today.headerHalts === expected.needs,
      `Today header open halts ${today.headerHalts}, API ${expected.needs}`);
    assert(today.tiles[0] === expected.all,
      `Today all-runs tile ${today.tiles[0]}, API ${expected.all}`);
    assert(today.tiles[1] === expected.needs,
      `Today open-halts tile ${today.tiles[1]}, API ${expected.needs}`);

    await session.releaseRunSnapshot();
    await session.navigate("/runs?view=list");
    const list = await readCounts();
    assert(list.railNeeds === expected.needs && list.railRuns === expected.active,
      `Runs sidebar counts ${list.railNeeds}/${list.railRuns}, API ${expected.needs}/${expected.active}`);
    assert(list.headerRuns === `All · ${expected.all} runs`,
      `Runs header ${list.headerRuns}, API ${expected.all}`);
    assert(list.rows === expected.all, `Runs rows ${list.rows}, API ${expected.all}`);

    await session.navigate("/runs?view=board");
    const board = await readCounts();
    assert(board.cards === expected.all, `Board cards ${board.cards}, API ${expected.all}`);
  }, {path:"/today", pauseStream:true, holdRuns:true});

  await runJourneys({runCase, openFrom, closeCase, waitFor, pages, runID, runTicket, haltID, sleep, assert, emitRunEvent, origin, fetchJSON, hardFailures});

  // Cold Loading proof is complete; size cases evaluate geometry against a
  // warm fixture snapshot rather than a transient cold-cache read.
  await fetchJSON(`${origin}/v1/runs`);
  for (const width of [1024, 1180, 1280, 1440, 1920, 390]) {
    await runCase(`size-${width}`, async (session) => {
      for (const pathname of pages) {
        await session.navigate(pathname);
        const state = await session.state();
        assert(!state.horizontal, `${pathname} has horizontal scroll at ${width}: ${state.scrollWidth}/${state.clientWidth}`);
        assert(!state.loading, `${pathname} remains loading at ${width}`);
        if (state.header) {
          assert(state.header.rect.left >= -1 && state.header.rect.right <= width + 1,
            `${pathname} header is clipped at ${width}: ${JSON.stringify(state.header.rect)}`);
          assert(state.header.clipped.length === 0,
            `${pathname} header text is clipped at ${width}: ${JSON.stringify(state.header.clipped)}`);
        }
        if (state.rail) {
          assert(state.rail.rect.left >= -1 && state.rail.rect.right <= width + 1,
            `${pathname} Rail is clipped at ${width}: ${JSON.stringify(state.rail.rect)}`);
          assert(state.rail.clipped.length === 0,
            `${pathname} Rail text is clipped at ${width}: ${JSON.stringify(state.rail.clipped)}`);
        }
        if (width === 390) await session.assertPaint(pathname.replace(/[^A-Za-z0-9]/g, "-"));
        if (width >= 1024) {
          assert(state.rail && state.rail.rect.width > 150 && state.rail.toggleVisible
            && state.rail.workspaceVisible && state.rail.navText.includes("Needs you"),
            `${pathname} desktop Rail is not expanded at ${width}: ${JSON.stringify(state.rail)}`);
          assert(state.rail.ariaExpanded === "true",
            `${pathname} sidebar toggle does not expose aria-expanded=true at ${width}: ${JSON.stringify(state.rail)}`);
        }
      }
    }, {width, height:width === 390 ? 844 : 900, pauseStream:false});
  }

  fs.writeFileSync(path.join(artifactDir, "results.json"), JSON.stringify(results, null, 2));
  const failures = results.filter((r) => r.status === "FAIL").length;
  const known = results.filter((r) => r.status === "KNOWN-FAIL CDT-959").length;
  console.log(`CDT-960 driver: ${results.length - failures - known} pass, ${failures} fail, ${known} known-fail CDT-959`);
  clearTimeout(deadline);
  process.exit(failures ? 1 : 0);
}

main().catch((error) => {
  console.error(error && error.stack ? error.stack : String(error));
  try { fs.writeFileSync(path.join(artifactDir, "results.json"), JSON.stringify(results, null, 2)); } catch (_) {}
  clearTimeout(deadline);
  process.exit(2);
});
