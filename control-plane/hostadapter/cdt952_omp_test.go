package hostadapter

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

const cdt952OmpSession = "01a2ba0d-c563-74cd-8873-3dbc6aff3232"

func cdt952Fixture(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSuffix(string(raw), "\n")
	if text == "" {
		t.Fatalf("fixture %s is empty", name)
	}
	return strings.Split(text, "\n")
}

func cdt952FrameType(t *testing.T, line string) string {
	t.Helper()
	var frame struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(line), &frame); err != nil {
		t.Fatalf("fixture line is not JSON: %v", err)
	}
	return frame.Type
}

// CDT-952 AC1–AC3: the recorded prompt stream captures its id and live text
// before agent_end, while turn_end alone is not terminal.
func TestCDT952OmpPromptStream(t *testing.T) {
	cap := NewCapture(HostOmp)
	for _, line := range cdt952Fixture(t, "omp-rpc-prompt-19.8.14.jsonl") {
		typ := cdt952FrameType(t, line)
		if typ == "agent_end" {
			if got := cap.SessionID(); got != cdt952OmpSession {
				t.Errorf("SessionID before agent_end = %q, want %q", got, cdt952OmpSession)
			}
			if got := cap.SessionTail(); !reflect.DeepEqual(got, []string{"PONG"}) {
				t.Errorf("SessionTail before agent_end = %q, want [PONG]", got)
			}
			if cap.TurnEnded() {
				t.Error("turn_end alone ended the turn; agent_end must be the terminal frame")
			}
			if idle, named := cap.Idle(); named && idle {
				t.Error("session is idle before agent_end")
			}
		}
		writeLines(t, cap, line)
		if typ == "turn_end" && cap.TurnEnded() {
			t.Error("turn_end is terminal before agent_end")
		}
		if typ == "agent_end" {
			if !cap.TurnEnded() {
				t.Error("agent_end did not end the prompt turn")
			}
			if idle, named := cap.Idle(); !named || !idle {
				t.Errorf("Idle after agent_end = (%v,%v), want (true,true)", idle, named)
			}
		}
	}
}

// CDT-952 AC1–AC4: a steer-first stream ends on agent_end without
// prompt_result, and the next agent_start closes the previous idle reading.
func TestCDT952OmpSteerStream(t *testing.T) {
	cap := NewCapture(HostOmp)
	ended := 0
	for _, line := range cdt952Fixture(t, "omp-rpc-steer-19.8.14.jsonl") {
		typ := cdt952FrameType(t, line)
		writeLines(t, cap, line)
		if typ == "agent_end" {
			ended++
			if !cap.TurnEnded() {
				t.Error("steer-first agent_end did not end the turn")
			}
			if idle, named := cap.Idle(); !named || !idle {
				t.Errorf("Idle after steer agent_end = (%v,%v), want (true,true)", idle, named)
			}
		}
	}
	if ended != 1 {
		t.Fatalf("agent_end frames replayed = %d, want 1", ended)
	}
	if got := cap.SessionTail(); !reflect.DeepEqual(got, []string{"DONE"}) {
		t.Errorf("SessionTail = %q, want [DONE]", got)
	}
	writeLines(t, cap, `{"type":"agent_start"}`)
	if idle, named := cap.Idle(); !named || idle {
		t.Errorf("Idle after the next agent_start = (%v,%v), want (false,true)", idle, named)
	}

	headless := NewCapture(HostOmp)
	writeLines(t, headless, `{"type":"session","id":"`+cdt952OmpSession+`"}`)
	if got := headless.SessionID(); got != cdt952OmpSession {
		t.Errorf("headless SessionID = %q, want %q", got, cdt952OmpSession)
	}
}

