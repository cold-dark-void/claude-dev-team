// Shared Node DevTools-protocol bootstrap for the served Chief browser lanes.
"use strict";

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export const visibleHelper = "const visible = (n) => { if (!n || n.hidden) return false; const r = n.getBoundingClientRect(); const s = getComputedStyle(n); return r.width > 0 && r.height > 0 && s.display !== \"none\" && s.visibility !== \"hidden\"; };";

export const geometryHelper = "const box = (n) => { if (!n) return null; const r = n.getBoundingClientRect(); return {x:r.x, y:r.y, w:r.width, h:r.height, right:r.right, bottom:r.bottom, clientHeight:n.clientHeight, scrollHeight:n.scrollHeight, overflowY:getComputedStyle(n).overflowY, flexGrow:getComputedStyle(n).flexGrow}; }; const fillTranscript = (log, prefix) => { log.hidden = false; log.replaceChildren(...Array.from({length: 240}, (_, i) => { const row = document.createElement(\"div\"); row.textContent = prefix + \"${i} \" + \"x\".repeat(80); return row; })); log.scrollTop = 0; }; const measureGeometry = (card, log, overview) => { const cols = overview ? card && card.querySelector(\".cols\") : null; const left = cols && cols.firstElementChild; const reading = {viewport: {w: innerWidth, h: innerHeight}, overlay: box(card), log: box(log), sidebar: box(document.querySelector(\"aside\"))}; if (overview) { reading.left = box(left); reading.cols = box(cols); } return reading; }; const scrollLog = (log) => { if (!log) return null; log.scrollTop = 120; return {scrollTop: log.scrollTop, clientHeight: log.clientHeight, scrollHeight: log.scrollHeight}; };";

export async function fetchJSON(url) {
  const response = await fetch(url, {signal: AbortSignal.timeout(5000)});
  if (!response.ok) throw new Error(`${url}: ${response.status}`);
  return response.json();
}

export async function connect(url) {
  const ws = new WebSocket(url);
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(`WebSocket open deadline: ${url}`)), 5000);
    ws.addEventListener("open", () => { clearTimeout(timer); resolve(); }, {once: true});
    ws.addEventListener("error", () => { clearTimeout(timer); reject(new Error(`WebSocket failed: ${url}`)); }, {once: true});
  });
  return ws;
}

export function client(ws, timeoutMs = 10000) {
  let nextID = 1;
  const pending = new Map();
  ws.addEventListener("message", (event) => {
    const msg = JSON.parse(event.data);
    if (!msg.id) return;
    const waiter = pending.get(msg.id);
    if (!waiter) return;
    pending.delete(msg.id);
    clearTimeout(waiter.timer);
    if (msg.error) waiter.reject(new Error(JSON.stringify(msg.error)));
    else waiter.resolve(msg.result);
  });
  return (method, params = {}) => new Promise((resolve, reject) => {
    const id = nextID++;
    const timer = setTimeout(() => {
      pending.delete(id);
      reject(new Error(`CDP deadline: ${method}`));
    }, timeoutMs);
    pending.set(id, {resolve, reject, timer});
    ws.send(JSON.stringify({id, method, params}));
  });
}

export async function createPage(debugPort, options = {}) {
  const timeoutMs = options.timeoutMs || 10000;
  const missingTargetMessage = options.missingTargetMessage || "isolated Chromium target did not appear";
  const browserInfo = await fetchJSON(`http://127.0.0.1:${debugPort}/json/version`);
  const browser = await connect(browserInfo.webSocketDebuggerUrl);
  const browserCall = client(browser, timeoutMs);
  const context = await browserCall("Target.createBrowserContext");
  const target = await browserCall("Target.createTarget", {
    url: "about:blank", browserContextId: context.browserContextId,
  });
  let pageTarget;
  for (let i = 0; i < 50; i += 1) {
    const targets = await fetchJSON(`http://127.0.0.1:${debugPort}/json/list`);
    pageTarget = targets.find((entry) => entry.id === target.targetId);
    if (pageTarget) break;
    await sleep(100);
  }
  if (!pageTarget) throw new Error(missingTargetMessage);
  const page = await connect(pageTarget.webSocketDebuggerUrl);
  const call = client(page, timeoutMs);
  return {browser, browserCall, context, target, pageTarget, page, call};
}
