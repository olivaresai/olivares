// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// dr_environment.go: a restore is the server that took the backup, moved. Its
// execution-environment identity (providerprofiles.go) is what each provider account is
// bound to: a profile whose environment is not this node's is refused for every launch,
// resume and binding (modules/sessions). Until a backup carried it, the restored server
// minted a new identity on its first boot and every account restored with it answered
// «provider profile belongs to another execution environment». sealSigningKeys seals the
// identity under the bundle key with the other custody files, restoreKeys writes it back
// (0600) before the first boot, and the two functions below are the restore's decisions
// about it.

// restoredIdentityNote is what a restore that carried the identity says.
const restoredIdentityNote = "note: this server now carries the identity of the server that took the backup, so the " +
	"provider accounts restored with it work here; the original server must not keep running beside it"

// olderBundleIdentityNote is what a restore of a bundle without the identity says: a bundle
// written before the identity traveled (0.9 and earlier), or by a server whose variable
// supplied it. What it states about the restored accounts was measured (the upgrade check,
// scripts/userspace/upgrade.py, restores a 0.9 backup on this release).
const olderBundleIdentityNote = "note: this backup carries no execution-environment identity; use the source server's " +
	"identity through " + envExecutionEnvironmentID + " for both restore and serve, or add the restored provider " +
	"accounts again before starting or resuming their sessions"

// drBundleEnvironment returns the execution-environment identity the bundle carries,
// opened with the bundle key, or "" for a bundle that carries none.
func drBundleEnvironment(work string, m *dr.Manifest, cipher *dr.KeyCipher) (string, error) {
	for _, kr := range m.Keys {
		if kr.Name != executionEnvironmentFile {
			continue
		}
		blob, err := os.ReadFile(filepath.Join(work, kr.File))
		if err != nil {
			return "", err
		}
		plain, err := cipher.Open(blob)
		if err != nil {
			return "", fmt.Errorf("%s: %w", kr.Name, err)
		}
		ref := strings.TrimSpace(string(plain))
		if !validExecutionEnvironmentRef(ref) {
			return "", fmt.Errorf("the backup's execution-environment identity is unusable; it cannot be restored")
		}
		return ref, nil
	}
	return "", nil
}

// checkRestoreEnvironment refuses, before anything is written, a restore that would give
// a server in use the identity of another: a target whose effective identity differs
// from the backup's, with a provider account bound to it. An incompatible deployment
// override always refuses because restoring a file cannot change that override. Those
// accounts would be left bound to an identity no server carries, and the two servers'
// accounts would meet in one; a restore never merges two identities. A clean target, the
// same server, or a server with no account bound to its identity takes the backup's.
func checkRestoreEnvironment(ctx context.Context, sf drFlags, bundleEnv string) error {
	// Use serve's resolver in read-only mode: deployment configuration takes the
	// same precedence, and a preflight must never mint a target identity.
	own, err := resolveExecutionEnvironmentRef(sf.dataDir, true, os.Getenv, nil, false)
	if err != nil {
		return err
	}
	if bundleEnv == "" || own == "" || own == bundleEnv {
		return nil
	}
	if strings.TrimSpace(os.Getenv(envExecutionEnvironmentID)) != "" {
		return fmt.Errorf("%s names a different identity than the backup; remove that override or set it to the source server's identity for both restore and serve before retrying", envExecutionEnvironmentID)
	}
	n, err := drTargetAccounts(ctx, sf, own)
	if err != nil {
		return fmt.Errorf("this server already has its own execution-environment identity, and whether a provider "+
			"account is bound to it could not be read (%w); a target that cannot be read is not one without accounts", err)
	}
	if n == 0 {
		return nil
	}
	accounts := fmt.Sprintf("%d provider account is", n)
	if n > 1 {
		accounts = fmt.Sprintf("%d provider accounts are", n)
	}
	return fmt.Errorf("this server already has its own execution-environment identity, and %s bound to it; the "+
		"backup carries the identity of the server that took it, and a restore never merges two identities: restore "+
		"onto a clean server, or retire those accounts here first", accounts)
}

// drTargetAccounts counts the provider accounts, retired ones aside, that the target's
// store binds to env. A target without a store, or a store without the table, holds none.
// PostgreSQL is read through the BYPASSRLS admin role, the one connection that sees every
// tenant's rows; without it the question cannot be answered.
func drTargetAccounts(ctx context.Context, sf drFlags, env string) (int, error) {
	query := "SELECT count(*) FROM " + sessions.ProviderAccountTable + " WHERE " +
		sessions.ProviderAccountEnvironmentColumn + " = %s AND " + sessions.ProviderAccountStateColumn + " <> %s"
	if store.Engine(sf.engineKind) == store.EnginePostgres {
		if strings.TrimSpace(sf.adminDSN) == "" {
			return 0, errors.New("pass --admin-dsn, the role that reads every tenant's rows")
		}
		conn, err := pgx.Connect(ctx, sf.adminDSN)
		if err != nil {
			return 0, err
		}
		defer conn.Close(ctx) //nolint:errcheck // a read-only probe
		var present bool
		if err := conn.QueryRow(ctx, "SELECT to_regclass('public."+sessions.ProviderAccountTable+"') IS NOT NULL").Scan(&present); err != nil || !present {
			return 0, err
		}
		var n int
		err = conn.QueryRow(ctx, fmt.Sprintf(query, "$1", "$2"), env, sessions.ProviderAccountRetiredState).Scan(&n)
		return n, err
	}
	path := restoreStorePath(sf.engineKind, sf.dsn, sf.dataDir)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}).String())
	if err != nil {
		return 0, err
	}
	defer db.Close() //nolint:errcheck // a read-only probe
	var present int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", sessions.ProviderAccountTable).Scan(&present); err != nil || present == 0 {
		return 0, err
	}
	var n int
	err = db.QueryRowContext(ctx, fmt.Sprintf(query, "?", "?"), env, sessions.ProviderAccountRetiredState).Scan(&n)
	return n, err
}

// drEnvironmentNote says, after a verified restore, whose identity this server carries.
func drEnvironmentNote(cmd *cobra.Command, bundleEnv string) {
	if bundleEnv != "" {
		drNote(cmd, restoredIdentityNote)
		return
	}
	drNote(cmd, olderBundleIdentityNote)
}
