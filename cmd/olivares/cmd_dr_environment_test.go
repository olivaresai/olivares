// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The execution-environment identity binds each provider account to the server it was
// registered on (providerprofiles.go; modules/sessions refuses a profile whose environment
// is not this node's). A restore is the same server moved: the backup carries the
// identity sealed, and the restored server keeps it, so its accounts and their sessions
// work there as they did. Measured before this file (int-13b, a41a60e3): a session from
// the backup answered «provider profile belongs to another execution environment» (409).

// environmentOf seeds nothing: it reads the identity serve generated in dir, or
// generates it as serve does on its first boot.
func environmentOf(t *testing.T, dir string) string {
	t.Helper()
	ref, err := resolveExecutionEnvironmentRef(dir, true, func(string) string { return "" }, nil, true)
	if err != nil || ref == "" {
		t.Fatalf("execution environment of %s: %q, %v", dir, ref, err)
	}
	return ref
}

// backedUpEstate is a seeded data dir with its identity, and its bundle.
func backedUpEstate(t *testing.T) (src, ref, bundle, pf string) {
	t.Helper()
	clearSealerKeyEnv(t)
	t.Setenv(envExecutionEnvironmentID, "")
	src = filepath.Join(t.TempDir(), "first-server")
	seedDataDir(t, src)
	ref = environmentOf(t, src)
	pf = l3Passphrase(t)
	bundle = filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	return src, ref, bundle, pf
}

const restoredIdentitySentence = "this server now carries the identity of the server that took the backup"

func TestDRRestoreKeepsTheExecutionEnvironmentOfTheServerThatTookTheBackup(t *testing.T) {
	src, ref, bundle, pf := backedUpEstate(t)
	for name, dst := range map[string]string{
		"a second, clean server": filepath.Join(t.TempDir(), "second-server"),
		// The same host after its data directory was lost: restored where it was.
		"the same server, data directory lost": src,
	} {
		t.Run(name, func(t *testing.T) {
			if dst == src {
				if err := os.RemoveAll(src); err != nil {
					t.Fatal(err)
				}
			}
			out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf)
			if err != nil {
				t.Fatalf("restore: %v\n%s", err, out)
			}
			got, err := readExecutionEnvironmentFile(filepath.Join(dst, executionEnvironmentFile))
			if err != nil || got != ref {
				t.Fatalf("the restored server's execution environment = %q (%v), want the backed-up server's %q", got, err, ref)
			}
			if info, err := os.Stat(filepath.Join(dst, executionEnvironmentFile)); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("restored identity file mode = %v (%v), want 0600", info.Mode().Perm(), err)
			}
			if !strings.Contains(out, restoredIdentitySentence) || !strings.Contains(out, "must not keep running beside it") {
				t.Fatalf("the restore does not say the server took the backed-up server's identity:\n%s", out)
			}
			if strings.Contains(out, ref) {
				t.Fatalf("the restore printed the identity itself:\n%s", out)
			}
		})
	}
}

// TestDRBackupSealsTheExecutionEnvironment: the identity is in the bundle only as a
// member sealed under the backup key, never in clear and never in what inspect prints.
func TestDRBackupSealsTheExecutionEnvironment(t *testing.T) {
	_, ref, bundle, _ := backedUpEstate(t)
	members := bundleMembers(t, bundle)
	if _, ok := members["keys/"+executionEnvironmentFile+".enc"]; !ok {
		t.Fatalf("the bundle carries no sealed execution environment; members: %v", memberNames(members))
	}
	for name, data := range members {
		if bytes.Contains(data, []byte(ref)) {
			t.Fatalf("bundle member %s holds the execution environment in clear", name)
		}
	}
	out, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	if strings.Contains(out, ref) {
		t.Fatalf("dr inspect printed the execution environment:\n%s", out)
	}
}

// TestDRRestoreWithTheWrongKeyWritesNoIdentity: without the backup key nothing of the
// bundle, the identity included, reaches the target.
func TestDRRestoreWithTheWrongKeyWritesNoIdentity(t *testing.T) {
	_, _, bundle, _ := backedUpEstate(t)
	wrong := filepath.Join(t.TempDir(), "wrong")
	if err := os.WriteFile(wrong, []byte("not the passphrase"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "second-server")
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", wrong); err == nil {
		t.Fatalf("a restore with the wrong passphrase succeeded:\n%s", out)
	}
	entries, err := os.ReadDir(dst)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("a refused restore wrote into the target: %v", entries)
	}
}

