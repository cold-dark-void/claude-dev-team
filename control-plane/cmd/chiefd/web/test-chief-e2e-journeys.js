// CDT-960 / SPEC-075 AC4: named operator journeys against the served page.
// The main driver injects its bounded CDP session and case runner.
"use strict";

export default async function runJourneys(ctx) {
  const {runCase, openFrom, closeCase, waitFor, pages, runID, runTicket, haltID, sleep, assert, emitRunEvent, origin, fetchJSON, hardFailures} = ctx;
  const railExpanded = (state) => state.rail && state.rail.rect.width > 150
    && state.rail.toggleVisible
    && state.rail.workspaceVisible && state.rail.navText.includes("Needs you")
    && state.rail.labelFontSizes.every((size) => size !== "0px")
    && state.rail.sectionDisplay !== "none" && state.rail.footVisible;
  const railToggleExpanded = (state) => railExpanded(state) && state.rail.ariaExpanded === "true";
  const openRunTicket = async (session) => {
    const opened = await session.openRunTicket();
    assert(opened, "Run a ticket control is missing");
  };
  const checkPhaseRows = async (session, api, pathname, selector, label = pathname) => {
    await session.navigate(pathname);
    const rows = await session.evaluate(`(() => Array.from(document.querySelectorAll(${JSON.stringify(selector)}))
      .filter((n) => n.getClientRects().length)
      .map((n) => ({id:n.dataset.mockupRun, text:n.innerText})))()`);
    assert(rows.length > 0, `${label} has no run rows`);
    for (const row of rows) {
      const served = api.runs.find((r) => r.run_id === row.id);
      assert(served, `${label} row ${row.id} is absent from /v1/runs`);
      if (served.phase) {
        assert(row.text.includes(`phase ${served.phase}`),
          `${label} ${row.id} shows ${JSON.stringify(row.text)}, want phase ${served.phase}`);
      } else {
        assert(!/phase\s+[a-z]/i.test(row.text),
          `${label} ${row.id} shows a phase when /v1/runs has none: ${JSON.stringify(row.text)}`);
      }
    }
  };
  const readRunDetail = (session) => session.evaluate(`(() => {
    const card = Array.from(document.querySelectorAll('.card2')).find((n) => n.getClientRects().length);
    if (!card) return null;
    const cells = Array.from(card.querySelectorAll('.grid2 > div, .kv > div'))
      .map((n) => n.textContent.trim());
    const value = (label) => {
      const at = cells.findIndex((item) => item === label);
      return at >= 0 ? cells[at + 1] || "" : "";
    };
    const acts = Array.from(card.querySelectorAll('.acts')).find((n) => n.getClientRects().length);
    const facts = Array.from(card.querySelectorAll('.grid2, .kv'))
      .map((n) => n.innerText).join(" ");
    return {phase:value("Phase"), host:value("Host"), facts,
      actions:acts ? acts.innerText : ""};
  })()`);
  const auditUntitledRow = async (session, api, pathname, id, rowSelector, idSelector, titleSelector,
    label = pathname) => {
    const served = api.runs.find((r) => r.run_id === id);
    await session.navigate(pathname);
    const key = await session.evaluate(`runKey(${JSON.stringify(served)})`);
    const reading = await session.evaluate(`(() => {
      const row = Array.from(document.querySelectorAll(${JSON.stringify(rowSelector)}))
        .find((n) => n.dataset.mockupRun === ${JSON.stringify(id)} && n.getClientRects().length);
      if (!row) return null;
      const idNode = row.querySelector(${JSON.stringify(idSelector)});
      const title = row.querySelector(${JSON.stringify(titleSelector)});
      return {id:idNode ? idNode.textContent.trim() : "",
        title:title ? title.textContent.trim() : "",
        titleHidden:!title || title.hidden || !title.getClientRects().length || !title.textContent.trim()};
    })()`);
    assert(reading, `${label} ${id} row is missing`);
    assert(reading.id === key, `${label} ${id} id cell = ${reading.id}, want ${key}`);
    assert(reading.titleHidden, `${label} ${id} repeats its id in the title line: ${JSON.stringify(reading)}`);
  };

  await openFrom("/runs?view=list", "list");
  await openFrom("/runs?view=board", "board");
  await openFrom("/needs", "needs");

  await closeCase("close-outside-click", async (session) => session.outsideClick());
  await closeCase("close-esc", async (session) => session.keyEscape());
  await closeCase("close-back-link", async (session) => {
    const clicked = await session.clickIfVisible(".card2 [data-back], .sheet [data-back], #detail a[href='/runs'], #detail [data-back], #detail-phone-back");
    assert(clicked, "no visible run-detail back link");
  });
  await runCase("click-inside-no-close", async (session) => {
    await session.navigate("/runs?view=list");
    await session.clickRun(runID, runTicket, "list");
    await waitFor(session, (s) => s.detailOpen);
    await session.click("#detail-body, #detail-run, .card2, .sheet").catch(() => {});
    const state = await session.state();
    assert(state.detailOpen, "click inside closed the run detail");
  });

  // DRIVER-RULING-960-SHIP-1 item 2: click the tab buttons only, never
  // navigate by URL; keep the running run emitting journal events into the
  // open detail while walking every tab, and assert Overview content returns
  // after each return.
  await runCase("walk-tabs-overview", async (session) => {
    const nowUTC = () => new Date().toISOString().replace(/\.\d{3}Z$/, "Z");
    let timer = null;
    let emitted = 0;
    const emit = () => {
      emitRunEvent(runID, "run_progress", {last_output_ts: nowUTC()});
      emitted += 1;
    };
    try {
      await session.navigate("/runs?view=list");
      await session.clickRun(runID, runTicket, "list");
      await waitFor(session, (s) => s.detailOpen && s.detailText.includes("CDT-960 output line 320"));
      emit();
      timer = setInterval(emit, 250);
      const expected = {
        output: ["Session output", "CDT-960 output line"],
        stages: ["Stages"],
        journal: ["Claimed"],
        decisions: ["Decision cards"],
      };
      const clickTab = async (tab) => {
        const clicked = await session.clickVisible(`.tabs [data-tab="${tab}"], #run-tab-${tab}, [data-run-tab="${tab}"], [data-tab="${tab}"]`);
        assert(clicked, `tab ${tab} is not clickable`);
      };
      const assertOverview = async () => {
        const state = await waitFor(session, (s) => s.detailOpen && s.activeTab === "overview"
          && (s.detailText.includes("Why it stopped") || s.detailText.includes("Premise"))
          && s.detailText.includes("Session output")
          && s.detailText.includes("CDT-960 output line 320"));
        assert(state.detailOpen, "run detail closed while returning to Overview");
      };
      await assertOverview();
      for (const tab of ["output", "stages", "journal", "decisions"]) {
        await clickTab(tab);
        await waitFor(session, (s) => s.activeTab === tab
          && expected[tab].every((marker) => s.detailText.includes(marker)));
        await clickTab("overview");
        await assertOverview();
      }
      assert(emitted >= 2, `journal events emitted during the tab walk: ${emitted}`);
    } finally {
      if (timer) clearInterval(timer);
    }
  }, {pauseStream: false});

  await runCase("run-ticket-cancel-reopen", async (session) => {
    await session.navigate("/needs");
    await openRunTicket(session);
    let state = await session.state();
    assert(state.dialogOpen, "Run a ticket did not open");
    await session.click("#rt-cancel, [data-conf='run-ticket-cancel-verb'], [data-mockup-action='cancel'], .dlg [data-action='cancel'], .rt-dlg [data-action='cancel']").catch(async () => {
      await session.keyEscape();
    });
    state = await session.state();
    assert(!state.dialogOpen, "Run a ticket cancel did not close");
    await openRunTicket(session);
    state = await session.state();
    assert(state.dialogOpen, "Run a ticket did not reopen");
  });

  await runCase("collapsed-sidebar-rail", async (session) => {
    for (const pathname of ["/today", "/runs?view=board"]) {
      await session.navigate(pathname);
      await session.evaluate(`localStorage.setItem("chief.sidebar", "expanded")`);
      await session.reload();
      const expanded = await session.state();
      assert(railExpanded(expanded), `${pathname} did not start with an expanded rail`);
      const expandedAudit = expanded.railAudit;
      assert(expandedAudit && expandedAudit.links.length >= 2 && expandedAudit.toggle,
        `${pathname} has no rail geometry to compare`);
      const expandedPitch = expandedAudit.links[1].top - expandedAudit.links[0].top;
      const expandedToggleY = expandedAudit.toggle.y;
      await session.click("#sidebar-toggle, [data-mockup-action='rail-toggle'], [data-action='rail-toggle'], aside .foot svg");
      const collapsed = await waitFor(session, (s) => s.rail && s.rail.state === "collapsed");
      const audit = collapsed.railAudit;
      assert(audit, `${pathname} has no collapsed rail audit`);
      assert(Math.abs(audit.scrollWidth - audit.clientWidth) <= 1 || audit.scrollWidth <= audit.clientWidth + 1,
        `${pathname} rail overflows horizontally: ${JSON.stringify(audit)}`);
      assert(audit.scrollHeight - audit.clientHeight <= 1,
        `${pathname} rail clips vertically: ${JSON.stringify(audit)}`);
      assert(audit.escapes.length === 0, `${pathname} sidebar elements escape the rail: ${JSON.stringify(audit.escapes)}`);
      assert(audit.labels.length === 0, `${pathname} collapsed rail still shows labels: ${JSON.stringify(audit.labels)}`);
      assert(!/Needs you|Runs|Chat|Today|Chief|v2\./.test(collapsed.rail.navText),
        `${pathname} collapsed rail exposes text: ${collapsed.rail.navText}`);
      assert(audit.links.length === 4, `${pathname} collapsed rail does not have four icon links`);
      const iconXs = audit.links.map((link) => link.iconX);
      assert(iconXs.every((x) => x !== null && Math.abs(x - iconXs[0]) <= 1),
        `${pathname} icon centers do not share one x: ${JSON.stringify(iconXs)}`);
      const widths = audit.links.map((link) => link.width);
      const heights = audit.links.map((link) => link.height);
      assert(audit.links.every((link) => Math.abs(link.width - link.height) <= 1
        && Math.abs(link.width - widths[0]) <= 1 && Math.abs(link.height - heights[0]) <= 1),
        `${pathname} icon hit areas are not identical squares: ${JSON.stringify(audit.links)}`);
      assert(Math.abs((audit.links[1].top - audit.links[0].top) - expandedPitch) <= 1,
        `${pathname} collapsed row pitch differs from expanded: ${JSON.stringify({expandedPitch, collapsed: audit.links})}`);
      for (const link of audit.links) {
        assert(link.title && link.aria, `${pathname} icon ${link.key} lacks title/aria-label`);
      }
      for (const key of ["needs", "runs"]) {
        const link = audit.links.find((item) => item.key === key);
        assert(link && link.badge && link.badge.visible && /^\d+$/.test(link.badge.text)
          && link.badge.position === "absolute"
          && link.badge.left >= link.left - 1 && link.badge.right <= link.right + 1
          && link.badge.top >= link.top - 1 && link.badge.bottom <= link.bottom + 1,
        `${pathname} ${key} count is not a corner badge: ${JSON.stringify(link)}`);
      }
      assert(audit.brandMark, `${pathname} collapsed brand mark is missing`);
      assert(audit.toggle && audit.toggle.visible && audit.toggle.aria === "false",
        `${pathname} collapsed toggle is not visible with aria-expanded=false`);
      assert(Math.abs(audit.toggle.y - expandedToggleY) <= 1,
        `${pathname} toggle moved vertically: ${JSON.stringify({expandedToggleY, collapsed: audit.toggle})}`);
      assert(Math.abs(audit.toggle.x - iconXs[0]) <= 1,
        `${pathname} toggle is not centered on the icon axis`);
      assert(collapsed.main && Math.abs(collapsed.main.left - (collapsed.rail.rect.right)) <= 1,
        `${pathname} main does not start at the rail edge: ${JSON.stringify({main:collapsed.main, rail:collapsed.rail.rect})}`);
      assert(!collapsed.horizontal, `${pathname} collapsed rail causes horizontal scroll`);
      await session.click("#sidebar-toggle, [data-mockup-action='rail-toggle'], [data-action='rail-toggle'], aside .foot svg");
      const restored = await waitFor(session, (s) => railExpanded(s));
      assert(restored.rail.navText.includes("Needs you") && restored.rail.navText.includes("Runs"),
        `${pathname} labels did not return after expanding`);
    }
  }, {path:"/today", pauseStream:false});

  await runCase("sidebar-collapse-reload", async (session) => {
    for (const pathname of pages) {
      await session.navigate(pathname);
      let state = await session.state();
      assert(railExpanded(state), `${pathname} desktop Rail is not visibly expanded by default: ${JSON.stringify(state.rail)}`);
      await session.click("#sidebar-toggle, [data-mockup-action='rail-toggle'], [data-action='rail-toggle'], aside .foot svg");
      state = await waitFor(session, (s) => s.rail && s.rail.rect.width < 100);
      assert(state.rail.stored === "collapsed", `${pathname} collapsed Rail choice was not stored`);
      assert(state.rail.ariaExpanded === "false",
        `${pathname} collapsed Rail toggle aria-expanded is not false: ${JSON.stringify(state.rail)}`);
      await session.reload();
      state = await session.state();
      assert(state.rail && state.rail.rect.width < 100 && state.rail.stored === "collapsed", `${pathname} collapsed Rail did not persist`);
      assert(state.rail.ariaExpanded === "false",
        `${pathname} reloaded collapsed Rail toggle aria-expanded is not false: ${JSON.stringify(state.rail)}`);
      await session.click("#sidebar-toggle, [data-mockup-action='rail-toggle'], [data-action='rail-toggle'], aside .foot svg");
      state = await waitFor(session, (s) => s.rail && s.rail.rect.width > 150 && s.rail.ariaExpanded === "true");
      await session.reload();
      state = await session.state();
      assert(railToggleExpanded(state) && state.rail.stored === "expanded", `${pathname} expanded Rail did not persist with its toggle state`);
    }
  }, {path:"/needs", pauseStream:false});

  await runCase("sidebar-default", async (session) => {
    const state = await session.state();
    assert(railToggleExpanded(state), `desktop Rail default toggle is not expanded: ${JSON.stringify(state.rail)}`);
  }, {path:"/needs"});

  // DRIVER-RULING-960-SHIP-1 item 3: every page's sidebar toggle exposes its
  // state through aria-expanded.
  await runCase("sidebar-toggle-aria-expanded", async (session) => {
    for (const pathname of pages) {
      await session.navigate(pathname);
      const state = await session.state();
      assert(state.rail && state.rail.toggleVisible && state.rail.ariaExpanded === "true",
        `${pathname} sidebar toggle does not expose aria-expanded=true: ${JSON.stringify(state.rail)}`);
    }
  }, {path:"/today", pauseStream:false});

  // DRIVER-RULING-960-SHIP-1 item 3: a v2.10.60 stored Rail value uses
  // SIDEBAR_KEY "chief.sidebar" with "collapsed"/"expanded" (git show
  // b71b53a6:control-plane/cmd/chiefd/web/app.js); a reload honors it.
  await runCase("sidebar-v21060-stored-rail", async (session) => {
    await session.evaluate(`localStorage.setItem("chief.sidebar", "collapsed")`);
    await session.reload();
    let state = await session.state();
    assert(state.rail && state.rail.rect.width < 100 && state.rail.stored === "collapsed",
      `stored v2.10.60 collapsed Rail choice was not honored: ${JSON.stringify(state.rail)}`);
    assert(state.rail.ariaExpanded === "false",
      `stored collapsed Rail toggle aria-expanded is not false: ${JSON.stringify(state.rail)}`);
    await session.click("#sidebar-toggle, [data-mockup-action='rail-toggle'], [data-action='rail-toggle'], aside .foot svg");
    state = await waitFor(session, (s) => s.rail && s.rail.rect.width > 150 && s.rail.ariaExpanded === "true");
    assert(state.rail.stored === "expanded", "expanding after the stored collapse did not store expanded");
  }, {path:"/needs"});

  await runCase("dark-theme-every-page", async (session) => {
    await session.navigate("/needs");
    await openRunTicket(session);
    const themeDom = await session.evaluate(`(() => {
      const legacy = Array.from(document.querySelectorAll("#rt-theme")).map((n) => n.id);
      const mockup = Array.from(document.querySelectorAll("[data-mockup-action='ticket-theme']")).map((n) => n.id);
      return {legacy, mockup};
    })()`);
    assert(themeDom.legacy.length === 1 && themeDom.mockup.length === 1
      && themeDom.mockup[0] && themeDom.mockup[0] !== "rt-theme",
    `Run a ticket must clone one uniquely identified theme control: ${JSON.stringify(themeDom)}`);
    const toggled = await session.clickText('#rt-theme, button, [role="button"], [data-action="theme"], [data-mockup-action="theme"], [data-mockup-action="ticket-theme"]', "Switch to the dark theme");
    assert(toggled, "dark theme switch is missing from the visible Run a ticket dialog");
    for (const pathname of [...pages, `/runs/${runID}`]) {
      await session.navigate(pathname);
      const state = await session.state();
      const darkTokens = state.theme.app === "#111113" && state.theme.side === "#0c0c0e"
        && state.theme.text === "#ececef";
      const darkPaint = state.theme.background === "rgb(17, 17, 19)"
        && state.theme.color === "rgb(236, 236, 239)";
      assert(darkTokens && darkPaint,
        `dark theme did not render dark tokens and computed paint on ${pathname}: ${JSON.stringify(state.theme)}`);
    }
  });

  await runCase("browser-back-forward", async (session) => {
    await session.navigate("/today");
    await session.click("#nav-runs, a[href='/runs'], [data-k='runs']").catch(async () => {
      await session.clickText("a,button", "^Runs$");
    });
    await sleep(700);
    await session.clickRun(runID, runTicket, "list");
    await waitFor(session, (s) => s.detailOpen);
    await session.evaluate("history.back()");
    await sleep(700);
    let state = await session.state();
    assert(!state.detailOpen && state.url.includes("/runs"), `Back did not return to Runs: ${state.url}`);
    await session.evaluate("history.forward()");
    await sleep(700);
    state = await waitFor(session, (s) => s.detailOpen);
    assert(state.detailOpen, "Forward did not reopen the run");
  });

  await runCase("overlay-output-scroll", async (session) => {
    await session.navigate("/runs?view=list");
    await session.clickRun(runID, runTicket, "list");
    await waitFor(session, (s) => s.detailOpen);
    await session.click(".tabs [data-tab='output'], #run-tab-output, [data-run-tab='output'], [data-tab='output']");
    await sleep(1000);
    await session.click("#output-raw").catch(() => {});
    await sleep(500);
    const state = await session.state();
    assert(state.output, "output log is missing from the visible run detail");
    assert(state.output.scrollHeight > state.output.clientHeight,
      `output log does not overflow: ${JSON.stringify(state.output)}`);
    assert(["auto", "scroll"].includes(state.output.overflowY), `output overflowY=${state.output.overflowY}`);
    assert(state.detail && state.detail.width >= (state.clientWidth - (state.rail ? state.rail.rect.width : 0)) * 0.9,
      `detail does not fill content area: ${JSON.stringify(state.detail)}`);
    assert(state.detail.height >= 800 * 0.9, `detail is too small: ${JSON.stringify(state.detail)}`);
    const scrolled = await session.scrollOutput();
    assert(scrolled, "output log did not scroll");
  });

  await runCase("review3-phase-desktop", async (session) => {
    const api = await fetchJSON(`${origin}/v1/runs`);
    await checkPhaseRows(session, api, "/runs?view=list", ".row[data-mockup-run]");
    await checkPhaseRows(session, api, "/runs?view=board", ".card[data-mockup-run]");
    await checkPhaseRows(session, api, "/needs", ".it[data-mockup-run]");
    for (const served of api.runs) {
      await session.navigate(`/runs/${encodeURIComponent(served.run_id)}`);
      const detail = await readRunDetail(session);
      const shown = detail ? detail.phase : "";
      assert(shown === (served.phase || ""),
        `run detail ${served.run_id} shows phase ${JSON.stringify(shown)}, want ${served.phase || "none"}`);
    }
  });

  await runCase("review3-phase-phone", async (session) => {
    const api = await fetchJSON(`${origin}/v1/runs`);
    await checkPhaseRows(session, api, "/runs?view=list", ".card[data-mockup-run]", "phone Runs");
  }, {width:390, height:844});

  await runCase("review3-request-guard", async (session) => {
    for (const pathname of ["/chat", "/needs", "/runs/E2E-HALT"]) {
      await session.navigate(pathname);
      await session.reload();
      await sleep(300);
      const chatRequests = session.requests.filter((url) => new URL(url, origin).pathname === "/v1/chat");
      assert(chatRequests.length === 0, `${pathname} requested unsupported /v1/chat: ${chatRequests.join(", ")}`);
    }
    const synthetic = {errors:[{kind:"http", url:`${origin}/v1/chat`, status:404, page:"/chat"}],
      streamURLs:[], fontURLs:[]};
    assert(hardFailures(synthetic, null).some((failure) => failure.includes("404")),
      "the failed-request check did not reject a 404");
  });

  await runCase("review3-host-and-resume-actions", async (session) => {
    const api = await fetchJSON(`${origin}/v1/runs`);
    await session.navigate("/runs?view=list");
    await session.clickRun(runID, runTicket, "list");
    await waitFor(session, (s) => s.detailOpen);
    const hosted = await readRunDetail(session);
    assert(hosted && hosted.host === "grok", `run detail Host = ${JSON.stringify(hosted && hosted.host)}, want grok`);
    assert(!/Resume:/.test(hosted.facts), `resume state remains in a fact row: ${hosted.facts}`);
    const served = api.runs.find((r) => r.run_id === runID);
    const expectedResume = await session.evaluate(`allowedActionsFor(${JSON.stringify(served)}).some((a) => a.verb === "resume")
      ? "Resume: Available" : "Resume: Not available"`);
    assert(hosted.actions.includes(expectedResume),
      `run detail actions ${JSON.stringify(hosted.actions)} lack ${expectedResume}`);
    const noHost = api.runs.find((r) => !r.host && r.run_id === "E2E-FLOOD");
    assert(noHost, "no-host fixture is missing");
    await session.navigate("/runs?view=list");
    await session.clickRun(noHost.run_id, noHost.ticket, "list");
    await waitFor(session, (s) => s.detailOpen);
    const dashed = await readRunDetail(session);
    assert(dashed && dashed.host === "—", `hostless run detail Host = ${JSON.stringify(dashed && dashed.host)}, want —`);
    assert(!/Resume:/.test(dashed.facts), `hostless resume state remains in facts: ${dashed.facts}`);
  });

  await runCase("review3-untitled-desktop", async (session) => {
    const api = await fetchJSON(`${origin}/v1/runs`);
    await auditUntitledRow(session, api, "/runs?view=list", runID, ".row[data-mockup-run]", ".id", ".ti");
    await auditUntitledRow(session, api, "/runs?view=board", runID, ".card[data-mockup-run]", ".top span", ".ti");
    await auditUntitledRow(session, api, "/needs", haltID, ".it[data-mockup-run]", ".a span", ".b1");
  });

  await runCase("review3-untitled-phone", async (session) => {
    const api = await fetchJSON(`${origin}/v1/runs`);
    await auditUntitledRow(session, api, "/runs?view=list", runID,
      ".card[data-mockup-run]", ".top span", ".ti", "phone Runs");
  }, {width:390, height:844});

  await runCase("review3-needs-question-and-meta", async (session) => {
    const api = await fetchJSON(`${origin}/v1/runs`);
    const select = async (id) => {
      await session.evaluate(`(() => {
        const row = Array.from(document.querySelectorAll('.it[data-mockup-run]'))
          .find((n) => n.dataset.mockupRun === ${JSON.stringify(id)} && n.getClientRects().length);
        if (row) row.click();
      })()`);
      await sleep(500);
    };
    const reading = () => session.evaluate(`(() => {
      const pane = Array.from(document.querySelectorAll('.body > div')).find((n) => !n.classList.contains('inbox') && n.getClientRects().length);
      if (!pane) return null;
      const question = pane.querySelector('div[style*="font-size:18px"]');
      const meta = pane.querySelector(':scope > div.t2');
      const choices = Array.from(pane.querySelectorAll('.opt b')).map((n) => n.textContent.trim());
      return {question:question ? question.textContent.trim() : "", meta:meta ? meta.textContent.trim() : "", choices};
    })()`);
    await session.navigate("/needs");
    await select("E2E-NEEDS");
    const stalled = await reading();
    assert(stalled, "stalled Needs-you pane is missing");
    assert(!/resume/i.test(stalled.question), `question names an unoffered action: ${stalled.question}`);
    assert(stalled.question === "The session went quiet. Retry it or stop it?",
      `question does not name exactly the offered Retry and Stop: ${stalled.question}`);
    assert(!stalled.choices.some((label) => /resume/i.test(label)),
      `stalled fixture unexpectedly offers Resume: ${stalled.choices}`);
    await select(haltID);
    const halted = await reading();
    const served = api.runs.find((r) => r.run_id === haltID);
    const expectedMeta = [served.host || "—", served.model || "—", served.phase || "—"].join(" · ");
    assert(halted && halted.meta === expectedMeta,
      `Needs-you meta = ${JSON.stringify(halted && halted.meta)}, want ${expectedMeta}`);
    for (const token of ["tier-default", "orchestrate", "stint", "phase claim"]) {
      assert(!halted.meta.includes(token), `Needs-you meta retains internal token ${token}: ${halted.meta}`);
    }
  });

  await runCase("review3-timeline-span-and-footer", async (session) => {
    await session.navigate("/runs?view=timeline");
    const synthetic = await session.evaluate(`(() => {
      const now = Date.now();
      const start = now - 6 * 3600000;
      const stamp = (ms) => new Date(ms).toISOString();
      const row = {run_id:"E2E-RUNNING", state:"running", last_heartbeat_ts:stamp(now),
        lifecycle:[{kind:"run_claimed",ts:stamp(start)}, {kind:"run_started",ts:stamp(start)}]};
      const span = timelineStartEnd(row, [], now);
      const bar = timelineBar(row, [], {start:start - 1000, end:now}, now, span);
      return {start:span.start, expected:start, end:span.end, now, width:bar && bar.width};
    })()`);
    assert(Math.abs(synthetic.start - synthetic.expected) < 1000,
      `timeline ignored the run lifecycle start: ${JSON.stringify(synthetic)}`);
    assert(synthetic.width > 50, `timeline running bar is only a stub: ${JSON.stringify(synthetic)}`);
    const reading = await session.evaluate(`(() => {
      const lane = Array.from(document.querySelectorAll('.lane[data-mockup-run]'))
        .find((n) => n.dataset.mockupRun === ${JSON.stringify(runID)} && n.getClientRects().length);
      if (!lane) return null;
      const track = lane.querySelector('.tr');
      const bar = track && track.querySelector('u[data-outcome], u');
      if (!track || !bar) return {lane:true, bar:false};
      const tr = track.getBoundingClientRect();
      const br = bar.getBoundingClientRect();
      return {lane:true, bar:true, fraction:br.width / tr.width,
        footer:document.body.innerText.includes("one outcome bar per run")};
    })()`);
    assert(reading && reading.bar && reading.fraction > 0.15,
      `served Timeline running bar does not span start to now: ${JSON.stringify(reading)}`);
    assert(!reading.footer, "Timeline still prints the outcome-bar footer hint");
  });

  await runCase("review3-copy-and-chat-mentions", async (session) => {
    await session.navigate("/today");
    let text = await session.evaluate("document.body.innerText");
    assert(text.includes("No decisions answered today."), `Today empty copy is wrong: ${text}`);
    await session.navigate("/runs?view=board");
    await session.evaluate(`boardFilter = "done"; scheduleMockupRender();`);
    await sleep(500);
    text = await session.evaluate("document.body.innerText");
    assert(text.includes("No suspended runs."), `Board suspended empty copy is wrong: ${text}`);
    await session.navigate("/chat");
    const threadState = await session.evaluate(`(() => {
      const thread = Array.from(document.querySelectorAll('.thread')).find((n) => n.getClientRects().length);
      return thread ? thread.innerText : "";
    })()`);
    const expectedState = await session.evaluate(`(() => {
      const thread = Array.from(document.querySelectorAll('.thread')).find((n) => n.getClientRects().length);
      const chip = thread && thread.querySelector('a.run[data-mockup-run]');
      const row = chip && runs.find((r) => r.run_id === chip.dataset.mockupRun);
      return row ? chatStateWord(row) : "";
    })()`);
    assert(expectedState && threadState.includes(expectedState),
      `Chat state does not match the run in sentence case: ${JSON.stringify({expectedState, threadState})}`);
    assert(!/stalled · operator halt/.test(threadState), `Chat retains raw halt wording: ${threadState}`);
    await session.evaluate(`boardFilter = "done"; scheduleMockupRender();`);
    await sleep(500);
    const mentions = await session.evaluate(`(() => {
      const thread = Array.from(document.querySelectorAll('.thread')).find((n) => n.getClientRects().length);
      const chips = Array.from(document.querySelectorAll('.ctx a.run')).filter((n) => n.getClientRects().length)
        .map((n) => ({id:n.dataset.mockupRun, key:n.textContent.trim()}));
      return {thread:thread ? thread.innerText : "", chips};
    })()`);
    for (const chip of mentions.chips) {
      const mentionedKey = chip.key.split(" · ")[0];
      assert(mentions.thread.includes(mentionedKey) || (chip.id && mentions.thread.includes(chip.id)),
        `Chat side panel lists an unmentioned run ${JSON.stringify(chip)}`);
    }
  });

  await runCase("review3-phone-ship-time", async (session) => {
    await session.navigate("/today");
    const reading = await session.evaluate(`(() => {
      const heading = Array.from(document.querySelectorAll('.sh')).find((n) => n.textContent.trim() === "Ships that landed");
      const box = heading && heading.nextElementSibling;
      const line = box && Array.from(box.querySelectorAll('.line')).find((n) => n.getClientRects().length);
      const time = line && line.querySelector('.t3');
      if (!line || !time) return null;
      const lr = line.getBoundingClientRect();
      const tr = time.getBoundingClientRect();
      return {lineLeft:lr.left, lineRight:lr.right, timeLeft:tr.left, timeRight:tr.right,
        lineWidth:lr.width, time:time.textContent.trim()};
    })()`);
    assert(reading, "phone Ships that landed row or time is missing");
    assert(reading.timeRight > reading.lineLeft + reading.lineWidth * 0.75
      && reading.lineRight - reading.timeRight < 24,
      `phone ship time is not at the right edge: ${JSON.stringify(reading)}`);
  }, {width:390, height:844});

  await runCase("review3-working-icon-baseline", async (session) => {
    const read = () => session.evaluate(`(() => {
      const heading = Array.from(document.querySelectorAll('.sh')).find((n) => n.textContent.trim() === "Working now");
      const box = heading && heading.nextElementSibling;
      const icon = box && box.querySelector('svg');
      const textNode = box && Array.from(box.childNodes).find((n) => n.nodeType === 3 && /working/.test(n.textContent));
      if (!icon || !textNode) return null;
      const range = document.createRange();
      range.selectNodeContents(textNode);
      const ir = icon.getBoundingClientRect();
      const tr = range.getBoundingClientRect();
      return {iconCenter:ir.top + ir.height / 2, textCenter:tr.top + tr.height / 2,
        delta:Math.abs(ir.top + ir.height / 2 - (tr.top + tr.height / 2))};
    })()`);
    await session.navigate("/today");
    const desktop = await read();
    assert(desktop, "Today Working now icon or text is missing");
    assert(desktop.delta <= 2, `Working now icon is off the desktop text baseline: ${JSON.stringify(desktop)}`);
    await session.call("Emulation.setDeviceMetricsOverride", {
      width:390, height:844, deviceScaleFactor:1, mobile:true,
    });
    await session.navigate("/today");
    const phone = await read();
    assert(phone, "phone Working now icon or text is missing");
    assert(phone.delta <= 2, `Working now icon is off the phone text baseline: ${JSON.stringify(phone)}`);
  });

};
