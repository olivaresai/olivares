// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A DR command (backup, verify, restore, inspect, drill) unpacks a bundle, or snapshots the
// store, in a scratch folder of its own. TMPDIR, when it is set, is the operator's choice and
// is used as it is. Without it the folder is not made in /tmp, which is memory on many hosts
// (tmpfs: Debian 13, Fedora, a container started with --tmpfs /tmp): a bundle of gigabytes
// would fill it and the host's memory with it. It is made in /var/tmp, which the FHS keeps on
// disk and systemd-tmpfiles ages out; else in the data directory's tmp, the engine's own
// scratch. A place held in memory, or without room for what the command writes, is passed
// over, and when none is left the command writes nothing and says what it needs. The engine's
// own restore uses the backup directory instead (MakeEngineScratch). A folder whose command was
// killed is removed by the next command of its kind that makes one in the same place.

// scratchSystemDir is the system's disk-backed temporary directory; a test replaces it.
var scratchSystemDir = "/var/tmp"

// ScratchPlaces are the folders a DR command makes its scratch folder in when TMPDIR is not
// set, in order: /var/tmp, then dataDir's tmp when a data directory is given.
func ScratchPlaces(dataDir string) []string {
	places := []string{scratchSystemDir}
	if dataDir != "" {
		places = append(places, filepath.Join(dataDir, "tmp"))
	}
	return places
}

// Scratch is a private scratch folder MakeScratch or MakeEngineScratch made. The process holds
// a lock on it (flock) for as long as it uses it; the kernel gives the lock back when the
// process ends, even killed, and a folder whose lock is free is one a sweep may remove.
type Scratch struct {
	// Dir is the folder.
	Dir  string
	lock *os.File
	// madeIn is the data directory's tmp, when the folder's making made it (makeDataTmp).
	madeIn string
}

// Remove removes the folder and gives its lock back.
func (s *Scratch) Remove() {
	_ = os.RemoveAll(s.Dir)
	if s.madeIn != "" {
		_ = os.Remove(s.madeIn) // only when it is empty: another command may use it by now
	}
	s.Keep()
}

// Keep gives the folder's lock back and leaves the folder where it is: a caller that keeps it
// renames it first, out of its prefix, so that no sweep takes it.
func (s *Scratch) Keep() {
	if s.lock != nil {
		_ = s.lock.Close()
		s.lock = nil
	}
}

// NoScratchError is a DR command refused before it wrote anything, because no scratch place
// it may use holds what it writes there.
type NoScratchError struct {
	// Need is the bytes the command writes in its scratch folder.
	Need uint64
	// TMPDIR is the operator's choice, when it was set: the only place tried.
	TMPDIR string
	// Tried are the places passed over, each with why.
	Tried []ScratchTried
	// Engine is a scratch folder of the engine (a restore from the console), where nobody can
	// run the command again with another TMPDIR.
	Engine bool
	// Fix, when set, is what to do, in place of the advice on room.
	Fix string
}

// ScratchTried is one place a scratch folder was not made in, and why.
type ScratchTried struct {
	Dir, Why string
}

func (e *NoScratchError) Error() string {
	var b strings.Builder
	switch {
	case e.Engine && e.TMPDIR != "":
		fmt.Fprintf(&b, "nothing was written: this needs a working folder with %d bytes free, and the folder the engine's TMPDIR names cannot take it:", e.Need)
	case e.Engine:
		fmt.Fprintf(&b, "nothing was written: this needs a working folder with %d bytes free in the backup directory, and it cannot take it:", e.Need)
	case e.TMPDIR != "":
		fmt.Fprintf(&b, "nothing was written: this command needs a scratch folder with %d bytes free, and the folder TMPDIR names cannot take it:", e.Need)
	default:
		fmt.Fprintf(&b, "nothing was written: this command needs a scratch folder with %d bytes free, and none of the places it uses can take it:", e.Need)
	}
	for _, t := range e.Tried {
		fmt.Fprintf(&b, "\n  %s: %s", t.Dir, t.Why)
	}
	switch {
	case e.Fix != "":
		b.WriteString("\n" + e.Fix)
	case e.Engine && e.TMPDIR != "":
		fmt.Fprintf(&b, "\nfree that much space there, or set TMPDIR in the engine's service environment to a folder on a disk with at least %d bytes free and restart the engine, then try again", e.Need)
	case e.Engine:
		fmt.Fprintf(&b, "\nfree that much space on that disk (older backups there can be deleted from Backups), or set TMPDIR in the engine's service environment to a folder on a disk with at least %d bytes free and restart the engine, then try again", e.Need)
	case e.TMPDIR != "":
		fmt.Fprintf(&b, "\nfree that much space there, or set TMPDIR to a folder on a disk with at least %d bytes free, and run the command again", e.Need)
	default:
		fmt.Fprintf(&b, "\nset TMPDIR to a folder on a disk with at least %d bytes free, for example TMPDIR=/srv/olivares-scratch, and run the command again", e.Need)
	}
	return b.String()
}

