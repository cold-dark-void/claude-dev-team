// Command rtmouse is the deep-link lane's real-input driver for the Run a
// ticket dialog's suggestion list (SPEC-056 ### CDT-869 AC3).
//
// The lane's other waves drive the page from inside the page. A click a page
// synthesises is not the browser's own click: it fires the row's listener on a
// node the field's blur has already removed. The defect this driver pins lives
// between the browser's mousedown and mouseup — the mousedown focuses the row,
// the field blurs, the list is destroyed, and the click never lands — so the
// driver speaks the DevTools protocol to Chromium over its debugging socket and
// dispatches real Input.dispatchMouseEvent and Input.dispatchKeyEvent events,
// reading the page between them.
//
// The scenario, on one page (/runs?run=1):
//  1. the URL opens the dialog;
//  2. the field's own input handler lists the served tickets;
//  3. mousePressed on the first row, a reading, then mouseReleased, a reading:
//     the press keeps the field and the list, the release accepts the row's id;
//  4. Tab from the field lands on a row, Tab out of the list closes it;
//  5. a real press on the dialog's head line leaves the field/list pair, and
//     the list closes: the same readings that keep it open also close it.
//
// Every reading is one witness line on the lane's proxy — the same GET
// /witness channel the page's own snippet uses — so the lane reads the record
// with the readers it already has. The DevTools websocket client is this file's
// own: the pinned container ships no toolchain and the lane ships no
// dependency (SPEC-049: static binaries, staged).
package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type config struct {
	debug    string // Chromium's DevTools HTTP address
	witness  string // the lane proxy's /witness endpoint
	page     string // the lane identity the witness lines carry
	match    string // the substring of the page target's URL
	query    string // what the driver types into the ticket field
	pressGap time.Duration
	deadline time.Duration
}

func main() {
	cfg := config{}
	flag.StringVar(&cfg.debug, "debug", "127.0.0.1:9222", "Chromium DevTools HTTP address")
	flag.StringVar(&cfg.witness, "witness", "http://127.0.0.1:8111/witness", "lane witness endpoint")
	flag.StringVar(&cfg.page, "page", "rtm", "the lane identity to report under")
	flag.StringVar(&cfg.match, "match", "page=rtm", "substring of the page target's URL")
	flag.StringVar(&cfg.query, "query", "CDT", "the query to type into the ticket field")
	flag.DurationVar(&cfg.pressGap, "press-gap", 120*time.Millisecond,
		"the reading window between mousePressed and mouseReleased")
	flag.DurationVar(&cfg.deadline, "deadline", 90*time.Second, "the driver's whole-run deadline")
	flag.Parse()
	if err := run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "rtmouse:", err)
		os.Exit(1)
	}
}

