// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ledgerActions is each action of the system ledger whose actor is the person, in order.
func ledgerActions(t *testing.T, st store.Store, person model.ID, value string) []string {
	t.Helper()
	var actions []string
	err := st.AuthView(context.Background(), func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("the ledger has no canonical reader")
		}
		return walker.WalkCanonical(context.Background(), 1, func(ev model.AuditEvent, canonical string, _ []byte) error {
			if strings.Contains(canonical, value) {
				t.Fatalf("the ledger holds the value: %s", canonical)
			}
			if strings.Contains(ev.Actor, person.String()) {
				actions = append(actions, ev.Action)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return actions
}

// The engine uses a secret that people read in one way only: an item of the requesting
// person's own vault, on that person's request, recorded as the engine's use and not as a
// reading. The function holds the three conditions itself, whatever label it is given.
func TestOwnVaultItemIsUsedOnlyAsItsOwnerAndRecordedAsAUse(t *testing.T) {
	st := testStore(t)
	svc := auth.NewSecretStore(st, secretTestSealer{})
	ctx := context.Background()
	tenant := model.TenantID("tenant-own-use-5418")
	const own, others, agents = "own-vault-item-value-0123", "other-vault-item-value-0123", "agent-secret-value-0123"
	ann := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), DisplayName: "ann"}
	ben := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), DisplayName: "ben"}
	for name, value := range map[string]string{
		"vault/" + ann.UserID.String() + "/sources/docs": own,
		"vault/" + ben.UserID.String() + "/sources/docs": others,
		"vault/" + ben.UserID.String() + "/bank":         others,
		"env/facturas":                                   agents,
		"sources/docs":                                   agents,
	} {
		if _, err := svc.Put(ctx, adminActor(), tenant, name, value, ""); err != nil {
			t.Fatalf("Put %s: %v", name, err)
		}
	}

	// Her own item: opened, recorded as a use by her, and never as a reading.
	got, err := svc.UseOwnVaultItem(ctx, ann, tenant, "sources/docs")
	if err != nil || string(got) != own {
		t.Fatalf("UseOwnVaultItem of her own item = (%q, %v), want its value", got, err)
	}
	if actions := ledgerActions(t, st, ann.UserID, own); len(actions) != 1 || actions[0] != auth.OwnVaultUseAction {
		t.Fatalf("the ledger's entries by her = %v, want one %s", actions, auth.OwnVaultUseAction)
	}
	if view, ok, err := svc.Get(ctx, tenant, "vault/"+ann.UserID.String()+"/sources/docs"); err != nil || !ok || view.UsedBy != auth.SecretUsedByEngine {
		t.Fatalf("her item's last use = %+v (%v, %v), want %s", view, ok, err, auth.SecretUsedByEngine)
	}

	// No label reaches anything but her own vault: another person's item, a secret that
	// agents use and a name outside every vault are not found under her id.
	for _, label := range []string{
		"bank",
		"../" + ben.UserID.String() + "/bank",
		"../../env/facturas",
		"env/facturas",
	} {
		v, err := svc.UseOwnVaultItem(ctx, ann, tenant, label)
		if !errors.Is(err, auth.ErrSecretNotFound) || len(v) != 0 {
			t.Errorf("UseOwnVaultItem(%q) = (%q, %v), want ErrSecretNotFound and no value", label, v, err)
		}
	}

	// Only a signed-in person owns a vault, and only in an organization's store.
	for who, p := range map[string]auth.Principal{
		"an agent session":    {Kind: auth.KindUser, UserID: ann.UserID, CredID: model.NewID(), SessionIdentity: "run_1"},
		"an acting agent":     {Kind: auth.KindUser, UserID: ann.UserID, CredID: model.NewID(), AgentIdentity: "agent_1"},
		"a person with no id": {Kind: auth.KindUser},
	} {
		if v, err := svc.UseOwnVaultItem(ctx, p, tenant, "sources/docs"); !errors.Is(err, auth.ErrBadSecretName) || len(v) != 0 {
			t.Errorf("%s: UseOwnVaultItem = (%q, %v), want a refusal and no value", who, v, err)
		}
	}
	if v, err := svc.UseOwnVaultItem(ctx, ann, auth.GlobalSecretScope, "sources/docs"); !errors.Is(err, auth.ErrBadSecretName) || len(v) != 0 {
		t.Errorf("in the deployment's store: UseOwnVaultItem = (%q, %v), want a refusal and no value", v, err)
	}
	if v, err := auth.NewSecretStore(st, nil).UseOwnVaultItem(ctx, ann, tenant, "sources/docs"); !errors.Is(err, auth.ErrNoSecretSealer) || len(v) != 0 {
		t.Errorf("with no sealer: UseOwnVaultItem = (%q, %v), want ErrNoSecretSealer", v, err)
	}
	// The refusals wrote nothing more.
	if actions := ledgerActions(t, st, ann.UserID, own); len(actions) != 1 {
		t.Errorf("the ledger's entries by her after the refusals = %v, want the one use", actions)
	}
}
