// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"context"
	"errors"
)

// startSFTPChild: the folder's confinement is Landlock, which only Linux has, so no other
// host serves SFTP (newSFTPService refuses first, because the confinement probe says none).
func (m *Module) startSFTPChild(context.Context, *resolvedWorkspace, string, bool) (*sftpChild, error) {
	return nil, errors.New("SFTP needs Linux")
}
