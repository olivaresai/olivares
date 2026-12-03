// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
)

// isTokenClientAuthentication reports whether r is a token request that authenticates its OAuth
// client with HTTP Basic (client_secret_basic, RFC 6749 §2.3.1, the one method the
// authorization-server metadata advertises) at a server with the JWT-bearer grant wired. That
// header names a client, not an engine credential: authenticate passes the request on with no
// principal, and handleJWTBearerGrant authenticates the client before anything else reads it.
// With no grant wired, and on every other route, method or scheme, the engine checks the header
// as before and refuses one that is not a bearer.
func (s *Server) isTokenClientAuthentication(r *http.Request) bool {
	const scheme = "Basic " // matched as net/http's Request.BasicAuth matches it, ignoring case
	h := r.Header.Get("Authorization")
	return s.emaGrant != nil && r.Method == http.MethodPost && r.URL.Path == tokenEndpointPath &&
		len(h) >= len(scheme) && strings.EqualFold(h[:len(scheme)], scheme)
}

// handleJWTBearerGrant implements the EMA jwt-bearer grant at POST /v1/auth/token.
// It speaks the OAuth wire contract (application/x-www-form-urlencoded request,
// RFC 6749 §5.1/§5.2 JSON response/error), so a standard MCP client can drive it.
//
// The flow: the MCP client presents an ID-JAG assertion from its enterprise IdP,
// authenticates itself (HTTP Basic or client_assertion), and receives an
// audience-bound at+jwt access token for the target MCP server.
//
// DENY-CLOSED: a nil EMAGrant means the feature is not configured — every request
// returns unsupported_grant_type. The handler validates:
//   - grant_type MUST be urn:ietf:params:oauth:grant-type:jwt-bearer
//   - assertion MUST be present (the ID-JAG JWT)
//   - resource MUST be present (the target MCP server URI, RFC 8707)
//   - client authentication MUST succeed (client_secret_basic, EMAGrant.AuthenticateClient)
//     before the client id reaches the grant; a grant with no client authentication
//     configured refuses every request as invalid_client
func (s *Server) handleJWTBearerGrant(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "malformed form body")
		return
	}

	gt := r.PostForm.Get("grant_type")
	if gt != auth.GrantTypeJWTBearer {
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type",
			"grant_type must be "+auth.GrantTypeJWTBearer)
		return
	}

	if s.emaGrant == nil {
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type",
			"EMA jwt-bearer grant is not configured on this server")
		return
	}

	// Client authentication: HTTP Basic (client_id:client_secret), checked before the client
	// id is named to the grant. Both refusals are 401 invalid_client and carry the scheme
	// (RFC 6749 §5.2).
	clientID, clientSecret, ok := r.BasicAuth()
	if !ok || strings.TrimSpace(clientID) == "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="olivares"`)
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client",
			"client authentication required (HTTP Basic)")
		return
	}
	if err := s.emaGrant.AuthenticateClient(r.Context(), clientID, clientSecret); err != nil { //nolint:staticcheck // SA1019: the server keeps serving the deprecated EMA grant while this release series supports it
		// The client id and the request id only: nothing an authenticator returns.
		message := "api: token request refused: client authentication failed"
		if errors.Is(err, auth.ErrEMAClientsUnconfigured) {
			message = "api: token request refused: no client authentication is configured"
		}
		if s.log != nil {
			s.log.Info(message, "client_id", clientID, "request_id", requestID(r.Context()))
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="olivares"`)
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "client authentication failed")
		return
	}

	assertion := r.PostForm.Get("assertion")
	if strings.TrimSpace(assertion) == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request",
			"assertion parameter is required (the ID-JAG JWT)")
		return
	}

	resource := r.PostForm.Get("resource")
	if strings.TrimSpace(resource) == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request",
			"resource parameter is required (the target MCP server URI, RFC 8707)")
		return
	}

	requestedScopes := strings.Fields(r.PostForm.Get("scope"))

	res, err := s.emaGrant.Grant(r.Context(), assertion, clientID, resource, requestedScopes) //nolint:staticcheck // SA1019: the server keeps serving the deprecated EMA grant while this release series supports it
	if err != nil {
		status, code := classifyEMAError(err)
		// The grant's error is the connector's: it can carry the identity provider's
		// answer or a fetch failure. The description is the code's sentence.
		desc := "The grant request was not accepted."
		if code == "invalid_grant" {
			desc = "The assertion was not accepted."
		}
		writeOAuthError(w, status, code, s.refusalText(r, err, desc))
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	body := map[string]any{
		"access_token": res.AccessToken,
		"token_type":   res.TokenType,
		"expires_in":   res.ExpiresIn,
	}
	if res.Scope != "" {
		body["scope"] = res.Scope
	}
	writeJSON(w, http.StatusOK, body)
}

// classifyEMAError maps an EMA grant error to the appropriate OAuth error code
// and HTTP status. All EMA errors are client-facing (no internal fault hiding).
func classifyEMAError(err error) (int, string) {
	switch {
	case isEMAInvalidGrant(err):
		return http.StatusBadRequest, "invalid_grant"
	default:
		return http.StatusBadRequest, "invalid_request"
	}
}

// isEMAInvalidGrant reports whether err wraps the ID-JAG invalid_grant sentinel.
// Uses string comparison because the sentinel lives in the connector package
// (boundary: core does not import connectors). The EMAReceiver wraps its errors
// with the same "invalid_grant" text.
func isEMAInvalidGrant(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "invalid_grant")
}
