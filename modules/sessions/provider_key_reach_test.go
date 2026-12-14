// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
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

// reachEnforcingProbe models the real providerDialRule for a local loopback model server:
// it serves models only when the caller's ProviderReach allows internal addresses, and
// refuses with the public-only dial error otherwise.
type reachEnforcingProbe struct {
	mu      sync.Mutex
	models  []string
	reaches []ProviderReach
}

func (p *reachEnforcingProbe) Probe(_ context.Context, req ProviderProbeRequest) (ProviderProbeResult, error) {
	p.mu.Lock()
	p.reaches = append(p.reaches, req.Reach)
	models := slices.Clone(p.models)
	p.mu.Unlock()
	if !req.Reach.Internal {
		return ProviderProbeResult{}, errors.New("a person's own provider record may connect to public addresses only")
	}
	return ProviderProbeResult{Models: models}, nil
}

func (p *reachEnforcingProbe) lastReach() (ProviderReach, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.reaches) == 0 {
		return ProviderReach{}, 0
	}
	return p.reaches[len(p.reaches)-1], len(p.reaches)
}

func (p *reachEnforcingProbe) reset() {
	p.mu.Lock()
	p.reaches = nil
	p.mu.Unlock()
}

// In Community Edition there are no organization keys, so a tenant provider administrator
// registers a local openai_compatible model server as their own record (OwnerRef != "").
// Launching OpenCode on that record must pass providerReachFor (Owned: true, Internal: true)
// to the launch probe so live models are read even when the record has not been tested yet.
// A non-administrator's personal local record, or a caller whose admission denies
// sessions:provider:admin, must stay restricted to public addresses (Internal: false) and
// remain refused.
func TestOpenCodeLaunchProbeReachForAdminOwnLocalServer(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	baseURL := srv.URL + "/v1"

	probe := &reachEnforcingProbe{models: []string{"double-large", "double-medium"}}
	m, _, tenant, _ := newRuntimeHarness(t,
		WithProviderDriver(NewOpenCodeDriver()),
		WithProviderSecretVault(newFakeVault()),
		WithProviderProbe(probe),
	)
	m.UseExecutionEnvironmentRef(testEnvRef)

	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	nonAdmin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	adminAuthz := grants{perms: []auth.Permission{permProviderAdmin}}
	memberAuthz := grants{perms: []auth.Permission{permProviderWrite, permProviderRead}}

	newOwnOpenCodeProfile := func(owner auth.Principal, name string) string {
		t.Helper()
		rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
			Kind:        ProviderKindOpenAICompatible,
			DisplayName: name,
			APIKey:      testProviderKey,
			BaseURL:     baseURL,
			Actor:       owner,
			ownerPerson: owner.UserID.String(),
		})
		// Deliberately untested: rec.Models is empty, so launch depends on the live probe.
		prof, err := m.CreateProfile(ctx, tenant, CreateProfileInput{
			Driver:            providerDriverOpenCode,
			ConfigHome:        t.TempDir(),
			UserHome:          t.TempDir(),
			AuthSource:        AuthSourceManagedInjection,
			ProviderRecordRef: rec.Ref,
			WorkGrantActor:    owner,
		})
		if err != nil {
			t.Fatalf("CreateProfile(%s): %v", name, err)
		}
		return prof.Ref
	}

	adminProfile := newOwnOpenCodeProfile(admin, "Gate double (OpenAI)")
	memberProfile := newOwnOpenCodeProfile(nonAdmin, "Member local server")

	launch := func(profileRef string, owner auth.Principal, asks callerAsks) (Credential, error) {
		p := CreateRunParams{
			ProviderProfileRef: profileRef,
			Actor:              owner.Actor(),
			ActorKind:          owner.ActorKind(),
			asks:               asks,
		}
		if err := m.resolveLaunchProfileInto(ctx, tenant, &p); err != nil {
			t.Fatalf("resolveLaunchProfileInto: %v", err)
		}
		cred, _, err := m.mintLaunchAuthority(ctx, tenant, "run_reach_test", p)
		return cred, err
	}

	t.Run("admin own openai_compatible local server launches via callerQuestions", func(t *testing.T) {
		probe.reset()
		m.WorkAuthorizer = adminAuthz
		asks := m.callerQuestions(ctx, api.ModuleContext{Tenant: tenant, Principal: admin})
		cred, err := launch(adminProfile, admin, asks)
		if err != nil {
			t.Fatalf("admin launch = %v, want nil", err)
		}
		if !slices.Equal(cred.localModels, []string{"double-large", "double-medium"}) {
			t.Fatalf("localModels = %v, want [double-large double-medium]", cred.localModels)
		}
		got, calls := probe.lastReach()
		if calls != 1 || got != (ProviderReach{Owned: true, Internal: true}) {
			t.Fatalf("probe calls=%d reach=%+v, want 1 call with {Owned:true Internal:true}", calls, got)
		}
	})

	t.Run("admin own openai_compatible local server launches via principalAsks", func(t *testing.T) {
		probe.reset()
		m.WorkAuthorizer = adminAuthz
		asks := m.principalAsks(ctx, tenant, admin)
		cred, err := launch(adminProfile, admin, asks)
		if err != nil {
			t.Fatalf("admin principalAsks launch = %v, want nil", err)
		}
		if !slices.Equal(cred.localModels, []string{"double-large", "double-medium"}) {
			t.Fatalf("localModels = %v, want [double-large double-medium]", cred.localModels)
		}
		got, calls := probe.lastReach()
		if calls != 1 || got != (ProviderReach{Owned: true, Internal: true}) {
			t.Fatalf("probe calls=%d reach=%+v, want 1 call with {Owned:true Internal:true}", calls, got)
		}
	})

	t.Run("non-admin own openai_compatible local server stays public-only and is refused", func(t *testing.T) {
		probe.reset()
		m.WorkAuthorizer = memberAuthz
		asks := m.callerQuestions(ctx, api.ModuleContext{Tenant: tenant, Principal: nonAdmin})
		_, err := launch(memberProfile, nonAdmin, asks)
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, "lists no model") {
			t.Fatalf("non-admin launch = %v, want 409 lists no model", err)
		}
		got, calls := probe.lastReach()
		if calls != 1 || got != (ProviderReach{Owned: true, Internal: false}) {
			t.Fatalf("probe calls=%d reach=%+v, want 1 call with {Owned:true Internal:false}", calls, got)
		}
	})

	t.Run("admission denying provider admin keeps public-only reach", func(t *testing.T) {
		probe.reset()
		m.WorkAuthorizer = adminAuthz
		asks := m.callerQuestions(ctx, api.ModuleContext{
			Tenant:    tenant,
			Principal: admin,
			Admission: func(context.Context, auth.Request) bool { return false },
		})
		_, err := launch(adminProfile, admin, asks)
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, "lists no model") {
			t.Fatalf("admission-denied launch = %v, want 409 lists no model", err)
		}
		got, calls := probe.lastReach()
		if calls != 1 || got != (ProviderReach{Owned: true, Internal: false}) {
			t.Fatalf("probe calls=%d reach=%+v, want 1 call with {Owned:true Internal:false}", calls, got)
		}
	})
}