// TestDRRestoreRefusesToMergeTwoExecutionEnvironments: a target that already has its own
// identity and a provider account bound to it is another server in use. Taking the
// backed-up identity would leave that account bound to an identity nothing carries any
// more: the restore refuses, says why, and changes nothing, even when forced.
func TestDRRestoreRefusesToMergeTwoExecutionEnvironments(t *testing.T) {
	_, ref, bundle, pf := backedUpEstate(t)
	dst := filepath.Join(t.TempDir(), "server-in-use")
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	own := environmentOf(t, dst)
	if own == ref {
		t.Fatal("two generated identities are equal")
	}
	storePath := filepath.Join(dst, "olivares.db")
	accountsIn(t, storePath, own)
	before, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
		"--force", "--operator", "it@example.invalid", "--reason", "merge probe")
	if err == nil {
		t.Fatalf("a restore over a server with its own identity and a provider account succeeded:\n%s", out)
	}
	for _, want := range []string{"its own execution-environment identity", "1 provider account", "never merges"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not say %q: %v", want, err)
		}
	}
	if got, _ := readExecutionEnvironmentFile(filepath.Join(dst, executionEnvironmentFile)); got != own {
		t.Fatalf("the refused restore changed the target's identity to %q", got)
	}
	after, err := os.ReadFile(storePath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the refused restore changed the target's store (%v)", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dst, "*.pre-restore-*")); len(left) != 0 {
		t.Fatalf("the refused restore moved files aside: %v", left)
	}
}

// TestDRForcedRestoreOntoAServerWithoutAccountsTakesTheBackedUpIdentity: a server that
// only booted once (an installed service starts by itself) has an identity of its own
// and no provider account. A forced, declared restore gives it the backed-up identity and
// keeps its own beside it, as it does every file it replaces.
func TestDRForcedRestoreOntoAServerWithoutAccountsTakesTheBackedUpIdentity(t *testing.T) {
	_, ref, bundle, pf := backedUpEstate(t)
	dst := filepath.Join(t.TempDir(), "booted-once")
	seedDataDir(t, dst)
	own := environmentOf(t, dst)
	out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
		"--force", "--operator", "it@example.invalid", "--reason", "replace the test install")
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if got, _ := readExecutionEnvironmentFile(filepath.Join(dst, executionEnvironmentFile)); got != ref {
		t.Fatalf("the restored identity = %q, want the backed-up %q", got, ref)
	}
	kept, _ := filepath.Glob(filepath.Join(dst, executionEnvironmentFile+".pre-restore-*"))
	if len(kept) != 1 {
		t.Fatalf("the server's own identity was not kept aside: %v", kept)
	}
	if prior, _ := readExecutionEnvironmentFile(kept[0]); prior != own {
		t.Fatalf("the identity kept aside = %q, want the server's own %q", prior, own)
	}
}

// TestDRRestoreOfABundleWithoutAnIdentitySaysWhatHappensToItsAccounts: a bundle taken by
// a release that did not carry the identity restores as before, and the restore says in
// one sentence what that means for the accounts it brings back.
func TestDRRestoreOfABundleWithoutAnIdentitySaysWhatHappensToItsAccounts(t *testing.T) {
	clearSealerKeyEnv(t)
	t.Setenv(envExecutionEnvironmentID, "")
	src := filepath.Join(t.TempDir(), "older-server")
	seedDataDir(t, src)
	// A bundle without the identity, as an older release wrote every bundle: here the
	// variable supplies the identity, so the data dir holds no file to carry.
	if err := os.Remove(filepath.Join(src, executionEnvironmentFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	t.Setenv(envExecutionEnvironmentID, "xenv_supplied-by-the-variable")
	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "older.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	if _, ok := bundleMembers(t, bundle)["keys/"+executionEnvironmentFile+".enc"]; ok {
		t.Fatal("a server without an identity file produced a bundle that carries one")
	}
	t.Setenv(envExecutionEnvironmentID, "")
	dst := filepath.Join(t.TempDir(), "second-server")
	out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf)
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if !strings.Contains(out, "carries no execution-environment identity") {
		t.Fatalf("the restore of a bundle without an identity does not say what happens to its accounts:\n%s", out)
	}
	if strings.Contains(out, restoredIdentitySentence) {
		t.Fatalf("the restore claims an identity the bundle does not carry:\n%s", out)
	}
}

