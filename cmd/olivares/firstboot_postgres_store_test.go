// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/store"
)

const firstBootTestDSN = "postgres://olivares_app:synthetic-password@db.example.invalid:5432/olivares"

// accountsAt makes first-boot read the accounts of the store in dir in place of the PostgreSQL
// store it opens, and returns the DSN that it was given.
func accountsAt(t *testing.T, dir string) *string {
	t.Helper()
	orig := firstBootReader
	t.Cleanup(func() { firstBootReader = orig })
	dsn := new(string)
	firstBootReader = func(ctx context.Context, cfg store.Config) (coreengine.AuthReader, error) {
		if cfg.Engine != store.EnginePostgres {
			t.Errorf("first-boot opened the %s store, want the PostgreSQL one", cfg.Engine)
		}
		*dsn = cfg.DSN
		if dir == "" {
			return nil, errors.New("dial " + cfg.DSN + ": no such host")
		}
		return orig(ctx, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db"), MaxConns: 2})
	}
	return dsn
}

// onPostgres records dir as the data directory of a server that runs on PostgreSQL. The SQLite file
// of its first start is still there, with no account in it, and a setup token is on disk.
func onPostgres(t *testing.T, dir string) (token []byte) {
	t.Helper()
	recordConsole(t, dir)
	seedDataDir(t, dir)
	token = mintLeftoverToken(t, dir)
	state, err := readConsoleState(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Store, state.StoreDSN = "postgres", "env:FIRST_BOOT_TEST_DSN"
	if err := writeConsoleState(dir, state); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FIRST_BOOT_TEST_DSN", firstBootTestDSN)
	return token
}

// The engine's record names its store, and never holds a DSN that was given as text.
func TestTheConsoleRecordHoldsNoDSNThatWasGivenAsText(t *testing.T) {
	for dsn, want := range map[string]string{
		firstBootTestDSN: "", "": "", "env:OLIVARES_DSN": "env:OLIVARES_DSN", "file:/run/secrets/dsn": "file:/run/secrets/dsn",
		"host=db user=app password=synthetic-password": "",
	} {
		if got := (consoleState{}).withStore("postgres", dsn); got.Store != "postgres" || got.StoreDSN != want {
			t.Errorf("the record of a start on %q = %+v", dsn, got)
		}
	}
}

// first-boot asks the accounts of the store that the engine runs on. With an administrator in
// PostgreSQL it reports setup complete and mints nothing, whatever the data directory holds.
func TestFirstBootReadsTheAccountsInPostgreSQL(t *testing.T) {
	accounts := t.TempDir()
	estateWithAdministrator(t, accounts)
	check := func(t *testing.T, dir string, before []byte) {
		t.Helper()
		dsn := accountsAt(t, accounts)
		var out bytes.Buffer
		if err := runFirstBoot(&out, dir, false); err != nil {
			t.Fatalf("first-boot: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "Setup is COMPLETE") || *dsn != firstBootTestDSN {
			t.Fatalf("first-boot with an administrator in PostgreSQL (asked %q):\n%s", *dsn, out.String())
		}
		if err := runFirstBoot(&out, dir, true); exitcode.From(err) != exitcode.Err {
			t.Fatalf("--new-token with an administrator in PostgreSQL = %v, want the refusal", err)
		}
		if after, _ := os.ReadFile(filepath.Join(dir, "setup.token")); !bytes.Equal(after, before) {
			t.Fatal("--new-token minted a token while an administrator exists")
		}
	}
	t.Run("named by the engine's last start", func(t *testing.T) {
		dir := t.TempDir()
		check(t, dir, onPostgres(t, dir))
	})
	// quickstart and db init keep the address in the data directory. A start with --engine postgres
	// and no --dsn takes it from there and records no address.
	t.Run("kept in the data directory", func(t *testing.T) {
		dir := t.TempDir()
		before := onPostgres(t, dir)
		state, err := readConsoleState(dir)
		if err != nil {
			t.Fatal(err)
		}
		state.StoreDSN = ""
		if err := writeConsoleState(dir, state); err != nil {
			t.Fatal(err)
		}
		saved := filepath.Join(dir, "postgres")
		if err := os.Mkdir(saved, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"app.dsn", "owner.dsn"} {
			if err := os.WriteFile(filepath.Join(saved, name), []byte(firstBootTestDSN+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		check(t, dir, before)
	})
	t.Run("named by the configuration of the service", func(t *testing.T) {
		dir := t.TempDir()
		_, setEnv := serverEnvEstate(t, dir)
		recordConsole(t, dir)
		seedDataDir(t, dir)
		before := mintLeftoverToken(t, dir)
		t.Setenv("OLIVARES_FIRST_BOOT_TEST_DSN", "") // restored after the command took it from the file
		setEnv("OLIVARES_FIRST_BOOT_TEST_DSN=" + firstBootTestDSN + "\nOLIVARES_EXTRA_ARGS=--engine=postgres --dsn=env:OLIVARES_FIRST_BOOT_TEST_DSN\n")
		check(t, dir, before)
	})
}

// A new server on PostgreSQL waits for its first administrator, and --new-token gives a new token.
func TestFirstBootOfANewServerOnPostgreSQLMintsAToken(t *testing.T) {
	accounts, dir := t.TempDir(), t.TempDir()
	seedDataDir(t, accounts)
	before := onPostgres(t, dir)
	accountsAt(t, accounts)
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, true); err != nil {
		t.Fatalf("--new-token: %v\n%s", err, out.String())
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "setup.token")); !strings.Contains(out.String(), "Setup is PENDING") || bytes.Equal(after, before) {
		t.Fatalf("--new-token on a new server gave no new token:\n%s", out.String())
	}
}

// A database that does not answer is said, without its password, and does not take --new-token
// away: the engine refuses a setup token itself when an account exists.
func TestFirstBootSaysWhenPostgreSQLCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	before := onPostgres(t, dir)
	accountsAt(t, "")
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, true); err != nil {
		t.Fatalf("--new-token: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "are in PostgreSQL and could not be read") || strings.Contains(out.String(), "synthetic-password") {
		t.Fatalf("what first-boot says of a database that does not answer:\n%s", out.String())
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "setup.token")); bytes.Equal(after, before) {
		t.Fatal("--new-token gave no new token")
	}

	// The address was given as text on the command line, which is not recorded.
	state, err := readConsoleState(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.StoreDSN = ""
	if err := writeConsoleState(dir, state); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runFirstBoot(&out, dir, false); err != nil || !strings.Contains(out.String(), "are in PostgreSQL and could not be read") {
		t.Fatalf("first-boot with an address that is not recorded: %v\n%s", err, out.String())
	}
}

// The whole way on a real server: the engine's first start on PostgreSQL waits for its
// administrator, and after one exists first-boot says that setup is complete.
func TestFirstBootOnARealPostgreSQLStore(t *testing.T) {
	f := newPGSplitFixture(t, "firstboot", true)
	dir := t.TempDir()
	onPostgres(t, dir)
	f.seed(t, dir)
	t.Setenv("FIRST_BOOT_TEST_DSN", f.appDSN)
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil || !strings.Contains(out.String(), "Setup is PENDING") || strings.Contains(out.String(), "could not be read") {
		t.Fatalf("a store with no account: %v\n%s", err, out.String())
	}
	prepareCompositionTestBoot(t)
	eng, err := boot(t.Context(), bootConfig{DataDir: dir, Engine: "postgres", DSN: f.appDSN, OwnerDSN: f.ownerDSN, AdminDSN: f.adminDSN, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = auth.NewAuthenticator(eng.store, nil).BootstrapSuperadminOwning(t.Context(), "emma@larkspur.example", "a long enough password", "")
	if closeErr := eng.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	prepareCompositionTestBoot(t)
	out.Reset()
	if err := runFirstBoot(&out, dir, false); err != nil || !strings.Contains(out.String(), "Setup is COMPLETE") {
		t.Fatalf("a store with an administrator: %v\n%s", err, out.String())
	}
}
