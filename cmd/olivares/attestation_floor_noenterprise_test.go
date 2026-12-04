// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// The proof of origin of the running binary is in every edition and part of the floor
// (an internal design note (not shipped) V9); the rest of observability is Engineer's (V12). So the Community
// build serves the one read at its published address, under the permission the licensed
// build asks, from code the Community export carries, never from the observability module
// the export withholds. On the exported tree that module's folder is absent; the read must
// still answer with its measured facts. The other routes of the namespace keep the edition
// refusal (edition_engineer_rows_noenterprise_test.go), and the console page this read
// feeds opens on a new installation, so server-info lists the namespace as running.
func TestCommunityServesTheProofOfOriginWithoutTheObservabilityModule(t *testing.T) {
	const path = "/v1/m/observability/attestation"
	const observabilityPackage = "github.com/olivaresai/olivares/modules/observability"
	saved := thisEdition.routeGate
	thisEdition.routeGate = editionPortsForBuild().routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	if thisEdition.routeGate == nil {
		t.Fatal("the Community build has no route gate")
	}
	dir := t.TempDir()
	if err := saveNodeModuleSelection(dir, standardModuleSelection(), time.Now()); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(t.Context(), bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "floor.db"), DataDir: dir,
		Version: version, Logger: discardLog(), ServeMode: true, ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(t.Context(), "floor@example.invalid", "floor-fixture-1234"); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(t.Context(), "floor@example.invalid", "floor-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, h: eng.api.Handler(), st: eng.store, adminToken: token,
		tenantA: createOrganizationFixture(t, eng.store, "Floor", "floor").TenantID.String()}

	// The code that serves the namespace is not the withheld module.
	var served []string
	for _, m := range eng.editionModules {
		if m.APINamespace() != "observability" {
			continue
		}
		typ := reflect.TypeOf(m)
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		served = append(served, typ.PkgPath())
		if !slices.Contains(m.Permissions(), auth.Permission("observability:attestation:read")) {
			t.Errorf("the module serving the observability namespace does not declare observability:attestation:read: %v", m.Permissions())
		}
	}
	if len(served) != 1 {
		t.Fatalf("modules serving the observability namespace = %v, want exactly one", served)
	}
	if served[0] == observabilityPackage {
		t.Errorf("the Community build serves the proof of origin from %s, which the Community export withholds (ci/edition-paths.tsv V12)", served[0])
	}
	if exportedTree() {
		if _, err := os.Stat(filepath.Join("..", "..", "modules", "observability")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the Community export carries modules/observability (stat: %v); nothing of observability but the proof of origin ships", err)
		}
	}

	// Served at its address, with the measured facts of this binary.
	code, raw := h.req(http.MethodGet, path, token, h.tenantA, nil)
	if code != http.StatusOK {
		t.Fatalf("GET %s in Community = %d %s, want 200", path, code, raw)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("attestation body: %v: %s", err, raw)
	}
	b, _ := body["binary"].(map[string]any)
	if b["status"] != "measured" || b["version"] != version || b["os"] != runtime.GOOS || b["arch"] != runtime.GOARCH || b["go_version"] == "" {
		t.Errorf("binary block = %v, want measured facts of this process (version %q, %s/%s)", b, version, runtime.GOOS, runtime.GOARCH)
	}
	if b["self_sha256"] == nil && b["self_hash_note"] == nil {
		t.Errorf("binary block carries neither self_sha256 nor self_hash_note: %v", b)
	}
	if r, _ := body["release"].(map[string]any); r["signature_status"] != "not_verified" || r["status"] == nil {
		t.Errorf("release block = %v, want a measured status and signature_status not_verified", r)
	} else if p, _ := r["provenance"].(map[string]any); p["kind"] != "self_declared" {
		t.Errorf("release provenance = %v, want self_declared", r["provenance"])
	}
	if p, _ := body["pipeline"].(map[string]any); p["status"] != "declared" || body["captured_at"] == nil || body["captured_at"] == "" {
		t.Errorf("pipeline = %v captured_at = %v, want declared and a capture time", p, body["captured_at"])
	}

	// The licensed build's permission: an administrator's read (core/auth adminReadPerms),
	// refused to a viewer as a permission, never as an edition.
	member := func(email, role string) string {
		t.Helper()
		if code, raw := h.req(http.MethodPost, "/v1/users", token, "", map[string]any{
			"email": email, "password": "floor-member-1234", "tenant": h.tenantA, "role": role,
		}); code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", role, code, raw)
		}
		var login struct{ Token string }
		if code := h.reqInto(http.MethodPost, "/v1/auth/login", "", "", map[string]any{
			"email": email, "password": "floor-member-1234",
		}, &login); code != http.StatusOK || login.Token == "" {
			t.Fatalf("%s login = %d", role, code)
		}
		return login.Token
	}
	if code, raw := h.req(http.MethodGet, path, "", h.tenantA, nil); code != http.StatusUnauthorized {
		t.Errorf("unauthenticated GET %s = %d %s, want 401", path, code, raw)
	}
	code, raw = h.req(http.MethodGet, path, member("viewer@floor.invalid", "viewer"), h.tenantA, nil)
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code == "edition_required" {
		t.Errorf("viewer GET %s = %d %s, want 403 refused by permission, not by edition", path, code, raw)
	}
	if code, raw := h.req(http.MethodGet, path, member("admin@floor.invalid", "admin"), h.tenantA, nil); code != http.StatusOK {
		t.Errorf("administrator GET %s = %d %s, want 200", path, code, raw)
	}

	// The console page this read feeds opens while its namespace runs: a new installation
	// runs it, so server-info does not list it as off.
	var info struct {
		Off []string `json:"modules_not_enabled"`
	}
	if code := h.reqInto(http.MethodGet, "/v1/server-info", "", "", nil, &info); code != http.StatusOK {
		t.Fatalf("server-info = %d", code)
	}
	if slices.Contains(info.Off, "observability") {
		t.Errorf("server-info modules_not_enabled = %v: the proof of origin's namespace is off on a new installation", info.Off)
	}
}
