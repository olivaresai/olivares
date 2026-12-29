// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const hostCommandsPerson = "ana@consent.test"

var hostCommandsActor = []string{"--actor", "ops-oncall", "--reason", "locked out"}

// hostReads are commands of the guides that only read the store, one per way of opening it.
func hostReads() [][]string {
	return [][]string{
		{"admin", "passwordless"},
		{"admin", "address"},
		{"superadmin", "status"},
		{"secrets", "ls"},
		{"sources", "ls"},
	}
}

// hostWrites are the commands of the guides that change the store.
func hostWrites(tenant model.TenantID) [][]string {
	as := func(args ...string) []string { return append(args, hostCommandsActor...) }
	return [][]string{
		as("admin", "recover", "--email", hostCommandsPerson, "--yes"),
		as("admin", "password", "--email", hostCommandsPerson, "--yes"),
		as("admin", "address", "--port", "9443", "--yes"),
		as("superadmin", "enable", "--email", "root@consent.test"),
		as("secrets", "put", "--name", "vault/token", "--value", "s3cret-value"),
		as("sources", "set", "--name", "vault-prod", "--kind", "vault", "--tenant", tenant.String(), "--enabled=false"),
		{"audit", "checkpoint", "--tenant", tenant.String()},
		{"audit", "tree", "checkpoint", "--tenant", tenant.String()},
	}
}

// hostChanges is what hostWrites leave in the store the server runs on.
type hostChanges struct {
	oneTimePassword bool
	port            int
	secrets         int
	sources         int
}

// applied is before with hostWrites run once.
func (before hostChanges) applied() hostChanges {
	return hostChanges{oneTimePassword: true, port: 9443, secrets: before.secrets + 1, sources: before.sources + 1}
}

