// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package netfolderunits reads the stored systemd units of this host's network folders from
// the unit files alone: it asks systemd nothing, mounts nothing and writes nothing. A backup
// carries those units in every edition, so a restore on a clean host has what it needs to
// mount the folders again. Installing a folder and reading its live state are not here.
package netfolderunits

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// SystemUnitDir is where systemd reads local units, and where a network folder's units are.
const SystemUnitDir = "/etc/systemd/system"

// Description starts the Description= line of both units of a network folder; Read
// recognizes a folder's units by it.
const Description = "Olivares network folder "

// Folder is one network folder as its unit files describe it.
type Folder struct {
	Name  string
	Type  string
	What  string
	Where string
	// MountFile and AutomountFile are the paths of its two units.
	MountFile     string
	AutomountFile string
	// Credential is the SMB credential file its mount reads (the credentials= option),
	// empty for NFS.
	Credential string
	// MountContext is the SELinux label the mount unit was installed with (the context=
	// option), empty when the host did not use one.
	MountContext string
}

// Read reads the network folders whose units are in unitDir. An automount without its
// mount unit is not a folder that can mount, and is left out. A unit directory that does
// not exist has no folders. A unit directory that cannot be read is an error, and a unit
// that cannot be read is returned in unreadable, so a caller that must not miss a folder
// (a backup) can say what it could not see.
func Read(unitDir string) (folders []Folder, unreadable []string, err error) {
	entries, err := os.ReadDir(unitDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".automount") {
			continue
		}
		file := filepath.Join(unitDir, entry.Name())
		auto, err := os.ReadFile(file)
		if err != nil {
			unreadable = append(unreadable, file)
			continue
		}
		if !strings.Contains(string(auto), "\nDescription="+Description) {
			continue
		}
		base := strings.TrimSuffix(file, ".automount")
		mount, err := os.ReadFile(base + ".mount")
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			unreadable = append(unreadable, base+".mount")
			continue
		}
		where := unitValue(string(auto), "Where")
		f := Folder{
			Name: path.Base(where), Type: unitValue(string(mount), "Type"), What: unitValue(string(mount), "What"), Where: where,
			MountFile: base + ".mount", AutomountFile: file,
		}
		for _, option := range strings.Split(unitValue(string(mount), "Options"), ",") {
			key, value, _ := strings.Cut(option, "=")
			switch key {
			case "credentials":
				f.Credential = value
			case "context":
				f.MountContext = value
			}
		}
		folders = append(folders, f)
	}
	return folders, unreadable, nil
}

// unitValue is the first value of key in a unit file's text.
func unitValue(unit, key string) string {
	for _, line := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			return v
		}
	}
	return ""
}
