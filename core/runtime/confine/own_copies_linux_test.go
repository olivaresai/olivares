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
	"unsafe"

	"golang.org/x/sys/unix"
)

// These make a child's helper, which is this test program too, one whose host refuses a mount on a
// file, as SELinux does for a label it has no rule for, or a new tmpfs.
const (
	noMountOverEnv = "OLIVARES_TEST_NO_MOUNT_OVER"
	noCoverEnv     = "OLIVARES_TEST_NO_COVER"
)

func init() {
	if os.Getenv(noMountOverEnv) != "" {
		bindFile = func(string, string) error { return unix.EACCES }
	}
	if os.Getenv(noCoverEnv) != "" {
		mountCover = func(string, uintptr, string) error { return unix.EPERM }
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
	if !strings.Contains(out, f.program) || !strings.Contains(out, "host policy refused mounting over it") {
		t.Errorf("log did not name %s and mount refusal reason: %s", f.program, out)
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
	if !strings.Contains(out, large) || !strings.Contains(out, "256 MiB launch copy limit") {
		t.Errorf("log did not name %s and size limit reason: %s", large, out)
	}
}

func createdEntryNamesFromInotify(t *testing.T, ifd int) []string {
	t.Helper()
	buf := make([]byte, 16<<10)
	var names []string
	for {
		n, err := unix.Read(ifd, buf)
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) || n <= 0 {
			break
		}
		if err != nil {
			t.Fatalf("read inotify: %v", err)
		}
		off := 0
		for off+unix.SizeofInotifyEvent <= n {
			ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
			off += unix.SizeofInotifyEvent
			end := min(off+int(ev.Len), n)
			rawName := strings.TrimRight(string(buf[off:end]), "\x00")
			if rawName != "" {
				names = append(names, rawName)
			}
			off = end
		}
	}
	return names
}

// watchCreated watches dir for names made in it or moved there; what it returns lists them.
func watchCreated(t *testing.T, dir string) func() []string {
	t.Helper()
	ifd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Fatalf("InotifyInit1: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(ifd) })
	if _, err := unix.InotifyAddWatch(ifd, dir, unix.IN_CREATE|unix.IN_MOVED_TO); err != nil {
		t.Fatalf("InotifyAddWatch: %v", err)
	}
	return func() []string { return createdEntryNamesFromInotify(t, ifd) }
}

// Another process that watches the folder the copies are made in, which the person's other sessions
// write too, never sees a name of one.
func TestAnOwnCopyNeverAppearsByNameInTheSharedFolder(t *testing.T) {
	f := newOwnCopyFixture(t)
	beside := filepath.Join(f.kept, "bin", "beside")
	f.write(t, beside, "beside")
	created := watchCreated(t, f.work)
	got, out, err := f.run(t, `
w mode 'chmod 0750 ../kept/bin/program ../kept/bin/beside'
echo "ran=$(../kept/bin/program) $(../kept/bin/beside)"
`, f.copyOf(t, f.program), f.copyOf(t, beside))
	if err != nil || got["mode"] != "done" || got["ran"] != "judged beside" {
		t.Fatalf("got %v (%v): %s", got, err, out)
	}
	if names := created(); len(names) != 0 {
		t.Fatalf("the shared folder showed %v while the child started", names)
	}
}

// The child reaches its own folder by its path: what covered it while the copy was made is gone. (The
// child's working directory does not show it, being below any cover.)
func TestTheFolderOfTheCopiesIsUncoveredBeforeTheChildStarts(t *testing.T) {
	f := newOwnCopyFixture(t)
	f.write(t, filepath.Join(f.work, "mine"), "mine")
	f.env = []string{"WORK=" + f.work}
	got, out, err := f.run(t, `
w mode 'chmod 0750 ../kept/bin/program'
echo "left=$(ls -A "$WORK")"
echo "mine=$(sh "$WORK/mine")"
w made 'echo made > "$WORK/made"'
`, f.copyOf(t, f.program))
	if err != nil || got["mode"] != "done" || got["left"] != "mine" || got["mine"] != "mine" || got["made"] != "done" {
		t.Fatalf("got %v (%v): %s", got, err, out)
	}
	if made, err := os.ReadFile(filepath.Join(f.work, "made")); err != nil || string(made) != "made\n" {
		t.Fatalf("what the child wrote in its folder is not there: %q (%v)", made, err)
	}
}

// Where the host refuses the tmpfs, the copy is made in the folder itself, and its name is gone before
// the child starts.
func TestAnOwnCopyIsMadeInTheFolderWhereTheHostRefusesACover(t *testing.T) {
	f := newOwnCopyFixture(t)
	f.env = []string{noCoverEnv + "=1"}
	created := watchCreated(t, f.work)
	got, out, err := f.run(t, `
w mode 'chmod 0750 ../kept/bin/program'
echo "ran=$(../kept/bin/program)"
echo "left=$(ls -A)"
`, f.copyOf(t, f.program))
	if left, ok := got["left"]; err != nil || got["mode"] != "done" || got["ran"] != "judged" || !ok || left != "" {
		t.Fatalf("got %v (%v): %s", got, err, out)
	}
	if names := created(); len(names) != 1 || !strings.HasPrefix(names[0], ".own-") {
		t.Fatalf("the folder showed %v, want the copy's name once", names)
	}
}

// A copy keeps its file's noexec, and it can be bound again, as a sandbox of the child's own does.
func TestAnOwnCopyKeepsNoexecAndCanBeBoundAgain(t *testing.T) {
	RequireConfined(t, MountsUnavailable())
	cmd := exec.Command(os.Args[0], "-test.run=^TestOwnCopyMountChild$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), "OLV_OWN_COPY_DIR="+realPath(t.TempDir()))
	enterMountNamespace(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestOwnCopyMountChild") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestOwnCopyMountChild is the test above in namespaces of its own.
func TestOwnCopyMountChild(t *testing.T) {
	dir := os.Getenv("OLV_OWN_COPY_DIR")
	if dir == "" {
		return
	}
	kept, work := filepath.Join(dir, "kept"), filepath.Join(dir, "work")
	program := filepath.Join(kept, "program")
	if err := errors.Join(os.Mkdir(kept, 0o755), os.Mkdir(work, 0o755), privateNamespace(),
		unix.Mount("tmpfs", kept, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "size=1m,mode=0755"),
		os.WriteFile(program, []byte("judged"), 0o640)); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(program)
	if err != nil {
		t.Fatal(err)
	}
	if err := showOwnCopies([]OwnCopy{{File: ReadFileOf(program, before), In: work}}); err != nil {
		t.Fatal(err)
	}
	after, err := os.Lstat(program)
	if err != nil || os.SameFile(before, after) {
		t.Fatalf("%s is no copy (%v)", program, err)
	}
	var on unix.Statfs_t
	if err := unix.Statfs(program, &on); err != nil || on.Flags&unix.ST_NOEXEC == 0 || on.Flags&unix.ST_RDONLY != 0 {
		t.Fatalf("the copy's mount has flags %#x (%v), want noexec and writable", on.Flags, err)
	}
	if err := bindFileReadOnly(program); err != nil {
		t.Fatalf("the copy cannot be bound again: %v", err)
	}
	if text, err := os.ReadFile(program); err != nil || string(text) != "judged" {
		t.Fatalf("the copy reads %q (%v)", text, err)
	}
}
