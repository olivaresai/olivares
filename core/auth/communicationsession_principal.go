// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// CommunicationSessionPrincipal is the principal a live communication-session credential
// authenticates as, rebuilt from the credential's id and its exact runtime binding instead of
// its bearer. The engine mints that credential for one admitted session generation and gives
// the bearer to the session's process only; the session tools (/session/mcp) act in channels
// and handoffs as that same session, after the edge has admitted the session's own MCP
// credential from its own process, so they need the session's channel identity without the
// bearer the engine never keeps.
//
// It answers exactly what an authentication of the bearer would answer at this instant: the
// same four-permission ceiling and workspace confinement, the same credential reference (so
// K3 reconstructs and seals current authority from it as for the bearer), and
// ErrUnauthenticated for a revoked, expired, superseded or differently bound credential. Only
// a system operator asks, and nothing is minted, renewed or revoked.
func (a *Authenticator) CommunicationSessionPrincipal(
	ctx context.Context,
	actor Principal,
	id model.ID,
	expected CommunicationSessionCredentialSpec,
) (Principal, error) {
	if !actor.IsSystemOperator() || id.IsZero() {
		return Principal{}, ErrRoleCeiling
	}
	if err := validateCommunicationSessionCredentialSpec(expected); err != nil {
		return Principal{}, err
	}
	var p Principal
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		token, err := as.Tokens().Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return ErrUnauthenticated
		}
		if err != nil {
			return err
		}
		principal, ok := communicationSessionPrincipal(token)
		if !ok || token.Revoked || token.ExpiresAt == nil ||
			communicationSessionCredentialExpired(*token.ExpiresAt, a.clock.Now()) ||
			!communicationSessionBindingMatches(token, expected) ||
			!validPrincipalRef(PrincipalRef{kind: KindToken, credentialID: token.ID, version: token.Version}) {
			return ErrUnauthenticated
		}
		p = principal.withCredentialRef(token.Version)
		return nil
	})
	return p, err
}