// MakeScratch makes a private folder (0700), named prefix followed by random digits, for a DR
// command that writes about need bytes in it (0: not known); the caller removes it (Remove). It
// is made in TMPDIR when that is set, else in the first of ScratchPlaces(dataDir) that is on
// disk, can be written and has room. The data directory's tmp is made for it when the data
// directory is there and its tmp is not, as on a new volume no engine has started on, and is
// removed with it. Before it makes one, it removes the folders of the same
// prefix left there by a process that ended without its cleanup (killed, a lost terminal). A
// *NoScratchError says that no place could take it.
func MakeScratch(prefix string, need uint64, dataDir string) (*Scratch, error) {
	if env := os.Getenv("TMPDIR"); env != "" {
		s, why := makeScratchIn(env, prefix, need, true)
		if why != "" {
			return nil, &NoScratchError{Need: need, TMPDIR: env, Tried: []ScratchTried{{env, why}}}
		}
		return s, nil
	}
	var tried []ScratchTried
	for _, place := range ScratchPlaces(dataDir) {
		made := false
		if dataDir != "" && place == filepath.Join(dataDir, "tmp") {
			var err error
			if made, err = makeDataTmp(place); err != nil {
				tried = append(tried, ScratchTried{place, err.Error()})
				continue
			}
		}
		s, why := makeScratchIn(place, prefix, need, false)
		if why == "" {
			if made {
				s.madeIn = place
			}
			return s, nil
		}
		if made {
			_ = os.Remove(place)
		}
		tried = append(tried, ScratchTried{place, why})
	}
	return nil, &NoScratchError{Need: need, Tried: tried}
}

// makeDataTmp makes tmp, the engine's own scratch in its data directory, private to the account
// that runs the command, and says whether it did. It makes that folder alone, never the data
// directory above it, and never through a link: one that is there already, whatever it is, is left
// as it is for makeScratchIn to judge.
func makeDataTmp(tmp string) (made bool, _ error) {
	err := os.Mkdir(tmp, 0o700)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	return err == nil, err
}

// MakeEngineScratch is MakeScratch for the engine's own work (a restore from the console): in
// TMPDIR when the engine's service sets it, else in backupDir, where the engine already writes
// its backups and their scratch, and which the hardened unit and the SELinux policy give it.
// The administrator chose both, so a place held in memory is used too. backupDir is never made.
func MakeEngineScratch(prefix string, need uint64, backupDir string) (*Scratch, error) {
	place, env := backupDir, os.Getenv("TMPDIR")
	if env != "" {
		place = env
	}
	s, why := makeScratchIn(place, prefix, need, true)
	fix := ""
	if why == "" {
		if why, fix = engineScratchLabelRefusal(s.Dir, place); why != "" {
			s.Remove()
		}
	}
	if why != "" {
		return nil, &NoScratchError{Need: need, TMPDIR: env, Engine: true, Tried: []ScratchTried{{place, why}}, Fix: fix}
	}
	return s, nil
}

