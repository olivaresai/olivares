// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package main

import "errors"

// rootAlonePath: AppArmor is Linux's; no path is offered a profile elsewhere.
func rootAlonePath(string) error { return errors.New("AppArmor profiles exist only on Linux") }
