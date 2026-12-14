// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// secretTestSealer is an AAD-binding stand-in for the engine sealer.
type secretTestSealer struct{}

func (secretTestSealer) Seal(_ context.Context, scope model.TenantID, pt []byte) (string, error) {
	return "s:" + scope.String() + ":" + string(pt), nil
}

func (secretTestSealer) Open(_ context.Context, scope model.TenantID, sealed string) ([]byte, error) {
	pre := "s:" + scope.String() + ":"
	if len(sealed) < len(pre) || sealed[:len(pre)] != pre {
		return nil, errors.New("secretTestSealer: wrong scope")
	}
	return []byte(sealed[len(pre):]), nil
}

func adminActor() auth.Principal {
	return auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true, DisplayName: "admin"}
}

func TestSecretStorePutGetResolve(t *testing.T) {
	st := testStore(t)
	svc := auth.NewSecretStore(st, secretTestSealer{})
	ctx := context.Background()
	scope := auth.GlobalSecretScope

	view, err := svc.Put(ctx, adminActor(), scope, "gdrive/token", "the-secret-value", "GDrive ingest token")
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if view.Name != "gdrive/token" || view.Hint == "" || view.Description != "GDrive ingest token" {
		t.Fatalf("view = %+v", view)
	}

	// Resolve returns the live plaintext.
	val, err := svc.Resolve(ctx, scope, "gdrive/token")
	if err != nil || !bytes.Equal(val, []byte("the-secret-value")) {
		t.Fatalf("Resolve = (%q,%v)", val, err)
	}

	// Get never returns the value.
	got, ok, err := svc.Get(ctx, scope, "gdrive/token")
	if err != nil || !ok || got.Hint != view.Hint {
		t.Fatalf("Get = (%+v,%v,%v)", got, ok, err)
	}

	// Update the value; hint changes, description editable; empty value keeps it.
	v2, err := svc.Put(ctx, adminActor(), scope, "gdrive/token", "rotated-value", "GDrive ingest token")
	if err != nil {
		t.Fatalf("Put update: %v", err)
	}
	if v2.Hint == view.Hint {
		t.Error("hint should change when the value rotates")
	}
	val2, _ := svc.Resolve(ctx, scope, "gdrive/token")
	if !bytes.Equal(val2, []byte("rotated-value")) {
		t.Fatalf("after rotate Resolve = %q", val2)
	}

	// Empty value keeps the stored secret (description-only edit).
	if _, err := svc.Put(ctx, adminActor(), scope, "gdrive/token", "", "new description"); err != nil {
		t.Fatalf("Put empty-value edit: %v", err)
	}
	val3, _ := svc.Resolve(ctx, scope, "gdrive/token")
	if !bytes.Equal(val3, []byte("rotated-value")) {
		t.Fatalf("empty-value edit should keep the secret, got %q", val3)
	}
}

func TestSecretStoreListAndDelete(t *testing.T) {
	st := testStore(t)
	svc := auth.NewSecretStore(st, secretTestSealer{})
	ctx := context.Background()
	scope := auth.GlobalSecretScope
	for _, n := range []string{"b-name", "a-name", "c-name"} {
		if _, err := svc.Put(ctx, adminActor(), scope, n, "v-"+n, ""); err != nil {
			t.Fatal(err)
		}
	}
	list, err := svc.List(ctx, scope)
	if err != nil || len(list) != 3 {
		t.Fatalf("List = (%d,%v)", len(list), err)
	}
	if list[0].Name != "a-name" || list[2].Name != "c-name" {
		t.Errorf("list not sorted: %v", list)
	}
	if err := svc.Delete(ctx, adminActor(), scope, "a-name"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Resolve(ctx, scope, "a-name"); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Errorf("deleted secret should resolve to not-found, got %v", err)
	}
	if err := svc.Delete(ctx, adminActor(), scope, "a-name"); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Errorf("double delete = %v, want ErrSecretNotFound", err)
	}
}

