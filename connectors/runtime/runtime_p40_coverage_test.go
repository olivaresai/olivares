// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p40RuntimeSink struct {
	edges    []model.EdgeObservation
	findings []model.FindingReport
	failErr  error
}

func (s *p40RuntimeSink) Emit(_ context.Context, obs model.Observation) error {
	if s.failErr != nil {
		return s.failErr
	}
	switch o := obs.(type) {
	case model.EdgeObservation:
		s.edges = append(s.edges, o)
	case model.FindingReport:
		s.findings = append(s.findings, o)
	}
	return nil
}

func TestConfigAndMappingHelpersP40(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	cfg := loadConfig(sdk.Config{Settings: map[string]string{
		cfgHost:          "node-a",
		cfgTimeout:       "-5s",
		cfgAIPatterns:    " Claude , , VLLM ",
		cfgK8sNamespaces: " AI , Prod ",
	}})
	if cfg.host != "node-a" {
		t.Errorf("host = %q, want node-a", cfg.host)
	}
	if cfg.timeout != defaultTimeout {
		t.Errorf("timeout = %v, want %v", cfg.timeout, defaultTimeout)
	}
	if len(cfg.aiPatterns) != 2 || cfg.aiPatterns[0] != "claude" || cfg.aiPatterns[1] != "vllm" {
		t.Errorf("aiPatterns = %v, want [claude vllm]", cfg.aiPatterns)
	}
	if len(cfg.k8sNamespaces) != 2 || cfg.k8sNamespaces[0] != "ai" || cfg.k8sNamespaces[1] != "prod" {
		t.Errorf("k8sNamespaces = %v, want [ai prod]", cfg.k8sNamespaces)
	}
	if valueOr("   ", "fallback") != "fallback" || valueOr(" val ", "fallback") != "val" {
		t.Error("valueOr behavior mismatch")
	}

	if !isCanceled(context.Canceled) || !isCanceled(context.DeadlineExceeded) || isCanceled(errors.New("other")) {
		t.Error("isCanceled behavior mismatch")
	}

	at := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	edges := []model.EdgeObservation{
		hostProcessEdge("h1", "h1/ollama#10", "ollama", at),
		containerProcessEdge("abcdef123456", "h1/ollama#10", at),
		dockerContainerEdge("h1", "web", "ollama/ollama:latest", at),
		containerImageEdge("web", "ollama/ollama:latest", at),
		k8sNodeEdge("cluster1", "node1", at),
		k8sPodEdge("node1", "ns/pod1", "vllm:latest", at),
		k8sDeploymentEdge("ns", "ns/dep1", at),
		k8sPodImageEdge("ns/pod1", "vllm:latest", at),
	}
	for i, e := range edges {
		if e.Source != signalRuntime || e.Mode != model.ModeUnknown || e.Confidence != model.ConfidenceAttributed || !e.ObservedAt.Equal(at) {
			t.Errorf("edge[%d] provenance mismatch: %+v", i, e)
		}
	}

	hf := healthFinding(subjectHost, "h1", "boom", errors.New("secret-url"), at)
	if hf.Kind != "health" || hf.Severity != model.SeverityMedium || len(hf.DetailHash) != 64 {
		t.Errorf("healthFinding shape mismatch: %+v", hf)
	}
}

