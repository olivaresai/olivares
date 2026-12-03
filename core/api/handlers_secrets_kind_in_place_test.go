// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// A secret keeps the kind it was entered with. The kind is the entry's place in the store,
// and no write moves an entry: a write cannot say a kind, a value shaped like the other
// kind changes nothing, and an edit keeps the entry it edits. The only way to the other
// kind is to remove the secret and enter it again, which is another entry under another
// name; the one removed is gone.
func TestSecretKindCannotBeChangedInPlace(t *testing.T) {
	f := newKindFixture(t)
	const agent, agentValue = "env/facturas", "agent-secret-fixture-value-0123456789"
	personal := f.item(f.aliceID, "bank")
	entered := map[string]string{agent: agentValue, personal: vaultValue}
	kinds := map[string]string{agent: kindAgentsUse, personal: kindPeopleRead}
	for name, value := range entered {
		if got := f.put(f.alice, name, value); got.code != http.StatusOK {
			t.Fatalf("enter %s = %d %s", name, got.code, got.raw)
		}
	}
	entries := map[string]string{}
	for name := range entered {
		entries[name] = f.entryID(name).String()
	}
	svc := auth.NewSecretStore(f.h.st, fakeSealer{})
	// unchanged says every entry is the one entered, of the kind it was entered with, and
	// that each kind's refusal still holds: nobody reads the one agents use, and the engine
	// does not open the ones people read.
	unchanged := func(after string) {
		t.Helper()
		listed := kindsOf(t, f.list(f.alice))
		for name, kind := range kinds {
			if listed[name] != kind {
				t.Errorf("after %s, %s is listed as %q, want %s", after, name, listed[name], kind)
			}
			if id := f.entryID(name).String(); id != entries[name] {
				t.Errorf("after %s, %s is entry %s, want the entry that was entered (%s)", after, name, id, entries[name])
			}
		}
		if got := f.reveal(f.alice, agent); got.code != http.StatusForbidden || strings.Contains(got.raw, agentValue) {
			t.Errorf("after %s, reading the secret that agents use = %d %s, want 403 without the value", after, got.code, got.raw)
		}
		for _, name := range []string{personal} {
			if _, err := svc.Resolve(context.Background(), f.tenant, name); !errors.Is(err, auth.ErrBadSecretName) {
				t.Errorf("after %s, the engine opening %s answers %v, want its refusal", after, name, err)
			}
			if got := f.reveal(f.alice, name); got.code != http.StatusOK || got.body["value"] != vaultValue {
				t.Errorf("after %s, alice reading %s = %d %s, want its value", after, name, got.code, got.raw)
			}
		}
	}
	unchanged("entering them")

	// A write cannot say a kind: the kind is no input, in either direction.
	for name, kind := range map[string]string{agent: kindPeopleRead, personal: kindAgentsUse} {
		got := f.h.do("PUT", vaultScopePath, f.alice, map[string]any{"name": name, "value": entered[name], "kind": kind}, tenantHdr(f.tenant))
		if got.code != http.StatusBadRequest {
			t.Errorf("a write that says %s is %s = %d %s, want 400", name, kind, got.code, got.raw)
		}
	}
	unchanged("writes that say a kind")

	// A value shaped like the other kind does not move the entry. A vault item's document
	// entered under env/ is the text of a secret that agents use; a plain value is not a
	// vault item, and the vault refuses it.
	if got := f.put(f.alice, agent, vaultValue); got.code != http.StatusOK || got.body["kind"] != kindAgentsUse {
		t.Errorf("a vault item's document entered as %s = %d %s, want it stored as a secret that agents use", agent, got.code, got.raw)
	}
	for _, name := range []string{personal} {
		if got := f.put(f.alice, name, agentValue); got.code != http.StatusBadRequest {
			t.Errorf("a plain value entered as %s = %d %s, want 400", name, got.code, got.raw)
		}
	}
	// An edit of the description alone keeps the entry and its kind.
	for name := range entered {
		got := f.h.do("PUT", vaultScopePath, f.alice, map[string]any{"name": name, "value": "", "description": "edited"}, tenantHdr(f.tenant))
		if got.code != http.StatusOK || got.body["kind"] != kinds[name] {
			t.Errorf("an edit of the description of %s = %d %s, want 200 and kind %s", name, got.code, got.raw, kinds[name])
		}
	}
	unchanged("values shaped like the other kind and edits")

	// The only way: remove it and enter it again. The new secret is another entry, and the
	// removed one answers as one that never existed.
	if got := f.h.do("DELETE", vaultScopePath, f.alice, map[string]any{"name": personal}, tenantHdr(f.tenant)); got.code != http.StatusNoContent {
		t.Fatalf("remove %s = %d %s", personal, got.code, got.raw)
	}
	const again = "env/bank"
	if got := f.put(f.alice, again, agentValue); got.code != http.StatusOK || got.body["kind"] != kindAgentsUse {
		t.Fatalf("enter it again as %s = %d %s", again, got.code, got.raw)
	}
	if id := f.entryID(again).String(); id == entries[personal] {
		t.Errorf("%s is the entry %s was: a secret entered again must be a new entry", again, personal)
	}
	if got := f.reveal(f.alice, personal); got.code != http.StatusNotFound {
		t.Errorf("reading the removed %s = %d %s, want 404", personal, got.code, got.raw)
	}
	if got := f.reveal(f.alice, again); got.code != http.StatusForbidden || strings.Contains(got.raw, agentValue) {
		t.Errorf("reading %s = %d %s, want 403 without the value", again, got.code, got.raw)
	}
	if listed := kindsOf(t, f.list(f.alice)); listed[again] != kindAgentsUse || listed[personal] != "" {
		t.Errorf("after removing and entering again the list says %v", listed)
	}
}
