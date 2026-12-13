// Command dlproxy is the CDT-819 deep-link lane's front door (SPEC-050
// ### CDT-819 — test support only; it ships in no product package).
//
// It answers the lane's paths the way chiefd's withUI answers the real ones:
// every UI route serves the staged index.html, every staged asset serves by
// name, and every /v1 read forwards to chiefd. The page therefore runs over
// real http on the paths the operator refreshes, with a real fetch and a real
// EventSource.
//
// Its request log is the lane's witness channel. The staged snippet records
// the view and the address bar through GET /witness, so the lane reads the
// page's own report of what it painted — the same shape as the C7 live walk's
// proxy (stream/live/proxy).
//
// Usage:
//
//	dlproxy --listen 127.0.0.1:8111 --upstream http://127.0.0.1:8110 \
//	        --root /work/web --log /tmp/dl/proxy.log
//
// Flags:
//
//	--listen ADDR        the loopback address the page loads from
//	--upstream URL       chiefd's address
//	--root DIR           the staged page to serve
//	--log PATH           the request log (appended; ts_ms METHOD PATH[?query])
//	--delay-reads DUR    sleep before forwarding each board read — the lane's
//	                     slow-chiefd shape, where GET /v1/runs answers late
package main

import (
	"flag"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8111", "loopback listen address")
	upstream := flag.String("upstream", "http://127.0.0.1:8110", "chiefd address")
	root := flag.String("root", "/work/web", "staged page directory")
	logPath := flag.String("log", "/tmp/dl/proxy.log", "request log")
	delayReads := flag.Duration("delay-reads", 0, "sleep before each board read")
	flag.Parse()

	up, err := url.Parse(*upstream)
	if err != nil {
		log.Fatal(err)
	}
	rp := httputil.NewSingleHostReverseProxy(up)
	// FlushInterval < 0 flushes every chunk: an SSE body must stream through
	// frame by frame, never buffer to the end.
	rp.FlushInterval = -1

	logFile, err := os.OpenFile(*logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = logFile.Close() }()
	record := func(r *http.Request) {
		_, _ = io.WriteString(logFile, itoa(time.Now().UnixMilli())+" "+
			r.Method+" "+r.URL.RequestURI()+"\n")
	}

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		switch {
		case r.URL.Path == "/witness":
			// The page's witness GET: the query is the record. Answer 204 so
			// the page's fetch chain never renders an API document. The exact
			// path only — /witness.js is the lane's own asset.
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(r.URL.Path, "/v1/"), r.URL.Path == "/v1":
			if *delayReads > 0 && isBoardRead(r.URL.Path) {
				time.Sleep(*delayReads)
			}
			rp.ServeHTTP(w, r)
		default:
			serveStaged(w, r, *root)
		}
	})
	log.Fatal(http.ListenAndServe(*listen, nil))
}

// isBoardRead names the three reads the page's boot awaits before it opens the
// URL: GET /v1/runs, GET /v1/queue, and GET /v1/checks (app.js refreshBoard).
// Delaying them is the lane's slow-chiefd shape (CDT-819 AC1).
func isBoardRead(path string) bool {
	switch path {
	case "/v1/runs", "/v1/queue", "/v1/checks":
		return true
	}
	return false
}

// serveStaged answers the staged page. A named file serves by name; a path
// with no file extension is a route, and every route serves the page — the
// lane's copy of chiefd's withUI rule (web.go), which is exactly the property
// a refresh depends on.
func serveStaged(w http.ResponseWriter, r *http.Request, root string) {
	name := r.URL.Path
	if name == "/" || name == "" {
		name = "/index.html"
	}
	path := filepath.Join(root, filepath.Clean(name)) // joined inside root only
	info, err := os.Stat(path)
	if err == nil && !info.IsDir() {
		http.ServeFile(w, r, path)
		return
	}
	if filepath.Ext(name) != "" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(root, "index.html"))
}

// itoa keeps the log writer allocation-free for the millisecond stamp.
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
