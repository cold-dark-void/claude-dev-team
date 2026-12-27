package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The model-outage ladder (SPEC-044 ### CDT-860 AC6): the way chiefd waits out a
// model server that is down, refusing, or pinned `locked` — pause, poll, and
// resume on the answer, then ask the operator when the wait passes its bound.
//
// The two rules the ladder never breaks: chiefd makes no model completion call,
// and it never unlocks or restarts a model server. The probe is one read-only
// GET of the server's health/models surface and nothing else — never
// `POST /unlock`, never a signal, never a restart. An address chiefd cannot
// resolve and a probe it cannot read fail closed: no `waiting_model` reading and
// no outage is named from a reading the host never gave.

// ModelAnswer is one read-only answer from one model server.
type ModelAnswer struct {
	// Up is the server's own yes: it answered the health/models read and named
	// nothing locked. false is the outage — refused, locked, or silent.
	Up bool
	// Detail names the answer in the server's own terms: the status it answered
	// with, the lock it named, or the transport's failure.
	Detail string
}

// ModelProbe is the read-only model-server seam (AC6): one health/models read of
// the server at baseURL. It answers an outage, never a fix — the seam's whole
// contract is a GET. The built-in reader is httpModelProbe; a test injects its
// own fake and counts the requests it is asked for.
type ModelProbe func(ctx context.Context, baseURL string) ModelAnswer

// modelProbeState is one model server's last probe: the moment it was read and
// what it answered. The cadence is the interval, so a watch tick inside it reuses
// the answer rather than sending a second request.
type modelProbeState struct {
	at     time.Time
	answer ModelAnswer
}

// The model-server address is read from the run's own model/config surface: the
// run's model token, resolved through the host's model config. No new knob is
// added for the probe (SCOPE-Q-1).
//
// Pinned from host evidence on 2026-12-21 (SCOPE-Q-1's "must pin before default"):
//
//	$HOME/.grok/config.toml  [model."<provider>/<slug>"] base_url = "http://host:port/v1"
//	$HOME/.grok/providers.json  {"<provider>": {"base_url": "http://host:port/v1"}}
//
// and the read-only endpoints those servers answer:
//
//	GET <base>/models  → 200 {"object":"list","data":[…]}
//	GET <origin>/health → 200 {"status":"ok","loaded":…,"locked":…,"crashes":…}
//
// The `locked` key is the outage the live runs name in their own frames
// ("stream error (locked): … POST /unlock to switch models"); chiefd reads that
// key and never calls the route it names.
const (
	grokModelConfigFile = ".grok/config.toml"
	grokProvidersFile   = ".grok/providers.json"
	modelHealthPath     = "/health"
	modelListSuffix     = "/models"
	modelConfigSection  = "[model."
	modelConfigBaseKey  = "base_url"
	modelProbeJSONLimit = 1 << 16
	modelProbeBodyLimit = 1 << 16
)

// modelServerBase resolves one run's model token to the model server it rides,
// through the host's existing model config: the token's own `base_url` in
// `$HOME/.grok/config.toml`, then the provider half's `base_url` in
// `$HOME/.grok/providers.json`. The home tree is the same seam the session-tree
// readers use (outputRoots.home), so a test points it at a fixture home.
//
// Every answer it cannot prove is an error, and an error fails the ladder closed
// (AC6: an unknown probe names no `waiting_model`).
func modelServerBase(model string) (string, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return "", fmt.Errorf("the run names no model")
	}
	home, err := outputRoots.home()
	if err != nil || home == "" {
		return "", fmt.Errorf("the host home is unreadable: %v", err)
	}
	if base, err := modelBaseFromConfig(filepath.Join(home, filepath.FromSlash(grokModelConfigFile)), model); err == nil {
		return base, nil
	}
	if base, err := modelBaseFromProviders(filepath.Join(home, filepath.FromSlash(grokProvidersFile)), model); err == nil {
		return base, nil
	}
	return "", fmt.Errorf("the host model config names no base_url for model %q", model)
}

