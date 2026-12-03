// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The adopted key is the adopter's own provider secret: only the adopter's own account
// runs on it. Nobody else of the tenant, an administrator included, and nobody of another
// tenant may see it, bind a profile to it, be resolved onto it or launch on it, and
// everyone else's default launch answers as it did before the adoption.

type adoptedKey struct {
	m               *Module
	h               *harness
	root, ana       string
	tenant, other   model.TenantID
	record, account string
}

func adoptOnASharedServer(t *testing.T) adoptedKey {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", engineTestKey)
	t.Setenv("ANTHROPIC_BASE_URL", "")
	m, h, _ := engineKeyHarness(t)
	// The tool is installed and signed in nowhere: before the adoption nothing runs it.
	m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, false, nil }
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, false, nil }
	root := h.adminLogin()
	tenant := h.createOrg(root, "owned")
	other := h.createOrg(root, "elsewhere")
	ana := h.userToken(root, tenant, "ana@owned.test", auth.RoleAdmin)
	took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, tenantHdr(tenant))
	if took.code != http.StatusCreated {
		t.Fatalf("adopt = %d %s", took.code, took.raw)
	}
	return adoptedKey{m: m, h: h, root: root, ana: ana, tenant: tenant, other: other,
		record: took.body["provider_record_ref"].(string), account: took.body["account_ref"].(string)}
}

func TestAnotherPersonNeitherSeesNorBindsTheAdoptedKey(t *testing.T) {
	k := adoptOnASharedServer(t)
	hdr := tenantHdr(k.tenant)

	if list := k.h.do("GET", "/v1/m/sessions/providers", k.ana, hdr); list.code != http.StatusOK || strings.Contains(list.raw, k.record) {
		t.Fatalf("another person's provider list = %d %s, want it without the adopted key", list.code, list.raw)
	}
	if one := k.h.do("GET", "/v1/m/sessions/providers/"+k.record, k.ana, hdr); one.code != http.StatusNotFound {
		t.Fatalf("another person reading the adopted key = %d %s, want 404", one.code, one.raw)
	}
	made := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles", k.ana, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": k.record,
	}, hdr)
	if made.code != http.StatusForbidden && made.code != http.StatusNotFound {
		t.Fatalf("another person making a profile on the adopted key = %d %s, want 403 or 404", made.code, made.raw)
	}
	own := k.h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", k.ana, map[string]any{"driver": "claude"}, hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("ana's own account = %d %s", own.code, own.raw)
	}
	anaRef := own.body["account_ref"].(string)
	bound := k.h.doJSON("PATCH", "/v1/m/sessions/provider-profiles/"+anaRef, k.ana, map[string]any{
		"auth_source": AuthSourceManagedInjection, "provider_record_ref": k.record,
	}, hdr)
	if bound.code != http.StatusForbidden && bound.code != http.StatusNotFound {
		t.Fatalf("another person binding her own account to the adopted key = %d %s, want 403 or 404", bound.code, bound.raw)
	}
	if prof, err := k.m.GetProfile(context.Background(), k.tenant, anaRef); err != nil || prof.ProviderRecordRef != "" {
		t.Fatalf("ana's own account = %+v %v, want it on no key", prof, err)
	}
}

func TestNoProfileButTheAdoptersOwnAccountRunsOnTheAdoptedKey(t *testing.T) {
	k := adoptOnASharedServer(t)
	ctx := context.Background()
	// Not the adopter either, not an administrator, not the engine itself: one account only.
	made := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles", k.root, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": k.record,
	}, tenantHdr(k.tenant))
	if made.code != http.StatusForbidden && made.code != http.StatusNotFound {
		t.Fatalf("a second profile on the adopted key = %d %s, want 403 or 404", made.code, made.raw)
	}
	if _, err := k.m.CreateProfile(ctx, k.tenant, CreateProfileInput{
		Driver: "claude", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: k.record,
	}); err == nil {
		t.Fatal("the module bound a second profile to the adopted key")
	}
	// A launch naming the key under any other profile is refused before the key is opened.
	_, _, err := k.m.mintLaunchAuthority(ctx, k.tenant, "run_forged", CreateRunParams{ProviderHome: &ProviderHomeSnapshot{
		ProfileID: "ppf_" + string(model.NewID()), Driver: "claude",
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: k.record,
	}})
	if statusOf(err) != http.StatusForbidden {
		t.Fatalf("a launch on the adopted key under another profile = %v, want 403", err)
	}
}

func TestEveryoneElsesDefaultLaunchIsUnchangedByAnAdoption(t *testing.T) {
	k := adoptOnASharedServer(t)
	hdr := tenantHdr(k.tenant)
	// What ana's default launch answers is what it answered before: nothing runs Claude Code
	// for her (409), never the adopter's account (404), never the adopted key.
	resolve := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", k.ana, map[string]any{"driver": "claude"}, hdr)
	if resolve.code != http.StatusConflict || strings.Contains(resolve.raw, k.record) || strings.Contains(resolve.raw, k.account) {
		t.Fatalf("ana's default resolve = %d %s, want 409 as before the adoption", resolve.code, resolve.raw)
	}
	ready := k.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", k.ana, hdr)
	if ready.code != http.StatusOK || strings.Contains(ready.raw, k.record) || strings.Contains(ready.raw, "server environment") {
		t.Fatalf("ana's readiness = %d %s, want it naming no adopted key", ready.code, ready.raw)
	}
	// The adopter's own default launch is their adopted account.
	mine := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", k.root, map[string]any{"driver": "claude"}, hdr)
	if mine.code != http.StatusOK || !strings.Contains(mine.raw, k.account) {
		t.Fatalf("the adopter's default resolve = %d %s, want the adopted account", mine.code, mine.raw)
	}
	prof, err := k.m.GetProfile(context.Background(), k.tenant, k.account)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := k.m.snapshotForLaunch(k.tenant, prof, k.m.ExecutionEnvironmentRef())
	if err != nil || snap.AuthSource != AuthSourceManagedInjection || snap.ProviderRecordRef != k.record {
		t.Fatalf("the adopter's launch snapshot = %+v %v, want the adopted key", snap, err)
	}
}

func TestAnotherTenantSeesNoAdoptedKey(t *testing.T) {
	k := adoptOnASharedServer(t)
	list := k.h.do("GET", "/v1/m/sessions/providers", k.root, tenantHdr(k.other))
	if list.code != http.StatusOK || strings.Contains(list.raw, k.record) {
		t.Fatalf("the other tenant's provider list = %d %s, want no adopted key", list.code, list.raw)
	}
	if one := k.h.do("GET", "/v1/m/sessions/providers/"+k.record, k.root, tenantHdr(k.other)); one.code != http.StatusNotFound {
		t.Fatalf("the adopted key read from another tenant = %d %s, want 404", one.code, one.raw)
	}
	if _, err := k.m.GetProviderRecord(context.Background(), k.other, k.record); err == nil {
		t.Fatal("the adopted key is a record of another tenant")
	}
}
