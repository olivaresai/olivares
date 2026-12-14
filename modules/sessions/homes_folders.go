// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// The homes folders of the data directory (LaunchSpec.HomesFolders).
const (
	// ProfileHomesDirName holds the HOME of each profile on a person's own key or on the
	// server's own login (UseProfileHomesRoot).
	ProfileHomesDirName = "profile-homes"
	// ToolLoginsDirName holds each tenant's own logins of the tools (UseToolLoginsRoot).
	ToolLoginsDirName = "tool-logins"
	// SessionSkillHomesDirName holds each session's private HOME (UseSessionSkills).
	SessionSkillHomesDirName = "session-skill-homes"
)

// DataDirHomesFolders are the homes folders of the data directory dataDir.
func DataDirHomesFolders(dataDir string) []string {
	dataDir = filepath.Clean(dataDir)
	return []string{
		filepath.Join(dataDir, ProfileHomesDirName),
		filepath.Join(dataDir, ToolLoginsDirName),
		filepath.Join(dataDir, SessionSkillHomesDirName),
	}
}

// homeEntryDepth is how deep one home lies in a homes folder: <profile>, <tenant> or <session>.
const homeEntryDepth = 1

// nameHomesFolder names root, a homes folder of this engine, as a root of people's homes
// (persons_cover.go), as it is bound. Naming makes nothing: an offline reader (olivares doctor)
// binds the same roots and changes nothing. The engine makes them before any child
// (MakeHomesFolders).
func (m *Module) nameHomesFolder(root string) {
	if root == "" {
		return
	}
	if canonical, err := plannedAccountRoot(root); err == nil {
		root = canonical
	} else {
		root = filepath.Clean(root)
	}
	if m.persons != nil {
		_ = m.persons.name(root, homeEntryDepth, nil)
	}
	if !slices.Contains(m.homesFolders, root) {
		m.homesFolders = append(m.homesFolders, root)
	}
}

// MakeHomesFolders makes every homes folder this engine named (the engine's only, 0700) that does
// not exist yet. The composition root calls it as soon as they are bound, and the module's start
// again, before any confined child: a child started before anybody's first home in a folder has
// that folder covered, so a home made there later is not in its view. A folder made again
// after a child started counts as named then (PersonsRoots.look), as every root does.
func (m *Module) MakeHomesFolders() {
	for _, root := range m.homesFolders {
		// Only in a directory that is there (the data directory): a folder bound at a path the
		// data directory has left (a restore elsewhere) is not made again.
		if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			m.warnf("sessions: a folder of people's homes could not be made; a confined program started before it is made does not have it covered", "folder", root, "error", err.Error())
		}
		if m.persons != nil {
			m.persons.look(root)
		}
	}
}
