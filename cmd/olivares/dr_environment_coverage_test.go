// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
)

func TestDRBundleEnvironmentCoverage(t *testing.T) {
	cipher, err := dr.NewRawKeyCipher(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer cipher.Wipe()

	validSealed, err := cipher.Seal([]byte("  node-env-01\n"))
	if err != nil {
		t.Fatal(err)
	}
	invalidSealed, err := cipher.Seal([]byte("bad:env|ref"))
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		keys       []dr.KeyRef
		writeFile  string
		fileBytes  []byte
		wantRef    string
		wantErrSub string
	}{
		{
			name:    "no_execution_environment_key_returns_empty",
			keys:    []dr.KeyRef{{Name: dr.LedgerKeyFile, File: "keys/audit.enc"}},
			wantRef: "",
		},
		{
			name:       "missing_sealed_file_returns_error",
			keys:       []dr.KeyRef{{Name: executionEnvironmentFile, File: "keys/env.enc"}},
			wantErrSub: "env.enc",
		},
		{
			name:       "corrupted_ciphertext_returns_error",
			keys:       []dr.KeyRef{{Name: executionEnvironmentFile, File: "keys/env.enc"}},
			writeFile:  "keys/env.enc",
			fileBytes:  []byte("not-valid-ciphertext"),
			wantErrSub: executionEnvironmentFile,
		},
		{
			name:       "invalid_environment_ref_returns_unusable_error",
			keys:       []dr.KeyRef{{Name: executionEnvironmentFile, File: "keys/env.enc"}},
			writeFile:  "keys/env.enc",
			fileBytes:  invalidSealed,
			wantErrSub: "unusable",
		},
		{
			name:      "valid_sealed_environment_ref_trimmed",
			keys:      []dr.KeyRef{{Name: executionEnvironmentFile, File: "keys/env.enc"}},
			writeFile: "keys/env.enc",
			fileBytes: validSealed,
			wantRef:   "node-env-01",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			if tc.writeFile != "" {
				full := filepath.Join(work, tc.writeFile)
				if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, tc.fileBytes, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := drBundleEnvironment(work, &dr.Manifest{Keys: tc.keys}, cipher)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantRef {
				t.Fatalf("got %q, want %q", got, tc.wantRef)
			}
		})
	}
}

func TestCheckRestoreEnvironmentCoverage(t *testing.T) {
	cases := []struct {
		name       string
		envVar     string
		bundleEnv  string
		wantErrSub string
	}{
		{
			name:      "empty_bundle_env_allowed",
			envVar:    "",
			bundleEnv: "",
		},
		{
			name:      "clean_target_allowed",
			envVar:    "",
			bundleEnv: "source-env-1",
		},
		{
			name:      "matching_env_override_allowed",
			envVar:    "source-env-1",
			bundleEnv: "source-env-1",
		},
		{
			name:       "conflicting_env_override_refused",
			envVar:     "other-env-2",
			bundleEnv:  "source-env-1",
			wantErrSub: envExecutionEnvironmentID,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envExecutionEnvironmentID, tc.envVar)
			sf := drFlags{
				dataDir:    t.TempDir(),
				engineKind: string(store.EngineSQLite),
			}
			err := checkRestoreEnvironment(context.Background(), sf, tc.bundleEnv)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDRTargetAccountsAndEnvironmentNoteCoverage(t *testing.T) {
	t.Run("postgres_without_admin_dsn_refused", func(t *testing.T) {
		n, err := drTargetAccounts(context.Background(), drFlags{
			engineKind: string(store.EnginePostgres),
			adminDSN:   "   ",
		}, "env-1")
		if err == nil || !strings.Contains(err.Error(), "--admin-dsn") {
			t.Fatalf("got (%d, %v), want --admin-dsn error", n, err)
		}
	})

	t.Run("sqlite_without_store_file_returns_zero", func(t *testing.T) {
		n, err := drTargetAccounts(context.Background(), drFlags{
			engineKind: string(store.EngineSQLite),
			dataDir:    t.TempDir(),
		}, "env-1")
		if err != nil || n != 0 {
			t.Fatalf("got (%d, %v), want (0, nil)", n, err)
		}
	})

	noteCases := []struct {
		name      string
		bundleEnv string
		wantNote  string
	}{
		{name: "with_bundle_env", bundleEnv: "env-1", wantNote: restoredIdentityNote},
		{name: "without_bundle_env", bundleEnv: "", wantNote: olderBundleIdentityNote},
	}
	for _, tc := range noteCases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			var stderr bytes.Buffer
			cmd.SetErr(&stderr)
			drEnvironmentNote(cmd, tc.bundleEnv)
			if got := strings.TrimSpace(stderr.String()); got != tc.wantNote {
				t.Fatalf("stderr = %q, want %q", got, tc.wantNote)
			}
		})
	}
}
