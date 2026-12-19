// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

func TestLoadPGPoolConfig(t *testing.T) {
	t.Parallel()

	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	const (
		envDirect  = "postgres://olivares_app@pg-primary:5432/olivares"
		flagDirect = "file:/etc/olivares/secrets/direct.dsn"
	)

	tests := []struct {
		name          string
		flagMode      string
		flagDirectDSN string
		env           map[string]string
		wantMode      store.PGPoolMode
		wantDirectDSN string
		wantErr       error
	}{
		{
			name:          "defaults to session with empty direct DSN",
			wantMode:      store.PGPoolModeSession,
			wantDirectDSN: "",
		},
		{
			name: "reads transaction mode and direct DSN from env",
			env: map[string]string{
				pgPoolModeEnv:  "transaction",
				pgDirectDSNEnv: envDirect,
			},
			wantMode:      store.PGPoolModeTransaction,
			wantDirectDSN: envDirect,
		},
		{
			name:          "CLI flags override environment variables",
			flagMode:      "session",
			flagDirectDSN: flagDirect,
			env: map[string]string{
				pgPoolModeEnv:  "transaction",
				pgDirectDSNEnv: envDirect,
			},
			wantMode:      store.PGPoolModeSession,
			wantDirectDSN: flagDirect,
		},
		{
			name: "invalid env mode fails closed",
			env: map[string]string{
				pgPoolModeEnv: "statement",
			},
			wantErr: store.ErrInvalidPGPoolMode,
		},
		{
			name:     "invalid flag mode fails closed",
			flagMode: "pooled",
			wantErr:  store.ErrInvalidPGPoolMode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			getenv := func(k string) string { return tc.env[k] }
			mode, direct, err := loadPGPoolConfig(tc.flagMode, tc.flagDirectDSN, getenv, discard)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("loadPGPoolConfig() error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadPGPoolConfig() unexpected error: %v", err)
			}
			if mode != tc.wantMode {
				t.Fatalf("loadPGPoolConfig() mode = %q, want %q", mode, tc.wantMode)
			}
			if direct != tc.wantDirectDSN {
				t.Fatalf("loadPGPoolConfig() directDSN = %q, want %q", direct, tc.wantDirectDSN)
			}
		})
	}
}

func TestLogPGPoolModeSkipsEnabledLogOnSQLite(t *testing.T) {
	t.Parallel()

	var sqliteBuf bytes.Buffer
	sqliteLog := slog.New(slog.NewTextHandler(&sqliteBuf, nil))
	logPGPoolMode(store.EngineSQLite, store.PGPoolModeTransaction, sqliteLog)
	if strings.Contains(sqliteBuf.String(), "transaction pooling mode enabled") {
		t.Fatalf("SQLite backend must not log transaction pooling enabled, got: %s", sqliteBuf.String())
	}

	var pgBuf bytes.Buffer
	pgLog := slog.New(slog.NewTextHandler(&pgBuf, nil))
	logPGPoolMode(store.EnginePostgres, store.PGPoolModeTransaction, pgLog)
	if !strings.Contains(pgBuf.String(), "transaction pooling mode enabled") {
		t.Fatalf("PostgreSQL backend must log transaction pooling enabled, got: %s", pgBuf.String())
	}
}
