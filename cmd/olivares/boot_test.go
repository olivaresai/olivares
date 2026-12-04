// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

func TestBootWiresLogBrokerBuffer(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	resetBootProcessScope(t)
	eng, err := boot(ctx, bootConfig{
		DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: log,
	})
	if err != nil {
		t.Fatalf("boot the composition root: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	tok, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatalf("ensure setup token: %v", err)
	}
	h := eng.api.Handler()
	if code, _, raw := doDemoViewJSON(t, h, http.MethodPost, "/v1/setup", "", "", map[string]any{
		"token": tok, "email": "root@x.io", "password": "supersecret1",
	}); code != http.StatusCreated {
		t.Fatalf("setup = %d: %s", code, raw)
	}
	code, login, raw := doDemoViewJSON(t, h, http.MethodPost, "/v1/auth/login", "", "", map[string]any{
		"email": "root@x.io", "password": "supersecret1",
	})
	if code != http.StatusOK {
		t.Fatalf("login = %d: %s", code, raw)
	}
	admin, ok := login["token"].(string)
	if !ok || admin == "" {
		t.Fatalf("login returned no token: %s", raw)
	}

	eng.log.Info("log broker boot wire proof", "module", "boot-test")
	code, body, raw := doDemoViewJSON(t, h, http.MethodGet, "/v1/console/logs/buffer", admin, "", nil)
	if code != http.StatusOK {
		t.Fatalf("log buffer = %d, want 200: %s", code, raw)
	}
	items, ok := body["items"].([]any)
	if !ok {
		t.Fatalf("log buffer items have unexpected shape: %s", raw)
	}
	total, ok := body["total"].(float64)
	if !ok || int(total) != len(items) {
		t.Fatalf("log buffer total=%v items=%d: %s", body["total"], len(items), raw)
	}
	for _, item := range items {
		entry, _ := item.(map[string]any)
		if entry["message"] == "log broker boot wire proof" && entry["module"] == "boot-test" {
			return
		}
	}
	t.Fatalf("log buffer did not capture the boot logger entry: %s", raw)
}

// TestCompositionRootBootsAndWiresModules boots the REAL engine (in-memory store) and
// proves the Fase C composition root works end-to-end:
//   - boot() succeeds ⇒ all 19 modules registered their schema (a bad descriptor would
//     fail engine.Open) and mounted their routes (api.New validates/rejects a bad or
//     duplicate namespace), and the governance ABAC evaluator wired into the authorizer.
//   - every module's routes are reachable through the real auth/tenant chain.
//   - the XII↔XVII adapter wired in sandbox_enterprise.go (sandbox.Scorer → evals.ScoreOutputs)
//     scores a real sandbox run in the licensed build — the production form of the
//     integration, not the test stub.
func TestCompositionRootBootsAndWiresModules(t *testing.T) {
	prepareCompliancePacksTestEntitlement(t)
	ctx := context.Background()
	resetBootProcessScope(t)
	eng, err := boot(ctx, bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test"})
	if err != nil {
		t.Fatalf("boot the composition root: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	// The compliance routes below are Business Compliance Packs in the Business
	// composition; the fixture entitles the estate there with a synthetic license
	// (it replaces the one boot bound) and is a no-op here. The refusal itself is
	// pinned by the Business authorizer tests, not by this route-reachability test.
	prepareCompliancePacksTestEntitlement(t)
	h := eng.api.Handler()

	do := func(method, path, token string, body any, tenant string) (int, map[string]any, string) {
		t.Helper()
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.RemoteAddr = "10.0.0.1:1234"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if tenant != "" {
			req.Header.Set("X-Olivares-Tenant", tenant)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m, rec.Body.String()
	}

	// First-boot setup → login → org (owner has every module permission tier).
	tok, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	if code, _, raw := do("POST", "/v1/setup", "", map[string]any{"token": tok, "email": "root@x.io", "password": "supersecret1"}, ""); code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	code, body, raw := do("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, "")
	if code != http.StatusOK {
		t.Fatalf("login = %d %s", code, raw)
	}
	admin := body["token"].(string)
	tenant := createOrganizationFixture(t, eng.store, "acme", "acme").TenantID.String()

	// boot() succeeding already proves all 19 modules registered their schema and
	// mounted their namespaces (engine.Open / api.New reject a bad descriptor or
	// namespace). Here we additionally confirm the verified routes are reachable
	// through the real auth+tenant chain (200, not 404) — the modules plus the
	// Health/notify modules to prove the chain end-to-end.
	// A Community binary does not carry evals, health, notify and the sandbox; it reaches the
	// stored sessions' live read-model instead.
	reachable := []string{"/v1/m/sessions/live"}
	if carriesWithheldModules() {
		reachable = append(reachable,
			"/v1/m/evals/suites", "/v1/m/evals/runs", "/v1/m/evals/scorecards",
			"/v1/m/sandbox/scenarios", "/v1/m/sandbox/runs", "/v1/m/sandbox/comparisons",
			"/v1/m/health/status", "/v1/m/health/dependencies", "/v1/m/health/incidents",
			"/v1/m/notify/routes", "/v1/m/notify/destinations", "/v1/m/notify/deliveries")
	}
	for _, p := range reachable {
		if code, _, raw := do("GET", p, admin, nil, tenant); code != http.StatusOK {
			t.Errorf("GET %s = %d (%s): not mounted/reachable through the composition root", p, code, raw)
		}
	}
	// The red-team and compliance views are Business features: mounted in every
	// edition, and Community answers them 501 through the same chain.
	for _, p := range []string{
		"/v1/m/redteam/catalog", "/v1/m/compliance/frameworks", "/v1/m/compliance/capabilities",
	} {
		want := http.StatusOK
		if thisEdition.name == "community" {
			want = http.StatusNotImplemented
		}
		if code, _, raw := do("GET", p, admin, nil, tenant); code != want {
			t.Errorf("GET %s = %d (%s), want %d in the %s edition", p, code, raw, want, thisEdition.name)
		}
	}

	// Control: an unknown namespace is NOT mounted (404) — mounting is selective.
	if code, _, _ := do("GET", "/v1/m/doesnotexist/x", admin, nil, tenant); code != http.StatusNotFound {
		t.Errorf("unknown namespace = %d, want 404", code)
	}

	// XII↔XVII through the PRODUCTION adapter (sandbox_enterprise.go): a sandbox scenario
	// scored by the real evals module. Step keys match the eval case keys. A Community
	// binary does not carry the sandbox.
	if !carriesWithheldModules() {
		return
	}
	code, body, raw = do("POST", "/v1/m/evals/suites", admin, map[string]any{
		"name": "greet", "subject_kind": "sandbox_run", "scorer": "exact",
	}, tenant)
	if code != http.StatusCreated {
		t.Fatalf("create suite = %d %s", code, raw)
	}
	suiteID := body["id"].(string)
	if c, _, r := do("POST", "/v1/m/evals/suites/"+suiteID+"/cases", admin,
		map[string]any{"case_key": "c1", "input": "n/a", "expected": "hello"}, tenant); c != http.StatusCreated {
		t.Fatalf("add case = %d %s", c, r)
	}
	code, body, raw = do("POST", "/v1/m/sandbox/scenarios", admin, map[string]any{
		"name": "greet-scn", "subject_kind": "agent",
		"steps": []map[string]any{{"key": "c1", "input": "r1"}},
		"mocks": []map[string]any{{"resource": "r1", "response": "hello"}},
	}, tenant)
	if code != http.StatusCreated {
		t.Fatalf("create scenario = %d %s", code, raw)
	}
	scnID := body["id"].(string)
	code, body, raw = do("POST", "/v1/m/sandbox/scenarios/"+scnID+"/run", admin, map[string]any{"suite_ref": suiteID}, tenant)
	if code != http.StatusCreated {
		t.Fatalf("run scenario = %d %s", code, raw)
	}
	if body["score"] != float64(1) || body["passed"] != true {
		t.Fatalf("composition-wired evals scoring failed: score=%v passed=%v (%s)", body["score"], body["passed"], raw)
	}
}

// TestInitialisedDataDirBootsTwiceInOneProcess pins the order independence the
// shared seed helper gives the sources and read-only command tests: on the
// Business composition a second boot in one process is refused unless the helper
// returns the process-scoped state first, so this goes red there the moment
// that reset is dropped. In Community it is a plain second seed.
func TestInitialisedDataDirBootsTwiceInOneProcess(t *testing.T) {
	first := initialisedDataDir(t)
	second := initialisedDataDir(t)
	if first == second {
		t.Fatalf("two seeds returned the same data directory %s", first)
	}
}

// bootConfigOn is the composition root's configuration for the store cfg names.
func bootConfigOn(t *testing.T, cfg store.Config, log *slog.Logger) bootConfig {
	t.Helper()
	return bootConfig{
		DataDir: t.TempDir(), Engine: string(cfg.Engine), DSN: cfg.DSN, AdminDSN: cfg.AdminDSN,
		OwnerDSN: cfg.OwnerDSN, Version: "test", Logger: log,
	}
}
