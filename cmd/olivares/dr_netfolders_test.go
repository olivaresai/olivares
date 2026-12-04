// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/netfolderunits"
)

// setNetfolderUnitDir points the backup at the units in dir for the test.
func setNetfolderUnitDir(t *testing.T, dir string) {
	t.Helper()
	prev := netfolderUnitDir
	netfolderUnitDir = dir
	t.Cleanup(func() { netfolderUnitDir = prev })
}

// checkNetfolderBackupRoundTrip backs up src with the SMB network folder whose units are in
// unitDir and whose share is mounted at mountPoint, restores the bundle on a clean data
// directory, and checks that the folder's units and their restore step come back, that the
// credential file is named as not carried, and that neither the share's files nor the
// password are anywhere in what was restored. It returns the restored data directory.
func checkNetfolderBackupRoundTrip(t *testing.T, src, unitDir, mountPoint, credential, password string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(mountPoint, "on-the-share.txt"), []byte("kept by the file server"), 0o644); err != nil {
		t.Fatal(err)
	}
	off := false
	registerFolder(t, src, "files-ref", mountPoint, "rw", &off)
	unit := strings.ReplaceAll(strings.Trim(mountPoint, "/"), "/", "-")

	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	out, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	if !strings.Contains(out, credential) {
		t.Fatalf("the manifest does not name the SMB credential as not carried:\n%s", out)
	}

	dst, froot := t.TempDir(), filepath.Join(t.TempDir(), "files")
	restored, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--files-root", froot, "--force")
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, restored)
	}
	// The restore says what the bundle does not carry, so the administrator learns
	// there that the credential must be written again.
	if !strings.Contains(restored, "not included in this bundle") || !strings.Contains(restored, credential) {
		t.Fatalf("dr restore does not say the SMB credential was not carried:\n%s", restored)
	}
	for _, name := range []string{unit + ".mount", unit + ".automount"} {
		want, err := os.ReadFile(filepath.Join(unitDir, name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dst, "netfolders", name))
		if err != nil || string(got) != string(want) {
			t.Fatalf("the restore does not give back the unit %s: %v\n%s", name, err, got)
		}
	}
	if readme, err := os.ReadFile(filepath.Join(dst, "netfolders", "README.txt")); err != nil || !strings.Contains(string(readme), credential) {
		t.Fatalf("the restored units carry no restore step naming the credential to re-enter: %v\n%s", err, readme)
	}
	if _, err := os.Stat(filepath.Join(froot, "folder-files-ref")); err == nil {
		t.Fatal("the files of a network folder registered with backup off were carried")
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(password))
	for _, root := range []string{dst, froot} {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			b, _ := os.ReadFile(p)
			if strings.Contains(string(b), password) || strings.Contains(string(b), encoded) {
				t.Errorf("the SMB password came back from the backup in %s", p)
			}
			return nil
		})
	}
	return dst
}

// A backup is whole in every edition: a build that does not carry the network-folder
// installer still carries the units of the folders a licensed build installed on this
// host, names their credential files as not carried, and restores the units with their
// restore step. The units here are written the way the installer writes them.
func TestDRBackupCarriesStoredNetworkFolderUnitsWithoutTheInstaller(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)

	root := t.TempDir()
	unitDir, credDir := filepath.Join(root, "units"), filepath.Join(root, "cred")
	mountPoint := filepath.Join(root, "mnt", "files")
	for _, d := range []string{unitDir, credDir, mountPoint} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const password = "pw-stored-units-not-in-any-backup"
	credential := filepath.Join(credDir, "files.cred")
	if err := os.WriteFile(credential, []byte("username=svc-olivares\npassword="+password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(unitDir, strings.ReplaceAll(strings.Trim(mountPoint, "/"), "/", "-"))
	mount := "[Unit]\nDescription=" + netfolderunits.Description + "files\nAfter=network-online.target\nWants=network-online.target\n\n" +
		"[Mount]\nWhat=//fileserver/projects\nWhere=" + mountPoint + "\nType=cifs\n" +
		"Options=credentials=" + credential + ",uid=olivares,gid=olivares,vers=3.1.1,nodev,nosuid,soft,echo_interval=5\nTimeoutSec=30\n"
	automount := "[Unit]\nDescription=" + netfolderunits.Description + "files (mounted on first use)\n\n" +
		"[Automount]\nWhere=" + mountPoint + "\nTimeoutIdleSec=0\n\n[Install]\nWantedBy=remote-fs.target\n"
	if err := os.WriteFile(unit+".mount", []byte(mount), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unit+".automount", []byte(automount), 0o644); err != nil {
		t.Fatal(err)
	}
	setNetfolderUnitDir(t, unitDir)
	checkNetfolderBackupRoundTrip(t, src, unitDir, mountPoint, credential, password)
}

// A backup run by an account that may not read the unit files (the engine's own, under
// the appliance's SELinux policy) must not carry no unit and say nothing: it names the
// unit directory or the unit it could not read.
func TestDRNetfolderTreesSaysWhatItCouldNotRead(t *testing.T) {
	unitDir := t.TempDir()
	notADir := filepath.Join(t.TempDir(), "system")
	if err := os.WriteFile(notADir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	setNetfolderUnitDir(t, notADir)
	sources, left, err := drNetfolderTrees(t.TempDir())
	if err != nil || len(sources) != 0 || len(left) != 1 || left[0].Path != notADir || !strings.Contains(left[0].Reason, "could not be read") {
		t.Fatalf("an unreadable unit directory = %+v, %+v, %v; want one not_included entry naming %s", sources, left, err, notADir)
	}

	netfolderUnitDir = unitDir
	unit := filepath.Join(unitDir, "srv-olivares-mnt-other.automount")
	if err := os.Mkdir(unit, 0o755); err != nil { // reading a directory fails, as an SELinux denial would
		t.Fatal(err)
	}
	_, left, err = drNetfolderTrees(t.TempDir())
	if err != nil || len(left) != 1 || left[0].Path != unit || !strings.Contains(left[0].Reason, "could not be read") {
		t.Fatalf("an unreadable unit = %+v, %v; want one not_included entry naming %s", left, err, unit)
	}
}
