// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/webaddr"
)

// WebAuthn privileged-login ceremony endpoints — the backend
// of the declared seam:
//
//	POST /v1/auth/webauthn/register/options     (no body) -> {publicKey: ...}
//	POST /v1/auth/webauthn/register             {credential: <attestation>} -> {ok}
//	POST /v1/auth/webauthn/authenticate/options (no body) -> {publicKey: ...}
//	POST /v1/auth/webauthn/authenticate         {credential: <assertion>} -> {ok, aal}
//
// All four require an authenticated SESSION principal: the ceremony registers
// an authenticator for, or elevates, the calling session.
//
// The passkey sign-in is the one anonymous ceremony, and it is discoverable:
//
//	POST /v1/auth/webauthn/sign-in/options      (no body) -> {publicKey: ...}
//	POST /v1/auth/webauthn/sign-in              {credential: <assertion>} -> the login's session
//
// Its options carry no allow-list, so they never reveal whether a user or a
// credential exists; the assertion's user handle names the account.
// Verification lives in core/auth (webauthn.go); the handlers only translate
// the wire envelope. The panel re-reads whoami to lift its gate, so elevation
// must be (and is) persisted on the session, not just echoed here.

// webauthnRP resolves the relying party for this request: the configured RP
// (composition root, env) wins; otherwise it is derived from the proxy-aware
// external URL — the RP ID is the bare hostname and the origin the exact
// scheme://host the browser sees. The library independently verifies the
// client-data origin against it, so a spoofed Host can only fail the ceremony.
//
// THE THIRD STATE, and it is the one that did not exist before: this deployment
// declared a console address AND that address cannot be a relying party. That is
// not permission to fall back to the request's Host — the operator named an
// address, and deriving an authentication authority from a header instead would
// be choosing one they did not. It refuses with the sentinel, which core/api
// answers as a typed 503 carrying a remedy.
func (s *Server) webauthnRP(r *http.Request) (auth.WebAuthnRP, error) {
	if s.webauthnUnusable {
		return auth.WebAuthnRP{}, fmt.Errorf("%w: the declared console address cannot be a relying party", auth.ErrWebAuthnRelyingParty)
	}
	if s.webauthn.ID != "" {
		return s.webauthn, nil
	}
	addr, err := webaddr.Parse("the request origin", schemeHost(r))
	if err != nil {
		return auth.WebAuthnRP{}, fmt.Errorf("%w: %w", auth.ErrWebAuthnRelyingParty, err)
	}
	rp, ok := auth.WebAuthnRPFromAddress(addr)
	if !ok {
		return auth.WebAuthnRP{}, fmt.Errorf("%w: the request address cannot be a relying party", auth.ErrWebAuthnRelyingParty)
	}
	return rp, nil
}

// relyingPartyChange is the passkey relying party of this request's address and the one
// the engine will use once it restarts with publicURL saved ("" removes the saved
// address). The explicit OLIVARES_WEBAUTHN_RPID pair, or an address the deployment
// sets, stays in force whatever is saved. Without a saved address the relying party is
// derived from each request, so this request's address names it.
func (s *Server) relyingPartyChange(r *http.Request, publicURL string) auth.RelyingPartyChange {
	from := s.requestRPID(r)
	if s.webauthnExplicit {
		return auth.RelyingPartyChange{From: from, To: from}
	}
	if s.serverAddress != nil {
		if _, fixed := s.serverAddress(); fixed {
			return auth.RelyingPartyChange{From: from, To: from}
		}
	}
	next := publicURL
	if next == "" {
		next = schemeHost(r)
	}
	to := ""
	if addr, err := webaddr.Parse("public_url", next); err == nil {
		if rp, ok := auth.WebAuthnRPFromAddress(addr); ok {
			to = rp.ID
		}
	}
	return auth.RelyingPartyChange{From: from, To: to}
}

// sessionPrincipal returns the calling SESSION principal or writes the error:
// the WebAuthn ceremonies bind to a revocable human session (an API token has
// no session to elevate).
func (s *Server) sessionPrincipal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := principalFrom(r.Context())
	if !ok {
		s.writeError(w, r, auth.ErrUnauthenticated)
		return auth.Principal{}, false
	}
	if p.Kind != auth.KindUser {
		s.badRequest(w, r, "webauthn ceremonies apply to session principals")
		return auth.Principal{}, false
	}
	return p, true
}

// credentialEnvelope is the panel's POST body: the encoded browser response
// wrapped in a single "credential" key + an optional user-supplied display name.
type credentialEnvelope struct {
	Credential json.RawMessage `json:"credential"`
	Name       string          `json:"name"`
}

// handleWebAuthnRegisterOptions issues creation options (challenge) to register
// a new authenticator for the calling session's user.
func (s *Server) handleWebAuthnRegisterOptions(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	rp, err := s.webauthnRP(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	creation, err := s.authr.BeginWebAuthnRegistration(r.Context(), p, rp)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, creation) // marshals as {"publicKey": {...}}
}

