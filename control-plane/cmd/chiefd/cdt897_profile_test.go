package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// AC5 (SPEC-062 ### CDT-897): --cpuprofile captures a pprof CPU profile of the
// running process and the chief keeps serving. The window is shortened for the
// proof; the flag, the capture, and the file are the production ones.
func TestCPUProfileFlagCapturesTheRunningProcess(t *testing.T) {
	old := cpuProfileWindow
	cpuProfileWindow = 500 * time.Millisecond
	t.Cleanup(func() { cpuProfileWindow = old })

	path := filepath.Join(t.TempDir(), "chiefd.cpu.pb.gz")
	stop := startCPUProfile(context.Background(), path, io.Discard, io.Discard)
	// Burn CPU inside this process, so the profile carries the process's own
	// samples and not an empty header.
	deadline := time.Now().Add(400 * time.Millisecond)
	n := 0
	for time.Now().Before(deadline) {
		n += len(strconv.Itoa(n))
	}
	stop()
	if n < 0 {
		t.Fatal("the burn never ran")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the profile file: %v", err)
	}
	// A pprof profile is a gzipped protobuf stream: the two magic bytes are the
	// cheapest proof the file is a profile and not an empty stub.
	if len(raw) < 2 || raw[0] != 0x1f || raw[1] != 0x8b {
		t.Fatalf("the profile is %d bytes and is not a gzipped pprof stream", len(raw))
	}
	// The payload, not just the wrapper: a real capture carries sampled frames,
	// the locations they resolve to, and a period type. An empty capture is a
	// stub by these readings, so the proof names the profile's content, not its
	// envelope.
	payload := gunzipProfile(t, raw)
	counts := pprofWireCounts(t, payload)
	t.Logf("the profile is %d compressed bytes, %d uncompressed: %d samples, %d locations, "+
		"%d functions", len(raw), len(payload), counts[1], counts[3], counts[4])
	for _, f := range []struct {
		field   int
		what    string
		minimum int
	}{
		{1, "sampled stacks", 1},
		{3, "locations", 1},
		{4, "functions", 1},
		{10, "the period type", 1},
	} {
		if counts[f.field] < f.minimum {
			t.Errorf("the profile carries %d %s (protobuf field %d): a capture of a running "+
				"process names its hot paths, so this is a stub",
				counts[f.field], f.what, f.field)
		}
	}
}

// gunzipProfile inflates a pprof payload, the profile's own wire form.
func gunzipProfile(t *testing.T, raw []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("the profile is no gzip stream: %v", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read the profile payload: %v", err)
	}
	return out
}

// pprofWireCounts walks the Profile message's protobuf wire form and counts its
// top-level fields: 1 is a sampled stack, 3 a location, 4 a function, 10 the
// period type. The pprof parser the driver attaches the profile with reads the
// same stream; this is the count the proof needs, in stdlib only.
func pprofWireCounts(t *testing.T, payload []byte) map[int]int {
	t.Helper()
	counts := map[int]int{}
	for i := 0; i < len(payload); {
		tag, n := pprofVarint(payload[i:])
		if n == 0 {
			t.Fatalf("the profile is no protobuf stream at offset %d", i)
		}
		i += n
		field, wire := int(tag>>3), int(tag&7)
		counts[field]++
		size := 0
		switch wire {
		case 0:
			_, size = pprofVarint(payload[i:])
		case 1:
			size = 8
		case 2:
			l, m := pprofVarint(payload[i:])
			if m == 0 {
				t.Fatalf("the profile is no protobuf stream at offset %d", i)
			}
			i += m
			size = int(l)
		case 5:
			size = 4
		default:
			t.Fatalf("the profile carries wire type %d at offset %d", wire, i)
		}
		if size < 0 || i+size > len(payload) {
			t.Fatalf("the profile is truncated at offset %d", i)
		}
		i += size
	}
	return counts
}

// pprofVarint decodes one protobuf base-128 varint, answering its value and the
// bytes it took; a zero length is a malformed stream.
func pprofVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * uint(i))
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	return 0, 0
}

// AC5: the capture is off by default. The flag's own default is the empty path,
// a chiefd started with no flags parses to that, and a chief that starts with no
// --cpuprofile writes no profile file into the record root it names. (The
// refused-bind proof below is the companion: with the flag named, the capture
// starts with the serve, so a chief that never serves writes nothing.)
func TestCPUProfileFlagWritesNothingByDefault(t *testing.T) {
	fs, _, _, _ := chiefdFlags(io.Discard)
	flagDef := fs.Lookup("cpuprofile")
	if flagDef == nil {
		t.Fatal("the chiefd flag set carries no --cpuprofile")
	}
	if flagDef.DefValue != "" {
		t.Errorf("--cpuprofile defaults to %q, want the empty path (the capture is off)",
			flagDef.DefValue)
	}
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse with no arguments: %v", err)
	}
	if got := fs.Lookup("cpuprofile").Value.String(); got != "" {
		t.Errorf("a chiefd started with no flags has --cpuprofile %q, want the capture off",
			got)
	}

	root := t.TempDir()
	t.Setenv("DEVTEAM_MROOT", root)
	t.Setenv("DEVTEAM_RUN_DB", filepath.Join(root, ".claude", "runs", "run.db"))
	var stderr strings.Builder
	if code := run([]string{"--addr", "0.0.0.0:8090"}, io.Discard, &stderr); code != exitUsage {
		t.Fatalf("exit code = %d, want %d", code, exitUsage)
	}
	var found []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Errorf("a chief with no --cpuprofile wrote %s: the capture is off by default", f)
	}
}

// AC5: the flag is off by default — a chief that refuses its bind address
// writes no profile, and the usage text names the flag for the operator.
func TestCPUProfileFlagDefaultsOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chiefd.cpu.pb.gz")
	var stderr strings.Builder
	if code := run([]string{"--addr", "0.0.0.0:8090", "--cpuprofile", path},
		io.Discard, &stderr); code != exitUsage {
		t.Fatalf("exit code = %d, want %d", code, exitUsage)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the profile file exists (%v) after a refused bind: the capture must start "+
			"with the serve", err)
	}
	for _, want := range []string{"--cpuprofile", "60 s CPU profile"} {
		if !strings.Contains(usage, want) {
			t.Errorf("the usage block names no %q", want)
		}
	}
}
