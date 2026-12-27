// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// administrators is an organization whose owner, administrator and editor, and the
// deployment's own administrator, are signed in with their password alone.
type administrators struct {
	h       *harness
	tenant  model.TenantID
	super   string
	session map[string]string // by role
	person  model.ID          // whose role an administrative request changes
}

func newAdministrators(h *harness, slug string) *administrators {
	h.t.Helper()
	a := &administrators{h: h, super: h.adminLogin(), session: map[string]string{}}
	a.tenant = h.createOrg(a.super, slug)
	for _, role := range []string{auth.RoleOwner, auth.RoleAdmin, auth.RoleEditor} {
		_, a.session[role] = h.guardMember(a.super, a.tenant, a.email(role), role)
	}
	a.person, _ = h.guardMember(a.super, a.tenant, a.email("person"), auth.RoleEditor)
	return a
}

func (a *administrators) email(role string) string { return role + "@administrators.test" }

// stored is an API token the organization already holds, issued by the engine itself.
func (a *administrators) stored(spec auth.TokenSpec) (model.ID, string) {
	a.h.t.Helper()
	if !spec.Superadmin {
		spec.BoundTenant = a.tenant
	}
	spec.Name = "issued beforehand"
	token, row, err := a.h.authr.IssueToken(context.Background(), a.h.principalOf(a.super), spec)
	if err != nil {
		a.h.t.Fatalf("issue a %s token beforehand: %v", spec.Role, err)
	}
	return row.ID, token
}

// tokenAnswer is what a route that gives an API token answered, in the core envelope or in the
// exchange's OAuth one: the token, or the refusal.
type tokenAnswer struct {
	status              int
	token, code, reason string
	hdr                 http.Header
}

// String never shows the token itself.
func (r tokenAnswer) String() string {
	return fmt.Sprintf("%d, token given: %t, code %q: %s", r.status, r.token != "", r.code, r.reason)
}

func (a *administrators) issue(credential string, fields map[string]any) tokenAnswer {
	a.h.t.Helper()
	body := map[string]any{"name": "ci", "tenant": a.tenant.String()}
	maps.Copy(body, fields)
	return coreTokenAnswer(a.h.do("POST", "/v1/tokens", credential, body, nil))
}

func (a *administrators) rotate(credential string, id model.ID) tokenAnswer {
	a.h.t.Helper()
	return coreTokenAnswer(a.h.do("POST", "/v1/tokens/"+id.String()+"/rotate", credential, nil, nil))
}

func coreTokenAnswer(r resp) tokenAnswer {
	out := tokenAnswer{status: r.code, hdr: r.hdr}
	out.token, _ = r.body["token"].(string)
	refusal, _ := r.body["error"].(map[string]any)
	out.code, _ = refusal["code"].(string)
	out.reason, _ = refusal["message"].(string)
	return out
}

// exchange gives the caller's own credential as the subject.
func (a *administrators) exchange(credential string, fields ...string) tokenAnswer {
	a.h.t.Helper()
	r := a.h.postForm("/v1/auth/token-exchange", credential, exchangeForm(credential, fields...))
	return exchangeTokenAnswer(r.code, r.body, r.hdr)
}

func exchangeTokenAnswer(status int, body map[string]any, hdr http.Header) tokenAnswer {
	out := tokenAnswer{status: status, hdr: hdr}
	out.token, _ = body["access_token"].(string)
	out.code, _ = body["error"].(string)
	out.reason, _ = body["error_description"].(string)
	return out
}

// browserSignIn is a person's cookie session, as the console holds it.
type browserSignIn struct{ credential, cookie, csrf string }

func (a *administrators) browser(role string) browserSignIn {
	a.h.t.Helper()
	r := a.h.do("POST", "/v1/auth/login", "", map[string]any{"email": a.email(role), "password": guardPassword},
		map[string]string{"X-Olivares-Session": "cookie"})
	cookies := (&http.Response{Header: r.hdr}).Cookies()
	csrf, _ := r.body["csrf_token"].(string)
	if r.code != http.StatusOK || len(cookies) == 0 || csrf == "" {
		a.h.t.Fatalf("cookie sign-in of the %s = %d with %d cookies", role, r.code, len(cookies))
	}
	return browserSignIn{credential: cookies[0].Value, cookie: cookies[0].Name + "=" + cookies[0].Value, csrf: csrf}
}

