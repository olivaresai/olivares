// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// SSO login federation handlers. They drive the auth.Federation seam through the
// SP-initiated round trip while keeping every secret-bearing flow value (the CSRF
// state, the OIDC nonce, the PKCE verifier, the SAML AuthnRequest id) server-side
// in the engine — only the S256 PKCE *challenge* is handed to the provider. The
// provider does the protocol crypto behind the seam; the core owns the flow.
//
// With the default NoFederation provider both endpoints return 501
// sso_not_configured, so the base AGPL build advertises the surface honestly
// without any IdP wired.

// ssoFlowName is the cookie that correlates the start and callback legs.
const ssoFlowName = "olv_sso"

// ssoFlowTTL bounds how long a login may sit between start and callback.
const ssoFlowTTL = 10 * time.Minute

// ssoFlowsMax bounds how many logins may sit between start and callback: a start needs no
// sign-in. The oldest is dropped for a new one, and its person starts again.
const ssoFlowsMax = 10_000

// ssoFlow is the server-side state of one in-progress SSO login.
type ssoFlow struct {
	state       string
	nonce       string
	verifier    string
	requestID   string
	redirectURI string
	returnTo    string
	browser     bool
	// scope + alias identify the IdP the start leg actually RESOLVED (U5), so the
	// callback completes against the SAME IdP by (scope, alias) — no drift from re-running
	// domain/priority selection — and the SELECTED scope (not the raw ?tenant= hint) governs
	// SCIM authority (D4) and group reconciliation (U2) in CompleteSSO. For the open build /
	// global login these are (SystemTenantID, "default").
	scope string
	alias string
	// signInDigest is the start leg's ResolvedIdP.SignInDigest: the settings the request to
	// the IdP was built from. The callback records the sign-in as tested only when its own
	// provider has the same digest (a change in between tested neither).
	signInDigest string
	expires      time.Time
}

// ssoFlowStore is a small in-memory store of in-progress SSO logins, keyed by an
// opaque cookie id. Login flows are short-lived and need not survive a restart (a
// dropped flow simply restarts the login), so an in-memory map avoids a schema
// table; entries expire and are swept lazily.
type ssoFlowStore struct {
	mu    sync.Mutex
	flows map[string]ssoFlow
}

func newSSOFlowStore() *ssoFlowStore { return &ssoFlowStore{flows: map[string]ssoFlow{}} }

func (s *ssoFlowStore) put(id string, f ssoFlow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Opportunistic sweep so abandoned flows do not accumulate.
	now := time.Now()
	oldest := ""
	for k, v := range s.flows {
		if now.After(v.expires) {
			delete(s.flows, k)
		} else if oldest == "" || v.expires.Before(s.flows[oldest].expires) {
			oldest = k
		}
	}
	if len(s.flows) >= ssoFlowsMax {
		delete(s.flows, oldest)
	}
	s.flows[id] = f
}

// take returns and removes a flow (single-use), or ok=false if absent/expired.
func (s *ssoFlowStore) take(id string) (ssoFlow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.flows[id]
	if !ok {
		return ssoFlow{}, false
	}
	delete(s.flows, id)
	if time.Now().After(f.expires) {
		return ssoFlow{}, false
	}
	return f, true
}

// federation resolves the active SSO provider for a login. When a managed config
// service is wired the provider is store-driven (resolved + cached per
// scope); otherwise it is the static provider injected at construction (the env
// path / NoFederation default). The tenant hint is the optional multi-IdP selector
// (reserved enterprise): the open build ignores it and always resolves the single
// global config; with the MultiIDP capability wired it picks the tenant's IdP.
func (s *Server) federation(r *http.Request, tenant model.TenantID) auth.Federation {
	if s.fedSvc != nil {
		fed, err := s.fedSvc.Resolve(r.Context(), tenant)
		if err != nil || fed == nil {
			return auth.NoFederation{} // fail closed: never 500 the login surface
		}
		return fed
	}
	return s.fed
}

