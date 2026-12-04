// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// Every file variable the engine is configured with names a secret it protects, but the
// policy file: a *_FILE key added to the registry must be classified here, and every name
// protected must be a registered one.
func TestEveryConfiguredSecretFileIsProtected(t *testing.T) {
	notSecret := []string{"OLIVARES_PDP_CEDAR_FILE"}
	for _, key := range exactConfigEnvKeys {
		if strings.HasSuffix(key, "_FILE") && !slices.Contains(notSecret, key) && !slices.Contains(serverSecretFileEnv, key) {
			t.Errorf("%s names a file the engine reads and is not in serverSecretFileEnv: protect it, or say why it is no secret", key)
		}
	}
	for _, key := range serverSecretFileEnv {
		if !slices.Contains(exactConfigEnvKeys, key) {
			t.Errorf("%s is protected but is not a registered configuration key", key)
		}
	}
}

// The files the sessions module is told to protect are the engine's configured secrets,
// wherever they live: a DSN kept in a file, the SQLite database with its journal files,
// the TLS key and every file variable that is set, a relative one where the engine opens
// it. A DSN given inline or through the environment, and PostgreSQL, name no file.
func TestServerSecretFilesAreTheConfiguredOnes(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{envAuditKeyFile: filepath.Join(dir, "keys", "audit.key"), "OLIVARES_DR_PASSPHRASE_FILE": "relative/passphrase", envSessionTokenFile: " " + filepath.Join(dir, "run", "token") + " "}
	getenv := func(name string) string { return env[name] }
	db := filepath.Join(dir, "store", "olivares.db")
	tls := filepath.Join(dir, "tls", "key.pem")
	got := serverSecretFiles(getenv, []string{"file:" + filepath.Join(dir, "secrets", "db.dsn"), "env:DATABASE_URL", ""}, store.EngineSQLite, db, tls)
	want := []string{
		filepath.Join(dir, "secrets", "db.dsn"),
		db, db + "-wal", db + "-shm", db + "-journal",
		tls,
		filepath.Join(dir, "keys", "audit.key"),
		filepath.Join(dir, "run", "token"),
		filepath.Join(wd, "relative", "passphrase"),
	}
	for _, path := range want {
		if !slices.Contains(got, path) {
			t.Errorf("serverSecretFiles = %v, missing %s", got, path)
		}
	}
	if len(got) != len(want) {
		t.Errorf("serverSecretFiles = %v, want exactly %v", got, want)
	}
	if got := serverSecretFiles(getenv, []string{"postgres://olivares@db/olivares"}, store.EnginePostgres, "postgres://olivares@db/olivares", ""); len(got) != 3 {
		t.Errorf("a PostgreSQL engine with no TLS key = %v, want only the three key files the environment names", got)
	}
}

// A relative value names the file the engine opens from its working directory at start, so
// it is protected there: a TLS key, a DSN file reference and a key file variable given
// relative to the directory the engine was started in.
func TestARelativeSecretFileIsProtectedWhereTheEngineOpensIt(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	env := map[string]string{"OLIVARES_DR_PASSPHRASE_FILE": "secrets/passphrase"}
	getenv := func(name string) string { return env[name] }
	got := serverSecretFiles(getenv, []string{"file:secrets/db.dsn"}, store.EnginePostgres, "postgres://olivares@db/olivares", "certs/key.pem")
	for _, path := range []string{filepath.Join(dir, "secrets", "db.dsn"), filepath.Join(dir, "certs", "key.pem"), filepath.Join(dir, "secrets", "passphrase")} {
		if !slices.Contains(got, path) {
			t.Errorf("serverSecretFiles = %v, missing %s", got, path)
		}
	}
}