// CDT-952 AC1: the premise is a prompt command; corrections remain steer.
func TestCDT952OmpPremiseAndSteerFrames(t *testing.T) {
	render, err := PremiseRoute(HostOmp)
	if err != nil {
		t.Fatal(err)
	}
	frame, ok := render(cdt952OmpSession, "work premise", 1)
	if !ok {
		t.Fatal("omp premise did not render")
	}
	var premise struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(frame), &premise); err != nil {
		t.Fatal(err)
	}
	if premise.Type != "prompt" || premise.Message != "work premise" {
		t.Errorf("premise frame = %+v, want prompt with the premise", premise)
	}

	steer := specs[HostOmp].SteerFrame(cdt952OmpSession, "correction", 2)
	var correction struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(steer), &correction); err != nil {
		t.Fatal(err)
	}
	if correction.Type != "steer" || correction.Message != "correction" {
		t.Errorf("steer frame = %+v, want steer with the correction", correction)
	}
}

// CDT-952 AC2: only the RPC launch writes get_state; headless resumes keep
// their session-frame source and the other hosts gain no launch probe.
func TestCDT952OmpLaunchStateFrame(t *testing.T) {
	frames := specs[HostOmp].LaunchFrames
	if frames == nil {
		t.Fatal("omp RPC launch carries no get_state frame")
	}
	got := frames()
	if len(got) != 1 {
		t.Fatalf("LaunchFrames = %q, want one get_state frame", got)
	}
	var frame struct {
		ID   int    `json:"id"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(got[0]), &frame); err != nil {
		t.Fatal(err)
	}
	if frame.ID != 1 || frame.Type != "get_state" {
		t.Errorf("launch frame = %+v, want id 1 get_state", frame)
	}
	for _, host := range []Host{HostGrok, HostClaudeCode} {
		if specs[host].LaunchFrames != nil {
			t.Errorf("%s gained an omp launch frame", host)
		}
	}
}

// CDT-952 AC5: omp alone probes at launch. Every probe outcome still starts;
// only the closed 18.7.0–19.8.14 interval carries no warning observation.
func TestCDT952OmpVersionProbe(t *testing.T) {
	cases := []struct {
		name     string
		output   string
		err      error
		wantNote bool
	}{
		{name: "oldest probed", output: "omp/18.7.0\n"},
		{name: "newest probed", output: "omp/19.8.14\n"},
		{name: "below range", output: "omp/18.6.99\n", wantNote: true},
		{name: "above range", output: "omp/19.8.15\n", wantNote: true},
		{name: "unparseable", output: "omp development\n", wantNote: true},
		{name: "failed", err: errors.New("probe failed"), wantNote: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAgent{}
			a := newFakeAdapter(f)
			calls := 0
			a.versionProbe = func(_ context.Context, command string, args ...string) (string, error) {
				calls++
				if command != "omp" || !reflect.DeepEqual(args, []string{"--version"}) {
					t.Errorf("probe = %s %q, want omp --version", command, args)
				}
				return tc.output, tc.err
			}
			if _, err := a.Start(context.Background(), nil, startReq(HostOmp)); err != nil {
				t.Fatalf("Start: %v", err)
			}
			if calls != 1 || f.startCount() != 1 {
				t.Fatalf("probe calls = %d, starts = %d; want 1, 1", calls, f.startCount())
			}
			note := f.lastStart().HostVersionUnverified
			if tc.wantNote && note == "" {
				t.Error("launch carries no host_version_unverified observation")
			}
			if !tc.wantNote && note != "" {
				t.Errorf("launch carries unexpected version note %q", note)
			}
		})
	}

	for _, host := range []Host{HostGrok, HostClaudeCode} {
		f := &fakeAgent{}
		a := newFakeAdapter(f)
		calls := 0
		a.versionProbe = func(context.Context, string, ...string) (string, error) {
			calls++
			return "", nil
		}
		if _, err := a.Start(context.Background(), nil, startReq(host)); err != nil {
			t.Fatalf("Start(%s): %v", host, err)
		}
		if calls != 0 || f.lastStart().HostVersionUnverified != "" {
			t.Errorf("%s probe calls = %d, note = %q; want no probe and no note", host, calls,
				f.lastStart().HostVersionUnverified)
		}
	}
}
