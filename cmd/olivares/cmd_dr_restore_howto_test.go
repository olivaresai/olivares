// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The restore on a package install: the package starts the service at once,
// so the second machine already holds a new, empty server when IT restores the
// backup there. These tests run the how-to's own command against that state.

// restoreHowTo is the English how-to; every locale carries the same commands.
const restoreHowTo = "../../docs-site/src/content/docs/how-to/backup-and-restore.md"

// restoreEstate is a backup of a seeded server and a second data directory holding
// the new, empty server a package install starts.
type restoreEstate struct {
	bundle, pass, target string
}

func newRestoreEstate(t *testing.T) restoreEstate {
	t.Helper()
	prevVersion := version
	version = "1.9.0" // the manifest takes it; an unstamped binary's bundle is refused
	t.Cleanup(func() { version = prevVersion })

	src := t.TempDir()
	seedDataDir(t, src)
	e := restoreEstate{
		bundle: filepath.Join(t.TempDir(), "olivares-dr.drbundle"),
		pass:   filepath.Join(t.TempDir(), "pass"),
		target: t.TempDir(),
	}
	if err := os.WriteFile(e.pass, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", e.bundle, "--passphrase-file", e.pass); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	// The new, empty server the package's postinst starts on the second machine.
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{DataDir: e.target, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot the new server: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close the new server: %v", err)
	}
	prepareCompositionTestBoot(t)
	return e
}

// howToRestore is the SQLite restore of the how-to, as the words an operator types,
// with the bundle, the passphrase file and the data directory of e. It fails the
// test unless the block stops the service before the restore and starts it after.
func (e restoreEstate) howToRestore(t *testing.T) []string {
	t.Helper()
	commands := howToBlock(t, restoreHowTo, "dr restore", "--engine sqlite")
	var restore []string
	stopped, started := false, false
	for _, words := range commands {
		switch {
		case strings.Join(words, " ") == "sudo systemctl stop olivares":
			stopped = restore == nil
		case strings.Join(words, " ") == "sudo systemctl start olivares":
			started = restore != nil
		case len(words) > 3 && words[0] == "sudo" && words[1] == "olivares" && words[2] == "dr" && words[3] == "restore":
			restore = words[3:]
		}
	}
	if restore == nil || !stopped || !started {
		t.Fatalf("the how-to's SQLite restore must stop the service, restore as root and start it again; it reads %q", commands)
	}
	out := make([]string, 0, len(restore))
	for _, w := range restore {
		switch w {
		case "/var/backups/olivares/olivares-dr-<ts>.drbundle":
			w = e.bundle
		case "<your-dr-passphrase-file>":
			w = e.pass
		case "/var/lib/olivares":
			w = e.target
		}
		out = append(out, w)
	}
	return out
}

// howToBlock is the how-to's fenced block whose command (verb, as "dr restore")
// carries marker, split into commands and their words as a shell would.
func howToBlock(t *testing.T, path, verb, marker string) [][]string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range regexp.MustCompile("(?s)```bash\n(.*?)```").FindAllStringSubmatch(string(body), -1) {
		if !strings.Contains(block[1], verb) || !strings.Contains(block[1], marker) {
			continue
		}
		var commands [][]string
		for _, line := range strings.Split(strings.ReplaceAll(block[1], "\\\n", " "), "\n") {
			if words := shellWords(line); len(words) > 0 {
				commands = append(commands, words)
			}
		}
		return commands
	}
	t.Fatalf("%s: no bash block holds a %s carrying %q", path, verb, marker)
	return nil
}

