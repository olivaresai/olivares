// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// checkBackupOutput refuses, in plain words and before any work is done, a --out that cannot take the
// bundle: a directory that does not exist, one that is not a directory, or one this user cannot write.
// The bundle is written beside --out and renamed over it, so the directory is what must be right. An
// existing --out that is not a regular file (a device, a pipe) is written through and is left alone.
func checkBackupOutput(out string) error {
	if info, err := os.Lstat(out); err == nil && !info.Mode().IsRegular() {
		return nil
	}
	dir := filepath.Dir(out)
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("the output directory %s does not exist: create it (sudo install -d -m 0700 %s) or pass --out in a directory that exists", dir, shellQuote(dir))
	case errors.Is(err, fs.ErrPermission):
		return backupPermissionError(dir)
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("%s is not a directory: pass --out in a directory that exists", dir)
	}
	probe, err := os.CreateTemp(dir, ".drbundle-probe-*")
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return backupPermissionError(dir)
		}
		return err
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

// backupPermissionError says what a permission refusal means for dr backup: on a package install the
// data directory and its keys belong to the service account, so the command runs as root.
func backupPermissionError(path string) error {
	return fmt.Errorf("permission denied on %s: run the command as root (sudo olivares dr backup ...), or pass a --out directory you can write", path)
}

// explainBackupError turns a raw permission refusal that surfaced while the bundle was being built
// (a key or a file of the data directory) into the cause and the remedy. Any other error is returned as it is.
func explainBackupError(err error) error {
	if err == nil {
		return nil
	}
	var pe *fs.PathError
	if errors.As(err, &pe) && errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("permission denied on %s: the data directory belongs to the service account, so run the command as root (sudo olivares dr backup ...): %w", pe.Path, err)
	}
	return err
}