// A personal vault item is never a `store:` reference: connectors, the deploy
// executor and providers resolve tenant names they are handed, so Resolve refuses
// the vault/ namespace in a tenant scope and only Reveal opens it. The deployment-wide
// scope keeps its own vault/ names (an operator's `store:vault/token`).
func TestSecretStoreResolveRefusesPersonalVaultItems(t *testing.T) {
	st := testStore(t)
	svc := auth.NewSecretStore(st, secretTestSealer{})
	ctx := context.Background()
	tenant := model.TenantID("tenant-vault-2386")
	owner := model.NewID().String()
	item := "vault/" + owner + "/bank"

	if _, err := svc.Put(ctx, adminActor(), tenant, item, "tenant-vault-value", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if v, err := svc.Resolve(ctx, tenant, item); !errors.Is(err, auth.ErrBadSecretName) || len(v) != 0 {
		t.Fatalf("Resolve of a tenant vault item = (%q, %v), want ErrBadSecretName and no value", v, err)
	}
	if v, err := svc.Reveal(ctx, adminActor(), tenant, item); err != nil || string(v) != "tenant-vault-value" {
		t.Fatalf("Reveal = (%q, %v)", v, err)
	}

	if _, err := svc.Put(ctx, adminActor(), auth.GlobalSecretScope, "vault/token", "global-vault-value", ""); err != nil {
		t.Fatalf("Put global: %v", err)
	}
	if v, err := svc.Resolve(ctx, auth.GlobalSecretScope, "vault/token"); err != nil || string(v) != "global-vault-value" {
		t.Fatalf("Resolve of a global vault/ name = (%q, %v), want its value", v, err)
	}
}

// A reveal is recorded or it does not happen, and it never opens without a sealer.
func TestSecretStoreRevealFailsClosed(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	tenant := model.TenantID("tenant-vault-2386")
	item := "vault/" + model.NewID().String() + "/bank"
	svc := auth.NewSecretStore(st, secretTestSealer{})
	if _, err := svc.Put(ctx, adminActor(), tenant, item, "never-returned-value", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}

	// An actor the ledger cannot attribute: the audit entry is refused, so is the value.
	if v, err := svc.Reveal(ctx, auth.Principal{Kind: auth.KindUser}, tenant, item); err == nil || len(v) != 0 {
		t.Fatalf("Reveal with an unattributable actor = (%q, %v), want an error and no value", v, err)
	}
	if v, err := auth.NewSecretStore(st, nil).Reveal(ctx, adminActor(), tenant, item); !errors.Is(err, auth.ErrNoSecretSealer) || len(v) != 0 {
		t.Fatalf("Reveal with no sealer = (%q, %v), want ErrNoSecretSealer", v, err)
	}
	if _, err := svc.Reveal(ctx, adminActor(), tenant, "vault/"+model.NewID().String()+"/absent"); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Fatalf("Reveal of an absent item = %v, want ErrSecretNotFound", err)
	}
}

func TestSecretStoreFailClosed(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	scope := auth.GlobalSecretScope

	// No sealer: writes/resolves fail closed, never cleartext.
	noSealer := auth.NewSecretStore(st, nil)
	if _, err := noSealer.Put(ctx, adminActor(), scope, "x", "v", ""); !errors.Is(err, auth.ErrNoSecretSealer) {
		t.Errorf("Put with no sealer = %v, want ErrNoSecretSealer", err)
	}

	svc := auth.NewSecretStore(st, secretTestSealer{})
	// New secret with empty value is refused.
	if _, err := svc.Put(ctx, adminActor(), scope, "y", "", ""); !errors.Is(err, auth.ErrEmptySecretValue) {
		t.Errorf("new empty secret = %v, want ErrEmptySecretValue", err)
	}
	// Bad name refused.
	if _, err := svc.Put(ctx, adminActor(), scope, "bad name!", "v", ""); !errors.Is(err, auth.ErrBadSecretName) {
		t.Errorf("bad name = %v, want ErrBadSecretName", err)
	}
	// Missing secret resolves not-found.
	if _, err := svc.Resolve(ctx, scope, "absent"); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Errorf("absent resolve = %v", err)
	}
}

// A reserved name is the engine's: a person's put and rm are refused (the API maps
// ErrBadSecretName to 400), the engine's own system path still writes and removes it.
func TestSecretStoreReservedNameRefusesPeople(t *testing.T) {
	svc := auth.NewSecretStore(testStore(t), secretTestSealer{})
	ctx := context.Background()
	scope := auth.GlobalSecretScope
	const name = "test-addon/engine-key"
	auth.ReserveSecretName(name)
	engine, err := auth.NewSystemOperator("test-addon", "create its key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Put(ctx, engine, scope, name, "engine-key-value", ""); err != nil {
		t.Fatalf("engine put: %v", err)
	}
	if _, err := svc.Put(ctx, adminActor(), scope, name, "person", ""); !errors.Is(err, auth.ErrBadSecretName) {
		t.Fatalf("person put = %v, want ErrBadSecretName", err)
	}
	if err := svc.Delete(ctx, adminActor(), scope, " "+name); !errors.Is(err, auth.ErrBadSecretName) {
		t.Fatalf("person rm = %v, want ErrBadSecretName", err)
	}
	if got, err := svc.Resolve(ctx, scope, name); err != nil || string(got) != "engine-key-value" {
		t.Fatalf("reserved value changed: %q %v", got, err)
	}
	if err := svc.Delete(ctx, engine, scope, name); err != nil {
		t.Fatalf("engine rm: %v", err)
	}
}

