//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// workIdentityResolver is the work participant port the boot binds (sessions requires it).
// Work items (EDITIONS K2) are part of Olivares AI Engineer: below it nothing takes
// a work item, so the resolver has the licensed build's fields and answers every question
// with the edition refusal instead of resolving a user, agent or session for work.
type workIdentityResolver struct {
	st             store.Store
	sessions       *sessions.Module
	agentLifecycle workAgentLifecycle
}

func (workIdentityResolver) ResolveParticipant(context.Context, model.TenantID, model.ID, string, string) (sessions.Participant, error) {
	return sessions.Participant{}, sessions.ErrWorkItemsEditionRequired
}

func (workIdentityResolver) ObserveAgentWorkAuthority(
	context.Context, model.TenantID, model.ID, string, string,
) (sessions.WorkAgentAuthoritySnapshot, error) {
	return sessions.WorkAgentAuthoritySnapshot{}, sessions.ErrWorkItemsEditionRequired
}

func (workIdentityResolver) LockAgentWorkAuthority(context.Context, store.Scope, sessions.WorkAgentAuthoritySnapshot) error {
	return sessions.ErrWorkItemsEditionRequired
}

func (workIdentityResolver) ValidateAgentWorkAuthorityInScope(context.Context, store.Scope, sessions.WorkAgentAuthoritySnapshot) error {
	return sessions.ErrWorkItemsEditionRequired
}

func (workIdentityResolver) SessionActsForAgent(context.Context, model.TenantID, string, string) (bool, error) {
	return false, sessions.ErrWorkItemsEditionRequired
}

func (workIdentityResolver) AuthenticatedAgentMatches(context.Context, model.TenantID, string, string) (bool, error) {
	return false, sessions.ErrWorkItemsEditionRequired
}