// exchangeBrowser exchanges a cookie session as the console does: a page never holds the
// session's own credential, so it names the subject browser-session.
func (a *administrators) exchangeBrowser(s browserSignIn, fields ...string) tokenAnswer {
	a.h.t.Helper()
	req := httptest.NewRequest("POST", "/v1/auth/token-exchange", strings.NewReader(exchangeForm("browser-session", fields...).Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", s.cookie)
	req.Header.Set("X-CSRF-Token", s.csrf)
	rec := httptest.NewRecorder()
	a.h.srv.Handler().ServeHTTP(rec, req)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return exchangeTokenAnswer(rec.Code, body, rec.Header())
}

// tokens is every API token the server stores, and whether it is revoked.
func (a *administrators) tokens() map[model.ID]bool {
	a.h.t.Helper()
	ctx, out := context.Background(), map[model.ID]bool{}
	if err := a.h.st.AuthView(ctx, func(as store.AuthScope) error {
		rows, page, err := as.Tokens().List(ctx, model.Query{Limit: 100})
		if err == nil && page.HasMore {
			err = errors.New("the token list was truncated")
		}
		for _, row := range rows {
			out[row.ID] = row.Revoked
		}
		return err
	}); err != nil {
		a.h.t.Fatal(err)
	}
	return out
}

// changeRole is an administrative request: it changes a person's role.
func (a *administrators) changeRole(credential string) resp {
	a.h.t.Helper()
	return a.h.do("POST", "/v1/memberships", credential, map[string]any{
		"user_id": a.person.String(), "tenant": a.tenant.String(), "role": auth.RoleViewer,
	}, nil)
}

// tokenRequest is one way a signed-in person asks for an API token.
type tokenRequest struct {
	name string
	ask  func() tokenAnswer
}

// An API token acts with its role and asks nobody for a step-up, so a person who obtains one
// that administers (the administrator or owner role, or a token for every organization) meets
// the administrative step-up first, on every route that gives one: issuing it, rotating it, and
// exchanging a session for it. A refused request gives no token and stores none, and a token it
// would have replaced keeps working. After the step-up each request succeeds and the token
// administers.
func TestATokenThatAdministersAsksTheAdministrativeStepUp(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "token-step-up")
		owner, admin, browser := a.session[auth.RoleOwner], a.session[auth.RoleAdmin], a.browser(auth.RoleAdmin)
		var replaced []string // every token a rotation named
		// The requests of one pass, each rotation with a token of its own.
		requests := func() []tokenRequest {
			adminToken, adminSecret := a.stored(auth.TokenSpec{Role: auth.RoleAdmin})
			ownerToken, ownerSecret := a.stored(auth.TokenSpec{Role: auth.RoleOwner})
			everywhere, everywhereSecret := a.stored(auth.TokenSpec{Superadmin: true})
			replaced = append(replaced, adminSecret, ownerSecret, everywhereSecret)
			return []tokenRequest{
				{"an administrator issues an administrator token", func() tokenAnswer { return a.issue(admin, map[string]any{"role": auth.RoleAdmin}) }},
				{"an owner issues an administrator token", func() tokenAnswer { return a.issue(owner, map[string]any{"role": auth.RoleAdmin}) }},
				{"an owner issues an owner token", func() tokenAnswer { return a.issue(owner, map[string]any{"role": auth.RoleOwner}) }},
				{"the deployment's administrator issues an administrator token", func() tokenAnswer { return a.issue(a.super, map[string]any{"role": auth.RoleAdmin}) }},
				{"the deployment's administrator issues a token for every organization", func() tokenAnswer { return a.issue(a.super, map[string]any{"superadmin": true}) }},
				{"an administrator rotates an administrator token", func() tokenAnswer { return a.rotate(admin, adminToken) }},
				{"an owner rotates an owner token", func() tokenAnswer { return a.rotate(owner, ownerToken) }},
				{"the deployment's administrator rotates a token for every organization", func() tokenAnswer { return a.rotate(a.super, everywhere) }},
				{"an administrator exchanges the session for the admin scope", func() tokenAnswer { return a.exchange(admin, "scope", "admin") }},
				{"an administrator exchanges the session and names no scope", func() tokenAnswer { return a.exchange(admin) }},
				{"an owner exchanges the session and names no scope", func() tokenAnswer { return a.exchange(owner) }},
				{"an administrator exchanges a browser's session for the admin scope", func() tokenAnswer { return a.exchangeBrowser(browser, "scope", "admin") }},
				{"an administrator exchanges a browser's session and names no scope", func() tokenAnswer { return a.exchangeBrowser(browser) }},
			}
		}

		for _, policy := range []string{auth.StepUpTOTP, auth.StepUpPasskey} {
			h.requireStepUp(policy)
			refusal := coreTokenAnswer(a.changeRole(admin))
			if refusal.status != http.StatusForbidden || refusal.code != "step_up_required" {
				t.Fatalf("%s: the administrator's own request at sign-in strength = %v, want 403 step_up_required", policy, refusal)
			}
			for _, c := range requests() {
				before := a.tokens()
				got := c.ask()
				if got.status != http.StatusForbidden || got.code != "step_up_required" || got.token != "" {
					t.Errorf("%s: %s at sign-in strength = %v, want 403 step_up_required and no token", policy, c.name, got)
				}
				// The remedy is the one every administrative request names: it depends on the policy.
				if got.reason != refusal.reason {
					t.Errorf("%s: %s says %q, want the administrative request's own %q", policy, c.name, got.reason, refusal.reason)
				}
				if after := a.tokens(); !maps.Equal(before, after) {
					t.Errorf("%s: %s was refused and changed the stored tokens from %d to %d", policy, c.name, len(before), len(after))
				}
			}
		}
		for i, secret := range replaced {
			if _, err := h.authr.Authenticate(context.Background(), secret); err != nil {
				t.Errorf("token %d of those a refused rotation named no longer works: %v", i, err)
			}
		}

		for _, session := range []string{owner, admin, a.super, browser.credential} {
			h.elevate(session)
		}
		for _, c := range requests() {
			got := c.ask()
			if got.token == "" {
				t.Errorf("after the step-up, %s = %v, want a token", c.name, got)
				continue
			}
			if r := a.changeRole(got.token); r.code != http.StatusCreated {
				t.Errorf("after the step-up, %s: the token changes a role = %d %s, want 201", c.name, r.code, r.raw)
			}
		}
	})
}

