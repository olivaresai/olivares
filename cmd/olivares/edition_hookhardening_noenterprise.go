// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"time"

	"github.com/olivaresai/olivares/connectors/managedsettings"
)

// hookHardeningEngine is the composition-root seam for hook hardening CLI commands;
// Community leaves thisEdition.hookHardening nil so resolveHookHardening refuses with
// errHookHardeningNotActive (see hookhardeninggate.go for the licensed implementation).
type hookHardeningEngine interface {
	FleetAttest(policy managedsettings.Policy, version string, nodeReportsJSON []byte, signingKeyB64 string, now time.Time) (signedBlob string, summaryJSON []byte, err error)
	Conform(ctx context.Context, policy managedsettings.Policy, behavioral bool, signingKeyB64 string, now time.Time) (certJSON []byte, signedBlob string, err error)
}

var errHookHardeningNotActive = notInEdition()

func resolveHookHardening() (hookHardeningEngine, error) {
	eng := thisEdition.hookHardening.get()
	if eng == nil {
		return nil, errHookHardeningNotActive
	}
	return eng, nil
}
