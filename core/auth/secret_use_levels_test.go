// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// tenantUseEntries reads one organization's own record.
func tenantUseEntries(t *testing.T, st store.Store, tenant model.TenantID, action string) []useEntry {
	t.Helper()
	var entries []useEntry
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(t.Context(), 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action == action {
				entries = append(entries, useEntry{e, meta})
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return entries
}

func useMeta(t *testing.T, e useEntry) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(e.canonical), &m); err != nil {
		t.Fatalf("entry details are not JSON: %v", err)
	}
	return m
}

// A tenant's secret, used in one of its sessions, is in that organization's own record
// (where its people and the usage view read), with the person, the session and the grant
// it came through; its last use names the same person and session.
func TestATenantSecretUseIsInItsOrganizationsRecord(t *testing.T) {
	st := testStore(t)
	tenant := provisionTenant(t, st, "secret-use-org")
	s := recordingSecretStore(st, secretTestSealer{})
	p := adminActor()
	if _, err := s.Put(t.Context(), p, tenant, "env/deploy", useCanary, ""); err != nil {
		t.Fatal(err)
	}
	use := auth.SecretUse{Kind: auth.SecretUseSession, Person: p.UserID, Session: "run-7", Grant: "grant-42"}
	value, err := s.ResolveFor(t.Context(), tenant, "env/deploy", use)
	if err != nil || string(value) != useCanary {
		t.Fatalf("use = %v", err)
	}
	entries := tenantUseEntries(t, st, tenant, "secret.use")
	if len(entries) != 1 {
		t.Fatalf("the organization's record holds %d uses, want one", len(entries))
	}
	m := useMeta(t, entries[0])
	if entries[0].event.Actor != p.Actor() || m["secret"] != "env/deploy" || m["session"] != "run-7" ||
		m["grant"] != "grant-42" || m["kind"] != "session" || m["organization"] != tenant.String() {
		t.Errorf("entry = %s by %s", entries[0].canonical, entries[0].event.Actor)
	}
	if _, has := m["department"]; has {
		t.Error("an entry names a department no use gave")
	}
	assertNoUseValue(t, entries[0].canonical)
	if n := len(useEntries(t, st, "secret.use")); n != 0 {
		t.Errorf("a tenant's use is also in the deployment's record: %d", n)
	}
	view, _, err := s.Get(t.Context(), tenant, "env/deploy")
	if err != nil {
		t.Fatal(err)
	}
	if view.LastUsedAt.IsZero() || view.UsedBy != auth.SecretUsedByEngine || view.LastUsedByPerson != p.UserID || view.LastUsedInSession != "run-7" {
		t.Errorf("last use = %+v", view)
	}
}

// Olivares AI Business passes the person's department; the entry carries it, and the
// consumer that used the secret.
func TestAUseNamesItsDepartmentWhereOneIsGiven(t *testing.T) {
	st, s, p := useFixture(t)
	use := auth.SecretUse{Kind: auth.SecretUseConnection, Person: p.UserID, Session: "run-9", Grant: "grant-1",
		Department: "dept-finance", Via: "billing-db"}
	if _, err := s.ResolveFor(t.Context(), auth.GlobalSecretScope, "env/record-test", use); err != nil {
		t.Fatal(err)
	}
	entries := useEntries(t, st, "secret.use")
	if len(entries) != 1 {
		t.Fatalf("%d entries", len(entries))
	}
	m := useMeta(t, entries[0])
	if m["department"] != "dept-finance" || m["via"] != "billing-db" || m["grant"] != "grant-1" || m["kind"] != "connection" {
		t.Errorf("entry = %s", entries[0].canonical)
	}
}

// A launch that names a secret no grant covers its person for is refused by the launch
// (it knows the grants) and recorded by the store: who, which secret, which session,
// why. Nothing is opened and the last use does not move. A name nobody registered is
// not written: it may be a mistyped value.
func TestAUseRefusedForNoGrantIsRecorded(t *testing.T) {
	st, s, p := useFixture(t)
	use := auth.SecretUse{Kind: auth.SecretUseSession, Person: p.UserID, Session: "run-ungranted"}
	for i := 0; i < 2; i++ {
		if err := s.RefuseUse(t.Context(), auth.GlobalSecretScope, "env/record-test", use, auth.SecretRefusedNoGrant); err != nil {
			t.Fatal(err)
		}
	}
	entries := useEntries(t, st, "secret.use.refused")
	if len(entries) != 1 {
		t.Fatalf("the refusal was recorded %d times, want once", len(entries))
	}
	m := useMeta(t, entries[0])
	if entries[0].event.Actor != p.Actor() || entries[0].event.TargetID.IsZero() || m["secret"] != "env/record-test" ||
		m["session"] != "run-ungranted" || m["reason"] != "no grant" {
		t.Errorf("refusal = %s by %s", entries[0].canonical, entries[0].event.Actor)
	}
	assertNoUseValue(t, entries[0].canonical)
	if n := len(useEntries(t, st, "secret.use")); n != 0 {
		t.Errorf("a refused use wrote %d use entries", n)
	}
	if view, _, err := s.Get(t.Context(), auth.GlobalSecretScope, "env/record-test"); err != nil || !view.LastUsedAt.IsZero() {
		t.Errorf("a refused use moved the last use: %+v %v", view, err)
	}
	const unregistered = "sk-live-0f9e8d7c6b5a"
	if err := s.RefuseUse(t.Context(), auth.GlobalSecretScope, unregistered, use, auth.SecretRefusedNoGrant); err != nil {
		t.Fatal(err)
	}
	refusals := useEntries(t, st, "secret.use.refused")
	if len(refusals) != 2 || strings.Contains(refusals[1].canonical, unregistered) || !refusals[1].event.TargetID.IsZero() {
		t.Errorf("a name nobody registered reached the record: %v", refusals)
	}
}

