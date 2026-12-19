// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func TestFederationSealerCoverage(t *testing.T) {
	keyA := bytes.Repeat([]byte{0x11}, 32)
	keyB := bytes.Repeat([]byte{0x22}, 32)
	keyAB64 := base64.StdEncoding.EncodeToString(keyA)
	keyBB64 := base64.StdEncoding.EncodeToString(keyB)

	t.Run("newFederationSealer validates env key and mints data-dir key", func(t *testing.T) {
		cases := []struct {
			name    string
			envVal  string
			wantErr string
		}{
			{
				name:   "valid 32-byte base64 env key",
				envVal: keyAB64,
			},
			{
				name:    "invalid base64 env key fails closed",
				envVal:  "%%%not-base64%%%",
				wantErr: "must be 32 base64-encoded bytes",
			},
			{
				name:    "wrong length env key fails closed",
				envVal:  base64.StdEncoding.EncodeToString([]byte("too-short")),
				wantErr: "must be 32 base64-encoded bytes",
			},
			{
				name:   "unset env mints and persists key file in data dir",
				envVal: "",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				sealer, err := newFederationSealer(dir, func(k string) string {
					if k == federationSecretKeyEnv {
						return tc.envVal
					}
					return ""
				})
				if tc.wantErr != "" {
					if err == nil {
						t.Fatalf("expected error containing %q, got nil", tc.wantErr)
					}
					if !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("newFederationSealer: %v", err)
				}
				if sealer == nil {
					t.Fatal("expected non-nil sealer")
				}
				if tc.envVal == "" {
					keyPath := filepath.Join(dir, federationSecretKeyFile)
					info, statErr := os.Stat(keyPath)
					if statErr != nil {
						t.Fatalf("expected minted key file at %s: %v", keyPath, statErr)
					}
					if info.Mode().Perm() != 0o600 {
						t.Fatalf("key file mode = %o, want 0600", info.Mode().Perm())
					}
				}
			})
		}
	})

	t.Run("Seal, Open, and Fingerprint enforce scope binding and ciphertext checks", func(t *testing.T) {
		ctx := context.Background()
		sealerA, err := newFederationSealer(t.TempDir(), func(k string) string {
			if k == federationSecretKeyEnv {
				return keyAB64
			}
			return ""
		})
		if err != nil {
			t.Fatalf("newFederationSealer A: %v", err)
		}
		sealerB, err := newFederationSealer(t.TempDir(), func(k string) string {
			if k == federationSecretKeyEnv {
				return keyBB64
			}
			return ""
		})
		if err != nil {
			t.Fatalf("newFederationSealer B: %v", err)
		}

		scope1 := model.NewTenantID()
		scope2 := model.NewTenantID()
		plaintext := []byte("oidc-client-secret-value")

		sealed, err := sealerA.Seal(ctx, scope1, plaintext)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		if !strings.HasPrefix(sealed, federationSealPrefix) {
			t.Fatalf("sealed %q missing prefix %q", sealed, federationSealPrefix)
		}

		got, err := sealerA.Open(ctx, scope1, sealed)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if !bytes.Equal(got, plaintext) {
			t.Fatalf("Open returned %q, want %q", got, plaintext)
		}

		errCases := []struct {
			name    string
			sealer  auth.FederationSealer
			scope   model.TenantID
			sealed  string
			wantErr string
		}{
			{
				name:    "unknown version prefix",
				sealer:  sealerA,
				scope:   scope1,
				sealed:  "v2:AAAA",
				wantErr: "unknown sealed-secret version",
			},
			{
				name:    "invalid base64 payload",
				sealer:  sealerA,
				scope:   scope1,
				sealed:  federationSealPrefix + "%%%bad%%%",
				wantErr: "malformed sealed secret",
			},
			{
				name:    "truncated payload shorter than nonce",
				sealer:  sealerA,
				scope:   scope1,
				sealed:  federationSealPrefix + base64.StdEncoding.EncodeToString([]byte("short")),
				wantErr: "malformed sealed secret",
			},
			{
				name:    "wrong scope rejected by AAD",
				sealer:  sealerA,
				scope:   scope2,
				sealed:  sealed,
				wantErr: "wrong key or scope",
			},
			{
				name:    "wrong key rejected",
				sealer:  sealerB,
				scope:   scope1,
				sealed:  sealed,
				wantErr: "wrong key or scope",
			},
		}
		for _, tc := range errCases {
			t.Run(tc.name, func(t *testing.T) {
				_, openErr := tc.sealer.Open(ctx, tc.scope, tc.sealed)
				if openErr == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(openErr.Error(), tc.wantErr) {
					t.Fatalf("error %q does not contain %q", openErr.Error(), tc.wantErr)
				}
			})
		}

		fpA, ok := sealerA.(auth.SecretFingerprinter)
		if !ok {
			t.Fatal("sealerA does not implement auth.SecretFingerprinter")
		}
		fpB, ok := sealerB.(auth.SecretFingerprinter)
		if !ok {
			t.Fatal("sealerB does not implement auth.SecretFingerprinter")
		}
		d1 := fpA.Fingerprint(scope1, "oidc_client_secret", plaintext)
		d2 := fpA.Fingerprint(scope1, "oidc_client_secret", plaintext)
		dOtherScope := fpA.Fingerprint(scope2, "oidc_client_secret", plaintext)
		dOtherKey := fpB.Fingerprint(scope1, "oidc_client_secret", plaintext)
		if d1 == "" || d1 != d2 {
			t.Fatalf("Fingerprint not deterministic: %q vs %q", d1, d2)
		}
		if d1 == dOtherScope {
			t.Error("expected distinct fingerprints across scopes")
		}
		if d1 == dOtherKey {
			t.Error("expected distinct fingerprints across keys")
		}
	})
}
