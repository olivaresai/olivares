// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package netfolderunits

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestUnitValueTable(t *testing.T) {
	cases := []struct {
		name string
		unit string
		key  string
		want string
	}{
		{
			name: "empty unit",
			unit: "",
			key:  "Where",
			want: "",
		},
		{
			name: "missing key",
			unit: "[Mount]\nWhat=//srv/share\n",
			key:  "Where",
			want: "",
		},
		{
			name: "first match wins on duplicates",
			unit: "Where=/first\nWhere=/second\n",
			key:  "Where",
			want: "/first",
		},
		{
			name: "preserves embedded equals signs",
			unit: "Options=credentials=/etc/cred,vers=3.1.1,context=system_u:object_r:olivares_workspace_t:s0\n",
			key:  "Options",
			want: "credentials=/etc/cred,vers=3.1.1,context=system_u:object_r:olivares_workspace_t:s0",
		},
		{
			name: "empty value after equals",
			unit: "Options=\nType=nfs4\n",
			key:  "Options",
			want: "",
		},
		{
			name: "prefix collision does not match",
			unit: "WhereElse=/wrong\nWhere=/right\n",
			key:  "Where",
			want: "/right",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := unitValue(tc.unit, tc.key); got != tc.want {
				t.Errorf("unitValue(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

func TestReadEdgeCases(t *testing.T) {
	t.Run("empty directory returns no folders", func(t *testing.T) {
		folders, unreadable, err := Read(t.TempDir())
		if err != nil || len(folders) != 0 || len(unreadable) != 0 {
			t.Fatalf("Read(empty) = (%v, %v, %v), want empty/nil", folders, unreadable, err)
		}
	})

	t.Run("non-automount files and first-line descriptions are skipped", func(t *testing.T) {
		dir := t.TempDir()
		// Non-automount units are ignored.
		if err := os.WriteFile(filepath.Join(dir, "srv-olivares-mnt-only.mount"), []byte(smbMount), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "other.service"), []byte("[Unit]\nDescription="+Description+"svc\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Description on line 1 (without preceding newline) does not match "\nDescription=".
		if err := os.WriteFile(filepath.Join(dir, "line1.automount"), []byte("Description="+Description+"line1\nWhere=/srv/olivares/mnt/line1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "line1.mount"), []byte(nfsMount), 0o644); err != nil {
			t.Fatal(err)
		}

		folders, unreadable, err := Read(dir)
		if err != nil || len(folders) != 0 || len(unreadable) != 0 {
			t.Fatalf("Read() = (%+v, %v, %v), want none", folders, unreadable, err)
		}
	})

	t.Run("parses both credential and mount context options", func(t *testing.T) {
		dir := t.TempDir()
		autoText := "[Unit]\nDescription=" + Description + "combo (mounted on first use)\n\n[Automount]\nWhere=/srv/olivares/mnt/combo\n"
		mountText := "[Unit]\nDescription=" + Description + "combo\n\n[Mount]\nWhat=//nas/combo\nWhere=/srv/olivares/mnt/combo\nType=cifs\n" +
			"Options=soft,credentials=/etc/olivares/netfolders/combo.cred,nodev,context=system_u:object_r:olivares_workspace_t:s0,nosuid\n"
		if err := os.WriteFile(filepath.Join(dir, "combo.automount"), []byte(autoText), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "combo.mount"), []byte(mountText), 0o644); err != nil {
			t.Fatal(err)
		}

		folders, unreadable, err := Read(dir)
		if err != nil || len(unreadable) != 0 {
			t.Fatalf("Read() err=%v unreadable=%v", err, unreadable)
		}
		want := []Folder{{
			Name:          "combo",
			Type:          "cifs",
			What:          "//nas/combo",
			Where:         "/srv/olivares/mnt/combo",
			MountFile:     filepath.Join(dir, "combo.mount"),
			AutomountFile: filepath.Join(dir, "combo.automount"),
			Credential:    "/etc/olivares/netfolders/combo.cred",
			MountContext:  "system_u:object_r:olivares_workspace_t:s0",
		}}
		if !reflect.DeepEqual(folders, want) {
			t.Fatalf("Read() = %+v\nwant %+v", folders, want)
		}
	})

	t.Run("mount without options leaves credential and context empty", func(t *testing.T) {
		dir := t.TempDir()
		autoText := "[Unit]\nDescription=" + Description + "plain\n\n[Automount]\nWhere=/srv/olivares/mnt/plain\n"
		mountText := "[Unit]\nDescription=" + Description + "plain\n\n[Mount]\nWhat=nas:/plain\nWhere=/srv/olivares/mnt/plain\nType=nfs4\n"
		if err := os.WriteFile(filepath.Join(dir, "plain.automount"), []byte(autoText), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plain.mount"), []byte(mountText), 0o644); err != nil {
			t.Fatal(err)
		}

		folders, unreadable, err := Read(dir)
		if err != nil || len(unreadable) != 0 || len(folders) != 1 {
			t.Fatalf("Read() = (%+v, %v, %v), want 1 folder", folders, unreadable, err)
		}
		if folders[0].Credential != "" || folders[0].MountContext != "" {
			t.Errorf("expected empty Credential and MountContext, got %+v", folders[0])
		}
	})
}
