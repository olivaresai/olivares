// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"os"
	"path/filepath"
)

// containerProgram is the engine's program at its path: off Linux no container session starts
// (prepareContainerFoldersWithLauncher).
func containerProgram() (engineProgram, func(), error) {
	path, err := os.Executable()
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	return engineProgram{path: path, source: path}, func() {}, err
}