// A token below the administrator role administers nothing, so nobody is asked for a step-up to
// obtain one, whoever they are: read-only and editor tokens, and the editor token a session is
// launched with, are given as before.
func TestATokenBelowAdministratorAsksNoStepUp(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "token-below")
		admin, editor, browser := a.session[auth.RoleAdmin], a.session[auth.RoleEditor], a.browser(auth.RoleAdmin)
		viewerToken, _ := a.stored(auth.TokenSpec{Role: auth.RoleViewer})
		editorToken, _ := a.stored(auth.TokenSpec{Role: auth.RoleEditor})
		h.requireStepUp(auth.StepUpPasskey)

		for _, c := range []tokenRequest{
			{"an administrator issues a read-only token", func() tokenAnswer { return a.issue(admin, map[string]any{"role": auth.RoleViewer}) }},
			{"an administrator issues an editor token", func() tokenAnswer { return a.issue(admin, map[string]any{"role": auth.RoleEditor}) }},
			{"an administrator rotates a read-only token", func() tokenAnswer { return a.rotate(admin, viewerToken) }},
			{"an administrator rotates an editor token", func() tokenAnswer { return a.rotate(admin, editorToken) }},
			{"an administrator exchanges the session for the read scope", func() tokenAnswer { return a.exchange(admin, "scope", "read") }},
			{"an administrator exchanges the session for the write scope", func() tokenAnswer { return a.exchange(admin, "scope", "write") }},
			{"an administrator exchanges a browser's session for the write scope", func() tokenAnswer { return a.exchangeBrowser(browser, "scope", "write") }},
			{"an editor exchanges the session and names no scope", func() tokenAnswer { return a.exchange(editor) }},
			{"an editor asks for the admin scope and gets an editor's token", func() tokenAnswer { return a.exchange(editor, "scope", "admin") }},
		} {
			got := c.ask()
			if got.token == "" {
				t.Errorf("%s at sign-in strength = %v, want a token", c.name, got)
				continue
			}
			for _, act := range []struct {
				method, path string
				body         any
			}{
				{"POST", "/v1/memberships", map[string]any{"user_id": a.person.String(), "tenant": a.tenant.String(), "role": auth.RoleViewer}},
				{"DELETE", "/v1/members/" + a.person.String(), nil},
				{"DELETE", "/v1/invites/" + model.NewID().String(), nil},
			} {
				if r := h.do(act.method, act.path, got.token, act.body, tenantHdr(a.tenant)); r.code != http.StatusForbidden || errorCode(r) == "step_up_required" {
					t.Errorf("%s: the token asks %s %s = %d %s, want the role's own 403", c.name, act.method, act.path, r.code, r.raw)
				}
			}
		}
	})
}

