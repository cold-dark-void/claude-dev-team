// CDT-960 / SPEC-075 AC4: named operator journeys against the served page.
// The main driver injects its bounded CDP session and case runner.
"use strict";

export default async function runJourneys(ctx) {
  const {runCase, openFrom, closeCase, waitFor, pages, runID, runTicket, sleep, assert, emitRunEvent} = ctx;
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

  await runCase("sidebar-collapse-reload", async (session) => {
    let state = await session.state();
    assert(railExpanded(state), `desktop Rail is not visibly expanded by default: ${JSON.stringify(state.rail)}`);
    await session.click("#sidebar-toggle, [data-mockup-action='rail-toggle'], [data-action='rail-toggle'], aside .foot svg");
    state = await waitFor(session, (s) => s.rail && s.rail.rect.width < 100);
    assert(state.rail.stored === "collapsed", "collapsed Rail choice was not stored");
    assert(state.rail.ariaExpanded === "false",
      `collapsed Rail toggle aria-expanded is not false: ${JSON.stringify(state.rail)}`);
    await session.reload();
    state = await session.state();
    assert(state.rail && state.rail.rect.width < 100 && state.rail.stored === "collapsed", "collapsed Rail did not persist");
    assert(state.rail.ariaExpanded === "false",
      `reloaded collapsed Rail toggle aria-expanded is not false: ${JSON.stringify(state.rail)}`);
    await session.click("#sidebar-toggle, [data-mockup-action='rail-toggle'], [data-action='rail-toggle'], aside .foot svg");
    state = await waitFor(session, (s) => s.rail && s.rail.rect.width > 150 && s.rail.ariaExpanded === "true");
    await session.reload();
    state = await session.state();
    assert(railToggleExpanded(state) && state.rail.stored === "expanded", "expanded Rail did not persist with its toggle state");
  }, {path:"/needs"});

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

};
