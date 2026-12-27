// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// standMountTables makes this test a host whose mount table lists mounted, whose fstab is fstab and
// whose systemd unit folders are unitDirs.
func standMountTables(t *testing.T, mounted []string, fstab string, unitDirs ...string) {
	t.Helper()
	dir := t.TempDir()
	var info strings.Builder
	for i, m := range append([]string{"/"}, mounted...) {
		escaped := strings.ReplaceAll(m, " ", `\040`)
		info.WriteString(strings.Join([]string{"1" + string(rune('0'+i)), "1", "0:" + string(rune('5'+i)), "/", escaped, "rw", "-", "tmpfs", "tmpfs", "rw"}, " ") + "\n")
	}
	mi := filepath.Join(dir, "mountinfo")
	fs := filepath.Join(dir, "fstab")
	if err := os.WriteFile(mi, []byte(info.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fs, []byte(fstab), 0o600); err != nil {
		t.Fatal(err)
	}
	prevMI, prevFS, prevUnits, prevDisks := mountTablePath, fstabPath, mountUnitDirs, devDiskDir
	t.Cleanup(func() { mountTablePath, fstabPath, mountUnitDirs, devDiskDir = prevMI, prevFS, prevUnits, prevDisks })
	mountTablePath, fstabPath, mountUnitDirs = mi, fs, unitDirs
	// The disks on this stand-in host: UUID 3, label docs and by-uuid/aaa are present; any other is not.
	devDiskDir = filepath.Join(dir, "disk")
	for _, d := range []string{"by-uuid/3", "by-label/docs", "by-uuid/aaa"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(devDiskDir, d)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(devDiskDir, d), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// A folder on a disk fstab mounts, restored while that disk is not mounted, is refused before
// anything is written, naming the mount point, where it is declared and the command that mounts it,
// whether the empty mount point exists or not and whether the folder exists under it on the disk
// below; once the disk is mounted the same restore goes on. A path with a blank, as fstab escapes it.
func TestARestoreRefusesAFolderUnderAMountPointWithNothingMounted(t *testing.T) {
	base := realTempDir(t)
	mnt := filepath.Join(base, "company data")
	if err := os.MkdirAll(filepath.Join(mnt, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	fstab := "# static file system information\nUUID=1 / ext4 defaults 0 1\nUUID=2 none swap sw 0 0\n" +
		"UUID=3 " + strings.ReplaceAll(mnt, " ", `\040`) + " xfs defaults,nofail 0 2\n"
	standMountTables(t, nil, fstab)
	dests := []RestoreDestination{
		{What: "folder docs", Path: filepath.Join(mnt, "docs"), Folder: true},
		{What: "folder plans", Path: filepath.Join(mnt, "plans", "q1"), Folder: true},
		{What: "the data directory", Path: filepath.Join(base, "data")},
	}
	err := CheckRestoreMounts(dests)
	var missing *MissingMountError
	if !errors.As(err, &missing) || len(missing.Missing) != 2 {
		t.Fatalf("two folders under a mount point with nothing mounted: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		"nothing was restored",
		"folder docs (" + filepath.Join(mnt, "docs") + "): " + mnt + " is a mount point in " + fstabPath + " and is not mounted\n",
		"folder plans (" + filepath.Join(mnt, "plans", "q1") + ")",
		"any one of these, in this order, lets it through:\n" +
			"  mount it, then run this restore again: sudo mount '" + mnt + "'\n" +
			"  restore the folders under another directory: olivares dr restore … --files-root <directory>\n" +
			"  write on the disk underneath: olivares dr restore … --force (the files go onto the disk underneath the mount point, and the mounted filesystem hides them once it is mounted)\n" +
			"  if the disk of " + mnt + " is gone for good: " + fstabPath + " is what declares it; remove its line from " + fstabPath + ", then sudo systemctl daemon-reload, then run this restore again",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the refusal lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "the data directory") {
		t.Fatalf("the refusal names a path that is not under the mount point:\n%s", msg)
	}

	standMountTables(t, []string{mnt}, fstab)
	if err := CheckRestoreMounts(dests); err != nil {
		t.Fatalf("the disk is mounted: %v", err)
	}
}

// A mount point a systemd unit declares counts like one of fstab when the unit is enabled: a unit of
// the administrator's folder linked from a *.wants folder there, a vendor unit enabled there (its
// Where=, or the path its name escapes). A vendor unit nobody enabled (AlmaLinux ships tmp.mount off),
// an administrator's unit left disabled, and a masked unit (`systemctl mask tmp.mount`: a link to
// /dev/null in the administrator's folder) declare nothing. A unit whose disk is not on this machine
// is named without a command that cannot work.
func TestARestoreRefusesAFolderUnderAMountUnitWithNothingMounted(t *testing.T) {
	base := realTempDir(t)
	etc := filepath.Join(base, "etc-systemd")
	wants := filepath.Join(etc, "local-fs.target.wants")
	vendor := filepath.Join(base, "usr-lib-systemd")
	for _, d := range []string{wants, vendor} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, at string) {
		t.Helper()
		if err := os.Symlink(target, at); err != nil {
			t.Fatal(err)
		}
	}
	srv := filepath.Join(base, "srv")
	archive := filepath.Join(base, "archive")
	scratch := filepath.Join(base, "scratch")
	spare := filepath.Join(base, "spare")
	tmp := filepath.Join(base, "tmp")
	gone := filepath.Join(base, "gone")
	// The administrator's unit, enabled.
	write(filepath.Join(etc, "anything.mount"), "[Unit]\nDescription=Company data\n\n[Mount]\nWhat=/dev/disk/by-uuid/aaa\nWhere="+srv+"\nType=xfs\n")
	link(filepath.Join(etc, "anything.mount"), filepath.Join(wants, "anything.mount"))
	// Enabled from the vendor's folder, without a Where= (the name says the path).
	escaped := strings.ReplaceAll(strings.TrimPrefix(archive, "/"), "-", `\x2d`)
	escaped = strings.ReplaceAll(escaped, "/", "-")
	unit := filepath.Join(vendor, escaped+".mount")
	write(unit, "[Mount]\nWhat=/dev/disk/by-uuid/aaa\nType=ext4\n")
	link(unit, filepath.Join(wants, filepath.Base(unit)))
	// A vendor unit nobody enabled.
	write(filepath.Join(vendor, "scratch.mount"), "[Mount]\nWhere="+scratch+"\n")
	// The administrator's unit, left disabled.
	write(filepath.Join(etc, "spare.mount"), "[Mount]\nWhat=/dev/disk/by-uuid/aaa\nWhere="+spare+"\n")
	// A masked unit: enabled by the vendor, masked by the administrator.
	tmpUnit := strings.ReplaceAll(strings.TrimPrefix(tmp, "/"), "-", `\x2d`)
	tmpUnit = strings.ReplaceAll(tmpUnit, "/", "-") + ".mount"
	write(filepath.Join(vendor, tmpUnit), "[Mount]\nWhat=tmpfs\nWhere="+tmp+"\nType=tmpfs\n")
	link(filepath.Join(vendor, tmpUnit), filepath.Join(wants, tmpUnit))
	link(os.DevNull, filepath.Join(etc, tmpUnit))
	// Enabled, and its disk is not on this machine.
	write(filepath.Join(etc, "gone.mount"), "[Mount]\nWhat=/dev/disk/by-uuid/bbb\nWhere="+gone+"\n")
	link(filepath.Join(etc, "gone.mount"), filepath.Join(wants, "gone.mount"))

	standMountTables(t, nil, "", etc)
	err := CheckRestoreMounts([]RestoreDestination{
		{What: "folder docs", Path: filepath.Join(srv, "docs"), Folder: true},
		{What: "folder old", Path: filepath.Join(archive, "old"), Folder: true},
		{What: "folder tmp", Path: filepath.Join(scratch, "tmp"), Folder: true},
		{What: "folder spare", Path: filepath.Join(spare, "x"), Folder: true},
		{What: "folder work", Path: filepath.Join(tmp, "work"), Folder: true},
		{What: "folder lost", Path: filepath.Join(gone, "lost"), Folder: true},
	})
	var missing *MissingMountError
	if !errors.As(err, &missing) || len(missing.Missing) != 3 {
		t.Fatalf("three folders under enabled units: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		srv + " is a mount point in the systemd unit anything.mount and is not mounted\n",
		"mount it, then run this restore again: sudo systemctl start anything.mount",
		archive + " is a mount point in the systemd unit " + filepath.Base(unit),
		gone + " is a mount point in the systemd unit gone.mount and is not mounted; the disk it names (/dev/disk/by-uuid/bbb) is not on this machine",
		"if the disk of " + srv + " is gone for good: the systemd unit anything.mount is what declares it; sudo systemctl disable anything.mount, then run this restore again",
		"if the disk of " + gone + " is gone for good: the systemd unit gone.mount is what declares it; sudo systemctl disable gone.mount",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the refusal lacks %q:\n%s", want, msg)
		}
	}
	for _, not := range []string{scratch, spare, tmp + " ", "systemctl start gone.mount", "systemctl start " + tmpUnit} {
		if strings.Contains(msg, not) {
			t.Fatalf("a unit that declares nothing, or a command that cannot work, in the refusal (%q):\n%s", not, msg)
		}
	}
}

// An fstab line mounted by hand (noauto) declares nothing: a restore onto the disk underneath it
// worked on 1.0.1 and still does, the data directory under it included. A nofail line is still
// declared; when the disk it names is not on this machine (a dead data disk, the usual reason for a
// restore) the refusal prints no mount command, which cannot work, and names the other ways through:
// --force onto the disk underneath, or the line in fstab that declares it. Given --force, the
// refusal is a warning line per path instead.
func TestARestoreUnderAnFstabLineTakesItsOptions(t *testing.T) {
	base := realTempDir(t)
	usb := filepath.Join(base, "usb")
	data := filepath.Join(base, "var-lib-olivares")
	fstab := "UUID=1 / ext4 defaults 0 1\n" +
		"UUID=deadbeef " + usb + " ext4 noauto,user 0 0\n" +
		"UUID=dead-data-disk " + data + " xfs defaults,nofail 0 2\n"
	standMountTables(t, nil, fstab)
	if err := CheckRestoreMounts([]RestoreDestination{{What: "folder docs", Path: filepath.Join(usb, "docs"), Folder: true}}); err != nil {
		t.Fatalf("a noauto line declared a mount: %v", err)
	}
	err := CheckRestoreMounts([]RestoreDestination{{What: "the data directory", Path: data}})
	var missing *MissingMountError
	if !errors.As(err, &missing) || len(missing.Missing) != 1 {
		t.Fatalf("the data directory under a nofail line whose disk is gone: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		"the data directory (" + data + "): " + data + " is a mount point in " + fstabPath + " and is not mounted; the disk it names (UUID=dead-data-disk) is not on this machine",
		"write on the disk underneath: olivares dr restore … --force",
		"if the disk of " + data + " is gone for good: " + fstabPath + " is what declares it; remove its line from " + fstabPath + ", then sudo systemctl daemon-reload",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the refusal lacks %q:\n%s", want, msg)
		}
	}
	for _, not := range []string{"sudo mount", "--files-root"} {
		if strings.Contains(msg, not) {
			t.Fatalf("the refusal names %q, which cannot work here:\n%s", not, msg)
		}
	}
	warnings := missing.Warnings()
	if len(warnings) != 1 || !strings.Contains(warnings[0], "warning: --force: the data directory ("+data+") is written on the disk underneath "+data) {
		t.Fatalf("the warnings of --force: %q", warnings)
	}
}

// Below a mounted filesystem a declared mount point higher up does not matter, and a host with no
// declared mount, or a mount table that cannot be read, refuses nothing.
func TestARestoreUnderAMountedFilesystemIsNotRefused(t *testing.T) {
	base := realTempDir(t)
	outer := filepath.Join(base, "outer")
	inner := filepath.Join(outer, "inner")
	standMountTables(t, []string{inner}, "UUID=1 "+outer+" xfs defaults 0 2\n")
	if err := CheckRestoreMounts([]RestoreDestination{{What: "folder docs", Path: filepath.Join(inner, "docs"), Folder: true}}); err != nil {
		t.Fatalf("a folder on a mounted filesystem: %v", err)
	}
	standMountTables(t, nil, "")
	if err := CheckRestoreMounts([]RestoreDestination{{What: "folder docs", Path: filepath.Join(inner, "docs"), Folder: true}}); err != nil {
		t.Fatalf("nothing declared: %v", err)
	}
	standMountTables(t, nil, "UUID=1 "+outer+" xfs defaults 0 2\n")
	mountTablePath = filepath.Join(base, "no-such-table")
	if err := CheckRestoreMounts([]RestoreDestination{{What: "folder docs", Path: filepath.Join(inner, "docs"), Folder: true}}); err != nil {
		t.Fatalf("an unreadable mount table: %v", err)
	}
}
