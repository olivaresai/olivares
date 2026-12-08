// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// isolateAuditVerifyTenant leaves `audit verify` no tenant from the environment or a saved
// sign-in, as on a fresh package installation.
func isolateAuditVerifyTenant(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", "")
	t.Setenv("OLIVARES_TENANT", "")
	t.Setenv("OLIVARES_HOOK_PEP_TENANT", "")
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "missing-config.yaml"))
}

// seededAuditDataDir is an empty private data directory for seedVerifiedAuditInstall,
// which copies the seeded installation into a directory that exists.
func seededAuditDataDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runAuditVerifyCLIStderr(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := newAuditCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(append([]string{"verify"}, args...))
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

// Measured on Community 1.0.0 (Debian 13 package): `olivares audit verify`,
// the command the README names for the signed record, exited 2 «tenant required» on an
// installation that holds one organization. It verifies that organization now, and says
// which on stderr so the JSON report on stdout is unchanged.
func TestAuditVerifyWithoutTenantVerifiesTheOnlyOrganization(t *testing.T) {
	dir := seededAuditDataDir(t)
	tenant := seedVerifiedAuditInstall(t, dir)
	isolateAuditVerifyTenant(t)

	out, stderr, err := runAuditVerifyCLIStderr(t, "--data-dir", dir, "--strict")
	assertAuditVerifyOK(t, out, err)
	if !strings.Contains(stderr, tenant.String()) || !strings.Contains(stderr, "only organization") {
		t.Fatalf("stderr must say which organization was verified, got %q", stderr)
	}
}

// With several organizations nothing is guessed: the refusal stays a usage error (exit 2)
// and names each organization, so the next command can be typed from it.
func TestAuditVerifyWithoutTenantNamesTheOrganizationsWhenThereAreSeveral(t *testing.T) {
	dir := seededAuditDataDir(t)
	first := seedVerifiedAuditInstall(t, dir)
	ctx := context.Background()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: discardLog()})
	if err != nil {
		t.Fatalf("boot seeded install: %v", err)
	}
	var second model.Org
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		var e error
		second, e = sys.CreateOrg(ctx, model.Org{Name: "Second Org", Slug: "second-org", Status: model.StatusActive})
		return e
	}); err != nil {
		t.Fatalf("create the second organization: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	isolateAuditVerifyTenant(t)

	_, _, err = runAuditVerifyCLIStderr(t, "--data-dir", dir)
	if err == nil {
		t.Fatal("audit verify chose a tenant among several organizations")
	}
	if code := exitcode.From(err); code != exitcode.Usage {
		t.Fatalf("exit = %d, want %d (usage): %v", code, exitcode.Usage, err)
	}
	for _, want := range []string{"tenant required", "2 organizations", first.String(), second.TenantID.String(), "Second Org"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not name %q", err.Error(), want)
		}
	}
}

// An installation that has no organization yet (first-boot setup not done) has nothing
// to choose: the refusal says so instead of the bare «tenant required».
func TestAuditVerifyWithoutTenantBeforeTheFirstOrganization(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: discardLog()})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	isolateAuditVerifyTenant(t)

	_, _, err = runAuditVerifyCLIStderr(t, "--data-dir", dir)
	if code := exitcode.From(err); code != exitcode.Usage {
		t.Fatalf("exit = %d, want %d (usage): %v", code, exitcode.Usage, err)
	}
	if !strings.Contains(err.Error(), "no organization yet") {
		t.Fatalf("refusal %q does not say the installation has no organization yet", err)
	}
}

// Without --tenant, `audit verify` looks for the installation's only organization. Only an
// installation that is not there (no data directory, or no store in it) gets the refusal a
// missing tenant always had; every other refusal is the one --tenant gets, with its exit
// code and its words: the data directory's owner, a signing key that is corrupt,
// unreadable or missing, a store flag SQLite does not take. (The Business custody
// refusals, exit 9, are held in TestCommunityAuditVerifyRefusesBusinessCustodyWithEditionExit.)
// A PostgreSQL store, which cannot list its organizations offline, says so.
func TestAuditVerifyWithoutTenantRefusesWithItsCause(t *testing.T) {
	for _, tc := range []struct {
		name    string
		nonRoot bool // permission bits bind the account
		setup   func(t *testing.T, dir string) []string
	}{
		{name: "the data directory belongs to another account", setup: func(t *testing.T, _ string) []string {
			asAnotherAccount(t)
			return nil
		}},
		{name: "a corrupt signing key", setup: func(t *testing.T, dir string) []string {
			if err := os.WriteFile(filepath.Join(dir, "audit-signing.key"), []byte("not a key\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{name: "an unreadable signing key", nonRoot: true, setup: func(t *testing.T, dir string) []string {
			if err := os.Chmod(filepath.Join(dir, "audit-signing.key"), 0o000); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{name: "no signing key beside the store", setup: func(t *testing.T, dir string) []string {
			if err := os.Remove(filepath.Join(dir, "audit-signing.key")); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{name: "--owner-dsn on SQLite", setup: func(*testing.T, string) []string {
			return []string{"--owner-dsn", "postgres://olivares@127.0.0.1/olivares"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.nonRoot && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("requires a non-root POSIX account to meet permission denied on a mode 0000 file")
			}
			dir := seededAuditDataDir(t)
			tenant := seedVerifiedAuditInstall(t, dir)
			isolateAuditVerifyTenant(t)
			args := append([]string{"--data-dir", dir}, tc.setup(t, dir)...)

			_, _, want := runAuditVerifyCLIStderr(t, append(slices.Clone(args), "--tenant", tenant.String())...)
			if want == nil {
				t.Fatal("audit verify --tenant was not refused")
			}
			_, _, got := runAuditVerifyCLIStderr(t, args...)
			if got == nil || exitcode.From(got) != exitcode.From(want) || got.Error() != want.Error() {
				t.Fatalf("without --tenant: %v (exit %d); with --tenant: %v (exit %d)",
					got, exitcode.From(got), want, exitcode.From(want))
			}
			if strings.Contains(got.Error(), "tenant required") {
				t.Fatalf("refusal %q is the missing-tenant one", got)
			}
		})
	}

	for _, tc := range []struct {
		name string
		dir  func(t *testing.T) string
	}{
		{name: "no data directory", dir: func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") }},
		{name: "no store in the data directory", dir: func(t *testing.T) string { return t.TempDir() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateAuditVerifyTenant(t)
			_, _, err := runAuditVerifyCLIStderr(t, "--data-dir", tc.dir(t))
			if exitcode.From(err) != exitcode.Usage || err.Error() != errTenantRequired().Error() {
				t.Fatalf("audit verify = %v (exit %d), want %q (exit %d)", err, exitcode.From(err), errTenantRequired(), exitcode.Usage)
			}
		})
	}

	t.Run("a PostgreSQL store", func(t *testing.T) {
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		_, err := auditVerifyOnlyTenant(cmd, unlistedOrgs{})
		if exitcode.From(err) != exitcode.Usage {
			t.Fatalf("exit = %d, want %d: %v", exitcode.From(err), exitcode.Usage, err)
		}
		for _, want := range []string{"tenant required", "PostgreSQL", "cannot list its organizations", "--tenant"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("refusal %v does not say %q", err, want)
			}
		}
	})
}

// unlistedOrgs is a store that does not list its organizations to an offline reader,
// as a PostgreSQL store answers (store.ErrEnumerationNotAuthoritative).
type unlistedOrgs struct{ store.DRReader }

func (unlistedOrgs) ListOrgs(context.Context) ([]model.Org, error) {
	return nil, store.ErrEnumerationNotAuthoritative
}
