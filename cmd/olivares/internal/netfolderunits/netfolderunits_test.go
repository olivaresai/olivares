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

// The units below are written the way a network folder's installer writes them, so this
// package is tested on its own, in a build that does not carry the installer.
const (
	smbMount = "[Unit]\nDescription=" + Description + "files\nAfter=network-online.target\nWants=network-online.target\n\n" +
		"[Mount]\nWhat=//fileserver/projects\nWhere=/srv/olivares/mnt/files\nType=cifs\n" +
		"Options=credentials=/etc/olivares/netfolders/files.cred,uid=olivares,gid=olivares,vers=3.1.1,nodev,nosuid,soft,echo_interval=5\nTimeoutSec=30\n"
	smbAutomount = "[Unit]\nDescription=" + Description + "files (mounted on first use)\n\n" +
		"[Automount]\nWhere=/srv/olivares/mnt/files\nTimeoutIdleSec=0\n\n[Install]\nWantedBy=remote-fs.target\n"
	nfsMount = "[Unit]\nDescription=" + Description + "data\nAfter=network-online.target\nWants=network-online.target\n\n" +
		"[Mount]\nWhat=fileserver:/export\nWhere=/srv/olivares/mnt/data\nType=nfs4\nOptions=nodev,nosuid,vers=4.2,soft,timeo=50,retrans=2,context=system_u:object_r:olivares_workspace_t:s0\nTimeoutSec=30\n"
	nfsAutomount = "[Unit]\nDescription=" + Description + "data (mounted on first use)\n\n" +
		"[Automount]\nWhere=/srv/olivares/mnt/data\nTimeoutIdleSec=0\n\n[Install]\nWantedBy=remote-fs.target\n"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Read finds each folder from its two units: its source, mount point, both unit paths and,
// for SMB, the credential file the mount reads, and the SELinux label it was installed with. Units that are not a folder's, and an
// automount whose mount unit is gone, are not folders.
func TestReadFindsTheFoldersFromTheirUnits(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "srv-olivares-mnt-files.mount", smbMount)
	write(t, dir, "srv-olivares-mnt-files.automount", smbAutomount)
	write(t, dir, "srv-olivares-mnt-data.mount", nfsMount)
	write(t, dir, "srv-olivares-mnt-data.automount", nfsAutomount)
	write(t, dir, "home.automount", "[Unit]\nDescription=Someone else's automount\n\n[Automount]\nWhere=/home\n")
	write(t, dir, "home.mount", "[Mount]\nWhat=nas:/home\nWhere=/home\nType=nfs4\n")
	write(t, dir, "srv-olivares-mnt-gone.automount", "[Unit]\nDescription="+Description+"gone (mounted on first use)\n\n[Automount]\nWhere=/srv/olivares/mnt/gone\n")

	got, unreadable, err := Read(dir)
	if err != nil || len(unreadable) != 0 {
		t.Fatalf("Read = %v, unreadable %v", err, unreadable)
	}
	want := []Folder{
		{Name: "data", Type: "nfs4", What: "fileserver:/export", Where: "/srv/olivares/mnt/data",
			MountFile: filepath.Join(dir, "srv-olivares-mnt-data.mount"), AutomountFile: filepath.Join(dir, "srv-olivares-mnt-data.automount"),
			MountContext: "system_u:object_r:olivares_workspace_t:s0"},
		{Name: "files", Type: "cifs", What: "//fileserver/projects", Where: "/srv/olivares/mnt/files",
			MountFile: filepath.Join(dir, "srv-olivares-mnt-files.mount"), AutomountFile: filepath.Join(dir, "srv-olivares-mnt-files.automount"),
			Credential: "/etc/olivares/netfolders/files.cred"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Read = %+v\nwant %+v", got, want)
	}
}

// A backup must not miss a folder in silence: a unit it cannot read is named, and a unit
// directory it cannot read is an error. A host with no unit directory has no folders.
func TestReadSaysWhatItCouldNotRead(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "srv-olivares-mnt-files.mount", smbMount)
	write(t, dir, "srv-olivares-mnt-files.automount", smbAutomount)
	other := filepath.Join(dir, "srv-olivares-mnt-other.automount")
	if err := os.Mkdir(other, 0o755); err != nil { // reading a directory fails, as an SELinux denial would
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "srv-olivares-mnt-data.automount"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "srv-olivares-mnt-half.automount", "[Unit]\nDescription="+Description+"half (mounted on first use)\n\n[Automount]\nWhere=/srv/olivares/mnt/half\n")
	half := filepath.Join(dir, "srv-olivares-mnt-half.mount")
	if err := os.Mkdir(half, 0o755); err != nil {
		t.Fatal(err)
	}
	got, unreadable, err := Read(dir)
	if err != nil || len(got) != 1 || got[0].Name != "files" {
		t.Fatalf("Read = %+v, %v; want the one readable folder", got, err)
	}
	want := []string{filepath.Join(dir, "srv-olivares-mnt-data.automount"), half, other}
	if !reflect.DeepEqual(unreadable, want) {
		t.Fatalf("unreadable = %v, want %v", unreadable, want)
	}

	notADir := filepath.Join(t.TempDir(), "system")
	write(t, filepath.Dir(notADir), "system", "")
	if folders, unreadable, err := Read(notADir); err == nil || folders != nil || unreadable != nil {
		t.Fatalf("an unreadable unit directory = %+v, %v, %v; want an error", folders, unreadable, err)
	}
	if folders, unreadable, err := Read(filepath.Join(t.TempDir(), "absent")); err != nil || folders != nil || unreadable != nil {
		t.Fatalf("an absent unit directory = %+v, %v, %v; want no folders and no error", folders, unreadable, err)
	}
}