// ssoTenantHint reads the optional multi-IdP tenant selector from the start request. It
// is the reserved enterprise path: a valid tenant UUID selects that tenant's IdP when the
// MultiIDP capability is wired; an absent or malformed hint yields "" (the global
// single-IdP config), so the open build is unaffected.
func ssoTenantHint(r *http.Request) model.TenantID {
	t, err := model.ParseTenantID(r.URL.Query().Get("tenant"))
	if err != nil {
		return ""
	}
	return t
}

// ssoSelection builds the U5 SelectionInput from the start request: the optional
// ?tenant= tenant hint, the home-realm ?domain= (the email domain — the login page extracts
// it client-side so the full address never transits the URL / access logs), and an explicit
// ?idp=<alias>. The domain is normalized to the same canonical form the config stores and
// the selector matches. The open build ignores all of it (single global IdP).
func ssoSelection(r *http.Request) auth.SelectionInput {
	// Populate Alias ONLY when ?idp= is actually present: NormalizeFederationAlias("")
	// returns "default", so normalizing an ABSENT param would make every plain login look
	// like an explicit ?idp=default and preempt the email-domain sub-ladder (a login would
	// always resolve the tenant's "default" IdP, never its domain-claiming sibling).
	alias := ""
	if raw := strings.TrimSpace(r.URL.Query().Get("idp")); raw != "" {
		alias = model.NormalizeFederationAlias(raw)
	}
	return auth.SelectionInput{
		Tenant:      ssoTenantHint(r),
		EmailDomain: model.NormalizeFederationDomain(r.URL.Query().Get("domain")),
		Alias:       alias,
	}
}

// resolveLoginStart resolves the IdP for a starting login and returns the provider plus the
// RESOLVED (scope, alias) to persist. With a managed config service it uses the full U5
// selection ladder (ResolveLogin); without one it falls back to the statically-injected
// provider (env / NoFederation), which is the global "default".
func (s *Server) resolveLoginStart(r *http.Request, in auth.SelectionInput) (auth.Federation, auth.ResolvedIdP) {
	if s.fedSvc != nil {
		return s.fedSvc.ResolveLogin(r.Context(), in)
	}
	return s.fed, auth.ResolvedIdP{Scope: auth.GlobalFederationScope, Alias: model.DefaultFederationAlias}
}

// resolveLoginCallback re-resolves the EXACT IdP the start leg selected, by (scope, alias),
// so the login completes against the same provider it began with and the selected scope
// governs completion. Without a managed config service it uses the static provider.
func (s *Server) resolveLoginCallback(r *http.Request, scope model.TenantID, alias string) (auth.Federation, auth.ResolvedIdP) {
	if s.fedSvc != nil {
		return s.fedSvc.ResolveByAlias(r.Context(), scope, alias)
	}
	return s.fed, auth.ResolvedIdP{Scope: auth.GlobalFederationScope, Alias: model.DefaultFederationAlias}
}

