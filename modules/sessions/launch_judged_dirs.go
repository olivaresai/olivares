// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"path/filepath"
	"slices"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// judgedDirs names each path of policy that lies inside the registered folder ws holds, as
// the held folder has it: its path and the identity of the directory the held root has
// under that name. The launch grants such a path only while it is still that directory
// (LaunchSpec.ConfinementJudgedDirs), so a folder whose name leads elsewhere when the child
// starts gives it nothing of where the name leads. A path the held folder does not have as
// a directory gets an identity nothing matches: the launch is refused.
func judgedDirs(ws *resolvedWorkspace, policy *confine.Policy) []confine.ReadFile {
	if ws == nil || ws.root == nil || policy == nil {
		return nil
	}
	var judged []confine.ReadFile
	for _, path := range slices.Concat(policy.ReadWrite, policy.ReadOnly) {
		rel, err := filepath.Rel(ws.rootReal, path)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			continue
		}
		dir := confine.ReadFile{Path: path}
		if info, err := ws.root.Lstat(rel); err == nil && info.IsDir() {
			dir = confine.ReadFileOf(path, info)
		}
		judged = append(judged, dir)
	}
	return judged
}
