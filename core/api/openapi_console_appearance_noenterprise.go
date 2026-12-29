// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api

// describeAppearance adds nothing: this build answers the routes of the console's look only
// with their refusal, and its published documents leave them out (communityUndescribed).
func describeAppearance(_, _ map[string]any) {}