// Outside a session the engine's use is recorded once per engine start: a second use
// writes nothing, a restarted engine (a new store over the same database) writes again.
// A secret deleted and made again under its name is a new secret: its use is recorded.
func TestTheEngineUseIsRecordedOncePerStart(t *testing.T) {
	st, s, p := useFixture(t)
	for i := 0; i < 2; i++ {
		if _, err := s.Resolve(t.Context(), auth.GlobalSecretScope, "env/record-test"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(useEntries(t, st, "secret.use")); n != 1 {
		t.Fatalf("two engine uses wrote %d entries, want one", n)
	}
	restarted := recordingSecretStore(st, secretTestSealer{})
	if _, err := restarted.Resolve(t.Context(), auth.GlobalSecretScope, "env/record-test"); err != nil {
		t.Fatal(err)
	}
	if n := len(useEntries(t, st, "secret.use")); n != 2 {
		t.Fatalf("the first use after a start wrote %d entries in all, want two", n)
	}
	if err := restarted.Delete(t.Context(), p, auth.GlobalSecretScope, "env/record-test"); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Put(t.Context(), p, auth.GlobalSecretScope, "env/record-test", useCanary, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Resolve(t.Context(), auth.GlobalSecretScope, "env/record-test"); err != nil {
		t.Fatal(err)
	}
	if n := len(useEntries(t, st, "secret.use")); n != 3 {
		t.Fatalf("the use of a secret made again wrote %d entries in all, want three", n)
	}
}

// Without its recorder (Community: the composition root gives none, EDITIONS.md X5) the
// store behaves as before: a use writes no entry and no column, the last use is the
// engine's, kept in memory, a refusal decided by a caller writes nothing, and a reveal of
// one's own vault item keeps its entry, leaves the row's columns alone and is said, from
// memory, as its owner's.
func TestWithoutItsRecorderTheStoreRecordsNoUse(t *testing.T) {
	st := testStore(t)
	tenant := provisionTenant(t, st, "secret-use-community")
	s := auth.NewSecretStore(st, secretTestSealer{})
	p := adminActor()
	if _, err := s.Put(t.Context(), p, tenant, "env/deploy", useCanary, ""); err != nil {
		t.Fatal(err)
	}
	use := auth.SecretUse{Kind: auth.SecretUseSession, Person: p.UserID, Session: "run-community"}
	if value, err := s.ResolveFor(t.Context(), tenant, "env/deploy", use); err != nil || string(value) != useCanary {
		t.Fatalf("use = %v", err)
	}
	if err := s.RefuseUse(t.Context(), tenant, "env/deploy", use, auth.SecretRefusedNoGrant); err != nil {
		t.Fatal(err)
	}
	vaultName, _ := auth.PersonalVaultName(p, "community-item")
	if _, err := s.Put(t.Context(), p, tenant, vaultName, "a-vault-fixture-value", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reveal(t.Context(), p, tenant, vaultName); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"secret.use", "secret.use.refused"} {
		if n := len(tenantUseEntries(t, st, tenant, action)) + len(useEntries(t, st, action)); n != 0 {
			t.Errorf("%d %s entries without the recorder", n, action)
		}
	}
	if n := len(useEntries(t, st, "secret.reveal")); n != 1 {
		t.Errorf("the reveal left %d entries, want its one", n)
	}
	if err := st.AuthView(t.Context(), func(as store.AuthScope) error {
		rows, _, err := as.Secrets().List(t.Context(), model.Query{})
		for _, r := range rows {
			if r.LastUse != (model.SecretLastUse{}) {
				t.Errorf("%s keeps a recorded last use without the recorder: %+v", r.Name, r.LastUse)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	view, _, err := s.Get(t.Context(), tenant, "env/deploy")
	if err != nil {
		t.Fatal(err)
	}
	if view.LastUsedAt.IsZero() || view.UsedBy != auth.SecretUsedByEngine || !view.LastUsedByPerson.IsZero() || view.LastUsedInSession != "" {
		t.Errorf("last use = %+v, want the engine's, in memory", view)
	}
	// The reveal names its reader, the item's owner, so their own list says «You» (the live
	// check of 1.0-rc.4 read «Used by: Another person» on the administrator's own item).
	if view, _, err := s.Get(t.Context(), tenant, vaultName); err != nil || view.UsedBy != auth.SecretUsedByPerson ||
		view.LastUsedByPerson != p.UserID || view.LastUsedInSession != "" {
		t.Errorf("vault item last use = %+v %v, want the person %s", view, err, p.UserID)
	}
}
