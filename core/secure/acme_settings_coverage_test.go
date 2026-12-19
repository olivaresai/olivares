// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestACMEProvidersAndUnavailableCoverage(t *testing.T) {
	t.Parallel()
	providers := ACMEProviders()
	if len(providers) == 0 {
		t.Fatal("ACMEProviders returned empty list")
	}
	if !slices.Contains(providers, "cloudflare") {
		t.Errorf("expected cloudflare in ACMEProviders, got %v", providers)
	}

	unavail := ACMEUnavailableProviders()
	if len(unavail) == 0 {
		t.Fatal("ACMEUnavailableProviders returned empty list")
	}
	origFirst := unavail[0].Sources[0]
	unavail[0].Sources[0] = "mutated"
	unavail2 := ACMEUnavailableProviders()
	if unavail2[0].Sources[0] != origFirst {
		t.Error("ACMEUnavailableProviders did not return a defensive copy of Sources")
	}
}

func TestACMESettingsValidationCoverage(t *testing.T) {
	t.Parallel()
	valid := ACMESettings{
		Provider:  "cloudflare",
		Email:     "ops@example.com",
		Directory: "https://acme-v02.api.letsencrypt.org/directory",
	}
	if msg := valid.Problem(); msg != "" {
		t.Errorf("valid settings Problem() = %q, want empty", msg)
	}
	if err := valid.Check(); err != nil {
		t.Errorf("valid settings Check() = %v, want nil", err)
	}

	// Empty directory is valid (defaults to Let's Encrypt).
	validNoDir := ACMESettings{Provider: "cloudflare", Email: "ops@example.com"}
	if err := validNoDir.Check(); err != nil {
		t.Errorf("valid settings without directory Check() = %v, want nil", err)
	}

	cases := []struct {
		name     string
		settings ACMESettings
		wantSub  string
	}{
		{
			name:     "unavailable provider",
			settings: ACMESettings{Provider: "manual", Email: "ops@example.com"},
			wantSub:  "manual is not available",
		},
		{
			name:     "unknown provider",
			settings: ACMESettings{Provider: "nonexistent-dns", Email: "ops@example.com"},
			wantSub:  "provider must be one of",
		},
		{
			name:     "invalid email",
			settings: ACMESettings{Provider: "cloudflare", Email: "not-an-email"},
			wantSub:  "email must be one address",
		},
		{
			name:     "display name email rejected",
			settings: ACMESettings{Provider: "cloudflare", Email: "Ops <ops@example.com>"},
			wantSub:  "email must be one address",
		},
		{
			name:     "http directory rejected",
			settings: ACMESettings{Provider: "cloudflare", Email: "ops@example.com", Directory: "http://acme.example.com/dir"},
			wantSub:  "directory must be the https URL",
		},
		{
			name:     "hostless https directory rejected",
			settings: ACMESettings{Provider: "cloudflare", Email: "ops@example.com", Directory: "https:///dir"},
			wantSub:  "directory must be the https URL",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			msg := tc.settings.Problem()
			if !strings.Contains(msg, tc.wantSub) {
				t.Errorf("Problem() = %q, want substring %q", msg, tc.wantSub)
			}
			if err := tc.settings.Check(); err == nil || err.Error() != msg {
				t.Errorf("Check() = %v, want error %q", err, msg)
			}
		})
	}
}

func TestACMECredentialNamespaceAndSettingsIOCoverage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Missing namespace with create=false returns zero ID, no error.
	id, err := ACMECredentialNamespace(dir, false)
	if err != nil || !id.IsZero() {
		t.Fatalf("ACMECredentialNamespace(create=false) = (%q, %v), want zero", id, err)
	}

	// create=true creates and persists an ID; subsequent reads return the same ID.
	created, err := ACMECredentialNamespace(dir, true)
	if err != nil || created.IsZero() {
		t.Fatalf("ACMECredentialNamespace(create=true) = (%q, %v)", created, err)
	}
	again, err := ACMECredentialNamespace(dir, false)
	if err != nil || again != created {
		t.Fatalf("ACMECredentialNamespace re-read = (%q, %v), want %q", again, err, created)
	}

	// Corrupt namespace file returns error.
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "acme-credential-namespace"), []byte("not-a-uuid"), 0o600); err != nil {
		t.Fatalf("write corrupt namespace: %v", err)
	}
	if _, err := ACMECredentialNamespace(badDir, false); err == nil {
		t.Error("corrupt ACME credential namespace should fail")
	}

	// Settings file IO: missing, write/read round-trip, remove, invalid JSON, invalid ref/slot.
	settingsPath := filepath.Join(dir, "acme.json")
	if _, found, err := ReadACMESettings(settingsPath); err != nil || found {
		t.Fatalf("ReadACMESettings missing = (found=%v, err=%v), want (false, nil)", found, err)
	}
	if err := RemoveACMESettings(settingsPath); err != nil {
		t.Fatalf("RemoveACMESettings missing: %v", err)
	}

	ns := model.NewID()
	gen := model.NewID()
	want := ACMESettings{
		Directory:      "https://acme.example.com/directory",
		Email:          "ops@example.com",
		Provider:       "cloudflare",
		Namespace:      ns,
		Generation:     gen,
		CredentialSlot: 1,
	}
	if err := WriteACMESettings(settingsPath, want); err != nil {
		t.Fatalf("WriteACMESettings: %v", err)
	}
	got, found, err := ReadACMESettings(settingsPath)
	if err != nil || !found || got != want {
		t.Fatalf("ReadACMESettings = (%+v, %v, %v), want (%+v, true, nil)", got, found, err, want)
	}
	if err := RemoveACMESettings(settingsPath); err != nil {
		t.Fatalf("RemoveACMESettings existing: %v", err)
	}
	if _, found, err := ReadACMESettings(settingsPath); err != nil || found {
		t.Fatalf("after remove ReadACMESettings = (found=%v, err=%v), want (false, nil)", found, err)
	}

	// Invalid JSON.
	if err := os.WriteFile(settingsPath, []byte("{bad"), 0o600); err != nil {
		t.Fatalf("write bad json: %v", err)
	}
	if _, _, err := ReadACMESettings(settingsPath); err == nil {
		t.Error("ReadACMESettings invalid JSON should fail")
	}

	// Invalid credential reference (Namespace set without valid Generation).
	if err := WriteACMESettings(settingsPath, ACMESettings{Provider: "cloudflare", Email: "ops@example.com", Namespace: ns}); err != nil {
		t.Fatalf("write partial ref: %v", err)
	}
	if _, _, err := ReadACMESettings(settingsPath); err == nil {
		t.Error("ReadACMESettings missing Generation should fail")
	}

	// Invalid credential slot.
	if err := WriteACMESettings(settingsPath, ACMESettings{Provider: "cloudflare", Email: "ops@example.com", Namespace: ns, Generation: gen, CredentialSlot: 2}); err != nil {
		t.Fatalf("write bad slot: %v", err)
	}
	if _, _, err := ReadACMESettings(settingsPath); err == nil {
		t.Error("ReadACMESettings slot=2 should fail")
	}
}
