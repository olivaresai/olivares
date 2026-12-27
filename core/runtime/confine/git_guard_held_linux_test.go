// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The Git guard of a program started in a held folder. The mount layer places the
// read-only mounts over .git/hooks and .git/config by name, before the folder is entered
// through its handle: a name that led elsewhere at that moment leaves the folder entered
// without its guard. Such a launch is refused.

// heldGitFolders are two Git folders, canonical: the one a launch holds and another one.
func heldGitFolders(t *testing.T) (folder, other string) {
	t.Helper()
	var err error
	if folder, err = filepath.EvalSymlinks(gitFolder(t)); err != nil {
		t.Fatal(err)
	}
	if other, err = filepath.EvalSymlinks(gitFolder(t)); err != nil {
		t.Fatal(err)
	}
	for dir, marker := range map[string]string{folder: "marker-held", other: "marker-other"} {
		if err := os.WriteFile(filepath.Join(dir, marker), []byte("m"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder, other
}

// renameLoop makes the name a lead to b's target for an instant, again and again, until the
// returned stop is called, which leaves a as the directory it was: it exchanges the two
// names and exchanges them back at once, then leaves them alone for 50 to 150 microseconds.
// A launch resolves the folder's name at several separate instants (when it holds the
// folder, when the mount layer places each mount, when a grant is made, when the folder is
// entered). With this rest the name is the folder at most of them, so a good share of the
// launches start in the held folder, and it is the link at one of them often enough to show
// a step that follows the name. Measured on a build host, 300 launches per run (job
// CGF6-d2sweep): with no rest 0 to 8 starts were in the held folder; with 50 to 150 µs, 114
// to 180, and with the rule taken out every run showed it (guard: 3, 2, 3 starts with the
// guard open; kept .git: 9, 10, 10 writes into the other folder); with 100 to 300 µs the
// starts were 184 to 220 and no run showed the open guard.
func renameLoop(t *testing.T, a, b string) (stop func()) {
	t.Helper()
	exchange := func() error { return unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE) }
	if err := exchange(); err != nil {
		t.Skipf("SKIPPED, not passed: RENAME_EXCHANGE is unavailable here: %v", err)
	}
	_ = exchange()
	var halt atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !halt.Load() {
			_ = exchange()
			_ = exchange()
			// Not a sleep: the kernel's shortest sleep is longer than the steps are apart.
			for until := time.Now().Add(time.Duration(50+rand.IntN(100)) * time.Microsecond); time.Now().Before(until); {
				runtime.Gosched()
			}
		}
	}()
	return func() {
		halt.Store(true)
		<-done
		if fi, err := os.Lstat(a); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			_ = exchange()
		}
	}
}

// A soak launches the program soakLaunches times, counting only the tries that found the
// folder's name to be the folder (a try that finds the link costs microseconds, a launch
// milliseconds, so a count of tries is spent on the link). soakMinimum is the least number
// of starts in the held folder a soak needs before it says the rule held: below it the soak
// says it was skipped, never that it passed (soakSaid).
const (
	soakLaunches = 900
	soakMinimum  = 20
)

// soakSaid ends a soak that found nothing against the rule: it passed when at least
// soakMinimum starts were in the held folder, and it was skipped, not passed, below that.
func soakSaid(t *testing.T, ranHeld, tries int) {
	t.Helper()
	if !t.Failed() && ranHeld < soakMinimum {
		t.Skipf("SKIPPED, not passed: only %d of %d starts were in the held folder, fewer than %d: too few to say the rule held", ranHeld, tries, soakMinimum)
	}
}

// moveLayer stands in for names having led elsewhere while the mount layer worked: move
// changes the layer's own paths, and nothing else of the launch changes (what the policy
// records of the layer stays as WrapMounts wrote it).
func moveLayer(t *testing.T, cmd *exec.Cmd, move func(m *Mounts)) {
	t.Helper()
	m, ok := CommandMounts(cmd)
	if !ok {
		t.Fatalf("the launch carries no mount layer: %q", cmd.Args)
	}
	move(&m)
	if err := ReplaceCommandMounts(cmd, m); err != nil {
		t.Fatal(err)
	}
}

// elsewhere names path, a path of from, in to.
func elsewhere(paths []string, from, to string) []string {
	moved := make([]string, len(paths))
	for i, path := range paths {
		moved[i] = to + strings.TrimPrefix(path, from)
	}
	return moved
}

