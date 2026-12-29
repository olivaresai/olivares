// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk/event"
)

// twoFindingsSuspend is a circuit breaker with one rule: two findings suspend the subject they
// count for.
type twoFindingsSuspend struct {
	mu      sync.Mutex
	counted map[string]int
}

func (b *twoFindingsSuspend) OnFinding(_ context.Context, e event.Event) error {
	if f, ok := event.FindingOf(e); ok {
		if subject := auth.SuspensionSubject(f.AgentRef, f.SessionRef); subject != "" {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.counted[subject]++
		}
	}
	return nil
}

func (b *twoFindingsSuspend) count(subject string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counted[subject]
}

func (b *twoFindingsSuspend) State(_ context.Context, _ model.TenantID, subject string) (circuitBreakerState, error) {
	if b.count(subject) < 2 {
		return circuitBreakerState{State: "closed"}, nil
	}
	return circuitBreakerState{State: "open", RuleRef: "rule-7"}, nil
}

// The hooks of Codex and Grok Build raise the refusals that suspend an agent, so they ask for the
// suspension too. Here each listener runs as the server mounts it: two calls that a policy refuses
// suspend the agent of the token, and then a call that the policy allows is refused. Another agent
// goes on, and the breaker does not count its own refusal.
func TestTheExternalHooksRefuseAnAgentTheirRefusalsSuspended(t *testing.T) {
	ctx := t.Context()
	eng, err := boot(ctx, bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLog()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	tenant := createOrganizationFixture(t, eng.store, "External hooks", "external-hooks").TenantID
	// A token acts as an agent only while the agent is registered and its sponsor, who may do as much, holds the token.
	const sponsorRef = "directory:external-hooks"
	var sponsor model.User
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		var err error
		if sponsor, err = as.Users().Create(ctx, model.User{Email: "sponsor@external-hooks.test", ExternalID: sponsorRef, Status: model.StatusActive}); err != nil {
			return err
		}
		_, err = as.Memberships().Create(ctx, model.Membership{UserID: sponsor.ID, TargetTenantID: tenant, Role: auth.RoleEditor})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	tokenOf := func(agent string) string {
		(&consentEstate{t: t, eng: eng}).seedFenced(tenant, "governance.nhi_lifecycle", nhiRecord(agent, "sponsor_ref", sponsorRef), sponsor.ID)
		credential, err := auth.NewCredential(auth.PrefixToken)
		if err != nil {
			t.Fatal(err)
		}
		if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.Tokens().Create(ctx, model.APIToken{
				Name: agent, UserID: sponsor.ID, Selector: credential.Selector, SecretHash: credential.SecretHash, BoundTenantID: tenant,
				Role: auth.RoleEditor, Scope: auth.VerbRead + " " + auth.VerbWrite, AgentRef: agent,
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return credential.Token
	}

	breaker := &twoFindingsSuspend{counted: map[string]int{}}
	sub, err := eng.bus.Subscribe([]event.Type{event.TypeFindingReported}, breaker.OnFinding)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Unsubscribe)
	eng.circuitBreaker = breaker
	var forbids atomic.Bool
	eng.policyEval = hookSecretEvaluator(func(context.Context, auth.Request) (auth.Decision, error) {
		if forbids.Load() {
			return auth.Decision{Reason: "not here", Class: auth.ClassPolicy}, nil
		}
		return auth.Decision{Allow: true}, nil
	})
	config := `{"tenant":"` + tenant.String() + `"}`
	writeCodexPEPConfig(t, config)
	writeGrokPEPConfig(t, config)

	for name, hook := range map[string]struct {
		mount func(*engine, *sessions.Module, *slog.Logger) (*http.Server, error)
		call  string
	}{
		"codex": {buildCodexHookPEPServer, `{"hook_event_name":"PreToolUse","session_id":"external-1","tool_name":"Bash","tool_use_id":"call-%d","tool_input":{"command":"true"}}`},
		"grok":  {buildGrokHookPEPServer, `{"hookEventName":"PreToolUse","sessionId":"external-1","toolName":"Bash","promptId":"call-%d"}`},
	} {
		t.Run(name, func(t *testing.T) {
			listener, err := hook.mount(eng, eng.sessionsMod, discardLog())
			if err != nil || listener == nil {
				t.Fatalf("mount = %v, %v", listener, err)
			}
			agent, other := name+"-bot", name+"-other-bot"
			bearer, otherBearer := tokenOf(agent), tokenOf(other)
			calls := 0
			answer := func(token string) string {
				calls++
				r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(hook.call, calls)))
				r.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				listener.Handler.ServeHTTP(w, r)
				return w.Body.String()
			}

			forbids.Store(false)
			if got := answer(bearer); strings.Contains(got, `"deny"`) {
				t.Fatalf("a call the policy allows was answered %s", got)
			}
			forbids.Store(true)
			for range 2 {
				if got := answer(bearer); !strings.Contains(got, `"deny"`) || !strings.Contains(got, "not here") {
					t.Fatalf("a call the policy refuses was answered %s", got)
				}
			}
			eventually(t, "the refusals to count for the agent", func() bool { return breaker.count(agent) == 2 })

			forbids.Store(false)
			if got := answer(bearer); !strings.Contains(got, `"deny"`) || !strings.Contains(got, agentSuspended) {
				t.Fatalf("a suspended agent's call was answered %s, want %q", got, agentSuspended)
			}
			if got := answer(otherBearer); strings.Contains(got, `"deny"`) {
				t.Fatalf("another agent's call was answered %s", got)
			}

			// The bus delivers in order, so the count of a later refusal says that the
			// breaker's own was delivered, and that it counted for nobody.
			forbids.Store(true)
			answer(otherBearer)
			eventually(t, "the other agent's refusal to count", func() bool { return breaker.count(other) == 1 })
			if n := breaker.count(agent); n != 2 {
				t.Fatalf("the breaker counted its own refusal: %d findings, want 2", n)
			}
		})
	}
}
