// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package sessions

import (
	"context"
	"testing"
)

// ⛔ THE SET OF PROVIDERS IS OPEN, AND THAT HAS TO BE TESTED, NOT DEDUCED FROM A COMMENT.
//
// `SessionBinding.Provider` is a free string normalized to lower case: there is no validation
// against a list. The good consequence is that a new engine —Grok Build entered as TIER 1 on
// 2026-08-17— does not need to touch this module. The dangerous consequence is that nothing
// prevents two providers from sharing an identity if the key were malformed.
//
// This cell pins both halves: that a THIRD provider resolves, and that the SAME external id
// under two providers yields TWO distinct sessions. If they collided, a Grok session could
// resolve to the identity of a Codex one — which is precisely the collision this layer exists
// to prevent.
func TestIdentity_UnTercerProveedorResuelveYNoColisiona(t *testing.T) {
	t.Parallel()

	m, _, tenant, _ := newSess(t)
	ctx := context.Background()

	const sharedID = "id-shared-between-engines"

	grok, err := m.ResolveSession(ctx, tenant, SessionBinding{
		Provider: "grok", ExternalID: sharedID, Origin: OriginObserved, At: baseTime,
	})
	if err != nil {
		t.Fatalf("a provider this module does not enumerate must still resolve: %v", err)
	}
	if grok == "" {
		t.Fatal("resolved to an empty session")
	}

	codex, err := m.ResolveSession(ctx, tenant, SessionBinding{
		Provider: "codex", ExternalID: sharedID, Origin: OriginObserved, At: baseTime,
	})
	if err != nil {
		t.Fatalf("resolve codex: %v", err)
	}

	if grok == codex {
		t.Fatalf("the same external id under TWO providers resolved to the SAME session (%q): "+
			"a session of one engine could hijack the identity of another", grok)
	}

	// And normalization is still just normalization, not a second provider: "Grok" is "grok".
	other, err := m.ResolveSession(ctx, tenant, SessionBinding{
		Provider: "Grok", ExternalID: sharedID, Origin: OriginObserved, At: baseTime,
	})
	if err != nil {
		t.Fatalf("resolve Grok: %v", err)
	}
	if other != grok {
		t.Fatalf("\"Grok\" and \"grok\" gave two identities (%q vs %q): letter case is not a provider", other, grok)
	}
}