// handleWebAuthnRegister verifies the browser's attestation and persists the
// credential. 403 webauthn_verification_failed on any ceremony failure; 409 on
// an already-registered credential id.
func (s *Server) handleWebAuthnRegister(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	var in credentialEnvelope
	if err := decodeJSON(w, r, &in); err != nil || len(in.Credential) == 0 {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body: expected {credential: ...}"))
		return
	}
	rp, rperr := s.webauthnRP(r)
	if rperr != nil {
		s.writeError(w, r, rperr)
		return
	}
	if err := s.authr.FinishWebAuthnRegistration(r.Context(), p, rp, in.Credential, in.Name); err != nil {
		s.logCeremonyFailure("registration", rp, err)
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleWebAuthnAuthOptions issues assertion options (challenge) for a step-up
// of the calling session.
func (s *Server) handleWebAuthnAuthOptions(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	rp, err := s.webauthnRP(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	assertion, err := s.authr.BeginWebAuthnStepUp(r.Context(), p, rp)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, assertion) // marshals as {"publicKey": {...}}
}

// handleWebAuthnAuthenticate verifies the browser's assertion and elevates the
// calling session to AAL3 (the panel re-reads whoami to lift its gate).
func (s *Server) handleWebAuthnAuthenticate(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	var in credentialEnvelope
	if err := decodeJSON(w, r, &in); err != nil || len(in.Credential) == 0 {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body: expected {credential: ...}"))
		return
	}
	rp, rperr := s.webauthnRP(r)
	if rperr != nil {
		s.writeError(w, r, rperr)
		return
	}
	sess, err := s.authr.FinishWebAuthnStepUp(r.Context(), p, rp, in.Credential)
	if err != nil {
		s.logCeremonyFailure("step-up", rp, err)
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "aal": sess.AAL})
}

// logCeremonyFailure leaves an operator-diagnosable trace for a refused
// ceremony: the client only gets the deliberately coarse 403, so the derived
// relying party (the #1 misconfiguration: a proxy not forwarding
// X-Forwarded-Proto, or not listed in --login-trusted-proxies, makes the origin
// check fail every ceremony) goes to the
// server log. Never the challenge or any credential material.
func (s *Server) logCeremonyFailure(leg string, rp auth.WebAuthnRP, err error) {
	s.log.Warn("api: webauthn ceremony refused",
		"leg", leg, "rp_id", rp.ID, "origins", rp.Origins, "err", err)
}

// handleWebAuthnList returns the calling user's registered authenticators —
// id, label and registration time only, never key material.
func (s *Server) handleWebAuthnList(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	rows, err := s.authr.ListWebAuthnCredentials(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	type credFlags struct {
		Flags struct {
			BackupEligible bool `json:"backupEligible"`
		} `json:"flags"`
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		item := map[string]any{
			"id": row.ID.String(), "name": row.Name, "created_at": row.CreatedAt.String(),
		}
		var cf credFlags
		if json.Unmarshal(row.Credential, &cf) == nil {
			item["backup_eligible"] = cf.Flags.BackupEligible
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleWebAuthnDelete unregisters one of the calling user's authenticators
// (lost/stolen-key remediation). AAL3-required and ledgered in core/auth.
func (s *Server) handleWebAuthnDelete(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		s.badRequest(w, r, "invalid credential id")
		return
	}
	if err := s.authr.DeleteWebAuthnCredential(r.Context(), p, id, s.requestRPID(r)); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleWebAuthnRename updates the display name of one of the calling user's
// authenticators. Owner-only, no AAL3 required (metadata change), ledgered.
func (s *Server) handleWebAuthnRename(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		s.badRequest(w, r, "invalid credential id")
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if in.Name == "" {
		s.badRequest(w, r, "name is required")
		return
	}
	if err := s.authr.RenameWebAuthnCredential(r.Context(), p, id, in.Name); err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleWebAuthnSignInOptions issues assertion options for a passkey sign-in at
// the relying party of this request's address (no body, no session).
func (s *Server) handleWebAuthnSignInOptions(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	rp, err := s.webauthnRP(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	assertion, err := s.authr.BeginWebAuthnSignIn(r.Context(), rp, clientIP(r), r.Header.Values("X-Forwarded-For"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, assertion) // marshals as {"publicKey": {...}}
}

// handleWebAuthnSignIn verifies a passkey assertion and answers as a completed
// password login does: the session token, or the browser's cookie session when
// the console asks for one. A refused assertion is 401 invalid_credentials,
// like a wrong password, and names no account.
func (s *Server) handleWebAuthnSignIn(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if wantsBrowserSession(r) && !BrowserSameOrigin(r) {
		s.writeError(w, r, s.originRefusal(r))
		return
	}
	var in credentialEnvelope
	if err := decodeJSON(w, r, &in); err != nil || len(in.Credential) == 0 {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body: expected {credential: ...}"))
		return
	}
	rp, rperr := s.webauthnRP(r)
	if rperr != nil {
		s.writeError(w, r, rperr)
		return
	}
	res, err := s.authr.FinishWebAuthnSignIn(r.Context(), rp, in.Credential, clientIP(r), r.Header.Values("X-Forwarded-For"))
	s.countLogin(err)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			s.logCeremonyFailure("sign-in", rp, err)
		}
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, SessionEnvelope(w, r, res.Token, res.Session))
}
