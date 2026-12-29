// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package ebpf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p40EBPFSink struct {
	obs []model.Observation
}

func (s *p40EBPFSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestConfigAndOpenValidationP40(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	cfg := loadConfig(sdk.Config{Settings: map[string]string{
		cfgEvasionWindow: "-10s",
		cfgAgentSigs:     " claude , , codex ",
		cfgOTLPEndpoints: " 127.0.0.1:4317 , ",
	}})
	if cfg.evasionWindow != defaultEvasionWindow {
		t.Errorf("evasionWindow = %v, want %v", cfg.evasionWindow, defaultEvasionWindow)
	}
	if len(cfg.agentSigs) != 2 || cfg.agentSigs[0] != "claude" || cfg.agentSigs[1] != "codex" {
		t.Errorf("agentSigs = %v, want [claude codex]", cfg.agentSigs)
	}
	if len(cfg.otlpEndpoints) != 1 || cfg.otlpEndpoints[0] != "127.0.0.1:4317" {
		t.Errorf("otlpEndpoints = %v", cfg.otlpEndpoints)
	}

	// Open stdin succeeds.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{cfgEventsPath: stdinPath}}); err != nil {
		t.Fatalf("Open(stdin): %v", err)
	}
	if !src.useStdin || src.pollOnEOF {
		t.Errorf("stdin flags = (useStdin=%v, pollOnEOF=%v), want (true, false)", src.useStdin, src.pollOnEOF)
	}

	// Open missing file fails when the source reads it once.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgEventsPath: filepath.Join(t.TempDir(), "missing.jsonl"),
		cfgFollow:     "false",
	}}); err == nil {
		t.Error("Open(missing) expected error")
	}

	// Open directory fails.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgEventsPath: t.TempDir(),
	}}); err == nil {
		t.Error("Open(dir) expected error")
	}
}