func TestCertificateDNSCredentialsOnlyOpenForTheCertificateWorker(t *testing.T) {
	ctx := t.Context()
	svc := auth.NewSecretStore(testStore(t), secretTestSealer{})
	worker, err := auth.NewSystemOperator("server/acme", "renew the server certificate")
	if err != nil {
		t.Fatal(err)
	}
	other, err := auth.NewSystemOperator("other", "open a configured reference")
	if err != nil {
		t.Fatal(err)
	}
	const value = "synthetic-dns-credential"
	for _, name := range []string{model.ACMETokenSecret, model.ACMESecretPrefix + model.NewID().String() + "/0"} {
		if _, err := svc.Put(ctx, worker, auth.GlobalSecretScope, name, value, ""); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []auth.SecretUseKind{auth.SecretUseEngine, auth.SecretUseConnection, auth.SecretUseConnector, auth.SecretUseMCP, auth.SecretUsePublish, auth.SecretUseSession} {
			data, err := svc.ResolveFor(ctx, auth.GlobalSecretScope, name, auth.SecretUse{Kind: kind, Via: "server/acme"})
			if !errors.Is(err, auth.ErrBadSecretName) || len(data) != 0 {
				t.Fatalf("a %s reference opened certificate credentials", kind)
			}
		}
		for _, actor := range []auth.Principal{adminActor(), other} {
			if data, err := svc.ResolveACMEDNSCredential(ctx, actor, name); !errors.Is(err, auth.ErrBadSecretName) || len(data) != 0 {
				t.Fatal("an unrelated principal opened certificate credentials")
			}
			if data, err := svc.Reveal(ctx, actor, auth.GlobalSecretScope, name); !errors.Is(err, auth.ErrBadSecretName) || len(data) != 0 {
				t.Fatal("a reveal returned certificate credentials")
			}
			if err := svc.Delete(ctx, actor, auth.GlobalSecretScope, name); !errors.Is(err, auth.ErrBadSecretName) {
				t.Fatal("an unrelated principal could remove certificate credentials")
			}
		}
		data, err := svc.ResolveACMEDNSCredential(ctx, worker, name)
		if err != nil || string(data) != value {
			t.Fatal("the certificate worker could not open its credential")
		}
		clear(data)
	}
}