// Same reach invariant for Ollama launches (localModelAnswers): a tenant provider
// administrator's own Ollama record probes internal addresses, while a non-administrator's
// own Ollama record stays public-only.
func TestOllamaLaunchProbeReachForAdminOwnLocalServer(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)

	probe := &reachEnforcingProbe{models: []string{"qwen3:8b"}}
	m, _, tenant, _ := newRuntimeHarness(t,
		WithProviderDriver(NewOpenCodeDriver()),
		WithProviderSecretVault(newFakeVault()),
		WithProviderProbe(probe),
	)
	m.UseExecutionEnvironmentRef(testEnvRef)

	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	nonAdmin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	adminAuthz := grants{perms: []auth.Permission{permProviderAdmin}}
	memberAuthz := grants{perms: []auth.Permission{permProviderWrite, permProviderRead}}

	newOwnOllamaProfile := func(owner auth.Principal, name string) string {
		t.Helper()
		rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
			Kind:        ProviderKindOllama,
			DisplayName: name,
			BaseURL:     srv.URL,
			Actor:       owner,
			ownerPerson: owner.UserID.String(),
		})
		prof, err := m.CreateProfile(ctx, tenant, CreateProfileInput{
			Driver:            providerDriverOpenCode,
			ConfigHome:        t.TempDir(),
			UserHome:          t.TempDir(),
			AuthSource:        AuthSourceManagedInjection,
			ProviderRecordRef: rec.Ref,
			WorkGrantActor:    owner,
		})
		if err != nil {
			t.Fatalf("CreateProfile(%s): %v", name, err)
		}
		return prof.Ref
	}

	adminProfile := newOwnOllamaProfile(admin, "Admin Ollama")
	memberProfile := newOwnOllamaProfile(nonAdmin, "Member Ollama")

	t.Run("admin own Ollama launches cleanly", func(t *testing.T) {
		probe.reset()
		m.WorkAuthorizer = adminAuthz
		p := CreateRunParams{
			ProviderProfileRef: adminProfile,
			Actor:              admin.Actor(),
			ActorKind:          admin.ActorKind(),
			asks:               m.callerQuestions(ctx, api.ModuleContext{Tenant: tenant, Principal: admin}),
		}
		if err := m.resolveLaunchProfileInto(ctx, tenant, &p); err != nil {
			t.Fatalf("resolveLaunchProfileInto: %v", err)
		}
		cred, _, err := m.mintLaunchAuthority(ctx, tenant, "run_ollama_admin", p)
		if err != nil {
			t.Fatalf("admin Ollama launch = %v, want nil", err)
		}
		if !slices.Equal(cred.localModels, []string{"qwen3:8b"}) {
			t.Fatalf("localModels = %v, want [qwen3:8b]", cred.localModels)
		}
		got, calls := probe.lastReach()
		if calls != 1 || got != (ProviderReach{Owned: true, Internal: true}) {
			t.Fatalf("probe calls=%d reach=%+v, want 1 call with {Owned:true Internal:true}", calls, got)
		}
	})

	t.Run("non-admin own Ollama stays public-only and is refused", func(t *testing.T) {
		probe.reset()
		m.WorkAuthorizer = memberAuthz
		p := CreateRunParams{
			ProviderProfileRef: memberProfile,
			Actor:              nonAdmin.Actor(),
			ActorKind:          nonAdmin.ActorKind(),
			asks:               m.callerQuestions(ctx, api.ModuleContext{Tenant: tenant, Principal: nonAdmin}),
		}
		if err := m.resolveLaunchProfileInto(ctx, tenant, &p); err != nil {
			t.Fatalf("resolveLaunchProfileInto: %v", err)
		}
		_, _, err := m.mintLaunchAuthority(ctx, tenant, "run_ollama_member", p)
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, "lists no model") {
			t.Fatalf("non-admin Ollama launch = %v, want 409 lists no model", err)
		}
		got, calls := probe.lastReach()
		if calls != 1 || got != (ProviderReach{Owned: true, Internal: false}) {
			t.Fatalf("probe calls=%d reach=%+v, want 1 call with {Owned:true Internal:false}", calls, got)
		}
	})
}