// modelBaseFromConfig scans the host's model config for the token's section and
// answers its base_url. The scan is the line form the host writes
// (`[model."<token>"]` then `base_url = "<url>"`); it reads no other section and
// evaluates no expression.
func modelBaseFromConfig(path, model string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	want := modelConfigSection + `"` + model + `"]`
	inSection := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inSection = inSection && trimmed != want
			if trimmed == want {
				inSection = true
			}
			continue
		}
		if !inSection {
			continue
		}
		key, value, ok := strings.Cut(trimmed, "=")
		if !ok || strings.TrimSpace(key) != modelConfigBaseKey {
			continue
		}
		base := strings.Trim(strings.TrimSpace(value), `"'`)
		if base == "" {
			continue
		}
		return normalizeModelBase(base)
	}
	return "", fmt.Errorf("no base_url for %q", model)
}

// modelBaseFromProviders answers the provider half's base_url from the host's
// provider list: `local-llama/lfm3-…` rides the `local-llama` provider's URL.
func modelBaseFromProviders(path, model string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	provider, _, ok := strings.Cut(model, "/")
	if !ok || provider == "" {
		return "", fmt.Errorf("%q names no provider", model)
	}
	var providers map[string]struct {
		BaseURL string `json:"base_url"`
	}
	if err := json.Unmarshal(data, &providers); err != nil {
		return "", err
	}
	base := strings.TrimSpace(providers[provider].BaseURL)
	if base == "" {
		return "", fmt.Errorf("provider %q names no base_url", provider)
	}
	return normalizeModelBase(base)
}

// normalizeModelBase keeps the model-list read at `<base>/models`, the form the
// pinned servers answer: the host writes the base with its `/v1` suffix, so the
// suffix stays where the host put it and a bare origin gains none.
func normalizeModelBase(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%q is not an http(s) model server", base)
	}
	return strings.TrimRight(base, "/"), nil
}

// modelOrigin is the server's origin — scheme, host, and port, no path — the
// health read rides. The pinned servers answer `/health` at the origin, above
// the `/v1` the model list lives under.
func modelOrigin(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%q names no model server origin", base)
	}
	return u.Scheme + "://" + u.Host, nil
}

// modelProbeClient bounds one probe: the read is a health check, so a server
// that answers nothing inside DefaultModelProbeWait is an outage and the watch
// keeps its cadence.
var modelProbeClient = &http.Client{Timeout: DefaultModelProbeWait}

// httpModelProbe is the built-in ModelProbe (AC6): two GET requests and nothing
// else — the model list at `<base>/models`, then the server's health at
// `<origin>/health`. A 200 model list whose health names no lock is the server's
// yes. Every other answer is the outage: a refusal (a 409 `locked` included), a
// health answer that names a lock, and a server that answers nothing.
//
// The function issues GETs only. It has no path to `POST /unlock`, no signal, and
// no restart — the boundary SPEC-044 ### CDT-860 operator answer 4 pins.
func httpModelProbe(ctx context.Context, base string) ModelAnswer {
	listURL := base + modelListSuffix
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return ModelAnswer{Detail: fmt.Sprintf("%s: %v", listURL, err)}
	}
	resp, err := modelProbeClient.Do(req)
	if err != nil {
		return ModelAnswer{Detail: fmt.Sprintf("%s: %v", listURL, err)}
	}
	body := readModelProbeBody(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ModelAnswer{Detail: fmt.Sprintf("%s: %s %s", listURL,
			resp.Status, firstModelProbeLine(body))}
	}
	origin, err := modelOrigin(base)
	if err != nil {
		return ModelAnswer{Detail: err.Error()}
	}
	healthURL := origin + modelHealthPath
	hreq, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return ModelAnswer{Detail: fmt.Sprintf("%s: %v", healthURL, err)}
	}
	hresp, err := modelProbeClient.Do(hreq)
	if err != nil {
		// No health answer: the pinned servers all answer it, so the reading is
		// the model list's yes and the detail names what is unreadable.
		return ModelAnswer{Up: true,
			Detail: fmt.Sprintf("%s ok, %s unreadable: %v", listURL, healthURL, err)}
	}
	hbody := readModelProbeBody(hresp)
	hresp.Body.Close()
	if hresp.StatusCode != http.StatusOK {
		return ModelAnswer{Detail: fmt.Sprintf("%s: %s %s", healthURL,
			hresp.Status, firstModelProbeLine(hbody))}
	}
	if locked, ok := modelHealthLocked(hbody); ok && locked {
		return ModelAnswer{Detail: fmt.Sprintf("%s: the server is locked — %s",
			healthURL, firstModelProbeLine(hbody))}
	}
	return ModelAnswer{Up: true, Detail: fmt.Sprintf("%s ok, %s ok", listURL, healthURL)}
}

