// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A session has network access when its launch reaches any host beyond its bound
// provider: what its network policy names besides the provider's own hosts, a secret's
// address, its own container network, or no boundary at all.
func TestLaunchReachesBeyondProvider(t *testing.T) {
	provider := []string{"https://api.anthropic.com"}
	for _, tc := range []struct {
		name   string
		final  *egress.Policy
		beyond bool
	}{
		{"no boundary: the host network", nil, true},
		{"offline", &egress.Policy{Offline: true}, false},
		{"its provider only", &egress.Policy{Providers: provider, Controls: []string{"http://127.0.0.1:7777/hook"}}, false},
		{"a package registry", &egress.Policy{Providers: append(append([]string{}, provider...), "https://registry.npmjs.org")}, true},
		{"a listed host", &egress.Policy{Providers: provider, PublicProviders: []string{"https://example.com"}}, true},
		{"a destination granted on the run", &egress.Policy{Providers: provider, Granted: []string{"https://example.com:443"}}, true},
		{"a secret's address", &egress.Policy{Providers: provider, Secrets: []egress.SecretDoor{{Name: "s", Address: "https://api.example.com"}}}, true},
		{"its own container network", &egress.Policy{Providers: provider, OwnNetwork: true}, true},
		// A launch held to no host reaches the organization's network, as a launch with
		// no boundary did: the organization's policy rules ask it as one with network access.
		{"held to no host", &egress.Policy{Open: true, Controls: []string{"http://127.0.0.1:7777/hook"}}, true},
		{"held to no host, its gateway declared", &egress.Policy{Open: true, Tunnels: []string{"https://127.0.0.1:8443/v1"}}, true},
	} {
		if got := launchReachesBeyondProvider(tc.final, providerHosts(&egress.Policy{Providers: provider})); got != tc.beyond {
			t.Errorf("%s: beyond = %v, want %v", tc.name, got, tc.beyond)
		}
	}
	// A tool on its own login reaches its vendor's hosts: those are its provider's, not beyond.
	own := &egress.Policy{Providers: []string{"https://a.example"}, PublicProviders: []string{"https://b.example"}}
	if launchReachesBeyondProvider(own, providerHosts(own)) {
		t.Error("an own-login launch's vendor hosts counted as beyond its provider")
	}
}

type overlayAuthorizer struct {
	asked  []auth.Request
	refuse bool
}

func (a *overlayAuthorizer) Authorize(context.Context, auth.Request) auth.Decision {
	return auth.Decision{Allow: true}
}

func (a *overlayAuthorizer) OverlayRefusal(_ context.Context, req auth.Request) (auth.Decision, bool) {
	a.asked = append(a.asked, req)
	if a.refuse {
		return auth.Decision{Allow: false, Reason: "policy: cedar: denied by policy"}, true
	}
	return auth.Decision{}, false
}

// The launch asks the organization's policy rules alone (never the role grants) whether
// this person may start a session with or without network access, as resource kind
// session.launch with the string attribute network, so a rule reads
// `resource.kind == "session.launch" && resource.network == "true"`.
func TestNetworkAccessAsksThePolicyRules(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	person := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	az := &overlayAuthorizer{}
	m := &Module{Dependencies: &Dependencies{WorkAuthorizer: az}}
	ask := m.askNetworkAccess(context.Background(), tenant, person)
	if ask == nil {
		t.Fatal("an authorizer with policy rules gives no network question")
	}
	if err := ask(true); err != nil {
		t.Fatalf("no rule refuses: %v", err)
	}
	if len(az.asked) != 1 {
		t.Fatalf("asked %d times, want once", len(az.asked))
	}
	q := az.asked[0]
	if q.Principal.UserID != person.UserID || q.Tenant != tenant || q.Permission != permRunWrite ||
		q.Resource.Kind != launchResourceKind || q.Resource.Extra["network"] != "true" {
		t.Fatalf("asked %+v", q)
	}
	az.refuse = true
	err := ask(true)
	var refusal *runErr
	if !errors.As(err, &refusal) || refusal.status != http.StatusForbidden || !strings.Contains(refusal.Error(), "network access") {
		t.Fatalf("a refusing rule = %v, want 403 naming network access", err)
	}
	if az.asked[1].Resource.Extra["network"] != "true" {
		t.Fatalf("second question %+v", az.asked[1])
	}
	if err := (callerAsks{networkAccess: ask}).refuseNetwork(false); err == nil {
		t.Fatal("the refusing rule here refuses every launch, and refuseNetwork passed one")
	}
	// No authorizer, or one without policy rules, asks nothing: the launch is not refused.
	if (&Module{Dependencies: &Dependencies{}}).askNetworkAccess(context.Background(), tenant, person) != nil {
		t.Fatal("no authorizer gave a network question")
	}
	if err := (callerAsks{}).refuseNetwork(true); err != nil {
		t.Fatalf("a launch with no caller to ask was refused: %v", err)
	}
}
