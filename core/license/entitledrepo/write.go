// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Write installs files under root ("/" on a host, a temporary directory in tests), each with Replace, owned by
// uid:gid. A missing parent directory is created with mode 0755. Running it again with the same files leaves the
// same files.
func Write(root string, files []File, uid, gid int) error {
	for _, f := range files {
		dir := filepath.Join(root, filepath.Dir(f.Path))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("entitledrepo: create %s: %w", dir, err)
		}
		if err := Replace(dir, filepath.Base(f.Path), f.Content, os.FileMode(f.Mode), uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// Replace replaces dir/name with content: a temporary file in the same directory, created new (O_EXCL, so a link
// planted at its name is never written through), given its owner and mode before the first byte, written, synced
// and renamed over the old one, then the directory is synced. A reader sees the old file or the new one, never half
// of one, and a symbolic link left at name is replaced, never followed. uid and gid -1 leave the owner as created.
func Replace(dir, name string, content []byte, perm os.FileMode, uid, gid int) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("entitledrepo: open %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	return replaceIn(root, name, content, perm, uid, gid)
}

// replaceIn is Replace inside a directory already opened as root.
func replaceIn(root *os.Root, name string, content []byte, perm os.FileMode, uid, gid int) (err error) {
	tmp := "." + name + ".tmp"
	if err := root.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("entitledrepo: remove a stale %s: %w", tmp, err)
	}
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("entitledrepo: create %s: %w", tmp, err)
	}
	defer func() {
		if err != nil {
			_ = root.Remove(tmp)
		}
	}()
	if uid != -1 || gid != -1 {
		err = f.Chown(uid, gid)
	}
	if err == nil {
		err = f.Chmod(perm) // the umask may have narrowed the created mode, and a 0644 file is wider than it
	}
	if err == nil {
		_, err = f.Write(content)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("entitledrepo: write %s: %w", tmp, err)
	}
	if err = root.Rename(tmp, name); err != nil {
		return fmt.Errorf("entitledrepo: replace %s: %w", name, err)
	}
	d, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("entitledrepo: sync %s: %w", root.Name(), err)
	}
	defer func() { _ = d.Close() }()
	if err = d.Sync(); err != nil {
		return fmt.Errorf("entitledrepo: sync %s: %w", root.Name(), err)
	}
	return nil
}
