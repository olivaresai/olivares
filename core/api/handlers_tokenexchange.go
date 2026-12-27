// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/webaddr"
)

// handleTokenExchange implements the RFC 8693 token-exchange endpoint at
// POST /v1/auth/token-exchange. It speaks the OAuth wire contract
// (application/x-www-form-urlencoded request, OAuth JSON response/error,
// Cache-Control: no-store), NOT the core API envelope, so a standard OAuth client
// can drive it. The caller must itself be authenticated (the bearer that
// authorizes calling the endpoint); the authority to down-scope comes from
// possession of the subject_token, which can only ever yield a lesser token. A
// person's session exchanged for a token that administers meets the
// administrative step-up first (403 step_up_required), as issuing one does; an
// API token is exchanged without it.
func (s *Server) handleTokenExchange(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	caller := mc.Principal
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "malformed form body")
		return
	}
	if gt := r.PostForm.Get("grant_type"); gt != auth.GrantTypeTokenExchange {
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type",
			"grant_type must be "+auth.GrantTypeTokenExchange)
		return
	}

	req := auth.ExchangeRequest{
		SubjectToken:       r.PostForm.Get("subject_token"),
		SubjectTokenType:   r.PostForm.Get("subject_token_type"),
		ActorToken:         r.PostForm.Get("actor_token"),
		ActorTokenType:     r.PostForm.Get("actor_token_type"),
		Resources:          r.PostForm["resource"], // repeated param (RFC 8707) — read ALL values
		Audiences:          r.PostForm["audience"], // repeated param (RFC 8693)
		Scope:              strings.Fields(r.PostForm.Get("scope")),
		RequestedTokenType: r.PostForm.Get("requested_token_type"),
		Name:               r.PostForm.Get("name"),
		RequestedActorRef:  r.PostForm.Get("requested_actor"),
		RPID:               s.requestRPID(r),
		Authorizer:         s.authz,
	}
	// The edition is decided before anything is read or minted: what the exchange asks for
	// names it, so the route admits every edition and this handler refuses the paid branch.
	refusal, forThisServer := s.tokenExchangePlacement(r, req)
	if refusal != nil {
		writeOAuthEditionRefusal(w, refusal)
		return
	}
	if forThisServer {
		// A token for this server alone carries no audience: this server's routes ask none, a
		// canonical agent token has none (principal evidence), and a target that matched only
		// this request's own Host header is never stored on a credential.
		req.Resources, req.Audiences = nil, nil
	}

	// Cookie callers down-scope the authenticated session without exposing its
	// bearer to JavaScript. All actor, scope and tenant checks stay in ExchangeToken.
	if req.SubjectToken == "browser-session" && browserCredential(r) != "" {
		req.SubjectToken = browserCredential(r)
	}
	res, err := s.authr.ExchangeToken(r.Context(), caller, req)
	if err != nil {
		status, code, internal := classifyExchangeError(err)
		if status == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", "5")
		}
		if internal {
			s.log.Error("api: token-exchange failed", "err", err, "request_id", requestID(r.Context()))
			writeOAuthError(w, status, code, "internal error")
			return
		}
		writeOAuthError(w, status, code, s.exchangeRefusalText(r, err))
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	body := map[string]any{
		"access_token":      res.AccessToken,
		"issued_token_type": res.IssuedTokenType,
		"token_type":        res.TokenType,
		"expires_in":        res.ExpiresIn,
	}
	if len(res.Scope) > 0 {
		body["scope"] = strings.Join(res.Scope, " ")
	}
	writeJSON(w, http.StatusOK, body)
}

// tokenExchangePlacement is the edition refusal of the exchange req at the running edition, or
// nil when the edition holds it, and whether the exchange is for this server alone. Three
// shapes, by what the exchange asks:
//   - a person's own token for this server alone (no requested_actor, no actor token, no
//     resource or audience other than this server's own origin) is a person's API token, which
//     every edition holds: a member without token:write has no other route to one;
//   - a registered agent's token (requested_actor) for this server alone, asked on the
//     subject's own authority to launch a session as that agent, is part of the lifecycle of
//     non-human identities (M5): Olivares AI Business;
//   - every other exchange (a resource or audience other than this server, a delegation by
//     actor token) is a scoped credential by token exchange, which is placed outside the
//     three editions, in an Olivares AI Enterprise contract.
//
// The live edition is the one the licensed choices ask (Options.GrantEdition); without it the
// server answers as Community does.
func (s *Server) tokenExchangePlacement(r *http.Request, req auth.ExchangeRequest) (*EditionRequiredError, bool) {
	forThisServer := s.forThisServer(r, req)
	var edition, capability, title string
	switch {
	case req.ActorToken != "" || !forThisServer:
		edition, capability, title = license.EditionEnterprise, "token-exchange", "Scoped token exchange"
	case req.RequestedActorRef != "":
		edition, capability, title = license.EditionBusiness, "nhi-lifecycle", "Launching a session as a registered agent"
	default:
		return nil, forThisServer
	}
	have := license.EditionCommunity
	if s.grantEdition != nil {
		have = s.grantEdition()
	}
	if license.EditionCovers(have, edition) {
		return nil, forThisServer
	}
	return NewEditionRequired(edition, capability, title), forThisServer
}

