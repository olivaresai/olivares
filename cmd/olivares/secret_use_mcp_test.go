// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// An MCP server's credential, opened by a session's gateway, is recorded once in the
// organization's record with the session's person, the session and the server, never
// the value; a Git publication's credential carries the person and the session the
// publication names, and the repository.
func TestMCPAndPublicationCredentialUsesNamePersonAndSession(t *testing.T) {
	m, f, p := mcpManagementFixture(t)
	ctx := t.Context()
	// The store as the composition root wires it in Olivares AI Engineer and Business.
	m.secrets.RecordUsesWhen(func() bool { return true })
	const value = "Bearer mcp-use-fixture-7Qx2"
	if _, err := m.secrets.Put(ctx, p, f.tenant, "mcp/use", value, "fixture"); err != nil {
		t.Fatal(err)
	}
	row := auth.MCPGatewayServer{MCPGatewayServerInput: auth.MCPGatewayServerInput{Name: "Tickets", Transport: "streamable_http",
		URL: "https://tickets.test/mcp", CredentialRef: "store:mcp/use"}}
	sp := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), SessionRunRef: "run-mcp-use"}
	provider := tenantMCPCredentialProvider{store: m.secrets, tenant: f.tenant, ref: row.CredentialRef, target: row.URL, use: mcpSecretUse(row, sp)}
	for i := 0; i < 2; i++ {
		if got, err := provider.Credential(ctx, row.URL); err != nil || got != value {
			t.Fatalf("credential: %v", err)
		}
	}
	n := 0
	if err := f.store.View(ctx, f.tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(ctx, 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if strings.Contains(meta, "mcp-use-fixture") {
				t.Error("the record holds the credential")
			}
			if e.Action == "secret.use" && strings.Contains(meta, "mcp/use") {
				n++
				if e.Actor != sp.Actor() || !strings.Contains(meta, "run-mcp-use") || !strings.Contains(meta, "Tickets") || !strings.Contains(meta, `"mcp"`) {
					t.Errorf("entry %s by %s", meta, e.Actor)
				}
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("two gateway calls in one session wrote %d entries, want one", n)
	}

	// The publication's custody passes on the use its caller named, with the repository.
	c, secrets, _ := newTestGitpublishCustody(t, gitpublishTestSource("gh", "github", githubPublicationConfig()))
	cb, err := c.CredentialBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, "gh")
	if err != nil {
		t.Fatal(err)
	}
	rb, err := c.RepositoryBinding(ctx, gitpublishTestTenant, gitpublishTestWorkspace, "gh:acme/widgets")
	if err != nil {
		t.Fatal(err)
	}
	use := auth.SecretUse{Kind: auth.SecretUsePublish, Person: sp.UserID, Session: "run-publish"}
	if _, err := c.OpenHost(auth.WithSecretUse(context.Background(), use), gitpublishTestTenant, cb, rb); err != nil {
		t.Fatal(err)
	}
	if len(secrets.uses) != 1 || secrets.uses[0].Kind != auth.SecretUsePublish || secrets.uses[0].Person != sp.UserID ||
		secrets.uses[0].Session != "run-publish" || secrets.uses[0].Via != "gh:acme/widgets" {
		t.Fatalf("the publication credential was opened for %+v", secrets.uses)
	}
}
