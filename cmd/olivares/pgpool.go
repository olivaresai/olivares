// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/olivaresai/olivares/core/store"
)

const (
	pgPoolModeEnv  = "OLIVARES_PG_POOL_MODE"
	pgDirectDSNEnv = "OLIVARES_PG_DIRECT_DSN"
)

// loadPGPoolConfig resolves the PostgreSQL pooling mode and direct primary DSN
// from CLI flags (highest precedence) or environment variables.
//
// An unset mode defaults to store.PGPoolModeSession (100% backward compatible).
// An unrecognized mode fails closed at startup rather than guessing.
func loadPGPoolConfig(
	flagMode, flagDirectDSN string,
	getenv func(string) string,
	log *slog.Logger,
) (store.PGPoolMode, string, error) {
	rawMode := strings.TrimSpace(flagMode)
	source := "--pg-pool-mode"
	if rawMode == "" {
		rawMode = strings.TrimSpace(getenv(pgPoolModeEnv))
		source = pgPoolModeEnv
	}
	mode, err := store.ParsePGPoolMode(rawMode)
	if err != nil {
		return "", "", fmt.Errorf("%s is set but invalid (%q): %w; refusing to start", source, rawMode, err)
	}

	directDSN := strings.TrimSpace(flagDirectDSN)
	if directDSN == "" {
		directDSN = strings.TrimSpace(getenv(pgDirectDSNEnv))
	}

	return mode, directDSN, nil
}

// logPGPoolMode logs the active PostgreSQL pooling posture once the backing
// store engine has been resolved, so SQLite boots never falsely report that
// PostgreSQL transaction pooling is enabled.
func logPGPoolMode(engine store.Engine, mode store.PGPoolMode, log *slog.Logger) {
	if !mode.IsTransaction() || log == nil {
		return
	}
	if engine != store.EnginePostgres {
		log.Info("postgres: OLIVARES_PG_POOL_MODE=transaction is ignored on SQLite backend",
			"engine", engine, "mode", mode)
		return
	}
	log.Info("postgres: transaction pooling mode enabled (tx-local search_path re-pinning active; session-locked control paths routed via direct primary DSN)",
		"mode", mode)
}
