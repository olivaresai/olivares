// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/store"
)

// departmentPlacement is the licensed build's (department_placement_enterprise.go). This
// build carries no department mechanism and reads no department evidence: a refused
// workspace assignment names the unknown placement for every caller.
func departmentPlacement(store.Store) api.DepartmentPlacement { return nil }
