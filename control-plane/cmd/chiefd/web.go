package main

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// The web UI (CDT-652): a small set of static files, embedded and served by
// this one process on the same loopback port as the Chief's API — the page
// gains no endpoint of its own; every number it shows comes from the /v1
// endpoints of chief.Handler. No build step: the files are plain HTML, CSS,
// and JavaScript, compiled into the binary by go:embed.
//
// The list is explicit (CDT-716-C4, SPEC-047 AC2): a file added under web/ is
// not release content. CDT-716-C6 puts the Chromium conformance harness at
// web/conformance/, and the fonts directory's README is provenance — neither
// rides the binary, and neither reaches a route.
//
//go:embed web/index.html web/style.css web/app.js web/halt-question.js web/favicon.ico web/fonts/*.woff2
var webFS embed.FS

// uiViews is SPEC-050 D1's route table: the view paths that serve the embedded
// page. The rail is four rows (CDT-867 AC1) — /needs, /runs, /chat, /today —
// and the four paths the seven-row rail carried (/board, /timeline, /console,
// /route) stay in the table: chiefd answers the page on each of them with 200,
// and the page's own router replaces the URL with the new home
// (SPEC-056 AC3/AC5). The table is exact — there is no client-side catch-all —
// so a typo, a broken link, and an unknown API path keep answering 404. The
// run paths are isUIRoute's clause beside it.
var uiViews = []string{"/today", "/needs", "/runs", "/board",
	"/timeline", "/chat", "/console", "/route"}

// uiAliases maps the pre-CDT-717 internal view paths onto their homes in the
// CDT-867 shell (D1, SPEC-056 AC3): /summary is Today, /triage is the Needs-you
// home, and /kanban is the Runs page's board mode. They serve the page — a
// bookmark or an old link must still land — and the page's own router replaces
// the URL with the target, so the operator's address bar reads the name the
// rail prints. The old /board is no alias: /board is a redirect source in
// uiViews, and the runs list's home is /runs.
var uiAliases = map[string]string{
	"/summary": "/today", "/triage": "/needs", "/kanban": "/runs?view=board",
}

// isUIRoute reports whether path names one of the page's routes: a view path
// from the table, or a run path — /runs/{run_id}, /runs/{run_id}/output, or
// /runs/{run_id}/events (SPEC-050 D1, D2). r.URL.Path carries no query string,
// so a route with a query string is the same route.
func isUIRoute(path string) bool {
	for _, view := range uiViews {
		if path == view {
			return true
		}
	}
	if _, ok := uiAliases[path]; ok {
		return true
	}
	rest, ok := strings.CutPrefix(path, "/runs/")
	if !ok {
		return false
	}
	id, tail, hasTail := strings.Cut(rest, "/")
	if id == "" {
		return false
	}
	return !hasTail || tail == "output" || tail == "events"
}

// uiHandler serves the web UI's static files. The page is delivery, not
// data: the API stays chief.Handler's.
func uiHandler() http.Handler {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic("chiefd: the embedded web UI is missing: " + err.Error())
	}
	mux := http.NewServeMux()
	servePage := func(w http.ResponseWriter, _ *http.Request) {
		serveAsset(w, sub, "index.html", "text/html; charset=utf-8")
	}
	mux.HandleFunc("GET /{$}", servePage)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		serveAsset(w, sub, "favicon.ico", "image/x-icon")
	})
	// The route table's view paths, and the run paths beside them. withUI
	// gates both on isUIRoute, so the /runs/ subtree pattern here answers the
	// run routes and nothing else.
	for _, view := range uiViews {
		mux.HandleFunc("GET "+view, servePage)
	}
	// The pre-CDT-717 internal paths are aliases (D1): they serve the same
	// page — an old bookmark must land — and the page's router replaces the
	// URL with the canonical path, so the address bar reads the name the rail
	// prints.
	for alias := range uiAliases {
		mux.HandleFunc("GET "+alias, servePage)
	}
	mux.HandleFunc("GET /runs/", servePage)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		switch name := strings.TrimPrefix(r.URL.Path, "/static/"); name {
		case "style.css":
			serveAsset(w, sub, "style.css", "text/css; charset=utf-8")
		case "app.js":
			serveAsset(w, sub, "app.js", "text/javascript; charset=utf-8")
		case "halt-question.js":
			serveAsset(w, sub, "halt-question.js", "text/javascript; charset=utf-8")
		default:
			http.NotFound(w, r)
		}
	})
	// The bundled faces ride the binary (CDT-698-C1): only the woff2 files
	// serve — the fonts directory's README stays off the page's surface.
	mux.HandleFunc("GET /static/fonts/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/fonts/")
		if !strings.HasSuffix(name, ".woff2") || strings.ContainsRune(name, '/') {
			http.NotFound(w, r)
			return
		}
		serveAsset(w, sub, "fonts/"+name, "font/woff2")
	})
	return mux
}

// serveAsset writes one embedded file. A live board must not be cached: the
// browser re-reads the page and its assets on every visit.
func serveAsset(w http.ResponseWriter, fsys fs.FS, name, contentType string) {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.Error(w, "404 page not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

// withUI mounts the web UI's static routes and its page routes in front of the
// Chief's API — one process, one loopback port, one surface. Every other path
// answers through the API, including its own 404s, so the API's typed refusals
// stay typed (SPEC-050 D1).
func withUI(api http.Handler) http.Handler {
	ui := uiHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/favicon.ico" || strings.HasPrefix(r.URL.Path, "/static/") ||
			isUIRoute(r.URL.Path) {
			ui.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	})
}
