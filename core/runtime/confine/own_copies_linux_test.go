// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// noMountOverEnv makes a child's helper, which is this test program too, one whose host refuses a mount
// on a file, as SELinux does for a label it has no rule for.
const noMountOverEnv = "OLIVARES_TEST_NO_MOUNT_OVER"

func init() {
	if os.Getenv(noMountOverEnv) != "" {
		bindFile = func(string, string) error { return unix.EACCES }
	}
}

// ownCopyFixture is a folder that is read-only for the child, with a program in it, and the child's
// own folder beside it.
type ownCopyFixture struct {
	base, kept, program, work string
	env                       []string
}

func newOwnCopyFixture(t *testing.T) ownCopyFixture {
	t.Helper()
	requireLandlock(t)
	if err := MountsUnavailable(); err != nil {
		RequireConfined(t, err)
	}
	base := realPath(t.TempDir())
	f := ownCopyFixture{base: base, kept: filepath.Join(base, "kept"), work: filepath.Join(base, "work")}
	f.program = filepath.Join(f.kept, "bin", "program")
	for _, dir := range []string{filepath.Dir(f.program), f.work} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.write(t, f.program, "judged")
	return f
}

func (f ownCopyFixture) write(t *testing.T, path, says string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+says+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
}

// copyOf is path as it is now, for the child to see a copy of.
func (f ownCopyFixture) copyOf(t *testing.T, path string) OwnCopy {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return OwnCopy{File: ReadFileOf(path, info), In: f.work}
}

// run runs script in the child's own folder with those copies and returns its lines and how it ended.
func (f ownCopyFixture) run(t *testing.T, script string, own ...OwnCopy) (map[string]string, string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `w() { if sh -c "$2" 2>/dev/null; then echo "$1=done"; else echo "$1=refused"; fi; }`+"\n"+script)
	cmd.Dir = f.work
	cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, f.env...)
	p := Policy{ReadWrite: []string{f.work}, ReadOnly: append([]string{f.kept}, systemReadOnly...), Devices: []Device{{Path: "/dev/null", Write: true}}}
	if _, err := Wrap(cmd, p); err != nil {
		t.Fatal(err)
	}
	if err := WrapMounts(cmd, Mounts{Own: own}); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	got := map[string]string{}
	for line := range strings.Lines(string(out)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		got[name] = value
	}
	return got, string(out), err
}

// A child sets the mode of the copy it sees at a file's path, and runs it. It may not write it, the file
// keeps its mode and its content, a file without a copy is refused the change, and nothing is left in
// the folder the copy was made in.
func TestAChildSetsTheModeOfItsOwnCopyOnly(t *testing.T) {
	f := newOwnCopyFixture(t)
	beside := filepath.Join(f.kept, "bin", "beside")
	f.write(t, beside, "beside")
	before, err := os.ReadFile(f.program)
	if err != nil {
		t.Fatal(err)
	}
	got, out, err := f.run(t, `
w before '../kept/bin/program'
w mode 'chmod 0750 ../kept/bin/program'
echo "ran=$(../kept/bin/program)"
w write 'echo x >> ../kept/bin/program'
w remove 'rm -f ../kept/bin/program'
w new 'echo x > ../kept/bin/new'
w mode-beside 'chmod 0750 ../kept/bin/beside'
echo "left=$(ls -A)"
`, f.copyOf(t, f.program))
	if err != nil {
		t.Fatalf("the child ended with %v: %s", err, out)
	}
	for name, want := range map[string]string{
		"before": "refused", "mode": "done", "ran": "judged", "write": "refused", "remove": "refused",
		"new": "refused", "mode-beside": "refused", "left": "",
	} {
		if value, ok := got[name]; !ok || value != want {
			t.Errorf("%s = %q, want %q (output: %s)", name, value, want, out)
		}
	}
	info, err := os.Stat(f.program)
	if err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(f.program); err != nil || string(after) != string(before) || info.Mode().Perm() != 0o640 {
		t.Errorf("the file itself changed: mode %v, content %q (%v)", info.Mode().Perm(), after, err)
	}
}

// The copy is of the file the caller judged. When its path leads to another file by the time the child
// starts, the child is not started, whatever put that file there.
func TestAnOwnCopyIsOfTheFileThatWasJudged(t *testing.T) {
	must := func(t *testing.T, errs ...error) {
		t.Helper()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
	}
	for name, swap := range map[string]func(t *testing.T, f ownCopyFixture){
		"another file renamed over it": func(t *testing.T, f ownCopyFixture) {
			f.write(t, f.program+".new", "another")
			must(t, os.Rename(f.program+".new", f.program))
		},
		"a link in place of its folder": func(t *testing.T, f ownCopyFixture) {
			elsewhere := filepath.Join(f.base, "elsewhere")
			must(t, os.Mkdir(elsewhere, 0o755))
			f.write(t, filepath.Join(elsewhere, "program"), "another")
			must(t, os.Rename(filepath.Dir(f.program), filepath.Join(f.kept, "moved")), os.Symlink(elsewhere, filepath.Dir(f.program)))
		},
		"a link to it": func(t *testing.T, f ownCopyFixture) {
			must(t, os.Rename(f.program, f.program+".moved"), os.Symlink(f.program+".moved", f.program))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOwnCopyFixture(t)
			own := f.copyOf(t, f.program)
			swap(t, f)
			_, out, err := f.run(t, `echo started=yes`, own)
			if err == nil || strings.Contains(out, "started=yes") || !strings.Contains(out, "give the child a copy of "+f.program) {
				t.Fatalf("the child was started, or the refusal does not name the file: %v, %s", err, out)
			}
		})
	}
}

// Where the host's policy lets nothing be mounted on the file, it stays as it is, read-only, the child
// starts, and nothing is left in the folder the copy was made in.
func TestAFileNothingMayBeMountedOnStaysReadOnly(t *testing.T) {
	f := newOwnCopyFixture(t)
	f.env = []string{noMountOverEnv + "=1"}
	got, out, err := f.run(t, `
w mode 'chmod 0750 ../kept/bin/program'
echo "left=$(ls -A)"
`, f.copyOf(t, f.program))
	if left, ok := got["left"]; err != nil || got["mode"] != "refused" || !ok || left != "" {
		t.Fatalf("got %v (%v), want the change of mode refused and nothing left: %s", got, err, out)
	}
}

// A file larger than what one launch copies stays as it is, read-only, and the child starts.
func TestAFileTooLargeToCopyStaysReadOnly(t *testing.T) {
	f := newOwnCopyFixture(t)
	large := filepath.Join(f.kept, "large")
	f.write(t, large, "large")
	if err := os.Truncate(large, ownCopiesLimit); err != nil { // sparse: it takes no space
		t.Fatal(err)
	}
	// The first copy leaves too little for the second.
	got, out, err := f.run(t, `
w mode 'chmod 0750 ../kept/bin/program'
w mode-large 'chmod 0750 ../kept/large'
`, f.copyOf(t, f.program), f.copyOf(t, large))
	if err != nil || got["mode"] != "done" || got["mode-large"] != "refused" {
		t.Fatalf("got %v (%v), want the mode of the small one changed and the large one refused: %s", got, err, out)
	}
}
