// CDT-904 AC15 (SPEC-064 ### CDT-904): the live-snapshot shot driver. Slots in
// before app.js, exactly where conformance/render-boot.js slots in for the
// fixture renders, and does the same three jobs against the live snapshot:
// seed the shot's theme, paint the shot's screen through the page's own verbs,
// and apply the shot's open action. It asserts nothing and patches no page
// code — the page's own showView, setRunsMode, openDetail, and inbox pick are
// what put each screen on the frame.
//
// The staged conf-boot.js names the screen (window.__conf.screen); the query
// names the theme and the open action:
//   ?theme=light|dark   the theme, seeded before app.js's own boot reads it
//   ?open=run-page      the overlay, raised by the page's openDetail on ?run=
//   ?open=needs-pick    the Needs-you card, opened by one click on the pick
//   ?open=board-pick    the runs list's row pick, through the page's own
//                       pickRunsRun; ?filter=all opens the terminal bands first
//   ?open=run-ticket    the Run a ticket dialog, opened by its own Ctrl+K
(() => {
  "use strict";

  const q = new URLSearchParams(location.search);
  const theme = q.get("theme") === "dark" ? "dark" : "light";
  try { localStorage.setItem("chief.theme", theme); } catch (err) { /* private mode */ }

  // The screen-to-view map is render-boot's, kept in step with it: the Runs page
  // is one view told apart by its mode, and the run detail is an overlay over
  // the list, so a Detail shot is the list with the overlay raised.
  const VIEWS = { Needs: "triage", Runs: "runs", Detail: "runs", Kanban: "runs",
    Timeline: "runs", Chat: "chat", Today: "summary", RunTicket: "runs",
    PhoneNeeds: "triage", PhoneRuns: "runs", PhoneDetail: "runs",
    PhoneChat: "chat", PhoneToday: "summary" };
  const MODES = { Runs: "list", Detail: "list", Kanban: "board",
    Timeline: "timeline", RunTicket: "list", PhoneRuns: "list", PhoneDetail: "list" };

  window.addEventListener("load", () => {
    const conf = window.__conf || {};
    const screen = conf.screen || "";
    const view = VIEWS[screen];
    if (view && window.showView) window.showView(view);
    const mode = MODES[screen];
    if (mode && window.setRunsMode) window.setRunsMode(mode);
    const open = q.get("open") || "";
    const run = q.get("run") || "";
    const filter = q.get("filter") || "";
    const stateTab = document.getElementById(`runs-filter-${filter}`);
    if (stateTab && ["all", "active", "done"].includes(filter)) stateTab.click();
    else if (filter && window.setRunsFilter) window.setRunsFilter(filter);
    if (open === "run-page" && window.openDetail) {
      window.openDetail(run || conf.pick || "");
    } else if (open === "board-pick" && window.pickRunsRun) {
      // The row answers a click through the page's one pick seam, so the shot
      // and the reading show the shipped pick path: the row marked, the
      // overlay raised as the page's only detail surface.
      window.pickRunsRun(run || conf.pick || "");
    } else if (open === "needs-pick") {
      const pick = document.querySelector("#inbox-list a.inbox-pick[data-run=\""
        + (run || conf.pick || "") + "\"]");
      if (pick) {
        pick.dispatchEvent(new MouseEvent("click",
          { bubbles: true, cancelable: true, view: window }));
      }
    } else if (open === "run-ticket") {
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "k", ctrlKey: true, bubbles: true }));
      const field = document.getElementById("rt-ticket");
      if (field) {
        field.value = "CDT-846";
        field.dispatchEvent(new Event("input", { bubbles: true }));
      }
    }
  });
})();