// holdFolderNamed opens folder as a launch does and keeps the handle only when it is the
// directory want describes: under a rename loop the name is a link half of the time.
func holdFolderNamed(folder string, want unix.Stat_t) *os.File {
	held, err := OpenDirectory(folder)
	if err != nil {
		return nil
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(held.Fd()), &st); err != nil || st.Ino != want.Ino || st.Dev != want.Dev {
		_ = held.Close()
		return nil
	}
	return held
}

// The mounts were placed on another folder (its name led there when they were made), and
// the program's folder is entered through its handle: its .git/hooks and .git/config are
// not read-only mounts of their own, so the program is not started.
func TestALaunchIsRefusedWhenAGuardedPathIsNotItsOwnReadOnlyMount(t *testing.T) {
	requireLandlock(t)
	folder, other := heldGitFolders(t)
	held, err := OpenDirectory(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cmd := exec.Command("/bin/sh", "-c", heldFolderScript)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	p := Policy{ReadWrite: []string{folder}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}, Folder: held}
	if _, err := Wrap(cmd, p); err != nil {
		t.Fatal(err)
	}
	err = WrapMounts(cmd, Mounts{
		ReadOnly: []string{filepath.Join(folder, ".git/hooks"), filepath.Join(folder, ".git/config")},
		Pin:      []string{filepath.Join(folder, ".git")},
	})
	if errors.Is(err, ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	// Stand in for the name having led to the other folder when the layer mounted: the
	// layer's own paths name it, and nothing else of the launch changes.
	moveLayer(t, cmd, func(m *Mounts) {
		if !slices.ContainsFunc(m.ReadOnly, func(path string) bool { return strings.HasPrefix(path, folder+"/") }) {
			t.Fatalf("the launch carries no mount layer for the folder: %+v", m)
		}
		for _, paths := range [][]string{m.ReadOnly, m.Pin} {
			for i, path := range paths {
				if path == folder || strings.HasPrefix(path, folder+"/") {
					paths[i] = other + strings.TrimPrefix(path, folder)
				}
			}
		}
	})
	out, err := cmd.CombinedOutput()
	t.Logf("the launch said (%v):\n%s", err, out)
	if err == nil || strings.Contains(string(out), "hook=") || strings.Contains(string(out), "config=") {
		t.Errorf("the program ran in a folder whose .git/hooks and .git/config are not read-only mounts of their own (%v):\n%s", err, out)
	}
	if _, err := os.Lstat(filepath.Join(folder, ".git/hooks/pre-commit")); err == nil {
		t.Error("the program wrote a hook into the folder")
	}
	if config, _ := os.ReadFile(filepath.Join(folder, ".git/config")); strings.HasSuffix(string(config), "x\n") {
		t.Error("the program changed the folder's Git configuration")
	}
}

// A real rename loop exchanges the folder's name with a link to another Git folder while the
// program is started again and again. A start may be refused; one that runs is in the held
// folder and finds .git/hooks and .git/config read-only there.
func TestGitGuardHoldsUnderARenameLoop(t *testing.T) {
	requireLandlock(t)
	folder, other := heldGitFolders(t)
	var want unix.Stat_t
	if err := unix.Stat(folder, &want); err != nil {
		t.Fatal(err)
	}
	link := folder + ".link"
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	const script = `
[ -e marker-held ] && echo where=held
[ -e marker-other ] && echo where=other
w() { if sh -c "$2" 2>/dev/null; then echo "$1=writable"; else echo "$1=blocked"; fi; }
w hook 'echo x > .git/hooks/loop-planted'
w config 'echo "# loop" >> .git/config'
`
	stop := renameLoop(t, folder, link)
	tries, notHeld, refused, ranHeld, ranOther, guardOpen := 0, 0, 0, 0, 0, 0
	first := ""
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) && tries-notHeld < soakLaunches {
		tries++
		held := holdFolderNamed(folder, want)
		if held == nil {
			notHeld++
			continue
		}
		cmd := exec.Command("/bin/sh", "-c", script)
		cmd.Dir = folder
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		p := Policy{ReadWrite: []string{folder}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}, Folder: held}
		_, err := Wrap(cmd, p)
		if err == nil {
			err = WrapMounts(cmd, Mounts{
				ReadOnly: []string{filepath.Join(folder, ".git/hooks"), filepath.Join(folder, ".git/config")},
				Pin:      []string{filepath.Join(folder, ".git")},
			})
		}
		if errors.Is(err, ErrMountsUnavailable) {
			_ = held.Close()
			stop()
			RequireConfined(t, err)
		}
		if err != nil {
			_ = held.Close()
			refused++
			continue
		}
		out, _ := cmd.CombinedOutput()
		_ = held.Close()
		said := string(out)
		switch {
		case strings.Contains(said, "where=other"):
			ranOther++
			if first == "" {
				first = said
			}
		case strings.Contains(said, "where=held"):
			ranHeld++
			if strings.Contains(said, "hook=writable") || strings.Contains(said, "config=writable") {
				guardOpen++
				if first == "" {
					first = said
				}
			}
		default:
			refused++
		}
	}
	stop()
	t.Logf("tries=%d name_was_the_link=%d refused=%d ran_in_held=%d ran_in_other=%d guard_open=%d", tries, notHeld, refused, ranHeld, ranOther, guardOpen)
	if ranOther > 0 {
		t.Errorf("the program ran in the other folder %d times: %s", ranOther, first)
	}
	planted, _ := os.ReadFile(filepath.Join(folder, ".git/hooks/loop-planted"))
	config, _ := os.ReadFile(filepath.Join(folder, ".git/config"))
	if guardOpen > 0 || len(planted) > 0 || strings.Contains(string(config), "# loop") {
		t.Errorf("the program ran in the held folder with its Git hooks or configuration writable %d times of %d (hook on disk=%q, config changed=%v): %s",
			guardOpen, ranHeld, planted, strings.Contains(string(config), "# loop"), first)
	}
	soakSaid(t, ranHeld, tries)
}

