//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import "github.com/olivaresai/olivares/core/api/oas"

// nhiLifecycleUnavailable adds the 501 this build answers to a lifecycle action on a non-human
// identity (identity_noenterprise.go serves it with ErrIdentityRequiresBusiness's text).
func nhiLifecycleUnavailable(responses map[string]any) {
	responses["501"] = oas.JSONRespSchema("This build does not hold it: «"+ErrIdentityRequiresBusiness.Error()+"»", governanceErrorSchema())
}
