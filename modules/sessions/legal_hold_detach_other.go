// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import "context"

func walkAndDetachTree(_ context.Context, _ string, folderRef string, _ func(hardLinkDetached), onNotDetached func(NotDetachedFile)) {
	onNotDetached(NotDetachedFile{
		FolderRef: folderRef,
		Path:      ".",
		Reason:    "not detached: hard-link detachment requires Linux",
	})
}
