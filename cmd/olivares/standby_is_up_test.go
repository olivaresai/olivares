// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A server that stands by answers /readyz with 503, so that a load balancer sends nobody to it, and
// nothing is wrong with it. `olivares doctor` failed on it, and a switch to the licensed package waited
// 15 minutes there and ended as failed.
func TestAServerThatStandsByIsHealthyAndHasStarted(t *testing.T) {
	const standsBy, storeDown = `{"status":"standby","store":"up","leader":false}`, `{"status":"unavailable","store":"down"}`
	probe := func(body string) doctorCheck {
		deps := doctorDeps{httpGet: func(context.Context, string, string, time.Duration) (int, []byte, error) {
			return http.StatusServiceUnavailable, []byte(body), nil
		}}
		return doctorProbe(t.Context(), deps, doctorOptions{server: "https://engine.test", timeout: time.Second}, "", "/readyz", true)
	}
	if c := probe(standsBy); c.Status != "pass" || !strings.Contains(c.Detail, "stands by") {
		t.Errorf("doctor on a server that stands by: %+v", c)
	}
	if c := probe(storeDown); c.Status != "fail" {
		t.Errorf("doctor on a server whose store is down: %+v", c)
	}
	store := func(status, ready string) doctorCheck {
		deps := doctorDeps{httpGet: func(_ context.Context, url, _ string, _ time.Duration) (int, []byte, error) {
			if strings.HasSuffix(url, "/readyz") {
				return http.StatusServiceUnavailable, []byte(ready), nil
			}
			return http.StatusOK, []byte(`{"components":[{"name":"store","status":"` + status + `"}]}`), nil
		}}
		c, _ := doctorStoreCheck(t.Context(), deps, doctorOptions{server: "https://engine.test", timeout: time.Second}, "", true)
		return c
	}
	if c := store("degraded", standsBy); c.Status != "pass" || !strings.Contains(c.Detail, "stands by") {
		t.Errorf("doctor on the store of a server that stands by: %+v", c)
	}
	for status, ready := range map[string]string{"outage": storeDown, "degraded": storeDown} {
		if c := store(status, ready); c.Status != "fail" {
			t.Errorf("doctor on a store that is %s: %+v", status, c)
		}
	}

	var body atomic.Value
	body.Store(storeDown)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	defer server.Close()
	config := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(cliConfigOverrideEnv, config)
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Setenv("OLIVARES_DATA_DIR", t.TempDir())
	if err := writeCLIConfig(config, cliConfig{CurrentContext: "local", Contexts: []cliContext{{
		Name: "local", Server: server.URL, Token: "t",
	}}}); err != nil {
		t.Fatal(err)
	}
	wait := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		return waitEngineReady(ctx, t.TempDir())
	}
	if err := wait(); err == nil {
		t.Error("the switch took a server whose store is down for one that has started")
	}
	body.Store(standsBy)
	if err := wait(); err != nil {
		t.Errorf("the switch waits for a server that stands by: %v", err)
	}
}