// administersByGrant is a scoped engine that lets some people administer agents, as a grant does.
type administersByGrant map[model.ID]bool

func (g administersByGrant) Scoped(_ context.Context, req auth.Request) (auth.ScopedDecision, error) {
	if g[req.Principal.UserID] && req.Permission == "agent:admin" {
		return auth.ScopedDecision{Effect: auth.EffectGrant}, nil
	}
	return auth.ScopedDecision{}, nil
}

// A token keeps the grants made to its owner whatever its role, so a person who administers by a
// grant meets the administrative step-up before they obtain any token, on every route that gives
// one. Nothing is asked on a server that saved no policy, nor once they have stepped up.
func TestATokenAsksTheStepUpOfAPersonWhoAdministersByAGrant(t *testing.T) {
	granted := administersByGrant{}
	onEachEngine(t, func(o *api.Options) {
		o.Authorizer = auth.NewAuthorizer(nil, auth.WithScopedGrants(granted))
	}, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "token-granted")
		admin, editor, browser := a.session[auth.RoleAdmin], a.session[auth.RoleEditor], a.browser(auth.RoleEditor)
		requests := func() []tokenRequest {
			viewerToken, _ := a.stored(auth.TokenSpec{Role: auth.RoleViewer})
			return []tokenRequest{
				{"an administrator issues a read-only token", func() tokenAnswer { return a.issue(admin, map[string]any{"role": auth.RoleViewer}) }},
				{"an administrator rotates a read-only token", func() tokenAnswer { return a.rotate(admin, viewerToken) }},
				{"an editor exchanges the session for the read scope", func() tokenAnswer { return a.exchange(editor, "scope", "read") }},
				{"an editor exchanges the session and names no scope", func() tokenAnswer { return a.exchange(editor) }},
				{"an editor exchanges a browser's session for the read scope", func() tokenAnswer { return a.exchangeBrowser(browser, "scope", "read") }},
			}
		}
		given := func(when string) {
			t.Helper()
			for _, c := range requests() {
				if got := c.ask(); got.token == "" {
					t.Errorf("%s: %s = %v, want a token", when, c.name, got)
				}
			}
		}
		for _, session := range []string{admin, editor} {
			granted[h.principalOf(session).UserID] = true
		}
		given("no policy")

		h.requireStepUp(auth.StepUpPasskey)
		for _, c := range requests() {
			before := a.tokens()
			if got := c.ask(); got.status != http.StatusForbidden || got.code != "step_up_required" || got.token != "" {
				t.Errorf("%s at sign-in strength = %v, want 403 step_up_required and no token", c.name, got)
			}
			if after := a.tokens(); !maps.Equal(before, after) {
				t.Errorf("%s was refused and changed the stored tokens from %d to %d", c.name, len(before), len(after))
			}
		}

		for _, session := range []string{admin, editor, browser.credential} {
			h.elevate(session)
		}
		given("after the step-up")
	})
}

