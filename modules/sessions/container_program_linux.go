// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// THE ENGINE'S PROGRAM IN A CONTAINER. The engine starts its own stages from the image it runs
// (confine.SelfImage), never from its path. A container runtime takes a path, so the file it mounts
// is whatever has that name when the container is made. Where another account can change that name,
// as in a data volume that a group may write, the file could be another program, which would be the
// container's first process and hold the session's environment. There the runtime is given a private
// copy of the running image. An installed program (root's, in root's directories) is mounted from
// its path, as it always was.

// programPath is the engine's path. A variable so a test can stand another file in for it.
var programPath = os.Executable

// programCopy is the copy the containers of this engine share while any of them runs.
var programCopy struct {
	sync.Mutex
	dir  string
	held int
}

// containerProgram says where the engine's program is mounted in a container and from which file, and
// returns the release of that file, which the caller calls once the container has ended.
func containerProgram() (engineProgram, func(), error) {
	path, err := programPath()
	if err != nil {
		return engineProgram{}, nil, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil && !replaceableByOthers(path) && !replaceableByOthers(resolved) {
		return engineProgram{path: resolved, source: resolved}, func() {}, nil
	}
	source, release, err := holdProgramCopy()
	if err != nil {
		return engineProgram{}, nil, fmt.Errorf("sessions: another account can replace the engine's program %s, and a private copy of it could not be made for the container: %w", path, err)
	}
	// The path as the engine knows it, which is also the one a hook command names.
	return engineProgram{path: path, source: source}, release, nil
}

// replaceableByOthers reports whether an account other than root and the engine's own can put another
// file at path: it owns the file or a directory on the way to it, or may write one of them. In a
// sticky directory only the owner of an entry renames it. A path that cannot be read is replaceable.
func replaceableByOthers(path string) bool {
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil {
			return true
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || (st.Uid != 0 && int64(st.Uid) != int64(os.Geteuid())) {
			return true
		}
		link, sticky := info.Mode()&os.ModeSymlink != 0, info.IsDir() && info.Mode()&os.ModeSticky != 0
		if info.Mode().Perm()&0o022 != 0 && !link && !sticky {
			return true
		}
		if p == filepath.Dir(p) {
			return false
		}
	}
}

// holdProgramCopy returns the shared copy of the running image, made by the first container that needs
// it and removed by the last release.
func holdProgramCopy() (string, func(), error) {
	programCopy.Lock()
	defer programCopy.Unlock()
	if programCopy.held == 0 {
		dir, err := copyProgram()
		if err != nil {
			return "", nil, err
		}
		programCopy.dir = dir
	}
	programCopy.held++
	var once sync.Once
	return filepath.Join(programCopy.dir, "olivares"), func() {
		once.Do(func() {
			programCopy.Lock()
			defer programCopy.Unlock()
			if programCopy.held--; programCopy.held == 0 {
				_ = os.RemoveAll(programCopy.dir)
			}
		})
	}, nil
}

// copyProgram copies the image this process runs, read from its own descriptor, into a new private
// directory. It refuses a place where the copy could be replaced too, or could not be executed.
func copyProgram() (_ string, err error) {
	image, err := confine.OwnImage()
	if err != nil {
		return "", err
	}
	// Beside the folder check's directory, never under the data directory (confine.ChildTempDir),
	// whose name may be the one that others can change.
	dir, err := os.MkdirTemp("", "olivares-program-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	// The container's process is the engine's user or one mapped to it: it searches the directory.
	if err := os.Chmod(dir, 0o711); err != nil {
		return "", err
	}
	if replaceableByOthers(dir) {
		return "", fmt.Errorf("another account can replace %s as well; set TMPDIR to a directory that only the engine's account can write", dir)
	}
	if noexec, err := confine.DirNoExec(dir); err != nil {
		return "", err
	} else if noexec {
		return "", fmt.Errorf("%s is on a file system mounted noexec; set TMPDIR to a directory where programs can run", dir)
	}
	file, err := os.OpenFile(filepath.Join(dir, "olivares"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	// The descriptor is shared and kept: it is read by offset, never by its position.
	_, err = io.Copy(file, io.NewSectionReader(image, 0, math.MaxInt64))
	if err == nil {
		err = file.Chmod(0o555)
	}
	if closed := file.Close(); err == nil {
		err = closed
	}
	return dir, err
}
