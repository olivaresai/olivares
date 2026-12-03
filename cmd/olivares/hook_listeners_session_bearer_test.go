// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"
	"time"

	codexsession "github.com/olivaresai/olivares/connectors/codex/session"
	groksession "github.com/olivaresai/olivares/connectors/grok/session"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/hookpep"
)

// The Codex and Grok hook listeners take no session's bearer (CS-02 row 3). A session's hook
// bearer is bound to its session where it is accepted: the session listener (/session/mcp, /,
// /permission-prompt; sessions.Module.RequestFromRun). The Codex and Grok listeners do not accept
// it at all: they authenticate with the engine's general authenticator, which cannot read a
// session bearer and refuses every credential with a purpose ceiling, and a hook call without a
// principal it reads is denied. What they serve is the operator's codex-hook and grok-hook
// integration, with the operator's own credential, which names no session to bind it to. This
// test holds that, so a change that hands either listener a session's bearer meets it.
func TestCodexAndGrokHookListenersTakeNoSessionBearer(t *testing.T) {
	ctx := t.Context()
	eng, err := boot(ctx, bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLog()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "hook-listeners@example.invalid", "hook-listeners-fixture-123"); err != nil {
		t.Fatal(err)
	}
	ordinary, _, err := eng.authr.Login(ctx, "hook-listeners@example.invalid", "hook-listeners-fixture-123", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := eng.authr.Authenticate(ctx, ordinary)
	if err != nil {
		t.Fatal(err)
	}
	tenant := createOrganizationFixture(t, eng.store, "Hook listeners", "hook-listeners").TenantID
	operatorToken, _, err := eng.authr.IssueToken(ctx, admin, auth.TokenSpec{Name: "hook-operator", BoundTenant: tenant, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	launcher, err := eng.authr.Authenticate(ctx, operatorToken)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := eng.sessionsMod.ResolveSession(ctx, tenant, sessions.SessionBinding{Provider: sessions.ProviderOperated, ExternalID: "hook-listeners", Origin: sessions.OriginOperated})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := eng.sessionsMod.Claim(ctx, tenant, sid, launcher.Actor(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	intent := sessions.LaunchIntent{RunRef: "hook-listeners", AgentRef: "hook-agent", ClaimSID: sid, Holder: claim.Holder, Fence: claim.Fence,
		Actor: launcher.Actor(), ActorKind: launcher.ActorKind(), LauncherPrincipal: launcher}
	bearer, err := eng.sessionHooks.mint(ctx, tenant, intent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(bearer, sessionHookTokenPrefix) {
		t.Fatal("the launch did not mint a session hook bearer")
	}
	if _, _, err := eng.sessionHooks.Resolve(ctx, bearer); err != nil {
		t.Fatalf("the session hook bearer is not live on the session listener's issuer: %v", err)
	}

	codex := &codexHookDecider{tenant: tenant, authr: eng.authr, sessions: eng.sessionsMod, store: eng.store, clock: time.Now}
	grok := &grokHookDecider{tenant: tenant, authr: eng.authr, sessions: eng.sessionsMod, store: eng.store, clock: time.Now}
	for name, tier := range map[string]func(string) string{
		"Codex": func(token string) string { _, _, tier := codex.principalOf(ctx, token); return tier },
		"Grok":  func(token string) string { _, _, tier := grok.principalOf(ctx, token); return tier },
	} {
		if got := tier(bearer); got != hookpep.TierUnknown {
			t.Errorf("the %s hook listener read a session's hook bearer as a principal (tier %q)", name, got)
		}
		// The control: the operator's own credential, which the integration presents, is read.
		if got := tier(operatorToken); got != hookpep.TierFirm {
			t.Errorf("the %s hook listener did not read the operator's own credential (tier %q): the probe proves nothing", name, got)
		}
	}
	if dec, err := codex.Decide(ctx, codexsession.Request{}, bearer); err != nil || dec.Verdict != codexsession.VerdictDeny {
		t.Errorf("the Codex hook listener's decision on a session's hook bearer = %+v, %v; want a denial", dec, err)
	}
	if dec, err := grok.Decide(ctx, groksession.Request{}, bearer); err != nil || dec.Verdict != groksession.VerdictDeny {
		t.Errorf("the Grok hook listener's decision on a session's hook bearer = %+v, %v; want a denial", dec, err)
	}
}