// Where no step-up is asked of a role change, none is asked of a token: on a server whose
// operator saved no policy, of an administrator with no passkey or with one proven at another
// address, and on a server that saved none. An administrator who holds a passkey proven at this
// address is asked for it, as on a role change, and a program's token never is.
func TestTokensAskTheStepUpARoleChangeAsks(t *testing.T) {
	// Every request reads the store, so each answer is the passkeys' of that moment.
	defer auth.SetStepUpCacheTTLForTest(0)()
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "token-default")
		admin := a.session[auth.RoleAdmin]
		_, program := a.stored(auth.TokenSpec{Role: auth.RoleAdmin})
		check := func(when, credential string, given bool) {
			t.Helper()
			if r := a.changeRole(credential); (r.code == http.StatusCreated) != given {
				t.Errorf("%s: a role change = %d %s, want given %t", when, r.code, r.raw, given)
			}
			rotated, _ := a.stored(auth.TokenSpec{Role: auth.RoleAdmin})
			for _, c := range []tokenRequest{
				{"issues an administrator token", func() tokenAnswer { return a.issue(credential, map[string]any{"role": auth.RoleAdmin}) }},
				{"rotates an administrator token", func() tokenAnswer { return a.rotate(credential, rotated) }},
				{"exchanges for an administrator token", func() tokenAnswer { return a.exchange(credential) }},
			} {
				got := c.ask()
				if given && got.token == "" {
					t.Errorf("%s: %s = %v, want a token", when, c.name, got)
				}
				if !given && (got.status != http.StatusForbidden || got.code != "step_up_required" || got.token != "") {
					t.Errorf("%s: %s = %v, want 403 step_up_required", when, c.name, got)
				}
			}
		}
		check("no policy and no passkey", admin, true)
		h.givePasskey(h.principalOf(admin).UserID, "dG9rZW5zLWVsc2V3aGVyZQ", "old.example.net")
		check("no policy and a passkey proven at another address", admin, true)
		h.givePasskey(h.principalOf(admin).UserID, "dG9rZW5zLWhlcmU", scopeRPID)
		check("no policy and a passkey proven here", admin, false)
		check("no policy, a program's token of that administrator", program, true)
		h.requireStepUp(auth.StepUpNone)
		check("the saved policy none", admin, true)
	})
}

// An administrator token issued before the policy keeps working under it, also to change roles,
// issue, rotate and exchange: automation that holds one is not asked for a person's step-up.
func TestAnIssuedAdministratorTokenKeepsWorkingUnderAStepUpPolicy(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "token-automation")
		_, program := a.stored(auth.TokenSpec{Role: auth.RoleAdmin})
		other, _ := a.stored(auth.TokenSpec{Role: auth.RoleAdmin})
		h.requireStepUp(auth.StepUpPasskey)

		if r := a.changeRole(program); r.code != http.StatusCreated {
			t.Errorf("the token changes a role = %d %s, want 201", r.code, r.raw)
		}
		for _, c := range []tokenRequest{
			{"issues an administrator token", func() tokenAnswer { return a.issue(program, map[string]any{"role": auth.RoleAdmin}) }},
			{"rotates an administrator token", func() tokenAnswer { return a.rotate(program, other) }},
			{"exchanges itself for the admin scope", func() tokenAnswer { return a.exchange(program, "scope", "admin") }},
			{"exchanges itself and names no scope", func() tokenAnswer { return a.exchange(program) }},
		} {
			if got := c.ask(); got.token == "" {
				t.Errorf("the token %s = %v, want a token", c.name, got)
			}
		}
	})
}

// The step-up is asked last: a person who may not have the token at all is told so, and is not
// sent to a step-up that would not help.
func TestATokenRequestIsJudgedBeforeItsStepUp(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "token-order")
		admin, editor := a.session[auth.RoleAdmin], a.session[auth.RoleEditor]
		elsewhere := h.createOrg(a.super, "token-order-elsewhere")
		_, foreign := h.guardMember(a.super, elsewhere, "admin@elsewhere.test", auth.RoleAdmin)
		stored, _ := a.stored(auth.TokenSpec{Role: auth.RoleAdmin})
		revoked, _ := a.stored(auth.TokenSpec{Role: auth.RoleAdmin})
		if err := h.authr.RevokeToken(context.Background(), h.principalOf(a.super), revoked); err != nil {
			t.Fatal(err)
		}
		h.requireStepUp(auth.StepUpPasskey)

		for _, c := range []struct {
			name   string
			got    tokenAnswer
			status int
			code   string
		}{
			{"an editor issues an administrator token", a.issue(editor, map[string]any{"role": auth.RoleAdmin}), http.StatusForbidden, "forbidden"},
			{"an administrator issues a token for every organization", a.issue(admin, map[string]any{"superadmin": true}), http.StatusForbidden, "forbidden"},
			{"another organization's administrator issues one here", a.issue(foreign, map[string]any{"role": auth.RoleAdmin}), http.StatusForbidden, "forbidden"},
			{"another organization's administrator rotates one here", a.rotate(foreign, stored), http.StatusNotFound, "not_found"},
			{"an administrator rotates a revoked token", a.rotate(admin, revoked), http.StatusBadRequest, "bad_request"},
			{"the deployment's administrator exchanges the session", a.exchange(a.super), http.StatusBadRequest, "invalid_request"},
		} {
			if c.got.status != c.status || c.got.code != c.code || c.got.token != "" {
				t.Errorf("%s = %v, want %d %s", c.name, c.got, c.status, c.code)
			}
		}
	})
}

