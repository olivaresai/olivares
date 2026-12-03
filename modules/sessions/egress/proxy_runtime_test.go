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
