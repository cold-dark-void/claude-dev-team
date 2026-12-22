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
      // CDT-890 AC5: a desktop view that maps into the phone frame answers
      // the computed-DOM token audit there too.
      if (conf.audit === true) dsTokRows(screen, state);
      return;
    }

    // CDT-763-C12 (R3): the pairwise painted-box overlap gate.
    overlapRows(screen, state);

    if (phone) {
      // CDT-872 AC4: at phone width the shell's header IS the page's nav — one
      // fixed bottom bar, wide, at the foot, one row tall — and the rail's four
      // rows are the phone's only navigation. main pays no rail margin.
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
      // AC4: the rail row is the phone's nav, painted, across the foot, inside
      // the fold. The retired glass menu's tab bar never returns. "Across the
      // foot" reads the frame's own width: the bar spans it, less the padding
      // the shell pays.
      const nav = document.querySelector(".viewnav");
      const navRows = nav
        ? Array.from(nav.querySelectorAll("button[data-conf=\"sidebar-link\"]")) : [];
      const navBoxes = navRows.map((n) => visible(n)).filter(Boolean);
      const navStyle = nav ? getComputedStyle(nav) : null;
      const navBox = nav ? nav.getBoundingClientRect() : null;
      const navOff = [];
      if (!navStyle || navStyle.display === "none") navOff.push("nav=" +
        (navStyle ? navStyle.display : "absent"));
      if (navRows.length !== 4) navOff.push("rows=" + navRows.length);
      if (navBoxes.length !== 4) navOff.push("painted=" + navBoxes.length);
      // The rail spans the shell's foot: the bar fills the header's box, less
      // the padding the shell pays (the page gutter and the header's own 10 px).
      // A bar sized to its content — 208 px measured before this rule — leaves
      // the foot.
      if (navBox && navBox.width < rail.width - 40) navOff.push("w=" + navBox.width.toFixed(0));
      if (navBox && navBox.bottom > innerH + 0.5) navOff.push("bottom=" + navBox.bottom.toFixed(0));
      row(screen, state, "phone-rail-is-the-bottom-bar",
        "four painted rail rows, across the foot, inside the fold (CDT-872 AC4)",
        navRows.length + " rows, " + navBoxes.length + " painted" +
          (navBox ? ", w=" + navBox.width.toFixed(0) + ", bottom=" + navBox.bottom.toFixed(0) : "") +
          (navOff.length ? " off=" + navOff.join(",") : ""),
        navOff.length === 0);
      // AC4: the rail's aria-current mark is the phone's current-page rule. The
      // lane reads the page's own RAIL_ROW_ID table (Copy-extract) and ships no
      // copy of the shell's shape.
      // The mark is the page's own mapping: RAIL_ROW names the rail row a view
      // answers, RAIL_ROW_ID names that row's element id (Copy-extract — the
      // lane mirrors no copy of either table).
      const view = document.body.dataset.view;
      const railKey = (window.RAIL_ROW || {})[view] || view;
      const wantId = (window.RAIL_ROW_ID || {})[railKey] || "";
      const lit = navRows.filter((n) => n.getAttribute("aria-current") === "page");
      row(screen, state, "phone-rail-marks-the-page",
        "one rail row carries aria-current=\"page\", and it is the view's own row",
        lit.length + " lit" + (lit.length ? ": " + lit[0].id : "") +
          " want=" + (wantId || "none"),
        lit.length === 1 && (!wantId || lit[0].id === wantId));
      // CDT-763-F6 (driver item P1, kept by CDT-872): the phone's own verb stays
      // inside the page's document — the phone page scrolls by design.
      const verb = document.getElementById("summary-run-ticket");
      const r = verb && visible(verb);
      row(screen, state, "run-verb-in-page",
        "summary-run-ticket bottom <= page height",
        r ? r.bottom.toFixed(2) + "/" +
          document.documentElement.scrollHeight : "absent",
        !!r && r.bottom <= document.documentElement.scrollHeight + 0.5);
      // CDT-872 AC5: the phone's home is the Needs-you artboard — one halt card
      // per run that waits on the operator, each leading with the 14 px state
      // icon, the key cell over the title, and the run's own gate verbs. The
      // card set is measured on the view that owns it, and the lane puts the
      // screen's own view back.
      const back = view;
      window.showView("triage");
      const cards = Array.from(document.querySelectorAll(".phone-halt-card"));
      const wantCards = typeof inboxRows === "function" &&
        typeof waitsOnOperator === "function" && Array.isArray(runs)
        ? inboxRows(runs).filter(waitsOnOperator).length : -1;
      const cardIcons = Array.from(document.querySelectorAll(
        '.phone-halt-card [data-conf="run-status-dot"]'));
      const goodIcons = cardIcons.filter((n) => {
        const b = n.getBoundingClientRect();
        return n.tagName.toLowerCase() === "svg" &&
          Math.abs(b.width - 14) <= 0.5 && Math.abs(b.height - 14) <= 0.5 &&
          getComputedStyle(n).backgroundColor === "rgba(0, 0, 0, 0)";
      });
      row(screen, state, "phone-card-state-icon",
        "one 14 px state icon per halt card, no disc behind it (T10, AC5)",
        cards.length + " cards/" + wantCards + " rows, " + cardIcons.length +
          " icons, " + goodIcons.length + " ok",
        wantCards >= 1 && cards.length === wantCards &&
          cardIcons.length === cards.length && goodIcons.length === cardIcons.length);
      const cardKeys = Array.from(document.querySelectorAll(".phone-halt-key"));
      const okKeys = cardKeys.filter((n) => /^(CDT-\d+|probe)$/.test(n.textContent.trim()));
      const cardTitles = Array.from(document.querySelectorAll(".phone-halt-title"));
      const keyOrder = cards.filter((c) => {
        const k = c.querySelector(".phone-halt-key");
        const t = c.querySelector(".phone-halt-title");
        if (!k || !t) return false;
        return k.getBoundingClientRect().top <= t.getBoundingClientRect().top;
      }).length;
      row(screen, state, "phone-card-key-then-title",
        "the key cell (CDT-nnn/probe) leads every card over its title (phone-needs.html)",
        cardKeys.length + "/" + cards.length + " keys, " + okKeys.length + " ok, " +
          cardTitles.length + " titles, " + keyOrder + " ordered",
        cards.length > 0 && cardKeys.length === cards.length &&
          okKeys.length === cardKeys.length && cardTitles.length === cards.length &&
          keyOrder === cards.length);
      const verbRows = Array.from(document.querySelectorAll(".phone-halt-actions"));
      const verbOff = [];
      cards.forEach((c, i) => {
        const row2 = verbRows[i];
        if (!row2) { verbOff.push("row" + i + "=none"); return; }
        const btns = Array.from(row2.querySelectorAll("button.phone-halt-act"));
        const wantVerbs = typeof surfaceVerbs === "function" && Array.isArray(runs)
          ? surfaceVerbs(runs.find((x) => x.run_id === c.dataset.run) || {}).length : -1;
        if (wantVerbs >= 0 && btns.length !== wantVerbs) {
          verbOff.push("row" + i + "=" + btns.length + "/" + wantVerbs);
        }
        btns.forEach((b) => {
          if (b.getBoundingClientRect().height < 28) verbOff.push("h=" + b.textContent.trim());
          if (!b.dataset.verb) verbOff.push("noverb");
        });
      });
      row(screen, state, "phone-card-verb-row",
        "every halt card carries its gate verbs, one 28 px row, in the page's order (AC5, F6 P4)",
        verbRows.length + " rows off=" + (verbOff.length ? verbOff.slice(0, 3).join(",") : "none"),
        cards.length > 0 && verbRows.length === cards.length && verbOff.length === 0);
      // AC5: the Needs-you page's Run a ticket bar is the artboard's full-width
      // foot bar — fixed, edge to edge with the page's own insets, above the
      // rail. It is a .mobile-only box, so it paints at the phone's own 390 px
      // alone (ruling T2): the clamped 500 px window has no 390 artboard to
      // measure against, and check-geometry.sh names a frame that never measured
      // one as its own FAIL row.
      if (innerW === 390) {
        const bar = document.getElementById("mobile-run-ticket");
        const barBox = bar && visible(bar);
        const barStyle = bar ? getComputedStyle(bar) : null;
        const barOff = [];
        if (!barBox) barOff.push("hidden");
        if (barStyle && barStyle.position !== "fixed") barOff.push("pos=" + barStyle.position);
        if (barBox && (barBox.width < 340 || barBox.width > 390)) {
          barOff.push("w=" + barBox.width.toFixed(0));
        }
        if (barBox && barBox.bottom > innerH + 0.5) barOff.push("bottom=" + barBox.bottom.toFixed(0));
        row(screen, state, "phone-needs-bar-is-the-artboards-go",
          'the Needs-you bar is the fixed full-width "Run a ticket" foot (phone-needs.html, AC5)',
          (bar ? bar.textContent.trim() : "-") + " " +
            (barBox ? barBox.width.toFixed(0) + "w bottom=" + barBox.bottom.toFixed(0) : "-") +
            (barStyle ? " " + barStyle.position : "") +
            (barOff.length ? " off=" + barOff.join(",") : ""),
          barOff.length === 0 && !!bar && /Run a ticket/.test(bar.textContent));
      }
      window.showView(back);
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
        // of the desktop page's foot under the fold.
        const pageBox = document.querySelector("main").getBoundingClientRect();
        const pageFoot = document.querySelector("body > footer");
        const footState = pageFoot ? getComputedStyle(pageFoot).display : "absent";
        const pageOff = [];
        if (Math.abs(pageBox.width - 390) > 0.5) pageOff.push("w=" + pageBox.width.toFixed(2));
        if (Math.abs(pageBox.left) > 0.5) pageOff.push("left=" + pageBox.left.toFixed(2));
        if (Math.abs(pageBox.top) > 0.5) pageOff.push("top=" + pageBox.top.toFixed(2));
        if (footState !== "none") pageOff.push("footer=" + footState);
        row(screen, state, "phone-page-fills-the-frame",
          "the root fills the 390 px frame from its origin and the footer line is off the phone",
          "root=" + pageBox.left.toFixed(2) + "," + pageBox.top.toFixed(2) +
            " " + pageBox.width.toFixed(2) + "x" + pageBox.height.toFixed(2) +
            " footer=" + footState,
          pageOff.length === 0);
        // CDT-763-F6 (driver item P2), re-cut by CDT-872 AC4: the head is the
        // artboard's. The label reads the page's own name at 22 px semibold and
        // the pill leads with the 14 px needs glyph over the live count words.
        const headLabel = document.getElementById("summary-mobile-head");
        const labelStyle = headLabel ? getComputedStyle(headLabel) : null;
        row(screen, state, "phone-head-is-the-page-label",
        "the head's label reads \"Today\" at the 20 px display token, weight 600 (CDT-872 AC4, CDT-890 AC1)",
          (headLabel ? headLabel.textContent.trim() : "-") + " " +
            (labelStyle ? labelStyle.fontSize + " " + labelStyle.fontWeight : "-"),
          !!labelStyle && headLabel.textContent.trim() === "Today" &&
          labelStyle.fontSize === "20px" && labelStyle.fontWeight === "600");
        // CDT-890 AC5: the phone layout is a named panel set, audited at 390.
        if (conf.audit === true) dsTokRows(screen, state);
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
      }
      return;
    }

    const want = state === "collapsed" ? 60 : 224;
    row(screen, state, "rail-width", want + " px", rail.width.toFixed(2),
      Math.abs(rail.width - want) <= 1);

    // CDT-890 AC3: the design-system matrix rows ride the staged flag only.
    if (conf.ds === true) dsRows(screen, state);
    // CDT-890 AC5: the computed-DOM token audit rides its own flag, so the
    // AC5 screen set (the board, the timeline, the run detail overlay, the Run
    // a ticket dialog, the phone) answers the audit without owing the AC3
    // matrix's head/toolbar geometry, which the overlay pages do not ship.
    if (conf.audit === true) dsTokRows(screen, state);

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
      // CDT-872 AC1: the Chat page carries NO runs list — the right-hand column
      // is the thread's mention chips, and each chip is the SPEC-050 anchor that
      // opens the run-detail overlay. The lane pins that the column holds chips
      // and no list: the retired #chat-run-list pane stays off the page.
      const pane = document.getElementById("chat-mentions");
      const pr = pane && visible(pane);
      const rows = Array.from(document.querySelectorAll('#chat-mentions [data-conf="chat-run-chip"]'));
      const bad = rows.filter((n) => {
        const rr = n.getBoundingClientRect();
        return n.tagName !== "A" || rr.height < 24 || rr.bottom > innerH + 0.5;
      }).length;
      const retiredList = document.getElementById("chat-run-list");
      row(screen, state, "chat-mention-chips-are-picks",
        "every mention chip the run-page anchor, its 24 px row, inside the fold; no runs list",
        rows.length + " chips off=" + bad + " retired list=" +
          (retiredList ? "PRESENT" : "absent") + " first=" +
          (rows.length ? rows[0].getBoundingClientRect().width.toFixed(2) : "-"),
        !!pr && rows.length >= 2 && bad === 0 && !retiredList);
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
      const controls = Array.from(document.querySelectorAll(
      '.runs-head .b, .page-toolbar .b'));
      const box = controls.map((n) => n.getBoundingClientRect().height);
      const offBox = box.filter((h) => Math.abs(h - 28) > 0.5).length;
      row(screen, state, "kanban-controls-ride-the-b-height",
      "every head and toolbar verb: 28 px, the .b box",
        controls.length + " controls h=" +
          (box.length ? box[0].toFixed(2) : "-") + " off=" + offBox,
        controls.length >= 2 && offBox === 0);
      // CDT-868 AC3/AC8: the shared filter's value chips and the mode tabs ride
      // one box — the head's 24 px tab box — on every mode of the page.
      const chips = Array.from(document.querySelectorAll(
      '.page-toolbar .runs-chip, .page-toolbar .page-seg > *'));
      const cbox = chips.map((n) => n.getBoundingClientRect().height);
      const cOff = cbox.filter((h) => Math.abs(h - 24) > 0.5).length;
      row(screen, state, "runs-chips-ride-the-tab-height",
      "every toolbar chip and segmented switch: 24 px, the segment box",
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
      // Resume — must show Resume primary + Details") retargets by CDT-872 AC2:
      // the Today page paints no cards and no verbs — the open halts are the
      // digest's rows, each leading with the run's own 14 px state icon and each
      // one the anchor that opens the Needs-you page on that halt. The gate verbs
      // the ruling measured live on the phone's halt cards (phone-card-verb-row).
      const lines = Array.from(document.querySelectorAll(
        '#summary-needs a.line[data-halt]'));
      const badLines = lines.filter((n) => {
        const box = visible(n);
        const icon = n.querySelector('[data-conf="run-status-dot"]');
        const ib = icon && visible(icon);
        const key = n.querySelector(".line-id");
        return !box || box.bottom > innerH + 0.5 ||
          n.getAttribute("href") !== "/needs" || !key ||
          !ib || Math.abs(ib.width - 14) > 0.5 || Math.abs(ib.height - 14) > 0.5;
      }).length;
      row(screen, state, "today-halt-row-opens-the-halt",
        "every open-halt row: the run's 14 px state icon, the key cell, the /needs anchor naming its halt, inside the fold",
        lines.length + " rows off=" + badLines + " first=" +
          (lines.length ? lines[0].dataset.halt : "-"),
        lines.length >= 1 && badLines === 0);
      // CDT-872 AC2 (Tech Lead round 1, item 6): the count row is the day's own
      // figures, folded from the served lifecycle rows — a staged day that
      // carried rows prints a non-zero figure, so an all-zero count row is a
      // measured fault, not a quiet render. The window records two halts and
      // three completions on its clock's day.
      const counts = Array.from(document.querySelectorAll("#summary-counts .today-count"));
      const figures = counts.map((n) => {
        const b = n.querySelector("b.today-count-n");
        const w = n.querySelector("span.today-count-w");
        return { kind: n.dataset.kind || "", n: b ? Number(b.textContent) : NaN,
          word: w ? w.textContent : "" };
      });
      const sum = figures.reduce((a, f) => a + (Number.isNaN(f.n) ? 0 : f.n), 0);
      row(screen, state, "today-counts-are-the-days-figures",
        "four count boxes, each the day's figure over its word, at least one figure above zero",
        counts.length + " boxes sum=" + sum + " " +
          figures.map((f) => f.kind + "=" + f.n).join(" "),
        counts.length === 4 && figures.every((f) => f.kind && f.word &&
          Number.isFinite(f.n)) && sum > 0);
      // The two bands this window records nothing for name the absence in words
      // (SUMMARY_EMPTY): the digest draws no empty box, and an absent reading
      // is a witnessed reading, not a silent one.
      const absences = ["summary-decisions", "summary-ships"].map((id) => {
        const host = document.getElementById(id);
        const p = host && host.querySelector("p.empty");
        return p ? p.textContent.trim() : "";
      });
      row(screen, state, "today-absence-bands-name-their-reading",
        "the decisions band and the ships band each print their absence in words",
        absences.map((s) => (s ? '"' + s.slice(0, 24) + '"' : "blank")).join(" / "),
        absences.every((s) => s.length > 0));
    }
    // CDT-763-F3 (ruling T5): the needs home is the artboard's page — the h1
    // at the head's own padding (rail + 20 px, needs.html:20, so 244 at the
    // 224 px rail and 80 at the collapsed one) and the list pane's border
    // running the full triage row down to the fold (needs.html:21).
    if (document.body.dataset.view === "triage") {
      const h1 = document.querySelector(".inbox-title-h");
      const hr = h1 && visible(h1);
      const wantLeft = rail.right + 24;
      row(screen, state, "needs-h1-at-head-padding",
      "h1.left == rail.right + 24 (" + wantLeft.toFixed(0) + ") ±2",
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
            // CDT-890 AC4: the shared filter left the head for the 40 px toolbar,
            // so the law reads the toolbar's own box.
            const toolbarEl = document.querySelector('.page-toolbar');
            const toolbarBox = toolbarEl && visible(toolbarEl);
      row(screen, state, "runs-filter-ends-the-toolbar",
      "the Filter trigger ends the toolbar on the 24 px inset, inside its row and the fold, under the head's verb",
      fr && vr2 ? "filter.right=" + fr.right.toFixed(1) + "/" +
      (toolbarBox ? (toolbarBox.right - 24).toFixed(1) : "-") +
      " verb.bottom=" + vr2.bottom.toFixed(1) + "/" +
      (toolbarBox ? toolbarBox.top.toFixed(1) : "-") : "absent",
      !!fr && !!vr2 && !!toolbarBox &&
      Math.abs(fr.right - (toolbarBox.right - 24)) <= 1 &&
      fr.top >= toolbarBox.top - 0.5 && fr.bottom <= toolbarBox.bottom + 0.5 &&
      fr.bottom <= innerH + 0.5 && vr2.bottom <= toolbarBox.top + 0.5);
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
        (r) => Math.abs(r.height - 36) > 0.5).length;
      row(screen, state, "board-row-is-the-36px-row",
        "every row 36 px tall (the design system's --row-h)",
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
      const lead = head && head.querySelector(".page-title");
      const lr = lead && visible(lead);
      const centreOff = (tr2 && hr)
        ? (tr2.top + tr2.height / 2) - (hr.top + hr.height / 2) : NaN;
      // CDT-867 AC2: the head's acts row ends the bar, so the right inset
      // belongs to the Run a ticket verb and the view's data line sits clear
      // of it (runs-timeline.html:20 — .sp, then .acts).
      const act = head && head.querySelector("[data-run-ticket-open]");
      const ar = act && visible(act);
      row(screen, state, "timeline-head-is-the-shared-head",
      "48 px bar, the head's first item on the 24 px inset, the title on the bar's centre line, 1 px rule, the verb on the 24 px right inset, the data line clear of it",
        hr ? "h=" + hr.height.toFixed(2) +
          " lead=" + (lr ? (lr.left - hr.left).toFixed(2) : "-") +
          " title.mid=" + (Number.isNaN(centreOff) ? "-" : centreOff.toFixed(2)) +
          " rule=" + hcs.borderBottomWidth +
          " verb.right=" + (ar ? ar.right.toFixed(2) : "-") +
          "/" + (hr ? (hr.right - 16).toFixed(2) : "-") +
          " meta=" + (mr && ar ? (mr.right <= ar.left ? "clear" : "over") : "-") : "absent",
        !!hr && !!lr && !!tr2 && !!ar && Math.abs(hr.height - 48) <= 0.5 &&
        Math.abs(lr.left - hr.left - 24) <= 1 && Math.abs(centreOff) <= 1 &&
        hcs.borderBottomWidth === "1px" && Math.abs(ar.right - (hr.right - 24)) <= 1 &&
        (!mr || mr.right <= ar.left));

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
          Math.abs(subBoxes[i].width - 118) > 1;
          }).length;
          row(screen, state, "timeline-title-cell-118-13px",
          "the title cell: 118 px, 13 px, ellipsis (no hard cut)",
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
    pitches.every((p) => Math.abs(p - 32) <= 2);
    row(screen, "expanded", "rail-item-pitch-32", "32 px (the 28 px row + the 4 px nav gap)",
      pitches.length
        ? [...new Set(pitches.map((p) => p.toFixed(1)))].join(",") + " px"
        : "absent",
      pitchOk);
    const glyph = document.querySelector(".brand-glyph");
    const g = glyph && visible(glyph);
    const cy = g ? g.y + g.height / 2 : NaN;
    row(screen, "expanded", "logo-y-24", "centre y 24 (the 48 px brand row)",
    Number.isNaN(cy) ? "absent" : cy.toFixed(1),
    !Number.isNaN(cy) && Math.abs(cy - 24) <= 2);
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

  // CDT-763-F3 (the driver's Phone item — status icons, not grey dots) carried
  // onto CDT-872 AC5: the phone's Needs-you page leads with the system's state
  // icon in the running strip (phone-needs.html draws the 14 px glyph there).
  // The strip lives on the triage view, so the block rides the page's own
  // showView pathway (the one measure.js uses), measures the glyph, and puts
  // the screen's own view back.
  function phoneNeedsStripRows(screen, state) {
    const back = document.body.dataset.view;
    window.showView("triage");
    const strip = document.getElementById("needs-now");
    const open = !!strip && !!visible(strip);
    const icons = strip
      ? Array.from(strip.querySelectorAll('[data-conf="run-status-dot"]')) : [];
    const good = icons.filter((n) => {
      const b = n.getBoundingClientRect();
      return n.tagName.toLowerCase() === "svg" &&
        Math.abs(b.width - 14) <= 0.5 && Math.abs(b.height - 14) <= 0.5 &&
        getComputedStyle(n).backgroundColor === "rgba(0, 0, 0, 0)";
    });
    const rect = icons[0] ? icons[0].getBoundingClientRect() : null;
    const dots = document.querySelectorAll(".mobile-top-dot, .phone-running-dot").length;
    row(screen, state, "phone-needs-strip-state-icon",
      "the running strip leads with one 14 px state icon, no grey dot (AC5)",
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

  // CDT-890 AC3: the design-system rows. The lane runs these on the staged
  // design-system matrix only (stage.sh's CHIEF_STAGE_DS flag) — Runs (list),
  // Needs you, Chat, and Today, in light and dark, at the true 1440x900 and
  // 1280x820 desktop frames. The laws are the system's own numbers: the 48 px
  // header and brand row on one bottom edge, one row centre, the 28 px control
  // and the 24 px segment, the shared x of title, toolbar, and list, the 36 px
  // list row's centring and its text baselines, and no cut label.
  function dsRows(screen, state) {
    const CENTRE = 0.5;
    // The staged DOM keeps every view's head in the tree; the law reads the
    // page's visible one.
    const head = Array.from(document.querySelectorAll(".page-head"))
      .find((n) => visible(n)) || null;
    const hr = head && visible(head);
    const brand = document.querySelector(".brand");
    const br = brand && visible(brand);
    row(screen, state, "ds-header-48-brand-48",
      "the page header and the brand row are 48 px and share one bottom edge (\u00b10.5 px)",
      hr && br ? "head=" + hr.height.toFixed(2) + " brand=" + br.height.toFixed(2) +
        " d.bottom=" + (hr.bottom - br.bottom).toFixed(2) : "absent",
      !!hr && !!br && Math.abs(hr.height - 48) <= CENTRE &&
        Math.abs(br.height - 48) <= CENTRE &&
        Math.abs(hr.bottom - br.bottom) <= CENTRE);

    // Every visible header and toolbar child sits on its row's centre line.
    const rowsBox = [];
    if (hr) rowsBox.push(["head", head, hr]);
    const toolbar = document.querySelector(".page-toolbar");
    const tr = toolbar && visible(toolbar);
    if (tr) rowsBox.push(["toolbar", toolbar, tr]);
    rowsBox.forEach((entry) => {
      const name = entry[0], box = entry[1], rect = entry[2];
      const kids = Array.from(box.children).filter((n) => visible(n));
      const centre = rect.top + rect.height / 2;
      const off = kids.filter((n) => {
        const r = n.getBoundingClientRect();
        return Math.abs((r.top + r.height / 2) - centre) > CENTRE;
      }).map((n) => desc(n) + "@" +
        ((n.getBoundingClientRect().top + n.getBoundingClientRect().height / 2) -
          centre).toFixed(2));
      row(screen, state, "ds-" + name + "-row-centre",
        "every visible " + name + " child's centre is within 0.5 px of the row centre",
        kids.length + " children off=" + (off.length ? off.join(",") : "0"),
        kids.length >= 2 && off.length === 0);
    });

    // One control height: 28 px in the head and the toolbar; the segmented
    // switches and the filter chips ride the 24 px box.
    const ctl = Array.from(document.querySelectorAll(
      '.page-head .b, .page-toolbar .b'));
    const ctlOff = ctl.filter((n) => {
      const r = visible(n);
      return !!r && Math.abs(r.height - 28) > CENTRE;
    }).map((n) => desc(n) + "=" + n.getBoundingClientRect().height.toFixed(2));
    row(screen, state, "ds-controls-are-28px",
      "every header and toolbar control is 28 px (\u00b10.5 px)",
      ctl.length + " controls off=" + (ctlOff.length ? ctlOff.join(",") : "0"),
      ctl.length >= 1 && ctlOff.length === 0);
    const seg = Array.from(document.querySelectorAll(
      '.page-toolbar .page-seg > *, .page-toolbar .runs-chip'));
    const segOff = seg.filter((n) => {
      const r = visible(n);
      return !!r && Math.abs(r.height - 24) > CENTRE;
    }).map((n) => desc(n) + "=" + n.getBoundingClientRect().height.toFixed(2));
    row(screen, state, "ds-segments-are-24px",
      "every segmented switch and filter chip is 24 px (\u00b10.5 px)",
      seg.length + " segments off=" + (segOff.length ? segOff.join(",") : "0"),
      seg.length >= 1 && segOff.length === 0);

    // The shared x: the head's title, the toolbar's first control, and the
    // page's first content column start on one edge.
    const title = head && head.querySelector(".page-title");
    const titleR = title && visible(title);
    const firstControl = toolbar
      ? Array.from(toolbar.querySelectorAll(
          ".page-seg, .page-modes, .runs-filter-menu, .b")).filter((n) => visible(n))[0]
      : null;
    const fcR = firstControl && visible(firstControl);
    const firstCol = dsFirstContentColumn();
    const ownsToolbar = screen === "Runs";
    row(screen, state, "ds-shared-x",
      "the head title, the toolbar's first control, and the first content column share one x (\u00b10.5 px)",
      "title=" + (titleR ? titleR.left.toFixed(2) : "-") +
        " toolbar=" + (fcR ? fcR.left.toFixed(2) : "-") +
        " content=" + (Number.isNaN(firstCol) ? "-" : firstCol.toFixed(2)),
      !!titleR && !!hr && Math.abs((titleR.left - hr.left) - 24) <= CENTRE &&
        // Runs owns row 2 (AC4), so its toolbar's first control is measured:
        // a head with no toolbar to align with fails the law, it does not pass.
        (!ownsToolbar || (!!fcR && Math.abs(fcR.left - titleR.left) <= CENTRE)) &&
        !Number.isNaN(firstCol) && Math.abs(firstCol - titleR.left) <= CENTRE);

    // No header or toolbar label is cut: the box shows all the text it holds.
    const cut = [];
    document.querySelectorAll(".page-head *, .page-toolbar *").forEach((n) => {
      const r = visible(n);
      if (!r) return;
      if (n.scrollWidth > n.clientWidth + 0.5) cut.push(desc(n));
    });
    row(screen, state, "ds-no-cut-label",
      "no header or toolbar element has scrollWidth > clientWidth",
      cut.length ? cut.slice(0, 5).join(",") : "none",
      cut.length === 0);

    // The list row: 36 px, its visible children centred, and its text columns
    // on one baseline.
    const listRows = Array.from(document.querySelectorAll(
      '.board-row, .timeline-lane, a.line')).filter((n) => visible(n));
    // The Needs inbox row is the artboard's two-line row: it pays the 36 px row
    // token as its floor and grows with its own second line. It is measured
    // against that floor, and the law is non-vacuous — the Needs page owns it.
    const inboxRows = Array.from(document.querySelectorAll(".inbox-row"))
      .filter((n) => visible(n));
    const inboxOff = inboxRows.filter((n) => {
      const r = n.getBoundingClientRect();
      const floor = parseFloat(getComputedStyle(n).minHeight) || 0;
      return r.height < 36 - CENTRE || Math.abs(floor - 36) > CENTRE;
    }).map((n) => desc(n) + "=" + n.getBoundingClientRect().height.toFixed(2) +
      "/min " + (getComputedStyle(n).minHeight || "-"));
    row(screen, state, "ds-inbox-row-rides-the-36px-floor",
      "every inbox row is at least the 36 px row token, which it declares",
      inboxRows.length + " rows off=" + (inboxOff.length ? inboxOff.join(",") : "0"),
      (screen === "Needs" ? inboxRows.length > 0 : true) && inboxOff.length === 0);
    const cardRows = [];
    const rowOff = listRows.filter((n) => {
      const r = n.getBoundingClientRect();
      return Math.abs(r.height - 36) > CENTRE;
    }).map((n) => desc(n) + "=" + n.getBoundingClientRect().height.toFixed(2));
    // Runs and Today own the single-line list row in this system (AC4, AC5), so
    // a measurement that finds none measured nothing — that is a FAIL, not a
    // pass. Needs you answers with its own inbox-row floor law above.
    const ownsRows = screen === "Runs" || screen === "Today";
    row(screen, state, "ds-list-row-36px",
      "every list row is 36 px tall (\u00b10.5 px)",
      listRows.length + " rows off=" + (rowOff.length ? rowOff.join(",") : "0"),
      (!ownsRows || listRows.length > 0) && rowOff.length === 0);
    const rowCentred = [];
    listRows.concat(cardRows).slice(0, 4).forEach((n) => {
      const r = n.getBoundingClientRect();
      const centre = r.top + r.height / 2;
      Array.from(n.children).forEach((kid) => {
        const kr = visible(kid);
        if (!kr) return;
        if (Math.abs((kr.top + kr.height / 2) - centre) > CENTRE) {
          rowCentred.push(desc(kid) + "@" +
            ((kr.top + kr.height / 2) - centre).toFixed(2));
        }
      });
    });
    row(screen, state, "ds-list-row-centre",
      "every list row centres its visible children (\u00b10.5 px)",
      rowCentred.length ? rowCentred.slice(0, 5).join(",") : "centred",
      rowCentred.length === 0);
    // The baseline of a text column is the bottom of its first line box, read
    // from a Range over its own text; two columns of one row share it.
    const baseline = (n) => {
      const node = Array.from(n.childNodes).find((c) =>
        c.nodeType === 3 && c.textContent.trim());
      if (!node) return NaN;
      const range = document.createRange();
      range.selectNodeContents(node);
      const rects = Array.from(range.getClientRects()).filter((q) => q.height > 0);
      return rects.length ? rects[0].bottom : NaN;
    };
    const baseOff = [];
    const kind = (n) => {
      const c = getComputedStyle(n);
      return c.fontSize + "/" + c.fontFamily;
    };
    listRows.slice(0, 4).forEach((n) => {
      const texts = Array.from(n.children).filter((kid) =>
        visible(kid) && !Number.isNaN(baseline(kid)));
      for (let i = 1; i < texts.length; i += 1) {
        if (kind(texts[i]) !== kind(texts[i - 1])) continue;
        if (Math.abs(baseline(texts[i]) - baseline(texts[i - 1])) > CENTRE) {
          baseOff.push(desc(texts[i - 1]) + "\u00d7" + desc(texts[i]) + "=" +
            (baseline(texts[i]) - baseline(texts[i - 1])).toFixed(2));
        }
      }
    });
    row(screen, state, "ds-list-row-baseline",
      "neighbouring text columns of one list row share a baseline (\u00b10.5 px)",
      baseOff.length ? baseOff.slice(0, 5).join(",") : "one baseline",
      baseOff.length === 0);
  }

  // CDT-890 AC5: the computed-DOM token audit. Every named panel that the
  // design system claims (the rail, the page head, the Runs toolbar, the Runs
  // list / board / timeline, the run detail overlay, the Run a ticket dialog,
  // the Needs inbox, the chat, the digest, the rail foot, and the phone's
  // layout) is walked in the measured DOM and every visible box inside it must
  // read the system: a colour, font size, leading, weight, radius, and spacing
  // value that equals a value the theme's own token set declares. The audit
  // reads the tokens the browser resolved on :root / body.dark, so an inline
  // style the JS writes, a literal a media query carries, or a page's own
  // leftover value is a finding — the sheet-level lint cannot see those.
  //
  // Rows: one per panel per law, `ds-tok-<panel>-<law>`; a named panel that is
  // in the page's DOM emits its rows, and a screen whose expected panel is
  // absent emits `ds-tok-<panel>-present` as a FAIL (fail closed).
  function dsTokenSets() {
    const cs = getComputedStyle(document.documentElement);
    const sets = {
      colour: new Set(), size: new Set(), lead: new Set(), weight: new Set(),
      radius: new Set(), len: new Set()
    };
    const normColour = (v) => {
      let m = /^#([0-9a-f]{6})$/i.exec(v);
      if (m) {
        const n = parseInt(m[1], 16);
        return "rgb(" + [(n >> 16) & 255, (n >> 8) & 255, n & 255].join(", ") + ")";
      }
      m = /^#([0-9a-f]{3})$/i.exec(v);
      if (m) {
        const h = m[1];
        const t = (c) => parseInt(c + c, 16);
        return "rgb(" + [t(h[0]), t(h[1]), t(h[2])].join(", ") + ")";
      }
      m = /^rgba?\(([^)]*)\)$/.exec(v);
      if (m) {
        const parts = m[1].split(",").map((x) => x.trim());
        const a = parts.length > 3 ? " " + parseFloat(parts[3]) : "";
        return "rgb" + (a ? "a" : "") + "(" + parts.slice(0, 3).map((x) => parseFloat(x))
          .join(", ") + "," + a + ")";
      }
      return null;
    };
    for (const name of cs) {
      if (name.indexOf("--") !== 0) continue;
      const v = cs.getPropertyValue(name).trim();
      if (!v) continue;
      const colour = normColour(v);
      if (colour) sets.colour.add(colour);
      const px = /^(\d+(?:\.\d+)?)px$/.exec(v);
      if (px) {
        const n = parseFloat(px[1]);
        sets.len.add(n);
        if (name.indexOf("--t-") === 0) sets.size.add(n);
        if (name.indexOf("--lh-") === 0) sets.lead.add(n);
        if (name.indexOf("--r-") === 0) sets.radius.add(n);
      }
      // A weight token is a bare number (`--w-body: 400`), not a length.
      if (name.indexOf("--w-") === 0 && /^\d+(\.\d+)?$/.test(v)) {
        sets.weight.add(parseFloat(v));
      }
      if (name.indexOf("--r-") === 0 && /^\d+(\.\d+)?%$/.test(v)) sets.radius.add(v);
    }
    return sets;
  }

  // The panels the design system names, per AC5. Each entry is the panel's
  // short name and the selector that finds it in the staged page.
  const DS_PANELS = [
    ["rail", "nav.viewnav"],
    ["head", ".page-head"],
    ["toolbar", ".page-toolbar"],
    ["list", "#runs-scroll-list"],
    ["board", "#runs-scroll-board"],
    ["timeline", "#runs-scroll-timeline"],
    ["detail", "#detail"],
    ["run-ticket", "#run-ticket"],
    ["inbox", "#inbox"],
    ["chat", ".chat-view"],
    ["digest", ".summary-wrap"],
    ["foot", ".rail-foot"]
  ];

  function dsTokRows(screen, state) {
    const sets = dsTokenSets();
    const pxNum = (v) => (/^-?\d+(?:\.\d+)?px$/.test(v) ? parseFloat(v) : null);
    DS_PANELS.forEach((entry) => {
      const name = entry[0];
      const nodes = Array.from(document.querySelectorAll(entry[1]))
        .filter((n) => visible(n));
      if (nodes.length === 0) return;
      const kids = [];
      nodes.forEach((n) => {
        kids.push(n);
        Array.from(n.querySelectorAll("*")).forEach((k) => kids.push(k));
      });
      const box = kids.filter((n) => visible(n));

      const colourOff = [];
      const typeOff = [];
      const radiusOff = [];
      const spaceOff = [];
      box.forEach((n) => {
        const c = getComputedStyle(n);
        ["color", "backgroundColor", "borderTopColor", "borderRightColor",
          "borderBottomColor", "borderLeftColor"].forEach((prop) => {
          const v = c[prop];
          const m = /^rgba?\(([^)]*)\)$/.exec(v);
          if (!m) return;
          const parts = m[1].split(",").map((x) => x.trim());
          if (parts.length > 3 && parseFloat(parts[3]) === 0) return; // transparent
          const key = "rgb" + (parts.length > 3 ? "a" : "") + "(" +
            parts.slice(0, 3).map((x) => parseFloat(x)).join(", ") +
            (parts.length > 3 ? ", " + parseFloat(parts[3]) : "") + ")";
          if (!sets.colour.has(key)) colourOff.push(desc(n) + ":" + prop + "=" + v);
        });
        const size = pxNum(c.fontSize);
        if (size !== null && !sets.size.has(size)) {
          typeOff.push(desc(n) + ":font-size=" + c.fontSize);
        }
        const lead = pxNum(c.lineHeight);
        if (lead !== null && !sets.lead.has(lead) && c.lineHeight !== "normal") {
          typeOff.push(desc(n) + ":line-height=" + c.lineHeight);
        }
        const w = parseFloat(c.fontWeight);
        if (!Number.isNaN(w) && !sets.weight.has(w)) {
          typeOff.push(desc(n) + ":font-weight=" + c.fontWeight);
        }
        ["borderTopLeftRadius", "borderTopRightRadius", "borderBottomLeftRadius",
          "borderBottomRightRadius"].forEach((prop) => {
          const v = c[prop];
          const n2 = pxNum(v);
          if (n2 === null || n2 === 0) return;
          if (!sets.radius.has(n2) && !sets.radius.has(v)) {
            radiusOff.push(desc(n) + ":" + prop + "=" + v);
          }
        });
        // Padding and gap only: a computed margin carries the USED value, so
        // an `auto` margin (the rail's dot, a centred chip) resolves to a
        // layout px the token set names no name for. The sheet-level lint is
        // the law over margin declarations (AC2).
        ["paddingTop", "paddingRight", "paddingBottom", "paddingLeft",
          "rowGap", "columnGap"].forEach((prop) => {
          const v = c[prop];
          const n2 = pxNum(v);
          if (n2 === null || n2 === 0) return;
          if (!sets.len.has(n2)) spaceOff.push(desc(n) + ":" + prop + "=" + v);
        });
      });
      const emit = (law, want, list) => row(screen, state,
        "ds-tok-" + name + "-" + law, want,
        list.length ? list.length + " off: " + list.slice(0, 4).join(", ")
          : box.length + " boxes on token values",
        list.length === 0);
      emit("colour", "every painted colour is a theme token value", colourOff);
      emit("type", "every size, leading, and weight is a type token", typeOff);
      emit("radius", "every radius is a radius token", radiusOff);
      emit("space", "every padding and gap is a length token", spaceOff);
    });
  }

  // The page's first content column, per view: the Runs list's first cell, the
  // inbox's first row cell, the chat thread's content edge, the digest's.
  function dsFirstContentColumn() {
    const view = document.body.dataset.view;
    if (view === "runs") {
      const r = document.querySelector(".board-row");
      const first = r && Array.from(r.children).filter((c) => visible(c))[0];
      const box = first && visible(first);
      return box ? box.left : NaN;
    }
    if (view === "triage") {
      const r = document.querySelector(".inbox-row");
      const first = r && Array.from(r.children).filter((c) => visible(c))[0];
      const box = first && visible(first);
      return box ? box.left : NaN;
    }
    if (view === "chat") {
      const t = document.querySelector(".chat-thread");
      const box = t && visible(t);
      return box ? box.left + parseFloat(getComputedStyle(t).paddingLeft) : NaN;
    }
    if (view === "summary") {
      const w = document.querySelector(".summary-wrap");
      const box = w && visible(w);
      return box ? box.left + parseFloat(getComputedStyle(w).paddingLeft) : NaN;
    }
    return NaN;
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
      if (phone && window.innerWidth === 390) phoneNeedsStripRows(screen, "phone");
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