// MakeScratchAt makes the scratch folder in place itself, whatever TMPDIR says, held as
// MakeScratch's are, after it removed the folders of the same prefix left there: the scratch of
// the engine's backup, which lives in the backup directory beside the bundle it builds.
func MakeScratchAt(place, prefix string) (*Scratch, error) {
	s, why := makeScratchIn(place, prefix, 0, true)
	if why != "" {
		return nil, fmt.Errorf("make a scratch folder in %s: %s", place, why)
	}
	return s, nil
}

// RemoveScratchLeftBehind removes, in place, the scratch folders of each prefix that no
// running process holds: what a process killed before its cleanup (an engine that crashed)
// left. The engine runs it on its backup directory when it starts.
func RemoveScratchLeftBehind(place string, prefixes ...string) {
	for _, prefix := range prefixes {
		removeScratchLeftBehind(place, prefix)
	}
}

// engineScratchKey carries, in DR work the engine runs in its own process, the backup
// directory of WithEngineScratch.
type engineScratchKey struct{}

// WithEngineScratch is ctx for DR work the engine runs in its own process (a restore from the
// console that runs the restore command in place): its scratch folders go where the engine's
// do (MakeEngineScratch in backupDir), not in /var/tmp or the data directory, which the
// engine's SELinux domain and its restore child may not use.
func WithEngineScratch(ctx context.Context, backupDir string) context.Context {
	return context.WithValue(ctx, engineScratchKey{}, backupDir)
}

// EngineScratchDir is the backup directory WithEngineScratch put in ctx.
func EngineScratchDir(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	dir, ok := ctx.Value(engineScratchKey{}).(string)
	return dir, ok
}

// CheckScratchRoom refuses, with a *NoScratchError, when the filesystem of dir, a scratch folder
// MakeScratch made, has no room for need more bytes; a filesystem it cannot read is not checked.
func CheckScratchRoom(dir string, need uint64) error {
	if fs, _, ok := roomProbe(dir); ok && fs.Avail < need {
		return &NoScratchError{Need: need, TMPDIR: os.Getenv("TMPDIR"), Tried: []ScratchTried{{dir, scratchShortWhy(fs)}}}
	}
	return nil
}

func scratchShortWhy(fs RoomFilesystem) string {
	return fmt.Sprintf("%d bytes free on the filesystem mounted at %s", fs.Avail, fs.MountPoint)
}

// makeScratchIn makes the scratch folder in place, or says why not. A place held in memory is
// used only when the operator named it (chosen).
func makeScratchIn(place, prefix string, need uint64, chosen bool) (*Scratch, string) {
	info, err := os.Stat(place)
	switch {
	case err != nil:
		return nil, err.Error()
	case !info.IsDir():
		return nil, "not a folder"
	}
	if fs, _, ok := roomProbe(place); ok {
		switch {
		case fs.Memory && !chosen:
			return nil, "it is held in memory (tmpfs), so it is not used unless TMPDIR names it"
		case fs.Avail < need:
			return nil, scratchShortWhy(fs)
		}
	}
	removeScratchLeftBehind(place, prefix)
	dir, err := os.MkdirTemp(place, prefix)
	if err != nil {
		return nil, err.Error()
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err.Error()
	}
	return &Scratch{Dir: dir, lock: lockScratch(dir)}, ""
}

// scratchSweepAge is how old a folder must be before a sweep looks at it: the lock is taken
// just after the folder is made, and a sweep never races that moment.
const scratchSweepAge = time.Minute

// removeScratchLeftBehind removes the folders <prefix><digits> of place (os.MkdirTemp's names)
// that no process holds: a process killed before its cleanup ran left them. The lock, not a
// process id, tells, so a command in another PID namespace (another container on the same
// volume, or its host) that still runs keeps its folder. A folder of another account, or one
// the sweep cannot lock (a filesystem without flock), is left as it is.
func removeScratchLeftBehind(place, prefix string) {
	entries, err := os.ReadDir(place)
	if err != nil {
		return
	}
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || !e.IsDir() || rest == "" || strings.Trim(rest, "0123456789") != "" {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < scratchSweepAge {
			continue
		}
		removeIfUnlocked(filepath.Join(place, e.Name()))
	}
}
