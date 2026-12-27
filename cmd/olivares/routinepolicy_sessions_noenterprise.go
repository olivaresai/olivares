// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise && !licensedspec

package main

import "github.com/olivaresai/olivares/modules/sessions"

// sessionScheduleRules is the licensed build's: this one sets no rules for recurring schedules,
// which it does not carry.
func sessionScheduleRules(*bootState) sessions.ScheduleRules { return nil }
