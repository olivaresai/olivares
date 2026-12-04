// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/gitpublish"
)

// workspaceTargets answers the targets of every workspace.
type workspaceTargets []gitpublish.Target

func (w workspaceTargets) WorkspaceTargets(context.Context, model.TenantID, model.ID) ([]gitpublish.Target, error) {
	return w, nil
}

const forgeBindingSecret = "forge-binding-secret-canary-7c1e"

// The known limit of the approved remote (dev row 7.1): a session may reach the
// approved remote's host and port, and so another repository on that host, without a
// credential. The repository-level guarantee is the engine push:
//
//   - what a session is given of an approved binding is its scheme://host:port only, and
//     handing it reads no credential: the binding's secret is not read, so nothing of it
//     can enter the session;
//   - the engine push opens only the bound repository, with the binding's credential,
//     at the adapter's own push target; a repository the row does not approve is not
//     opened, and its secret is not read for it.
func TestBindingCredentialNeverEntersTheSessionAndTheEnginePushReachesOnlyTheBoundRepository(t *testing.T) {
	ctx := context.Background()
	forge := gitpublishTestSource("fg", "forgejo", map[string]string{
		"api_base": "https://git.example.com", "owner": "acme",
		gp.PublicationRepositoriesKey: "acme/widgets", gp.PublicationCredentialKey: "store:git-host/forge-token",
	})
	c, secrets, _ := newTestGitpublishCustody(t, forge, gitpublishTestSource("gh", "github", githubPublicationConfig()))
	secrets.values["git-host/forge-token"] = forgeBindingSecret

	remotes, err := gitpublishSessionRemotes{targets: workspaceTargets{
		{RepositoryBinding: "fg:acme/widgets"}, {RepositoryBinding: "gh:acme/widgets"}, {RepositoryBinding: "fg:acme/unlisted"},
	}, custody: c}.ApprovedRemotes(ctx, gitpublishTestTenant, gitpublishTestWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"https://git.example.com:443/", "https://github.com:443/"}; !slices.Equal(remotes, want) {
		t.Fatalf("the session's approved remotes = %v, want %v (host and port only, the unlisted repository left out)", remotes, want)
	}
	if len(secrets.reads) != 0 {
		t.Fatalf("handing a session its approved remotes read the binding's secret: %v", secrets.reads)
	}
	for _, r := range remotes {
		if strings.Contains(r, forgeBindingSecret) || strings.Contains(r, "@") || strings.Contains(r, "acme") {
			t.Fatalf("an approved remote given to a session carries more than its host and port: %q", r)
		}
	}

	// The engine push: the bound repository only.
	cb, err := c.CredentialBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, "fg")
	if err != nil {
		t.Fatal(err)
	}
	if cb.Host != "forgejo" || !slices.Equal(cb.AllowedOwners, []string{"acme"}) {
		t.Fatalf("credential binding = %+v", cb)
	}
	rb, err := c.RepositoryBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, "fg:acme/widgets")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RepositoryBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, "fg:acme/other"); !errors.Is(err, gitpublish.ErrBindingNotApproved) {
		t.Fatalf("a repository the row does not approve: %v, want ErrBindingNotApproved", err)
	}
	other := rb
	other.ID, other.Name = "fg:acme/other", "other"
	if _, err := c.OpenHost(ctx, gitpublishTestTenant, cb, other); err == nil {
		t.Fatal("the engine opened a repository the binding does not approve")
	}
	if len(secrets.reads) != 0 {
		t.Fatalf("a refused repository read the binding's secret: %v", secrets.reads)
	}
	host, err := c.OpenHost(ctx, gitpublishTestTenant, cb, rb)
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets.reads) != 1 {
		t.Fatalf("the engine push read the secret %d times, want once", len(secrets.reads))
	}
	pushURL, scheme, header := host.PushTarget(gp.NewToken(gp.NewSecret(forgeBindingSecret)))
	if pushURL != "https://git.example.com/acme/widgets.git" || scheme != "https" || !strings.HasPrefix(header.Reveal(), "Authorization: Basic ") {
		t.Fatalf("the engine push goes to %q over %q", pushURL, scheme)
	}
}
