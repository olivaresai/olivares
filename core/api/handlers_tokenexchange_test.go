// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// formResp captures the status, JSON body and headers of a form POST.
type formResp struct {
	code int
	body map[string]any
	raw  string
	hdr  http.Header
}

func (h *harness) postForm(path, token string, form url.Values) formResp {
	h.t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "10.0.0.1:1234"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	out := formResp{code: rec.Code, raw: rec.Body.String(), hdr: rec.Header()}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.body)
	return out
}

// issueEditorToken provisions an editor user in tenant and returns a bound
// editor API token string.
func (h *harness) issueEditorToken(super auth.Principal, tenant model.TenantID, email string) string {
	h.t.Helper()
	ctx := context.Background()
	if _, err := h.authr.CreateUser(ctx, super, auth.NewUser{Email: email, Password: "editor-pass-1", Tenant: tenant, Role: auth.RoleEditor}); err != nil {
		h.t.Fatal(err)
	}
	tok, _, err := h.authr.IssueToken(ctx, super, auth.TokenSpec{Name: "editor", BoundTenant: tenant, Role: auth.RoleEditor})
	if err != nil {
		h.t.Fatal(err)
	}
	return tok
}

// newEditionHarness is a harness whose live edition is edition, as the licensed build's
// grantEdition port reports it. Community leaves the port unset, as the Community build does.
func newEditionHarness(t *testing.T, edition string) *harness {
	t.Helper()
	return newHarnessOpts(t, func(o *api.Options) {
		if edition != license.EditionCommunity {
			o.GrantEdition = func() string { return edition }
		}
	})
}