func (e *consentEstate) hostChanges() hostChanges {
	e.t.Helper()
	ctx := context.Background()
	person, found := e.userByEmail(hostCommandsPerson)
	if !found {
		e.t.Fatalf("no account %s", hostCommandsPerson)
	}
	exposure, err := e.eng.authr.ConsoleExposure(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	secrets, err := e.eng.secretStore.List(ctx, auth.GlobalSecretScope)
	if err != nil {
		e.t.Fatal(err)
	}
	sources, err := e.eng.sourceStore.List(ctx, auth.GlobalSourceScope)
	if err != nil {
		e.t.Fatal(err)
	}
	return hostChanges{oneTimePassword: person.PasswordChangeRequired, port: exposure.ListenPort, secrets: len(secrets), sources: len(sources)}
}

// quickstartOnPostgres saves the connections of backing where `olivares quickstart --postgres` keeps
// them in the data directory.
func quickstartOnPostgres(t *testing.T, backing communicationHTTPTestStore) {
	t.Helper()
	dir := filepath.Join(backing.dataDir, "postgres")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for role, file := range map[string]string{"app": backing.dsnFile, "owner": backing.ownerDSNFile, "admin": backing.adminDSNFile} {
		dsn, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, role+".dsn"), dsn, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestHostCommandsUseWhatTheServiceRunsWith: on a package install the commands of the guides name
// the data directory only. The env file of the service names its audit key and, on PostgreSQL, its
// store and the three roles it is opened with; the data directory still holds the store and the key
// of the first start. A quickstart keeps the connections in the data directory. Each command works on the store of the service, and the audit record of the
// organization still passes its verification. On PostgreSQL a running engine is the only writer:
// each change is refused with exit 5 beside it and nothing changes, and each read answers.
func TestHostCommandsUseWhatTheServiceRunsWith(t *testing.T) {
	for _, install := range []string{"sqlite", "postgres", "postgres quickstart"} {
		t.Run(install, func(t *testing.T) {
			isolateAuditVerifyTenant(t)
			engineName, quickstart := strings.CutSuffix(install, " quickstart")
			backing := consentBacking(t, engineName)
			operatorKey := "" // of a quickstart: the key of its data directory
			if quickstart {
				quickstartOnPostgres(t, backing)
			} else {
				if engineName == "postgres" {
					seedDataDir(t, backing.dataDir) // the first start, on SQLite
				}
				operatorKey = packageInstall(t, engineName, backing)
			}
			run := func(args []string) (string, error) {
				t.Setenv(envAuditKeyFile, "")
				defer t.Setenv(envAuditKeyFile, operatorKey) // as the service runs
				out, _, err := runLeafCLI(t, append(args, "--data-dir", backing.dataDir)...)
				return out, err
			}

			var tenant model.TenantID
			var before hostChanges
			t.Setenv(envAuditKeyFile, operatorKey)
			serveOn(t, engineName, backing, func(e *consentEstate) {
				e.setupRoot()
				tenant = e.createOrg("larkspur")
				e.onboard(tenant, hostCommandsPerson, auth.RoleOwner)
				before = e.hostChanges()
				if engineName == "sqlite" {
					return // only PostgreSQL knows that another engine is running
				}
				for _, args := range hostWrites(tenant) {
					if out, err := run(args); exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "nothing was changed") || out != "" {
						t.Errorf("%s beside a running engine = %q, %v (exit %d), want exit %d", strings.Join(args[:2], " "), out, err, exitcode.From(err), exitcode.Conflict)
					}
				}
				for _, args := range hostReads() {
					if out, err := run(args); err != nil {
						t.Errorf("%s beside a running engine = %q, %v", strings.Join(args, " "), out, err)
					}
				}
				if after := e.hostChanges(); after != before {
					t.Errorf("the refused commands changed %+v to %+v", before, after)
				}
			})

			for _, args := range append(hostWrites(tenant), hostReads()...) {
				if out, err := run(args); err != nil {
					t.Errorf("%s = %q, %v", strings.Join(args[:2], " "), out, err)
				}
			}
			if out, err := run([]string{"superadmin", "status"}); err != nil || !strings.Contains(out, "root@consent.test") {
				t.Errorf("superadmin status = %q, %v, want the administrator of the service", out, err)
			}

			serveOn(t, engineName, backing, func(e *consentEstate) {
				if got, want := e.hostChanges(), before.applied(); got != want {
					t.Errorf("the store of the service holds %+v, want %+v", got, want)
				}
				if err := e.eng.signer.CheckpointAll(context.Background(), e.eng.store); err != nil {
					t.Fatal(err)
				}
			})
			t.Setenv(envAuditKeyFile, "")
			report, _, err := runAuditVerifyCLIStderr(t, "--data-dir", backing.dataDir, "--tenant", tenant.String())
			assertAuditVerifyOK(t, report, err)
		})
	}
}

// TestHostCommandsTakeTheThreeRolesOfASplitDatabase: a server started by hand has no env file to
// read, so its commands take the --dsn, --owner-dsn and --admin-dsn it is started with. With the
// application role alone the store does not open.
func TestHostCommandsTakeTheThreeRolesOfASplitDatabase(t *testing.T) {
	isolateAuditVerifyTenant(t)
	backing := consentBacking(t, "postgres")
	var tenant model.TenantID
	var before hostChanges
	serveOn(t, "postgres", backing, func(e *consentEstate) {
		e.setupRoot()
		tenant = e.createOrg("larkspur")
		e.onboard(tenant, hostCommandsPerson, auth.RoleOwner)
		before = e.hostChanges()
	})
	app := []string{"--data-dir", backing.dataDir, "--engine", "postgres", "--dsn", backing.dsnRef(backing.dsnFile)}
	split := append(app[:len(app):len(app)], "--owner-dsn", backing.dsnRef(backing.ownerDSNFile), "--admin-dsn", backing.dsnRef(backing.adminDSNFile))
	password := hostWrites(tenant)[1]
	if out, _, err := runLeafCLI(t, append(password, app...)...); err == nil {
		t.Errorf("with the application role alone = %q, want a refusal", out)
	}
	for _, args := range hostWrites(tenant) {
		if out, _, err := runLeafCLI(t, append(args, split...)...); err != nil {
			t.Errorf("%s = %q, %v", strings.Join(args[:2], " "), out, err)
		}
	}
	serveOn(t, "postgres", backing, func(e *consentEstate) {
		if got, want := e.hostChanges(), before.applied(); got != want {
			t.Errorf("the store of the server holds %+v, want %+v", got, want)
		}
	})
}

// TestStoreKeyRotationReadsTheKeyOfTheService: when the store's key is named in the env file of the
// service, the rotation says that the key comes from there. It looked for the key file of the data
// directory, which seals nothing on such a server.
func TestStoreKeyRotationReadsTheKeyOfTheService(t *testing.T) {
	isolateAuditVerifyTenant(t)
	t.Setenv(secretStoreKeyEnv, "")
	dataDir := t.TempDir()
	_, setEnv := serverEnvEstate(t, dataDir)
	setEnv(secretStoreKeyEnv + "=" + base64.StdEncoding.EncodeToString(make([]byte, 32)) + "\n")
	_, _, err := runLeafCLI(t, append([]string{"keys", "rotate-store", "--data-dir", dataDir}, hostCommandsActor...)...)
	if exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "the store's key comes from "+secretStoreKeyEnv) {
		t.Errorf("keys rotate-store = %v (exit %d), want exit %d naming %s", err, exitcode.From(err), exitcode.Usage, secretStoreKeyEnv)
	}
}

