// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/sdk/gitlayout"
)

// linkedGitDirsJudged names no directory where no helper grants by identity: this build
// confines nothing (confine.Probe).
func linkedGitDirsJudged(string, gitlayout.Layout) []confine.ReadFile { return nil }
