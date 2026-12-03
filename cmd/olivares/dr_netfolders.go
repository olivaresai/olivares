// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/internal/netfolderunits"
	"github.com/olivaresai/olivares/core/dr"
)

// netfolderUnitDir is the directory a backup reads the network folders' units from: the
// units alone, in every edition. Tests replace it with a temporary directory.
var netfolderUnitDir = netfolderunits.SystemUnitDir

// drNetfolderTree is the data subtree a restore writes the network folders' units to.
const drNetfolderTree = "netfolders"

// drNetfolderTrees stages the mount and automount units of this host's network folders
// (`olivares netfolder add`) in scratch and returns them as one data tree, so a restore
// on a clean host has what it needs to mount the folders again. The units hold no secret:
// an SMB mount names its credential file, it does not contain it. The credential files
// themselves are not carried, so no password is in the bundle; each is listed as not
// included, and the README staged with the units says how to write it again. The shares'
// files are not here either: a network folder is registered with backup off, and its file
// server keeps them.
func drNetfolderTrees(scratch string) ([]dr.TreeSource, []dr.NotIncluded, error) {
	unitDir := netfolderUnitDir
	folders, unreadable, err := netfolderunits.Read(unitDir)
	if err != nil {
		// The engine's own account may be refused the unit directory (the appliance's
		// SELinux policy grants no read of it yet): the bundle then says so.
		return nil, []dr.NotIncluded{{Kind: dr.TreeKindData, Name: drNetfolderTree, Path: unitDir,
			Reason: "the unit directory could not be read (" + err.Error() + "), so the backup carries no network folder's units"}}, nil
	}
	var left []dr.NotIncluded
	for _, unit := range unreadable {
		left = append(left, dr.NotIncluded{Kind: dr.TreeKindData, Name: "netfolder-unit-" + filepath.Base(unit), Path: unit,
			Reason: "the unit could not be read, so the backup cannot tell whether it belongs to a network folder"})
	}
	if len(folders) == 0 {
		return nil, left, nil
	}
	dir := filepath.Join(scratch, drNetfolderTree)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	var list strings.Builder
	for _, f := range folders {
		for _, unit := range []string{f.MountFile, f.AutomountFile} {
			text, err := os.ReadFile(unit)
			if err != nil {
				return nil, nil, fmt.Errorf("read the unit of the network folder %s: %w", f.Name, err)
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.Base(unit)), text, 0o644); err != nil {
				return nil, nil, err
			}
		}
		credential := "none (NFS)"
		if f.Credential != "" {
			credential = f.Credential
			left = append(left, dr.NotIncluded{Kind: dr.TreeKindData, Name: "netfolder-" + f.Name + "-credential", Path: f.Credential,
				Reason: "the SMB login of the network folder " + f.Name + " is not carried, so no password is in the backup; write it again on restore (" + drNetfolderTree + "/README.txt in the restored data directory)"})
		}
		fmt.Fprintf(&list, "  %s  %s %s, mounted at %s\n    units: %s, %s\n    credential to write again: %s\n",
			f.Name, f.Type, f.What, f.Where, filepath.Base(f.MountFile), filepath.Base(f.AutomountFile), credential)
	}
	readme := "These are the systemd units of this server's network folders, as `olivares netfolder add` wrote them.\n" +
		"The backup carries no file of the shares (their file servers keep them), and no SMB user or password:\n" +
		"both were only in the credential file. Know them from elsewhere (the file server's administrator,\n" +
		"or, for a folder that is one person's own, that person).\n\n" +
		"To mount them on the restored server, as root, from this directory:\n\n" +
		"  install -m 0644 ./*.mount ./*.automount /etc/systemd/system/\n\n" +
		"For each SMB folder, write its credential file again with the share's user and password:\n\n" +
		"  install -d -m 0700 /etc/olivares/netfolders\n" +
		"  read -rs PASSWORD\n" +
		"  ( umask 077; printf 'username=%s\\npassword=%s\\n' '<user>' \"$PASSWORD\" > <credential file> )\n" +
		"  unset PASSWORD\n\n" +
		"Then start each folder's automount:\n\n" +
		"  systemctl daemon-reload\n" +
		"  systemctl enable --now <automount unit>\n\n" +
		"Folders:\n\n" + list.String() +
		"\nSee \"Network folders\" in the disaster-recovery runbook (docs/DR-RUNBOOK.md).\n"
	if err := os.WriteFile(filepath.Join(dir, "README.txt"), []byte(readme), 0o644); err != nil {
		return nil, nil, err
	}
	return []dr.TreeSource{{Kind: dr.TreeKindData, Name: drNetfolderTree, Path: dir}}, left, nil
}