// A token that administers is not given while the server cannot read what it must ask first: the
// answer is 503 with Retry-After and says which read failed, never a step-up the person would
// meet in vain. Rights data past its instant refuses as it refuses a role change.
func TestATokenIsNotGivenWhileTheStepUpCannotBeRead(t *testing.T) {
	t.Cleanup(auth.SetStepUpCacheTTLForTest(0))
	var mode atomic.Int32
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{open: func(t *testing.T) store.Store {
		return policyReadStore{Store: defaultHarnessStore(t), mode: &mode}
	}}, nil)
	a := newAdministrators(h, "token-unread")
	admin := a.session[auth.RoleAdmin]
	stored, _ := a.stored(auth.TokenSpec{Role: auth.RoleAdmin})
	requests := []tokenRequest{
		{"issue", func() tokenAnswer { return a.issue(admin, map[string]any{"role": auth.RoleAdmin}) }},
		{"rotate", func() tokenAnswer { return a.rotate(admin, stored) }},
		{"exchange", func() tokenAnswer { return a.exchange(admin) }},
	}
	rightsData := func(notAfter time.Time, err error) func() func() {
		return func() func() {
			h.authr.WithFreshnessSource(func(context.Context, model.ID) (time.Time, error) { return notAfter, err })
			return func() { h.authr.WithFreshnessSource(nil) }
		}
	}
	for _, c := range []struct {
		name   string
		fail   func() (restore func())
		status int
		core   string // the core envelope's code
		oauth  string // the exchange's code
		says   string
	}{
		{"the policy read fails", func() func() { mode.Store(policyReadFails); return func() { mode.Store(policyReadAnswers) } },
			http.StatusServiceUnavailable, "policy_unavailable", "temporarily_unavailable", auth.StepUpPolicyUnavailableSentence},
		{"the rights data cannot be read", rightsData(time.Time{}, errors.New("directory cache unreadable")),
			http.StatusServiceUnavailable, "rights_data_unavailable", "temporarily_unavailable", auth.RightsDataUnavailableSentence},
		{"the rights data is past its instant", rightsData(time.Now().Add(-time.Second), nil),
			http.StatusForbidden, "rights_data_stale", "access_denied", auth.ErrRightsDataStale.Error()},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := a.tokens()
			restore := c.fail()
			defer restore()
			for _, request := range requests {
				got := request.ask()
				code := c.core
				if request.name == "exchange" {
					code = c.oauth
				}
				if got.status != c.status || got.code != code || got.token != "" {
					t.Errorf("%s = %v, want %d %s", request.name, got, c.status, code)
				}
				if got.reason != c.says {
					t.Errorf("%s says %q, want %q", request.name, got.reason, c.says)
				}
				if retry := got.hdr.Get("Retry-After") != ""; retry != (c.status == http.StatusServiceUnavailable) {
					t.Errorf("%s: Retry-After = %q on a %d", request.name, got.hdr.Get("Retry-After"), got.status)
				}
			}
			restore()
			if after := a.tokens(); !maps.Equal(before, after) {
				t.Errorf("the refused requests changed the stored tokens from %d to %d", len(before), len(after))
			}
		})
	}
	for _, request := range requests {
		if got := request.ask(); got.token == "" {
			t.Errorf("once both can be read again, %s = %v, want a token", request.name, got)
		}
	}
}

// The contract names the exchange's step-up refusal among the codes of its 403.
func TestTheContractNamesTheExchangeStepUpRefusal(t *testing.T) {
	at := func(v any, keys ...string) any {
		for _, key := range keys {
			next, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = next[key]
		}
		return v
	}
	codes, _ := at(api.OpenAPIDocument()["paths"], "/v1/auth/token-exchange", "post", "responses", "403",
		"content", "application/json", "schema", "properties", "error", "enum").([]any)
	if !slices.Contains(codes, any("step_up_required")) {
		t.Errorf("the exchange's 403 publishes the codes %v, want step_up_required among them", codes)
	}
}
