// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/olivaresai/olivares/core/auth"
)

// errSSORequiresBusiness is the cause the Community build gives a configured
// OLIVARES_SSO_PROTOCOL: sign-in with an organization's OIDC or SAML identity
// provider is Business (EDITIONS I4).
var errSSORequiresBusiness = errors.New("single sign-on with an OIDC or SAML identity provider is part of Olivares AI Business")

// newFederation is the Community build's: it links no SSO provider, and every SSO route
// answers 403 edition_required naming Business (api.RefuseSingleSignOn, wire_noenterprise.go).
// A set OLIVARES_SSO_PROTOCOL keeps its protocol and a cause naming Business, so the log says
// why instead of reporting an absent IdP.
func newFederation(getenv func(string) string, log *slog.Logger) auth.Federation {
	protocol := getenv("OLIVARES_SSO_PROTOCOL")
	if protocol == "" {
		return auth.NoFederation{}
	}
	log.Warn("env SSO configured, but this is the Community build; SSO login answers 403 edition_required", "err", errSSORequiresBusiness)
	return auth.NoFederation{Cause: errSSORequiresBusiness, ConfiguredProtocol: protocol}
}

// newFederationBuilder is nil in the Community build: a managed SSO config builds no
// provider. The configs already stored stay in the store, read again with a license.
func newFederationBuilder() auth.FederationBuilder { return nil }

// endSingleSignOnAtStart is the Community build's promotion hook for single sign-on, which
// it does not carry (EDITIONS I4, rule 5). Nothing here can verify an identity provider's
// sign-out, so the sessions single sign-on minted end before leadership becomes visible
// instead of staying valid where the provider can no longer end them; password sessions
// stay. Every account that signs in only through an identity provider is named, with the
// host-local step that gives it a password, so no account is locked out in silence
// (`olivares doctor` names them too).
func endSingleSignOnAtStart(ctx context.Context, authr *auth.Authenticator, log *slog.Logger) error {
	ended, err := authr.EndSingleSignOnSessions(ctx)
	if err != nil {
		return err
	}
	if ended > 0 {
		log.Warn("single sign-on is part of Olivares AI Business: the sessions it minted have ended", "sessions", ended)
	}
	return warnPasswordlessAccounts(ctx, authr, log)
}
