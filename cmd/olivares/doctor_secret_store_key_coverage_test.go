// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

func TestDoctorSecretStoreKeyCoverage(t *testing.T) {
	t.Parallel()

	validKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
	shortKey := base64.StdEncoding.EncodeToString(make([]byte, 16))
	emptyEnv := func(string) string { return "" }
	envWith := func(val string) func(string) string {
		return func(k string) string {
			if k == dr.SecretStoreKeyEnv {
				return val
			}
			return ""
		}
	}

	cases := []struct {
		name           string
		setup          func(t *testing.T, dir string)
		engine         string
		dsn            func(dir string) string
		getenv         func(string) string
		wantStatus     string
		wantRequired   bool
		wantDetailPart string
	}{
		{
			name:           "no_key_is_not_applicable",
			getenv:         emptyEnv,
			wantStatus:     "not_applicable",
			wantRequired:   false,
			wantDetailPart: "no store key yet",
		},
		{
			name: "interrupted_rotation_fails_required",
			setup: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, dr.SecretStoreNextKeyFile), []byte(validKey), 0o600); err != nil {
					t.Fatalf("seed next key: %v", err)
				}
			},
			getenv:         emptyEnv,
			wantStatus:     "fail",
			wantRequired:   true,
			wantDetailPart: "interrupted rotation",
		},
		{
			name:           "invalid_base64_env_key_is_unknown",
			getenv:         envWith("not-valid-base64!!!"),
			wantStatus:     "unknown",
			wantRequired:   false,
			wantDetailPart: "cannot be read",
		},
		{
			name:           "wrong_length_env_key_is_unknown",
			getenv:         envWith(shortKey),
			wantStatus:     "unknown",
			wantRequired:   false,
			wantDetailPart: "cannot be read",
		},
		{
			name:           "valid_key_without_store_file_is_unknown",
			getenv:         envWith(validKey),
			wantStatus:     "unknown",
			wantRequired:   false,
			wantDetailPart: "cannot be named",
		},
		{
			name:           "valid_key_with_unopenable_sqlite_dsn_is_unknown",
			engine:         "sqlite",
			dsn:            func(dir string) string { return dir },
			getenv:         envWith(validKey),
			wantStatus:     "unknown",
			wantRequired:   false,
			wantDetailPart: "cannot be opened to read",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			dsn := ""
			if tc.dsn != nil {
				dsn = tc.dsn(dir)
			}
			got := doctorSecretStoreKey(context.Background(), dir, tc.engine, dsn, tc.getenv)
			if got.Name != "secret-store-key" {
				t.Fatalf("Name = %q, want %q", got.Name, "secret-store-key")
			}
			if got.Status != tc.wantStatus {
				t.Fatalf("Status = %q, want %q (detail=%q)", got.Status, tc.wantStatus, got.Detail)
			}
			if got.Required != tc.wantRequired {
				t.Fatalf("Required = %v, want %v", got.Required, tc.wantRequired)
			}
			if !strings.Contains(got.Detail, tc.wantDetailPart) {
				t.Fatalf("Detail = %q, want substring %q", got.Detail, tc.wantDetailPart)
			}
		})
	}
}