// TestResetSealerReadsTheKeyOfTheService: a sealer key can be named in the env file of the service
// only. The command says so and makes no key file, which the engine would never read.
func TestResetSealerReadsTheKeyOfTheService(t *testing.T) {
	isolateAuditVerifyTenant(t)
	t.Setenv(totpSeedKeyEnv, "")
	dataDir := t.TempDir()
	_, setEnv := serverEnvEstate(t, dataDir)
	setEnv(totpSeedKeyEnv + "=" + base64.StdEncoding.EncodeToString(make([]byte, 32)) + "\n")
	_, _, err := runLeafCLI(t, append([]string{"keys", "reset-sealer", "--key", "totp", "--" + resetStoreConfirmFlag, "--data-dir", dataDir}, hostCommandsActor...)...)
	if exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "this node reads the key from "+totpSeedKeyEnv) {
		t.Errorf("keys reset-sealer = %v (exit %d), want exit %d naming %s", err, exitcode.From(err), exitcode.Conflict, totpSeedKeyEnv)
	}
	if path := filepath.Join(dataDir, totpSeedKeyFile); fileExistsAt(path) {
		t.Errorf("the refused command made %s", path)
	}
}

// TestLostKeysAreStartedOverInTheStoreOfTheService: the data directory of a server that runs on
// PostgreSQL still holds the SQLite store of its first start, and the commands name the data
// directory only. Beside the running engine each is refused and changes nothing. With it stopped,
// doctor names what the store of the service keeps under the lost keys, each command removes it from
// there, and the next start has both sealers.
func TestLostKeysAreStartedOverInTheStoreOfTheService(t *testing.T) {
	ctx := context.Background()
	isolateAuditVerifyTenant(t)
	t.Setenv(totpSeedKeyEnv, "")
	t.Setenv(secretStoreKeyEnv, "")
	backing := consentBacking(t, "postgres")
	seedDataDir(t, backing.dataDir) // the first start, on SQLite
	operatorKey := packageInstall(t, "postgres", backing)
	commands := []struct {
		args []string
		says string
	}{
		{[]string{"keys", "reset-store"}, "Removed 1 stored secret(s)"},
		{[]string{"keys", "reset-sealer", "--key", "totp"}, "Removed the authenticator app enrollment of 1 account(s)"},
	}
	run := func(args []string) (string, error) {
		t.Setenv(envAuditKeyFile, "")
		defer t.Setenv(envAuditKeyFile, operatorKey) // as the service runs
		out, _, err := runLeafCLI(t, append(append(args[:len(args):len(args)], "--"+resetStoreConfirmFlag, "--data-dir", backing.dataDir), hostCommandsActor...)...)
		return out, err
	}
	sealed := func(e *consentEstate) (secrets, enrollments int) {
		stored, err := e.eng.secretStore.List(ctx, auth.GlobalSecretScope)
		if err != nil {
			t.Fatal(err)
		}
		enrollments, err = auth.SealedTOTPFactors(ctx, e.eng.store)
		if err != nil {
			t.Fatal(err)
		}
		return len(stored), enrollments
	}

	t.Setenv(envAuditKeyFile, operatorKey)
	serveOn(t, "postgres", backing, func(e *consentEstate) {
		e.setupRoot()
		if r := e.do("PUT", "/v1/console/secrets", e.admin, "", map[string]any{"name": "lab/power-cut", "value": "sealed before the cut"}); r.code != 200 {
			t.Fatalf("store the secret = %d %s", r.code, r.raw)
		}
		root, found := e.userByEmail("root@consent.test")
		if !found {
			t.Fatal("no administrator")
		}
		now := (model.SystemClock{}).Now()
		if err := e.eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.TOTPCredentials().Create(ctx, model.TOTPCredential{AccountID: root.ID, SeedSealed: "v1:sealed-under-the-lost-key", Algorithm: "SHA1", Digits: 6, Period: 30, ConfirmedAt: &now})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{secretStoreKeyFile, totpSeedKeyFile} {
			if err := os.Truncate(filepath.Join(backing.dataDir, file), 0); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range commands {
			if out, err := run(c.args); exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "another node is serving this store") || out != "" {
				t.Errorf("%s beside a running engine = %q, %v (exit %d), want exit %d", strings.Join(c.args, " "), out, err, exitcode.From(err), exitcode.Conflict)
			}
		}
		if secrets, enrollments := sealed(e); secrets != 1 || enrollments != 1 {
			t.Errorf("the refused commands left %d secrets and %d enrollments, want 1 and 1", secrets, enrollments)
		}
	})

	doctor := func() doctorCheck {
		return doctorSealerKeys(ctx, doctorOptions{dataDir: backing.dataDir, engine: "sqlite"}, func(string) string { return "" })
	}
	if c := doctor(); c.Status != "fail" || !strings.Contains(c.Detail, "1 stored secret(s)") || !strings.Contains(c.Detail, "1 authenticator app enrollment(s)") {
		t.Errorf("doctor over the lost keys = %+v, want what the store of the service keeps under them", c)
	}
	for _, c := range commands {
		if out, err := run(c.args); err != nil || !strings.Contains(out, c.says) {
			t.Errorf("%s = %q, %v, want %q", strings.Join(c.args, " "), out, err, c.says)
		}
	}
	if c := doctor(); c.Status != "pass" {
		t.Errorf("doctor over the new keys = %+v, want pass", c)
	}
	serveOn(t, "postgres", backing, func(e *consentEstate) {
		if secrets, enrollments := sealed(e); secrets != 0 || enrollments != 0 {
			t.Errorf("the store of the service holds %d secrets and %d enrollments of the lost keys, want none", secrets, enrollments)
		}
		if !e.eng.secretStore.SealerWired() {
			t.Error("no secret store sealer after reset-store")
		}
		if key, err := readAEADKeyFile(filepath.Join(backing.dataDir, totpSeedKeyFile)); err != nil || len(key) != 32 {
			t.Errorf("the new key of the enrollments: %v", err)
		}
	})
}

