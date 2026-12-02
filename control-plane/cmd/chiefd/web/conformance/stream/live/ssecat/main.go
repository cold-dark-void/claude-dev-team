// Command ssecat reads one server-sent-events endpoint and prints every frame
// with a wall timestamp (CDT-716-C7, test support only). It is the live lane's
// stream witness and its readiness gate: it exits non-zero when the endpoint
// refuses a connection, so walk.sh never reads a page against a chiefd that is
// not serving.
//
// Usage:
//
//	ssecat --url URL [--last N] [--once] [--deadline S] [--expect STR]
//
// Flags:
//
//	--url URL       the stream to read (required)
//	--last N        send Last-Event-ID: N (the resume cursor)
//	--once          print CONNECTED and exit 0 as soon as the stream answers
//	--deadline S    stop reading after S seconds (default: read until SIGTERM)
//	--expect STR    exit 0 only when a frame's event name or data contains STR
package main

import (
	"bufio"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func main() {
	var (
		url      = flag.String("url", "", "the stream URL to read (required)")
		last     = flag.Int64("last", -1, "Last-Event-ID to send, -1 for none")
		once     = flag.Bool("once", false, "report the connection and exit")
		deadline = flag.Float64("deadline", 0, "seconds to read before stopping")
		expect   = flag.String("expect", "", "frame text that must arrive before the deadline")
	)
	flag.Parse()
	if *url == "" {
		fmt.Fprintln(os.Stderr, "ssecat: --url is required")
		os.Exit(2)
	}

	req, err := http.NewRequest(http.MethodGet, *url, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssecat:", err)
		os.Exit(1)
	}
	req.Header.Set("Accept", "text/event-stream")
	if *last >= 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatInt(*last, 10))
	}

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssecat: connect:", err)
		os.Exit(1)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "ssecat: %s answers %s\n", *url, res.Status)
		os.Exit(1)
	}
	fmt.Printf("CONNECTED %d ts=%d\n", res.StatusCode, time.Now().UnixMilli())
	if *once {
		return
	}

	stop := time.Now().Add(time.Duration(*deadline * float64(time.Second)))
	seen := false
	id, event := "", ""
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			// One frame ends here; a comment keeps the clock alive only.
			id, event = "", ""
		case strings.HasPrefix(line, ":"):
			fmt.Printf("COMMENT ts=%d %s\n", time.Now().UnixMilli(), line)
		case strings.HasPrefix(line, "id:"):
			id = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			fmt.Printf("FRAME ts=%d id=%s event=%s data=%s\n",
				time.Now().UnixMilli(), id, event, data)
			if *expect != "" && (strings.Contains(event, *expect) || strings.Contains(data, *expect)) {
				seen = true
			}
		}
		if *expect != "" && seen {
			fmt.Printf("MATCH ts=%d expect=%s\n", time.Now().UnixMilli(), *expect)
			return
		}
		if *deadline > 0 && time.Now().After(stop) {
			break
		}
	}
	if *expect != "" && !seen {
		fmt.Printf("NOMATCH ts=%d expect=%s\n", time.Now().UnixMilli(), *expect)
		os.Exit(1)
	}
}
