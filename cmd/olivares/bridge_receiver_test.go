// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions"
)

func TestLoadBridgeConfigRequiresTenantAndName(t *testing.T) {
	dir := t.TempDir()

	missingTenant := filepath.Join(dir, "missing-tenant.json")
	if err := os.WriteFile(missingTenant, []byte(`{"providers":[{"name":"wh-1","provider":"webhook","signing_secret":"s"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_BRIDGE_CONFIG", missingTenant)
	if _, err := loadBridgeConfig(discardLog()); err == nil || !strings.Contains(err.Error(), "tenant") {
		t.Fatalf("missing tenant loadBridgeConfig = %v, want error naming tenant", err)
	}

	missingName := filepath.Join(dir, "missing-name.json")
	if err := os.WriteFile(missingName, []byte(`{"providers":[{"provider":"webhook","tenant":"t1","signing_secret":"s"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_BRIDGE_CONFIG", missingName)
	if _, err := loadBridgeConfig(discardLog()); err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("missing name loadBridgeConfig = %v, want error naming name", err)
	}
}

func TestBridgeReceiverRejectsAmbiguousAndUnknownProfiles(t *testing.T) {
	mod := sessions.New()
	handler, err := newBridgeReceiverHandler(bridgeConfig{
		Providers: []bridgeProviderSpec{
			{Name: "wh-a", Provider: "webhook", Tenant: "t-a", SigningSecret: "sec-a"},
			{Name: "wh-b", Provider: "webhook", Tenant: "t-b", SigningSecret: "sec-b"},
		},
	}, mod, discardLog())
	if err != nil {
		t.Fatalf("newBridgeReceiverHandler: %v", err)
	}

	// Missing X-Olivares-Bridge-Profile when multiple profiles exist for a provider -> 400.
	req := httptest.NewRequest(http.MethodPost, "/bridge/webhook/bridge-1", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ambiguous profile status = %d, want 400", rec.Code)
	}

	// Unknown X-Olivares-Bridge-Profile does NOT fall back to another profile -> 404.
	req = httptest.NewRequest(http.MethodPost, "/bridge/webhook/bridge-1", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("X-Olivares-Bridge-Profile", "wh-nonexistent")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown profile status = %d, want 404", rec.Code)
	}
}
