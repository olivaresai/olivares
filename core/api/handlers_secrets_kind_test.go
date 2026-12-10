// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A secret is of one of two kinds: one that people read, kept in a vault, or one that
// their agents use and nobody reads. These are the two words every answer about a secret
// carries.
const (
	kindPeopleRead = "people_read"
	kindAgentsUse  = "agents_use"
)

// kindFixture is a vaultFixture of two administrators, alice and bob. An item of a shared vault
// is the licensed build's (handlers_vault_shared_enterprise_test.go says its kind).
type kindFixture struct {
	vaultFixture
}

func newKindFixture(t *testing.T) kindFixture {
	t.Helper()
	h := newHarnessOpts(t, func(o *api.Options) {
		o.SecretStore = auth.NewSecretStore(o.Store, fakeSealer{})
	})
	root := h.adminLogin()
	tenant := h.createOrg(root, "kind-co")
	alice := h.mkMember(root, "alice@kind.io", "fixturepass1", auth.RoleAdmin, tenant)
	bob := h.mkMember(root, "bob@kind.io", "fixturepass1", auth.RoleAdmin, tenant)
	f := kindFixture{vaultFixture: vaultFixture{
		h: h, root: root, tenant: tenant, alice: alice, bob: bob,
		aliceID: h.principalOf(alice).UserID, bobID: h.principalOf(bob).UserID,
	}}
	return f
}

// kindsOf maps a list answer to name -> kind; a row with no kind maps to "".
func kindsOf(t *testing.T, r resp) map[string]string {
	t.Helper()
	if r.code != http.StatusOK {
		t.Fatalf("list = %d %s", r.code, r.raw)
	}
	out := map[string]string{}
	rows, _ := r.body["secrets"].([]any)
	for _, row := range rows {
		m := row.(map[string]any)
		kind, _ := m["kind"].(string)
		out[m["name"].(string)] = kind
	}
	return out
}

// Every answer that names a secret says which of the two kinds it is: a vault item, a
// person's own or a shared vault's, is one that people read; every other name is one that
// agents use and nobody reads. The kind follows the name's place in the store: it is in the
// list and in the answer to a write, in the organization's store and in the deployment's.
func TestSecretListSaysItsKind(t *testing.T) {
	f := newKindFixture(t)
	want := map[string]string{
		"env/facturas":            kindAgentsUse,
		"mcp/github":              kindAgentsUse,
		"credential/prod-db":      kindAgentsUse,
		f.item(f.aliceID, "bank"): kindPeopleRead,
	}
	for name, kind := range want {
		value := "agent-" + vaultText + "-0123456789"
		if kind == kindPeopleRead {
			value = vaultValue
		}
		got := f.put(f.alice, name, value)
		if got.code != http.StatusOK {
			t.Fatalf("enter %s = %d %s", name, got.code, got.raw)
		}
		if got.body["kind"] != kind {
			t.Errorf("the answer to entering %s says kind %v, want %s", name, got.body["kind"], kind)
		}
		if strings.Contains(got.raw, vaultText) {
			t.Errorf("the answer to entering %s carries its value: %s", name, got.raw)
		}
	}

	list := f.list(f.alice)
	if got := kindsOf(t, list); !maps.Equal(got, want) {
		t.Errorf("the organization's list says %v, want %v", got, want)
	}
	if strings.Contains(list.raw, vaultText) {
		t.Errorf("the list carries a value: %s", list.raw)
	}

	// The kind the list says is the kind the store keeps: the engine cannot open an entry
	// that people read, and it opens one that agents use.
	svc := auth.NewSecretStore(f.h.st, fakeSealer{})
	for name, kind := range want {
		_, err := svc.Resolve(context.Background(), f.tenant, name)
		if refused := errors.Is(err, auth.ErrBadSecretName); refused != (kind == kindPeopleRead) || (!refused && err != nil) {
			t.Errorf("%s is listed as %s and the engine opening it answers %v", name, kind, err)
		}
	}

	// The deployment's store keeps only secrets that agents use: a name there that begins
	// with vault/ is an operator's own reference, not a person's vault. Pre-existing legacy
	// vault/<id>/... rows stay readable and are still listed as agents_use.
	actor := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true}
	for _, name := range []string{"vault/token", "source/git/token"} {
		if _, err := svc.Put(context.Background(), actor, auth.GlobalSecretScope, name, "global-"+vaultText+"-0123456789", ""); err != nil {
			t.Fatalf("seed the deployment's %s: %v", name, err)
		}
	}
	legacyName := f.item(f.aliceID, "lookalike")
	sealedLegacy, err := fakeSealer{}.Seal(context.Background(), auth.GlobalSecretScope, []byte("global-"+vaultText+"-0123456789"))
	if err != nil {
		t.Fatalf("seal legacy deployment secret: %v", err)
	}
	if err := f.h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		_, cerr := as.Secrets().Create(context.Background(), model.SecretEntry{
			Scope: auth.GlobalSecretScope, Name: legacyName, Hint: "legacy-hint", ValueSealed: sealedLegacy,
		})
		return cerr
	}); err != nil {
		t.Fatalf("seed legacy deployment %s: %v", legacyName, err)
	}
	f.h.elevate(f.root)
	global := f.h.do("GET", "/v1/console/secrets", f.root, nil, nil)
	kinds := kindsOf(t, global)
	if len(kinds) != 3 {
		t.Fatalf("the deployment's list = %s, want its three secrets", global.raw)
	}
	for name, kind := range kinds {
		if kind != kindAgentsUse {
			t.Errorf("the deployment's list says %s is %q, want %s", name, kind, kindAgentsUse)
		}
	}
}

