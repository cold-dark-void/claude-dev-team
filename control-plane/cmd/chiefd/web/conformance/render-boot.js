// The acceptance render's stage driver (CDT-763-F2 T23): seeds the theme and
// applies the screen's own view and open action, then leaves the page alone.
// No measurement, no assertions — the renderer screenshots the page as the
// operator's browser lays it out.
//
// The query carries the shot's state: ?theme=light|dark seeds chief.theme
// before app.js boots, and ?open=palette|run-page|menu applies the screen's
// open action after the boot (the palette's Ctrl+K, the run page's
// openDetail on the staged pick, the phone menu's FAB).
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
  const VIEWS = { Runs: "runs", Needs: "triage", Detail: "detail",
    Today: "summary", Kanban: "runs", Timeline: "runs", Chat: "chat",
    Palette: "runs", Phone: "summary" };
  const MODES = { Runs: "list", Kanban: "board", Timeline: "timeline",
    Palette: "list" };
  const open = q.get("open") || "";
  window.addEventListener("load", () => {
    const screen = (window.__conf && window.__conf.screen) || "";
    const view = VIEWS[screen];
    if (view && window.showView) window.showView(view);
    const mode = MODES[screen];
    if (mode && window.setRunsMode) window.setRunsMode(mode);
    if (open === "palette") {
      // The page's own shortcut: one keydown its document listener answers.
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "k", ctrlKey: true, bubbles: true }));
    } else if (open === "run-page" && window.openDetail) {
      window.openDetail((window.__conf && window.__conf.pick) || "");
    } else if (open === "menu") {
      const btn = document.getElementById("mobile-nav");
      if (btn) btn.click();
    }
  });
})();
