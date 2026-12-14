// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// grants is an authorizer that allows the permissions it names, or every one when all is set.
type grants struct {
	all   bool
	perms []auth.Permission
}

func (g grants) Authorize(_ context.Context, req auth.Request) auth.Decision {
	if g.all {
		return auth.Decision{Allow: true}
	}
	for _, p := range g.perms {
		if p == req.Permission {
			return auth.Decision{Allow: true}
		}
	}
	return auth.Decision{}
}

// A person's own record is theirs alone: neither an administrator holding the provider and
// profile administration nor the organization's owner, who holds every permission, may open
// its key, and nothing is opened from the vault for them.
func TestOpenProviderKeyRefusesAnAdministratorAnotherPersonsOwnRecord(t *testing.T) {
	for name, tc := range map[string]struct {
		authz     grants
		principal auth.Principal
	}{
		"an administrator holding sessions:provider:admin": {
			grants{perms: []auth.Permission{permProviderAdmin, permProviderWrite, permProviderRead, permProfileAdmin}},
			auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()},
		},
		"the organization's owner": {
			grants{all: true},
			auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()},
		},
		"a system administrator entering the organization as its owner": {
			grants{all: true},
			auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true},
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, tenant, vault := keyReleaseHarness(t)
			rec := ownRecord(t, m, tenant, anthropicInput("Ana's key"))
			m.WorkAuthorizer = tc.authz
			vault.uses = nil
			use, err := m.OpenProviderKey(context.Background(), ProviderKeyRequest{Tenant: tenant, Principal: tc.principal, Ref: rec.Ref})
			if !errors.Is(err, ErrProviderRecordNotFound) || use.Key() != "" {
				t.Fatalf("released %+v, %v; want the record unknown to them", use, err)
			}
			if len(vault.uses) != 0 {
				t.Errorf("the vault was opened %d times", len(vault.uses))
			}
			// Its owner still opens it under the same authorizer.
			if key, err := openKey(m, tenant, rec.Ref, 0); err != nil || key != testProviderKey {
				t.Fatalf("its owner: %v", err)
			}
		})
	}
}

// Where a record may connect: a person's own record to public addresses only; an
// administrator's record of a model server the organization runs (Ollama, a local preset, an
// address that is not the vendor's) to the organization's own network too; an administrator's
// vendor record to public addresses only. The key carries the reach to the call.
func TestProviderReachOfARecord(t *testing.T) {
	for name, tc := range map[string]struct {
		rec  ProviderRecord
		want ProviderReach
	}{
		"a person's own vendor key":    {ProviderRecord{Kind: ProviderKindAnthropic, OwnerRef: "u1"}, ProviderReach{Owned: true}},
		"a person's own local server":  {ProviderRecord{Kind: ProviderKindOllama, BaseURL: "http://127.0.0.1:11434", OwnerRef: "u1"}, ProviderReach{Owned: true}},
		"an adopted account's key":     {ProviderRecord{Kind: ProviderKindOpenAI, OwnerAccountRef: "pp_1"}, ProviderReach{Owned: true}},
		"an organization vendor key":   {ProviderRecord{Kind: ProviderKindAnthropic}, ProviderReach{}},
		"an organization vendor URL":   {ProviderRecord{Kind: ProviderKindOpenAI, BaseURL: ProviderVendorEndpoint(ProviderKindOpenAI) + "/"}, ProviderReach{}},
		"a vendor preset":              {ProviderRecord{Kind: ProviderKindOpenAICompatible, Service: "deepseek"}, ProviderReach{}},
		"an organization Ollama":       {ProviderRecord{Kind: ProviderKindOllama, BaseURL: "http://10.0.0.5:11434"}, ProviderReach{Internal: true}},
		"an organization vLLM preset":  {ProviderRecord{Kind: ProviderKindOpenAICompatible, Service: "vllm", BaseURL: "http://10.0.0.5:8000/v1"}, ProviderReach{Internal: true}},
		"an organization gateway":      {ProviderRecord{Kind: ProviderKindOpenAICompatible, BaseURL: "https://gateway.example.org/v1"}, ProviderReach{Internal: true}},
		"an unknown preset is not one": {ProviderRecord{Kind: ProviderKindOpenAICompatible, Service: "not-a-preset", BaseURL: "http://10.0.0.5/v1"}, ProviderReach{}},
	} {
		if got := ProviderReachOf(tc.rec); got != tc.want {
			t.Errorf("%s: reach %+v, want %+v", name, got, tc.want)
		}
	}
}

// The released key carries its record's reach, for a person's own record and an
// administrator's local server alike.
func TestOpenProviderKeyCarriesTheReach(t *testing.T) {
	m, tenant, _ := keyReleaseHarness(t)
	own := ownRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindOpenAICompatible, DisplayName: "vLLM", BaseURL: "http://127.0.0.1:8000/v1"})
	use, err := m.OpenProviderKey(context.Background(), ProviderKeyRequest{Tenant: tenant, Principal: keyHolder, Ref: own.Ref})
	if err != nil || use.Reach != (ProviderReach{Owned: true}) {
		t.Fatalf("own local server: %+v, %v", use.Reach, err)
	}
}
