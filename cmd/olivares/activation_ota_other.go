// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package main

import "path/filepath"

func probeNoexecStatfs(string) error { return nil }

func probeVolumeExecOS(string) error { return nil }

// pinAppliedDir pins nothing off Linux: no release is handed over to there.
func pinAppliedDir(dataDir string) (string, func(), error) {
	return filepath.Join(dataDir, appliedDirName), func() {}, nil
}
