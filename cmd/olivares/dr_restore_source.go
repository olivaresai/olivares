// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"os/user"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/dr"
)

// restoredOwners is what a restore run as root knows of the engine's account: its ids where the
// backup was taken (from, as the bundle recorded them) and on this machine (to).
type restoredOwners struct {
	from, to dr.TreeAccount
}

// giveRestoredTrees sets in targets the account, uid and gid, that takes the entries the engine
// owned where the backup was taken. A tree that goes to its own place in the data directory tells
// them by its top directory, which the engine made. Any other registered folder may be a person's
// own, so it tells them by the ids the bundle records for the data directory (dr.SourceAccount), and
// keeps every number the backup recorded where the bundle does not say them. It does nothing when ok
// is false, as the run gives nothing away, nor for an account that is root.
func giveRestoredTrees(cipher *dr.KeyCipher, work string, m *dr.Manifest, dataDir string, targets []dr.TreeTarget, uid, gid int, ok bool) (restoredOwners, error) {
	if !ok || uid == 0 {
		return restoredOwners{}, nil
	}
	from, err := dr.SourceAccount(cipher, work, m, drDataTrees)
	if err != nil {
		return restoredOwners{}, err
	}
	o := restoredOwners{from: from, to: dr.TreeAccount{UID: uid, GID: gid}}
	for i, tg := range targets {
		targets[i].Account = &o.to
		if tg.Tree.Kind == dr.TreeKindFolder && (tg.Dest != tg.Tree.Path || !dataowner.Inside(tg.Dest, dataDir)) {
			targets[i].Source = &o.from
		}
	}
	return o, nil
}

// note says what became of the owners of the registered folders, or "" when there is nothing to
// say: the account has the same numbers on both machines, or every file was there already with the
// owner the restore gives it.
func (o restoredOwners) note(rep dr.TreeRestoreReport) string {
	if o.from == o.to {
		return ""
	}
	var lines []string
	if unknown := o.unknown(); rep.OwnerKept > 0 && unknown != "" {
		lines = append(lines, "note: the backup does not show the service account's "+unknown+" on the server it was taken on, so in the registered folders the files keep the number it recorded; compare it with the data directory's (stat -c '%u:%g %n' <folder>)")
	}
	if rep.OwnerMapped > 0 {
		whose, was, is := o.mapped()
		line := fmt.Sprintf("registered folders: %d files and folders (for example %s) belonged to the service account%s (%s) on the server the backup was taken on, and belong to it here (%s)",
			rep.OwnerMapped, rep.OwnerMappedAt, whose, was, is)
		if rep.OwnerKept > 0 {
			line += fmt.Sprintf("; %d have another owner or group, whose number was kept", rep.OwnerKept)
		}
		lines = append(lines, line)
		if o.mapsUID() {
			if u, err := user.LookupId(strconv.Itoa(o.from.UID)); err == nil {
				lines = append(lines, fmt.Sprintf("note: uid %d is the account %s on this server; the restore gave it none of the service account's files", o.from.UID, u.Username))
			}
		}
		if o.mapsGID() {
			if g, err := user.LookupGroupId(strconv.Itoa(o.from.GID)); err == nil {
				lines = append(lines, fmt.Sprintf("note: gid %d is the group %s on this server; the restore gave it none of the service account's files", o.from.GID, g.Name))
			}
		}
	}
	return strings.Join(lines, "\n")
}

// taken is the one case where the restore gives access nobody had: files that a number, another
// account's on the server the backup was taken on, opens to the service account here, as their owner,
// their group or a name in their ACL. The bundle says that number and no name, so the restore keeps
// it and says so as its last line, on every run and also when it fails, for what stays on the disk.
func (o restoredOwners) taken(rep dr.TreeRestoreReport) string {
	if rep.OwnerTaken == 0 {
		return ""
	}
	paths := strings.Join(rep.OwnerTakenAt, "\n  ")
	if more := rep.OwnerTaken - len(rep.OwnerTakenAt); more > 0 {
		paths += fmt.Sprintf("\n  and %d more", more)
	}
	return fmt.Sprintf("WARNING: %d files and folders now let this server's service account or its group (%d:%d) in, because the number of ANOTHER account or group of the server the backup was taken on is its number here. Check whose they are. Where it is the owner or the group, give them back (sudo chown -h <account>:<group> <path>); where it is a name in the ACL (getfacl <path>), take it out (sudo setfacl -x u:%d,g:%d <path>, and with -d for a folder's default ACL):\n  %s",
		rep.OwnerTaken, o.to.UID, o.to.GID, o.to.UID, o.to.GID, paths)
}

func (o restoredOwners) mapsUID() bool { return o.from.UID != dr.UnknownID && o.from.UID != o.to.UID }

// mapsGID is false for an account in root's group: nothing is given to that group.
func (o restoredOwners) mapsGID() bool {
	return o.from.GID != dr.UnknownID && o.from.GID != o.to.GID && o.to.GID != 0
}

// mapped is what the restore changed: whose the numbers are when they are only the group's, and the
// numbers there and here.
func (o restoredOwners) mapped() (whose, was, is string) {
	switch {
	case !o.mapsUID():
		return "'s group", strconv.Itoa(o.from.GID), strconv.Itoa(o.to.GID)
	case !o.mapsGID():
		return "", fmt.Sprintf("uid %d", o.from.UID), fmt.Sprintf("uid %d", o.to.UID)
	}
	return "", fmt.Sprintf("%d:%d", o.from.UID, o.from.GID), fmt.Sprintf("%d:%d", o.to.UID, o.to.GID)
}

// unknown names the ids the bundle does not say and the restore would have needed.
func (o restoredOwners) unknown() string {
	user, group := o.from.UID == dr.UnknownID, o.from.GID == dr.UnknownID && o.to.GID != 0
	switch {
	case user && group:
		return "user and group"
	case user:
		return "user"
	case group:
		return "group"
	}
	return ""
}