func run(cfg config) error {
	done := time.After(cfg.deadline)
	wsURL, err := waitForTarget(cfg, done)
	if err != nil {
		return err
	}
	cn, err := dial(wsURL, done)
	if err != nil {
		return err
	}
	defer cn.Close()
	if _, err := cn.call("Runtime.enable", nil); err != nil {
		return err
	}
	// The dialog must be open from the URL and the field's listbox present
	// before any input event is aimed at it.
	if err := cn.wait(probeOpen, done); err != nil {
		return err
	}
	opened, err := cn.probe()
	if err != nil {
		return err
	}
	cfg.post("rt-open", opened)

	rows, err := cn.eval(typeQuery(cfg.query))
	if err != nil {
		return err
	}
	text, err := cn.probe()
	if err != nil {
		return err
	}
	cfg.post("rt-typed", text+" rows_reported="+rows)

	rect, err := cn.eval(centerOf("#rt-suggest .rt-opt"))
	if err != nil {
		return err
	}
	x, y, err := parsePoint(rect)
	if err != nil {
		return err
	}
	before, err := cn.probe()
	if err != nil {
		return err
	}
	cfg.post("rt-before", before)
	if err := cn.mouse("mousePressed", x, y); err != nil {
		return err
	}
	time.Sleep(cfg.pressGap)
	pressed, err := cn.probe()
	if err != nil {
		return err
	}
	cfg.post("rt-press", pressed)
	if err := cn.mouse("mouseReleased", x, y); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	released, err := cn.probe()
	if err != nil {
		return err
	}
	cfg.post("rt-release", released)

	// The keyboard branch: the list is open, focus is on the field, and a real
	// Tab must land on a row with the list still standing (the rows are dialog
	// tab stops), and the next Tab must leave the pair and close the list.
	if _, err := cn.eval(typeQuery(cfg.query)); err != nil {
		return err
	}
	if err := cn.tab(); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	tin, err := cn.probe()
	if err != nil {
		return err
	}
	cfg.post("rt-tab-in", tin)
	// Tab on through the rows: the walk leaves the list at the dialog's next
	// tab stop, and that is the focus move out of the pair.
	out := tin
	for i := 0; i < 12; i++ {
		if err := cn.tab(); err != nil {
			return err
		}
		time.Sleep(120 * time.Millisecond)
		out, err = cn.probe()
		if err != nil {
			return err
		}
		if !strings.Contains(out, "focus=rt-opt-") {
			break
		}
	}
	cfg.post("rt-tab-out", out)

	// And the mouse leaving for good: a real press on the head's non-focusable
	// line moves the focus out of the field/list pair, which closes the list.
	if _, err := cn.eval(typeQuery(cfg.query)); err != nil {
		return err
	}
	crect, err := cn.eval(centerOf("#rt-from"))
	if err != nil {
		return err
	}
	cx, cy, err := parsePoint(crect)
	if err != nil {
		return err
	}
	if err := cn.mouse("mousePressed", cx, cy); err != nil {
		return err
	}
	if err := cn.mouse("mouseReleased", cx, cy); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	left, err := cn.probe()
	if err != nil {
		return err
	}
	cfg.post("rt-leave", left)
	cfg.post("done", "rtmouse-complete")
	return nil
}

// post writes one witness line on the lane proxy. The proxy answers 204 and
// the record is the query string, so the answer is not read. The words are
// escaped as %20 (not +) so the lane's own reader, which decodes %XX into the
// spaces it splits on, reads them.
func (cfg config) post(name, text string) {
	u := cfg.witness + "?name=" + url.QueryEscape(name) + "&ts=" +
		strconv.FormatInt(time.Now().UnixNano()/1e6, 10) +
		"&page=" + url.QueryEscape(cfg.page) +
		"&text=" + strings.ReplaceAll(
		url.QueryEscape(strings.Join(strings.Fields(text), " ")), "+", "%20")
	resp, err := http.Get(u)
	if err == nil {
		resp.Body.Close()
	}
}

func waitForTarget(cfg config, done <-chan time.Time) (string, error) {
	for {
		list, err := targetList("http://" + cfg.debug + "/json/list")
		if err == nil {
			for _, t := range list {
				if t.Type == "page" && strings.Contains(t.URL, cfg.match) &&
					t.WebSocketDebuggerURL != "" {
					return t.WebSocketDebuggerURL, nil
				}
			}
		}
		select {
		case <-done:
			return "", fmt.Errorf("no page target matching %q at %s", cfg.match, cfg.debug)
		case <-time.After(300 * time.Millisecond):
		}
	}
}

