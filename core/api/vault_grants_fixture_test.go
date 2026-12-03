// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"sync"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The scoped engine and the deny overlay a vault test runs behind. Both builds use them: the
// licensed build to open a shared vault through the grant at its folder, the Community build to
// show that the same grant opens nothing there (vault_shared_noenterprise_test.go).

// vaultGrants is the scoped engine's answer for a shared vault: a positive grant for one
// person, one permission and one folder, abstain for everything else. Revoking is deleting
// the row, as it is for the real engine. A row holds the node its permit is anchored at: the
// folder itself, or a node above it (a workspace or the tenant), which the real engine also
// answers with a grant for everything under that node.
type vaultGrants struct {
	mu   sync.Mutex
	rows map[string]string
}

const aboveTheVault = "workspace-above-the-vault" //nolint:unused // used by core/api/handlers_vault_shared_enterprise_test.go (//go:build enterprise)

func vaultGrantKey(user, permission, folder string) string {
	return user + "|" + permission + "|" + folder
}

// set grants (or, with on false, revokes) the right at the folder itself.
func (g *vaultGrants) set(user model.ID, permission string, folder model.ID, on bool) {
	anchor := ""
	if on {
		anchor = folder.String()
	}
	g.anchor(user, permission, folder, anchor)
}

// anchor grants the right for the folder through a permit anchored at node.
func (g *vaultGrants) anchor(user model.ID, permission string, folder model.ID, node string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.rows == nil {
		g.rows = map[string]string{}
	}
	g.rows[vaultGrantKey(user.String(), permission, folder.String())] = node
}

func (g *vaultGrants) Scoped(ctx context.Context, req auth.Request) (auth.ScopedDecision, error) {
	sd, _, err := g.ScopedExplanation(ctx, req)
	return sd, err
}

// ScopedExplanation names the grant that decided and the node it is anchored at, as the real
// engine does: the organization owner's implicit grant has none.
func (g *vaultGrants) ScopedExplanation(_ context.Context, req auth.Request) (auth.ScopedDecision, auth.DecisionExplanation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if node := g.rows[vaultGrantKey(req.Principal.UserID.String(), string(req.Permission), req.Resource.ID)]; node != "" {
		return auth.ScopedDecision{Effect: auth.EffectGrant, Reason: "vault grant"},
			auth.DecisionExplanation{Because: []auth.DecisionGrant{{GrantID: "vault-grant", Node: auth.DecisionNode{Kind: "resource", Ref: node}}}}, nil
	}
	return auth.ScopedDecision{}, auth.DecisionExplanation{}, nil
}

// vaultOverlay is the deny overlay (ABAC or an external PDP) of an organization that
// refuses reads of one resource, for example a sensitivity label or an outside network.
type vaultOverlay struct {
	mu     sync.Mutex
	denied string
}

func (o *vaultOverlay) deny(folder model.ID) { //nolint:unused // used by core/api/handlers_vault_shared_enterprise_test.go (//go:build enterprise)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.denied = folder.String()
}

func (o *vaultOverlay) lift() { //nolint:unused // used by core/api/handlers_vault_shared_enterprise_test.go (//go:build enterprise)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.denied = ""
}

func (o *vaultOverlay) Evaluate(_ context.Context, req auth.Request) (auth.Decision, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if req.Permission == "resource:read" && o.denied != "" && req.Resource.ID == o.denied {
		return auth.Decision{Allow: false, Reason: "overlay: reads of this vault are refused"}, nil
	}
	return auth.Decision{Allow: true, Reason: "overlay: no rule"}, nil
}
