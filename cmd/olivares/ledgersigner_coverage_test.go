// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/audit"
)

func TestTokenSourceFromEnvCoverage(t *testing.T) {
	const prefix = "OLIVARES_TEST_LEDGER_TOKEN"

	t.Run("missing both static and file returns error", func(t *testing.T) {
		t.Setenv(prefix, "")
		t.Setenv(prefix+"_FILE", "")
		_, err := tokenSourceFromEnv(prefix)
		if err == nil {
			t.Fatal("expected error when neither token nor token file is set")
		}
		if !strings.Contains(err.Error(), prefix) || !strings.Contains(err.Error(), prefix+"_FILE") {
			t.Fatalf("error %q should name both %s and %s_FILE", err.Error(), prefix, prefix)
		}
	})

	t.Run("whitespace-only static token returns error", func(t *testing.T) {
		t.Setenv(prefix, "   \t\n  ")
		t.Setenv(prefix+"_FILE", "")
		if _, err := tokenSourceFromEnv(prefix); err == nil {
			t.Fatal("expected error for whitespace-only token")
		}
	})

	t.Run("static token trimmed", func(t *testing.T) {
		t.Setenv(prefix, "  static-bearer-token\n")
		t.Setenv(prefix+"_FILE", "")
		ts, err := tokenSourceFromEnv(prefix)
		if err != nil {
			t.Fatalf("tokenSourceFromEnv() error = %v", err)
		}
		got, err := ts(context.Background())
		if err != nil {
			t.Fatalf("TokenSource() error = %v", err)
		}
		if got != "static-bearer-token" {
			t.Fatalf("TokenSource() = %q, want %q", got, "static-bearer-token")
		}
	})

	t.Run("token file takes precedence and re-reads on each call", func(t *testing.T) {
		tokPath := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(tokPath, []byte("  first-token \n"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		t.Setenv(prefix, "ignored-static-token")
		t.Setenv(prefix+"_FILE", tokPath)

		ts, err := tokenSourceFromEnv(prefix)
		if err != nil {
			t.Fatalf("tokenSourceFromEnv() error = %v", err)
		}
		got, err := ts(context.Background())
		if err != nil {
			t.Fatalf("first TokenSource() error = %v", err)
		}
		if got != "first-token" {
			t.Fatalf("first TokenSource() = %q, want %q", got, "first-token")
		}

		if err := os.WriteFile(tokPath, []byte("rotated-token\n"), 0o600); err != nil {
			t.Fatalf("WriteFile rotate: %v", err)
		}
		got, err = ts(context.Background())
		if err != nil {
			t.Fatalf("second TokenSource() error = %v", err)
		}
		if got != "rotated-token" {
			t.Fatalf("second TokenSource() = %q, want %q", got, "rotated-token")
		}
	})

	t.Run("missing token file fails on read", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing-token")
		t.Setenv(prefix, "")
		t.Setenv(prefix+"_FILE", missing)

		ts, err := tokenSourceFromEnv(prefix)
		if err != nil {
			t.Fatalf("tokenSourceFromEnv() error = %v", err)
		}
		if _, err := ts(context.Background()); err == nil || !strings.Contains(err.Error(), "read ledger token file") {
			t.Fatalf("TokenSource() error = %v, want read ledger token file error", err)
		}
	})
}

func TestBuildCheckpointKeyCoverage(t *testing.T) {
	discardLog := slog.New(slog.NewTextHandler(io.Discard, nil))

	cases := []struct {
		name       string
		env        map[string]string
		wantNil    bool
		wantKeyID  string
		wantAlg    audit.SigAlg
		wantErrSub string
	}{
		{
			name:    "unset defaults to on-box nil",
			env:     map[string]string{},
			wantNil: true,
		},
		{
			name:    "ed25519 selects on-box nil",
			env:     map[string]string{"OLIVARES_LEDGER_SIGNER": "ed25519"},
			wantNil: true,
		},
		{
			name:    "on-box with spaces selects on-box nil",
			env:     map[string]string{"OLIVARES_LEDGER_SIGNER": "  on-box  "},
			wantNil: true,
		},
		{
			name:       "unknown signer fails closed",
			env:        map[string]string{"OLIVARES_LEDGER_SIGNER": "hsm-unknown"},
			wantErrSub: "OLIVARES_LEDGER_SIGNER",
		},
		{
			name: "aws-kms missing region fails",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":         "aws-kms",
				"OLIVARES_LEDGER_KMS_AWS_KEY_ID": "alias/ledger",
			},
			wantErrSub: "aws region is required",
		},
		{
			name: "aws-kms missing key id fails",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":         "aws-kms",
				"OLIVARES_LEDGER_KMS_AWS_REGION": "eu-west-1",
			},
			wantErrSub: "aws key id is required",
		},
		{
			name: "aws-kms unsupported algorithm fails",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":              "aws-kms",
				"OLIVARES_LEDGER_KMS_AWS_REGION":      "eu-west-1",
				"OLIVARES_LEDGER_KMS_AWS_KEY_ID":      "alias/ledger",
				"OLIVARES_LEDGER_KMS_AWS_SIGNING_ALG": "RSASSA_PSS_SHA_256",
			},
			wantErrSub: "unsupported AWS KMS SigningAlgorithm",
		},
		{
			name: "aws-kms default algorithm succeeds",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":         "aws-kms",
				"OLIVARES_LEDGER_KMS_AWS_REGION": "eu-west-1",
				"OLIVARES_LEDGER_KMS_AWS_KEY_ID": "alias/ledger",
			},
			wantKeyID: "alias/ledger",
			wantAlg:   audit.AlgECDSAP256SHA256,
		},
		{
			name: "aws-kms ECDSA_SHA_384 succeeds",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":              "aws-kms",
				"OLIVARES_LEDGER_KMS_AWS_REGION":      "us-east-1",
				"OLIVARES_LEDGER_KMS_AWS_KEY_ID":      "alias/ledger-384",
				"OLIVARES_LEDGER_KMS_AWS_SIGNING_ALG": "ECDSA_SHA_384",
			},
			wantKeyID: "alias/ledger-384",
			wantAlg:   audit.AlgECDSAP384SHA384,
		},
		{
			name: "gcp-kms missing token fails",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":      "gcp-kms",
				"OLIVARES_LEDGER_KMS_GCP_KEY": "projects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1",
			},
			wantErrSub: "OLIVARES_LEDGER_KMS_GCP_TOKEN",
		},
		{
			name: "gcp-kms missing key fails",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":        "gcp-kms",
				"OLIVARES_LEDGER_KMS_GCP_TOKEN": "gcp-bearer",
			},
			wantErrSub: "gcp key version name is required",
		},
		{
			name: "gcp-kms valid succeeds",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":        "gcp-kms",
				"OLIVARES_LEDGER_KMS_GCP_KEY":   "projects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1",
				"OLIVARES_LEDGER_KMS_GCP_TOKEN": "gcp-bearer",
			},
			wantKeyID: "projects/p/locations/l/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1",
			wantAlg:   audit.AlgECDSAP256SHA256,
		},
		{
			name: "azure-kv missing token fails",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":              "azure-kv",
				"OLIVARES_LEDGER_KMS_AZURE_VAULT_URL": "https://vault.example.net",
				"OLIVARES_LEDGER_KMS_AZURE_KEY_NAME":  "ledger-key",
			},
			wantErrSub: "OLIVARES_LEDGER_KMS_AZURE_TOKEN",
		},
		{
			name: "azure-kv missing vault url fails",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":             "azure-kv",
				"OLIVARES_LEDGER_KMS_AZURE_KEY_NAME": "ledger-key",
				"OLIVARES_LEDGER_KMS_AZURE_TOKEN":    "azure-bearer",
			},
			wantErrSub: "azure vault url and key name are required",
		},
		{
			name: "azure-kv valid with version succeeds",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":                "azure-kv",
				"OLIVARES_LEDGER_KMS_AZURE_VAULT_URL":   "https://vault.example.net/",
				"OLIVARES_LEDGER_KMS_AZURE_KEY_NAME":    "ledger-key",
				"OLIVARES_LEDGER_KMS_AZURE_KEY_VERSION": "v1",
				"OLIVARES_LEDGER_KMS_AZURE_TOKEN":       "azure-bearer",
			},
			wantKeyID: "https://vault.example.net/keys/ledger-key/v1",
			wantAlg:   audit.AlgECDSAP256SHA256,
		},
		{
			name: "azure-kv valid without version succeeds",
			env: map[string]string{
				"OLIVARES_LEDGER_SIGNER":              "azure-kv",
				"OLIVARES_LEDGER_KMS_AZURE_VAULT_URL": "https://vault.example.net",
				"OLIVARES_LEDGER_KMS_AZURE_KEY_NAME":  "ledger-key",
				"OLIVARES_LEDGER_KMS_AZURE_TOKEN":     "azure-bearer",
			},
			wantKeyID: "https://vault.example.net/keys/ledger-key",
			wantAlg:   audit.AlgECDSAP256SHA256,
		},
	}

	allKeys := []string{
		"OLIVARES_LEDGER_SIGNER",
		"OLIVARES_LEDGER_KMS_AWS_REGION",
		"OLIVARES_LEDGER_KMS_AWS_KEY_ID",
		"OLIVARES_LEDGER_KMS_AWS_SIGNING_ALG",
		"AWS_ACCESS_KEY_ID",
		"AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN",
		"OLIVARES_LEDGER_KMS_GCP_KEY",
		"OLIVARES_LEDGER_KMS_GCP_TOKEN",
		"OLIVARES_LEDGER_KMS_GCP_TOKEN_FILE",
		"OLIVARES_LEDGER_KMS_AZURE_VAULT_URL",
		"OLIVARES_LEDGER_KMS_AZURE_KEY_NAME",
		"OLIVARES_LEDGER_KMS_AZURE_KEY_VERSION",
		"OLIVARES_LEDGER_KMS_AZURE_TOKEN",
		"OLIVARES_LEDGER_KMS_AZURE_TOKEN_FILE",
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range allKeys {
				t.Setenv(k, "")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			ck, err := buildCheckpointKey(discardLog)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("buildCheckpointKey() error = nil, want substring %q", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("buildCheckpointKey() error = %q, want substring %q", err.Error(), tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("buildCheckpointKey() unexpected error = %v", err)
			}
			if tc.wantNil {
				if ck != nil {
					t.Fatalf("buildCheckpointKey() = %v, want nil", ck)
				}
				return
			}
			if ck == nil {
				t.Fatal("buildCheckpointKey() = nil, want non-nil CheckpointKey")
			}
			if got := ck.KeyID(); got != tc.wantKeyID {
				t.Fatalf("KeyID() = %q, want %q", got, tc.wantKeyID)
			}
			if got := ck.Algorithm(); got != tc.wantAlg {
				t.Fatalf("Algorithm() = %q, want %q", got, tc.wantAlg)
			}
		})
	}
}