func TestLinuxProcHelpersP40(t *testing.T) {
	t.Run("numericPID", func(t *testing.T) {
		cases := []struct {
			in   string
			pid  int
			want bool
		}{
			{"1", 1, true},
			{"4200", 4200, true},
			{"0", 0, false},
			{"-1", 0, false},
			{"self", 0, false},
		}
		for _, tc := range cases {
			pid, ok := numericPID(tc.in)
			if pid != tc.pid || ok != tc.want {
				t.Errorf("numericPID(%q) = (%d, %v), want (%d, %v)", tc.in, pid, ok, tc.pid, tc.want)
			}
		}
	})

	t.Run("readProc fallback and cgroup extraction", func(t *testing.T) {
		procRoot := t.TempDir()
		pidDir := filepath.Join(procRoot, "123")
		if err := os.MkdirAll(pidDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pidDir, "comm"), []byte("ollama\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cid := strings.Repeat("a", 64)
		if err := os.WriteFile(filepath.Join(pidDir, "cgroup"), []byte("0::/system.slice/docker-"+cid+".scope\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		pi, ok := readProc(procRoot, 123)
		if !ok {
			t.Fatal("readProc expected ok=true")
		}
		if pi.program != "ollama" || pi.containerID != cid[:12] {
			t.Errorf("readProc = %+v, want program=ollama containerID=%s", pi, cid[:12])
		}

		// Missing both cmdline and comm yields not-ok.
		emptyDir := filepath.Join(procRoot, "456")
		if err := os.MkdirAll(emptyDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, ok := readProc(procRoot, 456); ok {
			t.Error("readProc(empty) = ok, want false")
		}
	})

	t.Run("gatherLinux unreadable procroot emits health finding", func(t *testing.T) {
		sink := &p40RuntimeSink{}
		cfg := config{
			enableLinux: true,
			procRoot:    filepath.Join(t.TempDir(), "does-not-exist"),
			host:        "test-host",
			aiPatterns:  []string{"ollama"},
		}
		if err := gatherLinux(context.Background(), cfg, sink, time.Now().UTC()); err != nil {
			t.Fatalf("gatherLinux: %v", err)
		}
		if len(sink.findings) != 1 || sink.findings[0].Title != "procfs not readable" {
			t.Fatalf("findings = %+v, want 1 procfs not readable finding", sink.findings)
		}
	})
}

func TestDockerHelpersAndGatherP40(t *testing.T) {
	t.Run("containerRef", func(t *testing.T) {
		if got := containerRef(dockerContainer{ID: "1234567890abcdef", Names: []string{"/mcp-srv"}}); got != "mcp-srv" {
			t.Errorf("containerRef(named) = %q, want mcp-srv", got)
		}
		if got := containerRef(dockerContainer{ID: "1234567890abcdef", Names: []string{"/"}}); got != "1234567890ab" {
			t.Errorf("containerRef(slash-only) = %q, want 1234567890ab", got)
		}
		if got := containerRef(dockerContainer{ID: "short"}); got != "short" {
			t.Errorf("containerRef(short) = %q, want short", got)
		}
	})

	t.Run("gatherDocker over fake unix socket", func(t *testing.T) {
		// Use a short directory name so the Unix socket path stays below Linux's 108-byte sun_path limit.
		sockDir, err := os.MkdirTemp("", "dkr")
		if err != nil {
			t.Fatalf("mkdirtemp: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		sockPath := filepath.Join(sockDir, "d.sock")
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			t.Skipf("unix socket unavailable: %v", err)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/version", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"Version":"27.0"}`))
		})
		mux.HandleFunc("/info", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"Name":"daemon-host"}`))
		})
		mux.HandleFunc("/images/json", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`[]`))
		})
		mux.HandleFunc("/networks", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`[]`))
		})
		mux.HandleFunc("/containers/json", func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode([]dockerContainer{
				{ID: "bbbbbbbbbbbbbbbb", Names: []string{"/ollama"}, Image: "ollama/ollama:0.5"},
				{ID: "aaaaaaaaaaaaaaaa", Names: nil, Image: ""},
			})
		})
		srv := &http.Server{Handler: mux}
		go func() { _ = srv.Serve(ln) }()
		defer func() { _ = srv.Close() }()

		sink := &p40RuntimeSink{}
		cfg := config{enableDocker: true, dockerSocket: sockPath, host: "fallback-host", timeout: 5 * time.Second}
		if err := gatherDocker(context.Background(), cfg, sink, time.Now().UTC()); err != nil {
			t.Fatalf("gatherDocker: %v", err)
		}
		if len(sink.findings) != 0 {
			t.Fatalf("unexpected findings: %+v", sink.findings)
		}
		// Container aaaa (no image -> 1 edge) + container bbbb (with image -> 2 edges) = 3 edges.
		if len(sink.edges) != 3 {
			t.Fatalf("got %d edges, want 3: %+v", len(sink.edges), sink.edges)
		}
		if sink.edges[0].OriginRef != "daemon-host" || sink.edges[0].ResourceRef != "aaaaaaaaaaaa" {
			t.Errorf("first edge = %+v, want daemon-host -> aaaaaaaaaaaa", sink.edges[0])
		}
	})

	t.Run("gatherDocker skips silently when socket absent", func(t *testing.T) {
		sink := &p40RuntimeSink{}
		cfg := config{enableDocker: true, dockerSocket: filepath.Join(t.TempDir(), "absent.sock"), host: "h1", timeout: time.Second}
		if err := gatherDocker(context.Background(), cfg, sink, time.Now().UTC()); err != nil {
			t.Fatalf("gatherDocker: %v", err)
		}
		if len(sink.edges) != 0 || len(sink.findings) != 0 {
			t.Fatalf("expected silent skip, got edges=%d findings=%d", len(sink.edges), len(sink.findings))
		}
	})
}

func TestK8sHelpersAndGatherP40(t *testing.T) {
	t.Run("hostOf and k8sRef", func(t *testing.T) {
		if h, err := hostOf("https://k8s.example.com:6443/api"); err != nil || h != "k8s.example.com:6443" {
			t.Errorf("hostOf = (%q, %v), want (k8s.example.com:6443, nil)", h, err)
		}
		if _, err := hostOf("/relative/path"); err == nil {
			t.Error("hostOf(/relative/path) expected error")
		}
		if got := k8sRef(config{}); got != "in-cluster" {
			t.Errorf("k8sRef(empty) = %q, want in-cluster", got)
		}
		if got := k8sRef(config{k8sAPIServer: "https://api.local:6443"}); got != "api.local:6443" {
			t.Errorf("k8sRef(url) = %q, want api.local:6443", got)
		}
	})

	t.Run("k8sHTTPClient CA errors", func(t *testing.T) {
		if _, err := k8sHTTPClient(filepath.Join(t.TempDir(), "missing.crt"), false, time.Second); err == nil {
			t.Error("expected error for missing CA file")
		}
		badCA := filepath.Join(t.TempDir(), "bad.crt")
		if err := os.WriteFile(badCA, []byte("not-a-pem"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := k8sHTTPClient(badCA, false, time.Second); err == nil {
			t.Error("expected error for invalid CA PEM")
		}
	})

	t.Run("resolveInClusterK8s missing token file", func(t *testing.T) {
		t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
		t.Setenv("KUBERNETES_SERVICE_PORT", "443")
		if !inCluster() {
			t.Fatal("inCluster() = false, want true")
		}
		_, present, err := resolveK8s(config{k8sTokenFile: filepath.Join(t.TempDir(), "missing-token")})
		if !present || err == nil {
			t.Fatalf("resolveK8s = (present=%v, err=%v), want (true, non-nil)", present, err)
		}
	})

	t.Run("gatherK8s full pass with namespaced pods", func(t *testing.T) {
		var sawAuth string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawAuth = r.Header.Get("Authorization")
			switch r.URL.Path {
			case "/api/v1/nodes":
				_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"worker-1"}},{"metadata":{"name":""}}]}`))
			case "/api/v1/namespaces":
				_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"ai"}}]}`))
			case "/api/v1/namespaces/ai/pods":
				_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"agent-0","namespace":"ai"},"spec":{"nodeName":"","containers":[{"image":"vllm:1.0"},{"image":""}]}}]}`))
			case "/apis/apps/v1/deployments":
				_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"agent","namespace":"ai"}},{"metadata":{"name":"orphan","namespace":""}}]}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		sink := &p40RuntimeSink{}
		cfg := config{
			enableK8s:             true,
			k8sAPIServer:          srv.URL,
			k8sToken:              "tok-p40",
			k8sNamespaces:         []string{"ai"},
			k8sInsecureSkipVerify: true,
			timeout:               5 * time.Second,
		}
		if err := gatherK8s(context.Background(), cfg, sink, time.Now().UTC()); err != nil {
			t.Fatalf("gatherK8s: %v", err)
		}
		if sawAuth != "Bearer tok-p40" {
			t.Errorf("Authorization = %q, want Bearer tok-p40", sawAuth)
		}
		if len(sink.findings) != 0 {
			t.Fatalf("unexpected findings: %+v", sink.findings)
		}
		// 1 node + 1 pod (unscheduled) + 1 pod image + 1 deployment = 4 edges.
		if len(sink.edges) != 4 {
			t.Fatalf("got %d edges, want 4: %+v", len(sink.edges), sink.edges)
		}
		if sink.edges[1].OriginRef != "unscheduled" || sink.edges[1].ResourceRef != "ai/agent-0" {
			t.Errorf("pod edge = %+v, want unscheduled -> ai/agent-0", sink.edges[1])
		}
	})

	t.Run("Source.Gather honors canceled context", func(t *testing.T) {
		src := New()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgEnableLinux:  "true",
			cfgEnableDocker: "false",
			cfgEnableK8s:    "false",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := src.Gather(ctx, &p40RuntimeSink{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("Gather(canceled) = %v, want context.Canceled", err)
		}
	})
}
