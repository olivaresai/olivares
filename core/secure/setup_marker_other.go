// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package secure

import "io/fs"

// openNoFollow is zero off unix: the flag is not portable.
const openNoFollow = 0

// markerOwner has no owner to read where files carry no Unix owner.
func markerOwner(fs.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }
