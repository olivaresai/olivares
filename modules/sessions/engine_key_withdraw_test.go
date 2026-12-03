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

// An adopted key can always be withdrawn: a provider administrator revokes it (and gains
// nothing else: no read, no bind, no launch), and its owner undoes their own adoption.
// Revoking destroys the sealed value.

type editorAdoption struct {
	m          *Module
	h          *harness
	vault      *fakeVault
	root, ana  string
	anaID      model.ID
	tenant     model.TenantID
	people     *int
	record     string
	accountRef string
}

// adoptAsTheOnlyEditor: ana, an editor, is the only person when she adopts; a second
// person exists afterwards.
func adoptAsTheOnlyEditor(t *testing.T) editorAdoption {
	t.Helper()
	m, h, vault, root, tenant := adoptionHarness(t)
	ana := h.userToken(root, tenant, "ana@withdraw.test", auth.RoleEditor)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", ana)
	people := 1
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return people, false, nil }
	took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", ana, tenantHdr(tenant))
	if took.code != http.StatusCreated {
		t.Fatalf("adopt = %d %s", took.code, took.raw)
	}
	people = 2
	return editorAdoption{m: m, h: h, vault: vault, root: root, ana: ana, anaID: model.ID(took.body["owner_id"].(string)),
		tenant: tenant, people: &people, record: took.body["provider_record_ref"].(string), accountRef: took.body["account_ref"].(string)}
}

func TestAProviderAdminRevokesAnAdoptedKeyAndGainsNothingElse(t *testing.T) {
	a := adoptAsTheOnlyEditor(t)
	ctx := context.Background()
	hdr := tenantHdr(a.tenant)

	// Before and after the revoke the administrator neither reads nor binds it.
	assertNoUse := func(when string) {
		t.Helper()
		if one := a.h.do("GET", "/v1/m/sessions/providers/"+a.record, a.root, hdr); one.code != http.StatusNotFound {
			t.Fatalf("%s: the administrator reads the adopted key = %d %s, want 404", when, one.code, one.raw)
		}
		if list := a.h.do("GET", "/v1/m/sessions/providers", a.root, hdr); strings.Contains(list.raw, a.record) {
			t.Fatalf("%s: the administrator lists the adopted key: %s", when, list.raw)
		}
		made := a.h.doJSON("POST", "/v1/m/sessions/provider-profiles", a.root, map[string]any{
			"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": a.record,
		}, hdr)
		if made.code != http.StatusForbidden && made.code != http.StatusNotFound {
			t.Fatalf("%s: the administrator binds the adopted key = %d %s, want 403 or 404", when, made.code, made.raw)
		}
		_, _, err := a.m.mintLaunchAuthority(ctx, a.tenant, "run_forged", CreateRunParams{ProviderHome: &ProviderHomeSnapshot{
			ProfileID: "ppf_" + string(model.NewID()), Driver: "claude",
			AuthSource: AuthSourceManagedInjection, ProviderRecordRef: a.record,
		}})
		if err == nil {
			t.Fatalf("%s: a launch on the adopted key under another profile was minted", when)
		}
	}
	assertNoUse("before the revoke")

	revoked := a.h.do("POST", "/v1/m/sessions/providers/"+a.record+"/revoke", a.root, hdr)
	if revoked.code != http.StatusOK {
		t.Fatalf("the administrator revokes the adopted key = %d %s, want 200", revoked.code, revoked.raw)
	}
	rec, err := a.m.GetProviderRecord(ctx, a.tenant, a.record)
	if err != nil || rec.State != ProviderRecordRevoked {
		t.Fatalf("record after the revoke = %+v %v, want revoked", rec, err)
	}
	if n := a.vault.count(); n != 0 {
		t.Fatalf("sealed values after the revoke = %d, want none", n)
	}
	if _, _, err := a.m.mintFromProviderRecord(ctx, a.tenant, "claude", a.record); err == nil {
		t.Fatal("the adopter's account still mints on a revoked key")
	}
	assertNoUse("after the revoke")
}

func TestTheOwnerUndoesTheirAdoption(t *testing.T) {
	a := adoptAsTheOnlyEditor(t)
	*a.people = 1
	ctx := context.Background()
	hdr := tenantHdr(a.tenant)

	// Nobody else undoes it for her: the route answers each caller about their own.
	if other := a.h.do("POST", "/v1/m/sessions/engine-keys/claude/release", a.root, hdr); other.code != http.StatusNotFound {
		t.Fatalf("another person's undo = %d %s, want 404", other.code, other.raw)
	}
	if rec, err := a.m.GetProviderRecord(ctx, a.tenant, a.record); err != nil || rec.State != ProviderRecordActive {
		t.Fatalf("record after another person's undo = %+v %v, want it active", rec, err)
	}

	undo := a.h.do("POST", "/v1/m/sessions/engine-keys/claude/release", a.ana, hdr)
	if undo.code != http.StatusOK || undo.body["auth_source"] != AuthSourceAccountHome || undo.body["provider_record_ref"] != nil {
		t.Fatalf("undo = %d %s, want the own account back on its own login", undo.code, undo.raw)
	}
	rec, err := a.m.GetProviderRecord(ctx, a.tenant, a.record)
	if err != nil || rec.State != ProviderRecordRevoked {
		t.Fatalf("record after the undo = %+v %v, want revoked", rec, err)
	}
	if n := a.vault.count(); n != 0 {
		t.Fatalf("sealed values after the undo = %d, want none", n)
	}
	if got := acctAuditsOf(t, a.m, a.tenant, "sessions.engine_key.released"); len(got) != 1 ||
		got[0].meta["provider_ref"] != a.record || got[0].meta["account_ref"] != a.accountRef {
		t.Fatalf("release audits = %+v, want one naming the record and the account", got)
	}
	if ledgerHolds(t, a.m, a.tenant, engineTestKey) {
		t.Fatal("the audit ledger carries the key")
	}
	// Undone: the key is offered again, and there is nothing left to undo.
	offer := a.h.do("GET", "/v1/m/sessions/engine-keys", a.ana, hdr)
	if items, _ := offer.body["items"].([]any); offer.code != http.StatusOK || len(items) != 1 {
		t.Fatalf("offer after the undo = %d %s, want the key offered again", offer.code, offer.raw)
	}
	if again := a.h.do("POST", "/v1/m/sessions/engine-keys/claude/release", a.ana, hdr); again.code != http.StatusNotFound {
		t.Fatalf("a second undo = %d %s, want 404", again.code, again.raw)
	}
}
