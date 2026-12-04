// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package firstparty

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// The coupling with plugjail is real and the compiler cannot see it: the jail drops to a
// dedicated uid when `os.Geteuid() == 0`, and the extraction has to grant the minimum that makes
// exec possible EXACTLY in that case. This test exists so that this "exactly in that
// case" is an assertion and not a comment.
func TestElPermisoSigueLaCondicionDelJail(t *testing.T) {
	cases := []struct {
		name     string
		euid     int
		dir, bin fs.FileMode
	}{
		{"root: the jail will change uid, so traversal and execute are needed", 0, 0o711, 0o711},
		{"unprivileged: the child inherits the uid, 0700 is enough", 1000, 0o700, 0o700},
		{"any other unprivileged uid", 65534, 0o700, 0o700},
		{"unknown euid (Windows returns -1) widens nothing", -1, 0o700, 0o700},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, b := ExecPerm(c.euid)
			if d != c.dir || b != c.bin {
				t.Fatalf("ExecPerm(%d) = dir %04o, bin %04o; wanted dir %04o, bin %04o",
					c.euid, d, b, c.dir, c.bin)
			}
			// What must NOT happen on any branch: granting READ outside the owner. The
			// binary stops being secret once it ships in the release artifact, but
			// widening read access is not what is needed to launch it, and one permission
			// more than anyone needs is a permission too many.
			if d&0o044 != 0 || b&0o044 != 0 {
				t.Fatalf("ExecPerm(%d) grants read to group or others: dir %04o, bin %04o", c.euid, d, b)
			}
		})
	}
}

// And that extractFrom really applies what execPerm decides, not a parallel literal that
// falls behind: it is the file's mode on disk that decides whether the plugin starts.
func TestExtractionWritesTheModeThatExecPermDecides(t *testing.T) {
	fsys := fstest.MapFS{"bins/connector": &fstest.MapFile{Data: []byte("#!/bin/sh\nexit 0\n")}}
	dir := filepath.Join(t.TempDir(), "extracted")

	binPath, err := extractFrom(fsys, dir, "connector")
	if err != nil {
		t.Fatalf("extractFrom: %v", err)
	}
	wantDir, wantBin := ExecPerm(os.Geteuid())

	fi, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("stat of the binary: %v", err)
	}
	if got := fi.Mode().Perm(); got != wantBin {
		t.Fatalf("binary extracted with %04o; ExecPerm(%d) says %04o", got, os.Geteuid(), wantBin)
	}

	di, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat of the directory: %v", err)
	}
	if got := di.Mode().Perm(); got != wantDir {
		t.Fatalf("directory created with %04o; ExecPerm(%d) says %04o", got, os.Geteuid(), wantDir)
	}

	// The bit that starts the plugin, stated separately: without execute for the owner there is no launch
	// in any configuration, with the jail or without it.
	if fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("the extracted binary is not executable by its owner: %04o", fi.Mode().Perm())
	}
}

// THE CASE THAT WAS BROKEN, and the test above did not cover it because there the directory did not
// exist yet. The three real callers —boot, collector and releasediag— create the
// directory BEFORE with os.MkdirTemp, which makes 0700, and `MkdirAll` does not change the mode of what
// already exists. That is: the only case in which the directory's mode came from Extract was the
// one that never occurs.
func TestModeIsEnforcedOnADirectoryThatAlreadyExistsAt0700(t *testing.T) {
	fsys := fstest.MapFS{"bins/connector": &fstest.MapFile{Data: []byte("#!/bin/sh\nexit 0\n")}}
	dir := filepath.Join(t.TempDir(), "already-exists")
	if err := os.MkdirAll(dir, 0o700); err != nil { // exactly what os.MkdirTemp does
		t.Fatalf("preparing the directory: %v", err)
	}

	// EXPLICIT 0711, not ExecPerm(os.Geteuid()): that way the assertion measures the mechanism and not the
	// uid the suite runs as.
	const wantDir = os.FileMode(0o711)
	if _, err := extractWithPerm(fsys, dir, "connector", wantDir, 0o711); err != nil {
		t.Fatalf("extractWithPerm: %v", err)
	}

	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := fi.Mode().Perm(); got != wantDir {
		t.Fatalf("the preexisting directory ended up at %04o; %04o was requested — "+
			"a plugin launched under another uid could not traverse it", got, wantDir)
	}
}

// And the BINARY's mode with the same seam, for the same reason: checking it through
// extractFrom with the ambient euid makes 0700 == 0700 and the assertion tells nothing apart.
// Measured: replacing `f.Chmod(binPerm)` with `f.Chmod(0o700)` left the suite green.
func TestBinaryModeIsTheRequestedOneNotALiteral(t *testing.T) {
	fsys := fstest.MapFS{"bins/connector": &fstest.MapFile{Data: []byte("#!/bin/sh\nexit 0\n")}}
	dir := filepath.Join(t.TempDir(), "bin-mode")

	const wantBin = os.FileMode(0o711)
	binPath, err := extractWithPerm(fsys, dir, "connector", 0o711, wantBin)
	if err != nil {
		t.Fatalf("extractWithPerm: %v", err)
	}
	fi, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := fi.Mode().Perm(); got != wantBin {
		t.Fatalf("the binary ended up at %04o; %04o was requested — a different uid could not execute it",
			got, wantBin)
	}
}

// THE FULL CONDITION: euid 0 **and** Linux. plugjail only drops uid on Linux
// (plugjail_other.go: «on a non-Linux host applies NO OS-level isolation»), so granting 0711
// on macOS or Windows as root would widen a permission nobody will use. Without the seam for
// GOOS this branch would be untestable here, because here it is ALWAYS linux.
func TestWideningHappensOnlyWhereTheJailDropsUid(t *testing.T) {
	cases := []struct {
		name     string
		euid     int
		goos     string
		dir, bin os.FileMode
	}{
		{"root on linux: the jail drops uid, so widening is needed", 0, "linux", 0o711, 0o711},
		{"root on darwin: does NOT drop uid, no widening", 0, "darwin", 0o700, 0o700},
		{"root on windows: same", 0, "windows", 0o700, 0o700},
		{"unprivileged on linux: the child inherits the uid", 1000, "linux", 0o700, 0o700},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, b := execPermFor(c.euid, c.goos)
			if d != c.dir || b != c.bin {
				t.Fatalf("execPermFor(%d, %q) = %04o/%04o; wanted %04o/%04o",
					c.euid, c.goos, d, b, c.dir, c.bin)
			}
		})
	}
}
