// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/api"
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

// A tenant provider administrator's own local model server (Ollama, a local preset, or a
// non-vendor endpoint) may reach internal addresses — in Community Edition there are no
// organization keys, so an administrator's own record is how a local server is registered.
// A non-administrator, a department-confined caller, another person's record, and any vendor
// endpoint stay restricted to public addresses.
func TestProviderReachForAdminOwnLocalServer(t *testing.T) {
	m, tenant, _ := keyReleaseHarness(t)
	admin := keyHolder
	nonAdmin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}

	adminAuthz := grants{perms: []auth.Permission{permProviderAdmin}}
	memberAuthz := grants{perms: []auth.Permission{permProviderWrite, permProviderRead}}

	localAnthropic := ProviderRecord{Kind: ProviderKindAnthropic, BaseURL: "http://127.0.0.1:18080", OwnerRef: admin.UserID.String()}
	localOllama := ProviderRecord{Kind: ProviderKindOllama, BaseURL: "http://127.0.0.1:11434", OwnerRef: admin.UserID.String()}
	vendorAnthropic := ProviderRecord{Kind: ProviderKindAnthropic, OwnerRef: admin.UserID.String()}
	vendorPreset := ProviderRecord{Kind: ProviderKindOpenAICompatible, Service: "deepseek", OwnerRef: admin.UserID.String()}
	memberLocal := ProviderRecord{Kind: ProviderKindOllama, BaseURL: "http://127.0.0.1:11434", OwnerRef: nonAdmin.UserID.String()}

	for name, tc := range map[string]struct {
		authz     grants
		admission func(context.Context, auth.Request) bool
		principal auth.Principal
		rec       ProviderRecord
		want      ProviderReach
	}{
		"admin own non-vendor endpoint":      {adminAuthz, nil, admin, localAnthropic, ProviderReach{Owned: true, Internal: true}},
		"admin own Ollama":                   {adminAuthz, nil, admin, localOllama, ProviderReach{Owned: true, Internal: true}},
		"admin own vendor default endpoint":  {adminAuthz, nil, admin, vendorAnthropic, ProviderReach{Owned: true}},
		"admin own vendor preset":            {adminAuthz, nil, admin, vendorPreset, ProviderReach{Owned: true}},
		"admission denies provider admin":    {adminAuthz, func(context.Context, auth.Request) bool { return false }, admin, localOllama, ProviderReach{Owned: true}},
		"admin on another persons record":    {adminAuthz, nil, admin, memberLocal, ProviderReach{Owned: true}},
		"non-admin own local server refused": {memberAuthz, nil, nonAdmin, memberLocal, ProviderReach{Owned: true}},
	} {
		t.Run(name, func(t *testing.T) {
			m.WorkAuthorizer = tc.authz
			got := m.providerReachFor(context.Background(), api.ModuleContext{Tenant: tenant, Principal: tc.principal, Admission: tc.admission}, tc.rec)
			if got != tc.want {
				t.Fatalf("providerReachFor = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A probed provider record always emits probe_latency_ms (even when a fast loopback probe
// completes in 0 ms), while a never-probed record omits it.
func TestProviderRecordDTOProbeLatencyPresence(t *testing.T) {
	unprobed := toProviderRecordDTO(ProviderRecord{Ref: "pr_1", Kind: ProviderKindAnthropic, DisplayName: "Unprobed", State: ProviderRecordActive})
	if unprobed.ProbeLatencyMS != nil {
		t.Fatalf("unprobed ProbeLatencyMS = %v, want nil", *unprobed.ProbeLatencyMS)
	}
	probedZero := toProviderRecordDTO(ProviderRecord{Ref: "pr_2", Kind: ProviderKindAnthropic, DisplayName: "Fast", State: ProviderRecordActive, ProbeState: ProbeOK, ProbedAt: "2026-12-14T00:00:00Z", ProbeMillis: 0})
	if probedZero.ProbeLatencyMS == nil || *probedZero.ProbeLatencyMS != 0 {
		t.Fatalf("probed 0ms ProbeLatencyMS = %v, want &0", probedZero.ProbeLatencyMS)
	}
}
