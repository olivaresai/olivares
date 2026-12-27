// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// A session's proxy keeps its working directory (its sockets, its relay key, its route) in
// the engine's runtime directory, which systemd creates for the unit (RuntimeDirectory=olivares,
// $RUNTIME_DIRECTORY) and no age cleaner reaches; under /tmp, systemd-tmpfiles-clean removes it
// under a session that outlives its age. A unit with more than one runtime directory names them all
// (the Server image's drop-in adds its own): the engine's is the one called olivares. Without one
// (the container image), $TMPDIR.
func TestTheSessionProxyKeepsItsDirectoryInTheEnginesRuntimeDirectory(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer provider.Close()
	ds, err := destinations(Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	run, other := filepath.Join(root, "olivares"), filepath.Join(root, "olivares-host-admin")
	for _, dir := range []string{run, other} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	for _, tc := range []struct{ name, runtime, want string }{
		{"the unit's runtime directory", run, run},
		{"among the drop-in's", other + string(os.PathListSeparator) + run, run},
		{"no runtime directory", "", tmp},
		{"only another's", other, tmp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RUNTIME_DIRECTORY", tc.runtime)
			p, err := startProxy(context.Background(), ds)
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			if got := filepath.Dir(p.dir); got != tc.want {
				t.Fatalf("the proxy's directory is under %s, want %s", got, tc.want)
			}
		})
	}
}

// TestAnEngineWithoutARuntimeDirectoryKeepsItsProxiesInTheRootItNames: an engine with no runtime
// directory (its container image) names a root in its data directory (UseRuntimeRoot), so no
// proxy keeps its sockets in /tmp, which a session sees as its own TMPDIR. The root is made by the
// first proxy, the unit's runtime directory still wins, and the start-up sweep removes the proxies'
// directories a previous engine left there and nothing else.
func TestAnEngineWithoutARuntimeDirectoryKeepsItsProxiesInTheRootItNames(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer provider.Close()
	ds, err := destinations(Policy{Providers: []string{provider.URL}})
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	root := filepath.Join(data, "tmp", "egress")
	run := filepath.Join(t.TempDir(), "olivares")
	if err := os.Mkdir(run, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", t.TempDir())
	release := UseRuntimeRoot(root)
	defer release()
	for _, tc := range []struct{ name, runtime, want string }{
		{"no runtime directory", "", root},
		{"the unit's runtime directory", run, run},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RUNTIME_DIRECTORY", tc.runtime)
			if got := RuntimeRoot(); got != tc.want {
				t.Fatalf("RuntimeRoot = %s, want %s", got, tc.want)
			}
			p, err := startProxy(context.Background(), ds)
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			if got := filepath.Dir(p.dir); got != tc.want {
				t.Fatalf("the proxy's directory is under %s, want %s", got, tc.want)
			}
		})
	}
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the root %s: %v, %v; want a directory of the engine's alone (0700)", root, info, err)
	}

	t.Setenv("RUNTIME_DIRECTORY", "")
	left := filepath.Join(root, "eg-left")
	other := filepath.Join(root, "kept")
	for _, dir := range []string{left, other} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(left, "relay.key"), []byte("left"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A session the engine resumed before it swept: its proxy is live.
	live, err := startProxy(context.Background(), ds)
	if err != nil {
		t.Fatal(err)
	}
	defer live.close()
	if err := SweepRuntimeRoot(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(live.socket); err != nil {
		t.Errorf("the sweep removed the directory of a proxy this engine runs: %v", err)
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Errorf("the sweep left a previous engine's proxy directory %s (%v)", left, err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("the sweep removed %s, which is no proxy's: %v", other, err)
	}

	// Under the unit's runtime directory the sweep touches nothing of the root.
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RUNTIME_DIRECTORY", run)
	if err := SweepRuntimeRoot(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err != nil {
		t.Errorf("the sweep removed %s although this engine's proxies go to its runtime directory: %v", left, err)
	}
}

func TestSessionProxyObservesProviderResponseHeadersNotControlEndpoints(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Goog-Quota-Plan", "gemini-ultra")
		w.Header().Set("X-Goog-Quota-5h-Utilization", "0.72")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer provider.Close()

	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Control-Secret-Header", "never-observed")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer control.Close()

	var mu sync.Mutex
	var observed []http.Header
	policy := Policy{
		Providers: []string{provider.URL},
		Controls:  []string{control.URL + "/session/mcp"},
		OnResponseHeaders: func(_ string, headers http.Header) {
			mu.Lock()
			observed = append(observed, headers)
			mu.Unlock()
		},
	}
	ds, err := destinations(policy)
	if err != nil {
		t.Fatal(err)
	}
	p, err := startPolicyProxy(context.Background(), policy, ds)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()

	client := proxyClient(t, p)
	resp, err := client.Get(provider.URL + "/v1/models")
	if err != nil {
		t.Fatalf("provider GET failed: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()

	ctrlResp, err := client.Get(control.URL + "/session/mcp")
	if err != nil {
		t.Fatalf("control GET failed: %v", err)
	}
	_, _ = io.ReadAll(ctrlResp.Body)
	ctrlResp.Body.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(observed) != 1 {
		t.Fatalf("observed response headers count = %d, want 1 (provider only, not control)", len(observed))
	}
	if got := observed[0].Get("X-Goog-Quota-5h-Utilization"); got != "0.72" {
		t.Fatalf("observed X-Goog-Quota-5h-Utilization = %q, want 0.72", got)
	}
	if got := observed[0].Get("X-Goog-Quota-Plan"); got != "gemini-ultra" {
		t.Fatalf("observed X-Goog-Quota-Plan = %q, want gemini-ultra", got)
	}
}
