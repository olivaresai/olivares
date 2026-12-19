//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "context"

func doctorCommunicationKeyrings(context.Context, doctorDeps, doctorOptions, int) (doctorCheck, bool) {
	return doctorCheck{}, false
}

func (b *bootState) warnCommunicationNotRequested() {}
