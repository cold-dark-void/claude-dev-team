package queue

import (
	"strings"
	"testing"
)

// MUST: SPEC-070 CDT-957 AC3 — the host-keyed wait uses the Model-map
// local > repo > global precedence and the same first-host-hit rule as
// host_run_limit, while invalid values fall back without a refusal.
func TestCDT957HostSessionWaitReadsModelMapLayers(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	mroot := func() (string, error) { return root, nil }
	homeFn := func() string { return home }
	writeMap(t, root, ".claude/dev-team/models.local.json",
		`{"version":1,"host_session_wait_s":{"grok":90}}`)
	writeMap(t, root, ".claude/dev-team/models.json",
		`{"version":1,"host_session_wait_s":{"grok":75,"claude-code":45}}`)
	writeMap(t, home, globalRelPath,
		`{"version":1,"host_session_wait_s":{"grok":60,"omp":60,"mini-swe":60}}`)

	for _, tc := range []struct {
		host string
		want int
	}{
		{"grok", 90},
		{"claude-code", 45},
		{"omp", 60},
		{"mini-swe", 60},
	} {
		got, note := ResolveHostSessionWait(mroot, homeFn, tc.host, 120)
		if got != tc.want || note != "" {
			t.Errorf("%s: got (%d, %q), want (%d, clean)", tc.host, got, note, tc.want)
		}
	}
	if got, note := ResolveHostSessionWait(mroot, homeFn, "unknown", 30); got != 30 || note != "" {
		t.Errorf("absent host: got (%d, %q), want (30, clean)", got, note)
	}
}

// MUST: SPEC-070 CDT-957 AC3 — null and empty entries name the host default;
// an invalid entry names the default and emits one keyed diagnostic, never an
// error and never a fall-through to a lower layer.
func TestCDT957HostSessionWaitInvalidUsesDefaultWithOneNote(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"string", `{"host_session_wait_s":{"grok":"slow"}}`},
		{"zero", `{"host_session_wait_s":{"grok":0}}`},
		{"fraction", `{"host_session_wait_s":{"grok":1.5}}`},
		{"negative", `{"host_session_wait_s":{"grok":-1}}`},
		{"empty key", `{"host_session_wait_s":{"":2,"grok":90}}`},
		{"not object", `{"host_session_wait_s":2}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeMap(t, root, ".claude/dev-team/models.local.json", tc.body)
			writeMap(t, root, ".claude/dev-team/models.json",
				`{"host_session_wait_s":{"grok":90}}`)
			mroot := func() (string, error) { return root, nil }
			got, note := ResolveHostSessionWait(mroot, func() string { return "" }, "grok", 120)
			if got != 120 {
				t.Errorf("bound = %d, want host default 120", got)
			}
			if strings.Count(note, HostSessionWaitKey) != 1 {
				t.Errorf("note = %q, want one %s diagnostic", note, HostSessionWaitKey)
			}
		})
	}

	for _, value := range []string{"null", `""`} {
		root := t.TempDir()
		writeMap(t, root, ".claude/dev-team/models.local.json",
			`{"host_session_wait_s":{"grok":`+value+`}}`)
		mroot := func() (string, error) { return root, nil }
		got, note := ResolveHostSessionWait(mroot, func() string { return "" }, "grok", 120)
		if got != 120 || note != "" {
			t.Errorf("empty value %s: got (%d, %q), want default without note", value, got, note)
		}
	}
}
