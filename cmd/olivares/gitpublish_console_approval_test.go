// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// An administrator approves a LAN forge from the console's connector form: the
// typed publication credential is sealed where custody reads publication
// credentials (git-host/<row name>), and the row it writes is an approved
// credential binding with its repository, ready for a target. Removing the
// connector removes the credential it sealed.
func TestConsoleConnectorApprovesALANForgeForPublication(t *testing.T) {
	sr, srcStore, secretStore := newOnboardHarness(t)
	ctx := context.Background()
	res, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "forge", Kind: "forgejo", Tenant: gitpublishTestTenant.String(), Enabled: true,
		Config: map[string]string{
			"api_base": "https://forge.lan.example:3000", "owner": "larkspur",
			gp.PublicationRepositoriesKey: "larkspur/finance-reports",
		},
		Secrets: map[string]string{gp.PublicationCredentialKey: "noah.bennett:synthetic-forge-token"},
	})
	if err != nil || !res.Persisted {
		t.Fatalf("approve the forge = %+v, %v", res, err)
	}
	def, found, err := srcStore.Get(ctx, auth.GlobalSourceScope, "forge")
	if err != nil || !found {
		t.Fatalf("the row: found=%v, %v", found, err)
	}
	if ref := def.Config[gp.PublicationCredentialKey]; ref != "store:git-host/forge" {
		t.Fatalf("publication credential reference = %q, want store:git-host/forge", ref)
	}
	if v, err := secretStore.Resolve(ctx, auth.GlobalSecretScope, "git-host/forge"); err != nil || string(v) != "noah.bennett:synthetic-forge-token" {
		t.Fatalf("sealed credential = %q, %v", v, err)
	}
	if _, found, _ := secretStore.Get(ctx, auth.GlobalSecretScope, "source/forge/"+gp.PublicationCredentialKey); found {
		t.Fatal("the publication credential was also sealed outside git-host/")
	}

	custody := &gitpublishCustody{sources: srcStore, secrets: secretStore, repos: &fakeGitpublishInit{}, root: t.TempDir(), doer: gp.NewHTTPClient(time.Second)}
	cb, err := custody.CredentialBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, def.ID.String())
	if err != nil || cb.Host != "forgejo" || len(cb.AllowedOwners) != 1 || cb.AllowedOwners[0] != "larkspur" {
		t.Fatalf("credential binding = %+v, %v", cb, err)
	}
	rb, err := custody.RepositoryBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, def.ID.String()+":larkspur/finance-reports")
	if err != nil || rb.Owner != "larkspur" || rb.Name != "finance-reports" {
		t.Fatalf("repository binding = %+v, %v", rb, err)
	}
	if _, err := custody.OpenHost(ctx, gitpublishTestTenant, cb, rb); err != nil {
		t.Fatalf("open the forge with the sealed credential: %v", err)
	}

	// The administrator sees the binding and its repository by id, to make a target.
	list, err := custody.ListBindings(ctx, gitpublishTestTenant, gitpublishTestWorkspace)
	if err != nil || len(list) != 1 || list[0].ID != def.ID.String() || list[0].Name != "forge" || list[0].Host != "forgejo" ||
		len(list[0].Repositories) != 1 || list[0].Repositories[0].ID != def.ID.String()+":larkspur/finance-reports" || list[0].Repositories[0].Repository != "larkspur/finance-reports" {
		t.Fatalf("bindings = %+v, %v", list, err)
	}
	if other, err := custody.ListBindings(ctx, "tenant-b", gitpublishTestWorkspace); err != nil || len(other) != 0 {
		t.Fatalf("another tenant lists %+v, %v", other, err)
	}

	// Saving again with the field blank keeps the sealed credential.
	if _, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "forge", Kind: "forgejo", Tenant: gitpublishTestTenant.String(), Enabled: true,
		Config: map[string]string{
			"api_base": "https://forge.lan.example:3000", "owner": "larkspur",
			gp.PublicationRepositoriesKey: "larkspur/finance-reports, larkspur/legal-contracts",
		},
		Secrets: map[string]string{gp.PublicationCredentialKey: ""},
	}); err != nil {
		t.Fatal(err)
	}
	if def, _, _ := srcStore.Get(ctx, auth.GlobalSourceScope, "forge"); def.Config[gp.PublicationCredentialKey] != "store:git-host/forge" {
		t.Fatalf("a blank field changed the reference to %q", def.Config[gp.PublicationCredentialKey])
	}

	if _, err := sr.DeleteConnector(ctx, recAdmin(), "forge"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := secretStore.Get(ctx, auth.GlobalSecretScope, "git-host/forge"); err != nil || found {
		t.Fatalf("the sealed publication credential outlived its row: found=%v, %v", found, err)
	}
}

