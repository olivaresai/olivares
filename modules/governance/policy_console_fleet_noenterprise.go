// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package governance

import (
	"crypto/ed25519"

	"github.com/olivaresai/olivares/core/api"
)

// FleetPolicyOptions: a build without the fleet half of the managed policy files (Olivares AI
// Business) has no distribution seam and no observed-config store. The licensed build's twin
// wires both.
func FleetPolicyOptions(ed25519.PrivateKey) ([]PolicyConsoleOption, func(api.ModuleData)) {
	return nil, nil
}
