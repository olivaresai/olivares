// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

func clearSigningKeyEnvVars(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		envAuditKey, envAuditKeyFile, envAuditWrapped,
		envCatalogKey, envCatalogKeyFile, envCatalogWrapped,
		envPolicyKey, envPolicyKeyFile, envPolicyWrapped,
	} {
		t.Setenv(k, "")
	}
}

func generateEd25519KeyForTest(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	return pub, priv
}

func TestDRAuditKeyHelpersCoverage(t *testing.T) {
	t.Run("auditKeySource respects precedence order", func(t *testing.T) {
		cases := []struct {
			name string
			env  map[string]string
			want string
		}{
			{
				name: "none configured",
				env:  nil,
				want: "",
			},
			{
				name: "file only",
				env:  map[string]string{envAuditKeyFile: "/etc/olivares/audit.key"},
				want: envAuditKeyFile,
			},
			{
				name: "inline beats file",
				env: map[string]string{
					envAuditKey:     "inline-key",
					envAuditKeyFile: "/etc/olivares/audit.key",
				},
				want: envAuditKey,
			},
			{
				name: "wrapped beats inline and file",
				env: map[string]string{
					envAuditWrapped: "/etc/olivares/audit.enc",
					envAuditKey:     "inline-key",
					envAuditKeyFile: "/etc/olivares/audit.key",
				},
				want: envAuditWrapped,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				clearSigningKeyEnvVars(t)
				for k, v := range tc.env {
					t.Setenv(k, v)
				}
				if got := auditKeySource(); got != tc.want {
					t.Fatalf("auditKeySource() = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("externallyHeldSigningKeys tracks audit, catalog, and policy custody", func(t *testing.T) {
		dir := t.TempDir()
		existingCatalogFile := filepath.Join(dir, "catalog.key")
		if err := os.WriteFile(existingCatalogFile, []byte("placeholder"), 0o600); err != nil {
			t.Fatalf("write catalog key file: %v", err)
		}
		missingPolicyFile := filepath.Join(dir, "missing-policy.key")

		cases := []struct {
			name        string
			env         map[string]string
			wantAudit   bool
			wantCatalog bool
			wantPolicy  bool
		}{
			{
				name: "nothing external",
				env:  nil,
			},
			{
				name:        "audit inline and existing catalog file",
				env:         map[string]string{envAuditKey: "val", envCatalogKeyFile: existingCatalogFile},
				wantAudit:   true,
				wantCatalog: true,
			},
			{
				name:       "missing policy file is ignored",
				env:        map[string]string{envPolicyKeyFile: missingPolicyFile},
				wantPolicy: false,
			},
			{
				name:       "policy wrapped counts",
				env:        map[string]string{envPolicyWrapped: "/tmp/policy.enc"},
				wantPolicy: true,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				clearSigningKeyEnvVars(t)
				for k, v := range tc.env {
					t.Setenv(k, v)
				}
				got := externallyHeldSigningKeys()
				if got[dr.LedgerKeyFile] != tc.wantAudit {
					t.Errorf("held[%s] = %v, want %v", dr.LedgerKeyFile, got[dr.LedgerKeyFile], tc.wantAudit)
				}
				if got["catalog-signing.key"] != tc.wantCatalog {
					t.Errorf("held[catalog-signing.key] = %v, want %v", got["catalog-signing.key"], tc.wantCatalog)
				}
				if got["policy-signing.key"] != tc.wantPolicy {
					t.Errorf("held[policy-signing.key] = %v, want %v", got["policy-signing.key"], tc.wantPolicy)
				}
			})
		}
	})

	t.Run("operatorAuditKeyNote emits note only for uncarried operator key", func(t *testing.T) {
		clearSigningKeyEnvVars(t)
		t.Setenv(envAuditKeyFile, "/etc/olivares/audit-signing.key")

		cases := []struct {
			name     string
			manifest dr.Manifest
			wantSub  string
		}{
			{
				name:     "no audit key",
				manifest: dr.Manifest{},
				wantSub:  "",
			},
			{
				name: "carried audit key returns empty",
				manifest: dr.Manifest{
					Keys: []dr.KeyRef{{Name: dr.LedgerKeyFile, Role: dr.RoleAudit, PubSHA256: "abc123"}},
				},
				wantSub: "",
			},
			{
				name: "operator-held audit key returns note",
				manifest: dr.Manifest{
					OperatorKeys: []dr.KeyRef{{Name: dr.LedgerKeyFile, Role: dr.RoleAudit, PubSHA256: "deadbeef"}},
				},
				wantSub: "sha256 deadbeef",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := operatorAuditKeyNote(&tc.manifest)
				if tc.wantSub == "" {
					if got != "" {
						t.Fatalf("expected empty note, got %q", got)
					}
					return
				}
				if !strings.Contains(got, tc.wantSub) || !strings.Contains(got, envAuditKeyFile) {
					t.Fatalf("unexpected note %q, want substring %q and %q", got, tc.wantSub, envAuditKeyFile)
				}
			})
		}
	})

	t.Run("checkRestoreAuditKey enforces operator and carried key agreement", func(t *testing.T) {
		pubA, privA := generateEd25519KeyForTest(t)
		_, privB := generateEd25519KeyForTest(t)
		fpA := dr.PubFingerprint(pubA)
		keyAB64 := base64.StdEncoding.EncodeToString(privA)
		keyBB64 := base64.StdEncoding.EncodeToString(privB)

		cases := []struct {
			name     string
			manifest dr.Manifest
			envKey   string
			wantErr  string
		}{
			{
				name:     "no audit key in manifest allows restore",
				manifest: dr.Manifest{},
			},
			{
				name: "carried key without external custody allows restore",
				manifest: dr.Manifest{
					Keys: []dr.KeyRef{{Name: dr.LedgerKeyFile, Role: dr.RoleAudit, PubSHA256: fpA}},
				},
			},
			{
				name: "operator key missing from env refuses restore",
				manifest: dr.Manifest{
					OperatorKeys: []dr.KeyRef{{Name: dr.LedgerKeyFile, Role: dr.RoleAudit, PubSHA256: fpA}},
				},
				wantErr: "bundle does not carry it",
			},
			{
				name: "operator key matching env allows restore",
				manifest: dr.Manifest{
					OperatorKeys: []dr.KeyRef{{Name: dr.LedgerKeyFile, Role: dr.RoleAudit, PubSHA256: fpA}},
				},
				envKey: keyAB64,
			},
			{
				name: "operator key mismatched with env refuses restore",
				manifest: dr.Manifest{
					OperatorKeys: []dr.KeyRef{{Name: dr.LedgerKeyFile, Role: dr.RoleAudit, PubSHA256: fpA}},
				},
				envKey:  keyBB64,
				wantErr: "gives this command another",
			},
			{
				name: "carried key shadowed by mismatched env refuses restore",
				manifest: dr.Manifest{
					Keys: []dr.KeyRef{{Name: dr.LedgerKeyFile, Role: dr.RoleAudit, PubSHA256: fpA}},
				},
				envKey:  keyBB64,
				wantErr: "this backup carries its audit key",
			},
			{
				name: "malformed env key refuses restore",
				manifest: dr.Manifest{
					OperatorKeys: []dr.KeyRef{{Name: dr.LedgerKeyFile, Role: dr.RoleAudit, PubSHA256: fpA}},
				},
				envKey:  "not-valid-base64!!!",
				wantErr: "cannot be loaded",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				clearSigningKeyEnvVars(t)
				if tc.envKey != "" {
					t.Setenv(envAuditKey, tc.envKey)
				}
				err := checkRestoreAuditKey(&tc.manifest)
				if tc.wantErr == "" {
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					return
				}
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
				}
			})
		}
	})
}
