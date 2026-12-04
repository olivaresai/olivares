// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package knowledge holds what Community code reads of modules/knowledge (Engineer,
// EDITIONS R11-R13) without importing the module: the query and the answer of
// an effective context policy, which session governance, the governed model text and the
// inline inference proxy ask through a narrow resolver the composition wires. The module
// keeps these names as aliases.
package knowledge

import "github.com/olivaresai/olivares/core/auth"

// ContextPolicyQuery is the caller-provided context for resolving an effective
// context/compaction policy. It is read-only input: unknown refs simply match no row.
type ContextPolicyQuery struct {
	Principal    auth.Principal
	SessionRef   string
	AgentRef     string
	KBRef        string
	WorkspaceRef string
	Model        string
}

// EffectivePolicy is the deterministic composition of the tenant's matching
// context-policy rows for one model call.
type EffectivePolicy struct {
	Deny              bool
	DenyReason        string
	MaxContextTokens  int64
	Strategy          string
	RedactionRequired bool
	ExcludedSources   []string
	WinningScope      string
}