// TestTokenExchangeEndpoint drives the exchange's own mechanics, under an Olivares AI
// Enterprise contract: the edition that holds every shape of it (TestTokenExchangeEditions).
func TestTokenExchangeEndpoint(t *testing.T) {
	h := newEditionHarness(t, license.EditionEnterprise)
	adminTok := h.adminLogin()
	tenant := h.createOrg(adminTok, "acme")
	super, err := h.authr.Authenticate(context.Background(), adminTok)
	if err != nil {
		t.Fatal(err)
	}
	editorTok := h.issueEditorToken(super, tenant, "editor@acme.com")

	t.Run("success", func(t *testing.T) {
		form := url.Values{}
		form.Set("grant_type", auth.GrantTypeTokenExchange)
		form.Set("subject_token", editorTok)
		form.Set("subject_token_type", auth.TokenTypeAccessToken)
		form.Set("scope", "read")
		form.Add("resource", "https://mcp.example.com/github")
		r := h.postForm("/v1/auth/token-exchange", editorTok, form)
		if r.code != http.StatusOK {
			t.Fatalf("exchange = %d %s", r.code, r.raw)
		}
		if at, _ := r.body["access_token"].(string); !strings.HasPrefix(at, auth.PrefixToken+"_") {
			t.Errorf("access_token = %q, want an opaque olvk_ token", at)
		}
		if r.body["token_type"] != "Bearer" {
			t.Errorf("token_type = %v, want Bearer", r.body["token_type"])
		}
		if r.body["issued_token_type"] != auth.TokenTypeAccessToken {
			t.Errorf("issued_token_type = %v", r.body["issued_token_type"])
		}
		if r.body["scope"] != "read" {
			t.Errorf("scope = %v, want read", r.body["scope"])
		}
		if cc := r.hdr.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		// The answer is the one the contract publishes: every field it sent is declared, and
		// every field the contract requires was sent.
		published := api.OpenAPIDocument()["paths"].(map[string]any)["/v1/auth/token-exchange"].(map[string]any)["post"].(map[string]any)
		ok := published["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
		declared := ok["properties"].(map[string]any)
		for field := range r.body {
			if _, known := declared[field]; !known {
				t.Errorf("the exchange answered %q, which the contract does not declare", field)
			}
		}
		for _, field := range ok["required"].([]any) {
			if _, sent := r.body[field.(string)]; !sent {
				t.Errorf("the contract requires %q, which the exchange did not send", field)
			}
		}
		formSchema := published["requestBody"].(map[string]any)["content"].(map[string]any)["application/x-www-form-urlencoded"].(map[string]any)["schema"].(map[string]any)
		if formSchema["properties"].(map[string]any)["requested_actor"] == nil {
			t.Error("the contract does not declare requested_actor, which the handler reads")
		}
	})

	t.Run("anonymous caller rejected", func(t *testing.T) {
		form := url.Values{}
		form.Set("grant_type", auth.GrantTypeTokenExchange)
		form.Set("subject_token", editorTok)
		form.Set("subject_token_type", auth.TokenTypeAccessToken)
		r := h.postForm("/v1/auth/token-exchange", "", form)
		if r.code != http.StatusUnauthorized || r.body["error"] != "invalid_client" {
			t.Errorf("anonymous = %d %v, want 401 invalid_client", r.code, r.body["error"])
		}
	})

	t.Run("wrong grant_type", func(t *testing.T) {
		form := url.Values{}
		form.Set("grant_type", "authorization_code")
		form.Set("subject_token", editorTok)
		form.Set("subject_token_type", auth.TokenTypeAccessToken)
		r := h.postForm("/v1/auth/token-exchange", editorTok, form)
		if r.code != http.StatusBadRequest || r.body["error"] != "unsupported_grant_type" {
			t.Errorf("wrong grant = %d %v", r.code, r.body["error"])
		}
	})

	t.Run("invalid_target on fragment resource", func(t *testing.T) {
		form := url.Values{}
		form.Set("grant_type", auth.GrantTypeTokenExchange)
		form.Set("subject_token", editorTok)
		form.Set("subject_token_type", auth.TokenTypeAccessToken)
		form.Add("resource", "https://mcp.example.com/x#frag")
		r := h.postForm("/v1/auth/token-exchange", editorTok, form)
		if r.code != http.StatusBadRequest || r.body["error"] != "invalid_target" {
			t.Errorf("fragment resource = %d %v, want 400 invalid_target", r.code, r.body["error"])
		}
	})

	t.Run("missing subject_token", func(t *testing.T) {
		form := url.Values{}
		form.Set("grant_type", auth.GrantTypeTokenExchange)
		r := h.postForm("/v1/auth/token-exchange", editorTok, form)
		if r.code != http.StatusBadRequest || r.body["error"] != "invalid_request" {
			t.Errorf("missing subject = %d %v", r.code, r.body["error"])
		}
	})
}

// registeredAgent answers the agent lifecycle check as the governance module does for an
// active agent that the subject sponsors: launchAgent passes, any other reference is refused.
// stopped is why launchAgent may not act, and unread that nobody could look.
type registeredAgent struct {
	stopped string
	unread  error
}

const launchAgent = "agent:launch"

func (registeredAgent) CheckAgentForExchange(_ context.Context, _ model.TenantID, agentRef, _ string) error {
	if agentRef != launchAgent {
		return errors.New("no such agent")
	}
	return nil
}

func (a registeredAgent) AgentStanding(_ context.Context, _ model.TenantID, agentRef string, _ []string) (registered bool, stopped string, err error) {
	return agentRef == launchAgent, a.stopped, a.unread
}

func (registeredAgent) AgentStopped(context.Context, model.TenantID, string) (why string, err error) {
	return "", nil
}

// TestTokenExchangeEditions places each exchange by what it asks. A person's own token
// for this server alone is a person's API token, which every edition holds (I2). A registered agent's
// token for this server alone, asked on the person's own authority to launch a session as that agent
// (the console's launch), is Olivares AI Business (M5). Every other exchange (another resource or
// audience, a delegation by actor token) is a scoped credential by token exchange, which only an
// Olivares AI Enterprise contract holds (section 3.14). Below its edition an exchange answers 403
// edition_required in the endpoint's OAuth error shape, naming the edition in full, and mints nothing.
func TestTokenExchangeEditions(t *testing.T) {
	// httptest.NewRequest addresses example.com over plain HTTP: the server's own origin.
	const self = "http://example.com"
	shapes := []struct {
		name                string
		form                func(subject, actor string) url.Values
		edition, capability string
		says                string
	}{
		{"an agent's session on this server", func(subject, _ string) url.Values {
			return exchangeForm(subject, "requested_actor", launchAgent, "resource", self, "scope", "write")
		}, license.EditionBusiness, "nhi-lifecycle", "Launching a session as a registered agent is part of Olivares AI Business."},
		{"an agent's session with no target", func(subject, _ string) url.Values {
			return exchangeForm(subject, "requested_actor", launchAgent)
		}, license.EditionBusiness, "nhi-lifecycle", "Launching a session as a registered agent is part of Olivares AI Business."},
		{"an agent's session for this server named as an audience", func(subject, _ string) url.Values {
			return exchangeForm(subject, "requested_actor", launchAgent, "audience", self+"/")
		}, license.EditionBusiness, "nhi-lifecycle", "Launching a session as a registered agent is part of Olivares AI Business."},
		{"an agent's token for another resource", func(subject, _ string) url.Values {
			return exchangeForm(subject, "requested_actor", launchAgent, "resource", self, "resource", "https://mcp.example.com/github")
		}, license.EditionEnterprise, "token-exchange", "Scoped token exchange is part of Olivares AI Enterprise."},
		{"an agent's token for another audience", func(subject, _ string) url.Values {
			return exchangeForm(subject, "requested_actor", launchAgent, "audience", "ledger")
		}, license.EditionEnterprise, "token-exchange", "Scoped token exchange is part of Olivares AI Enterprise."},
		{"an agent's token delegated by an actor token", func(subject, actor string) url.Values {
			return exchangeForm(subject, "requested_actor", launchAgent, "actor_token", actor, "actor_token_type", auth.TokenTypeAccessToken)
		}, license.EditionEnterprise, "token-exchange", "Scoped token exchange is part of Olivares AI Enterprise."},
		{"a person's own down-scoped token", func(subject, _ string) url.Values {
			return exchangeForm(subject, "scope", "read")
		}, license.EditionCommunity, "", ""},
		{"a person's token for this server", func(subject, _ string) url.Values {
			return exchangeForm(subject, "resource", self, "scope", "write")
		}, license.EditionCommunity, "", ""},
		{"a person's token for this server named as an audience", func(subject, _ string) url.Values {
			return exchangeForm(subject, "audience", self)
		}, license.EditionCommunity, "", ""},
		{"a person's token for another resource", func(subject, _ string) url.Values {
			return exchangeForm(subject, "resource", "https://mcp.example.com/github", "scope", "read")
		}, license.EditionEnterprise, "token-exchange", "Scoped token exchange is part of Olivares AI Enterprise."},
		{"a person's token for this server and another audience", func(subject, _ string) url.Values {
			return exchangeForm(subject, "resource", self, "audience", "ledger")
		}, license.EditionEnterprise, "token-exchange", "Scoped token exchange is part of Olivares AI Enterprise."},
		{"a person's token delegated by an actor token", func(subject, actor string) url.Values {
			return exchangeForm(subject, "actor_token", actor, "actor_token_type", auth.TokenTypeAccessToken)
		}, license.EditionEnterprise, "token-exchange", "Scoped token exchange is part of Olivares AI Enterprise."},
	}
	editionNames := map[string]string{
		license.EditionCommunity: "Community", license.EditionEngineer: "Engineer",
		license.EditionBusiness: "Business", license.EditionEnterprise: "Enterprise",
	}
	for _, edition := range []string{license.EditionCommunity, license.EditionEngineer, license.EditionBusiness, license.EditionEnterprise} {
		t.Run(editionNames[edition], func(t *testing.T) {
			h := newEditionHarness(t, edition)
			h.authr.SetAgentLifecycleChecker(registeredAgent{})
			adminTok := h.adminLogin()
			tenant := h.createOrg(adminTok, "acme")
			super, err := h.authr.Authenticate(context.Background(), adminTok)
			if err != nil {
				t.Fatal(err)
			}
			editorTok := h.issueEditorToken(super, tenant, "editor@acme.com")
			for _, shape := range shapes {
				t.Run(shape.name, func(t *testing.T) {
					before := h.tokenCount(tenant)
					r := h.postForm("/v1/auth/token-exchange", editorTok, shape.form(editorTok, editorTok))
					if license.EditionCovers(edition, shape.edition) {
						if r.code != http.StatusOK {
							t.Fatalf("%s at %s = %d %s, want 200", shape.name, edition, r.code, r.raw)
						}
						if at, _ := r.body["access_token"].(string); !strings.HasPrefix(at, auth.PrefixToken+"_") {
							t.Errorf("access_token = %q, want an opaque olvk_ token", at)
						}
						if got := h.tokenCount(tenant); got != before+1 {
							t.Errorf("tokens after the exchange = %d, want %d", got, before+1)
						}
						return
					}
					if r.code != http.StatusForbidden || r.body["error"] != "edition_required" {
						t.Fatalf("%s at %s = %d %s, want 403 edition_required", shape.name, edition, r.code, r.raw)
					}
					if r.body["edition"] != shape.edition || r.body["capability"] != shape.capability {
						t.Errorf("refusal names edition %v capability %v, want %s %s", r.body["edition"], r.body["capability"], shape.edition, shape.capability)
					}
					if r.body["error_description"] != shape.says {
						t.Errorf("error_description = %v, want %q", r.body["error_description"], shape.says)
					}
					if cc := r.hdr.Get("Cache-Control"); cc != "no-store" {
						t.Errorf("Cache-Control = %q, want no-store", cc)
					}
					if _, minted := r.body["access_token"]; minted {
						t.Error("the refusal carries an access token")
					}
					if got := h.tokenCount(tenant); got != before {
						t.Errorf("tokens after the refusal = %d, want %d: nothing is minted below the edition", got, before)
					}
				})
			}
		})
	}
}

// exchangeForm is a token-exchange form for subject with the extra fields given as name, value
// pairs; a repeated name adds a value.
func exchangeForm(subject string, fields ...string) url.Values {
	form := url.Values{}
	form.Set("grant_type", auth.GrantTypeTokenExchange)
	form.Set("subject_token", subject)
	form.Set("subject_token_type", auth.TokenTypeAccessToken)
	for i := 0; i+1 < len(fields); i += 2 {
		form.Add(fields[i], fields[i+1])
	}
	return form
}

// tokenCount is the number of API tokens bound to tenant in the store.
func (h *harness) tokenCount(tenant model.TenantID) int {
	h.t.Helper()
	n := 0
	ctx := context.Background()
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		rows, page, err := as.Tokens().List(ctx, model.Query{Filters: []model.Filter{
			{Column: "bound_tenant_id", Op: model.OpEq, Value: tenant.String()},
		}, Limit: 100})
		if err == nil && page.HasMore {
			err = errors.New("the token list was truncated")
		}
		n = len(rows)
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// exchangeAt posts the token-exchange form to target (a full URL: its host is the request's Host
// header, https gives the request TLS), with no Host header at all when noHost is set.
func (h *harness) exchangeAt(target string, noHost bool, token string, form url.Values) formResp {
	h.t.Helper()
	req := httptest.NewRequest("POST", target, strings.NewReader(form.Encode()))
	if noHost {
		req.Host = ""
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+token)
	req.RemoteAddr = "10.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	out := formResp{code: rec.Code, raw: rec.Body.String(), hdr: rec.Header()}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.body)
	return out
}

// exchangeSubject is a harness at edition, with address as its declared console address ("" for
// none), the registered agent, and an editor token of a new organization.
func exchangeSubject(t *testing.T, edition, address string) (*harness, string) {
	t.Helper()
	h := newHarnessOpts(t, func(o *api.Options) {
		if edition != license.EditionCommunity {
			o.GrantEdition = func() string { return edition }
		}
		if address != "" {
			o.ServerAddress = func() (string, bool) { return address, true }
		}
	})
	h.authr.SetAgentLifecycleChecker(registeredAgent{})
	adminTok := h.adminLogin()
	tenant := h.createOrg(adminTok, "acme")
	super, err := h.authr.Authenticate(context.Background(), adminTok)
	if err != nil {
		t.Fatal(err)
	}
	return h, h.issueEditorToken(super, tenant, "editor@acme.com")
}

// TestTokenExchangeThisServerIsItsOrigin: "this server" is an origin and nothing more, and the
// console address the deployment declared when there is one, so neither a Host header nor a URL
// that only resembles the origin opens a scoped credential below Enterprise; and a token for this
// server alone stores no audience, so a target that matched only the request's own Host is never
// kept on a credential.
func TestTokenExchangeThisServerIsItsOrigin(t *testing.T) {
	const declared = "https://olivares.example.test"
	const plain = "http://example.com/v1/auth/token-exchange" // Host example.com, no TLS
	for _, tc := range []struct {
		name, address, target string
		noHost                bool
		field, value          string // the one target the exchange names ("" for none)
		forThisServer         bool
	}{
		{"a spoofed Host naming itself as the resource, no declared address", "", "http://mcp.external.example/v1/auth/token-exchange", false, "resource", "http://mcp.external.example", true},
		{"a spoofed Host over TLS naming itself as the audience, no declared address", "", "https://mcp.external.example/v1/auth/token-exchange", false, "audience", "https://mcp.external.example", true},
		{"a spoofed Host naming itself as the resource, an address declared", declared, "http://mcp.external.example/v1/auth/token-exchange", false, "resource", "http://mcp.external.example", false},
		{"a spoofed Host over TLS naming itself as the audience, an address declared", declared, "https://mcp.external.example/v1/auth/token-exchange", false, "audience", "https://mcp.external.example", false},
		{"the declared address", declared, plain, false, "resource", declared, true},
		{"the declared address with its default port, a capital and a slash", declared, plain, false, "resource", "https://OLIVARES.example.test:443/", true},
		{"the request's own address while another is declared", declared, plain, false, "resource", "http://example.com", false},
		{"no Host and the bare scheme", "", plain, true, "resource", "http://", false},
		{"no Host and the bare scheme with three slashes", "", plain, true, "resource", "https:///", false},
		{"no Host and no target", "", plain, true, "", "", true},
		{"user information", "", plain, false, "resource", "http://u@example.com", false},
		{"a path", "", plain, false, "resource", "http://example.com/p", false},
		{"a query", "", plain, false, "resource", "http://example.com?a=1", false},
		{"a double slash", "", plain, false, "resource", "http://example.com//", false},
		{"a fragment", "", plain, false, "resource", "http://example.com/#f", false},
		{"another port", "", plain, false, "resource", "http://example.com:8080", false},
		{"another scheme", "", plain, false, "resource", "ftp://example.com", false},
		{"a logical audience", "", plain, false, "audience", "ledger", false},
		{"the default port written out", "", plain, false, "resource", "http://example.com:80", true},
		{"a capital and a trailing slash", "", plain, false, "audience", "http://EXAMPLE.com/", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, subject := exchangeSubject(t, license.EditionCommunity, tc.address)
			form := exchangeForm(subject, "scope", "read")
			if tc.field != "" {
				form.Add(tc.field, tc.value)
			}
			r := h.exchangeAt(tc.target, tc.noHost, subject, form)
			if !tc.forThisServer {
				if r.code != http.StatusForbidden || r.body["error"] != "edition_required" || r.body["edition"] != license.EditionEnterprise {
					t.Fatalf("%s = %d %s, want 403 edition_required naming Enterprise", tc.name, r.code, r.raw)
				}
				return
			}
			if r.code != http.StatusOK {
				t.Fatalf("%s = %d %s, want 200: a person's own token for this server", tc.name, r.code, r.raw)
			}
			token, _ := r.body["access_token"].(string)
			minted, err := h.authr.Authenticate(context.Background(), token)
			if err != nil {
				t.Fatal(err)
			}
			if audiences := minted.Audiences(); len(audiences) != 0 {
				t.Errorf("%s minted a token with the audiences %q, want none", tc.name, audiences)
			}
		})
	}
}

// TestTokenExchangeSaysWhyAnAgentIsRefused: the endpoint answers with the reason, which the
// console shows to who launches a session as the agent. A lifecycle that could not be read is an
// outage, to be tried again, and its cause is told to nobody.
func TestTokenExchangeSaysWhyAnAgentIsRefused(t *testing.T) {
	h, subject := exchangeSubject(t, license.EditionBusiness, "")
	for _, tc := range []struct {
		name       string
		lifecycle  registeredAgent
		status     int
		code, says string
	}{
		{
			"stopped", registeredAgent{stopped: "is quarantined"}, http.StatusForbidden, "agent_blocked",
			`auth: agent identity blocked or invalid for delegation: agent "` + launchAgent + `" is quarantined`,
		},
		{"unread", registeredAgent{unread: errors.New("disk 7 is gone")}, http.StatusServiceUnavailable, "temporarily_unavailable", "internal error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.authr.SetAgentLifecycleChecker(tc.lifecycle)
			r := h.exchangeAt("http://example.com/v1/auth/token-exchange", false, subject, exchangeForm(subject, "requested_actor", launchAgent))
			if r.code != tc.status || r.body["error"] != tc.code || r.body["error_description"] != tc.says {
				t.Errorf("the exchange = %d %s, want %d %s: %s", r.code, r.raw, tc.status, tc.code, tc.says)
			}
		})
	}
}