// shellWords splits one command line into words: blanks separate them, double quotes
// and a command substitution $(…) group them, and # outside quotes starts a comment.
func shellWords(line string) []string {
	var words []string
	var cur strings.Builder
	inQuote, inWord, depth := false, false, 0
	prev := rune(0)
	for _, r := range line {
		switch {
		case !inQuote && r == '(' && prev == '$':
			depth++
			cur.WriteRune(r)
		case !inQuote && r == ')' && depth > 0:
			depth--
			cur.WriteRune(r)
		case depth > 0:
			cur.WriteRune(r)
		case r == '"':
			inQuote, inWord = !inQuote, true
		case !inQuote && r == '#' && !inWord:
			return words
		case !inQuote && (r == ' ' || r == '\t'):
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
		prev = r
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}

// estateFiles is every entry below dir, by inode.
// TestDRRestoreHowToIsOneCommandInEveryLocale: each locale of the how-to gives the
// same SQLite and PostgreSQL restores, and the same PostgreSQL backup, as the English
// one, and every flag they pass is one the command takes.
func TestDRRestoreHowToIsOneCommandInEveryLocale(t *testing.T) {
	pages, err := filepath.Glob("../../docs-site/src/content/docs/*/how-to/backup-and-restore.md")
	if err != nil || len(pages) == 0 {
		t.Fatalf("no translated how-to found (%v)", err)
	}
	for _, c := range []struct{ verb, marker string }{
		{"dr restore", "--engine sqlite"}, {"dr restore", "--engine postgres"}, {"dr backup", "--engine postgres"},
	} {
		want := howToBlock(t, restoreHowTo, c.verb, c.marker)
		for _, words := range want {
			if len(words) < 4 || words[1] != "olivares" {
				continue
			}
			cmd := drRestoreCmd()
			if c.verb == "dr backup" {
				cmd = drBackupCmd()
			}
			if err := cmd.ParseFlags(words[4:]); err != nil {
				t.Errorf("the how-to's %s %s does not parse: %v (%q)", c.marker, c.verb, err, words)
			}
		}
		for _, page := range pages {
			if body, err := os.ReadFile(page); err != nil || !lockTableForEveryMajor(string(body)) {
				t.Errorf("%s does not give the lock table setting %q for PostgreSQL 15, 16, 17 and 18 in one sentence (%v)", page, howToLockTable, err)
			}
			if got := howToBlock(t, page, c.verb, c.marker); strings.Join(flatWords(got), "\x00") != strings.Join(flatWords(want), "\x00") {
				t.Errorf("%s: the %s %s is %q, the English how-to's is %q", page, c.marker, c.verb, got, want)
			}
		}
	}
}

func flatWords(commands [][]string) []string {
	var out []string
	for _, c := range commands {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

// TestDRRestoreHowToRunsOnAPackageInstall: the how-to's restore, as written, replaces
// the new, empty server a package install started.
func TestDRRestoreHowToRunsOnAPackageInstall(t *testing.T) {
	e := newRestoreEstate(t)
	if out, err := runDR(t, e.howToRestore(t)...); err != nil {
		t.Fatalf("the how-to's restore does not run as written: %v\n%s", err, out)
	}
}

// howToPostgres is the how-to's PostgreSQL command (verb, as "dr backup") as root
// types it on a machine `olivares setup` configured with the postgres-prod profile:
// the connection files setup writes in /etc/olivares/secrets are this estate's, and
// the DBA connection file, the bundle, the passphrase file and the data directory
// are the test's. A placeholder the test does not know fails it, so a command the
// page gains is either run here or refused here.
func howToPostgres(t *testing.T, verb string, f *pgSplitFixture, dataDir, bundle, pass, dba string) []string {
	t.Helper()
	secrets := t.TempDir()
	for name, dsn := range map[string]string{"app.dsn": f.appDSN, "owner.dsn": f.ownerDSN, "admin.dsn": f.adminDSN} {
		if err := os.WriteFile(filepath.Join(secrets, name), []byte(dsn+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var command []string
	for _, words := range howToBlock(t, restoreHowTo, verb, "--engine postgres") {
		if len(words) > 3 && words[0] == "sudo" && words[1] == "olivares" && strings.Join(words[2:4], " ") == verb {
			command = words[3:]
		}
	}
	if command == nil {
		t.Fatalf("the how-to's PostgreSQL %s does not run olivares as root", verb)
	}
	out := make([]string, 0, len(command))
	for _, w := range command {
		switch {
		case w == "/var/lib/olivares":
			w = dataDir
		case w == "<your-dr-passphrase-file>":
			w = pass
		case w == "file:<dba-dsn-file>":
			w = "file:" + dba
		// The backup writes the bundle where the verify and the restore read it.
		case strings.HasPrefix(w, "/var/backups/olivares/olivares-pg-") && strings.HasSuffix(w, ".drbundle"):
			w = bundle
		case strings.HasPrefix(w, "file:/etc/olivares/secrets/"):
			name := strings.TrimPrefix(w, "file:/etc/olivares/secrets/")
			if _, err := os.Stat(filepath.Join(secrets, name)); err != nil {
				t.Fatalf("the how-to's PostgreSQL %s names %s, which postgres-prod setup does not write", verb, w)
			}
			w = "file:" + filepath.Join(secrets, name)
		case strings.HasPrefix(w, "file:") || strings.HasPrefix(w, "/") || strings.HasSuffix(w, "-file>"):
			t.Fatalf("the how-to's PostgreSQL %s has a path the test cannot place: %q", verb, w)
		}
		out = append(out, w)
	}
	return out
}

// howToLockTable is the server setting the how-to has IT make before a PostgreSQL
// restore that replaces the new server's estate, on every supported major.
const howToLockTable = "max_locks_per_transaction = 256"

// The four majors in a row, as every language writes them, and where a sentence ends (the
// dot of postgresql.conf does not end one).
var (
	everyMajorInARow = regexp.MustCompile(`15\D{1,8}16\D{1,8}17\D{1,8}18`)
	sentenceEnd      = regexp.MustCompile(`[.:;] |[。：；]`)
)

// lockTableForEveryMajor reports whether page gives the lock table setting, and each
// sentence that gives it names the four supported majors.
func lockTableForEveryMajor(page string) bool {
	found := false
	for _, sentence := range sentenceEnd.Split(strings.Join(strings.Fields(page), " "), -1) {
		if strings.Contains(sentence, "`"+howToLockTable+"`") {
			if !everyMajorInARow.MatchString(sentence) {
				return false
			}
			found = true
		}
	}
	return found
}

// howToLockTableEveryMajor is how the how-to says that setting is for every supported
// major: the stock lock table no longer holds the replacement's one transaction on 15,
// 16 or 17 either, now that the schema has grown.
const howToLockTableEveryMajor = "On PostgreSQL 15, 16, 17 and 18, set `" + howToLockTable + "`"

// TestDRPostgresHowToRunsAsWritten is journey 1 step 7 on PostgreSQL: the how-to's
// backup, as written, on a postgres-prod estate (owner and application roles split,
// the tenant inventory installed by setup), then its restore, as written, on a
// second postgres-prod machine whose package already started a new, empty server.
// The original administrator signs in to the restored estate. Each supported major
// runs on a server as a distribution installs it (initdb's defaults), with the one
// setting the how-to has IT make first: the stock lock table cannot hold the
// replacement's one transaction on any supported major.
func TestDRPostgresHowToRunsAsWritten(t *testing.T) {
	if body, err := os.ReadFile(restoreHowTo); err != nil || !strings.Contains(strings.Join(strings.Fields(string(body)), " "), howToLockTableEveryMajor) {
		t.Fatalf("the how-to does not tell IT %q before the restore (%v)", howToLockTableEveryMajor, err)
	}
	for _, major := range pitrMajors {
		t.Run(fmt.Sprintf("PostgreSQL %d", major), func(t *testing.T) {
			bin := pitrBinDir(t, major)
			server := startCluster(t, major, bin, filepath.Join(t.TempDir(), "server"), howToLockTable)
			server.useMajor()
			t.Setenv(pgProbeDSN, server.superDSN())
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			postgresHowToRoundTrip(t)
		})
	}
}

// postgresRestoreAsRoot, where the system has file owners (cmd_dr_restore_owner_test.go),
// makes the restore that follows run as root over dataDir, owned by the engine's account, and
// returns the check of what it left there.
var postgresRestoreAsRoot func(t *testing.T, dataDir string) (check func())

func postgresHowToRoundTrip(t *testing.T) {
	stampVersion(t)
	super := strings.TrimSpace(os.Getenv(pgProbeDSN))
	src := newPGSplitFixture(t, "howto_src", true)
	// postgres-prod setup provisions the roles and installs the tenant inventory;
	// the service then boots on them.
	setupMachine := func(f *pgSplitFixture, dataDir string) *engine {
		t.Helper()
		f.seed(t, dataDir)
		if _, err := coreengine.ProvisionPostgres(t.Context(), super, store.PgProvisionSpec{Database: f.db, App: store.PgRole{Name: f.appRole}, Owner: store.PgRole{Name: f.ownerRole}, InstallDirectoryInventory: true}, true); err != nil {
			t.Fatal(err)
		}
		prepareCompositionTestBoot(t)
		eng, err := boot(t.Context(), bootConfig{DataDir: dataDir, Engine: "postgres", DSN: f.appDSN, OwnerDSN: f.ownerDSN, AdminDSN: f.adminDSN, Version: "test"})
		if err != nil {
			t.Fatalf("boot the postgres-prod server: %v", err)
		}
		return eng
	}

	srcDir := t.TempDir()
	eng := setupMachine(src, srcDir)
	var tenant model.TenantID
	if err := eng.store.System(t.Context(), func(sys store.SystemScope) error {
		org, e := sys.CreateOrg(t.Context(), model.Org{Name: "Brezo", Slug: "brezo", Status: model.StatusActive})
		tenant = org.TenantID
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := eng.authr.BootstrapSuperadminOwning(t.Context(), inventoryAdminEmail, inventoryAdminPassword, tenant); err != nil {
		t.Fatalf("first administrator: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	bundle := filepath.Join(t.TempDir(), "olivares-pg.drbundle")
	pass := passphraseFile(t)
	if out, err := runDR(t, howToPostgres(t, "dr backup", src, srcDir, bundle, pass, "")...); err != nil {
		t.Fatalf("the how-to's PostgreSQL backup does not run as written: %v\n%s", err, out)
	}

	dst := newPGSplitFixture(t, "howto_dst", true)
	dstDir := t.TempDir()
	if err := setupMachine(dst, dstDir).Close(); err != nil {
		t.Fatal(err)
	}
	prepareCompositionTestBoot(t)
	dba := filepath.Join(t.TempDir(), "dba.dsn")
	if err := os.WriteFile(dba, []byte(roleDSNKeepUser(t, super, dst.db)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The how-to runs the restore as root (sudo) over the data directory the service's
	// account owns: what it writes there is that account's, with the engine's own modes.
	var keptOwners func()
	if postgresRestoreAsRoot != nil {
		keptOwners = postgresRestoreAsRoot(t, dstDir)
	}
	if out, err := runDR(t, howToPostgres(t, "dr restore", dst, dstDir, bundle, pass, dba)...); err != nil {
		t.Fatalf("the how-to's PostgreSQL restore does not run as written: %v\n%s", err, out)
	}
	if keptOwners != nil {
		keptOwners()
	}
	prepareCompositionTestBoot(t)
	restored, err := boot(t.Context(), bootConfig{DataDir: dstDir, Engine: "postgres", DSN: dst.appDSN, OwnerDSN: dst.ownerDSN, AdminDSN: dst.adminDSN, Version: "test"})
	if err != nil {
		t.Fatalf("boot the restored estate: %v", err)
	}
	defer func() { _ = restored.Close() }()
	if _, _, err := restored.authr.Login(t.Context(), inventoryAdminEmail, inventoryAdminPassword, "127.0.0.1"); err != nil {
		t.Fatalf("the original administrator cannot sign in to the restored estate: %v", err)
	}
}
