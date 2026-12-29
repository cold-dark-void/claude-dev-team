// CDT-904 geometry driver for the visible mockup DOM.
(() => {
  "use strict";
  const conf = window.__conf || {};
  const rows = [];
  const sourceRows = () => runsRows(Array.isArray(runs) ? runs : []);

  function el(id, value) {
    let node = cdt904Get(id);
    if (!node) {
      node = document.createElement("pre");
      node.id = id;
      document.body.appendChild(node);
    }
    node.textContent = value;
  }
  function fail(value) { el("conformance-error", value); }
  async function drain(turns) {
    for (let i = 0; i < turns; i += 1) await Promise.resolve();
  }
  function whenSettled() {
    return new Promise((resolve) => {
      if (document.body.dataset.confDone) { resolve(); return; }
      const observer = new MutationObserver(() => {
        if (document.body.dataset.confDone) { observer.disconnect(); resolve(); }
      });
      observer.observe(document.body, { attributes: true, attributeFilter: ["data-conf-done"] });
    });
  }
  function row(screen, state, token, expected, actual, pass) {
    rows.push({ screen, state, token, expected: String(expected),
      actual: String(actual), verdict: pass ? "PASS" : "FAIL" });
  }
  function visible(node, allowEmpty = false) {
    if (!node) return null;
    const rect = node.getBoundingClientRect();
    if (rect.width <= 0 || (!allowEmpty && rect.height <= 0)) return null;
    for (let at = node; at && at !== document.body; at = at.parentNode) {
      if (at.hidden || at.getAttribute("aria-hidden") === "true"
        || getComputedStyle(at).display === "none") return null;
    }
    return getComputedStyle(node).display === "none" ? null : rect;
  }
  function desc(node) {
    if (!node) return "null";
    return node.tagName.toLowerCase() + (node.id ? "#" + node.id : "")
      + (node.className && typeof node.className === "string" && node.className.trim()
        ? "." + node.className.trim().split(/\s+/).join(".") : "");
  }
  function foldHarnessPres() {
    for (const id of ["conf-rows", "conformance-error"]) {
      const node = cdt904Get(id);
      if (!node) continue;
      node.style.display = "none";
    }
  }
  function header() { return cdt904Query("main > header") || cdt904Query(".ph-h"); }
  function rail() { return document.body.dataset.screen === "mobile"
    ? cdt904Query(".rail") : cdt904Query("aside"); }
  function main() { return document.body.dataset.screen === "mobile"
    ? document.body : cdt904Query("main"); }
  function place() {
    const view = document.body.dataset.view || "?";
    return view === "runs" ? view + "/" + (document.body.dataset.runsMode || "?") : view;
  }
  function foldedNodes() {
    return Array.from(document.querySelectorAll("[hidden]")).filter((node) => {
      for (let at = node; at && at !== document.body; at = at.parentNode) {
        if (at.__cdt904Legacy) return false;
      }
      return true;
    });
  }
  function measureState(screen, state) {
    const doc = document.documentElement;
    const clientW = doc.clientWidth;
    const innerW = window.innerWidth;
    const innerH = window.innerHeight;
    const phone = innerW <= 640;
    const railNode = rail();
    const rr = railNode && visible(railNode);
    const mainNode = main();
    const mr = mainNode && visible(mainNode);
    row(screen, state, "h-scroll", "scrollWidth <= " + clientW, String(doc.scrollWidth),
      doc.scrollWidth <= clientW);

    const foldProbe = document.createElement("div");
    foldProbe.hidden = true;
    foldProbe.setAttribute("data-cdt904-fold-probe", "true");
    document.body.appendChild(foldProbe);
    const folded = foldedNodes();
    const painted = folded.filter((node) => getComputedStyle(node).display !== "none");
    foldProbe.remove();
    row(screen, state, "folded-boxes-leave-the-paint", "every non-legacy hidden box computes display: none",
      folded.length + " folded, " + painted.length + " painted",
      folded.length > 0 && painted.length === 0);

    if (!phone && document.body.dataset.view === "summary") {
      const counts = Array.from(cdt904QueryAll(".count"));
      const source = sourceRows();
      const actual = counts.map((node) => {
        const value = node.querySelector("b");
        return value ? Number(value.textContent) : NaN;
      });
      const expected = [source.length, summaryNeedsRows(source).length,
        NaN, NaN, summaryTodayWorkingRows(source).length];
      const same = counts.length === 5 && [0, 1, 4].every((i) => actual[i] === expected[i]);
      row(screen, state, "today-counts-share-the-runs-snapshot",
        "Today and Runs count the same filtered snapshot",
        actual.join(",") + " want=" + expected.join(","), same);
      const figures = counts.map((node) => {
        const value = node.querySelector("b");
        const word = node.querySelector("span");
        return { n: value ? Number(value.textContent) : NaN,
          word: word ? word.textContent.trim() : "" };
      });
      row(screen, state, "today-counts-are-the-days-figures",
        "five digest figures name their readings and at least one is non-zero",
        counts.length + " boxes " + figures.map((f) => f.n + "/" + f.word).join(" "),
        counts.length === 5 && figures.every((f) => Number.isFinite(f.n) && f.word)
          && figures.some((f) => f.n > 0));
      const boxes = Array.from(cdt904QueryAll(".box")).slice(0, 3);
      const bandOff = boxes.filter((box) => !box.querySelector(".line")
        && !(box.querySelector("p.t3") && box.querySelector("p.t3").textContent.trim())).length;
      row(screen, state, "today-absence-bands-name-their-reading",
        "each empty digest band prints its absence in words",
        boxes.length + " bands off=" + bandOff,
        boxes.length === 3 && bandOff === 0);
      const haltLines = boxes.length ? Array.from(boxes[0].querySelectorAll("a.line[data-mockup-run]")) : [];
      const haltOff = haltLines.filter((line) => {
        const glyph = line.querySelector("svg");
        const rect = glyph && glyph.getBoundingClientRect();
        return !line.getAttribute("href") || !line.getAttribute("href").startsWith("/runs/")
          || !rect || Math.abs(rect.width - 14) > 0.5 || Math.abs(rect.height - 14) > 0.5;
      }).length;
      row(screen, state, "today-halt-row-opens-the-halt",
        "every open-halt row is a run anchor with its 14 px state icon",
        haltLines.length + " rows off=" + haltOff,
        haltLines.length > 0 && haltOff === 0);
    }

    if (phone) {
      const side = cdt904Query("aside");
      row(screen, state, "rail-absent", "no desktop rail paints",
        side ? desc(side) : "absent", !side || !visible(side));
      const nav = cdt904Query(".viewnav");
      if (nav) {
        const view = document.body.dataset.view;
        const railKey = (window.RAIL_ROW || {})[view] || view;
        const wantId = (window.RAIL_ROW_ID || {})[railKey] || "";
        const lit = Array.from(nav.querySelectorAll("a")).filter((node) =>
          node.getAttribute("aria-current") === "page");
        row(screen, state, "phone-rail-marks-the-page", "one phone rail row marks the current view",
          lit.length + " lit, want=" + (wantId || "none"), lit.length === 1);
      }
      if (innerW === 390) {
        row(screen, state, "phone-h-scroll-390", "scrollWidth <= 390", String(doc.scrollWidth),
          doc.scrollWidth <= 390);
        const railBox = railNode && railNode.getBoundingClientRect();
        const links = railNode ? Array.from(railNode.querySelectorAll("a")) : [];
        const railOff = !railBox || railBox.width < 300 || railBox.top <= 100
          || railBox.bottom > innerH + 0.5 || links.length !== 4
          || links.some((link) => link.getBoundingClientRect().width <= 0);
        row(screen, state, "phone-rail-is-the-bottom-bar",
          "one four-row bottom rail stays inside the phone frame",
          links.length + " rows " + (railBox ? "top=" + railBox.top.toFixed(1)
            + " bottom=" + railBox.bottom.toFixed(1) : "absent"),
          !railOff);
        const pageBox = document.body.getBoundingClientRect();
        row(screen, state, "phone-page-fills-the-frame",
          "the phone root fills the 390 x 844 frame from its origin",
          pageBox.left + "," + pageBox.top + " " + pageBox.width + "x" + pageBox.height,
          Math.abs(pageBox.left) <= 0.5 && Math.abs(pageBox.top) <= 0.5
            && Math.abs(pageBox.width - 390) <= 0.5 && Math.abs(pageBox.height - 844) <= 0.5);
        if (document.body.dataset.view === "summary") {
          const label = cdt904Query(".ph-h h1");
          const labelStyle = label && getComputedStyle(label);
          row(screen, state, "phone-head-is-the-page-label",
            "the phone head prints Today at 20 px / 600",
            label ? label.textContent.trim() + " " + labelStyle.fontSize + " " + labelStyle.fontWeight : "absent",
            !!label && label.textContent.trim() === "Today" && labelStyle.fontSize === "20px"
              && labelStyle.fontWeight === "600");
        }
        const chip = cdt904Query(".ph-h .chip");
        const chipBox = chip && chip.getBoundingClientRect();
        row(screen, state, "phone-head-pill-carries-the-node-chip",
          "the phone head carries its live node chip",
          chip ? chip.textContent.trim() + " " + chipBox.width.toFixed(1) : "absent",
          !!chip && !!chip.textContent.trim() && chipBox.width > 0);
      }
      return;
    }

    const want = state === "collapsed" ? 60 : 224;
    row(screen, state, "rail-width", want + " px", rr ? rr.width.toFixed(2) : "absent",
      !!rr && Math.abs(rr.width - want) <= 1);
    row(screen, state, "rail-overlap", "main starts at the rail's right edge",
      mr && rr ? "main.left=" + mr.left.toFixed(2) + " rail.right=" + rr.right.toFixed(2) : "absent",
      !!mr && !!rr && Math.abs(mr.left - rr.right) <= 0.5);
    if (place().startsWith("runs/")) runsFilterRows(screen, state);
  }

  function runsFilterRows(screen, state) {
    const head = cdt904Query("main > header");
    const filter = head && head.querySelector(".acts .b.g");
    const verb = head && head.querySelector(".acts .b.p");
    const fr = filter && visible(filter);
    const vr = verb && visible(verb);
    const hr = head && visible(head);
    row(screen, state, "runs-filter-ends-the-toolbar",
      "Filter precedes Run a ticket and the verb ends at the 16 px header gutter",
      fr && vr && hr ? "filter.right=" + fr.right.toFixed(1) + " verb.right=" + vr.right.toFixed(1)
        + " gutter=" + (hr.right - vr.right).toFixed(1) : "absent",
      !!fr && !!vr && !!hr && fr.right <= vr.left && Math.abs(hr.right - vr.right - 16) <= 1);
  }

  function railRows(screen) {
    const items = Array.from(cdt904QueryAll(".viewnav button"));
    const pitches = [];
    for (let i = 1; i < items.length; i += 1) {
      if (items[i].previousElementSibling !== items[i - 1]) continue;
      pitches.push(items[i].getBoundingClientRect().y - items[i - 1].getBoundingClientRect().y);
    }
    row(screen, "expanded", "rail-item-pitch-32", "29 px mockup row pitch",
      pitches.length ? [...new Set(pitches.map((p) => p.toFixed(1)))].join(",") + " px" : "absent",
      pitches.length > 0 && pitches.every((p) => Math.abs(p - 29) <= 0.5));
    const glyph = cdt904Query(".brand-glyph");
    const gr = glyph && visible(glyph);
    row(screen, "expanded", "logo-y-24", "26 px mockup brand centre",
      gr ? (gr.y + gr.height / 2).toFixed(1) : "absent",
      !!gr && Math.abs(gr.y + gr.height / 2 - 26) <= 1);
    const conn = cdt904Get("conn");
    const toggle = cdt904Get("sidebar-toggle");
    const cr = conn && visible(conn);
    const tr = toggle && visible(toggle);
    row(screen, "expanded", "collapse-row-position", "foot controls share one centre line",
      cr && tr ? "conn.cy=" + (cr.y + cr.height / 2).toFixed(1)
        + " toggle.cy=" + (tr.y + tr.height / 2).toFixed(1) : "absent",
      !!cr && !!tr && Math.abs((cr.y + cr.height / 2) - (tr.y + tr.height / 2)) <= 2);
  }

  function toggleRows(screen, state) {
    const toggle = cdt904Get("sidebar-toggle");
    if (!toggle) { fail("geometry: the page carries no visible sidebar toggle"); return; }
    const rect = toggle.getBoundingClientRect();
    row(screen, state, "toggle-visible", "the control has height and sits inside the fold",
      "h=" + rect.height.toFixed(2) + ", bottom=" + rect.bottom.toFixed(2) + "/" + window.innerHeight,
      rect.height > 0 && rect.bottom <= window.innerHeight + 0.5);
    const hit = document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
    row(screen, state, "toggle-hit-test", "the control's centre hit resolves to the control",
      (hit ? desc(hit) : "null") + " toggle=" + desc(toggle) + "@" + rect.left.toFixed(1) + "," + rect.top.toFixed(1),
      !!hit && (hit === toggle || toggle.contains(hit)));
  }

  async function phoneNeedsStripRows(screen, state) {
    const back = document.body.dataset.view;
    window.showView("triage");
    await new Promise((resolve) => setTimeout(resolve, 60));
    const strip = cdt904Query(".card[style*='display']");
    const icons = strip ? Array.from(strip.querySelectorAll("svg")) : [];
    const good = icons.filter((node) => {
      const rect = node.getBoundingClientRect();
      return Math.abs(rect.width - 14) <= 0.5 && Math.abs(rect.height - 14) <= 0.5;
    });
    row(screen, state, "phone-needs-strip-state-icon", "the running strip leads with one 14 px state icon",
      (strip ? "open" : "closed") + ", " + icons.length + " icons, " + good.length + " ok",
      !!strip && icons.length === 1 && good.length === 1);
    const source = sourceRows();
    const count = (key) => source.filter((r) => runGroupKey(r) === key).length;
    const wantSummary = `${count("running")} running · ${count("suspended")} suspended · ${count("done")} ships landed`;
    const summaryNode = strip && strip.querySelector("div");
    const summary = summaryNode ? summaryNode.textContent.trim() : "";
    row(screen, state, "phone-summary-counts-match-runs", "the summary counts the same rows as Runs",
      wantSummary, summary || "absent", summary === wantSummary);
    const cards = Array.from(document.querySelectorAll(".card[data-mockup-run]"))
      .filter((card) => visible(card) && card.querySelector(".top"));
    const cardIcons = cards.map((card) => card.querySelector(".top svg")).filter(Boolean);
    const iconOff = cardIcons.filter((node) => {
      const rect = node.getBoundingClientRect();
      return Math.abs(rect.width - 14) > 0.5 || Math.abs(rect.height - 14) > 0.5;
    }).length;
    row(screen, state, "phone-card-state-icon", "every phone halt card leads with its 14 px state icon",
      cards.length + " cards/" + cardIcons.length + " icons off=" + iconOff,
      cards.length > 0 && cardIcons.length === cards.length && iconOff === 0);
    const keyOff = cards.filter((card) => {
      const key = card.querySelector(".top span");
      const title = card.querySelector(".ti");
      return !key || !title || key.getBoundingClientRect().top > title.getBoundingClientRect().top;
    }).length;
    row(screen, state, "phone-card-key-then-title", "the run key leads every phone card over its title",
      cards.length + " cards off=" + keyOff, cards.length > 0 && keyOff === 0);
    const verbOff = cards.filter((card) => !card.querySelector("[data-mockup-action^='phone-need-action']")).length;
    row(screen, state, "phone-card-verb-row", "every phone halt card carries its gate verbs",
      cards.length + " cards off=" + verbOff, cards.length > 0 && verbOff === 0);
    const bar = Array.from(document.querySelectorAll(".bar, .fab")).filter((node) => visible(node));
    row(screen, state, "phone-needs-bar-is-the-artboards-go", "no full-width Run a ticket bar paints",
      bar.length ? bar.map(desc).join(",") : "absent", bar.length === 0);
    window.showView(back);
    await new Promise((resolve) => setTimeout(resolve, 60));
  }

  function chatMentionRows(screen, state) {
    const pane = cdt904Get("chat-mentions");
    const pr = pane && visible(pane);
    const chips = Array.from(cdt904QueryAll('#chat-mentions [data-conf="chat-run-chip"]'));
    const bad = chips.filter((n) => {
      const rect = n.getBoundingClientRect();
      return n.tagName !== "A" || rect.width <= 0 || rect.height <= 0
        || rect.bottom > window.innerHeight + 0.5;
    }).length;
    const retiredList = cdt904Get("chat-run-list");
    row(screen, state, "chat-mention-chips-are-picks",
      "every mention chip is a painted run anchor inside the fold; no retired runs list",
      chips.length + " chips off=" + bad + " retired list=" + (visible(retiredList) ? "PRESENT" : "absent"),
      !!pr && chips.length >= 2 && bad === 0 && !visible(retiredList));
  }

  function timelineMockupRows(screen, state) {
    const lanes = Array.from(document.querySelectorAll(".lane")).filter((lane) => visible(lane));
    const tracks = lanes.map((lane) => lane.querySelector(".tr")).filter(Boolean);
    const segments = tracks.flatMap((track) => Array.from(track.querySelectorAll("u")));
    const containmentOff = segments.filter((segment) => {
      const track = segment.closest(".tr");
      const tr = track.getBoundingClientRect();
      const sr = segment.getBoundingClientRect();
      return sr.left < tr.left - 0.5 || sr.right > tr.right + 0.5;
    }).length;
    row(screen, state, "timeline-plot-track-containment",
      "every timeline segment stays inside its own track",
      lanes.length + " lanes/" + segments.length + " segments off=" + containmentOff,
      lanes.length >= 2 && segments.length > 0 && containmentOff === 0);
    const capOff = segments.filter((segment) => {
      const rect = segment.getBoundingClientRect();
      return parseFloat(getComputedStyle(segment).borderRightWidth) < 1
        || rect.right > window.innerWidth + 0.5;
    }).length;
    row(screen, state, "timeline-bar-end-caps-are-visible",
      "every timeline segment paints its end cap inside the viewport",
      segments.length + " segments off=" + capOff,
      segments.length > 0 && capOff === 0);
    const isOpen = (segment) => Number.isFinite(parseFloat(segment.style.right))
      && parseFloat(segment.style.right) === 0;
    const openOff = segments.filter((segment) => {
      if (!isOpen(segment)) return false;
      const track = segment.closest(".tr").getBoundingClientRect();
      return Math.abs(segment.getBoundingClientRect().right - track.right) > 1;
    }).length;
    const open = segments.filter(isOpen).length;
    row(screen, state, "timeline-open-bar-ends-at-the-track-edge",
      "each open segment ends at the track's now edge",
      open + " open segments off=" + openOff,
      open > 0 && openOff === 0);
  }

  function phoneFrameRows(screen, state) {
    const doc = document.documentElement;
    const side = cdt904Query("aside");
    const boxes = Array.from(document.querySelectorAll("body *")).filter((node) => {
      if (node.closest(".rail, .ph-h, .dim, .ov") || !visible(node)) return false;
      if (!node.matches(".card, .sheet, .row, .grp, .wrap, .inbox, .thread, .composer, .list, .board, .dlg, .count, .box")) return false;
      const rect = node.getBoundingClientRect();
      return rect.left >= 0;
    });
    // A box after the first column of a grid/flex row (the phone digest's
    // two-tile rows) is a continuation inside the gutter, not a content start.
    const starts = boxes.filter((node) => {
      const parent = node.parentElement;
      if (!parent) return true;
      const ps = getComputedStyle(parent);
      if (!/^(grid|inline-grid|flex|inline-flex)$/.test(ps.display)) return true;
      const pr = parent.getBoundingClientRect();
      const inset = (parseFloat(ps.borderLeftWidth) || 0) + (parseFloat(ps.paddingLeft) || 0);
      return node.getBoundingClientRect().left <= pr.left + inset + 0.5;
    });
    const left = starts.length ? Math.max(...starts.map((node) => node.getBoundingClientRect().left)) : NaN;
    row(screen, state, "ds-phone-content-start",
      "no desktop rail and painted content starts within the 16 px gutter",
      "rail=" + (side ? desc(side) : "absent") + " content.left=" + (Number.isFinite(left) ? left.toFixed(2) : "none"),
      (!side || !visible(side)) && Number.isFinite(left) && left <= 16
        && doc.scrollWidth <= doc.clientWidth);
  }

  function railCollapseRows(screen, state) {
    const doc = document.documentElement;
    const phone = window.innerWidth <= 640;
    const side = cdt904Query("aside");
    const sr = side && visible(side);
    const mainNode = main();
    const mr = mainNode && visible(mainNode);
    if (phone) {
      row(screen, state, "ds-rail-collapse-640", "at <=640 px no desktop rail or side inset paints",
        "rail=" + (sr ? sr.width.toFixed(0) : "absent") + " main.left=" + (mr ? mr.left.toFixed(2) : "none"),
        !sr && !!mr && mr.left <= 0.5 && doc.scrollWidth <= doc.clientWidth);
      return;
    }
    row(screen, state, "ds-rail-collapse-640", "at >=641 px main starts at the rail's right edge",
      sr && mr ? "rail=" + sr.width.toFixed(0) + " main.left=" + mr.left.toFixed(2) : "absent",
      !!sr && !!mr && Math.abs(mr.left - sr.right) <= 0.5);
  }

  function dsWidthRows(screen, state) {
    const head = header();
    const hr = head && visible(head);
    row(screen, state, "ds-page-header-width", "the page header ends at the viewport's inner gutter",
      hr ? "header.right=" + hr.right.toFixed(2) + " viewport=" + window.innerWidth : "absent",
      !!hr && Math.abs(hr.right - window.innerWidth) <= 1);
    const overlay = cdt904Query(".card2, .sheet, .dlg");
    const or = overlay && visible(overlay);
    if (or) {
      const phone = window.innerWidth <= 640;
      const centred = phone ? Math.abs(or.left) <= 0.5 && Math.abs(or.right - window.innerWidth) <= 0.5
        : Math.abs(or.left + or.width / 2 - window.innerWidth / 2) <= 1;
      const facts = overlay.classList.contains("card2") ? overlay.querySelector(".cols .grid2") : null;
      const fr = facts && facts.getBoundingClientRect();
      const factsInside = phone || (!!fr && fr.width > 0 && fr.left >= or.left - 1 && fr.right <= or.right + 1);
      row(screen, state, "ds-detail-overlay-width", phone ? "the sheet spans the phone frame" : "the overlay is centred and its facts stay inside",
        "overlay=" + or.left.toFixed(2) + ".." + or.right.toFixed(2) + " viewport=" + window.innerWidth
          + (fr ? " facts=" + fr.left.toFixed(2) + ".." + fr.right.toFixed(2) : ""),
        centred && factsInside);
    } else if (document.body.dataset.runDetail === "open" || document.body.dataset.runTicket === "open") {
      row(screen, state, "ds-detail-overlay-width", "the open overlay has a painted box", "absent", false);
    }
  }

  function dsRunsListColumns(screen, state) {
    const listRows = Array.from(cdt904QueryAll(".row")).filter((node) => node.querySelector(".ph"));
    const cells = [".m", ".ph", ".chip", ".age"];
    const off = [];
    cells.forEach((selector) => {
      const boxes = listRows.map((node) => node.querySelector(selector)).filter((node) => visible(node, true));
      if (boxes.length !== listRows.length) { off.push(selector + "=missing"); return; }
      const left = boxes.map((node) => node.getBoundingClientRect().left);
      const right = boxes.map((node) => node.getBoundingClientRect().right);
      if (Math.max(...left) - Math.min(...left) > 0.5 || Math.max(...right) - Math.min(...right) > 0.5) {
        off.push(selector + "=moving");
      }
    });
    row(screen, state, "ds-runs-list-columns", "Reason, Phase, Host, and Age keep fixed aligned columns",
      listRows.length + " rows off=" + (off.length ? off.join(",") : "0"), listRows.length >= 2 && off.length === 0);
  }

  function phoneRunsListRows(screen, state) {
    const cards = Array.from(document.querySelectorAll(".card[data-mockup-run], .row[data-mockup-run]")).filter((card) =>
      visible(card) && !card.closest(".sheet, .card2, .dlg")
        && !card.querySelector("[data-mockup-action^='phone-need-action']"));
    const off = [];
    cards.forEach((card, index) => {
      const title = card.querySelector(".ti") || card.querySelector(".t2");
      if (!title || !visible(title)) off.push(index + "=title-hidden");
      const top = Array.from(card.querySelectorAll(".top span"));
      const age = top[2] || card.querySelector(".age");
      const separator = top[1];
      if (card.querySelector(".acts") || Array.from(card.querySelectorAll(".b")).some((node) => node.textContent.trim() === "Open")) {
        off.push(index + "=open-button");
      }
      if (age && age.textContent.trim() && card.textContent.split(age.textContent.trim()).length - 1 > 2) {
        off.push(index + "=age-twice");
      }
      if ((!age || !age.textContent.trim()) && separator
        && (separator.style.display !== "none" || separator.textContent.trim())) {
        off.push(index + "=orphan-separator");
      }
    });
    const needed = screen === "Detail" ? 1 : 2;
    row(screen, state, "ds-phone-runs-list-columns", "phone run cards open whole, show age once, and leave no orphan separator",
      cards.length + " cards off=" + (off.length ? off.join(",") : "0"), cards.length >= needed && off.length === 0);
  }

  function rawAll(selector) {
    return Array.from(document.querySelectorAll(selector)).filter((node) => visible(node));
  }

  function dsHeaderRows(screen, state) {
    const head = header();
    const hr = head && visible(head);
    const brand = cdt904Query(".brand");
    const br = brand && visible(brand);
    row(screen, state, "ds-header-48-brand-48",
      "the mockup's 44 px header and 40 px brand row keep their grid",
      hr && br ? "head=" + hr.height.toFixed(2) + " brand=" + br.height.toFixed(2) : "absent",
      !!hr && !!br && Math.abs(hr.height - 44) <= 0.5 && Math.abs(br.height - 40) <= 0.5);
    if (!hr) return;
    const centre = hr.top + hr.height / 2;
    const kids = Array.from(head.children).filter((node) => visible(node));
    const off = kids.filter((node) => {
      const rect = node.getBoundingClientRect();
      return Math.abs(rect.top + rect.height / 2 - centre) > 1;
    }).map(desc);
    row(screen, state, "ds-head-row-centre",
      "every visible header child is centred on the header row",
      kids.length + " children off=" + (off.length ? off.join(",") : "0"), off.length === 0);
    const controls = rawAll("main > header .b");
    const controlOff = controls.filter((node) => Math.abs(node.getBoundingClientRect().height - 26) > 0.5);
    row(screen, state, "ds-controls-are-28px",
      "every header control keeps the mockup's 26 px box",
      controls.length + " controls off=" + controlOff.length, controls.length > 0 && controlOff.length === 0);
    const segments = rawAll("main > header .modes > *");
    const segmentOff = segments.filter((node) => Math.abs(node.getBoundingClientRect().height - 24) > 0.5);
    row(screen, state, "ds-segments-are-24px",
      "every segmented switch keeps its 24 px box",
      segments.length + " segments off=" + segmentOff.length,
      segments.length === 0 || segmentOff.length === 0);
    if (screen === "Runs") {
      const rowNode = cdt904Query(".board-row");
      const first = rowNode && Array.from(rowNode.children).find((node) => {
        const rect = node.getBoundingClientRect();
        return !node.hidden && rect.width > 0 && rect.height > 0
          && getComputedStyle(node).display !== "none";
      });
      const fr = first && first.getBoundingClientRect();
      const pad = head ? parseFloat(getComputedStyle(head).paddingLeft) : NaN;
      row(screen, state, "ds-shared-x",
        "the first Runs cell starts at the header's content gutter",
        fr && head ? "cell=" + fr.left.toFixed(2) + " header=" + hr.left.toFixed(2)
          + " gutter=" + pad : "absent",
        !!fr && !!head && Math.abs(fr.left - (hr.left + pad)) <= 1 && pad === 20);
    }
    const cut = rawAll("main > header h1, main > header .b, main > header .tab")
      .filter((node) => node.scrollWidth > node.clientWidth + 0.5).map(desc);
    row(screen, state, "ds-no-cut-label",
      "no header title, control, or segment is cut",
      cut.length ? cut.join(",") : "none", cut.length === 0);
    if (screen === "Needs") {
      const inbox = rawAll(".inbox .it");
      const offInbox = inbox.filter((node) => node.getBoundingClientRect().height < 35.5);
      row(screen, state, "ds-inbox-row-rides-the-36px-floor",
        "every inbox row keeps the 36 px row floor",
        inbox.length + " rows off=" + offInbox.length,
        inbox.length > 0 && offInbox.length === 0);
    }
    if (screen !== "Runs" && screen !== "Today") return;
    const listRows = rawAll(screen === "Runs" ? ".list .row" : ".wrap .line");
    const rowOff = listRows.filter((node) => Math.abs(node.getBoundingClientRect().height - 38) > 1);
    row(screen, state, "ds-list-row-36px",
      "every single-line list row keeps the mockup's 38 px box",
      listRows.length + " rows off=" + rowOff.length,
      listRows.length > 0 && rowOff.length === 0);
    const centreOff = [];
    listRows.slice(0, 4).forEach((node) => {
      const rect = node.getBoundingClientRect();
      const mid = rect.top + rect.height / 2;
      Array.from(node.children).forEach((kid) => {
        const kr = visible(kid);
        if (kr && Math.abs(kr.top + kr.height / 2 - mid) > 1.5) centreOff.push(desc(kid));
      });
    });
    row(screen, state, "ds-list-row-centre",
      "list rows centre their visible children",
      centreOff.length ? centreOff.join(",") : "centred", centreOff.length === 0);
    const baselineOff = [];
    listRows.slice(0, 4).forEach((node) => {
      Array.from(node.children).forEach((kid) => {
        if (!visible(kid) || !kid.textContent.trim()) return;
        if (parseFloat(getComputedStyle(kid).paddingTop) > 0) baselineOff.push(desc(kid));
      });
    });
    row(screen, state, "ds-list-row-baseline",
      "list text columns keep one baseline without added top padding",
      baselineOff.length ? baselineOff.join(",") : "one baseline", baselineOff.length === 0);
  }

  function dsTokenSets() {
    const sets = { colour: new Set(), len: new Set(), weight: new Set([400, 500, 600, 700]) };
    const normColour = (value) => {
      let m = /^#([0-9a-f]{6})$/i.exec(value);
      if (m) {
        const n = parseInt(m[1], 16);
        return "rgb(" + [(n >> 16) & 255, (n >> 8) & 255, n & 255].join(", ") + ")";
      }
      m = /^#([0-9a-f]{3})$/i.exec(value);
      if (m) {
        const h = m[1];
        const t = (c) => parseInt(c + c, 16);
        return "rgb(" + [t(h[0]), t(h[1]), t(h[2])].join(", ") + ")";
      }
      m = /^rgba?\(([^)]*)\)$/.exec(value);
      if (!m) return null;
      const parts = m[1].split(",").map((x) => x.trim());
      if (parts.length > 3 && parseFloat(parts[3]) === 0) return null;
      return "rgb" + (parts.length > 3 ? "a" : "") + "(" +
        parts.slice(0, 3).map((x) => parseFloat(x)).join(", ") +
        (parts.length > 3 ? ", " + parseFloat(parts[3]) : "") + ")";
    };
    const addText = (text) => {
      for (const match of String(text).matchAll(/#[0-9a-f]{3,8}\b|rgba?\([^)]*\)/gi)) {
        const colour = normColour(match[0]);
        if (colour) sets.colour.add(colour);
      }
      for (const match of String(text).matchAll(/-?\d+(?:\.\d+)?px/g)) {
        sets.len.add(parseFloat(match[0]));
      }
    };
    for (const sheet of Array.from(document.styleSheets)) {
      const owner = sheet.ownerNode;
      if (owner && /CDT-890 synthetic violations/.test(owner.textContent || "")) continue;
      let rules;
      try { rules = sheet.cssRules; } catch (err) { continue; }
      for (const rule of rules || []) addText(rule.cssText || "");
    }
    for (const node of document.querySelectorAll("[style]")) addText(node.getAttribute("style") || "");
    for (const style of [getComputedStyle(document.documentElement), getComputedStyle(document.body)]) {
      for (const name of style) {
        if (name.indexOf("--") === 0) addText(style.getPropertyValue(name));
      }
    }
    return sets;
  }

  function dsTokRows(screen, state) {
    const sets = dsTokenSets();
    const pxNum = (value) => /^-?\d+(?:\.\d+)?px$/.test(value) ? parseFloat(value) : null;
    const normColour = (value) => {
      const m = /^rgba?\(([^)]*)\)$/.exec(value);
      if (!m) return null;
      const parts = m[1].split(",").map((x) => x.trim());
      if (parts.length > 3 && parseFloat(parts[3]) === 0) return null;
      return "rgb" + (parts.length > 3 ? "a" : "") + "(" +
        parts.slice(0, 3).map((x) => parseFloat(x)).join(", ") +
        (parts.length > 3 ? ", " + parseFloat(parts[3]) : "") + ")";
    };
    const panels = [
      ["rail", "aside, .rail"], ["head", "main > header, .ph-h"],
      ["list", ".list"], ["board", ".board"], ["timeline", ".axis"],
      ["detail", ".card2, .sheet"], ["run-ticket", ".dlg"],
      ["inbox", ".inbox, .card"], ["chat", ".thread, .card"],
      ["digest", ".wrap, .card"], ["foot", "aside .foot, .rail"],
    ];
    panels.forEach(([name, selector]) => {
      const nodes = rawAll(selector);
      if (!nodes.length) return;
      const kids = [];
      nodes.forEach((node) => {
        kids.push(node);
        Array.from(node.querySelectorAll("*")).forEach((kid) => kids.push(kid));
      });
      const box = kids.filter((node) => visible(node));
      const colourOff = [];
      const typeOff = [];
      const radiusOff = [];
      const spaceOff = [];
      box.forEach((node) => {
        const style = getComputedStyle(node);
        ["color", "backgroundColor", "borderTopColor", "borderRightColor",
          "borderBottomColor", "borderLeftColor"].forEach((prop) => {
          const colour = normColour(style[prop]);
          if (colour && !sets.colour.has(colour)) colourOff.push(desc(node) + ":" + prop + "=" + style[prop]);
        });
        const size = pxNum(style.fontSize);
        if (size !== null && !sets.len.has(size)) typeOff.push(desc(node) + ":font-size=" + style.fontSize);
        const weight = parseFloat(style.fontWeight);
        if (!Number.isNaN(weight) && !sets.weight.has(weight)) typeOff.push(desc(node) + ":font-weight=" + style.fontWeight);
        ["borderTopLeftRadius", "borderTopRightRadius", "borderBottomLeftRadius", "borderBottomRightRadius"]
          .forEach((prop) => {
            const radius = pxNum(style[prop]);
            if (radius !== null && radius !== 0 && !sets.len.has(radius)) radiusOff.push(desc(node) + ":" + prop + "=" + style[prop]);
          });
        ["paddingTop", "paddingRight", "paddingBottom", "paddingLeft", "rowGap", "columnGap"]
          .forEach((prop) => {
            const space = pxNum(style[prop]);
            if (space !== null && space !== 0 && !sets.len.has(space)) spaceOff.push(desc(node) + ":" + prop + "=" + style[prop]);
          });
      });
      const emit = (law, expected, off) => row(screen, state, "ds-tok-" + name + "-" + law,
        expected, off.length ? off.length + " off: " + off.slice(0, 4).join(", ")
          : box.length + " boxes on token values", off.length === 0);
      emit("colour", "every painted colour is an approved value", colourOff);
      emit("type", "every font size and weight is approved", typeOff);
      emit("radius", "every radius is an approved value", radiusOff);
      emit("space", "every padding and gap is an approved value", spaceOff);
    });
  }

  (async () => {
    try {
      await whenSettled();
      await drain(4);
      foldHarnessPres();
      const screen = conf.screen || "";
      const phone = screen === "Phone" || window.innerWidth <= 640;
      const state = phone ? (window.innerWidth === 390 ? "phone-390" : "phone") : "expanded";
      measureState(screen, state);
      if (window.innerWidth <= 640) phoneFrameRows(screen, state);
      if (!phone && place() === "runs/timeline") timelineMockupRows(screen, state);
      if (phone && window.innerWidth === 390 && screen === "Phone") await phoneNeedsStripRows(screen, state);
      if (!phone) {
        railRows(screen);
        toggleRows(screen, "expanded");
        const toggle = cdt904Get("sidebar-toggle");
        if (toggle) {
          toggle.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
          await new Promise((resolve) => setTimeout(resolve, 60));
          measureState(screen, "collapsed");
          toggleRows(screen, "collapsed");
        } else fail("geometry: the page carries no visible sidebar toggle");
        if (document.body.dataset.view === "chat") chatMentionRows(screen, state);
      }
      if (conf.ds === true) {
        if (!phone) dsHeaderRows(screen, state);
        railCollapseRows(screen, state);
        dsWidthRows(screen, state);
        if (!phone && place() === "runs/list") dsRunsListColumns(screen, state);
        if (phone && place() === "runs/list" && document.body.dataset.runTicket !== "open"
          && (document.body.dataset.runDetail !== "open" || screen === "Detail")) {
          phoneRunsListRows(screen, state);
        }
      }
      if (conf.audit === true) dsTokRows(screen, state);
    } catch (err) {
      fail("geometry: " + (err && err.stack ? err.stack : String(err)));
    }
    el("conf-geometry", JSON.stringify({ screen: conf.screen || "", rows }));
  })();
})();