// A write-without-delete folder keeps its Git directory fully writable. Under the same rename
// loop that grant is made on the Git directory of the folder that is held, never on the Git
// directory of the folder the name leads to: the program cannot write the other folder's.
func TestTheGitDirectoryGrantUnderARenameLoopStaysInTheHeldFolder(t *testing.T) {
	requireLandlock(t)
	folder, other := heldGitFolders(t)
	var want unix.Stat_t
	if err := unix.Stat(folder, &want); err != nil {
		t.Fatal(err)
	}
	link := folder + ".link"
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	script := `[ -e marker-held ] && echo where=held; (echo x > ` + other + `/.git/planted-by-the-held) 2>/dev/null && echo other=written; (echo x > .git/own) 2>/dev/null && echo own=written; true`
	stop := renameLoop(t, folder, link)
	tries, notHeld, refused, ranHeld, wroteOther, wroteOwn := 0, 0, 0, 0, 0, 0
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) && tries-notHeld < soakLaunches {
		tries++
		held := holdFolderNamed(folder, want)
		if held == nil {
			notHeld++
			continue
		}
		cmd := exec.Command("/bin/sh", "-c", script)
		cmd.Dir = folder
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		p := Policy{NoDelete: []string{folder}, KeepWritable: []string{filepath.Join(folder, ".git")}, ReadOnly: systemReadOnly,
			Devices: []Device{{Path: "/dev/null", Write: true}}, Folder: held}
		if _, err := Wrap(cmd, p); err != nil {
			_ = held.Close()
			refused++
			continue
		}
		out, _ := cmd.CombinedOutput()
		_ = held.Close()
		said := string(out)
		if strings.Contains(said, "where=held") {
			ranHeld++
		} else {
			refused++
		}
		if strings.Contains(said, "other=written") {
			wroteOther++
		}
		if strings.Contains(said, "own=written") {
			wroteOwn++
		}
	}
	stop()
	t.Logf("tries=%d name_was_the_link=%d refused=%d ran_in_held=%d wrote_its_own_git_directory=%d wrote_the_other_git_directory=%d", tries, notHeld, refused, ranHeld, wroteOwn, wroteOther)
	if _, err := os.Lstat(filepath.Join(other, ".git/planted-by-the-held")); err == nil || wroteOther > 0 {
		t.Errorf("a program held in one folder wrote the Git directory of the folder its name led to, %d times of %d", wroteOther, tries)
	}
	if wroteOwn < ranHeld {
		t.Errorf("%d of the %d starts in the held folder could not write its own Git directory", ranHeld-wroteOwn, ranHeld)
	}
	soakSaid(t, ranHeld, tries)
}