func TestMaskNetworkAndProcessHelpersP40(t *testing.T) {
	t.Run("maskToMode", func(t *testing.T) {
		cases := []struct {
			mask int
			want model.AccessMode
		}{
			{0, model.ModeUnknown},
			{mayRead, model.ModeRead},
			{mayExec, model.ModeRead},
			{mayWrite, model.ModeWrite},
			{mayAppend, model.ModeWrite},
			{mayRead | mayWrite, model.ModeReadWrite},
			{mayExec | mayAppend, model.ModeReadWrite},
		}
		for _, tc := range cases {
			if got := maskToMode(tc.mask); got != tc.want {
				t.Errorf("maskToMode(%#x) = %q, want %q", tc.mask, got, tc.want)
			}
		}
	})

	t.Run("netTuple and args", func(t *testing.T) {
		sni := "api.anthropic.com"
		args := []tetragonArg{
			{SkbArg: &tetragonSkbArg{Daddr: "198.51.100.10", Dport: 443}},
			{StringArg: &sni},
		}
		tup, ok := tupleFromArgs(args)
		if !ok {
			t.Fatal("tupleFromArgs(skb) expected ok=true")
		}
		if got := tup.endpointRef(); got != "tcp://api.anthropic.com:443" {
			t.Errorf("endpointRef(sni) = %q, want tcp://api.anthropic.com:443", got)
		}
		if tup.matchesEndpoint([]string{"127.0.0.1:4317"}) {
			t.Error("unexpected matchesEndpoint=true")
		}
		if !tup.matchesEndpoint([]string{"198.51.100.10:443"}) {
			t.Error("expected matchesEndpoint=true")
		}
		if (netTuple{}).endpointRef() != "" {
			t.Error("empty netTuple endpointRef should be empty")
		}
		if (netTuple{dstIP: "127.0.0.1", dport: 0}).matchesEndpoint([]string{"127.0.0.1:0"}) {
			t.Error("zero port should not match endpoint")
		}
		if _, ok := tupleFromArgs(nil); ok {
			t.Error("tupleFromArgs(nil) expected ok=false")
		}
	})

	t.Run("procInfo and classifier", func(t *testing.T) {
		nilProc := procFromTetragon(nil, "node-1")
		if nilProc.originRef() != "host:node-1/unknown" {
			t.Errorf("nil proc originRef = %q", nilProc.originRef())
		}
		if nilProc.processKey() != "host:node-1/unknown#0" {
			t.Errorf("nil proc processKey = %q", nilProc.processKey())
		}

		podProc := procFromTetragon(&tetragonProcess{
			ExecID:    "exec-99",
			Pid:       42,
			Binary:    "/usr/bin/node",
			Arguments: "/opt/tools/claude-code/cli.js --serve",
			Docker:    "dockerfallback",
			Pod:       &tetragonPod{Container: &tetragonContainer{ID: "0123456789abcdef0123456789"}},
		}, "node-1")
		if podProc.originRef() != "container:0123456789ab/node" {
			t.Errorf("pod originRef = %q", podProc.originRef())
		}
		if podProc.processKey() != "exec-99" {
			t.Errorf("pod processKey = %q", podProc.processKey())
		}

		cls := newClassifier([]string{"", "claude"})
		if !cls.isAgent(podProc) {
			t.Error("expected podProc with claude-code arg to classify as agent")
		}
		nonAgent := procFromTetragon(&tetragonProcess{Binary: "/usr/bin/claudette"}, "")
		if cls.isAgent(nonAgent) {
			t.Error("claudette must not match claude signature")
		}
		if (*classifier)(nil).isAgent(podProc) {
			t.Error("nil classifier must return false")
		}
		if itoa(0) != "0" || itoa(12345) != "12345" {
			t.Errorf("itoa failed: %q %q", itoa(0), itoa(12345))
		}
		if shortID("short") != "short" {
			t.Errorf("shortID(short) = %q", shortID("short"))
		}
	})

	t.Run("observations edge guards and hashKey", func(t *testing.T) {
		at := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
		if _, ok := fileEdge("", "/etc/hosts", mayRead, at); ok {
			t.Error("fileEdge empty origin should return false")
		}
		if _, ok := fileEdge("host/a", "", mayRead, at); ok {
			t.Error("fileEdge empty path should return false")
		}
		if _, ok := netEdge("", "tcp://1.2.3.4:443", at); ok {
			t.Error("netEdge empty origin should return false")
		}
		if _, ok := netEdge("host/a", "", at); ok {
			t.Error("netEdge empty endpoint should return false")
		}
		if len(hashKey("proc-1")) != 64 {
			t.Errorf("hashKey len = %d, want 64", len(hashKey("proc-1")))
		}
	})
}

func TestEvasionDetectorAndEvictionP40(t *testing.T) {
	base := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	det := newEvasionDetector(config{
		detectEvasion: true,
		evasionWindow: 5 * time.Minute,
		agentSigs:     []string{"claude"},
	})

	evader := procInfo{execID: "exec-evader", exeBase: "claude", node: "n1"}
	coop := procInfo{execID: "exec-coop", exeBase: "claude", node: "n1"}
	exiting := procInfo{execID: "exec-exit", exeBase: "claude", node: "n1"}

	det.observeAccess(evader, base)
	det.observeAccess(coop, base)
	det.observeCooperative(coop, base.Add(time.Minute))
	det.observeAccess(exiting, base)
	det.onExit(exiting)

	var emitted []model.Observation
	// Before window elapses: nothing emitted.
	det.sweep(base.Add(4*time.Minute), func(o model.Observation) { emitted = append(emitted, o) })
	if len(emitted) != 0 {
		t.Fatalf("expected 0 findings before window, got %d", len(emitted))
	}

	// After window elapses: only evader fires once.
	det.sweep(base.Add(6*time.Minute), func(o model.Observation) { emitted = append(emitted, o) })
	if len(emitted) != 1 {
		t.Fatalf("expected 1 finding after window, got %d", len(emitted))
	}
	f, ok := emitted[0].(model.FindingReport)
	if !ok || f.Kind != findingAntiEvasion || f.Severity != model.SeverityLow {
		t.Fatalf("unexpected finding: %+v", emitted[0])
	}

	// Subsequent sweep does not double-report, and evicts reported evader after evictionTTL while keeping coop.
	det.sweep(base.Add(2*time.Hour), func(o model.Observation) { emitted = append(emitted, o) })
	if len(emitted) != 1 {
		t.Fatalf("expected no duplicate finding, got %d", len(emitted))
	}
	if _, stillThere := det.state[evader.processKey()]; stillThere {
		t.Error("reported evader should be evicted after evictionTTL")
	}
	if _, stillThere := det.state[coop.processKey()]; !stillThere {
		t.Error("cooperative agent should remain latched until coopEvictionTTL")
	}

	// After coopEvictionTTL, cooperative instance is reclaimed.
	det.sweep(base.Add(26*time.Hour), func(o model.Observation) { emitted = append(emitted, o) })
	if len(det.state) != 0 {
		t.Errorf("expected empty state after coopEvictionTTL, got %d entries", len(det.state))
	}
}

