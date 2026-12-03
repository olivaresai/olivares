// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import "github.com/olivaresai/olivares/core/license"

// The Community build carries no capability placed above Community, so the module probe reads
// at Community: a read placed higher is not probed (assertModulesServe).
func init() { probeEdition = license.EditionCommunity }