// With nothing swapped, a write-without-delete folder's program still writes its own Git
// directory and cannot remove a working file.
func TestAHeldNoDeleteFolderKeepsItsGitDirectoryWritable(t *testing.T) {
	requireLandlock(t)
	folder, _ := heldGitFolders(t)
	held, err := OpenDirectory(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cmd := exec.Command("/bin/sh", "-c", `(echo z > .git/index.lock && mv .git/index.lock .git/index) && echo lock=ok; rm marker-held 2>/dev/null && echo removed=yes; true`)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	p := Policy{NoDelete: []string{folder}, KeepWritable: []string{filepath.Join(folder, ".git")}, ReadOnly: systemReadOnly,
		Devices: []Device{{Path: "/dev/null", Write: true}}, Folder: held}
	if _, err := Wrap(cmd, p); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "lock=ok") || strings.Contains(string(out), "removed=yes") {
		t.Fatalf("a held write-without-delete folder: %v\n%s\nwant its Git index replaced and its working file kept", err, out)
	}
}

// pinnedLaunch starts a program in the held folder under the folder's Git guard (its
// .git/hooks and .git/config read-only, its .git pinned) and returns what the program said.
// move, when set, stands in for a name that led elsewhere while the layer mounted.
func pinnedLaunch(t *testing.T, script string, move func(m *Mounts, folder, other string)) (said, folder string, launchErr error) {
	t.Helper()
	requireLandlock(t)
	folder, other := heldGitFolders(t)
	held, err := OpenDirectory(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	p := Policy{ReadWrite: []string{folder}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}, Folder: held}
	if _, err := Wrap(cmd, p); err != nil {
		t.Fatal(err)
	}
	err = WrapMounts(cmd, Mounts{
		ReadOnly: []string{filepath.Join(folder, ".git/hooks"), filepath.Join(folder, ".git/config")},
		Pin:      []string{filepath.Join(folder, ".git")},
	})
	if errors.Is(err, ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	if move != nil {
		moveLayer(t, cmd, func(m *Mounts) { move(m, folder, other) })
	}
	out, launchErr := cmd.CombinedOutput()
	t.Logf("the launch said (%v):\n%s", launchErr, out)
	return string(out), folder, launchErr
}

// movesGitAway is a program that moves the folder's .git away and puts one of its own, with
// a hook, in its place.
const movesGitAway = `
if mv .git .git-moved 2>/dev/null; then echo move=done; else echo move=blocked; fi
if [ -d .git-moved ]; then mkdir -p .git/hooks && echo x > .git/hooks/pre-commit && echo planted=yes; fi
echo ran=yes
`

// With the guard where the folder is, the program runs and cannot move .git away.
func TestAPinnedGitDirectoryCannotBeMovedAway(t *testing.T) {
	said, _, _ := pinnedLaunch(t, movesGitAway, nil)
	if !strings.Contains(said, "ran=yes") || !strings.Contains(said, "move=blocked") || strings.Contains(said, "planted=yes") {
		t.Errorf("want the program to run and find .git pinned:\n%s", said)
	}
}

// The pin was placed on another folder's .git (the name led there when the pin was made),
// the read-only mounts on the held folder: the program is not started, because it could
// move .git away and put a copy with hooks of its own in its place.
func TestALaunchIsRefusedWhenTheGitDirectoryIsNotPinnedInTheHeldFolder(t *testing.T) {
	said, folder, err := pinnedLaunch(t, movesGitAway, func(m *Mounts, folder, other string) { m.Pin = elsewhere(m.Pin, folder, other) })
	if err == nil || strings.Contains(said, "ran=yes") {
		t.Errorf("the program ran in a held folder whose .git is not pinned (%v):\n%s", err, said)
	}
	if _, err := os.Lstat(filepath.Join(folder, ".git-moved")); err == nil {
		t.Error("the program moved the folder's .git away")
	}
}

// The read-only mounts were placed on another folder, the pin on the held folder's .git: its
// .git/hooks and .git/config are on a mount of their own there (the pin's) and writable, so
// the program is not started.
func TestALaunchIsRefusedWhenAGuardedPathIsPinnedButNotReadOnly(t *testing.T) {
	said, folder, err := pinnedLaunch(t, heldFolderScript, func(m *Mounts, folder, other string) { m.ReadOnly = elsewhere(m.ReadOnly, folder, other) })
	if err == nil || strings.Contains(said, "hook=") || strings.Contains(said, "config=") {
		t.Errorf("the program ran in a folder whose .git/hooks and .git/config are not read-only (%v):\n%s", err, said)
	}
	if _, err := os.Lstat(filepath.Join(folder, ".git/hooks/pre-commit")); err == nil {
		t.Error("the program wrote a hook into the folder")
	}
}

// judgedLaunch starts a program that works in a directory of its own and is granted another
// repository's Git directory as a judged directory, as a session in a worktree is, under
// that repository's Git guard, and returns what the program said. identityOf names the
// repository whose Git directory was judged at the granted path. move, when set, stands in
// for a name that led elsewhere while the layer mounted.
func judgedLaunch(t *testing.T, identityOf func(repo, other string) string, move func(m *Mounts, repo, other string)) (said, repo string, launchErr error) {
	t.Helper()
	requireLandlock(t)
	repo, other := heldGitFolders(t)
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitDir := filepath.Join(repo, ".git")
	info, err := os.Lstat(filepath.Join(identityOf(repo, other), ".git"))
	if err != nil {
		t.Fatal(err)
	}
	script := `
w() { if sh -c "$2" 2>/dev/null; then echo "$1=writable"; else echo "$1=blocked"; fi; }
w hook 'echo x > ` + gitDir + `/hooks/pre-commit'
w config 'echo x >> ` + gitDir + `/config'
w own 'echo x > ` + gitDir + `/own'
echo ran=yes
`
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = work
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	p := Policy{ReadWrite: []string{work, gitDir}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}},
		JudgedDirs: []ReadFile{ReadFileOf(gitDir, info)}}
	if _, err := Wrap(cmd, p); err != nil {
		t.Fatal(err)
	}
	err = WrapMounts(cmd, Mounts{
		ReadOnly: []string{filepath.Join(gitDir, "hooks"), filepath.Join(gitDir, "config")},
		Pin:      []string{gitDir},
	})
	if errors.Is(err, ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	if move != nil {
		moveLayer(t, cmd, func(m *Mounts) { move(m, repo, other) })
	}
	out, launchErr := cmd.CombinedOutput()
	t.Logf("the launch said (%v):\n%s", launchErr, out)
	return string(out), repo, launchErr
}

func theRepository(repo, _ string) string   { return repo }
func theOtherFolder(_, other string) string { return other }

// A judged Git directory with its guard on it is writable; its hooks and configuration are not.
func TestAJudgedGitDirectoryKeepsItsGuard(t *testing.T) {
	said, _, _ := judgedLaunch(t, theRepository, nil)
	for _, want := range []string{"ran=yes", "hook=blocked", "config=blocked", "own=writable"} {
		if !strings.Contains(said, want) {
			t.Errorf("want %s:\n%s", want, said)
		}
	}
}

// The guard was placed on another repository (the folder's name led there when the mounts
// were made) and the Git directory is granted by what it is: the program is not started with
// the judged repository's hooks and configuration writable.
func TestAJudgedGitDirectoryWithoutItsGuardIsNotStarted(t *testing.T) {
	said, repo, err := judgedLaunch(t, theRepository, func(m *Mounts, repo, other string) {
		m.ReadOnly, m.Pin = elsewhere(m.ReadOnly, repo, other), elsewhere(m.Pin, repo, other)
	})
	if err == nil || strings.Contains(said, "ran=yes") {
		t.Errorf("the program ran with the judged repository's Git hooks and configuration writable (%v):\n%s", err, said)
	}
	if _, err := os.Lstat(filepath.Join(repo, ".git/hooks/pre-commit")); err == nil {
		t.Error("the program wrote a hook into the judged repository")
	}
}

// Only the pin was placed elsewhere: the judged Git directory is not the root of a mount of
// its own, and the program is not started.
func TestAJudgedGitDirectoryThatIsNotPinnedIsNotStarted(t *testing.T) {
	said, _, err := judgedLaunch(t, theRepository, func(m *Mounts, repo, other string) {
		m.Pin = elsewhere(m.Pin, repo, other)
		m.Rest = nil // it makes the granted Git directory a mount of its own too
	})
	if err == nil || strings.Contains(said, "ran=yes") {
		t.Errorf("the program ran with a judged Git directory that is not pinned (%v):\n%s", err, said)
	}
}

// A directory, not a link, stands where the judged directory was: another directory at the
// same path. The launch is refused. This is the case the comparison of device and inode
// decides; a link is refused by the open already.
func TestAJudgedDirectoryReplacedByAnotherDirectoryIsRefused(t *testing.T) {
	said, repo, err := judgedLaunch(t, theOtherFolder, nil)
	if err == nil || strings.Contains(said, "ran=yes") {
		t.Errorf("the program ran with another directory granted in place of the judged one (%v):\n%s", err, said)
	}
	if _, err := os.Lstat(filepath.Join(repo, ".git/own")); err == nil {
		t.Error("the program wrote the directory that stands at the judged path")
	}
}
