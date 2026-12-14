// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package main

import (
	"log/slog"
	"time"
)

// engineUpdateWindow gives no window here: no package update replaces the engine's binary under a
// running service on these systems.
func engineUpdateWindow(string, time.Time, *slog.Logger) (time.Time, time.Time) {
	return time.Time{}, time.Time{}
}