// handleSAMLMetadata publishes only the active SP's public onboarding document. A SAML
// IdP (or one whose protocol the failed lookup could not tell) that cannot be resolved,
// or whose metadata cannot be produced, answers sso_provider_unavailable with its cause
// logged, never "not configured".
func (s *Server) handleSAMLMetadata(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if refuseSSO(w) {
		return
	}
	fed, _ := s.resolveLoginStart(r, ssoSelection(r))
	if absent, ok := fed.(auth.NoFederation); ok && absent.Cause != nil &&
		(absent.ConfiguredProtocol == "" || absent.ConfiguredProtocol == auth.ProtocolSAML) {
		s.writeError(w, r, fmt.Errorf("%w: %w", auth.ErrSSOProviderUnavailable, absent.Cause))
		return
	}
	metadata, ok := fed.(interface{ SAMLMetadata() ([]byte, error) })
	if !ok || fed.Protocol() != auth.ProtocolSAML {
		s.writeError(w, r, auth.ErrSSONotConfigured)
		return
	}
	document, err := metadata.SAMLMetadata()
	if err != nil {
		s.writeError(w, r, fmt.Errorf("%w: %w", auth.ErrSSOProviderUnavailable, err))
		return
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(document)
}

type loginProviderDTO struct {
	Label    string `json:"label"`
	StartURL string `json:"start_url"`
}

func (s *Server) loginProviders(r *http.Request) []loginProviderDTO {
	var providers []auth.SelectableIdP
	if ssoRefusal != nil {
		// A build without single sign-on offers no sign-in through a stored provider.
		return nil
	}
	if s.fedSvc != nil {
		providers = s.fedSvc.SelectableProviders(r.Context())
	} else if s.fed.Protocol() == auth.ProtocolOIDC || s.fed.Protocol() == auth.ProtocolSAML {
		providers = []auth.SelectableIdP{{Label: "Single sign-on", Scope: auth.GlobalFederationScope, Alias: model.DefaultFederationAlias}}
	}
	result := make([]loginProviderDTO, 0, len(providers))
	for _, provider := range providers {
		query := url.Values{"browser_session": {"1"}, "return_to": {"/"}}
		if provider.Scope != auth.GlobalFederationScope {
			query.Set("tenant", provider.Scope.String())
			query.Set("idp", provider.Alias)
		}
		result = append(result, loginProviderDTO{Label: provider.Label, StartURL: "/v1/auth/federation/start?" + query.Encode()})
	}
	return result
}

// handleSSOStart begins an SSO login: it generates the single-use flow secrets,
// asks the provider for the IdP redirect, persists the flow under a cookie, and
// 302-redirects the browser to the IdP.
func (s *Server) handleSSOStart(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if refuseSSO(w) {
		return
	}
	flowID := randToken(16)
	state := randToken(16)
	nonce := randToken(16)
	requestID := "_" + randToken(16) // SAML ids must be NCName (not start with a digit)
	verifier := randToken(32)
	challenge := pkceS256(verifier)
	redirectURI := federationCallbackURL(r)

	fed, resolved := s.resolveLoginStart(r, ssoSelection(r))
	redirect, err := fed.BeginAuth(r.Context(), auth.AuthParams{
		State: state, Nonce: nonce, PKCEChallenge: challenge,
		RedirectURI: redirectURI, RequestID: requestID,
	})
	if err != nil {
		s.refuseSSOStart(w, r, fed, err)
		return
	}

	s.sso.put(flowID, ssoFlow{
		state: state, nonce: nonce, verifier: verifier, requestID: requestID,
		redirectURI: redirectURI, returnTo: r.URL.Query().Get("return_to"),
		browser:      r.URL.Query().Get("browser_session") == "1",
		scope:        resolved.Scope.String(),
		alias:        resolved.Alias,
		signInDigest: resolved.SignInDigest,
		expires:      s.clock.Now().Time().Add(ssoFlowTTL),
	})
	secure := strings.HasPrefix(schemeHost(r), "https://")
	sameSite := http.SameSiteLaxMode
	if fed.Protocol() == auth.ProtocolSAML && secure {
		// SAML returns through a cross-site form POST, which a Lax cookie omits.
		// Only the one-time flow cookie needs this; session transport is shared.
		sameSite = http.SameSiteNoneMode
	}
	http.SetCookie(w, &http.Cookie{
		Name: ssoFlowName, Value: flowID, Path: "/v1/auth/federation",
		HttpOnly: true, Secure: secure, SameSite: sameSite,
		MaxAge: int(ssoFlowTTL.Seconds()),
	})
	http.Redirect(w, r, redirect, http.StatusFound)
}

// Why a sign-in could not start, as the sign-in page names it (?sso=): no identity provider
// is configured; one is, and the server does not trust its TLS certificate; or one is and
// cannot be reached or built for another reason.
const (
	ssoRefusedNotConfigured       = "not_configured"
	ssoRefusedIdPCertificate      = "idp_certificate" //nolint:staticcheck // ST1003: IdP (identity provider) is the spelling the rest of this API uses (PutConfigIdP, ResolvedIdP)
	ssoRefusedProviderUnavailable = "provider_unavailable"
)

// refuseSSOStart answers a sign-in that cannot start. A browser that pressed a sign-in
// button lands back on the sign-in page, which says why in words and what the administrator
// does about it, with the page the person asked for kept: before, it showed the raw
// sso_not_configured JSON, which said the opposite of what the administrator had just saved.
// An API caller keeps its answer (501 sso_not_configured, fail closed). A provider that is
// configured but could not be built is logged with its cause, for the administrator.
func (s *Server) refuseSSOStart(w http.ResponseWriter, r *http.Request, fed auth.Federation, err error) {
	reason, cause := ssoStartRefusal(fed, err)
	if cause != nil {
		s.log.Warn("sso: a sign-in could not start: the identity provider is configured but cannot be used", "reason", reason, "err", cause)
	}
	if r.URL.Query().Get("browser_session") != "1" {
		s.writeError(w, r, err) // ErrSSONotConfigured -> 501
		return
	}
	q := url.Values{"sso": {reason}}
	if returnTo := r.URL.Query().Get("return_to"); localReturnPath(returnTo) {
		q.Set("returnTo", returnTo)
	}
	http.Redirect(w, r, "/login?"+q.Encode(), http.StatusSeeOther)
}

// ssoStartRefusal names why the provider could not begin a sign-in, with the cause to log
// when one is configured (nil when none is).
func ssoStartRefusal(fed auth.Federation, err error) (string, error) {
	absent, isAbsent := fed.(auth.NoFederation)
	switch {
	case isAbsent && absent.Cause == nil:
		return ssoRefusedNotConfigured, nil
	case isAbsent:
		err = absent.Cause
	}
	if idpCertificateRefused(err) {
		return ssoRefusedIdPCertificate, err
	}
	return ssoRefusedProviderUnavailable, err
}

// idpCertificateRefused reports whether err is the server refusing the identity provider's
// TLS certificate. Verification is never relaxed; this only names the refusal. go-oidc
// formats a discovery failure with %v, so the x509 error may arrive as its text.
func idpCertificateRefused(err error) bool {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	var verify *tls.CertificateVerificationError
	if errors.As(err, &unknown) || errors.As(err, &invalid) || errors.As(err, &hostname) || errors.As(err, &verify) {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "x509: ") || strings.Contains(text, "tls: failed to verify certificate")
}

// localReturnPath reports whether p is a path on this server, the rule the callback applies
// to the page a sign-in returns to.
func localReturnPath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.ContainsAny(p, "\\\r\n\t")
}