// readModelProbeBody reads a probe response bounded by modelProbeBodyLimit: the
// reading is a status and a short health record, never a model list in full.
func readModelProbeBody(resp *http.Response) string {
	if resp.Body == nil {
		return ""
	}
	buf := make([]byte, modelProbeBodyLimit)
	n, _ := resp.Body.Read(buf)
	return string(buf[:n])
}

// modelHealthLocked reads the `locked` key out of the health record. ok is false
// when the record carries no such key; a null, false, or empty value is no lock.
func modelHealthLocked(body string) (locked, ok bool) {
	var rec map[string]json.RawMessage
	if json.Unmarshal([]byte(body[:min(len(body), modelProbeJSONLimit)]), &rec) != nil {
		return false, false
	}
	raw, present := rec["locked"]
	if !present {
		return false, false
	}
	value := strings.TrimSpace(string(raw))
	if value == "null" || value == "false" || value == `""` {
		return false, true
	}
	return true, true
}

// firstModelProbeLine is the first line of a probe body, bounded: the detail of
// an outage answer names what the server said and carries no wall of text.
func firstModelProbeLine(body string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}

// modelProbe answers one server through the seam, on the cadence: a tick inside
// the interval reuses the last answer, so the probe runs every
// DefaultModelProbeInterval and not every watch tick (AC6). The first read of a
// server is immediate.
func (c *Chief) modelProbe(ctx context.Context, base string) ModelAnswer {
	probe := c.ModelProbe
	if probe == nil {
		probe = httpModelProbe
	}
	interval := c.modelProbeInterval()
	now := c.now()
	c.modelMu.Lock()
	if st, ok := c.modelProbeState[base]; ok && !st.at.IsZero() &&
		now.Sub(st.at) < interval {
		c.modelMu.Unlock()
		return st.answer
	}
	if c.modelProbeState == nil {
		c.modelProbeState = map[string]modelProbeState{}
	}
	c.modelMu.Unlock()

	answer := probe(ctx, base)

	c.modelMu.Lock()
	c.modelProbeState[base] = modelProbeState{at: now, answer: answer}
	c.modelMu.Unlock()
	return answer
}