// forThisServer reports whether req names this server alone: no resource and no audience, or
// only this server's own origin. Each target must be an origin and nothing else (webaddr.Parse:
// http or https, a host, no user information, path, query or fragment; the host and the default
// port canonical), equal to thisServerOrigin.
func (s *Server) forThisServer(r *http.Request, req auth.ExchangeRequest) bool {
	targets := slices.Concat(req.Resources, req.Audiences)
	if len(targets) == 0 {
		return true
	}
	self, ok := s.thisServerOrigin(r)
	if !ok {
		return false
	}
	for _, target := range targets {
		addr, err := webaddr.Parse("resource", target)
		if err != nil || addr.Origin != self {
			return false
		}
	}
	return true
}

// thisServerOrigin is this server's own origin, canonical: the console address the deployment or
// an administrator declared (Options.ServerAddress) when there is one, which a request's Host
// header cannot change; else this request's own scheme and host (schemeHost). A request with no
// host names no origin.
func (s *Server) thisServerOrigin(r *http.Request) (string, bool) {
	raw := ""
	if s.serverAddress != nil {
		raw, _ = s.serverAddress()
	}
	if strings.TrimSpace(raw) == "" {
		raw = schemeHost(r)
	}
	addr, err := webaddr.Parse("origin", raw)
	if err != nil || addr.IsZero() {
		return "", false
	}
	return addr.Origin, true
}

// writeOAuthEditionRefusal answers 403 edition_required in the OAuth error shape this endpoint
// speaks (RFC 6749 section 5.2), with the edition and the capability the core envelope's
// refusal carries, so an OAuth client reads the error and the console names the edition.
func writeOAuthEditionRefusal(w http.ResponseWriter, e *EditionRequiredError) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusForbidden, map[string]string{
		"error": "edition_required", "error_description": e.ClientMessage(),
		"edition": e.Edition, "capability": e.Capability,
	})
}

// classifyExchangeError maps a token-exchange error to an HTTP status, an OAuth
// error code (RFC 6749 §5.2 + RFC 8693 invalid_target), and whether it is an
// internal fault (so the handler logs it and hides the detail). All client-facing
// token-endpoint errors are HTTP 400 by the OAuth contract.
func classifyExchangeError(err error) (status int, code string, internal bool) {
	switch {
	case errors.Is(err, store.ErrStoreUnavailable) && !errors.Is(err, store.ErrCommitOutcomeUnknown):
		// The store could not be read: not the caller's token. Retryable
		// and never described to the client; the cause is logged.
		return http.StatusServiceUnavailable, "temporarily_unavailable", true
	case errors.Is(err, auth.ErrStepUpPolicyUnavailable):
		// The administrative step-up could not be decided: the policy, or the age of the
		// account's rights data (auth.ErrRightsDataUnavailable), was not read. Retryable.
		return http.StatusServiceUnavailable, "temporarily_unavailable", false
	case errors.Is(err, auth.ErrRightsDataStale):
		// Before the step-up, which this one also matches: no ceremony would help.
		return http.StatusForbidden, "access_denied", false
	case errors.Is(err, auth.ErrStepUpRequired):
		// The core envelope's own code: a client that steps up for an administrative
		// request steps up for this one, and repeats it.
		return http.StatusForbidden, "step_up_required", false
	case errors.Is(err, auth.ErrInvalidTarget):
		return http.StatusBadRequest, "invalid_target", false
	case errors.Is(err, auth.ErrInvalidSubjectToken),
		errors.Is(err, auth.ErrInvalidExchange),
		errors.Is(err, auth.ErrRoleCeiling):
		return http.StatusBadRequest, "invalid_request", false
	case errors.Is(err, auth.ErrAgentBlocked):
		return http.StatusForbidden, "agent_blocked", false
	case errors.Is(err, auth.ErrWorkspaceConfined):
		// a workspace-confined subject/actor cannot be exchanged into an unconfined
		// token — a deliberate deny (403), never an internal fault.
		return http.StatusForbidden, "access_denied", false
	default:
		return http.StatusInternalServerError, "server_error", true
	}
}

// exchangeRefusalText is the error_description of a refusal of the exchange. The administrative
// step-up says what it says on every other route: which read failed, or the remedy the saved
// policy asks for.
func (s *Server) exchangeRefusalText(r *http.Request, err error) string {
	if errors.Is(err, auth.ErrStepUpRequired) || errors.Is(err, auth.ErrStepUpPolicyUnavailable) {
		_, _, message := stepUpAnswer(r.Context(), err)
		return message
	}
	return s.sentinelText(r, err, auth.ErrInvalidTarget, auth.ErrInvalidSubjectToken,
		auth.ErrInvalidExchange, auth.ErrRoleCeiling, auth.ErrAgentBlocked, auth.ErrWorkspaceConfined)
}

// writeOAuthError writes an RFC 6749 §5.2 OAuth error JSON body (NOT the core API
// envelope) with no-store caching, as RFC 8693 clients expect.
func writeOAuthError(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}