// A create-only write stores a new secret and never replaces one the scope holds: the
// first writer of a name wins.
func TestSecretStoreCreateKeepsTheFirstValue(t *testing.T) {
	svc := auth.NewSecretStore(testStore(t), secretTestSealer{})
	ctx := context.Background()
	scope := auth.GlobalSecretScope
	if _, err := svc.Create(ctx, adminActor(), scope, "fleet/key", "first-value", "first"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Create(ctx, adminActor(), scope, "fleet/key", "second-value", "second"); !errors.Is(err, auth.ErrSecretExists) {
		t.Fatalf("a second Create of the name = %v, want ErrSecretExists", err)
	}
	if got, err := svc.Resolve(ctx, scope, "fleet/key"); err != nil || string(got) != "first-value" {
		t.Fatalf("after a refused Create the store holds (%q, %v), want the first value", got, err)
	}
	if view, ok, err := svc.Get(ctx, scope, "fleet/key"); err != nil || !ok || view.Description != "first" {
		t.Fatalf("after a refused Create the view is (%+v, %v, %v), want the first one", view, ok, err)
	}
	// The rules of every write hold: a value is required, a name is checked, an engine's
	// reserved name refuses people, and with no sealer nothing is written.
	if _, err := svc.Create(ctx, adminActor(), scope, "fleet/empty", "", ""); !errors.Is(err, auth.ErrEmptySecretValue) {
		t.Errorf("Create with no value = %v, want ErrEmptySecretValue", err)
	}
	if _, err := svc.Create(ctx, adminActor(), scope, "bad name", "v", ""); !errors.Is(err, auth.ErrBadSecretName) {
		t.Errorf("Create with a bad name = %v, want ErrBadSecretName", err)
	}
	const reserved = "test-addon/create-only-key"
	auth.ReserveSecretName(reserved)
	if _, err := svc.Create(ctx, adminActor(), scope, reserved, "person", ""); !errors.Is(err, auth.ErrBadSecretName) {
		t.Errorf("a person's Create of a reserved name = %v, want ErrBadSecretName", err)
	}
	if _, err := auth.NewSecretStore(testStore(t), nil).Create(ctx, adminActor(), scope, "fleet/key", "v", ""); !errors.Is(err, auth.ErrNoSecretSealer) {
		t.Errorf("Create with no sealer = %v, want ErrNoSecretSealer", err)
	}
}

// Writers of one new name at once: exactly one Create stores its value, every other is
// refused with ErrSecretExists, and the store holds the one value that was stored.
func TestSecretStoreConcurrentCreatesKeepOneValue(t *testing.T) {
	svc := auth.NewSecretStore(testStore(t), secretTestSealer{})
	ctx := context.Background()
	scope := auth.GlobalSecretScope
	const writers = 8
	var (
		wg      sync.WaitGroup
		start   = make(chan struct{})
		mu      sync.Mutex
		stored  []string
		refused int
	)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			value := fmt.Sprintf("value-of-writer-%d", i)
			<-start
			_, err := svc.Create(ctx, adminActor(), scope, "fleet/key", value, "")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				stored = append(stored, value)
			case errors.Is(err, auth.ErrSecretExists):
				refused++
			default:
				t.Errorf("writer %d: Create = %v, want nil or ErrSecretExists", i, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(stored) != 1 || refused != writers-1 {
		t.Fatalf("%d writers stored a value and %d were refused, want 1 and %d", len(stored), refused, writers-1)
	}
	if got, err := svc.Resolve(ctx, scope, "fleet/key"); err != nil || string(got) != stored[0] {
		t.Fatalf("the store holds (%q, %v), want %q", got, err, stored[0])
	}
}

func TestDeploymentStoreRefusesVaultNamesFromEveryWriter(t *testing.T) {
	st := testStore(t)
	sealer := secretTestSealer{}
	svc := auth.NewSecretStore(st, sealer)
	ctx := context.Background()
	op, err := auth.NewSystemOperator("cli", "refusal holds for the operator too")
	if err != nil {
		t.Fatal(err)
	}

	name := "vault/" + model.NewID().String() + "/x"
	for _, actor := range []auth.Principal{adminActor(), op} {
		for _, candidate := range []string{name, "  " + name + "  "} {
			if _, err := svc.Put(ctx, actor, auth.GlobalSecretScope, candidate, "deployment-value-0001", ""); !errors.Is(err, auth.ErrBadSecretName) {
				t.Fatalf("Put(%s) of %q in the deployment store = %v, want ErrBadSecretName", actor.Actor(), candidate, err)
			}
			if _, err := svc.Create(ctx, actor, auth.GlobalSecretScope, candidate, "deployment-value-0001", ""); !errors.Is(err, auth.ErrBadSecretName) {
				t.Fatalf("Create(%s) of %q in the deployment store = %v, want ErrBadSecretName", actor.Actor(), candidate, err)
			}
		}
	}

	// Legacy global operator reference store:vault/token remains allowed.
	if _, err := svc.Put(ctx, op, auth.GlobalSecretScope, "vault/token", "deployment-value-0002", ""); err != nil {
		t.Fatalf("vault/token stays an ordinary deployment name: %v", err)
	}
	// Organization vault scope still accepts vault/<id>/<item>.
	if _, err := svc.Put(ctx, adminActor(), model.TenantID("tenant-1"), name, "tenant-vault-value", ""); err != nil {
		t.Fatalf("the organization's vault still takes it: %v", err)
	}

	// A pre-existing legacy 1.0.0 row in GlobalSecretScope stays readable, resolvable, and deletable,
	// while updates to it are refused.
	legacy := "vault/" + model.NewID().String() + "/legacy"
	sealed, err := sealer.Seal(ctx, auth.GlobalSecretScope, []byte("legacy-deployment-val"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, cerr := as.Secrets().Create(ctx, model.SecretEntry{
			Scope: auth.GlobalSecretScope, Name: legacy, Hint: "legacy-hint", ValueSealed: sealed,
		})
		return cerr
	}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := svc.Get(ctx, auth.GlobalSecretScope, legacy); err != nil || !found {
		t.Fatalf("Get legacy %s = (%v, %v), want found", legacy, found, err)
	}
	if got, err := svc.Resolve(ctx, auth.GlobalSecretScope, legacy); err != nil || string(got) != "legacy-deployment-val" {
		t.Fatalf("Resolve legacy %s = (%q, %v), want legacy value", legacy, got, err)
	}
	if _, err := svc.Put(ctx, op, auth.GlobalSecretScope, legacy, "rotated-value-0001", ""); !errors.Is(err, auth.ErrBadSecretName) {
		t.Fatalf("Put update on legacy %s = %v, want ErrBadSecretName", legacy, err)
	}
	if err := svc.Delete(ctx, op, auth.GlobalSecretScope, legacy); err != nil {
		t.Fatalf("Delete legacy %s = %v, want nil", legacy, err)
	}
}
