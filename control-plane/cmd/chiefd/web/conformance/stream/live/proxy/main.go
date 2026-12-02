// Command proxy is the C7 live lane's front door (CDT-716-C7, test support
// only). It serves the staged page — the real index.html and app.js with the
// walk's witness snippet appended — and forwards every /v1 read to chiefd, so
// the page runs with a real EventSource, a real fetch, and real timers over
// real http. Its request log is the AC11 cadence observable: one line per
// request, wall-stamped, flushed as it arrives.
//
// The witness channel is a GET on /witness from the page's own snippet: the
// query carries the name, the page's Date.now(), and a text sample. The log
// line is the witness record.
//
// Usage:
//
//	proxy --listen 127.0.0.1:8101 --upstream http://127.0.0.1:8100 \
//	      --root /work/web --log /tmp/live/proxy.log
//
// Flags:
//
//	--listen ADDR      the loopback address the page loads from
//	--upstream URL     chiefd's address
//	--root DIR         the staged page to serve for non-/v1 paths
//	--log PATH         the request log (appended; ts_ms METHOD PATH[?query])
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
	listen := flag.String("listen", "127.0.0.1:8101", "loopback listen address")
	upstream := flag.String("upstream", "http://127.0.0.1:8100", "chiefd address")
	root := flag.String("root", "/work/web", "staged page directory")
	logPath := flag.String("log", "/tmp/live/proxy.log", "request log")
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
		line := time.Now().UnixMilli()
		_, _ = io.WriteString(logFile, itoa(line)+" "+r.Method+" "+r.URL.RequestURI()+"\n")
	}

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		switch {
		case r.URL.Path == "/witness":
			// The page's witness GET: the query is the record. Answer 204
			// so the page's fetch chain never renders an API document.
			// The exact path only — /witness.js is the walk's own asset.
			if r.Body != nil {
				body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
				if len(body) > 0 {
					_, _ = io.WriteString(logFile, "body "+string(body)+"\n")
				}
				_ = r.Body.Close()
			}
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(r.URL.Path, "/v1/"), r.URL.Path == "/v1":
			rp.ServeHTTP(w, r)
		default:
			serveStaged(w, r, *root)
		}
	})
	log.Fatal(http.ListenAndServe(*listen, nil))
}

// serveStaged answers the page's own assets from the staged tree.
func serveStaged(w http.ResponseWriter, r *http.Request, root string) {
	name := r.URL.Path
	if name == "/" || name == "" {
		name = "/index.html"
	}
	path := filepath.Join(root, filepath.Clean(name)) // joined inside root only
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, path)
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
