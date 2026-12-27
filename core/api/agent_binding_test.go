// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// bindingWorld is an organization with an administrator, an editor, two identities and one
// agent bound to the first.
type bindingWorld struct {
	*harness
	tenant        model.TenantID
	super         string
	admin, editor string
	bound, other  string
	agent, path   string
}

func newBindingWorld(t *testing.T, h *harness) *bindingWorld {
	t.Helper()
	super := h.adminLogin()
	w := &bindingWorld{harness: h, super: super, tenant: h.createOrg(super, "agent-binding")}
	w.admin = h.tenantTokenRole(super, w.tenant, "admin@agent-binding.example", auth.RoleAdmin)
	w.editor = h.tenantTokenRole(super, w.tenant, "editor@agent-binding.example", auth.RoleEditor)
	h.elevate(super)
	h.elevate(w.admin)
	h.elevate(w.editor)
	ctx := context.Background()
	if err := h.st.Mutate(ctx, w.tenant, func(sc store.Scope) error {
		for ref, id := range map[string]*string{"svc-reports": &w.bound, "svc-billing": &w.other} {
			created, err := sc.Identities().Create(ctx, model.Identity{Name: ref, Kind: "nhi", ExternalID: ref})
			if err != nil {
				return err
			}
			*id = created.ID.String()
		}
		a, err := sc.Agents().Create(ctx, model.Agent{
			Name: "reports", Kind: "assistant", ExternalID: "ext-reports", Status: model.StatusActive, IdentityID: model.ID(w.bound),
		})
		w.agent = a.ID.String()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w.path = "/v1/agents/" + w.agent
	return w
}

func (w *bindingWorld) patch(token string, body map[string]any) resp {
	w.t.Helper()
	return w.do("PATCH", w.path, token, body, tenantHdr(w.tenant))
}

func (w *bindingWorld) stored(id string) model.Agent {
	w.t.Helper()
	var a model.Agent
	if err := w.st.View(context.Background(), w.tenant, func(sc store.Scope) error {
		var err error
		a, err = sc.Agents().Get(context.Background(), model.ID(id))
		return err
	}); err != nil {
		w.t.Fatal(err)
	}
	return a
}

func (w *bindingWorld) lastUpdate() map[string]any {
	w.t.Helper()
	all := agentUpdates(w.t, w.harness, w.tenant, w.agent)
	if len(all) == 0 {
		w.t.Fatal("the record holds no agent.update entry")
	}
	return all[len(all)-1].meta
}

func wantBindingRefusal(t *testing.T, got resp) {
	t.Helper()
	e, _ := got.body["error"].(map[string]any)
	msg, _ := e["message"].(string)
	if got.code != http.StatusForbidden || e["code"] != "forbidden" || !strings.Contains(msg, `"governance:identity:admin"`) {
		t.Fatalf("%d %s, want 403 forbidden naming governance:identity:admin", got.code, got.raw)
	}
}

// Who edits an agent keeps the identity it is bound to: a field the update leaves out is not a
// request to remove it, and neither is the same value sent back.
func TestAnUpdateThatLeavesOutTheIdentityOfAnAgentKeepsIt(t *testing.T) {
	w := newBindingWorld(t, newHarness(t))
	for name, body := range map[string]map[string]any{
		"identity and external id left out": {"name": "monthly reports", "kind": "assistant"},
		"identity left out":                 {"name": "monthly reports", "kind": "assistant", "external_id": "ext-reports"},
		"both null":                         {"name": "monthly reports", "kind": "assistant", "external_id": nil, "identity_id": nil},
		"both sent back unchanged":          {"name": "monthly reports", "kind": "assistant", "external_id": "ext-reports", "identity_id": w.bound},
	} {
		for who, token := range map[string]string{"editor": w.editor, "administrator": w.admin} {
			t.Run(name+", by an "+who, func(t *testing.T) {
				got := w.patch(token, body)
				if got.code != http.StatusOK || got.body["name"] != "monthly reports" || got.body["identity_id"] != w.bound || got.body["external_id"] != "ext-reports" {
					t.Fatalf("%d %s, want the edit with the identity and the external id kept", got.code, got.raw)
				}
				if meta := w.lastUpdate(); meta["identity_from"] != nil || meta["identity_to"] != nil {
					t.Fatalf("an edit that keeps the identity names a change of it: %v", meta)
				}
			})
		}
	}
}

// Changing the identity of an agent is refused to who may only edit it, whole: nothing else of
// the refused update is written. The external id counts, because enforcement reaches the
// identity of an agent through it.
func TestWhoEditsAnAgentCannotChangeItsIdentity(t *testing.T) {
	w := newBindingWorld(t, newHarness(t))
	for name, change := range map[string]map[string]any{
		"removes it":                         {"identity_id": ""},
		"another one":                        {"identity_id": w.other},
		"blank":                              {"identity_id": " "},
		"another external id":                {"external_id": "ext-free"},
		"no external id":                     {"external_id": ""},
		"another external id, same identity": {"external_id": "ext-free", "identity_id": w.bound},
		"removes it, in the same department": {"identity_id": "", "workspace_id": ""},
	} {
		t.Run(name, func(t *testing.T) {
			body := map[string]any{"name": "renamed", "kind": "assistant"}
			for k, v := range change {
				body[k] = v
			}
			wantBindingRefusal(t, w.patch(w.editor, body))
			a := w.stored(w.agent)
			if a.IdentityID.String() != w.bound || a.ExternalID != "ext-reports" || a.Name != "reports" {
				t.Fatalf("the refused update changed the agent: %+v", a)
			}
		})
	}
	if n := len(agentUpdates(t, w.harness, w.tenant, w.agent)); n != 0 {
		t.Fatalf("%d agent.update entries for refused updates", n)
	}
}

// Creating an agent already bound is binding it.
func TestWhoCreatesAnAgentCannotBindIt(t *testing.T) {
	w := newBindingWorld(t, newHarness(t))
	hdr := tenantHdr(w.tenant)
	body := map[string]any{"name": "twin", "kind": "assistant", "identity_id": w.bound}
	wantBindingRefusal(t, w.do("POST", "/v1/agents", w.editor, body, hdr))

	for name, unbound := range map[string]any{"empty": "", "null": nil} {
		body["identity_id"] = unbound
		if got := w.do("POST", "/v1/agents", w.editor, body, hdr); got.code != http.StatusCreated || got.body["identity_id"] != nil {
			t.Fatalf("%s identity: %d %s, want an agent with no identity", name, got.code, got.raw)
		}
	}

	body["identity_id"] = w.bound
	got := w.do("POST", "/v1/agents", w.admin, body, hdr)
	if got.code != http.StatusCreated || got.body["identity_id"] != w.bound {
		t.Fatalf("administrator: %d %s, want the agent bound", got.code, got.raw)
	}
	created := got.body["id"].(string)
	if meta := auditMeta(t, w.harness, w.tenant, "agent.create", created); meta["identity_from"] != "" || meta["identity_to"] != w.bound {
		t.Fatalf("agent.create names %v, want the identity it was bound to", meta)
	}
}

// Who holds the permission of the bind route keeps changing the identity here, and the record
// names the identity before and after.
func TestAnAdministratorChangesTheIdentityOfAnAgentAndTheRecordNamesIt(t *testing.T) {
	w := newBindingWorld(t, newHarness(t))
	for _, step := range []struct {
		name             string
		change           map[string]any
		identity, extID  string
		from, to, extSet any
	}{
		{"another external id", map[string]any{"external_id": "ext-2"}, w.bound, "ext-2", w.bound, w.bound, true},
		{"another identity", map[string]any{"identity_id": w.other}, w.other, "ext-2", w.bound, w.other, nil},
		{"none", map[string]any{"identity_id": ""}, "", "ext-2", w.other, "", nil},
	} {
		body := map[string]any{"name": "reports", "kind": "assistant"}
		for k, v := range step.change {
			body[k] = v
		}
		if got := w.patch(w.admin, body); got.code != http.StatusOK {
			t.Fatalf("%s: %d %s", step.name, got.code, got.raw)
		}
		if a := w.stored(w.agent); a.IdentityID.String() != step.identity || a.ExternalID != step.extID {
			t.Fatalf("%s: stored identity %q and external id %q, want %q and %q", step.name, a.IdentityID, a.ExternalID, step.identity, step.extID)
		}
		meta := w.lastUpdate()
		if meta["identity_from"] != step.from || meta["identity_to"] != step.to || meta["external_id_changed"] != step.extSet {
			t.Fatalf("%s: agent.update names %v, want %v to %v", step.name, meta, step.from, step.to)
		}
	}

	// An agent with no identity: an editor sets its external id, and leaving it out removes it.
	if got := w.patch(w.editor, map[string]any{"name": "reports", "kind": "assistant", "external_id": "ext-3"}); got.code != http.StatusOK || got.body["external_id"] != "ext-3" {
		t.Fatalf("an editor sets the external id of an unbound agent: %d %s", got.code, got.raw)
	}
	if got := w.patch(w.editor, map[string]any{"name": "reports", "kind": "assistant"}); got.code != http.StatusOK || got.body["external_id"] != nil {
		t.Fatalf("an unbound agent keeps an external id that is left out: %d %s", got.code, got.raw)
	}
}

// The binding names the agent by its external id, so binding one keeps the id it has.
func TestBindingAnAgentKeepsItsExternalID(t *testing.T) {
	w := newBindingWorld(t, newHarness(t))
	if got := w.patch(w.admin, map[string]any{"name": "reports", "kind": "assistant", "identity_id": ""}); got.code != http.StatusOK || got.body["external_id"] != "ext-reports" {
		t.Fatalf("unbind: %d %s, want the external id kept", got.code, got.raw)
	}
	got := w.patch(w.admin, map[string]any{"name": "reports", "kind": "assistant", "identity_id": w.other})
	if a := w.stored(w.agent); got.code != http.StatusOK || a.IdentityID.String() != w.other || a.ExternalID != "ext-reports" {
		t.Fatalf("bind: %d %s, want the identity and the external id the agent had", got.code, got.raw)
	}
}

// rebindingStore changes the agent at the start of the next write, after the handler asked
// whether the caller may change its identity.
type rebindingStore struct {
	store.Store
	armed  atomic.Bool
	change func(context.Context, store.Scope) error
}

func (s *rebindingStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return s.Store.Mutate(ctx, tenant, func(sc store.Scope) error {
		if s.armed.Swap(false) {
			if err := s.change(ctx, sc); err != nil {
				return err
			}
		}
		return fn(sc)
	})
}

// An editor's update that changed nothing of the identity when it was asked about, and would by
// the time it is written, is refused and not written.
func TestAnUpdateDoesNotUndoABindingMadeMeanwhile(t *testing.T) {
	wrapped := new(rebindingStore)
	w := newBindingWorld(t, newHarnessOpts(t, func(o *api.Options) {
		wrapped.Store = o.Store
		o.Store = wrapped
	}))
	rebind := func(to string) func(context.Context, store.Scope) error {
		return func(ctx context.Context, sc store.Scope) error {
			a, err := sc.Agents().Get(ctx, model.ID(w.agent))
			if err != nil {
				return err
			}
			a.IdentityID = model.ID(to)
			_, err = sc.Agents().Update(ctx, a)
			return err
		}
	}
	refused := func(name string, body map[string]any) {
		t.Helper()
		before := w.stored(w.agent)
		wrapped.armed.Store(true)
		got := w.patch(w.editor, body)
		if wrapped.armed.Load() {
			t.Fatalf("%s: refused before the write: %d %s", name, got.code, got.raw)
		}
		if e, _ := got.body["error"].(map[string]any); got.code != http.StatusConflict || e["code"] != "conflict" {
			t.Fatalf("%s: %d %s, want 409 conflict", name, got.code, got.raw)
		}
		if after := w.stored(w.agent); after.Version != before.Version || after.Name != before.Name {
			t.Fatalf("%s: the refused update was written: %+v", name, after)
		}
	}
	wrapped.change = rebind(w.other)
	refused("the identity sent back is no longer the agent's", map[string]any{"name": "late", "kind": "assistant", "identity_id": w.bound})

	if got := w.patch(w.admin, map[string]any{"name": "reports", "kind": "assistant", "identity_id": ""}); got.code != http.StatusOK {
		t.Fatalf("unbind: %d %s", got.code, got.raw)
	}
	wrapped.change = rebind(w.bound)
	refused("a new external id for an agent bound meanwhile", map[string]any{"name": "late", "kind": "assistant", "external_id": "ext-free"})
}

func auditMeta(t *testing.T, h *harness, tenant model.TenantID, action, target string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(context.Background(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != action || ev.TargetID.String() != target || meta == "" {
				return nil
			}
			return json.Unmarshal([]byte(meta), &out)
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
