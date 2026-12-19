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

	"github.com/olivaresai/olivares/core/model"
)

func TestNewEventingSealerCoverage(t *testing.T) {
	validKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	shortKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 16))

	cases := []struct {
		name       string
		envKey     string
		wantErrSub string
	}{
		{
			name:   "valid 32-byte base64 key from env",
			envKey: validKey,
		},
		{
			name:       "invalid base64 key in env fails closed",
			envKey:     "!!!not-base64!!!",
			wantErrSub: "32 base64-encoded bytes",
		},
		{
			name:       "short 16-byte key in env fails closed",
			envKey:     shortKey,
			wantErrSub: "32 base64-encoded bytes",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(k string) string {
				if k == eventingSecretKeyEnv {
					return tc.envKey
				}
				return ""
			}
			sealer, err := newEventingSealer(t.TempDir(), getenv)
			if tc.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("newEventingSealer() err = %v, want substring %q", err, tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("newEventingSealer() unexpected err = %v", err)
			}
			if sealer == nil {
				t.Fatal("newEventingSealer() returned nil sealer")
			}
		})
	}

	t.Run("unset env mints and reloads key file in dataDir", func(t *testing.T) {
		dir := t.TempDir()
		emptyEnv := func(string) string { return "" }

		s1, err := newEventingSealer(dir, emptyEnv)
		if err != nil {
			t.Fatalf("first newEventingSealer() err = %v", err)
		}
		keyPath := filepath.Join(dir, eventingSecretKeyFile)
		info, err := os.Stat(keyPath)
		if err != nil {
			t.Fatalf("key file not created: %v", err)
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Fatalf("key file mode = %o, want owner-only", perm)
		}

		s2, err := newEventingSealer(dir, emptyEnv)
		if err != nil {
			t.Fatalf("second newEventingSealer() err = %v", err)
		}

		tenant := model.TenantID("tenant-reload")
		sealed, err := s1.Seal(context.Background(), tenant, []byte("webhook-secret"))
		if err != nil {
			t.Fatalf("Seal() err = %v", err)
		}
		opened, err := s2.Open(context.Background(), tenant, sealed)
		if err != nil {
			t.Fatalf("Open() with reloaded sealer err = %v", err)
		}
		if string(opened) != "webhook-secret" {
			t.Fatalf("Open() = %q, want %q", string(opened), "webhook-secret")
		}
	})

	t.Run("over-permissive key file fails closed", func(t *testing.T) {
		dir := t.TempDir()
		keyPath := filepath.Join(dir, eventingSecretKeyFile)
		if err := os.WriteFile(keyPath, []byte(validKey+"\n"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if err := os.Chmod(keyPath, 0o644); err != nil {
			t.Fatalf("Chmod: %v", err)
		}
		_, err := newEventingSealer(dir, func(string) string { return "" })
		if err == nil || !strings.Contains(err.Error(), "group/world accessible") {
			t.Fatalf("newEventingSealer() err = %v, want group/world accessible error", err)
		}
	})
}

func TestEventingSealerSealOpenCoverage(t *testing.T) {
	ctx := context.Background()
	tenantA := model.TenantID("tenant-a")
	tenantB := model.TenantID("tenant-b")

	makeSealer := func(fill byte) *eventingSealer {
		t.Helper()
		key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, 32))
		s, err := newEventingSealer(t.TempDir(), func(k string) string {
			if k == eventingSecretKeyEnv {
				return key
			}
			return ""
		})
		if err != nil {
			t.Fatalf("newEventingSealer: %v", err)
		}
		return s
	}

	sealerA := makeSealer(0x11)
	sealerOtherKey := makeSealer(0x22)

	roundtripCases := []struct {
		name      string
		plaintext []byte
	}{
		{name: "empty plaintext", plaintext: []byte{}},
		{name: "ascii secret", plaintext: []byte("whsec_example_signing_secret")},
		{name: "binary payload", plaintext: []byte{0x00, 0xff, 0x01, 0xfe, 0x7f, 0x80}},
	}
	for _, tc := range roundtripCases {
		t.Run("roundtrip/"+tc.name, func(t *testing.T) {
			sealed, err := sealerA.Seal(ctx, tenantA, tc.plaintext)
			if err != nil {
				t.Fatalf("Seal() err = %v", err)
			}
			if !strings.HasPrefix(sealed, eventingSealPrefix) {
				t.Fatalf("Seal() = %q, want prefix %q", sealed, eventingSealPrefix)
			}
			got, err := sealerA.Open(ctx, tenantA, sealed)
			if err != nil {
				t.Fatalf("Open() err = %v", err)
			}
			if !bytes.Equal(got, tc.plaintext) {
				t.Fatalf("Open() = %x, want %x", got, tc.plaintext)
			}
		})
	}

	t.Run("distinct nonces per seal", func(t *testing.T) {
		c1, err := sealerA.Seal(ctx, tenantA, []byte("same-secret"))
		if err != nil {
			t.Fatalf("first Seal() err = %v", err)
		}
		c2, err := sealerA.Seal(ctx, tenantA, []byte("same-secret"))
		if err != nil {
			t.Fatalf("second Seal() err = %v", err)
		}
		if c1 == c2 {
			t.Fatal("two Seal() calls produced identical ciphertext")
		}
	})

	validSealed, err := sealerA.Seal(ctx, tenantA, []byte("tenant-bound-secret"))
	if err != nil {
		t.Fatalf("Seal(): %v", err)
	}
	rawBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(validSealed, eventingSealPrefix))
	if err != nil {
		t.Fatalf("DecodeString: %v", err)
	}
	tampered := append([]byte(nil), rawBytes...)
	tampered[len(tampered)-1] ^= 0xff
	tamperedSealed := eventingSealPrefix + base64.StdEncoding.EncodeToString(tampered)

	errorCases := []struct {
		name       string
		sealer     *eventingSealer
		tenant     model.TenantID
		sealed     string
		wantErrSub string
	}{
		{
			name:       "wrong tenant AAD fails",
			sealer:     sealerA,
			tenant:     tenantB,
			sealed:     validSealed,
			wantErrSub: "wrong key or tenant",
		},
		{
			name:       "wrong key fails",
			sealer:     sealerOtherKey,
			tenant:     tenantA,
			sealed:     validSealed,
			wantErrSub: "wrong key or tenant",
		},
		{
			name:       "unknown version prefix fails",
			sealer:     sealerA,
			tenant:     tenantA,
			sealed:     "v2:AAAA",
			wantErrSub: "unknown sealed-secret version",
		},
		{
			name:       "missing version prefix fails",
			sealer:     sealerA,
			tenant:     tenantA,
			sealed:     "AAAA",
			wantErrSub: "unknown sealed-secret version",
		},
		{
			name:       "invalid base64 fails",
			sealer:     sealerA,
			tenant:     tenantA,
			sealed:     eventingSealPrefix + "%%%bad%%%",
			wantErrSub: "malformed sealed secret",
		},
		{
			name:       "truncated payload shorter than nonce fails",
			sealer:     sealerA,
			tenant:     tenantA,
			sealed:     eventingSealPrefix + base64.StdEncoding.EncodeToString([]byte{1, 2, 3}),
			wantErrSub: "malformed sealed secret",
		},
		{
			name:       "tampered ciphertext fails",
			sealer:     sealerA,
			tenant:     tenantA,
			sealed:     tamperedSealed,
			wantErrSub: "wrong key or tenant",
		},
	}

	for _, tc := range errorCases {
		t.Run("error/"+tc.name, func(t *testing.T) {
			_, err := tc.sealer.Open(ctx, tc.tenant, tc.sealed)
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("Open() err = %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}
