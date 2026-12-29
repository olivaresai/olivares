// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// podmanCannotMapUsers reports that a rootless podman the engine starts cannot set up its user
// namespace: the engine may gain no privilege (the packaged service has NoNewPrivileges=true), and
// newuidmap needs one. Tests stand in for it.
var podmanCannotMapUsers = func() bool {
	set, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	return err == nil && set == 1 && os.Geteuid() != 0
}

// podmanService is the address of the podman service that the user manager of the engine's account
// runs (podman.socket), for an engine whose own podman cannot map users. That service is outside the
// engine's, runs as the same account and holds the same images. It is empty when the engine's podman
// works by itself, when the administrator names a service or a connection, and when the service is
// not on, sits under a link or writable directory, or belongs to another account.
func podmanService() string {
	if os.Getenv("CONTAINER_HOST") != "" || os.Getenv("CONTAINER_CONNECTION") != "" || !podmanCannotMapUsers() {
		return ""
	}
	dir := runtimeDirLookup()
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return ""
	}
	uid := os.Geteuid()
	for _, d := range []string{dir, filepath.Join(dir, "podman")} {
		info, err := os.Lstat(d)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
			return ""
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid {
			return ""
		}
	}
	socket := filepath.Join(dir, "podman", "podman.sock")
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return ""
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); !ok || int(owner.Uid) != uid {
		return ""
	}
	return "unix://" + socket
}

// privateClientDir ensures dir exists as an engine-owned 0700 directory (never a symbolic link)
// with no user D-Bus socket inside. On enforcing SELinux hosts, podman probes XDG_RUNTIME_DIR/bus
// before connecting to CONTAINER_HOST, and the policy denies olivares_t access to /run/user/<uid>/bus.
func privateClientDir(dir string) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return errors.New("client directory must be a clean absolute path")
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("client directory is not a plain directory")
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("client directory mode %04o allows group or other access", perm)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Geteuid() {
		return errors.New("client directory does not belong to the engine account")
	}
	return nil
}
