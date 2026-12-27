// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// removalWorld is an organization with an administrator, an editor and an identity.
type removalWorld struct {
	*harness
	tenant        model.TenantID
	admin, editor string
	identity      model.ID
}

func newRemovalWorld(t *testing.T, h *harness) *removalWorld {
	t.Helper()
	super := h.adminLogin()
	w := &removalWorld{harness: h, tenant: h.createOrg(super, "agent-removal")}
	w.admin = h.tenantTokenRole(super, w.tenant, "admin@agent-removal.example", auth.RoleAdmin)
	w.editor = h.tenantTokenRole(super, w.tenant, "editor@agent-removal.example", auth.RoleEditor)
	h.elevate(w.admin)
	h.elevate(w.editor)
	ctx := context.Background()
	if err := h.st.Mutate(ctx, w.tenant, func(sc store.Scope) error {
		id, err := sc.Identities().Create(ctx, model.Identity{Name: "svc-reports", Kind: "nhi", ExternalID: "svc-reports"})
		w.identity = id.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *removalWorld) agentWith(identity model.ID) model.ID {
	w.t.Helper()
	var id model.ID
	if err := w.st.Mutate(context.Background(), w.tenant, func(sc store.Scope) error {
		a, err := sc.Agents().Create(context.Background(), model.Agent{
			Name: "reports", Kind: "assistant", ExternalID: "ext-reports", Status: model.StatusActive, IdentityID: identity,
		})
		id = a.ID
		return err
	}); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *removalWorld) remove(token string, id model.ID) resp {
	w.t.Helper()
	return w.do("DELETE", "/v1/agents/"+id.String(), token, nil, tenantHdr(w.tenant))
}

func (w *removalWorld) exists(id model.ID) bool {
	w.t.Helper()
	err := w.st.View(context.Background(), w.tenant, func(sc store.Scope) error {
		_, err := sc.Agents().Get(context.Background(), id)
		return err
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		w.t.Fatal(err)
	}
	return err == nil
}

// deletions is the stored metadata of every agent.delete entry of the agent.
func (w *removalWorld) deletions(id model.ID) []map[string]any {
	w.t.Helper()
	var out []map[string]any
	if err := w.st.View(context.Background(), w.tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(context.Background(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != "agent.delete" || ev.TargetID != id {
				return nil
			}
			entry := map[string]any{}
			if meta != "" {
				if err := json.Unmarshal([]byte(meta), &entry); err != nil {
					return err
				}
			}
			out = append(out, entry)
			return nil
		})
	}); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// The binding of an agent goes with the agent, so who may not unbind it may not delete it.
func TestAnAgentThatHasAnIdentityIsDeletedByWhoMayUnbindIt(t *testing.T) {
	w := newRemovalWorld(t, newHarness(t))
	bound := w.agentWith(w.identity)

	got := w.remove(w.editor, bound)
	e, _ := got.body["error"].(map[string]any)
	msg, _ := e["message"].(string)
	if got.code != http.StatusForbidden || e["code"] != "forbidden" || !strings.Contains(msg, `"governance:identity:admin"`) {
		t.Errorf("an editor's delete = %d %s, want 403 forbidden naming governance:identity:admin", got.code, got.raw)
	}
	if !w.exists(bound) || len(w.deletions(bound)) != 0 {
		t.Fatalf("the refused delete was written: exists = %v, record = %v", w.exists(bound), w.deletions(bound))
	}

	if got := w.remove(w.admin, bound); got.code != http.StatusNoContent || w.exists(bound) {
		t.Fatalf("an administrator's delete = %d %s, exists = %v", got.code, got.raw, w.exists(bound))
	}
	if all := w.deletions(bound); len(all) != 1 || all[0]["identity_from"] != w.identity.String() || all[0]["identity_to"] != "" {
		t.Fatalf("the record of the delete = %v, want one entry that names the identity %s", all, w.identity)
	}
}

func TestWhoEditsAnAgentWithNoIdentityStillDeletesIt(t *testing.T) {
	w := newRemovalWorld(t, newHarness(t))
	free := w.agentWith("")
	if got := w.remove(w.editor, free); got.code != http.StatusNoContent || w.exists(free) {
		t.Fatalf("an editor's delete = %d %s, exists = %v, want 204 and gone", got.code, got.raw, w.exists(free))
	}
	if all := w.deletions(free); len(all) != 1 || all[0]["identity_from"] != nil {
		t.Fatalf("the record of the delete = %v, want one entry that names no identity", all)
	}
	if got := w.remove(w.editor, free); got.code != http.StatusNotFound {
		t.Fatalf("a second delete = %d %s, want 404", got.code, got.raw)
	}
}

// bindingFirstStore binds the agent at the start of the next write, after the handler asked
// whether the caller may delete it.
type bindingFirstStore struct {
	store.Store
	armed atomic.Bool
	bind  func(context.Context, store.Scope) error
}

func (s *bindingFirstStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return s.Store.Mutate(ctx, tenant, func(sc store.Scope) error {
		if s.armed.Swap(false) {
			if err := s.bind(ctx, sc); err != nil {
				return err
			}
		}
		return fn(sc)
	})
}

func TestAnAgentBoundMeanwhileIsNotDeleted(t *testing.T) {
	wrapped := new(bindingFirstStore)
	w := newRemovalWorld(t, newHarnessOpts(t, func(o *api.Options) {
		wrapped.Store = o.Store
		o.Store = wrapped
	}))
	free := w.agentWith("")
	wrapped.bind = func(ctx context.Context, sc store.Scope) error {
		a, err := sc.Agents().Get(ctx, free)
		if err != nil {
			return err
		}
		a.IdentityID = w.identity
		_, err = sc.Agents().Update(ctx, a)
		return err
	}
	wrapped.armed.Store(true)
	got := w.remove(w.editor, free)
	if wrapped.armed.Load() {
		t.Fatalf("refused before the write: %d %s", got.code, got.raw)
	}
	if e, _ := got.body["error"].(map[string]any); got.code != http.StatusConflict || e["code"] != "conflict" {
		t.Errorf("%d %s, want 409 conflict", got.code, got.raw)
	}
	if !w.exists(free) || len(w.deletions(free)) != 0 {
		t.Fatal("the refused delete was written")
	}
}
