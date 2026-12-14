// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// selinuxFS is where the kernel's SELinux interface is mounted. A variable so tests can stand
// for a policy.
var selinuxFS = "/sys/fs/selinux"

// selinuxAccessOpen opens the kernel's access interface for one question. A variable so tests
// can stand for a kernel that refuses the engine the question, or answers it.
var selinuxAccessOpen = func(name string) (io.ReadWriteCloser, error) {
	return os.OpenFile(name, os.O_RDWR, 0)
}

// selinuxAVDFlagsPermissive is the flag of an access answer for a permissive domain
// (SELINUX_AVD_FLAGS_PERMISSIVE).
const selinuxAVDFlagsPermissive = 1

// selinuxDirAccess asks the loaded policy (selinuxfs "access", as libselinux's
// security_compute_av does) whether a process of the engine's user and role in domain may pass
// through the directory path (search) or, unless through, also list it and change its entries.
// It names the permissions the policy refuses.
func selinuxDirAccess(domain, path string, through bool) error {
	label, err := folderLabel(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // not made yet: the tool makes it, and its parent is asked next
	}
	if err != nil {
		return fmt.Errorf("%w: %s: %v", errSELinuxLabelUnread, path, err)
	}
	scon, err := selinuxDomainContext(domain)
	if err != nil {
		return err
	}
	class, err := selinuxNumber(filepath.Join(selinuxFS, "class", "dir", "index"))
	if err != nil {
		return err
	}
	want := []string{"search"}
	if !through {
		want = []string{"search", "getattr", "open", "read", "write", "add_name", "remove_name"}
	}
	bits := map[string]uint32{}
	var requested uint32
	for _, perm := range want {
		n, err := selinuxNumber(filepath.Join(selinuxFS, "class", "dir", "perms", perm))
		if err != nil || n < 1 || n > 32 {
			return fmt.Errorf("%w: permission %s of class dir", errSELinuxCannotLook, perm)
		}
		bits[perm] = 1 << (n - 1)
		requested |= bits[perm]
	}
	f, err := selinuxAccessOpen(filepath.Join(selinuxFS, "access"))
	if err != nil {
		return fmt.Errorf("%w: %v", errSELinuxCannotLook, err)
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "%s %s %d\x00", scon, strings.TrimRight(label, "\x00"), class); err != nil {
		return fmt.Errorf("%w: %v", errSELinuxCannotLook, err)
	}
	buf := make([]byte, 256)
	n, err := f.Read(buf)
	if err != nil {
		return fmt.Errorf("%w: %v", errSELinuxCannotLook, err)
	}
	fields := strings.Fields(string(buf[:n]))
	if len(fields) < 1 {
		return fmt.Errorf("%w: an empty answer", errSELinuxCannotLook)
	}
	allowed, err := strconv.ParseUint(fields[0], 16, 32)
	if err != nil {
		return fmt.Errorf("%w: %v", errSELinuxCannotLook, err)
	}
	// The answer is "allowed decided auditallow auditdeny seqno flags"; a domain an administrator
	// made permissive (semanage permissive -a) refuses nothing, which its flags say.
	if len(fields) >= 6 {
		if flags, err := strconv.ParseUint(fields[5], 16, 32); err == nil && flags&selinuxAVDFlagsPermissive != 0 {
			return nil
		}
	}
	var refused []string
	for _, perm := range want {
		if uint32(allowed)&bits[perm] == 0 {
			refused = append(refused, perm)
		}
	}
	if len(refused) > 0 {
		return fmt.Errorf("%s may not %s it (type %s)", domain, strings.Join(refused, ", "), selinuxType(label))
	}
	return nil
}

// selinuxDomainContext is the engine's own context with its type replaced by domain: the
// context its tool runs in.
func selinuxDomainContext(domain string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b, err := os.ReadFile(selinuxCurrentAttrFile)
	if err != nil {
		return "", fmt.Errorf("%w: %v", errSELinuxCannotLook, err)
	}
	fields := strings.SplitN(strings.TrimRight(string(b), "\x00\n"), ":", 4)
	if len(fields) < 3 {
		return "", fmt.Errorf("%w: the engine's context %q", errSELinuxCannotLook, b)
	}
	fields[2] = domain
	return strings.Join(fields, ":"), nil
}

func selinuxNumber(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errSELinuxCannotLook, err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errSELinuxCannotLook, err)
	}
	return n, nil
}

// selinuxType is the type field of a label.
func selinuxType(label string) string {
	if fields := strings.SplitN(strings.TrimRight(label, "\x00"), ":", 4); len(fields) >= 3 {
		return fields[2]
	}
	return "unknown"
}
