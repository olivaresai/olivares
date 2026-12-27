// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/hostcmd"
)

// A restore the engine runs hands each sealed member of the accounts tree to its child, which
// the Olivares Server policy runs in olivares_dr_t and lets read only a member of the backups'
// type or of the engine's /tmp scratch type (access rows DRT-33, DRT-47). A working folder of
// any other type (a backup directory an administrator made elsewhere and never labeled, or a
// TMPDIR outside /tmp and /var/tmp) would fail the restore part way, after the live data was
// set aside; it is refused before anything is written.
var (
	scratchSelfContext = "/proc/self/attr/current"
	scratchEnforce     = "/sys/fs/selinux/enforce"
	scratchLabelOf     = func(dir string) (string, error) {
		buf := make([]byte, 256)
		n, err := unix.Lgetxattr(dir, "security.selinux", buf)
		if err != nil {
			return "", err
		}
		return string(bytes.TrimRight(buf[:n], "\x00")), nil
	}
)

// engineDRChildReads are the types of the files the restore's child may read.
var engineDRChildReads = []string{"olivares_backups_t", "olivares_engine_tmp_t"}

// engineScratchLabelRefusal says why dir, the engine's new working folder in place, cannot serve
// a restore under the enforcing Olivares policy, and how to fix place; "" when it can or no such
// policy runs.
func engineScratchLabelRefusal(dir, place string) (why, fix string) {
	self, err := os.ReadFile(scratchSelfContext)
	if err != nil || selinuxType(string(bytes.TrimRight(self, "\x00\n"))) != "olivares_t" { // confine.EngineDomain
		return "", ""
	}
	if mode, err := os.ReadFile(scratchEnforce); err != nil || strings.TrimSpace(string(mode)) != "1" {
		return "", ""
	}
	label, err := scratchLabelOf(dir)
	typ := selinuxType(label)
	if err == nil {
		for _, ok := range engineDRChildReads {
			if typ == ok {
				return "", ""
			}
		}
		why = fmt.Sprintf("a folder made there has the SELinux type %s, and the restore of the persons' homes may read only %s", typ, strings.Join(engineDRChildReads, " or "))
	} else {
		why = fmt.Sprintf("the SELinux label of a folder made there cannot be read (%v)", err)
	}
	const tmpdir = "set TMPDIR in the engine's service environment to /var/tmp and restart the engine, then try again"
	if err == nil && !hostcmd.FolderFree(place, typ) {
		return why, "do not change the label of that folder: the type belongs to another service or to the system. Move the backups to a folder of their own, or " + tmpdir
	}
	return why, fmt.Sprintf("give that folder the backups' type (semanage fcontext -a -t olivares_backups_t %s and restorecon -R %s), or "+tmpdir,
		hostcmd.Word(hostcmd.FileContextRule(place)), hostcmd.Word(place))
}

func selinuxType(context string) string {
	f := strings.SplitN(context, ":", 4)
	if len(f) < 3 {
		return ""
	}
	return f[2]
}