// ModelOutage is one run's outage reading: the episode the ladder is on, what
// the ladder did for it, and the question it asked when the wait passed its
// bound. Step and Seq are empty for a run the pass acted on nothing.
type ModelOutage struct {
	RunID   string `json:"run_id"`
	Base    string `json:"base,omitempty"`
	Episode string `json:"episode"`
	Step    string `json:"step,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Seq     int64  `json:"seq,omitempty"`
	Waiting bool   `json:"waiting"`
	Reason  string `json:"reason,omitempty"`
}

// ScanModelOutage is the watch's model-outage pass (SPEC-044 ### CDT-860 AC6).
// For every running run it resolves the model server the run's own model token
// rides and reads it read-only. A refusal parks the run on the ladder with one
// `waiting_model` row — no halt, no state transition, no retry budget — and a
// server that answers again lands the ladder's `resumed` row, including for an
// outage that already asked the operator. The pass spends no budget on any arm.
//
// A run whose model server chiefd cannot resolve, and a probe that answers
// nothing readable, fail closed: the run names no outage and keeps every reading
// it had.
func (c *Chief) ScanModelOutage(ctx context.Context) ([]ModelOutage, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	states, err := c.attemptStatesFrom(ctx, ids)
	if err != nil {
		return nil, err
	}
	now := c.now()
	out := make([]ModelOutage, 0, len(ids))
	for _, id := range ids {
		st := states[id]
		if st == nil || st.Status != journal.StatusRunning {
			continue
		}
		base, err := modelServerBase(st.Model)
		if err != nil {
			// Fail closed: no address, no outage reading, no waiting_model.
			out = append(out, ModelOutage{RunID: id, Reason: err.Error()})
			continue
		}
		answer := c.modelProbe(ctx, base)
		found := ModelOutage{RunID: id, Base: base, Reason: answer.Detail}
		steps := recoveryStepsOf(st)
		// The run's open outage episode, keyed to the stamp its first
		// `waiting_model` row carried: the question step is one step OF that
		// episode, so a server that stays down for hours is one episode and the
		// ladder asks the operator once for it. A reading that closed on the
		// question would re-arm the bound every window and re-ask.
		open, isOpen := recoveryOutageEpisode(steps)
		if isOpen {
			found.Episode, found.Waiting = open.Episode, true
		}
		if isOpen || !answer.Up {
			episode := found.Episode
			if episode == "" {
				episode = "model-outage:" + id
			}
			skip, err := c.skipSupersededOrLive(ctx, states, st, LadderModelOutage, episode)
			if err != nil {
				return out, err
			}
			if skip {
				out = append(out, found)
				continue
			}
		}
		if answer.Up {
			if !isOpen {
				out = append(out, found)
				continue
			}
			req := RecoveryStepRequest{Ladder: LadderModelOutage, Step: stepResumed,
				Episode: open.Episode, Outcome: "answered", Detail: answer.Detail}
			seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, nil)
			if err != nil {
				return out, err
			}
			if landed {
				found.Step, found.Outcome, found.Seq = stepResumed, "answered", seq
				found.Waiting = false
			}
			out = append(out, found)
			continue
		}
		episode := found.Episode
		if episode == "" {
			episode = journal.FormatTS(now)
		}
		req := RecoveryStepRequest{Ladder: LadderModelOutage, Step: stepWaitingModel,
			Episode: episode, Outcome: "down", Detail: answer.Detail}
		seq, landed, _, err := c.advanceRecoveryStep(ctx, st, req, nil)
		if err != nil {
			return out, err
		}
		if landed {
			found.Step, found.Outcome, found.Seq = stepWaitingModel, "down", seq
		}
		found.Episode, found.Waiting = episode, true
		// The question fires once per outage, at the bound the outage itself is
		// measured from: the journaled waiting row's stamp, so the bound is the
		// server's continuous downtime and not this process's uptime (AC6).
		start, err := journal.ParseTS(episode)
		if err == nil && !now.Before(start.Add(c.modelOutageAskBound())) {
			q := RecoveryStepRequest{Ladder: LadderModelOutage, Step: stepQuestion,
				Episode: episode, Outcome: "asked",
				Detail: RecoveryQuestionText(LadderModelOutage)}
			qseq, qlanded, _, qerr := c.advanceRecoveryStep(ctx, st, q, nil)
			if qerr != nil {
				return out, qerr
			}
			if qlanded {
				found.Step, found.Outcome, found.Seq = stepQuestion, "asked", qseq
			}
		}
		out = append(out, found)
	}
	return out, nil
}