func TestReadLoopAndGatherFileStreamP40(t *testing.T) {
	dir := t.TempDir()
	eventsFile := filepath.Join(dir, "events.jsonl")
	lines := strings.Join([]string{
		`not-valid-json`,
		`{"time":"2026-12-15T00:00:00Z","node_name":"n1","process_exec":{"process":{"exec_id":"e1","binary":"/usr/bin/claude"}}}`,
		`{"time":"2026-12-15T00:00:01Z","node_name":"n1","process_kprobe":{"process":{"exec_id":"e1","binary":"/usr/bin/claude"},"args":[{"file_arg":{"path":"/workspace/a.txt"}},{"int_arg":4}]}}`,
		`{"node_name":"n1","process_kprobe":{"process":{"exec_id":"e1","binary":"/usr/bin/claude"},"args":[{"sock_arg":{"daddr":"127.0.0.1","dport":4317}}]}}`,
		`{"process_exit":{"process":{"exec_id":"e1","binary":"/usr/bin/claude"},"time":"2026-12-15T00:00:02Z"}}`,
	}, "\n") // intentionally no trailing newline on last line to test pending flush at EOF
	if err := os.WriteFile(eventsFile, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}

	src := New()
	src.now = func() time.Time { return time.Date(2026, 12, 15, 0, 5, 0, 0, time.UTC) }
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgEventsPath:    eventsFile,
		cfgFollow:        "false",
		cfgDetectEvasion: "true",
		cfgEvasionWindow: "1m",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p40EBPFSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	// Expect 2 edges (1 file read + 1 net connect to OTLP) and 0 anti-evasion findings (process connected to OTLP and exited).
	if len(sink.obs) != 2 {
		t.Fatalf("got %d observations, want 2: %+v", len(sink.obs), sink.obs)
	}
	e0, ok0 := sink.obs[0].(model.EdgeObservation)
	e1, ok1 := sink.obs[1].(model.EdgeObservation)
	if !ok0 || !ok1 {
		t.Fatalf("expected two EdgeObservations, got %T and %T", sink.obs[0], sink.obs[1])
	}
	if e0.ResourceKind != resFile || e0.Mode != model.ModeRead {
		t.Errorf("first edge = %+v, want file read", e0)
	}
	if e1.ResourceKind != resNet || e1.ResourceRef != "tcp://127.0.0.1:4317" {
		t.Errorf("second edge = %+v, want net edge to 127.0.0.1:4317", e1)
	}

	// Verify eventTime fallback to ProcessExit.Time and now().
	envExit, err := parseEnvelope([]byte(`{"process_exit":{"time":"2026-12-15T01:02:03Z"}}`))
	if err != nil {
		t.Fatalf("parseEnvelope: %v", err)
	}
	if got := envExit.eventTime(src.now); !got.Equal(time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)) {
		t.Errorf("eventTime(exit) = %v", got)
	}
	if _, ok := parseTetragonTime("bad-time"); ok {
		t.Error("parseTetragonTime(bad-time) expected false")
	}
}