// handleSSOCallback completes an SSO login: it loads the persisted flow, validates
// the assertion through the provider, find/provisions the local user, and mints
// an opaque session (returned like /auth/login). Every refusal goes through
// refuseSSOCallback: a browser lands on the sign-in page with the reason, an API sign-in
// keeps the answer written here.
func (s *Server) handleSSOCallback(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if refuseSSO(w) {
		return
	}
	// Load the in-progress flow first: it carries the multi-IdP tenant hint, so the
	// SAME IdP the start leg used resolves here (including a deployment whose only
	// IdPs are per-tenant, with no global config — the global pre-check this
	// replaced wrongly 501'd that valid login).
	var flow ssoFlow
	var ok bool
	if c, err := r.Cookie(ssoFlowName); err == nil {
		flow, ok = s.sso.take(c.Value)
	}
	if !ok {
		// No valid in-progress flow. With no flow there is no tenant to name, so probe
		// the global provider: advertise 501 when SSO is entirely unconfigured (the
		// honest seam, same as the start leg), else 400 for a callback without a start.
		if s.refuseSSOCallback(w, r, nil, ssoRefusedExpired, "no sign-in in course: its cookie is missing or expired") {
			return
		}
		if s.federation(r, "").Protocol() == "" {
			s.writeError(w, r, auth.ErrSSONotConfigured)
			return
		}
		s.badRequest(w, r, "missing or expired SSO flow")
		return
	}
	// Clear the one-time cookie.
	http.SetCookie(w, &http.Cookie{Name: ssoFlowName, Value: "", Path: "/v1/auth/federation", MaxAge: -1})

	// Re-resolve the EXACT IdP the start leg selected, by (scope, alias), so the login
	// completes against the same provider it began with (no drift) and the SELECTED scope
	// governs completion.
	fed, resolved := s.resolveLoginCallback(r, model.TenantID(flow.scope), flow.alias)
	proto := fed.Protocol()
	if proto == "" {
		if !s.refuseSSOCallback(w, r, &flow, ssoRefusedNotConfigured, "the identity provider the sign-in began with is no longer configured") {
			s.writeError(w, r, auth.ErrSSONotConfigured)
		}
		return
	}

	_ = r.ParseForm()
	if e := r.Form.Get("error"); e != "" {
		// The IdP denied the login: its RFC 6749 error and description, never anything else it sent.
		said := []rune(strings.Join(strings.Fields(e+" "+r.Form.Get("error_description")), " "))
		why := "the identity provider answered " + string(said[:min(len(said), 200)])
		if !s.refuseSSOCallback(w, r, &flow, ssoRefusedDenied, why) {
			s.writeError(w, r, auth.ErrUnauthenticated)
		}
		return
	}

	var assertion auth.Assertion
	switch proto {
	case auth.ProtocolOIDC:
		// CSRF: the returned state must equal the persisted state.
		if r.Form.Get("state") != flow.state {
			if !s.refuseSSOCallback(w, r, &flow, ssoRefusedExpired, "the returned state is not this sign-in's: it came back to another window, or it was forged") {
				s.writeError(w, r, errForbidden)
			}
			return
		}
		code := r.Form.Get("code")
		if code == "" {
			if !s.refuseSSOCallback(w, r, &flow, ssoRefusedFailed, "the identity provider sent no authorization code") {
				s.badRequest(w, r, "missing authorization code")
			}
			return
		}
		assertion = auth.Assertion{
			Protocol: auth.ProtocolOIDC, Raw: code, Nonce: flow.nonce,
			PKCEVerifier: flow.verifier, RedirectURI: flow.redirectURI,
		}
	case auth.ProtocolSAML:
		resp := r.Form.Get("SAMLResponse")
		if resp == "" {
			if !s.refuseSSOCallback(w, r, &flow, ssoRefusedFailed, "the identity provider sent no SAMLResponse") {
				s.badRequest(w, r, "missing SAMLResponse")
			}
			return
		}
		assertion = auth.Assertion{
			Protocol: auth.ProtocolSAML, Raw: resp, RequestID: flow.requestID,
			RedirectURI: flow.redirectURI,
		}
	default:
		if !s.refuseSSOCallback(w, r, &flow, ssoRefusedNotConfigured, "the identity provider's protocol is not one this server completes") {
			s.writeError(w, r, auth.ErrSSONotConfigured)
		}
		return
	}

	identity, err := fed.ValidateAssertion(r.Context(), assertion)
	if err != nil {
		reason, why := ssoCompletionRefusal(err)
		if !s.refuseSSOCallback(w, r, &flow, reason, why) {
			s.writeError(w, r, auth.ErrUnauthenticated)
		}
		return
	}
	// Protocol comes from the exact provider selected by this single-use flow,
	// never from an asserted claim or an optional provider result field.
	identity.Protocol = proto
	// U5 domain boundary: an IdP that claims domains may only vouch for identities
	// whose email is in those domains, so it cannot assert an out-of-domain address to
	// seize another account via the email-fallback path. A tenant's IdP with no claimed
	// domain vouches for nobody; the global/default IdP (no claimed domains) is
	// unconstrained. The refusal is recorded like every refusal of the binding.
	if !resolved.AllowsEmail(identity.Email) {
		s.authr.RecordSSOOutsideScope(r.Context(), clientIP(r), resolved.Scope)
		s.recordSSOClaims(r, resolved, identity, "email_outside_claimed_domains")
		why := fmt.Sprintf("the email address's domain %q is not one this identity provider claims (%s)",
			identity.Email[strings.LastIndexByte(identity.Email, '@')+1:], strings.Join(resolved.ClaimedDomains, ", "))
		if !s.refuseSSOCallback(w, r, &flow, auth.SSORefusedOutsideScope, why) {
			s.writeError(w, r, auth.ErrUnauthenticated)
		}
		return
	}
	// Complete under the SELECTED IdP's scope (U5), NOT the raw ?tenant= hint, so SCIM
	// authority (D4) and group reconciliation (U2) key on the tenant whose IdP actually
	// validated the assertion. The global login resolves scope = SystemTenantID.
	// A license that no longer carries single sign-on still lets an existing account in
	// through the stored provider, and provisions nothing new (CompleteStoredSSO).
	complete := s.authr.CompleteSSO
	if !s.ssoLicensed() {
		complete = s.authr.CompleteStoredSSO
	}
	ip := clientIP(r)
	token, sess, err := complete(r.Context(), identity, ip, resolved.Scope, resolved.SCIMAuthoritative)
	if err == nil && s.ssoAdmission != nil {
		err = s.ssoAdmission(r.Context(), identity, ip, sess, resolved)
	}
	if err != nil {
		s.recordSSOClaims(r, resolved, identity, ssoRefusalCode(r, err))
		reason, why := ssoCompletionRefusal(err)
		if !s.refuseSSOCallback(w, r, &flow, reason, why) {
			s.writeError(w, r, err)
		}
		return
	}
	s.recordSSOClaims(r, resolved, identity, "")
	// This sign-in is the test that lets require-SSO be enforced through the provider at
	// the settings both legs used: a change between the start leg and this callback tested
	// neither, so nothing is recorded. A record that cannot be written leaves require-SSO
	// waiting, never the person signed out.
	if s.fedSvc != nil && flow.signInDigest == resolved.SignInDigest {
		if err := s.fedSvc.RecordSignIn(r.Context(), resolved, sess.UserID); err != nil {
			s.log.Error("sso: recording the provider's tested sign-in", "scope", resolved.Scope.String(), "idp", resolved.Alias, "err", err)
		}
	}
	if flow.browser {
		// The console returns to a local page and restores metadata from the
		// cookie. Never put the bearer in HTML, JSON or the redirect URL.
		SessionEnvelope(w, withBrowserCredential(r, token), token, sess)
		returnTo := flow.returnTo
		if !localReturnPath(returnTo) {
			returnTo = "/"
		}
		http.Redirect(w, r, returnTo, http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      token,
		"session_id": sess.ID.String(),
		"expires_at": sess.ExpiresAt.String(),
		"return_to":  flow.returnTo,
	})
}

