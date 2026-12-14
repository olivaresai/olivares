// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// A package install whose service signs with the operator's audit key, named only in the
// server's env file: `olivares audit verify` run by hand on that host, as the guides write
// it, must check the ledger the service keeps with the key the service signs with.

// serverEnvEstate makes dataDir a package install whose env file holds body, and returns
// the operator's audit key file. The data directory keeps a key of its own, as the first
// start leaves it.
func serverEnvEstate(t *testing.T, dataDir string) (operatorKey string, setEnv func(body string) string) {
	t.Helper()
	if _, _, err := secure.LoadOrCreateSigningKey(filepath.Join(dataDir, "audit-signing.key")); err != nil {
		t.Fatal(err)
	}
	operatorKey = filepath.Join(t.TempDir(), "audit-operator.key")
	if _, _, err := secure.LoadOrCreateSigningKey(operatorKey); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(t.TempDir(), "olivares.env")
	orig := installConfigFor
	t.Cleanup(func() { installConfigFor = orig })
	installConfigFor = func(dir string) string {
		if dir == dataDir {
			return envFile
		}
		return ""
	}
	return operatorKey, func(body string) string {
		if err := os.WriteFile(envFile, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
		return envFile
	}
}

func TestServeFlagValues(t *testing.T) {
	got := serveFlagValues("--engine=postgres --dsn=file:/etc/olivares/secrets/app.dsn --owner-dsn file:/etc/olivares/secrets/owner.dsn --listen=:8443 --insecure --tls-cert '/etc/olivares/tls/server.crt'")
	want := map[string]string{
		"engine": "postgres", "dsn": "file:/etc/olivares/secrets/app.dsn", "owner-dsn": "file:/etc/olivares/secrets/owner.dsn",
		"listen": ":8443", "insecure": "", "tls-cert": "/etc/olivares/tls/server.crt",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("serveFlagValues = %v, want %v", got, want)
	}
	if got := serveFlagValues(""); len(got) != 0 {
		t.Fatalf("no arguments gave %v", got)
	}
}

// TestAuditVerifyOnASQLitePackageInstallUsesTheServerKey: the SQLite leg. The ledger is
// signed with the operator's key the env file names; audit verify with the data
// directory alone checked it against the data directory's key and called it corrupt.
func TestAuditVerifyOnASQLitePackageInstallUsesTheServerKey(t *testing.T) {
	dataDir := seededAuditDataDir(t)
	operatorKey, setEnv := serverEnvEstate(t, dataDir)
	t.Setenv(envAuditKeyFile, operatorKey)
	seedDataDir(t, dataDir)
	t.Setenv(envAuditKeyFile, "")
	envFile := setEnv(envAuditKeyFile + "=" + operatorKey + "\nOLIVARES_EXTRA_ARGS=--listen=:8443\n")
	isolateAuditVerifyTenant(t)

	out, stderr, err := runAuditVerifyCLIStderr(t, "--data-dir", dataDir, "--strict")
	assertAuditVerifyOK(t, out, err)
	if want := "using the server's configuration from " + envFile + ": " + envAuditKeyFile; !strings.Contains(stderr, want) {
		t.Errorf("audit verify did not say %q:\n%s", want, stderr)
	}
	if strings.Contains(stderr, "runs on PostgreSQL") {
		t.Errorf("a SQLite service was taken for a PostgreSQL one:\n%s", stderr)
	}
	if os.Getenv("OLIVARES_EXTRA_ARGS") != "" {
		t.Error("the unit's serve flags reached the command's environment")
	}
}

// seedPostgresAuditTenant boots the fixture's store with dataDir, makes one organization
// with a few audit events and a checkpoint, and returns its tenant.
func seedPostgresAuditTenant(t *testing.T, f *pgSplitFixture, dataDir string) model.TenantID {
	t.Helper()
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	ctx := t.Context()
	eng, err := boot(ctx, bootConfig{DataDir: dataDir, Engine: "postgres", DSN: f.appDSN, OwnerDSN: f.ownerDSN, AdminDSN: f.adminDSN, Version: "test"})
	if err != nil {
		t.Fatalf("seed boot: %v", err)
	}
	defer func() { _ = eng.Close() }()
	var tid model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		o, e := sys.CreateOrg(ctx, model.Org{Name: "Larkspur", Slug: "larkspur", Status: model.StatusActive})
		tid = o.TenantID
		return e
	}); err != nil {
		t.Fatalf("create org: %v", err)
	}
	if err := eng.store.Mutate(ctx, tid, func(sc store.Scope) error {
		for range 3 {
			if _, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: "user:x", ActorKind: "user", Action: "agent.create", TargetKind: "core.agent"}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	return tid
}

// TestAuditVerifyOnAPostgresPackageInstallReadsTheServiceStore: the PostgreSQL leg, a
// postgres-prod server as `olivares setup` leaves it. Its data directory still holds the
// SQLite file of the first start; the service runs on PostgreSQL with the operator's key,
// both named only in the env file. `audit verify --data-dir <dir> --tenant <id>`, as the
// guides write it, verified that SQLite file and reported the server's ledger corrupt
// (no-events, exit 1); with the store named, it checked the events against the data
// directory's key. Both now verify the service's ledger with the service's key.
func TestAuditVerifyOnAPostgresPackageInstallReadsTheServiceStore(t *testing.T) {
	f := newPGSplitFixture(t, "averify", true)
	dataDir := seededAuditDataDir(t)
	seedDataDir(t, dataDir) // the first start, on SQLite, with the data directory's key
	operatorKey, setEnv := serverEnvEstate(t, dataDir)
	t.Setenv(envAuditKeyFile, operatorKey)
	tenant := seedPostgresAuditTenant(t, f, dataDir)
	t.Setenv(envAuditKeyFile, "")
	appDSN := filepath.Join(t.TempDir(), "app.dsn")
	if err := os.WriteFile(appDSN, []byte(f.appDSN+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envFile := setEnv("# Generated by `olivares setup` (profile: postgres-prod).\n" +
		envAuditKeyFile + "=" + operatorKey + "\n" +
		"OLIVARES_EXTRA_ARGS=--engine=postgres --dsn=file:" + appDSN + " --listen=:8443\n")
	isolateAuditVerifyTenant(t)

	out, stderr, err := runAuditVerifyCLIStderr(t, "--data-dir", dataDir, "--tenant", tenant.String())
	assertAuditVerifyOK(t, out, err)
	for _, want := range []string{
		"the service of this installation runs on PostgreSQL (" + envFile + "): verifying that store",
		"using the server's configuration from " + envFile + ": " + envAuditKeyFile,
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("audit verify did not say %q:\n%s", want, stderr)
		}
	}

	t.Setenv(envAuditKeyFile, "")
	out, stderr, err = runAuditVerifyCLIStderr(t, "--data-dir", dataDir, "--engine", "postgres", "--dsn", "file:"+appDSN, "--tenant", tenant.String())
	assertAuditVerifyOK(t, out, err)
	if strings.Contains(stderr, "verifying that store") {
		t.Errorf("a store the command named was replaced:\n%s", stderr)
	}

	// --engine sqlite names the data directory's own store: it is read, not replaced.
	t.Setenv(envAuditKeyFile, "")
	_, stderr, _ = runAuditVerifyCLIStderr(t, "--data-dir", dataDir, "--engine", "sqlite", "--tenant", tenant.String())
	if strings.Contains(stderr, "runs on PostgreSQL") {
		t.Errorf("--engine sqlite was replaced by the service's store:\n%s", stderr)
	}
}
