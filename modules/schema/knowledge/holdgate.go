// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package knowledge

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
)

// HoldRef identifies a blocking legal hold without exposing matter details.
// Every edition shares this seam so stored legal holds gate content erasers and
// account retirement regardless of whether modules/knowledge is linked.
type HoldRef struct {
	ID        string `json:"id"`
	MatterRef string `json:"matter_ref"`
	ScopeKind string `json:"scope_kind"`
}

// HoldGate answers whether an active legal hold covers a (subject, data-class)
// pair. An error must be treated by callers as DENY (fail closed).
type HoldGate interface {
	Check(ctx context.Context, tenant model.TenantID, subjectKind, subjectRef, dataClass string) (held bool, holds []HoldRef, err error)
}