// Why a sign-in that came back from the identity provider was refused, as the sign-in page
// names it (?sso=) beside the start leg's reasons and auth's SSORefused*: the provider did
// not sign the person in; the sign-in came back with none in course, or to another window;
// the server could not complete it.
const (
	ssoRefusedDenied  = "denied"
	ssoRefusedExpired = "expired"
	ssoRefusedFailed  = "failed"
)

// refuseSSOCallback records a sign-in refused at the callback and answers a browser: it
// lands back on the sign-in page, which says why in words, with the page the person asked
// for kept; before, it showed the callback's raw JSON and the journal named no cause. A
// browser is one whose sign-in began with browser_session=1 or, with no sign-in in course,
// a page navigation (Sec-Fetch-Mode). The journal line names the reason and why, never an
// address, a code or a token; with no sign-in in course, which anybody can send, it is a
// DEBUG line, as the API's other refusals are. It reports whether it answered: an API
// sign-in is answered by the caller, as before.
func (s *Server) refuseSSOCallback(w http.ResponseWriter, r *http.Request, flow *ssoFlow, reason, why string) bool {
	level, scope, idp := slog.LevelDebug, "", ""
	if flow != nil {
		level, scope, idp = slog.LevelWarn, flow.scope, flow.alias
	}
	s.log.Log(r.Context(), level, "sso: a sign-in was refused at the callback", "reason", reason, "why", why, "scope", scope, "idp", idp)
	if (flow != nil && !flow.browser) || (flow == nil && r.Header.Get("Sec-Fetch-Mode") != "navigate") {
		return false
	}
	q := url.Values{"sso": {reason}}
	if flow != nil && localReturnPath(flow.returnTo) {
		q.Set("returnTo", flow.returnTo)
	}
	http.Redirect(w, r, "/login?"+q.Encode(), http.StatusSeeOther)
	return true
}