type target struct {
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func targetList(u string) ([]target, error) {
	resp, err := http.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", u, resp.Status)
	}
	var list []target
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// --- the readings, in the page's own words ----------------------------

// probeState reads the dialog's own three facts: is the list standing, where is
// the focus, and what does the field hold.
const probeState = `(function () {
  var s = document.getElementById("rt-suggest");
  var f = document.getElementById("rt-ticket");
  var a = document.activeElement, fa = "-";
  if (a && a.id) { fa = a.id; }
  else if (a && a.tagName === "BODY") { fa = "BODY"; }
  else if (a) {
    fa = a.tagName + "." + String(a.className || "").trim().split(/\s+/).join(".");
  }
  return "hidden=" + (s.hidden ? "true" : "false") +
    " focus=" + fa +
    " value=" + (f.value || "-") +
    " rows=" + s.querySelectorAll(".rt-opt").length;
})()`

const probeOpen = `(function () {
  return String(!!document.getElementById("rt-suggest") &&
    !!document.getElementById("rt-ticket") &&
    document.body.dataset.runTicket === "open");
})()`

// typeQuery writes the query through the field's own input event, which is the
// page's own path to the suggestions; only the input events below are the
// browser's.
func typeQuery(q string) string {
	return `(function () {
  var f = document.getElementById("rt-ticket");
  f.focus();
  f.value = ` + strconv.Quote(q) + `;
  f.dispatchEvent(new Event("input", { bubbles: true }));
  return String(document.querySelectorAll("#rt-suggest .rt-opt").length);
})()`
}

func centerOf(sel string) string {
	return `(function () {
  var n = document.querySelector(` + strconv.Quote(sel) + `);
  if (!n) { return ""; }
  n.scrollIntoView({ block: "nearest" });
  var r = n.getBoundingClientRect();
  return (r.left + r.width / 2).toFixed(1) + "," + (r.top + r.height / 2).toFixed(1);
})()`
}

func parsePoint(s string) (float64, float64, error) {
	parts := strings.Split(strings.TrimSpace(s), ",")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("no rect for the target (%q)", s)
	}
	x, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return 0, 0, err
	}
	y, err := strconv.ParseFloat(parts[1], 64)
	if err != nil {
		return 0, 0, err
	}
	return x, y, nil
}

// --- the DevTools protocol client -------------------------------------

type cdp struct {
	conn net.Conn
	br   *bufio.Reader
	id   int
}

func dial(wsURL string, done <-chan time.Time) (*cdp, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":80"
	}
	var conn net.Conn
	if u.Scheme == "wss" {
		conn, err = tls.Dial("tcp", host, nil)
	} else {
		conn, err = net.Dial("tcp", host)
	}
	if err != nil {
		return nil, err
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		conn.Close()
		return nil, err
	}
	kkey := base64.StdEncoding.EncodeToString(key)
	path := u.RequestURI()
	req := "GET " + path + " HTTP/1.1\r\nHost: " + u.Host +
		"\r\nUpgrade: websocket\r\nConnection: Upgrade" +
		"\r\nSec-WebSocket-Key: " + kkey + "\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	accept, err := readHandshake(br, kkey)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if accept == "" {
		conn.Close()
		return nil, errors.New("handshake accept key mismatch")
	}
	c := &cdp{conn: conn, br: br}
	go func() {
		<-done
		c.Close()
	}()
	return c, nil
}