// TestTokenExchangeKeepsOnlyScopedAudiences: the console's agent token for this server is the
// canonical agent token (its agent, no audience), and a scoped credential under an Enterprise
// contract keeps the audience it asked for.
func TestTokenExchangeKeepsOnlyScopedAudiences(t *testing.T) {
	t.Run("an agent's session on this server, at Business", func(t *testing.T) {
		h, subject := exchangeSubject(t, license.EditionBusiness, "")
		r := h.exchangeAt("http://example.com/v1/auth/token-exchange", false, subject,
			exchangeForm(subject, "requested_actor", launchAgent, "resource", "http://example.com", "scope", "write"))
		if r.code != http.StatusOK {
			t.Fatalf("agent session = %d %s, want 200", r.code, r.raw)
		}
		token, _ := r.body["access_token"].(string)
		minted, err := h.authr.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		if minted.AgentIdentity != launchAgent || len(minted.Audiences()) != 0 {
			t.Errorf("the agent token is agent %q with audiences %q, want %q and none", minted.AgentIdentity, minted.Audiences(), launchAgent)
		}
	})
	t.Run("a scoped credential for another resource, at Enterprise", func(t *testing.T) {
		const other = "https://mcp.example.com/github"
		h, subject := exchangeSubject(t, license.EditionEnterprise, "")
		r := h.exchangeAt("http://example.com/v1/auth/token-exchange", false, subject,
			exchangeForm(subject, "resource", other, "scope", "read"))
		if r.code != http.StatusOK {
			t.Fatalf("scoped credential = %d %s, want 200", r.code, r.raw)
		}
		token, _ := r.body["access_token"].(string)
		minted, err := h.authr.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		if !minted.HasAudience(other) || len(minted.Audiences()) != 1 {
			t.Errorf("the scoped credential has the audiences %q, want exactly %q", minted.Audiences(), other)
		}
	})
}