// ssoCompletionRefusal names why a sign-in the identity provider sent back could not be
// completed, and its cause for the journal: auth's own refusal (no email, outside the
// provider's scope, the account), the provider's certificate, the provider out of reach,
// or anything else.
func ssoCompletionRefusal(err error) (reason, why string) {
	var refused *auth.SSORefusal
	var op *net.OpError
	var dns *net.DNSError
	switch {
	case errors.As(err, &refused):
		return refused.Reason, refused.Why
	case idpCertificateRefused(err):
		return ssoRefusedIdPCertificate, err.Error()
	case errors.As(err, &op), errors.As(err, &dns), errors.Is(err, context.DeadlineExceeded):
		return ssoRefusedProviderUnavailable, err.Error()
	}
	return ssoRefusedFailed, err.Error()
}

// backchannelLogoutPath is the OIDC Back-Channel Logout 1.0 backchannel_logout_uri.
const backchannelLogoutPath = "/v1/auth/federation/oidc/backchannel-logout"

// handleBackchannelLogout receives an OpenID Provider's logout_token (OIDC
// Back-Channel Logout 1.0 section 2.5) and ends the Olivares sessions it names. The
// provider is selected exactly as the callback selects it, by the URL's tenant and idp
// (the global scope and the default alias when absent), so the URL an operator pastes
// names one provider; a malformed tenant is refused, never read as the global scope.
// A token that fails verification, or is replayed, answers 400 and ends nothing; a
// valid token answers 200 even when nobody it names is signed in. A valid token whose
// sessions could not be ended answers the error and leaves its jti unconsumed, so the
// provider's retry is applied (ending sessions twice is harmless).
func (s *Server) handleBackchannelLogout(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	w.Header().Set("Cache-Control", "no-store")
	if refuseSSO(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	scope := auth.GlobalFederationScope
	if raw := r.URL.Query().Get("tenant"); raw != "" {
		t, err := model.ParseTenantID(raw)
		if err != nil {
			s.badRequest(w, r, "invalid tenant")
			return
		}
		scope = t
	}
	fed, resolved := s.resolveLoginCallback(r, scope, model.NormalizeFederationAlias(r.URL.Query().Get("idp")))
	if fed.Protocol() == "" {
		s.writeError(w, r, auth.ErrSSONotConfigured)
		return
	}
	verifier, ok := fed.(interface {
		ValidateLogoutToken(ctx context.Context, raw, replayScope string) (auth.LogoutToken, error)
		ReleaseLogoutToken(replayScope string, tok auth.LogoutToken)
	})
	if !ok || fed.Protocol() != auth.ProtocolOIDC {
		s.badRequest(w, r, "the selected identity provider is not an OpenID Connect provider")
		return
	}
	raw := r.PostFormValue("logout_token")
	if raw == "" {
		s.badRequest(w, r, "missing logout_token")
		return
	}
	replayScope := resolved.Scope.String() + "/" + resolved.Alias
	tok, err := verifier.ValidateLogoutToken(r.Context(), raw, replayScope)
	if err != nil {
		s.log.Warn("federation: back-channel logout token refused", "scope", resolved.Scope.String(), "idp", resolved.Alias, "err", err)
		s.badRequest(w, r, "invalid logout_token")
		return
	}
	if _, err := s.authr.EndIdPSessions(r.Context(), resolved.Scope, resolved.Alias, tok); err != nil {
		if errors.Is(err, auth.ErrInvalidLogoutToken) {
			s.badRequest(w, r, "invalid logout_token")
			return
		}
		verifier.ReleaseLogoutToken(replayScope, tok) // the provider's retry must not read as a replay
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// FederationBackchannelLogoutURL is the backchannel_logout_uri an operator pastes into
// the OpenID Provider configured for scope and alias, built by the same rule as the
// callback URL; the query names a tenant's or a non-default provider.
func FederationBackchannelLogoutURL(r *http.Request, scope model.TenantID, alias string) string {
	q := url.Values{}
	if scope != "" && scope != auth.GlobalFederationScope {
		q.Set("tenant", scope.String())
	}
	if alias = model.NormalizeFederationAlias(alias); alias != model.DefaultFederationAlias {
		q.Set("idp", alias)
	}
	if len(q) == 0 {
		return schemeHost(r) + backchannelLogoutPath
	}
	return schemeHost(r) + backchannelLogoutPath + "?" + q.Encode()
}

// federationCallbackURL builds the exact callback URL the provider must use as
// the OIDC redirect_uri / SAML ACS (RFC 9700 exact match).
func federationCallbackURL(r *http.Request) string {
	return schemeHost(r) + "/v1/auth/federation/callback"
}

// FederationCallbackURL is federationCallbackURL exported for MODULES that must report
// the same callback the login leg actually uses (the identity console's SSO status
// at /v1/m/identity/sso). It is exported rather than copied deliberately — the rule
// honors a trusted reverse proxy's X-Forwarded-Proto/Host, and a second implementation
// would drift from the one that decides the real redirect, handing an operator a
// redirect_uri their IdP would then reject on exact match.
func FederationCallbackURL(r *http.Request) string { return federationCallbackURL(r) }

// schemeHost derives scheme://host, the address the request came to. It honors
// X-Forwarded-Proto and X-Forwarded-Host only from a configured trusted proxy
// (fromTrustedForwarder); from any other peer they are ignored.
func schemeHost(r *http.Request) string { return forwardedSchemeHost(r, fromTrustedForwarder(r)) }

// forwardedSchemeHost is schemeHost with the forwarded address believed (trusted) or ignored.
func forwardedSchemeHost(r *http.Request, trusted bool) string {
	scheme := "https"
	if r.TLS == nil && (!trusted || r.Header.Get("X-Forwarded-Proto") != "https") {
		scheme = "http"
	}
	host := r.Host
	if fwd := r.Header.Get("X-Forwarded-Host"); trusted && fwd != "" {
		host = fwd
	}
	return scheme + "://" + host
}

// randToken returns a URL-safe base64 token of n random bytes.
func randToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// pkceS256 returns the RFC 7636 S256 code challenge for a verifier.
func pkceS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ssoRefusalCode is the API code the person was answered with.
func ssoRefusalCode(r *http.Request, err error) string {
	if errors.Is(err, auth.ErrConsentRequired) {
		return "consent_required"
	}
	_, code := statusForRequest(r.Context(), err)
	return code
}

// ssoLicensed reports whether the running license carries single sign-on: configuring a
// provider (PUT /v1/console/sso, placedRoutes) is what it opens. A build with no edition
// gate refuses nothing.
func (s *Server) ssoLicensed() bool {
	return s.editionRouteGate == nil || s.editionRouteGate(http.MethodPut, "/v1/console/sso") == nil
}
