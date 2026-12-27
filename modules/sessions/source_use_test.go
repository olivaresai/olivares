// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// sourceBindings is a SourceAccess that forbids what forbid names ("<kind> <ref>") and
// records what it was asked.
type sourceBindings struct {
	mu     sync.Mutex
	forbid map[string]bool
	uses   []SourceUse
}

func (b *sourceBindings) MayUseSource(_ context.Context, _ model.TenantID, use SourceUse, kind, ref string) (SourceVerdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.uses = append(b.uses, use)
	if b.forbid[kind+" "+ref] {
		return SourceVerdict{Reason: "forbidden by a scope binding (deny-closed)", Binding: "fixture-binding"}, nil
	}
	return SourceVerdict{Allowed: true}, nil
}

func (b *sourceBindings) set(key string, forbidden bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.forbid[key] = forbidden
}

func (b *sourceBindings) lastUse() SourceUse {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.uses[len(b.uses)-1]
}

// A session's model and provider are asked of the organization's source bindings when it is
// launched, and every request its tool sends to a provider is asked again for the model it
// names, on the bindings as they are then: a forbid written while the session runs refuses
// its next request. Nothing a launch hands its proxy skips the question.
func TestASessionAsksTheSourceBindingsAtLaunchAndAtEachRequest(t *testing.T) {
	m, tenant, runner, _, _, rec, prof := boundHarness(t)
	b := &sourceBindings{forbid: map[string]bool{}}
	m.rt.SourceAccess = b
	ctx := context.Background()
	launch := func(modelName string) (runDTO, error) {
		return m.createRun(ctx, tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative,
			Actor: "user:d19", ActorKind: model.ActorUser, ProviderProfileRef: prof.Ref, Model: modelName,
		})
	}

	b.set("model lab-forbidden", true)
	if _, err := launch("lab-forbidden"); err == nil || !strings.Contains(err.Error(), "does not let you use the model lab-forbidden") {
		t.Errorf("a launch on a forbidden model = %v, want the bindings' refusal", err)
	}
	b.set("provider "+rec.Ref, true)
	if _, err := launch("lab-ok"); err == nil || !strings.Contains(err.Error(), "does not let you use the provider "+rec.Ref) {
		t.Errorf("a launch on a forbidden provider = %v, want the bindings' refusal", err)
	}
	b.set("provider "+rec.Ref, false)

	dto, err := launch("lab-ok")
	if err != nil {
		t.Fatalf("a launch on an allowed model and provider: %v", err)
	}
	spec := runner.lastSpec()
	if spec.NetworkPolicy == nil || spec.NetworkPolicy.UseModel == nil {
		t.Fatal("the session's proxy does not ask about the model of each request")
	}
	use := spec.NetworkPolicy.UseModel
	if err := use(ctx, "lab-ok"); err != nil {
		t.Errorf("a request on the session's allowed model is refused: %v", err)
	}
	if err := use(ctx, "lab-forbidden"); err == nil || !strings.Contains(err.Error(), "lab-forbidden") {
		t.Errorf("a request on a forbidden model = %v, want the bindings' refusal", err)
	}
	if got := b.lastUse(); got.Session == "" {
		t.Errorf("a request is decided without its session: %+v", got)
	}
	// A request naming no model the proxy can read is the session's own model's.
	if err := use(ctx, ""); err != nil {
		t.Errorf("a request naming no model, on an allowed session model, is refused: %v", err)
	}
	b.set("model lab-ok", true) // written while the session runs
	if err := use(ctx, ""); err == nil {
		t.Error("a request naming no model is allowed after the session's own model was forbidden")
	}
	if err := use(ctx, "lab-ok"); err == nil {
		t.Error("a request on a model forbidden while the session runs is allowed")
	}
	_ = dto
}

// keyLists is a SourceAccess with the allow lists and forbids of provider profiles and keys:
// a listed source names the use or refuses it without a binding, a forbid refuses it by one.
type keyLists map[string]string

func (b keyLists) MayUseSource(_ context.Context, _ model.TenantID, _ SourceUse, kind, ref string) (SourceVerdict, error) {
	switch b[kind+" "+ref] {
	case "named":
		return SourceVerdict{Allowed: true, Assigned: true}, nil
	case "others":
		return SourceVerdict{Reason: "actor is out of the source's scope (deny-closed)"}, nil
	case "forbidden":
		return SourceVerdict{Reason: "forbidden by a scope binding (deny-closed)", Binding: "fixture-binding"}, nil
	}
	return SourceVerdict{Allowed: true}, nil
}

// Assigning the key to other people while a session runs on an assigned profile of it changes
// nothing for that session, at launch or at its next request. A forbid on the key refuses
// both, and so does the key's allow list where the profile was assigned to nobody.
func TestAnAssignmentOnTheKeyLeavesTheSessionsOfItsAssignedProfiles(t *testing.T) {
	for _, tc := range []struct {
		profile, key string
		refused      string // "" when allowed
	}{
		{"named", "", ""},
		{"named", "others", ""},
		{"named", "named", ""},
		{"named", "forbidden", "key"},
		{"", "others", "key"},
		{"", "named", ""},
		{"", "forbidden", "key"},
		{"others", "named", "profile"},
		{"forbidden", "named", "profile"},
	} {
		t.Run("profile "+tc.profile+", key "+tc.key, func(t *testing.T) {
			m, tenant, runner, _, _, rec, prof := boundHarness(t)
			lists := keyLists{}
			m.rt.SourceAccess = lists
			ctx := context.Background()
			launch := func() error {
				_, err := m.createRun(ctx, tenant, CreateRunParams{
					Transport: TransportStreamJSON, Isolation: IsolationNative,
					Actor: "user:d19", ActorKind: model.ActorUser, ProviderProfileRef: prof.Ref, Model: "lab-ok",
				})
				return err
			}
			if err := launch(); err != nil {
				t.Fatalf("a launch before any assignment: %v", err)
			}
			request := runner.lastSpec().NetworkPolicy.UseModel

			lists["profile "+prof.Ref], lists["profile "+rec.Ref] = tc.profile, tc.key
			want := map[string]string{"": "", "key": "provider profile " + rec.Ref, "profile": "provider profile " + prof.Ref}[tc.refused]
			for what, err := range map[string]error{"the running session's next request": request(ctx, "lab-ok"), "a new launch": launch()} {
				if want == "" && err != nil {
					t.Errorf("%s = %v, want allowed", what, err)
				}
				if want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
					t.Errorf("%s = %v, want the refusal of the %s", what, err, want)
				}
			}
		})
	}
}
