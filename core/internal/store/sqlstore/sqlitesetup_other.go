// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package sqlstore

import (
	"errors"
	"os"
)

// tryLockDir has no lock to take here; the published builds are linux and darwin.
func tryLockDir(*os.File) (bool, error) { return false, errors.ErrUnsupported }