// accountsIn writes a store holding one active provider account bound to env, the only
// rows the restore's probe reads.
func accountsIn(t *testing.T, path, env string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // test store
	for _, stmt := range []string{
		"CREATE TABLE sessions_provider_profile (environment_ref TEXT NOT NULL, state TEXT NOT NULL)",
		"INSERT INTO sessions_provider_profile VALUES ('" + env + "', 'active'), ('another-node', 'active'), ('" + env + "', 'retired')",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
}

func bundleMembers(t *testing.T, bundle string) map[string][]byte {
	t.Helper()
	f, err := os.Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // read-only
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out[h.Name] = data
	}
}

func memberNames(m map[string][]byte) []string {
	var names []string
	for name := range m {
		names = append(names, name)
	}
	return names
}

func TestDRRestoreRefusesWhenTheServersOverrideNamesAnotherIdentity(t *testing.T) {
	_, source, bundle, pf := backedUpEstate(t)
	for _, stale := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty target", true: "stale file"}[stale], func(t *testing.T) {
			dst := t.TempDir()
			if stale {
				if err := os.WriteFile(filepath.Join(dst, executionEnvironmentFile), []byte(source), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv(envExecutionEnvironmentID, "xenv_target-override")
			out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
				"--force", "--operator", "it@example.invalid", "--reason", "replace test install")
			effective, resolveErr := resolveExecutionEnvironmentRef(dst, true, os.Getenv, nil, true)
			if resolveErr != nil || effective != "xenv_target-override" {
				t.Fatalf("serve resolver: %q, %v", effective, resolveErr)
			}
			if err == nil {
				t.Fatal("restore succeeded and claimed the source identity, but serve resolves the target deployment override")
			}
			if !strings.Contains(err.Error(), envExecutionEnvironmentID) {
				t.Fatalf("refusal must name the override: %v", err)
			}
			entries, readErr := os.ReadDir(dst)
			want := 0
			if stale {
				want = 1
			}
			if readErr != nil || len(entries) != want || strings.Contains(out, restoredIdentitySentence) {
				t.Fatalf("refused restore wrote or claimed success: %v, %v", entries, readErr)
			}
		})
	}
}

func TestDRRestoreRefusesAnUnreadableTargetOrMalformedIdentity(t *testing.T) {
	_, _, bundle, pf := backedUpEstate(t)
	for _, malformed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unreadable store", true: "malformed identity"}[malformed], func(t *testing.T) {
			dst := t.TempDir()
			environmentOf(t, dst)
			path := filepath.Join(dst, "olivares.db")
			if malformed {
				path = filepath.Join(dst, executionEnvironmentFile)
			}
			before := []byte("not a usable database or identity |")
			if err := os.WriteFile(path, before, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
				"--force", "--operator", "it@example.invalid", "--reason", "replace test install")
			if err == nil {
				t.Fatal("unreadable target accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("refusal changed target")
			}
		})
	}
}

func TestDRRestoreRefusesAnOccupiedPostgresExecutionEnvironment(t *testing.T) {
	pg := newPGFixture(t, "environment")
	dst := t.TempDir()
	own := environmentOf(t, dst)
	pg.exec(t, "CREATE TABLE sessions_provider_profile (environment_ref TEXT NOT NULL, state TEXT NOT NULL)")
	pg.exec(t, "INSERT INTO sessions_provider_profile VALUES ('"+own+"', 'active')")
	err := checkRestoreEnvironment(t.Context(), drFlags{dataDir: dst, engineKind: "postgres", adminDSN: pg.dsn}, "xenv_source")
	if err == nil || !strings.Contains(err.Error(), "never merges") {
		t.Fatalf("occupied target refusal: %v", err)
	}
	if pg.count(t, "SELECT count(*) FROM sessions_provider_profile") != 1 {
		t.Fatal("refusal changed accounts")
	}
	if got := environmentOf(t, dst); got != own {
		t.Fatal("refusal changed identity")
	}
}