// readHandshake reads the upgrade response line by line. http.ReadResponse is
// not used: for a 101 it hands back a Body that owns the connection, and the
// finalizer closes the socket under the frames this client is still reading.
func readHandshake(br *bufio.Reader, key string) (string, error) {
	status := ""
	accept := ""
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return "", fmt.Errorf("handshake read: %w", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if status == "" {
			status = line
			continue
		}
		name, value, found := strings.Cut(line, ":")
		if found && strings.EqualFold(strings.TrimSpace(name), "Sec-WebSocket-Accept") {
			accept = strings.TrimSpace(value)
		}
	}
	if !strings.Contains(status, " 101 ") {
		return "", fmt.Errorf("handshake refused: %s", status)
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if want := base64.StdEncoding.EncodeToString(sum[:]); accept != want {
		return "", nil
	}
	return accept, nil
}

func (c *cdp) Close() error { return c.conn.Close() }

type cdpMsg struct {
	ID     int             `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params map[string]any  `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *cdp) call(method string, params map[string]any) (json.RawMessage, error) {
	c.id++
	id := c.id
	raw, err := json.Marshal(cdpMsg{ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	if err := c.writeFrame(0x1, raw); err != nil {
		return nil, err
	}
	for {
		payload, err := c.readMessage()
		if err != nil {
			return nil, err
		}
		var m cdpMsg
		if json.Unmarshal(payload, &m) != nil {
			continue
		}
		if m.ID != id {
			continue // the page's own events
		}
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	}
}

func (c *cdp) eval(expr string) (string, error) {
	res, err := c.call("Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	})
	if err != nil {
		return "", err
	}
	var out struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", err
	}
	var s string
	if len(out.Result.Value) > 0 {
		if json.Unmarshal(out.Result.Value, &s) != nil {
			s = string(out.Result.Value)
		}
	}
	return s, nil
}

// probe reads the dialog's three facts through the page's own probe.
func (c *cdp) probe() (string, error) { return c.eval(probeState) }

func (c *cdp) wait(expr string, done <-chan time.Time) error {
	for {
		v, err := c.eval(expr)
		if err == nil && v == "true" {
			return nil
		}
		select {
		case <-done:
			return fmt.Errorf("the dialog never opened (last read %q)", v)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (c *cdp) mouse(kind string, x, y float64) error {
	_, err := c.call("Input.dispatchMouseEvent", map[string]any{
		"type":       kind,
		"x":          x,
		"y":          y,
		"button":     "left",
		"clickCount": 1,
	})
	return err
}

func (c *cdp) tab() error {
	for _, kind := range []string{"keyDown", "keyUp"} {
		if _, err := c.call("Input.dispatchKeyEvent", map[string]any{
			"type":                  kind,
			"key":                   "Tab",
			"code":                  "Tab",
			"windowsVirtualKeyCode": 9,
			"nativeVirtualKeyCode":  9,
		}); err != nil {
			return err
		}
	}
	return nil
}

// writeFrame writes one masked client frame (RFC 6455 § 5.3).
func (c *cdp) writeFrame(opcode byte, payload []byte) error {
	var head []byte
	head = append(head, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		head = append(head, byte(0x80|n))
	case n < 65536:
		head = append(head, 0xFE, byte(n>>8), byte(n))
	default:
		head = append(head, 0xFF, 0, 0, 0, 0, byte(n>>56), byte(n>>48), byte(n>>40),
			byte(n>>32), byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	mask := make([]byte, 4)
	if _, err := rand.Read(mask); err != nil {
		return err
	}
	head = append(head, mask...)
	if _, err := c.conn.Write(head); err != nil {
		return err
	}
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = payload[i] ^ mask[i%4]
	}
	_, err := c.conn.Write(out)
	return err
}

// readMessage reads one server message: the frames of a fragmented message are
// joined, a control frame is answered (a ping gets its pong), and a close frame
// ends the read. The opcode is the low nibble of the first byte and FIN the
// high bit of the same byte; the second byte is the mask flag and length.
func (c *cdp) readMessage() ([]byte, error) {
	var msg []byte
	for {
		var head [2]byte
		if _, err := io.ReadFull(c.br, head[:]); err != nil {
			return nil, err
		}
		fin := head[0]&0x80 != 0
		opcode := head[0] & 0x0F
		length := int(head[1] & 0x7F)
		switch length {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(c.br, b[:]); err != nil {
				return nil, err
			}
			length = int(b[0])<<8 | int(b[1])
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(c.br, b[:]); err != nil {
				return nil, err
			}
			length = 0
			for _, v := range b {
				length = length<<8 | int(v)
			}
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(c.br, payload); err != nil {
			return nil, err
		}
		switch opcode {
		case 0x0, 0x1, 0x2:
			msg = append(msg, payload...)
			if fin && opcode != 0x0 {
				return msg, nil
			}
		case 0x8:
			return nil, io.EOF
		case 0x9:
			// A ping is answered with a pong (the same payload, opcode 0xA);
			// an unanswered ping ends the session.
			if err := c.writeFrame(0xA, payload); err != nil {
				return nil, err
			}
		default:
			// pong and any padding: nothing to join.
		}
	}
}