// TestHostChangesNeedATrustedConfiguration: an env file that another account could have written, or
// that this one cannot read, is not used, so a command does not know the store and the keys of the
// service. One that changes them is refused with exit 5 and changes nothing, no key file is written,
// and one that only reads says that it did not use the file. A command whose flags name the store
// runs.
func TestHostChangesNeedATrustedConfiguration(t *testing.T) {
	for why, c := range map[string]struct {
		fault string
		spoil func(envFile string) error
	}{
		"it is a symbolic link": {"is not trusted", func(envFile string) error {
			if err := os.Rename(envFile, envFile+".real"); err != nil {
				return err
			}
			return os.Symlink(envFile+".real", envFile)
		}},
		"it is writable by group or others (mode 0660)": {"is not trusted", func(envFile string) error { return os.Chmod(envFile, 0o660) }},
		"permission denied":                             {"cannot be read", func(envFile string) error { return os.Chmod(envFile, 0) }},
		"token too long": {"cannot be read", func(envFile string) error {
			return os.WriteFile(envFile, []byte("OLIVARES_PUBLIC_URL="+strings.Repeat("x", bufio.MaxScanTokenSize)+"\n"), 0o600)
		}},
	} {
		t.Run(why, func(t *testing.T) {
			if why == "permission denied" && os.Geteuid() == 0 {
				t.Skip("root reads a file of any mode")
			}
			isolateAuditVerifyTenant(t)
			t.Setenv(secretStoreKeyEnv, "")
			backing := consentBacking(t, "sqlite")
			operatorKey := packageInstall(t, "sqlite", backing)
			envFile := installConfigFor(backing.dataDir)
			if err := c.spoil(envFile); err != nil {
				t.Fatal(err)
			}
			t.Setenv(envAuditKeyFile, operatorKey) // as the service runs
			var tenant model.TenantID
			var before hostChanges
			serveOn(t, "sqlite", backing, func(e *consentEstate) {
				e.setupRoot()
				tenant = e.createOrg("larkspur")
				e.onboard(tenant, hostCommandsPerson, auth.RoleOwner)
				before = e.hostChanges()
			})
			keys := func() string {
				names, err := filepath.Glob(filepath.Join(backing.dataDir, "*.key*"))
				if err != nil {
					t.Fatal(err)
				}
				return strings.Join(names, " ")
			}
			keysBefore := keys()

			at := []string{"--data-dir", backing.dataDir}
			changes := append(hostWrites(tenant),
				append([]string{"keys", "rotate-store"}, hostCommandsActor...),
				append([]string{"keys", "reset-store", "--" + resetStoreConfirmFlag}, hostCommandsActor...),
				append([]string{"keys", "rotate-totp"}, hostCommandsActor...),
				append([]string{"keys", "rotate-erasure"}, hostCommandsActor...),
				append([]string{"keys", "reset-sealer", "--key", "totp", "--" + resetStoreConfirmFlag}, hostCommandsActor...),
			)
			for _, args := range changes {
				out, _, err := runLeafCLI(t, append(args, at...)...)
				if exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), envFile+" "+c.fault+": ") || !strings.Contains(err.Error(), why+"; nothing was changed") || out != "" {
					t.Errorf("%s = %q, %v (exit %d), want exit %d naming the file", strings.Join(args[:2], " "), out, err, exitcode.From(err), exitcode.Conflict)
				}
			}
			for _, args := range [][]string{{"superadmin", "status"}, {"secrets", "ls"}, {"sources", "ls"}} {
				if _, stderr, err := runLeafCLI(t, append(args, at...)...); err != nil || !strings.Contains(stderr, envFile+" was not used: ") || !strings.Contains(stderr, why) {
					t.Errorf("%s = %v, standard error %q, want an answer that names the file", strings.Join(args, " "), err, stderr)
				}
			}
			if after := keys(); after != keysBefore {
				t.Errorf("the refused commands left the keys %s, want %s", after, keysBefore)
			}
			serveOn(t, "sqlite", backing, func(e *consentEstate) {
				if after := e.hostChanges(); after != before {
					t.Errorf("the refused commands changed %+v to %+v", before, after)
				}
			})

			for _, args := range hostWrites(tenant) {
				if out, _, err := runLeafCLI(t, append(append(args, at...), "--engine", "sqlite")...); err != nil {
					t.Errorf("%s with the store named = %q, %v", strings.Join(args[:2], " "), out, err)
				}
			}
			serveOn(t, "sqlite", backing, func(e *consentEstate) {
				if got, want := e.hostChanges(), before.applied(); got != want {
					t.Errorf("with the store named the commands left %+v, want %+v", got, want)
				}
			})
		})
	}
}