// The answer that reads a vault item back says the kind of what it read, as the list does:
// an item of a person's own vault is a secret that people read, and the answer carries no
// other kind.
func TestRevealSaysTheKindOfWhatItReads(t *testing.T) {
	f := newKindFixture(t)
	for _, name := range []string{f.item(f.aliceID, "bank")} {
		if got := f.put(f.alice, name, vaultValue); got.code != http.StatusOK {
			t.Fatalf("enter %s = %d %s", name, got.code, got.raw)
		}
		got := f.reveal(f.alice, name)
		if got.code != http.StatusOK || got.body["value"] != vaultValue {
			t.Fatalf("reveal %s = %d %s", name, got.code, got.raw)
		}
		if got.body["kind"] != kindPeopleRead {
			t.Errorf("the answer to revealing %s says kind %v, want %s", name, got.body["kind"], kindPeopleRead)
		}
	}
}

func TestGlobalSecretStoreRejectsReservedVaultPrefix(t *testing.T) {
	f := newKindFixture(t)
	f.h.elevate(f.root)

	reserved := f.item(f.aliceID, "lookalike")
	refused := f.h.do("PUT", "/v1/console/secrets", f.root, map[string]any{
		"name":  reserved,
		"value": "global-secret-value-0123456789",
	}, nil)
	if refused.code != http.StatusBadRequest {
		t.Fatalf("PUT global %s = %d %s, want 400", reserved, refused.code, refused.raw)
	}

	padded := f.h.do("PUT", "/v1/console/secrets", f.root, map[string]any{
		"name":  "  " + reserved + "  ",
		"value": "global-secret-value-0123456789",
	}, nil)
	if padded.code != http.StatusBadRequest {
		t.Fatalf("PUT global padded %s = %d %s, want 400", reserved, padded.code, padded.raw)
	}

	// Short operator references like store:vault/token remain valid in the global store.
	allowed := f.h.do("PUT", "/v1/console/secrets", f.root, map[string]any{
		"name":  "vault/token",
		"value": "global-secret-value-0123456789",
	}, nil)
	if allowed.code != http.StatusOK {
		t.Fatalf("PUT global vault/token = %d %s, want 200", allowed.code, allowed.raw)
	}

	// Pre-existing legacy vault/<id>/... rows stay listable and deletable via API, while PUT update is refused.
	legacy := f.item(f.aliceID, "legacy")
	sealed, err := fakeSealer{}.Seal(context.Background(), auth.GlobalSecretScope, []byte("legacy-global-value-0123456789"))
	if err != nil {
		t.Fatalf("seal legacy: %v", err)
	}
	if err := f.h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		_, cerr := as.Secrets().Create(context.Background(), model.SecretEntry{
			Scope: auth.GlobalSecretScope, Name: legacy, Hint: "legacy-hint", ValueSealed: sealed,
		})
		return cerr
	}); err != nil {
		t.Fatalf("seed legacy: %v", err)
	}
	if upd := f.h.do("PUT", "/v1/console/secrets", f.root, map[string]any{
		"name":  legacy,
		"value": "updated-global-value-0123456789",
	}, nil); upd.code != http.StatusBadRequest {
		t.Fatalf("PUT update legacy %s = %d %s, want 400", legacy, upd.code, upd.raw)
	}
	if del := f.h.do("DELETE", "/v1/console/secrets", f.root, map[string]any{"name": legacy}, nil); del.code != http.StatusNoContent {
		t.Fatalf("DELETE legacy %s = %d %s, want 204", legacy, del.code, del.raw)
	}
}
