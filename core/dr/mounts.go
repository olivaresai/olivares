// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"fmt"
	"strings"
)

// A folder whose mount is missing is not restored onto the disk underneath. When a registered folder
// lives on a disk the system mounts (fstab, a systemd mount unit) and that disk is not mounted, the
// folder's path still exists, or can be made, on the filesystem below: a restore wrote the folder there,
// exited 0, and the files were hidden the moment the disk was mounted again. CheckRestoreMounts refuses
// that before anything is written.

// RestoreDestination is a path a restore writes to, named for a person.
type RestoreDestination struct {
	What, Path string
	// Folder says it is a registered folder (--files-root can put it elsewhere).
	Folder bool
}

// MissingMountError is a restore refused because a path it writes lies under a mount point the
// system declares and nothing is mounted there.
type MissingMountError struct {
	Missing []MissingMount
}

// MissingMount is one destination under a declared mount point that is not mounted.
type MissingMount struct {
	Dest RestoreDestination
	// MountPoint is the declared mount point; DeclaredBy says where (/etc/fstab, a systemd unit).
	MountPoint, DeclaredBy string
	// Mount is the command that mounts it, "" when it cannot work: the disk the declaration names
	// is not on this machine (Absent names it).
	Mount, Absent string
	// Undeclare is what stops the system declaring it, for a disk that is gone for good.
	Undeclare string
}

func (e *MissingMountError) Error() string {
	var b strings.Builder
	b.WriteString("nothing was restored: a path this restore writes lies under a mount point the system declares, and nothing is mounted there; the restore would write onto the disk underneath, where the mounted filesystem hides it")
	folders := false
	for _, m := range e.Missing {
		fmt.Fprintf(&b, "\n  %s (%s): %s is a mount point in %s and is not mounted", m.Dest.What, m.Dest.Path, m.MountPoint, m.DeclaredBy)
		if m.Absent != "" {
			fmt.Fprintf(&b, "; the disk it names (%s) is not on this machine", m.Absent)
		}
		folders = folders || m.Dest.Folder
	}
	b.WriteString("\nany one of these, in this order, lets it through:")
	for _, m := range e.distinct() {
		if m.Mount != "" {
			fmt.Fprintf(&b, "\n  mount it, then run this restore again: %s", m.Mount)
		}
	}
	if folders {
		b.WriteString("\n  restore the folders under another directory: olivares dr restore … --files-root <directory>")
	}
	b.WriteString("\n  write on the disk underneath: olivares dr restore … --force (the files go onto the disk underneath the mount point, and the mounted filesystem hides them once it is mounted)")
	for _, m := range e.distinct() {
		fmt.Fprintf(&b, "\n  if the disk of %s is gone for good: %s is what declares it; %s, then run this restore again", m.MountPoint, m.DeclaredBy, m.Undeclare)
	}
	return b.String()
}

// distinct is one entry per mount point, in the order first met.
func (e *MissingMountError) distinct() []MissingMount {
	seen := map[string]bool{}
	var out []MissingMount
	for _, m := range e.Missing {
		if !seen[m.MountPoint] {
			seen[m.MountPoint] = true
			out = append(out, m)
		}
	}
	return out
}

// Warnings are the lines a restore given --force prints instead of refusing: one per path it writes
// under a declared mount point with nothing mounted there.
func (e *MissingMountError) Warnings() []string {
	out := make([]string, 0, len(e.Missing))
	for _, m := range e.Missing {
		out = append(out, fmt.Sprintf("warning: --force: %s (%s) is written on the disk underneath %s, a mount point in %s with nothing mounted there; once it is mounted, the mounted filesystem hides these files",
			m.Dest.What, m.Dest.Path, m.MountPoint, m.DeclaredBy))
	}
	return out
}
