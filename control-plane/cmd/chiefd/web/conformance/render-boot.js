// The acceptance render's stage driver (CDT-763-F2 T23): seeds the theme and
// applies the screen's own view and open action, then leaves the page alone.
// No measurement, no assertions — the renderer screenshots the page as the
// operator's browser lays it out.
//
// The query carries the shot's state: ?theme=light|dark seeds chief.theme
// before app.js boots, and ?open=run-ticket|run-result|run-error|run-page|
// needs-halt|sheet applies the screen's open action after the boot (the Run a
// ticket dialog's Ctrl+K, its route answer seeded through the page's own status
// verb, the run page's openDetail on the staged pick, the Needs-you inbox row's
// pick click that opens the halt card (CDT-871 AC2), the phone's run-detail
// sheet (CDT-872 AC5)).
// CDT-870 AC4 adds ?tab=overview|output|stages|journal|decisions: the tab the
// overlay opens on, applied through the page's own showRunTab, so a tab shot is
// the page's own tab switch and writes no URL.
//
// The view is the screen's own (CDT-763-F2 QA): the live lane takes it from
// measure.js's state map, and the render mode ships no measurement driver, so
// without this the staged page boots on the page's default view — every
// screen's shot would be the Needs-you screen. Same map, same keys, read
// through the page's own showView.
(function () {
  const q = new URLSearchParams(location.search);
  const theme = q.get("theme") === "dark" ? "dark" : "light";
  try { localStorage.setItem("chief.theme", theme); } catch (err) { /* private mode */ }
  // CDT-868 AC1/AC5: the Runs page is one view told apart by its mode, so the
  // shot's screen names a view and a mode; the Console screen is gone with the
  // page. The mode lands through the page's own setRunsMode, so the URL, the
  // mode marks, and the paint all follow the shipped rule.
  // CDT-870 AC1: the run detail is an overlay over the Runs list, so the Detail
  // screen's shot is the Runs page in its list mode with the overlay raised —
  // the retired `detail` view has no place left to paint.
  const VIEWS = { Runs: "runs", Needs: "triage", Detail: "runs",
    Today: "summary", Kanban: "runs", Timeline: "runs", Chat: "chat",
    RunTicket: "runs", RunTicketChat: "chat", RunTicketRuns: "runs",
    RunTicketResult: "runs", RunTicketError: "runs", Phone: "summary",
    // CDT-872 AC4/AC5: the phone's Needs-you page and its run-detail sheet,
    // shot through the 390 px frame the Phone screen ships.
    PhoneNeeds: "triage", PhoneDetail: "runs", PhoneRuns: "runs",
    PhoneChat: "chat", PhoneToday: "summary" };
  const MODES = { Runs: "list", Kanban: "board", Timeline: "timeline",
    Detail: "list",
    RunTicket: "list", RunTicketRuns: "list", RunTicketResult: "list",
    RunTicketError: "list", PhoneDetail: "list", PhoneRuns: "list" };
  const open = q.get("open") || "";
  const tab = q.get("tab") || "";
  window.addEventListener("load", () => {
    const screen = (window.__conf && window.__conf.screen) || "";
    const view = VIEWS[screen];
    if (view && window.showView) window.showView(view);
    const mode = MODES[screen];
    if (mode && window.setRunsMode) window.setRunsMode(mode);
    if (open === "run-ticket" || open === "run-result" || open === "run-error") {
      // The dialog opens by the page's own shortcut: one keydown its document
      // listener answers (CDT-869 AC1). The ticket field answers by its own
      // input verb, so the premise line composes the picks the mockup draws
      // and the suggestion list rides the served store read (AC3, AC4).
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "k", ctrlKey: true, bubbles: true }));
      const field = document.getElementById("rt-ticket");
      if (field) {
        field.value = "CDT-847";
        field.dispatchEvent(new Event("input", { bubbles: true }));
      }
      // The result and error states render through the page's own status verb
      // — the same rtSay the route handler calls (AC7). No page code is
      // patched: the words are the route answer's own shape.
      if (open === "run-result" && window.rtSay) {
        window.rtSay("routed", "Run CDT-847-r1 started. "
          + "Model sonnet (map). The Chief runs /orchestrate CDT-847 "
          + "--tier=standard --autopilot=patch.");
      }
      if (open === "run-error" && window.rtSay) {
        window.rtSay("refused", 'Refused (400): chief: invalid input: "ship" '
          + "is not one of orchestrate, kickoff, epic, debug");
      }
    } else if (open === "run-page" && window.openDetail) {
      // ?run=<id> names another recorded row, so a shot can show a run whose
      // gate refuses a verb (the disabled-verb state CDT-870 AC7 draws).
      const opened = window.openDetail(q.get("run")
        || (window.__conf && window.__conf.pick) || "");
      // The tab is the overlay's own switch (AC4): the page's verb, so the shot
      // shows the tab the query names on the run path the open wrote.
      if (tab && opened && typeof opened.then === "function") {
        opened.then(() => { if (window.showRunTab) window.showRunTab(tab); });
      }
    } else if (open === "needs-halt" && window.__conf) {
      // CDT-871 AC2/AC9: the halt card opens by the inbox's own pick verb —
      // one click on the row, so the shot shows the shipped selection path
      // (the row's selected mark, the card's facts) and no invented state.
      // ?run=<id> names another recorded row; the default is the staged pick.
      const pick = document.querySelector("#inbox-list a.inbox-pick[data-run=\""
        + (q.get("run") || (window.__conf && window.__conf.pick) || "") + "\"]");
      if (pick) {
        pick.dispatchEvent(new MouseEvent("click",
          { bubbles: true, cancelable: true, view: window }));
      }
    } else if (open === "sheet" && window.openDetail) {
      // CDT-872 AC5: the phone's run detail is the sheet the same openDetail
      // verb raises — the phone's own layout paints it as the bottom sheet over
      // the dimmed Runs list. No driver patches the sheet in.
      window.openDetail(q.get("run")
        || (window.__conf && window.__conf.pick) || "");
    }
  });
})();