// Profile model catalog reads (used by the model picker) follow the same providerReachFor
// rule: a tenant provider administrator's own local model server lists its models, while a
// non-administrator's own local model server stays public-only.
func TestProfileModelCatalogReachForAdminOwnLocalServer(t *testing.T) {
	ctx := context.Background()
	probe := &reachEnforcingProbe{models: []string{"double-large"}}
	m, _, tenant, _ := newRuntimeHarness(t,
		WithProviderDriver(NewOpenCodeDriver()),
		WithProviderSecretVault(newFakeVault()),
		WithProviderProbe(probe),
	)
	m.UseExecutionEnvironmentRef(testEnvRef)

	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	nonAdmin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}

	makeProfile := func(owner auth.Principal, name string) string {
		t.Helper()
		rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
			Kind:        ProviderKindOpenAICompatible,
			DisplayName: name,
			APIKey:      testProviderKey,
			BaseURL:     "http://127.0.0.1:18080/v1",
			Actor:       owner,
			ownerPerson: owner.UserID.String(),
		})
		prof, err := m.CreateProfile(ctx, tenant, CreateProfileInput{
			Driver:            providerDriverOpenCode,
			ConfigHome:        t.TempDir(),
			UserHome:          t.TempDir(),
			AuthSource:        AuthSourceManagedInjection,
			ProviderRecordRef: rec.Ref,
			WorkGrantActor:    owner,
		})
		if err != nil {
			t.Fatalf("CreateProfile(%s): %v", name, err)
		}
		return prof.Ref
	}

	adminProfile := makeProfile(admin, "Admin local catalog")
	memberProfile := makeProfile(nonAdmin, "Member local catalog")

	m.WorkAuthorizer = grants{perms: []auth.Permission{permProviderAdmin}}
	adminMC := api.ModuleContext{Tenant: tenant, Principal: admin}
	cat, err := m.profileModelCatalogWithReach(ctx, tenant, adminProfile, true, func(askCtx context.Context, rec ProviderRecord) ProviderReach {
		return m.providerReachFor(askCtx, adminMC, rec)
	})
	if err != nil || cat.State != "fresh" || len(cat.Models) != 1 || cat.Models[0].ID != "double-large" {
		t.Fatalf("admin catalog = (%+v, %v), want fresh with [double-large]", cat, err)
	}
	if got, calls := probe.lastReach(); calls != 1 || got != (ProviderReach{Owned: true, Internal: true}) {
		t.Fatalf("admin catalog probe calls=%d reach=%+v, want 1 call with {Owned:true Internal:true}", calls, got)
	}

	probe.reset()
	m.WorkAuthorizer = grants{perms: []auth.Permission{permProviderWrite, permProviderRead}}
	memberMC := api.ModuleContext{Tenant: tenant, Principal: nonAdmin}
	cat, err = m.profileModelCatalogWithReach(ctx, tenant, memberProfile, true, func(askCtx context.Context, rec ProviderRecord) ProviderReach {
		return m.providerReachFor(askCtx, memberMC, rec)
	})
	if err != nil || cat.State != "failed" || len(cat.Models) != 0 {
		t.Fatalf("member catalog = (%+v, %v), want failed with no models", cat, err)
	}
	if got, calls := probe.lastReach(); calls != 1 || got != (ProviderReach{Owned: true, Internal: false}) {
		t.Fatalf("member catalog probe calls=%d reach=%+v, want 1 call with {Owned:true Internal:false}", calls, got)
	}
}
