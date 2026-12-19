// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package netfolderunits

import (
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func p42WriteUnit(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestUnitValueParsingEdgeCasesP42(t *testing.T) {
	unit := "[Unit]\nDescription=First\nDescription=Second\nWhereExtra=/wrong\nWhere=/srv/olivares/mnt/alpha\nOptions=credentials=/etc/cred,vers=3.1.1\nEmpty=\n"

	cases := []struct {
		key  string
		want string
	}{
		{"Description", "First"},
		{"Where", "/srv/olivares/mnt/alpha"},
		{"Options", "credentials=/etc/cred,vers=3.1.1"},
		{"Empty", ""},
		{"Missing", ""},
	}
	for _, tc := range cases {
		if got := unitValue(unit, tc.key); got != tc.want {
			t.Errorf("unitValue(unit, %q) = %q, want %q", tc.key, got, tc.want)
		}
	}
	if got := unitValue("", "Where"); got != "" {
		t.Fatalf("unitValue(\"\", \"Where\") = %q, want empty", got)
	}
}

func TestReadEmptyDirAndNonAutomountFilesP42(t *testing.T) {
	emptyDir := t.TempDir()
	folders, unreadable, err := Read(emptyDir)
	if err != nil || len(folders) != 0 || len(unreadable) != 0 {
		t.Fatalf("Read(emptyDir) = (%+v, %v, %v), want empty with nil error", folders, unreadable, err)
	}

	dir := t.TempDir()
	p42WriteUnit(t, dir, "olivares.service", "[Unit]\nDescription="+Description+"svc\n")
	p42WriteUnit(t, dir, "orphan.mount", "[Unit]\nDescription="+Description+"orphan\n[Mount]\nWhat=//s/o\nWhere=/srv/olivares/mnt/orphan\nType=cifs\n")
	// Description on line 1 without a preceding newline does not match "\nDescription=".
	p42WriteUnit(t, dir, "line1.automount", "Description="+Description+"line1\n[Automount]\nWhere=/srv/olivares/mnt/line1\n")
	p42WriteUnit(t, dir, "line1.mount", "[Mount]\nWhat=//s/l\nWhere=/srv/olivares/mnt/line1\nType=cifs\n")

	folders, unreadable, err = Read(dir)
	if err != nil || len(folders) != 0 || len(unreadable) != 0 {
		t.Fatalf("Read(non-matching) = (%+v, %v, %v), want empty", folders, unreadable, err)
	}
}

func TestReadOptionsExtractionP42(t *testing.T) {
	dir := t.TempDir()
	p42WriteUnit(t, dir, "both.automount", "[Unit]\nDescription="+Description+"both\n[Automount]\nWhere=/srv/olivares/mnt/both\n")
	p42WriteUnit(t, dir, "both.mount", "[Unit]\nDescription="+Description+"both\n[Mount]\nWhat=//nas/both\nWhere=/srv/olivares/mnt/both\nType=cifs\nOptions=vers=3.1.1,credentials=/etc/olivares/both.cred,context=system_u:object_r:olivares_t:s0,ro\n")

	p42WriteUnit(t, dir, "plain.automount", "[Unit]\nDescription="+Description+"plain\n[Automount]\nWhere=/srv/olivares/mnt/plain\n")
	p42WriteUnit(t, dir, "plain.mount", "[Unit]\nDescription="+Description+"plain\n[Mount]\nWhat=nfs:/plain\nWhere=/srv/olivares/mnt/plain\nType=nfs4\n")

	folders, unreadable, err := Read(dir)
	if err != nil || len(unreadable) != 0 {
		t.Fatalf("Read = err=%v unreadable=%v", err, unreadable)
	}
	if len(folders) != 2 {
		t.Fatalf("len(folders) = %d, want 2: %+v", len(folders), folders)
	}

	both := folders[0]
	if both.Name != "both" || both.Credential != "/etc/olivares/both.cred" || both.MountContext != "system_u:object_r:olivares_t:s0" {
		t.Fatalf("both folder = %+v", both)
	}
	plain := folders[1]
	if plain.Name != "plain" || plain.Credential != "" || plain.MountContext != "" {
		t.Fatalf("plain folder = %+v", plain)
	}
}

func TestReadWherePathBaseAndMissingFieldsP42(t *testing.T) {
	dir := t.TempDir()
	// Trailing slash on Where should still resolve to the directory name via path.Base.
	p42WriteUnit(t, dir, "a-trailing.automount", "[Unit]\nDescription="+Description+"trailing\n[Automount]\nWhere=/srv/olivares/mnt/shared/\n")
	p42WriteUnit(t, dir, "a-trailing.mount", "[Unit]\nDescription="+Description+"trailing\n[Mount]\nWhat=nas:/shared\nType=nfs4\n")

	// Missing Where/Type/What yields empty fields without error.
	p42WriteUnit(t, dir, "b-minimal.automount", "[Unit]\nDescription="+Description+"minimal\n[Automount]\n")
	p42WriteUnit(t, dir, "b-minimal.mount", "[Unit]\nDescription="+Description+"minimal\n[Mount]\n")

	folders, unreadable, err := Read(dir)
	if err != nil || len(unreadable) != 0 {
		t.Fatalf("Read = err=%v unreadable=%v", err, unreadable)
	}
	if len(folders) != 2 {
		t.Fatalf("len(folders) = %d, want 2", len(folders))
	}
	if folders[0].Name != "shared" || folders[0].Where != "/srv/olivares/mnt/shared/" {
		t.Fatalf("trailing slash folder = %+v", folders[0])
	}
	if folders[1].Name != "." || folders[1].Where != "" || folders[1].Type != "" || folders[1].What != "" {
		t.Fatalf("minimal folder = %+v", folders[1])
	}
}

func TestReadConcurrentCallsDeterministicP42(t *testing.T) {
	dir := t.TempDir()
	p42WriteUnit(t, dir, "x-one.automount", "[Unit]\nDescription="+Description+"one\n[Automount]\nWhere=/srv/olivares/mnt/one\n")
	p42WriteUnit(t, dir, "x-one.mount", "[Unit]\nDescription="+Description+"one\n[Mount]\nWhat=nas:/one\nWhere=/srv/olivares/mnt/one\nType=nfs4\n")
	p42WriteUnit(t, dir, "y-two.automount", "[Unit]\nDescription="+Description+"two\n[Automount]\nWhere=/srv/olivares/mnt/two\n")
	p42WriteUnit(t, dir, "y-two.mount", "[Unit]\nDescription="+Description+"two\n[Mount]\nWhat=//nas/two\nWhere=/srv/olivares/mnt/two\nType=cifs\nOptions=credentials=/etc/two.cred\n")

	baseline, unreadable, err := Read(dir)
	if err != nil || len(unreadable) != 0 || len(baseline) != 2 {
		t.Fatalf("baseline Read = (%+v, %v, %v)", baseline, unreadable, err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				got, un, rerr := Read(dir)
				if rerr != nil || len(un) != 0 {
					t.Errorf("concurrent Read error: err=%v unreadable=%v", rerr, un)
					return
				}
				if !reflect.DeepEqual(got, baseline) {
					t.Errorf("concurrent Read mismatch: got %+v, want %+v", got, baseline)
					return
				}
			}
		}()
	}
	wg.Wait()
}