// A restore is this server moved, and onto another data directory too. A profile on a tool's
// own login keeps its homes in the data directory (the tool's login folder and the profile's
// home), and its sessions store those paths. The restore puts both folders back in the new data
// directory, brings the store back as the backup holds it, and names the folders it moved
// (restoredHomesMarker); the restored server's first serving start moves the paths the store
// names with them, so its profile names its homes where they are and its sessions resume there.
// Measured before (scripts/userspace/upgrade.py's first-release backup and restore, SQLite and
// PostgreSQL): the restored server still named the first server's data directory, and the
// session answered 409 «the run's persisted home does not match its profile».
func TestDRRestoreOntoAnotherDataDirectoryMovesTheSessionsHomes(t *testing.T) {
	clearSealerKeyEnv(t)
	t.Setenv(envExecutionEnvironmentID, "")
	src := filepath.Join(t.TempDir(), "first-server")
	seedDataDir(t, src)
	environmentOf(t, src)
	tenant, before := ownLoginProfileIn(t, src)
	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	dst := filepath.Join(t.TempDir(), "second-server")
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	// The restore brings the store back as the backup holds it, and names what it moved.
	if got := profileOn(t, dst, tenant, before.Ref, false); got.ConfigHome != before.ConfigHome || got.UserHome != before.UserHome {
		t.Fatalf("the restore changed the stored homes to (%q, %q), want the backup's (%q, %q)", got.ConfigHome, got.UserHome, before.ConfigHome, before.UserHome)
	}
	record, err := os.ReadFile(filepath.Join(dst, "restored-homes.pending"))
	if err != nil || !bytes.Contains(record, []byte(`"from"`)) {
		t.Fatalf("the restore names no subtree it moved (%v): %s", err, record)
	}

	from, err := filepath.EvalSymlinks(src)
	if err != nil {
		t.Fatal(err)
	}
	to, err := filepath.EvalSymlinks(dst)
	if err != nil {
		t.Fatal(err)
	}
	after := profileOn(t, dst, tenant, before.Ref, true) // the restored server's first serving start
	for name, homes := range map[string][2]string{
		"config_home": {before.ConfigHome, after.ConfigHome},
		"user_home":   {before.UserHome, after.UserHome},
	} {
		rel, err := filepath.Rel(from, homes[0])
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatalf("the profile's %s %q is not in the first server's data directory %q", name, homes[0], from)
		}
		if want := filepath.Join(to, rel); homes[1] != want {
			t.Fatalf("after the first start the restored profile's %s = %q, want %q", name, homes[1], want)
		}
		if info, err := os.Stat(filepath.Join(homes[1], "fixture")); err != nil || !info.Mode().IsRegular() {
			t.Fatalf("the restored profile's %s %q does not hold what the first server's did: %v", name, homes[1], err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dst, "restored-homes.pending")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the restore's record of the moved subtrees is still there after the start moved them: %v", err)
	}
}

// ownLoginProfileIn adds, on the server of dir, a Claude Code profile on the tool's own login
// with the homes the product gives one (a file in each), and returns its tenant and the profile.
func ownLoginProfileIn(t *testing.T, dir string) (model.TenantID, sessions.ProviderProfile) {
	t.Helper()
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	ctx := context.Background()
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	tenant := acmeTenantOf(t, eng)
	prof, err := eng.sessionsMod.CreateProfile(ctx, tenant, sessions.CreateProfileInput{
		Driver: "claude", DisplayName: "Own login", AuthSource: sessions.AuthSourceAccountHome,
	})
	if err != nil {
		_ = eng.Close()
		t.Fatalf("create the profile: %v", err)
	}
	for _, home := range []string{prof.ConfigHome, prof.UserHome} {
		if err := os.WriteFile(filepath.Join(home, "fixture"), []byte("kept\n"), 0o600); err != nil {
			_ = eng.Close()
			t.Fatal(err)
		}
	}
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		_ = eng.Close()
		t.Fatalf("checkpoint: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return tenant, prof
}

// profileOn reads the profile ref of tenant on the server of dir: with serve, as the server's
// serving start leaves it (its modules started).
func profileOn(t *testing.T, dir string, tenant model.TenantID, ref string, serve bool) sessions.ProviderProfile {
	t.Helper()
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", ServeMode: serve})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() {
		if err := eng.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	}()
	prof, err := eng.sessionsMod.GetProfile(ctx, tenant, ref)
	if err != nil {
		t.Fatalf("read the restored profile: %v", err)
	}
	return prof
}

// acmeTenantOf is the tenant of the organization seedDataDir makes.
func acmeTenantOf(t *testing.T, eng *engine) model.TenantID {
	t.Helper()
	var tenant model.TenantID
	if err := eng.store.System(context.Background(), func(sys store.SystemScope) error {
		orgs, _, err := sys.ListOrgsVisible(context.Background())
		for _, o := range orgs {
			if o.Slug == "acme" {
				tenant = o.TenantID
			}
		}
		return err
	}); err != nil || tenant.IsZero() {
		_ = eng.Close()
		t.Fatalf("the seeded organization: %v", err)
	}
	return tenant
}