// A publication credential another row still names is not removed with one of them.
func TestDeleteConnectorKeepsAPublicationCredentialAnotherRowNames(t *testing.T) {
	sr, _, secretStore := newOnboardHarness(t)
	ctx := context.Background()
	for _, in := range []api.ConnectorOnboardInput{
		{Name: "forge", Kind: "git", Tenant: gitpublishTestTenant.String(), Enabled: true,
			Config:  map[string]string{gp.PublicationRemoteKey: "https://forge.lan.example:3000/larkspur/a.git"},
			Secrets: map[string]string{gp.PublicationCredentialKey: "noah.bennett:synthetic"}},
		{Name: "forge-b", Kind: "git", Tenant: gitpublishTestTenant.String(), Enabled: true,
			Config:  map[string]string{gp.PublicationRemoteKey: "https://forge.lan.example:3000/larkspur/b.git"},
			Secrets: map[string]string{gp.PublicationCredentialKey: "store:git-host/forge"}},
	} {
		if _, err := sr.PutConnector(ctx, recAdmin(), in); err != nil {
			t.Fatalf("%s: %v", in.Name, err)
		}
	}
	if _, err := sr.DeleteConnector(ctx, recAdmin(), "forge"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := secretStore.Get(ctx, auth.GlobalSecretScope, "git-host/forge"); err != nil || !found {
		t.Fatalf("a credential still named by forge-b was removed: found=%v, %v", found, err)
	}
}

// A Git-host connector saved with a typed credential seals it as git-host/<row name>. When
// another row (here one the CLI wrote) already publishes with that secret, the save is
// refused before anything is sealed or written, and that row's credential is unchanged.
func TestPutConnectorRefusesToSealOverACredentialAnotherRowNames(t *testing.T) {
	sr, srcStore, secretStore := newOnboardHarness(t)
	ctx := context.Background()
	if _, err := secretStore.Put(ctx, recAdmin(), auth.GlobalSecretScope, "git-host/forge", "row-a:synthetic-cli-token", "sealed by the CLI"); err != nil {
		t.Fatal(err)
	}
	if _, err := sr.PutSource(ctx, recAdmin(), api.SourceRosterInput{
		Name: "row-a", Kind: "git", Tenant: gitpublishTestTenant.String(), Enabled: true,
		Config: map[string]string{
			gp.PublicationRemoteKey:     "https://forge.lan.example:3000/larkspur/a.git",
			gp.PublicationCredentialKey: "store:git-host/forge",
		},
	}); err != nil {
		t.Fatalf("row A, as the CLI writes it: %v", err)
	}

	_, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "forge", Kind: "forgejo", Tenant: gitpublishTestTenant.String(), Enabled: true,
		Config:  map[string]string{"api_base": "https://forge.lan.example:3000", "owner": "larkspur", gp.PublicationRepositoriesKey: "larkspur/b"},
		Secrets: map[string]string{gp.PublicationCredentialKey: "noah.bennett:synthetic-forge-token"},
	})
	if !errors.Is(err, auth.ErrBadSourceDef) || !strings.Contains(err.Error(), `"row-a"`) {
		t.Fatalf("save over row A's credential = %v, want a refusal naming row-a", err)
	}
	if v, err := secretStore.Resolve(ctx, auth.GlobalSecretScope, "git-host/forge"); err != nil || string(v) != "row-a:synthetic-cli-token" {
		t.Fatalf("row A's credential is now %q (%v), want it unchanged", v, err)
	}
	if _, found, err := srcStore.Get(ctx, auth.GlobalSourceScope, "forge"); err != nil || found {
		t.Fatalf("the refused row was written: found=%v, %v", found, err)
	}

	// The row that names the secret itself replaces it, and choosing that credential by
	// reference is no overwrite.
	if _, err := sr.PutConnector(ctx, recAdmin(), api.ConnectorOnboardInput{
		Name: "forge", Kind: "forgejo", Tenant: gitpublishTestTenant.String(), Enabled: true,
		Config:  map[string]string{"api_base": "https://forge.lan.example:3000", "owner": "larkspur", gp.PublicationRepositoriesKey: "larkspur/b"},
		Secrets: map[string]string{gp.PublicationCredentialKey: "store:git-host/forge"},
	}); err != nil {
		t.Fatalf("choose row A's credential by reference: %v", err)
	}
	if v, _ := secretStore.Resolve(ctx, auth.GlobalSecretScope, "git-host/forge"); string(v) != "row-a:synthetic-cli-token" {
		t.Fatalf("a reference changed the credential to %q", v)
	}
}

// The forge kinds declare the publication credential as a secret field, so the
// console masks it and seals what is typed; the workspaces field is optional.
func TestPublicationKindsDeclareTheirCredential(t *testing.T) {
	for _, kind := range []string{"git", "gitea", "forgejo"} {
		conn, ok := buildInProcSource(kind)
		if !ok {
			t.Fatalf("%s is not an in-process kind", kind)
		}
		var cred, ws bool
		for _, f := range conn.Descriptor().ConfigFields {
			switch f.Key {
			case gp.PublicationCredentialKey:
				cred = f.Secret
			case gp.PublicationWorkspacesKey:
				ws = !f.Secret && !f.Required
			}
		}
		if !cred || !ws {
			t.Fatalf("%s: publish_credential secret=%v, publish_workspaces optional=%v", kind, cred, ws)
		}
	}
}
