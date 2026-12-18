// CDT-763-F2 geometry driver (the SPEC-048 M2 pattern; T10 retarget): the
// driver measures the shared chief-linear rail's own pinned rows, re-derived
// from a measured run of the new rail, in both states through the page's own
// #sidebar-toggle, and writes one <pre id="conf-geometry"> — a single JSON
// object whose rows are state/token/expected/actual/verdict. The rows are
// the CDT-763 AC reflow's mechanical proof: no horizontal scroll, no painted
// box under the rail, the bottom-anchored content inside the viewport, the
// rail at its own width per state, and no rail at phone width. No reference
// comparison.
(() => {
  "use strict";

  const conf = window.__conf || {};

  // One element, one line: chromium serializes an appended <pre> alone.
  function el(id, text) {
    let node = document.getElementById(id);
    if (!node) {
      node = document.createElement("pre");
      node.id = id;
      document.body.appendChild(node);
    }
    node.textContent = text;
  }

  // A harness fault, never a skip: the same channel the stream stub writes.
  function fail(text) {
    const seen = document.getElementById("conformance-error");
    const line = seen && seen.textContent ? seen.textContent + "; " + text : text;
    el("conformance-error", line);
  }

  async function drain(turns) {
    for (let i = 0; i < turns; i += 1) await Promise.resolve();
  }

  // measure.js settles the page's own state before it writes its rows; the
  // geometry reads the page at that settled state.
  function whenSettled() {
    return new Promise((resolve) => {
      if (document.body.dataset.confDone) {
        resolve();
        return;
      }
      const obs = new MutationObserver(() => {
        if (document.body.dataset.confDone) {
          obs.disconnect();
          resolve();
        }
      });
      obs.observe(document.body,
        { attributes: true, attributeFilter: ["data-conf-done"] });
    });
  }

  const rows = [];
  // QA r3 F7: every row names its screen, so a FAIL is attributable.
  function row(screen, state, token, expected, actual, pass) {
    rows.push({ screen: screen, state: state, token: token,
      expected: String(expected), actual: String(actual),
      verdict: pass ? "PASS" : "FAIL" });
  }

  // The harness's own <pre> channels (the measurement JSON the page's driver
  // writes) carry long unbroken lines whose boxes would land in the page's
  // scrollWidth; they are the lane's output, never the page's content, so
  // they fold before the geometry reads the page.
  function foldHarnessPres() {
    for (const id of ["conf-rows", "conformance-error"]) {
      const node = document.getElementById(id);
      if (!node) continue;
      node.style.maxWidth = "100vw";
      node.style.whiteSpace = "pre-wrap";
      node.style.overflowWrap = "anywhere";
    }
  }

  function desc(node) {
    let s = node.tagName.toLowerCase();
    if (node.id) s += "#" + node.id;
    if (node.className && typeof node.className === "string") {
      const cls = node.className.trim();
      if (cls) s += "." + cls.split(/\s+/).join(".");
    }
    return s;
  }

  // The active-view predicate measure.js uses: a zero box or a folded one is
  // outside the state the screen names; a fixed container is its exception.
  function visible(node) {
    const r = node.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return null;
    if (node.offsetParent === null && getComputedStyle(node).position !== "fixed") {
      return null;
    }
    return r;
  }

  // Painted boxes only: a box the rail would cover carries its own
  // background, a border, or direct text. Transparent wrappers that only
  // carry positioned children — the board's view-root section spans the rail
  // by the shipped design (CDT-715-C5) and paints nothing over it.
  function painted(node) {
    const cs = getComputedStyle(node);
    if (cs.backgroundColor &&
        !/rgba\(\s*0,\s*0,\s*0,\s*0\)/.test(cs.backgroundColor)) return true;
    if (parseFloat(cs.borderTopWidth) > 0 || parseFloat(cs.borderRightWidth) > 0 ||
        parseFloat(cs.borderBottomWidth) > 0 || parseFloat(cs.borderLeftWidth) > 0) {
      return true;
    }
    for (const n of node.childNodes) {
      if (n.nodeType === 3 && n.textContent.trim()) return true;
    }
    return false;
  }

  // CDT-763-F4 (ruling L9/T13, driver item G6 "one action order on every
  // surface"): the gate's admitted verbs read resume → retry → stop, so the
  // destructive verb is last and wears the ghost. A surface's fixed extra slot
  // (the chat card's "Show session output") is not a gate verb: it rides the
  // row before the stop verb and never after it. The class law per verb is each
  // surface's own, so this reads the order, the ghost, and the slot alone.
  const G6_VERBS = ["resume", "retry", "stop"];

  function g6Verbs(nodes, slotWords) {
    const words = [];
    const faults = [];
    let last = -1;
    let stopAt = -1;
    nodes.forEach((n, i) => {
      const verb = n.dataset.verb || "";
      const word = n.textContent.trim();
      words.push(word + "[" + n.className.replace(/\s*b\s+/, "b ") + "]");
      if (verb) {
        const at = G6_VERBS.indexOf(verb);
        if (at < 0) { faults.push(word + " names no gate verb"); return; }
        if (at < last) faults.push(word + " is out of the verb order");
        last = at;
        if (verb === "stop") {
          stopAt = i;
          if (!n.classList.contains("g")) faults.push("the stop verb wears no ghost");
        }
        return;
      }
      if (slotWords.indexOf(word) < 0) faults.push(word + " is a verb no gate names");
      if (stopAt >= 0 && i > stopAt) faults.push(word + " sits after the stop verb");
    });
    const gate = nodes.filter((n) => n.dataset.verb);
    if (gate.length > 1 && gate[0].dataset.verb === "stop") {
      faults.push("the stop verb leads the row");
    }
    // Resume leads whenever the gate admits it (the order tuple's head, L9).
    if (gate.length > 1 && gate.some((n) => n.dataset.verb === "resume") &&
      gate[0].dataset.verb !== "resume") {
      faults.push("the row leads without the resume verb it carries");
    }
    return { words: words.join(" "), faults: faults };
  }

  // CDT-763-C12: a box paints only inside its clip. An ancestor with a
  // hidden/clip overflow cuts the paint at its own edge — the Kanban card's
  // animated progress stripe rides `overflow: hidden` on the track, so its
  // transformed rect leaves the track while its paint never does. The
  // paintable box is the rect clipped to the compound clip; a box clipped
  // empty paints nothing and carries no overlap.
  function intersectRects(a, b) {
    const left = Math.max(a.left, b.left);
    const right = Math.min(a.right, b.right);
    const top = Math.max(a.top, b.top);
    const bottom = Math.min(a.bottom, b.bottom);
    return { left: left, right: right, top: top, bottom: bottom,
      width: right - left, height: bottom - top };
  }

  function paintClip(node) {
    // A scroll container (overflow auto|scroll on either axis computes the
    // other away from visible) clips its content's paint the same way a
    // hidden box does — the phone's run list scrolls above the pinned verb,
    // and a card past its box paints nothing below it (C12 F1).
    let clip = null;
    for (let n = node.parentElement; n && n !== document.body; n = n.parentElement) {
      const cs = getComputedStyle(n);
      if (cs.overflowX !== "visible" || cs.overflowY !== "visible") {
        const r = intersectRects(clip || { left: -Infinity, right: Infinity,
          top: -Infinity, bottom: Infinity }, n.getBoundingClientRect());
        clip = r;
      }
    }
    return clip;
  }

  function overlapsRail(r, rail) {
    return r.left < rail.right - 0.5 && r.right > rail.left + 0.5 &&
      r.top < rail.bottom - 0.5 && r.bottom > rail.top + 0.5;
  }

  // CDT-763-C12 (R3): the overlap predicate generalized off the rail — two
  // painted boxes that intersect while neither contains the other. One row
  // fires per offending pair, so a pile-up reports every pair, not one line.
  function boxesIntersect(a, b) {
    return a.left < b.right - 0.5 && a.right > b.left + 0.5 &&
      a.top < b.bottom - 0.5 && a.bottom > b.top + 0.5;
  }

  function contains(outer, inner) {
    return outer.left <= inner.left + 0.5 && outer.right >= inner.right - 0.5 &&
      outer.top <= inner.top + 0.5 && outer.bottom >= inner.bottom - 0.5;
  }

  // CDT-763-C12 (R3): every pair of painted boxes that intersect while
  // neither contains the other is one row — the mockups draw no such pair,
  // and an overlap the box census cannot see is exactly the blind spot this
  // gate closes. Containment is not overlap, and the shared DOM's view-root
  // wrapper layers are the sanctioned exemption (CDT-715-C5). Two more
  // sanctioned shapes: a box clipped empty paints nothing (paintClip), and
  // the Timeline lane's halt and decision marks ride the bar — the page's
  // own reading chrome CDT-753-C6 AC2 sanctions and C7's board-exact scope
  // retires (the boards draw the lanes bare).
  function overlapRows(screen, state) {
    const boxes = [];
    document.querySelectorAll("main *").forEach((node) => {
      const r = visible(node);
      if (!r || !painted(node)) return;
      const clip = paintClip(node);
      const pr = clip
        ? intersectRects(r, clip)
        : r;
      if (pr.width <= 0 || pr.height <= 0) return;
      boxes.push({ node: node, r: pr });
    });
    for (let i = 0; i < boxes.length; i += 1) {
      for (let j = i + 1; j < boxes.length; j += 1) {
        const a = boxes[i];
        const b = boxes[j];
        if (a.node.contains(b.node) || b.node.contains(a.node)) continue;
        if (a.node.matches('[data-conf="view-root"]') ||
            b.node.matches('[data-conf="view-root"]')) continue;
        // CDT-763-C7 ruling G4: the lane-mark same-track exemption is gone.
        // The lane marks retired with it — the board's lane draws the bar
        // only — so no shipped pair needs it, and the gate keeps its teeth.
        if (boxesIntersect(a.r, b.r)) {
          row(screen, state, "overlap",
            "no painted box crosses a non-ancestor sibling",
            desc(a.node) + " × " + desc(b.node), false);
        }
      }
    }
  }

  // CDT-763-F4 (ruling T16): the painted plot is the track, measured in pixels.
  // The rows run on the served page, so they ride every frame the lane measures
  // — the 1280/1024 desktop frames and the phone's true 390 px frame.
  function timelinePlotRows(screen, state) {
    const lanes = Array.from(document.querySelectorAll(".timeline-lane"));
    // CDT-763-F5 (driver item Timeline): the plot's right inset. The painted
    // plot ends 24 px inside the viewport's right edge, so the artboard's
    // right margin is the page's, not the harness's.
    const INSET = 24;
    // The states whose bar is open-ended: its end is now, so it ends on the
    // now line (app.js WORKING_STATES, read from the bar's own data-state).
    const OPEN_STATES = ["running", "claimed"];
    const clientW = document.documentElement.clientWidth;
    // The bar's box is its measured percentages: left clamps into 0..100 and
    // the width into the room the left leaves, so the painted box stays on
    // the track. A strip padded 8 px floors at its own padding and hangs
    // past the edge — the row reads the box, so it catches both.
    const strips = lanes.map((l) => l.querySelector(".timeline-strip")).filter(Boolean);
    let worstLeft = 0;
    let worstRight = 0;
    let worstEdge = 0;
    strips.forEach((s) => {
      const sr = s.getBoundingClientRect();
      const tk = s.closest(".timeline-track").getBoundingClientRect();
      worstLeft = Math.max(worstLeft, tk.left - sr.left);
      worstRight = Math.max(worstRight, sr.right - tk.right);
      worstEdge = Math.max(worstEdge, sr.right - (clientW - INSET));
    });
    row(screen, state, "timeline-bar-inside-the-track",
      "every bar box inside its own track, in pixels, and inside the 24 px right inset",
      strips.length + " bars, pastLeft=" + worstLeft.toFixed(2) +
        " pastRight=" + worstRight.toFixed(2) +
        " pastInset=" + worstEdge.toFixed(2),
      strips.length >= 2 && worstLeft <= 0.5 && worstRight <= 0.5 &&
        worstEdge <= 0.5);

    // CDT-763-F4 (ruling T16): the painted plot IS the track. The tick rules
    // paint at the column boundaries (timeline.html:11-16 — six flex columns,
    // each with its own border-left), so the first rule lands on the track's
    // own left edge and the last inside its right. A rule grid that leaves
    // both ends unpainted reads to the driver as a plot narrower than the
    // bars, which is the round-3 item's real cause.
    const tk0 = lanes.length
      ? lanes[0].querySelector(".timeline-track").getBoundingClientRect() : null;
    const bgpos = (lanes.length && tk0)
      ? getComputedStyle(lanes[0].querySelector(".timeline-track")).backgroundPosition : "";
    const rulePx = bgpos.split(",").map((p) => p.trim().split(/\s+/)[0])
      .filter((p) => p.endsWith("%"))
      .map((p) => tk0.left + (parseFloat(p) / 100) * (tk0.width - 1));
    const ticks = Array.from(document.querySelectorAll(".timeline-tick"));
    const tickBoxes = ticks.map((t) => t.getBoundingClientRect());
    const labelW = tickBoxes.length
      ? tickBoxes.reduce((m, r) => Math.max(m, r.width), 0) : 0;
    const offRule = tickBoxes.filter((r, i) =>
      i >= rulePx.length || Math.abs(r.left - rulePx[i]) > 1.5).length;
    row(screen, state, "timeline-plot-rules-are-the-columns",
      "one rule per column at i/TICKS, the first on the track's left edge, the label left-aligned on its rule",
      "rules=" + rulePx.length + " pastLeft=" +
        (rulePx.length ? (rulePx[0] - tk0.left).toFixed(2) : "-") + " pastRight=" +
        (rulePx.length ? (rulePx[rulePx.length - 1] - tk0.right).toFixed(2) : "-") +
        " labels=" + ticks.length + " offRule=" + offRule,
      !!tk0 && rulePx.length === 6 && ticks.length === 6 &&
        Math.abs(rulePx[0] - tk0.left) <= 0.5 &&
        rulePx.every((x) => x >= tk0.left - 0.5 && x <= tk0.right + 0.5) &&
        offRule === 0);

    // The axis label reads inside its own column: its box never hangs out of
    // the painted plot. A column too narrow for its label (the 390 px frame)
    // is the artboard's own crowding, so only the label's anchor — its left
    // edge on the column's rule — owes the plot there.
    const outL = tickBoxes.filter((r) => r.left < tk0.left - 0.5).length;
    const outR = tickBoxes.filter((r) => r.right > tk0.right + 0.5).length;
    const widePlot = !!tk0 && tk0.width >= ticks.length * (labelW + 8);
    const ticksBox = document.querySelector(".timeline-ticks");
    const clipTicks = ticksBox ? getComputedStyle(ticksBox).overflowX : "";
    row(screen, state, "timeline-axis-labels-are-inside-the-plot",
      "no axis label paints outside the painted plot (a crowded plot clips its labels)",
      ticks.length + " labels outL=" + outL + " outR=" + outR + " plot=" +
        (tk0 ? tk0.width.toFixed(2) : "-") + " label=" + labelW.toFixed(2) +
        " clip=" + (clipTicks || "-"),
      !!tk0 && ticks.length === 6 && outL === 0 &&
        (widePlot ? outR === 0 : clipTicks === "hidden"));

    // CDT-763-F4 (ruling T16): a state word is never cut. The word's box
    // stays inside the painted plot, and a word that is clipped is clipped by
    // its own ellipsis, never by the plot's edge.
    let wordOff = 0;
    const wordBits = [];
    lanes.forEach((l) => {
      const strip = l.querySelector(".timeline-strip");
      if (!strip) return;
      const tk = l.querySelector(".timeline-track").getBoundingClientRect();
      const word = l.querySelector(".timeline-word") ||
        strip.querySelector(".timeline-bar");
      // CDT-868 AC6: the lane's words are its phase boxes' words when the
      // journal cut the lane, and its one state word when it did not.
      const words = word ? [word]
        : Array.from(strip.querySelectorAll(".timeline-seg:not([data-mark])"));
      if (!words.length) { wordOff += 1; return; }
      words.forEach((w) => {
        const wr = w.getBoundingClientRect();
        const wcs = getComputedStyle(w);
        const whole = w.scrollWidth <= w.clientWidth + 1;
        if (wr.left < tk.left - 0.5 || wr.right > tk.right + 0.5) wordOff += 1;
        if (!whole && wcs.textOverflow !== "ellipsis") wordOff += 1;
        wordBits.push((l.querySelector(".timeline-word") ? "out" : "in") + ":" +
          w.textContent + "/" + wr.width.toFixed(1) + (whole ? "" : "(ell)"));
      });
    });
    row(screen, state, "timeline-state-words-are-never-cut",
      "every state word inside the painted plot, clipped only by its own ellipsis",
      strips.length + " words off=" + wordOff + " " + wordBits.join(" "),
      strips.length >= 2 && wordOff === 0);

    // A bar narrower than its word prints the word beside the bar (the strip
    // keeps the whole word as its tooltip) whenever the plot has the room for
    // it on one side; the strip's own ellipsis stays for a plot too narrow
    // for the word at all.
    let narrow = 0, roomy = 0, outside = 0, titled = 0;
    const narrowBits = [];
    lanes.forEach((l) => {
      const strip = l.querySelector(".timeline-strip");
      if (!strip) return;
      const tk = l.querySelector(".timeline-track").getBoundingClientRect();
      const out = l.querySelector(".timeline-word");
      const inStrip = strip.querySelector(".timeline-bar");
      // CDT-868 AC6: a phase-cut lane paints no single state word, so the
      // narrow-bar law is read on the lanes that paint one.
      if (!inStrip && !out) return;
      const wordW = (inStrip || out).scrollWidth - (inStrip ? 16 : 0);
      if (strip.clientWidth >= wordW) return;
      narrow += 1;
      if (strip.title) titled += 1;
      if (out) outside += 1;
      const sr = strip.getBoundingClientRect();
      if (Math.max(tk.right - sr.right, sr.left - tk.left) >= wordW + 6) roomy += 1;
      narrowBits.push(l.querySelector(".timeline-ticket").textContent +
        " strip=" + strip.clientWidth + " word=" + wordW.toFixed(1) +
        (out ? " out" : "") + (strip.title ? " tip" : ""));
    });
    row(screen, state, "timeline-narrow-bar-prints-its-word-outside",
      "a bar narrower than its word wears the word beside it and the word as its tooltip",
      narrow + " narrow, out=" + outside + "/" + roomy + " tip=" + titled +
        " " + narrowBits.join(" "),
      narrow >= 1 && titled === narrow && outside === roomy);

    // CDT-763-F5 (driver item Timeline): the plot keeps the artboard's right
    // margin. The painted plot ends 24 px inside the viewport's right edge —
    // the number the driver measured as "the plot runs to the viewport edge".
    const insetPx = clientW - (tk0 ? tk0.right : 0);
    row(screen, state, "timeline-plot-right-inset-24",
      "the painted plot ends 24 px inside the viewport's right edge",
      "plot.right=" + (tk0 ? tk0.right.toFixed(2) : "-") + " viewport=" +
        clientW + " inset=" + (tk0 ? insetPx.toFixed(2) : "-"),
      !!tk0 && Math.abs(insetPx - INSET) <= 1);

    // The now line keeps its own reading (ruling T16), and CDT-763-F5 puts it
    // in the plot's own coordinate space: the fraction of the painted plot,
    // painted inside it.
    const lanesBox = document.getElementById("timeline-lanes");
    const nowFrac = lanesBox
      ? getComputedStyle(lanesBox).getPropertyValue("--timeline-now-frac").trim() : "";
    const lb = lanesBox ? lanesBox.getBoundingClientRect() : null;
    const nowX = (lanesBox && lb) ? lb.left +
      parseFloat(getComputedStyle(lanesBox, "::after").left) : NaN;
    const wantX = (tk0 && Number.isFinite(parseFloat(nowFrac)))
      ? tk0.left + (parseFloat(nowFrac) * (tk0.right - tk0.left)) : NaN;
    row(screen, state, "timeline-now-line-is-inside-the-plot",
      "the now line rides its own fraction of the painted plot, inside it",
      "frac=" + (nowFrac || "-") + " x=" + (Number.isFinite(nowX) ? nowX.toFixed(2) : "-") +
        " want=" + (Number.isFinite(wantX) ? wantX.toFixed(2) : "-") +
        " plot=" + (tk0 ? tk0.left.toFixed(2) + ".." + tk0.right.toFixed(2) : "-"),
      !!tk0 && /^\d+(\.\d+)?$/.test(nowFrac) && Number.isFinite(nowX) &&
        Number.isFinite(wantX) && Math.abs(nowX - wantX) <= 1.5 &&
        nowX >= tk0.left - 0.5 && nowX <= tk0.right + 0.5);

    // Every bar's end cap is visible: the strip's own 1 px border and its
    // rounded corner paint inside the plot, and the plot's inset keeps them
    // inside the viewport. A bar that paints on the viewport's edge reads to
    // the driver as a bar with no end.
    let capOff = 0;
    const capBits = [];
    strips.forEach((s) => {
      const sr = s.getBoundingClientRect();
      const tk = s.closest(".timeline-track").getBoundingClientRect();
      const cs = getComputedStyle(s);
      const cap = parseFloat(cs.borderRightWidth) || 0;
      const gapViewport = clientW - sr.right;
      const off = [];
      if (sr.right > tk.right + 0.5) off.push("pastPlot");
      if (gapViewport < INSET - 0.5) off.push("edge=" + gapViewport.toFixed(2));
      if (cap < 1) off.push("cap=" + cs.borderRightWidth);
      if (off.length) capOff += 1;
      capBits.push(s.dataset.state + " right=" + sr.right.toFixed(2) +
        " margin=" + gapViewport.toFixed(2) + (off.length ? " OFF:" + off.join(",") : ""));
    });
    row(screen, state, "timeline-bar-end-caps-are-visible",
      "every bar's 1 px end cap paints inside the plot, clear of the viewport's edge by the 24 px inset",
      strips.length + " caps off=" + capOff + " " + capBits.join(" "),
      strips.length >= 2 && capOff === 0);

    // The open-ended bar ends on the now line, inside the plot (driver item
    // Timeline: "an open-ended (running) bar ends at the now line inside the
    // plot"). Its end is now, so its right edge is the line's own x.
    let openOff = 0;
    const openBits = [];
    strips.forEach((s) => {
      if (OPEN_STATES.indexOf(s.dataset.state) < 0) return;
      const sr = s.getBoundingClientRect();
      const d = Number.isFinite(nowX) ? sr.right - nowX : NaN;
      if (!Number.isFinite(d) || Math.abs(d) > 1.5) openOff += 1;
      openBits.push(s.dataset.state + " right=" + sr.right.toFixed(2) +
        " now=" + (Number.isFinite(nowX) ? nowX.toFixed(2) : "-") +
        " d=" + (Number.isFinite(d) ? d.toFixed(2) : "-"));
    });
    row(screen, state, "timeline-open-bar-ends-at-the-now-line",
      "the open-ended bar's end sits on the now line, inside the plot",
      openBits.length + " open bars off=" + openOff + " " + openBits.join(" "),
      openBits.length >= 1 && openOff === 0);

    // The shared window covers the latest bar, so its end lands on the plot's
    // right edge and never past it.
    const barRights = strips.map((s) => s.getBoundingClientRect().right);
    const latest = barRights.length
      ? barRights.reduce((m, x) => Math.max(m, x), 0) : 0;
    row(screen, state, "timeline-latest-bar-ends-at-the-plots-edge",
      "the window covers the latest bar: its end reaches the plot's right edge",
      "latest=" + latest.toFixed(2) + " plot.right=" +
        (tk0 ? tk0.right.toFixed(2) : "-") + " gap=" +
        (tk0 ? (tk0.right - latest).toFixed(2) : "-"),
      strips.length >= 2 && !!tk0 && latest <= tk0.right + 0.5 &&
        tk0.right - latest <= 2);
  }

  // CDT-868 AC1: the Runs page is ONE view and its mode is page state, so a
  // witness names a place as view/mode — "runs/board" is the place the lane
  // saw as the "kanban" view. The mode rides body[data-runs-mode].
  function place() {
    const view = document.body.dataset.view || "?";
    return view === "runs" ? view + "/" + (document.body.dataset.runsMode || "?") : view;
  }

  function measureState(screen, state) {
    // QA r3 F9: the scroll floor is the layout viewport itself —
    // documentElement.clientWidth excludes the scrollbar innerWidth carries,
    // so a page that overflows the real layout box cannot false-PASS here.
    const clientW = document.documentElement.clientWidth;
    const innerW = window.innerWidth;
    const innerH = window.innerHeight;
    const header = document.querySelector("body > header");
    const rail = header.getBoundingClientRect();
    // The lane's staged screen names the composition. app.js marks every page
    // mobile at the phone's width, so data-screen cannot tell the phone's own
    // chrome from a desktop view that reflowed into the phone frame.
    const phone = screen === "Phone";

    // The page never scrolls sideways (CDT-763 AC reflow).
    const sw = document.documentElement.scrollWidth;
    row(screen, state, "h-scroll", "scrollWidth <= " + clientW, String(sw),
      sw <= clientW);

    // CDT-811 AC2 (QA bounce 1): a box the page folds leaves the paint. The
    // verb row broke this law — .b's display rule sat after the page's fold at
    // equal weight, so a folded action button computed display: flex and
    // painted greyed. The engine's own reading, on every staged screen.
    const folded = Array.from(document.querySelectorAll("[hidden]"));
    const paintedFold = folded.filter((el) => getComputedStyle(el).display !== "none");
    const foldName = (el) => (el.id ? "#" + el.id
      : el.tagName.toLowerCase() + (el.className ? "." + String(el.className).trim().split(/\s+/).join(".") : ""));
    row(screen, state, "folded-boxes-leave-the-paint",
      "every box that carries hidden computes display: none",
      folded.length + " folded, " + paintedFold.length + " painted" +
        (paintedFold.length ? ": " + paintedFold.map(foldName).join(",") : ""),
      paintedFold.length === 0);

    // CDT-763-F3 (QA P2, N3): the phone's true 390 px frame measures the
    // desktop-mapped views as well (check-geometry.sh's run_screen_390). The
    // law there is the phone's own: the page never scrolls sideways, and a
    // pane that scrolls inside its own box is the page's design, not a fault.
    // The staged screen names the composition — app.js marks every page mobile
    // at the phone's width, so the phone's own chrome rows stay the Phone
    // screen's, and the rail rows (the rail is a top bar at 390 px) end here.
    if (screen !== "Phone" && innerW === 390) {
      row(screen, state, "phone-h-scroll-390", "scrollWidth <= 390",
        String(sw), sw <= 390);
      // CDT-763-F4 (ruling T16): the plot's pixel clamp is the phone frame's
      // law as much as the desktop's — a view that maps into 390 px owes the
      // same containment there.
      if (place() === "runs/timeline") {
        timelinePlotRows(screen, state);
      }
      return;
    }

    // CDT-763-C12 (R3): the pairwise painted-box overlap gate.
    overlapRows(screen, state);

    if (phone) {
      // The rail is absent at phone width (CDT-763 AC phone; the drawer
      // itself is C11): the header is the page's bottom bar — wide, at the
      // foot, one row tall (the pre-C2 bar box, so a desktop-rail control
      // leaking onto the phone bar regresses here) — and main pays no rail
      // margin. The verbs ride the page's own flow; the page scrolls
      // vertically by the phone's own design (CDT-698-C9), so the verbs are
      // asserted inside the page's document, not the fold — the engine's
      // phone frame is 500 x 701 (chromium's minimum window width), where the
      // 844-tall artboard page scrolls by design.
      row(screen, state, "rail-absent",
        "the header is the bottom bar: wide, at the foot, main unpadded",
        "left=" + rail.left.toFixed(0) + ", top=" + rail.top.toFixed(0) +
          ", width=" + rail.width.toFixed(0),
        rail.left <= 1 && rail.top > 100 && rail.width > 300);
      row(screen, state, "phone-bar-box",
        "one row at the foot: height <= 60, bottom at the fold",
        "height=" + rail.height.toFixed(0) + ", bottom=" +
          (rail.top + rail.height).toFixed(0) + "/" + innerH,
        rail.height <= 60 && rail.top + rail.height >= innerH - 1);
      const mainBox = document.querySelector("main").getBoundingClientRect();
      row(screen, state, "rail-margin-leak", "main.left <= 20",
        mainBox.left.toFixed(2), mainBox.left <= 20);
      // The Phone screen's own verb: #summary-run-ticket is the triage
      // home's phone verb and stays folded on the summary view.
      const verb = document.getElementById("summary-run-ticket");
      const r = verb && visible(verb);
      row(screen, state, "run-verb-in-page",
        "summary-run-ticket bottom <= page height",
        r ? r.bottom.toFixed(2) + "/" +
          document.documentElement.scrollHeight : "absent",
        !!r && r.bottom <= document.documentElement.scrollHeight + 0.5);
      // CDT-763-F6 (driver item P3) retires the CDT-763-F5 needs-card rows
      // (phone-card-verb-pair, phone-card-title-keeps-the-width,
      // phone-card-group-is-one-surface, phone-card-ink-is-the-themes,
      // phone-card-verbs-are-bordered): the phone draws no needs card. Its
      // needs rows are the grouped list's own band, and the card's foot law
      // returns as the selected row's action row (driver item P4).
      // CDT-788 retarget (rules R1, R5): the phone's home list is the board's
      // Active tab over one row per ticket, so every row-count expectation on
      // this screen comes from the page's own seams — filterRows(boardRows(runs))
      // is the list the render draws — never a hand-written count. The floor
      // pins that the staged fixture carries live work at all.
      const listSeams = typeof filterRows === "function" &&
        typeof boardRows === "function" && Array.isArray(runs);
      const wantRows = listSeams ? filterRows(boardRows(runs)).length : 0;
      // Ruling T10: the run cards lead with the system's state icon (the
      // artboard's 14 px glyph), not the grey disc — the marker paints nothing
      // behind the glyph.
      const icons = Array.from(document.querySelectorAll(
        ".mobile-run-card [data-conf=\"run-status-dot\"]"));
      const good = icons.filter((n) => {
        const b = n.getBoundingClientRect();
        return n.tagName.toLowerCase() === "svg" &&
          Math.abs(b.width - 14) <= 0.5 && Math.abs(b.height - 14) <= 0.5 &&
          getComputedStyle(n).backgroundColor === "rgba(0, 0, 0, 0)";
      });
      row(screen, state, "phone-row-state-icon",
        "one 14 px state icon per run card, no disc behind it",
        icons.length + " icons/" + wantRows + " rows, " + good.length + " ok: " +
          (icons[0] ? icons[0].tagName.toLowerCase() + " " +
            getComputedStyle(icons[0]).backgroundColor : "-"),
        listSeams && icons.length === wantRows && wantRows >= 3 &&
          good.length === icons.length);
      // Ruling T10 (G1): the card's first line is the key cell over the
      // journaled subject, the artboard's two spans (phone.html:18).
      const keys = Array.from(document.querySelectorAll(
        ".mobile-run-card .mobile-run-id"));
      const okKeys = keys.filter((n) => /^(CDT-\d+|probe)$/.test(n.textContent.trim()));
      const subs = Array.from(document.querySelectorAll(
        ".mobile-run-card .mobile-run-subject"));
      row(screen, state, "phone-row-key-then-subject",
        "the key cell (CDT-nnn/probe) leads every card, the subject follows",
        keys.length + "/" + wantRows + " keys, " + okKeys.length + " ok, " + subs.length +
          " subjects: " + (keys[0] ? keys[0].textContent.trim() : "-"),
        listSeams && keys.length === wantRows && wantRows >= 3 &&
          okKeys.length === keys.length &&
          subs.length === keys.length);
      // CDT-763-F6 (driver item P3): the phone's home is ONE grouped list — the
      // runs page's own bands, order, and counts (runs.html:6-11) over the same
      // rows the page drew. The expectation is re-derived in the page from
      // app.js's own seams (RUNS_GROUPS, boardRows/sortRuns, runStateKey, and
      // the runs the render read), so the lane pins the composition and never a
      // hand-written group literal. The needs panel leaves the phone: its rows
      // are the list's own "Needs you" band.
      const list = document.getElementById("summary-runlist");
      const kids = list ? Array.from(list.children) : [];
      const bandNodes = kids.filter((n) => n.classList.contains("board-grp"));
      const rowCount = kids.filter((n) =>
        n.classList.contains("mobile-run-card")).length;
      const seamsOk = typeof RUNS_GROUPS !== "undefined" &&
        typeof boardRows === "function" && typeof sortRuns === "function" &&
        typeof filterRows === "function" && typeof runStateKey === "function" &&
        Array.isArray(runs);
      const want = [];
      if (seamsOk) {
        // CDT-788: the bands are the Active list's rows (R5) and the group
        // tests read the row, not a state key (R1 needs superseded_by).
        // CDT-790 AC1: boardRows is the page's one order (sortRuns), so the
        // lane re-derives the bands from it and names no second sort.
        const ordered = filterRows(boardRows(runs));
        RUNS_GROUPS.forEach(([, word, , test]) => {
          const n = ordered.filter((r) => test(r)).length;
          if (n) want.push(word + ":" + n + "/" + n);
        });
      }
      // The band signature the page drew: every band's word and count, plus the
      // count of rows that follow it before the next band.
      const got = [];
      let band = null, bandRows2 = 0;
      kids.forEach((n) => {
        if (n.classList.contains("board-grp")) {
          if (band) got.push(band + "/" + bandRows2);
          band = n.querySelector(".board-grp-word").textContent.trim() + ":" +
            n.querySelector(".board-grp-n").textContent.trim();
          bandRows2 = 0;
        } else if (n.classList.contains("mobile-run-card")) {
          bandRows2++;
        }
      });
      if (band) got.push(band + "/" + bandRows2);
      // The tokens as the browser resolves them: the band's face and rule are
      // read off a throwaway probe (the driver item's shaded header band).
      const faceRef = document.createElement("div");
      faceRef.style.cssText =
        "display:none;background:var(--sunk);border-bottom:1px solid var(--line)";
      document.body.appendChild(faceRef);
      const sunkFill = getComputedStyle(faceRef).backgroundColor;
      const lineRule = getComputedStyle(faceRef).borderBottomColor;
      faceRef.remove();
      const bandOff = [];
      bandNodes.forEach((n) => {
        const s = getComputedStyle(n), b = n.getBoundingClientRect();
        const off = [];
        if (Math.abs(b.height - 34) > 0.5) off.push("h=" + b.height.toFixed(1));
        if (s.backgroundColor !== sunkFill) off.push("face=" + s.backgroundColor);
        if (s.borderBottomWidth !== "1px" || s.borderBottomColor !== lineRule) {
          off.push("rule=" + s.borderBottomWidth + "/" + s.borderBottomColor);
        }
        if (s.fontWeight !== "400") off.push("fw=" + s.fontWeight);
        if (Math.abs(b.left) > 0.5 || Math.abs(b.width - mainBox.width) > 0.5) {
          off.push("box=" + b.left.toFixed(0) + "/" + b.width.toFixed(0));
        }
        if (off.length) bandOff.push(desc(n) + ":" + off.join(","));
      });
      const needsPanel = document.querySelector(".summary-needs");
      const panelState = needsPanel
        ? getComputedStyle(needsPanel).display : "absent";
      row(screen, state, "phone-list-is-one-grouped-list",
        'one grouped list: the needs panel is off, the bands are the runs page\'s groups in order, each band\'s count is its own rows (runs.html:6)',
        "bands=" + got.join(" ") + " want=" + want.join(" ") +
          " needs=" + panelState + (bandOff.length
            ? " off=" + bandOff.slice(0, 3).join(" | ") : ""),
        seamsOk && want.length > 0 && got.join(" ") === want.join(" ") &&
          bandOff.length === 0 && panelState === "none");
      // CDT-763-F6 (driver item P3): the row is the artboard's 56 px row
      // (runs.html:8, phone.html:15) — no card shape, one 14 px state icon, the
      // grey key cell, one clipped title line, the runs list's own status
      // reading under it, and the age right-aligned at the row's right inset.
      const inkRef = document.createElement("div");
      inkRef.style.cssText = "display:none;color:var(--t2)";
      document.body.appendChild(inkRef);
      const t2Ink = getComputedStyle(inkRef).color;
      inkRef.remove();
      const rowOff = [];
      kids.forEach((n) => {
        if (!n.classList.contains("mobile-run-card")) return;
        const s = getComputedStyle(n), b = n.getBoundingClientRect();
        const off = [];
        if (Math.abs(b.height - 56) > 0.5) off.push("h=" + b.height.toFixed(1));
        if (s.backgroundColor !== "rgba(0, 0, 0, 0)") off.push("bg=" + s.backgroundColor);
        if (s.borderRadius !== "0px") off.push("radius=" + s.borderRadius);
        if (s.borderBottomWidth !== "1px" || s.borderBottomColor !== lineRule) {
          off.push("rule=" + s.borderBottomWidth + "/" + s.borderBottomColor);
        }
        const glyph = n.querySelector('[data-conf="run-status-dot"]');
        const gb = glyph && glyph.getBoundingClientRect();
        if (!gb || Math.abs(gb.width - 14) > 0.5 || Math.abs(gb.height - 14) > 0.5) {
          off.push("icon=" + (gb ? gb.width.toFixed(1) + "x" + gb.height.toFixed(1) : "none"));
        }
        const key = n.querySelector(".mobile-run-id");
        const kcs = key && getComputedStyle(key);
        if (!kcs) off.push("key=none");
        else if (kcs.color !== t2Ink) off.push("key=" + kcs.color);
        const title = n.querySelector(".mobile-run-title");
        const tcs = title && getComputedStyle(title);
        if (!tcs || tcs.whiteSpace !== "nowrap" ||
            tcs.textOverflow !== "ellipsis" || tcs.overflow !== "hidden") {
          off.push("clip=" + (tcs ? tcs.whiteSpace + "/" + tcs.textOverflow +
            "/" + tcs.overflow : "none"));
        } else if (title.scrollHeight > Math.ceil(parseFloat(tcs.lineHeight) * 1.2)) {
          off.push("lines=" + title.scrollHeight + "/" + tcs.lineHeight);
        }
        // The status line is the runs list's own reading: runsMeta of the very
        // run the row carries (app.js's seam, the F3 vocabulary law).
        const meta = n.querySelector(".mobile-run-meta");
        const src = seamsOk && typeof runsMeta === "function"
          ? runs.find((r) => String(r.run_id) === n.dataset.run) : null;
        const wantMeta = src ? runsMeta(src) : "";
        const gotMeta = meta ? meta.textContent.trim() : "";
        if (!meta) off.push("meta=none");
        else if (!wantMeta || gotMeta !== wantMeta) {
          off.push('meta="' + gotMeta + '" want="' + wantMeta + '"');
        }
        // The age is the row's right cell: its right edge sits on the row's own
        // 16 px inset and its text is the short age the runs page prints.
        const age = n.querySelector(".mobile-run-age");
        const ab = age && age.getBoundingClientRect();
        if (!ab) off.push("age=none");
        else {
          if (Math.abs(ab.right - (b.right - 16)) > 1) {
            off.push("age=" + ab.right.toFixed(1) + "/" + (b.right - 16).toFixed(1));
          }
          if (getComputedStyle(age).textAlign !== "right") off.push("age-align");
          if (typeof fmtAgeShort === "function" && src &&
              age.textContent.trim() !== fmtAgeShort(src.last_heartbeat_ts)) {
            off.push("age-word");
          }
        }
        if (off.length) rowOff.push(desc(n) + ":" + off.join(","));
      });
      row(screen, state, "phone-row-is-the-56px-row",
        "every row: 56 px, no card, one 14 px icon, the grey key, one clipped title line, the runs list's own status reading, the age at the right inset (runs.html:8)",
        rowCount + "/" + wantRows + " rows off=" + (rowOff.length ? rowOff.slice(0, 3).join(" | ") : "none"),
        listSeams && rowCount === wantRows && wantRows >= 3 && rowOff.length === 0);
      // CDT-763-F6 (driver item P3): what the row must NOT carry — the
      // chevron, the host chip, and the halt prose. The status line stays the
      // runs list's one-clause reading.
      const chevrons = list ? list.querySelectorAll(".mobile-run-chevron").length : -1;
      const chips = kids.reduce((n, c) => n + (
        c.classList.contains("mobile-run-card") ? c.querySelectorAll(".chip").length : 0), 0);
      const longestMeta = kids.reduce((n, c) => {
        const m = c.querySelector(".mobile-run-meta");
        return Math.max(n, m ? m.textContent.trim().length : 0);
      }, 0);
      row(screen, state, "phone-row-carries-no-chevron-host-or-prose",
        "no chevron, no host chip, and the status line stays one short clause (<= 40 chars)",
        "chevrons=" + chevrons + " chips=" + chips + " longest=" + longestMeta,
        chevrons === 0 && chips === 0 && longestMeta <= 40);
      // CDT-763-F6 (driver item P4, phone.html:16): one row answers. The phone's
      // selected needs row (the app's own pick, mobileTopRun) carries the verb
      // row under it — the run's gate verbs in the page's one G6 order, the
      // runs pane's words, the phone's 28 px measure, the fill on the primary.
      // No other row carries a verb.
      const verbSeams = typeof mobileTopRun === "function" &&
        typeof gateOrder === "function" &&
        typeof allowedActionsFor === "function" && Array.isArray(runs);
      const picked = verbSeams ? mobileTopRun(runs) : null;
      const actRows = list
        ? Array.from(list.querySelectorAll(".mobile-run-actions")) : [];
      const wantVerbs = picked
        ? gateOrder(allowedActionsFor(picked)).map((a) => a.verb) : [];
      const actFill = document.createElement("div");
      actFill.style.cssText =
        "display:none;background:var(--btn);color:var(--btn-t)";
      document.body.appendChild(actFill);
      const btnFill = getComputedStyle(actFill).backgroundColor;
      const btnInk = getComputedStyle(actFill).color;
      actFill.remove();
      const actOff = [];
      actRows.forEach((n) => {
        const owner = n.previousElementSibling;
        if (!owner || !owner.classList.contains("mobile-run-card")) {
          actOff.push("placement");
          return;
        }
        if (picked && owner.dataset.run !== picked.run_id) {
          actOff.push("row=" + owner.dataset.run + " want=" + picked.run_id);
        }
        const s = getComputedStyle(n);
        if (s.paddingLeft !== "42px" || s.paddingBottom !== "12px") {
          actOff.push("pad=" + s.paddingLeft + "/" + s.paddingBottom);
        }
        if (s.gap !== "8px") actOff.push("gap=" + s.gap);
        if (s.borderBottomWidth !== "1px" || s.borderBottomColor !== lineRule) {
          actOff.push("rule=" + s.borderBottomWidth + "/" + s.borderBottomColor);
        }
        const got = Array.from(n.querySelectorAll("button.summary-act"));
        const gotVerbs = got.map((x) => x.dataset.verb);
        if (gotVerbs.join(",") !== wantVerbs.join(",")) {
          actOff.push("verbs=" + gotVerbs.join(",") + " want=" + wantVerbs.join(","));
        }
        got.forEach((x) => {
          const xb = x.getBoundingClientRect();
          if (Math.abs(xb.height - 28) > 0.5) actOff.push("h=" + xb.height.toFixed(1));
          const c = typeof CHOICES !== "undefined"
            ? CHOICES.find((y) => y.verb === x.dataset.verb) : null;
          const wantWord = (typeof BOARD_ACT_LABELS !== "undefined" &&
            BOARD_ACT_LABELS[x.dataset.verb]) || (c ? c.label : x.dataset.verb);
          if (x.textContent.trim() !== wantWord) {
            actOff.push('word="' + x.textContent.trim() + '" want="' + wantWord + '"');
          }
        });
        const lead = got[0];
        const ls = lead && getComputedStyle(lead);
        if (!ls || ls.backgroundColor !== btnFill || ls.color !== btnInk) {
          actOff.push("fill=" + (ls ? ls.backgroundColor + "/" + ls.color : "none"));
        }
      });
      row(screen, state, "phone-selected-row-carries-the-verb-row",
        'one verb row, under the phone\'s selected needs row, in the G6 order with the runs pane\'s words, 28 px, the primary filled (phone.html:16)',
        actRows.length + " rows want=1 verbs=" +
          (actRows.length ? Array.from(actRows[0].querySelectorAll("button.summary-act"))
            .map((x) => x.textContent.trim() + "/" + Math.round(x.getBoundingClientRect().height)).join(" ") : "-") +
          (actOff.length ? " off=" + actOff.slice(0, 3).join(" | ") : ""),
        verbSeams && !!picked && actRows.length === 1 &&
          wantVerbs.length > 0 && actOff.length === 0);
      // CDT-763-F6 (driver items P5, P6): the bottom bar is the artboard's .go —
      // its words name the ticket, the words ride the bar's centre, and its ink
      // is the theme's own primary pair (phone.html:8). The bar keeps that law
      // with the menu open (P6), which the 390 frame's probe measures.
      const barVerb = document.getElementById("summary-run-ticket");
      const barVisible = barVerb && visible(barVerb);
      const barStyle = barVerb ? getComputedStyle(barVerb) : null;
      const barBox = barVerb ? barVerb.getBoundingClientRect() : null;
      let barText = null;
      // CDT-867 AC2: the header verb carries the ⌘K key chip (the kbd) and the
      // phone's bar hides it. The bar's law is about its words, so the words
      // are the button's own text nodes and the box is the range they paint.
      const barWords = barVerb
        ? Array.from(barVerb.childNodes)
          .filter((n) => n.nodeType === 3 && n.textContent.trim())
          .map((n) => n.textContent).join(" ").replace(/\s+/g, " ").trim()
        : "";
      if (barVerb) {
        // The painted label (the icon plus the words) rides the bar's centre;
        // a display:none key chip adds no box to the range's rects.
        const rng = document.createRange();
        rng.selectNodeContents(barVerb);
        barText = rng.getBoundingClientRect();
        rng.detach && rng.detach();
      }
      const barOff = [];
      if (!barVisible) barOff.push("hidden");
      if (barVerb && barWords !== "Run a ticket") {
        barOff.push('words="' + barWords + '"');
      }
      if (!barStyle || barStyle.fontSize !== "14px" || barStyle.fontWeight !== "600") {
        barOff.push("type=" + (barStyle ? barStyle.fontSize + "/" + barStyle.fontWeight : "-"));
      }
      if (barBox && barText &&
          Math.abs((barText.left + barText.right) / 2 - (barBox.left + barBox.width / 2)) > 1.5) {
        barOff.push("centre=" + ((barText.left + barText.right) / 2).toFixed(1) +
          "/" + (barBox.left + barBox.width / 2).toFixed(1));
      }
      if (!barStyle || barStyle.backgroundColor !== btnFill || barStyle.color !== btnInk) {
        barOff.push("ink=" + (barStyle ? barStyle.backgroundColor + "/" + barStyle.color : "-"));
      }
      // The words must read on the bar in every theme: the pair's contrast.
      const lum = (c) => {
        const m = c.match(/\d+/g) || [0, 0, 0];
        const f = (n) => (n / 255 <= 0.03928
          ? n / 255 / 12.92 : Math.pow((n / 255 + 0.055) / 1.055, 2.4));
        return 0.2126 * f(+m[0]) + 0.7152 * f(+m[1]) + 0.0722 * f(+m[2]);
      };
      const barContrast = barStyle
        ? (Math.max(lum(barStyle.backgroundColor), lum(barStyle.color)) + 0.05) /
          (Math.min(lum(barStyle.backgroundColor), lum(barStyle.color)) + 0.05)
        : 0;
      if (barContrast < 4.5) barOff.push("contrast=" + barContrast.toFixed(2));
      row(screen, state, "phone-bottom-bar-is-the-artboards-go",
        'the bar reads "Run a ticket" at 14 px/600, centred, in the theme\'s primary pair (phone.html:8)',
        (barVerb ? barWords : "-") + " " +
          (barStyle ? barStyle.fontSize + " " + barStyle.fontWeight : "") + " " +
          (barStyle ? barStyle.backgroundColor + "/" + barStyle.color : "") +
          " contrast=" + barContrast.toFixed(2),
        barOff.length === 0);
      // CDT-763-F6 (driver item P6): the menu keeps its shipped law, and the
      // bar under the open menu keeps P5. The menu opens through the page's own
      // seam and closes again, so the lane measures the open state and leaves
      // the page as it found it.
      const menuOpen = typeof setMobileNav === "function" && barVerb;
      if (menuOpen) setMobileNav(true);
      const openStyle = menuOpen ? getComputedStyle(barVerb) : null;
      const openContrast = openStyle
        ? (Math.max(lum(openStyle.backgroundColor), lum(openStyle.color)) + 0.05) /
          (Math.min(lum(openStyle.backgroundColor), lum(openStyle.color)) + 0.05)
        : 0;
      row(screen, state, "phone-open-menu-keeps-the-bar-law",
        "with the menu open the bar keeps its words, the theme's primary pair, and the words' contrast",
        menuOpen
          ? barWords + " " + openStyle.backgroundColor + "/" +
            openStyle.color + " contrast=" + openContrast.toFixed(2)
          : "no menu seam",
        !menuOpen || (barWords === "Run a ticket" &&
          openStyle.backgroundColor === btnFill && openStyle.color === btnInk &&
          openContrast >= 4.5));
      if (menuOpen) setMobileNav(false);
      // CDT-763-F1 (ruling T2): the phone's own 390 px measurement. chromium
      // clamps --window-size at 500 px (measured: innerWidth 500, innerHeight
      // 701, clientWidth 485), so these rows emit at innerWidth 390 alone —
      // the frame390.html run. At any other width the phone's 390 gate did not
      // measure, and the lane names that as its own FAIL row.
      if (innerW === 390) {
        row(screen, state, "phone-h-scroll-390", "scrollWidth <= 390",
          String(sw), sw <= 390);
        // CDT-763-F6 (driver item P1): the app fills the frame. The root pays
        // the artboard's own box from the frame's origin and the page's footer
        // line is off the phone — no outer frame, no side gutter, and nothing
        // of the desktop page's foot under the fold. The list keeps its own
        // scroll, so the document's height is the fixture's, never the frame's.
        const pageBox = document.querySelector("main").getBoundingClientRect();
        const pageFoot = document.querySelector("body > footer");
        const footState = pageFoot ? getComputedStyle(pageFoot).display : "absent";
        const docH = document.documentElement.scrollHeight;
        const pageOff = [];
        if (Math.abs(pageBox.width - 390) > 0.5) pageOff.push("w=" + pageBox.width.toFixed(2));
        if (Math.abs(pageBox.left) > 0.5) pageOff.push("left=" + pageBox.left.toFixed(2));
        if (Math.abs(pageBox.top) > 0.5) pageOff.push("top=" + pageBox.top.toFixed(2));
        if (footState !== "none") pageOff.push("footer=" + footState);
        row(screen, state, "phone-page-fills-the-frame",
          "the root fills the 390 px frame from its origin and the footer line is off the phone",
          "root=" + pageBox.left.toFixed(2) + "," + pageBox.top.toFixed(2) +
            " " + pageBox.width.toFixed(2) + "x" + pageBox.height.toFixed(2) +
            " docH=" + docH + " footer=" + footState,
          pageOff.length === 0);
        // CDT-763-F6 (driver item P2): the head is the artboard's. The label
        // reads "Runs" at 22 px semibold (phone.html:2) and the pill leads with
        // the 14 px needs glyph over the live count words (phone.html:13).
        const headLabel = document.getElementById("summary-mobile-head");
        const labelStyle = headLabel ? getComputedStyle(headLabel) : null;
        row(screen, state, "phone-head-is-the-runs-label",
          "the head's label reads \"Runs\" at 22 px weight 600 (phone.html:2)",
          (headLabel ? headLabel.textContent.trim() : "-") + " " +
            (labelStyle ? labelStyle.fontSize + " " + labelStyle.fontWeight : "-"),
          !!labelStyle && headLabel.textContent.trim() === "Runs" &&
            labelStyle.fontSize === "22px" && labelStyle.fontWeight === "600");
        const needPill = document.getElementById("summary-mobile-badge");
        const pillGlyphs = needPill ? needPill.querySelectorAll("svg").length : 0;
        const glyphBox = needPill && needPill.firstElementChild
          ? needPill.firstElementChild.getBoundingClientRect() : null;
        const pillWords = needPill
          ? needPill.textContent.replace(/\s+/g, " ").trim() : "";
        row(screen, state, "phone-head-pill-carries-the-needs-icon",
          "the pill leads with one 14 px needs glyph, the live count words follow it (phone.html:13)",
          pillGlyphs + " icons" + (glyphBox
            ? ", " + glyphBox.width.toFixed(0) + "x" + glyphBox.height.toFixed(0) : "") +
            " \"" + pillWords + "\"",
          pillGlyphs === 1 && !!glyphBox &&
            Math.abs(glyphBox.width - 14) <= 0.5 &&
            Math.abs(glyphBox.height - 14) <= 0.5 &&
            needPill.firstElementChild.tagName.toLowerCase() === "svg" &&
            pillWords.length > 0);
        const bar = document.querySelector(".viewnav");
        row(screen, state, "phone-tab-bar",
          "the phone's nav row is off the page (display: none)",
          bar ? getComputedStyle(bar).display : "absent",
          !bar || getComputedStyle(bar).display === "none");
        const view = document.body.dataset.view;
        // CDT-763-F3 (ruling T10): the phone's home is the run list, so the
        // summary view's mark rides the menu's "Runs" item — the target the
        // item opens stays its own (K13). CDT-867 AC1: the menu is the phone's
        // rail, so every Runs mode and an open run mark the Runs row. The map
        // is the page's own RAIL_ROW (published on window by app.js), so the
        // lane mirrors no copy of the shell's shape (Copy-extract).
        const marked = view === "summary" ? "runs"
          : ((window.RAIL_ROW || {})[view] || view);
        const litNodes = [];
        document.querySelectorAll(".mobile-nav-item").forEach((n) => {
          if (n.classList.contains("on")) litNodes.push(n);
        });
        const lit = litNodes.map((n) => n.dataset.navView);
        row(screen, state, "phone-menu-marks-view",
          "one lit item, data-nav-view == " + marked,
          lit.length + " lit" + (lit.length ? ": " + lit.join(",") : ""),
          lit.length === 1 && lit[0] === marked);
        const litWord = litNodes.length
          ? litNodes[0].textContent.replace(/\s+/g, " ").trim() : "";
        row(screen, state, "phone-menu-marks-runs-item",
          "the lit item reads \"Runs\" (phone.html:24)",
          litWord, litWord === "Runs");
      }
      return;
    }

    const want = state === "collapsed" ? 60 : 224;
    row(screen, state, "rail-width", want + " px", rail.width.toFixed(2),
      Math.abs(rail.width - want) <= 1);

    // Nothing paints under the rail (CDT-763 AC overlap).
    const hits = [];
    document.querySelectorAll("main *").forEach((node) => {
      const r = visible(node);
      if (!r) return;
      const clip = paintClip(node);
      const pr = clip ? intersectRects(r, clip) : r;
      if (pr.width <= 0 || pr.height <= 0) return;
      if (overlapsRail(pr, rail) && painted(node)) hits.push(desc(node));
    });
    row(screen, state, "rail-overlap", "no painted box crosses the rail",
      hits.length ? hits.slice(0, 6).join(", ") : "none", hits.length === 0);

    // The bottom-anchored content stays inside the viewport (CDT-763 AC
    // reflow; the kanban columns stay fully visible).
    if (document.body.dataset.view === "chat") {
      const composer = document.getElementById("chat-composer");
      const r = composer && visible(composer);
      row(screen, state, "chat-composer-inside", "bottom <= " + innerH,
        r ? r.bottom.toFixed(2) : "absent", !!r && r.bottom <= innerH + 0.5);
      // CDT-763-F3 (ruling T8): the composer is the artboard's plain field and
      // Send — the run picker is gone, so the entry is the field plus the one
      // submit, on one row, Send inside the box.
      const entry = document.querySelector(".chat-entry");
      const er = entry && visible(entry);
      const send = entry ? entry.querySelector("button[type=submit]") : null;
      const sr = send && visible(send);
      const field = document.getElementById("chat-message");
      const fr2 = field && visible(field);
      row(screen, state, "chat-composer-is-field-and-send",
        "no picker in the box: the field and Send, one row, Send inside",
        er ? "kids=" + entry.children.length + " selects=" +
          entry.querySelectorAll("select").length + " field=" +
          (fr2 ? fr2.width.toFixed(2) + "w" : "-") + " send=" +
          (sr ? sr.width.toFixed(2) + "w inside=" +
            (sr.right <= er.right - 5 ? "yes" : "no") : "-") : "absent",
        !!er && !!sr && !!fr2 && entry.querySelectorAll("select").length === 0 &&
          entry.children.length === 2 && Math.abs(sr.top - fr2.top) <= 8 &&
          sr.right <= er.right - 5 && sr.left > fr2.left &&
          fr2.width >= er.width * 0.5);
      // The rail rows are the picks (ruling T8): every row the SPEC-050 anchor
      // that spans the pane, on the pane's own 34 px row.
      const pane = document.getElementById("chat-run-list");
      const pr = pane && visible(pane);
      const rows = Array.from(document.querySelectorAll('#chat-run-list [data-conf="run-list-item"]'));
      const bad = rows.filter((n) => {
        const rr = n.getBoundingClientRect();
        return n.tagName !== "A" || Math.abs(rr.width - pr.width) > 1 ||
          rr.height < 34 || rr.bottom > innerH + 0.5;
      }).length;
      row(screen, state, "chat-rail-rows-are-picks",
        "every rail row the run-page anchor, the pane's full width, its 34 px row, inside the fold",
        rows.length + " rows off=" + bad + " pane=" +
          (pr ? pr.width.toFixed(2) + "w" : "-") + " first=" +
          (rows.length ? rows[0].getBoundingClientRect().width.toFixed(2) : "-"),
        !!pr && rows.length >= 2 && bad === 0);
      // CDT-763-F4 (ruling T18, driver item CHAT): the halt card's head names
      // the key once — the key cell in t2 on the row's own 400 over the
      // subject, on one line. The bold "CDT-671 · Progress…" composite is the
      // fault this measures (chief-linear today.html:13 is the head's shape).
      const heads = Array.from(document.querySelectorAll(".notice-head"));
      const headLine = heads.length
        ? parseFloat(getComputedStyle(heads[0]).lineHeight) : NaN;
      const headOff = heads.filter((h) => {
        const key = h.querySelector(".notice-key");
        const sub = h.querySelector(".notice-subject");
        const hc = h.getBoundingClientRect();
        return !key || !sub ||
          !/^(CDT-\d+|probe)$/.test(key.textContent.trim()) ||
          !sub.textContent.trim() ||
          getComputedStyle(key).fontWeight !== "400" ||
          h.textContent.indexOf("·") >= 0 ||
          (!Number.isNaN(headLine) && hc.height > headLine * 1.6);
      }).length;
      row(screen, state, "notice-head-key-once",
        "the head: the key cell (CDT-nnn/probe) on the 400, the subject beside it, one line, no composite",
        heads.length + " heads off=" + headOff + " key=" +
          (heads.length && heads[0].querySelector(".notice-key")
            ? heads[0].querySelector(".notice-key").textContent.trim() + " fw=" +
              getComputedStyle(heads[0].querySelector(".notice-key")).fontWeight : "-"),
        heads.length >= 1 && headOff === 0);
      // CDT-763-F4 (ruling L9/T13/T18, driver item CHAT: "Resume, Retry, Show
      // session output, Stop run last"): the card's verb row is the G6 order on
      // the served page, the fixed slot before the stop word, the stop word
      // last, in the ghost, and wearing the surface's word.
      const nv = Array.from(document.querySelectorAll(".notice-verbs > button"));
      const nvg = g6Verbs(nv, ["Show session output"]);
      row(screen, state, "notice-verbs-are-the-g6-order",
        "Resume, Retry, Show session output, then \"Stop run\" last in the ghost",
        nv.length + " verbs " + nvg.words + " faults=" +
          (nvg.faults.length ? nvg.faults.join("; ") : "0"),
        nv.length >= 2 && nvg.faults.length === 0 &&
          nv[nv.length - 1].textContent.trim() === "Stop run");
    }
    // CDT-868 AC5: the Console page is gone, and with it the picked pane's own
    // acts row. The g6 verb order the runs surfaces obey is witnessed on the run
    // detail's acts row above, and on the drawer's verbs inside the list mode.
    if (place() === "runs/board") {
      // The board shrinks with the remaining width and stays off the fold's
      // top edge; its columns grow downward and the page scrolls vertically
      // by the board's own design (CDT-715-C4 r3), so the columns assert
      // their width and their start, never their reach past the fold.
      let worstRight = 0;
      let firstTop = null;
      const shown = [];
      document.querySelectorAll(".kanban-column").forEach((col) => {
        const r = visible(col);
        if (!r) return;
        shown.push(col.dataset.band);
        worstRight = Math.max(worstRight, r.right);
        if (firstTop === null) firstTop = r.top;
      });
      // CDT-868 AC8 (which supersedes CDT-809 AC4): the board draws the page's
      // four shared bands as its columns — Needs you, Running, Suspended, Done —
      // on every shared filter, the empty band included. The band table is the
      // page's own (window.BOARD_BANDS), so the lane mirrors no shape of its own.
      const BANDS = (window.BOARD_BANDS || []).map((row) => row[0]);
      const inOrder = BANDS.length === 4 && shown.length === BANDS.length &&
        BANDS.every((b, i) => shown[i] === b);
      row(screen, state, "kanban-columns-shrink",
        "4 band columns in the shared order, right <= " + innerW,
        shown.length + " cols (" + shown.join(",") + "), right=" + worstRight.toFixed(2),
        inOrder && worstRight <= innerW + 0.5);
      row(screen, state, "kanban-columns-start-inside",
        "the first column starts inside the viewport",
        firstTop === null ? "absent" : firstTop.toFixed(2),
        firstTop !== null && firstTop < innerH);
      // CDT-763-F3 (QA P3, the driver's round-3 word on BOARD): the card's top
      // line is the artboard's id and host alone — no state word beside the id,
      // because the icon line under the title already carries the reading
      // (kanban.html:13-14).
      const cards = Array.from(document.querySelectorAll(".kanban-card"));
      const wordy = cards.filter((n) => {
        const top = n.querySelector(".kanban-card-top");
        if (!top) return true;
        return Array.from(top.children).some((c) =>
          !c.classList.contains("kanban-ticket") &&
          !c.classList.contains("kanban-host"));
      }).length;
      const silent = cards.filter((n) => {
        const bot = n.querySelector(".kanban-meta");
        return !bot || !bot.querySelector("svg") || !bot.textContent.trim();
      }).length;
      row(screen, state, "kanban-card-top-carries-no-state-word",
        "the top line is id + host only; the icon line carries the state",
        cards.length + " cards wordy=" + wordy + " silent-bot-line=" + silent,
        cards.length >= 2 && wordy === 0 && silent === 0);
      // CDT-763-F3 (QA P3, ruling T3 / driver item G5 "same sizes"): the
      // board's filter chips, state toggles, and head verbs all wear the one
      // .b box, so every control on the board matches every other screen's.
      const controls = Array.from(document.querySelectorAll('.runs-head .b'));
      const box = controls.map((n) => n.getBoundingClientRect().height);
      const offBox = box.filter((h) => Math.abs(h - 26) > 0.5).length;
      row(screen, state, "kanban-controls-ride-the-b-height",
        "every head verb: 26 px, the .b box",
        controls.length + " controls h=" +
          (box.length ? box[0].toFixed(2) : "-") + " off=" + offBox,
        controls.length >= 2 && offBox === 0);
      // CDT-868 AC3/AC8: the shared filter's value chips and the mode tabs ride
      // one box — the head's 24 px tab box — on every mode of the page.
      const chips = Array.from(document.querySelectorAll(
        '.runs-head .runs-chip, .runs-head .page-modes .tab'));
      const cbox = chips.map((n) => n.getBoundingClientRect().height);
      const cOff = cbox.filter((h) => Math.abs(h - 24) > 0.5).length;
      row(screen, state, "runs-chips-ride-the-tab-height",
        "every head chip and mode tab: 24 px, the tab box",
        chips.length + " chips h=" +
          (cbox.length ? cbox[0].toFixed(2) : "-") + " off=" + cOff,
        chips.length >= 5 && cOff === 0);
    }
    if (document.body.dataset.view === "summary") {
      const verb = document.getElementById("summary-run-ticket");
      const r = verb && visible(verb);
      row(screen, state, "run-verb-inside",
        "summary-run-ticket bottom <= " + innerH,
        r ? r.bottom.toFixed(2) : "absent", !!r && r.bottom <= innerH + 0.5);
      // CDT-763-F3 (ruling T9): the Today head is the artboard's headline
      // alone — the "After CDT-672" sub line retires with its element.
      const lead = document.getElementById("summary-headline");
      const lr = lead && visible(lead);
      const lfs = lead ? parseFloat(getComputedStyle(lead).fontSize) : NaN;
      const subs = document.querySelectorAll(".summary-view .sub, #summary-sub").length;
      row(screen, state, "today-head-is-the-headline-alone",
        "no sub line under the headline, the headline at most two lines",
        "subs=" + subs + " lead=" +
          (lr ? lr.height.toFixed(2) + " fs=" + (Number.isNaN(lfs) ? "-" : lfs.toFixed(2)) : "absent"),
        !!lr && subs === 0 && !Number.isNaN(lfs) && lr.height <= lfs * 3.2);
      // CDT-763-F4 (ruling L9, driver item TODAY: "the stalled CDT-671 card lost
      // Resume — must show Resume primary + Details"): the card's one verb slot
      // is a constructive verb in the fill, and the gate's verbs it does draw
      // read the G6 order. The gate's array order led with Stop, and the stalled
      // card shipped a lone Stop ghost — the fault this measures.
      const cards = Array.from(document.querySelectorAll(
        "#summary-needs .summary-card"));
      const badCards = cards.filter((c) => {
        const verbs = Array.from(c.querySelectorAll(
          ".summary-card-actions > button[data-verb]"));
        const g = g6Verbs(verbs, []);
        return verbs.length === 0 || g.faults.length > 0 ||
          verbs[0].dataset.verb === "stop" ||
          !verbs[0].classList.contains("p") ||
          !c.querySelector(".summary-card-actions > button:not([data-verb])");
      }).length;
      // The served reading the driver named (round 4, TODAY): the stalled run's
      // card answers with Resume. The card carries the state the page read, so
      // the halted card's one verb is pinned to the resume word — the pre-fix
      // bytes shipped a lone Stop ghost there, and a reversed order ships Retry.
      const stalled = cards.filter((c) => c.dataset.state === "halted" ||
        c.dataset.state === "stalled");
      const stalledFirst = stalled.map((c) => {
        const v = c.querySelector(".summary-card-actions > button[data-verb]");
        return v ? v.dataset.verb : "none";
      });
      const stalledOff = stalledFirst.filter((v) => v !== "resume").length;
      row(screen, state, "today-card-primary-is-constructive",
        "every needs card: a constructive verb in the fill leads, then Details, the gate verbs in order; the stalled card's verb is resume",
        cards.length + " cards off=" + badCards + " stalled=" +
          stalled.length + "/" + stalledFirst.join(",") + " first=" +
          (cards.length ? Array.from(cards[0].querySelectorAll(
            ".summary-card-actions > button")).map((b) =>
              b.textContent + "[" + b.className.replace("summary-act ", "") +
              "]").join(" ") : "-"),
        cards.length >= 1 && badCards === 0 && stalled.length >= 1 &&
          stalledOff === 0);
    }
    // CDT-763-F3 (ruling T5): the needs home is the artboard's page — the h1
    // at the head's own padding (rail + 20 px, needs.html:20, so 244 at the
    // 224 px rail and 80 at the collapsed one) and the list pane's border
    // running the full triage row down to the fold (needs.html:21).
    if (document.body.dataset.view === "triage") {
      const h1 = document.querySelector(".inbox-title-h");
      const hr = h1 && visible(h1);
      const wantLeft = rail.right + 20;
      row(screen, state, "needs-h1-at-head-padding",
        "h1.left == rail.right + 20 (" + wantLeft.toFixed(0) + ") ±2",
        hr ? hr.left.toFixed(2) : "absent",
        !!hr && Math.abs(hr.left - wantLeft) <= 2);
      const pane = document.getElementById("inbox");
      const rowBox = document.getElementById("triage");
      const pr = pane && visible(pane);
      const rr = rowBox && visible(rowBox);
      row(screen, state, "needs-list-pane-full-height",
        "the inbox pane fills the triage row to the fold " + innerH,
        pr && rr ? "pane " + pr.height.toFixed(2) + " / row " +
          rr.height.toFixed(2) + " / bottom " + pr.bottom.toFixed(2) : "absent",
        !!pr && !!rr && Math.abs(pr.height - rr.height) <= 1 &&
          pr.bottom >= innerH - 1);
      // The note box is the artboard's visible textarea (needs.html:30): it
      // paints inside the decision pane, at the pane's own column width.
      const dec = document.getElementById("decision");
      const note = document.getElementById("decision-steer-text");
      const dr = dec && visible(dec);
      const nr = note && visible(note);
      row(screen, state, "needs-note-box-in-the-pane",
        "the note box paints inside the decision pane",
        nr && dr ? "box " + nr.width.toFixed(2) + "x" + nr.height.toFixed(2) +
          " at " + nr.left.toFixed(0) + " / pane " + dr.width.toFixed(2) : "absent",
        !!nr && !!dr && nr.width >= dr.width - 64 && nr.left >= dr.left - 0.5 &&
          nr.right <= dr.right + 0.5);
      // CDT-763-F4 (ruling T17): the output pane is the journal's tail — it ends
      // on its last journal line. The decoration line the pane appended under the
      // tail ("— tail —") is not the artboard's (needs.html:30) and retires.
      const outp = document.getElementById("decision-output");
      const outLines = outp ? outp.querySelectorAll(".line").length : 0;
      const outMetas = outp ? outp.querySelectorAll(".out-meta").length : 0;
      row(screen, state, "needs-output-carries-no-tail-note",
        "the output pane's last child is its last journal line",
        (outp ? outp.children.length : "-") + " children, lines=" + outLines +
          " metas=" + outMetas + " last=" +
          (outp && outp.lastElementChild ? outp.lastElementChild.className + ":" +
            outp.lastElementChild.textContent.trim().slice(0, 24) : "-"),
        !!outp && outLines >= 1 && outMetas === 0 && outp.children.length === outLines);
    }
    // CDT-763-F3 (ruling T6): the runs det pane is the artboard's prop list —
    // one label cell and one value cell per fact (runs.html:25) — its note box
    // sits on the pane's own text column, and the head's Filter ghost sits
    // left of the Run-ticket verb (runs.html:12).
    if (place() === "runs/list") {
      const facts = document.getElementById("board-drawer-facts");
      const labels = facts ? Array.from(facts.querySelectorAll("dt")) : [];
      const values = facts ? Array.from(facts.querySelectorAll("dd")) : [];
      const col = labels.length ? labels[0].getBoundingClientRect().left : NaN;
      // Every cell is a grid cell: each label starts on the label column and
      // every value starts one 96 px column to its right. A wrapper box puts
      // the pair's value back on the label column, so this reads every cell —
      // not just the first, which the Status row draws flat.
      const lefts = (ns) => ns.map((n) => n.getBoundingClientRect().left);
      const offLabels = lefts(labels).filter((l) => Math.abs(l - col) > 2);
      const offValues = lefts(values).filter((l) => Math.abs(l - col - 96) > 2);
      row(screen, state, "det-props-label-value-rows",
        "every label on the label column, every value 96 px right",
        labels.length + " labels/" + values.length + " values, col=" +
          (Number.isNaN(col) ? "-" : col.toFixed(2)) + " off=" +
          (offLabels.length + offValues.length),
        labels.length >= 4 && labels.length === values.length &&
          offLabels.length === 0 && offValues.length === 0);
      const note = document.getElementById("board-drawer-steer-text");
      const nr = note && visible(note);
      row(screen, state, "det-note-box-on-the-text-column",
        "the note box starts on the label column " +
          (Number.isNaN(col) ? "-" : col.toFixed(2)) + " ±1",
        nr ? nr.left.toFixed(2) : "absent",
        !!nr && !Number.isNaN(col) && Math.abs(nr.left - col) <= 1);
      // CDT-763-F3 (QA P3, driver item RUNS "note box aligns pane left edge"):
      // the artboard draws the pane as the 368 px column flush to the page's
      // right edge, padded 18 px 20 px, with the note box at the pane's full
      // content width (chief-linear/runs.html:26, ui.css:49 and :58). The pane
      // position is client-width bound — the artboard measures 933 at a 1280
      // client and 948 at 1295 — so the row reads the pane's own formula.
      const det = document.getElementById("board-drawer");
      const dbr = det && visible(det);
      const clientW = document.documentElement.clientWidth;
      row(screen, state, "det-pane-and-note-box-ride-the-artboard",
        "pane 368 px flush right, note box on its 20 px content edge",
        dbr && nr ? "pane " + dbr.width.toFixed(2) + " " +
          dbr.left.toFixed(2) + ".." + dbr.right.toFixed(2) + "/" + clientW +
          " note " + nr.left.toFixed(2) + " w=" + nr.width.toFixed(2) : "absent",
        !!dbr && !!nr && Math.abs(dbr.width - 368) <= 1 &&
          Math.abs(dbr.right - clientW) <= 1 &&
          Math.abs(nr.left - (dbr.left + 20)) <= 1 &&
          Math.abs(nr.width - (dbr.width - 41)) <= 1);
      const filter = document.getElementById("runs-filter-toggle");
      const verb = document.getElementById("runs-run-ticket");
      const fr = filter && visible(filter);
      const vr2 = verb && visible(verb);
      row(screen, state, "runs-filter-left-of-run-ticket",
        "the Filter ghost sits left of Run ticket, one row, inside the fold",
        fr && vr2 ? "filter.right=" + fr.right.toFixed(1) +
          " verb.left=" + vr2.left.toFixed(1) + " tops=" +
          (fr.top - vr2.top).toFixed(1) : "absent",
        !!fr && !!vr2 && fr.right <= vr2.left + 0.5 &&
          Math.abs(fr.top - vr2.top) <= 2 && fr.bottom <= innerH + 0.5);
      // CDT-763-F4 (ruling T14, driver item RUNS): the row is the artboard's
      // six cells — the state icon, the key, the title, the status word, the
      // host chip, the age (chief-linear runs.html:8) — the status cell wearing
      // the run's own reading ahead of the chip, on the artboard's fixed 38 px
      // row (ui.css:41; the driver's 40 px reads row plus border). The F3
      // ruling T9 clause that shed the column retires with this row.
      const rows2 = Array.from(document.querySelectorAll(".board-row"));
      const cellWord = (n) => Array.from(n.children).map((c) =>
        (c.getAttribute("class") || c.tagName).split(/\s+/)[0]);
      const CELL_ORDER = ["svg", "board-id", "board-title", "board-state",
        "chip", "board-age"];
      const offCells = rows2.filter((n) => {
        const got = cellWord(n).filter((w) => CELL_ORDER.indexOf(w) >= 0);
        const want = CELL_ORDER.filter((w) => got.indexOf(w) >= 0);
        return got.join(",") !== want.join(",") ||
          got.indexOf("board-state") < 0;
      }).length;
      const metas = rows2.map((n) => n.querySelector(".board-state")).filter(Boolean);
      const wordy = metas.filter((n) => !n.textContent.trim()).length;
      const chipOrder = rows2.filter((n) => {
        const m = n.querySelector(".board-state");
        const chip = n.querySelector(".chip");
        if (!m || !chip) return false;
        return m.getBoundingClientRect().right > chip.getBoundingClientRect().left + 0.5;
      }).length;
      row(screen, state, "board-row-status-cell-before-the-chip",
        "every row: icon, id, title, status word, chip, age — the status cell non-empty and ahead of the chip",
        rows2.length + " rows cellsOff=" + offCells + " metas=" + metas.length +
          " empty=" + wordy + " behindChip=" + chipOrder + " first='" +
          (metas.length ? metas[0].textContent.trim() : "-") + "'",
        rows2.length >= 2 && offCells === 0 && metas.length === rows2.length &&
          wordy === 0 && chipOrder === 0);
      const rowBoxes = rows2.map((n) => n.getBoundingClientRect());
      const offHeight = rowBoxes.filter(
        (r) => Math.abs(r.height - 38) > 0.5).length;
      row(screen, state, "board-row-is-the-artboards-38px-row",
        "every row 38 px tall (ui.css:41, the artboard's row)",
        rowBoxes.length + " rows h=" +
          (rowBoxes.length ? rowBoxes[0].height.toFixed(2) : "-") +
          " off=" + offHeight,
        rowBoxes.length >= 2 && offHeight === 0);
      // CDT-763-F3 (QA P3, driver item G1 "the id never wraps"): the key cell
      // is the artboard's fixed 62 px column (runs.html:7) on one line, so a
      // long key clips at the cell edge and the row keeps its height.
      const ids = rows2.map((n) => n.querySelector(".board-id")).filter(Boolean);
      const idBoxes = ids.map((n) => n.getBoundingClientRect());
      const idLine = ids.length
        ? parseFloat(getComputedStyle(ids[0]).lineHeight) : NaN;
      const idWrapped = idBoxes.filter(
        (r) => !Number.isNaN(idLine) && r.height > idLine * 1.6).length;
      row(screen, state, "board-id-cell-fixed-one-line",
        "every key cell: 62 px wide, nowrap, one line",
        ids.length + " cells w=" +
          (idBoxes.length ? idBoxes[0].width.toFixed(2) : "-") + " wrap=" +
          (ids.length ? getComputedStyle(ids[0]).whiteSpace : "-") +
          " wrapped=" + idWrapped,
        ids.length >= 2 && ids.length === rows2.length && !Number.isNaN(idLine) &&
          getComputedStyle(ids[0]).whiteSpace === "nowrap" &&
          idBoxes.every((r) => Math.abs(r.width - 62) <= 1) && idWrapped === 0);
    }
    // CDT-763-F3 (ruling T6, driver item RUN DETAIL "timestamps never wrap"):
    // the activity row's clock cell is the artboard's 64 px column, one line
    // tall (RunDetail.dc.html:47 names the width in its own grid). CDT-870 AC1:
    // the run detail is the overlay over the Runs page, so the gate rides the
    // overlay's open state, not a view of its own.
    if (document.body.dataset.runDetail === "open") {
      const ts = document.querySelector("#detail-events .ts");
      const tr = ts && visible(ts);
      const lead = ts ? parseFloat(getComputedStyle(ts).lineHeight) : NaN;
      row(screen, state, "detail-time-cell-one-line",
        "the 64 px clock cell never wraps (one line)",
        tr ? "w=" + tr.width.toFixed(2) + " h=" + tr.height.toFixed(2) +
          " line=" + (Number.isNaN(lead) ? "-" : lead.toFixed(2)) : "absent",
        !!tr && Math.abs(tr.width - 64) <= 1 && !Number.isNaN(lead) &&
          tr.height <= lead * 1.6);
      // CDT-763-F4 (ruling T15, driver item RUN DETAIL "steer input uses the
      // system's 13px type, today larger"): the field lost to the page's generic
      // input rule and wore .88rem (14.08 px) with the 10 px radius and the
      // --field fill. The computed reading is the system's.
      const field = document.getElementById("steer-text");
      const fr = field && visible(field);
      const fcs = field ? getComputedStyle(field) : null;
      // The tokens as the browser resolves them: a token string is not a
      // colour, so the reference colours are read off a throwaway probe.
      const ref = document.createElement("div");
      ref.style.cssText = "display:none;border:1px solid var(--line2);background:var(--app)";
      document.body.appendChild(ref);
      const rcs = getComputedStyle(ref);
      const line2 = rcs.borderTopColor, appFill = rcs.backgroundColor;
      ref.remove();
      row(screen, state, "steer-field-is-the-systems-13px",
        "the steer field: 13px / 1.4, the 6px radius, the line2 border, the app fill",
        fcs ? "fs=" + fcs.fontSize + " lh=" + fcs.lineHeight +
          " radius=" + fcs.borderRadius + " border=" + fcs.borderTopColor +
          "/" + line2 + " bg=" + fcs.backgroundColor + "/" + appFill +
          " w=" + (fr ? fr.width.toFixed(2) : "-") : "absent",
        !!fcs && fcs.fontSize === "13px" &&
          Math.abs(parseFloat(fcs.lineHeight) - 13 * 1.4) <= 0.6 &&
          fcs.borderRadius === "6px" && fcs.borderTopColor === line2 &&
          fcs.backgroundColor === appFill);
    }
    // CDT-763-F3 (ruling T7): the timeline head is the shared chief-linear bar
    // (ui.css:27), the label column is the artboard's fixed 260 px with the
    // track filling the rest, the bar's box never leaves its track, and the id
    // cell is the 64 px column on the row's own 400 (timeline.html:20-25).
    if (place() === "runs/timeline") {
      const head = document.querySelector(".runs-head");
      const hr = head && visible(head);
      const hcs = head ? getComputedStyle(head) : null;
      // CDT-868 AC1/AC6: the timeline mode rides the page's ONE head, and the
      // head's title is the shared page title (the view's own
      // [data-conf="timeline-title"] retired with the separate page). The law
      // is unchanged — the title sits on the bar's centre line.
      const title = head.querySelector(".page-title");
      const tr2 = title && visible(title);
      const meta = document.getElementById("timeline-count");
      const mr = meta && visible(meta);
      // CDT-867 AC2: the runs head opens with the breadcrumb, so the 20 px
      // inset belongs to the head's first painted item and the page title
      // rides the bar's centre line beside it (runs-timeline.html:20).
      const lead = head && head.querySelector(".page-crumb, .page-title");
      const lr = lead && visible(lead);
      const centreOff = (tr2 && hr)
        ? (tr2.top + tr2.height / 2) - (hr.top + hr.height / 2) : NaN;
      // CDT-867 AC2: the head's acts row ends the bar, so the right inset
      // belongs to the Run a ticket verb and the view's data line sits clear
      // of it (runs-timeline.html:20 — .sp, then .acts).
      const act = head && head.querySelector("[data-run-ticket-open]");
      const ar = act && visible(act);
      row(screen, state, "timeline-head-is-the-shared-head",
        "44 px bar, the head's first item on the 20 px inset, the title on the bar's centre line, 1 px rule, the verb on the 16 px right inset, the data line clear of it",
        hr ? "h=" + hr.height.toFixed(2) +
          " lead=" + (lr ? (lr.left - hr.left).toFixed(2) : "-") +
          " title.mid=" + (Number.isNaN(centreOff) ? "-" : centreOff.toFixed(2)) +
          " rule=" + hcs.borderBottomWidth +
          " verb.right=" + (ar ? ar.right.toFixed(2) : "-") +
          "/" + (hr ? (hr.right - 16).toFixed(2) : "-") +
          " meta=" + (mr && ar ? (mr.right <= ar.left ? "clear" : "over") : "-") : "absent",
        !!hr && !!lr && !!tr2 && !!mr && !!ar && Math.abs(hr.height - 44) <= 0.5 &&
          Math.abs(lr.left - hr.left - 20) <= 1 && Math.abs(centreOff) <= 1 &&
          hcs.borderBottomWidth === "1px" && Math.abs(ar.right - (hr.right - 16)) <= 1 &&
          mr.right <= ar.left);

      const lanes = Array.from(document.querySelectorAll(".timeline-lane"));
      const frame = document.querySelector(".timeline-frame");
      const fr = frame && visible(frame);
      const offLabel = lanes.filter((l) =>
        Math.abs(l.querySelector(".timeline-run").getBoundingClientRect().width - 260) > 0.5).length;
      const offTrack = lanes.filter((l) => {
        const run = l.querySelector(".timeline-run").getBoundingClientRect();
        const tk = l.querySelector(".timeline-track").getBoundingClientRect();
        return Math.abs(tk.left - run.right) > 0.5;
      }).length;
      const lastTrack = lanes.length
        ? lanes[lanes.length - 1].querySelector(".timeline-track").getBoundingClientRect() : null;
      // CDT-763-F5 (driver item Timeline): the plot keeps the artboard's right
      // margin — the track ends 24 px inside the chart's right edge, so no bar
      // can paint on the viewport's edge.
      row(screen, state, "timeline-label-column-260",
        "260 px label column, the track fills the rest to the chart's edge less its 24 px inset",
        lanes.length + " lanes off=" + offLabel + "/" + offTrack + " track.right=" +
          (lastTrack && fr ? lastTrack.right.toFixed(2) + "/" +
            (fr.right - 24).toFixed(2) : "-"),
        lanes.length >= 2 && offLabel === 0 && offTrack === 0 && !!lastTrack &&
          !!fr && Math.abs(lastTrack.right - (fr.right - 24)) <= 1);

      timelinePlotRows(screen, state);

      const keys = lanes.map((l) => l.querySelector(".timeline-ticket"));
      const klead = keys.length ? parseFloat(getComputedStyle(keys[0]).lineHeight) : NaN;
      const badKeys = keys.filter((k) => {
        const kr = k.getBoundingClientRect();
        return Math.abs(kr.width - 64) > 1 ||
          getComputedStyle(k).fontWeight !== "400" ||
          (!Number.isNaN(klead) && kr.height > klead * 1.6);
      }).length;
      row(screen, state, "timeline-key-cell-64-one-line",
        "the id cell: 64 px, weight 400, one line",
        keys.length + " keys off=" + badKeys + " w=" +
          (keys.length ? keys[0].getBoundingClientRect().width.toFixed(2) : "-") +
          " fw=" + (keys.length ? getComputedStyle(keys[0]).fontWeight : "-"),
        keys.length >= 2 && badKeys === 0);

      // CDT-763-F3 (QA P3): the title cell is the artboard's label column's
      // remainder (timeline.html:20 — 260 px less its 40 px padding, the 14 px
      // icon, two 10 px gaps, and the 64 px id = 122 px) on the row's own
      // 13 px, and its overflow is the artboard's ellipsis, never a hard cut.
      const subs = lanes.map((l) => l.querySelector(".timeline-subject"));
      const subBoxes = subs.map((n) => n.getBoundingClientRect());
      const subOff = subs.filter((n, i) => {
        const c = getComputedStyle(n);
        return parseFloat(c.fontSize) !== 13 || c.textOverflow !== "ellipsis" ||
          Math.abs(subBoxes[i].width - 122) > 1;
      }).length;
      row(screen, state, "timeline-title-cell-122-13px",
        "the title cell: 122 px, 13 px, ellipsis (no hard cut)",
        subs.length + " titles off=" + subOff + " w=" +
          (subBoxes.length ? subBoxes[0].width.toFixed(2) : "-") + " fs=" +
          (subs.length ? getComputedStyle(subs[0]).fontSize : "-") + " clip=" +
          (subs.length ? getComputedStyle(subs[0]).textOverflow : "-"),
        subs.length >= 2 && subOff === 0);
    }
  }

  // QA r3 F3: the collapse control itself — the box must carry height and
  // sit inside the fold (F1's regression class), and a real hit at the box's
  // own center must resolve to the control, so the control that draws but
  // answers no pointer bites too.
  function railRows(screen) {
    // CDT-763-F2 (T10, re-derived from a measured run of the chief-linear
    // rail): the shared rail's own rows — the 29 px item pitch (the 28 px
    // row plus its 1 px margin, ui.css nav a), the brand mark's centre at
    // y 26 (10 px rail padding + 6 px .brand padding + half the 20 px
    // mark), and the Collapse control sharing the foot row with the node
    // line. Expanded state only: the collapsed rail folds the labels and
    // keeps the 40 px glyph boxes.
    const items = document.querySelectorAll(".viewnav button");
    const pitches = [];
    for (let i = 1; i < items.length; i += 1) {
      // The pitch rides within a section: the Summary label between the
      // two groups pays its own padding, so only adjacent-sibling button
      // pairs are the rail's row pitch.
      if (items[i].previousElementSibling !== items[i - 1]) continue;
      const a = items[i - 1].getBoundingClientRect();
      const b = items[i].getBoundingClientRect();
      pitches.push(b.y - a.y);
    }
    const pitchOk = pitches.length > 0 &&
      pitches.every((p) => Math.abs(p - 29) <= 2);
    row(screen, "expanded", "rail-item-pitch-29", "29 px",
      pitches.length
        ? [...new Set(pitches.map((p) => p.toFixed(1)))].join(",") + " px"
        : "absent",
      pitchOk);
    const glyph = document.querySelector(".brand-glyph");
    const g = glyph && visible(glyph);
    const cy = g ? g.y + g.height / 2 : NaN;
    row(screen, "expanded", "logo-y-26", "centre y 26",
      Number.isNaN(cy) ? "absent" : cy.toFixed(1),
      !Number.isNaN(cy) && Math.abs(cy - 26) <= 2);
    const conn = document.getElementById("conn");
    const toggle = document.getElementById("sidebar-toggle");
    const cr = conn && visible(conn);
    const tr = toggle && visible(toggle);
    // The row predicate is centre-to-centre: the foot centres its children,
    // and the control's 28 px box and the line's 17 px text box top out 5.6
    // px apart while their centres land on the same row.
    row(screen, "expanded", "collapse-row-position",
      "the Collapse control shares the foot row with the node line",
      tr && cr ? "toggle.cy=" + (tr.y + tr.height / 2).toFixed(1) +
        " conn.cy=" + (cr.y + cr.height / 2).toFixed(1) : "absent",
      !!(tr && cr) &&
        Math.abs((tr.y + tr.height / 2) - (cr.y + cr.height / 2)) <= 2);
  }

  // CDT-763-F3 (the driver's Phone item — status icons, not grey dots): the
  // needs hero leads with the system's state icon, the same law the run rows
  // carry (needs.html:11, phone.html:14 draw the 14 px glyph in that slot).
  // The hero lives on the triage view, so the block rides the page's own
  // showView pathway (the one measure.js uses), measures the glyph, and puts
  // the screen's own view back.
  function phoneHeroRows(screen, state) {
    const back = document.body.dataset.view;
    window.showView("triage");
    const card = document.getElementById("mobile-top");
    const open = !!card && !!visible(card);
    const icons = card
      ? Array.from(card.querySelectorAll('[data-conf="run-status-dot"]')) : [];
    const good = icons.filter((n) => {
      const b = n.getBoundingClientRect();
      return n.tagName.toLowerCase() === "svg" &&
        Math.abs(b.width - 14) <= 0.5 && Math.abs(b.height - 14) <= 0.5 &&
        getComputedStyle(n).backgroundColor === "rgba(0, 0, 0, 0)";
    });
    const rect = icons[0] ? icons[0].getBoundingClientRect() : null;
    const dots = document.querySelectorAll(".mobile-top-dot").length;
    row(screen, state, "phone-hero-state-icon",
      "the open hero leads with one 14 px state icon, no grey dot",
      (open ? "open" : "closed") + ", " + icons.length + " icons, " +
        good.length + " ok, " + dots + " grey dots: " +
        (icons[0] ? icons[0].tagName.toLowerCase() + " " +
          (rect ? rect.width.toFixed(0) + "x" + rect.height.toFixed(0) : "-") + " " +
          getComputedStyle(icons[0]).backgroundColor : "-"),
      open && icons.length === 1 && good.length === icons.length && dots === 0);
    window.showView(back);
  }

  function toggleRows(screen, state) {
    const toggle = document.getElementById("sidebar-toggle");
    if (!toggle) {
      fail("geometry: the page carries no #sidebar-toggle");
      return;
    }
    const r = toggle.getBoundingClientRect();
    const innerH = window.innerHeight;
    row(screen, state, "toggle-visible",
      "the control has height and sits inside the fold",
      "h=" + r.height.toFixed(2) + ", bottom=" + r.bottom.toFixed(2) + "/" +
        innerH,
      r.height > 0 && r.bottom <= innerH + 0.5);
    const cx = r.left + r.width / 2;
    const cy = r.top + r.height / 2;
    const hit = document.elementFromPoint(cx, cy);
    const owned = !!hit && (hit === toggle || toggle.contains(hit));
    row(screen, state, "toggle-hit-test",
      "the control's own center hit resolves to the control",
      owned ? desc(hit) : (hit ? desc(hit) : "null"),
      owned);
  }

  (async () => {
    try {
      await whenSettled();
      await drain(4);
      foldHarnessPres();
      const screen = conf.screen || "";
      // The staged screen is the composition (measureState's reading): at the
      // phone's width app.js marks a desktop view mobile too.
      const phone = screen === "Phone";
      // CDT-763-F3 (N3): the 390 px frame carries no rail rows for any screen —
      // the rail is the page's top bar there, so the rail's desktop boxes and
      // the page's own toggle have nothing to measure.
      const railless = phone || window.innerWidth === 390;
      measureState(screen, phone ? "phone" : (railless ? "phone-390" : "expanded"));
      // The phone's hero is the triage view's, so its rows ride the view
      // switch after the screen's own state has measured. They emit at the
      // phone's own 390 px alone: the clamped 500 px window folds every
      // .mobile-only box (the phone layout is the 390 media block), so the
      // hero has no box to measure there.
      if (phone && window.innerWidth === 390) phoneHeroRows(screen, "phone");
      if (!railless) {
        railRows(screen);
        toggleRows(screen, "expanded");
      }
      // The page's own pathway: the foot's control flips the rail, so the
      // collapsed measurement rides the same attribute the operator's click
      // sets.
      const toggle = document.getElementById("sidebar-toggle");
      if (!toggle && !railless) {
        fail("geometry: the page carries no #sidebar-toggle");
      } else if (toggle && !railless) {
        toggle.click();
        await drain(4);
        measureState(screen, "collapsed");
        toggleRows(screen, "collapsed");
      }
    } catch (err) {
      fail("geometry: " + (err && err.message ? err.message : String(err)));
    }
    el("conf-geometry", JSON.stringify({ screen: conf.screen || "", rows: rows }));
  })();
})();
