// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// An agent is placed in a department by an administrator, as a person is: an editor keeps
// editing the agent itself but cannot move it to another department, and the record names
// who moved it and from which department to which. A run that follows an agent's placement
// would otherwise follow a placement any editor can change, with nothing in the record.
func TestAgentDepartmentIsAnAdministratorsWrite(t *testing.T) {
	h := newHarness(t)
	super := h.adminLogin()
	tenant := h.createOrg(super, "agent-move")
	hdr := tenantHdr(tenant)
	admin := h.tenantTokenRole(super, tenant, "admin@agent-move.example", auth.RoleAdmin)
	editor := h.tenantTokenRole(super, tenant, "editor@agent-move.example", auth.RoleEditor)
	me := h.do("GET", "/v1/auth/whoami", admin, nil, nil)
	adminID, _ := me.body["user_id"].(string)
	if adminID == "" {
		t.Fatalf("whoami: %d %s", me.code, me.raw)
	}
	adminActor := "user:" + adminID
	// Agent and department writes ask the step-up the console runs; both people have done it,
	// so what refuses the editor is the placement rule alone.
	h.elevate(super)
	h.elevate(admin)
	h.elevate(editor)
	department := func(name, slug string) string {
		t.Helper()
		ws := h.do("POST", "/v1/workspaces", super, map[string]any{"name": name, "slug": slug}, hdr)
		if ws.code != http.StatusCreated {
			t.Fatalf("workspace %s: %d %s", slug, ws.code, ws.raw)
		}
		return ws.body["id"].(string)
	}
	finance := department("Finance", "finance")
	legal := department("Legal", "legal")
	created := h.do("POST", "/v1/agents", admin, map[string]any{"name": "reports", "kind": "assistant", "workspace_id": finance}, hdr)
	if created.code != http.StatusCreated {
		t.Fatalf("create agent: %d %s", created.code, created.raw)
	}
	agent := created.body["id"].(string)
	path := "/v1/agents/" + agent
	placedIn := func() string {
		t.Helper()
		got := h.do("GET", path, admin, nil, hdr)
		if got.code != http.StatusOK {
			t.Fatalf("read agent: %d %s", got.code, got.raw)
		}
		ws, _ := got.body["workspace_id"].(string)
		return ws
	}

	t.Run("an editor edits the agent in its department", func(t *testing.T) {
		got := h.do("PATCH", path, editor, map[string]any{"name": "monthly reports", "kind": "assistant", "workspace_id": finance}, hdr)
		if got.code != http.StatusOK || got.body["name"] != "monthly reports" {
			t.Fatalf("editor's edit: %d %s", got.code, got.raw)
		}
	})

	t.Run("an editor cannot move it", func(t *testing.T) {
		for name, ws := range map[string]any{"to another department": legal, "out of every department": ""} {
			got := h.do("PATCH", path, editor, map[string]any{"name": "monthly reports", "kind": "assistant", "workspace_id": ws}, hdr)
			if got.code != http.StatusForbidden {
				t.Fatalf("%s: %d %s, want 403", name, got.code, got.raw)
			}
			e, _ := got.body["error"].(map[string]any)
			if msg, _ := e["message"].(string); e["code"] != "forbidden" || !strings.Contains(msg, "An administrator places an agent in a department") {
				t.Fatalf("%s: refusal %v, want forbidden saying an administrator places the agent", name, e)
			}
			if placedIn() != finance {
				t.Fatalf("%s: the refused move changed the agent's department", name)
			}
		}
	})

	t.Run("an administrator moves it, and the record names the move", func(t *testing.T) {
		got := h.do("PATCH", path, admin, map[string]any{"name": "monthly reports", "kind": "assistant", "workspace_id": legal}, hdr)
		if got.code != http.StatusOK || got.body["workspace_id"] != legal {
			t.Fatalf("administrator's move: %d %s", got.code, got.raw)
		}
		moves := agentUpdates(t, h, tenant, agent)
		var moved *agentUpdate
		for i := range moves {
			if moves[i].meta["workspace_to"] != nil {
				moved = &moves[i]
			}
		}
		if moved == nil {
			t.Fatalf("no agent.update entry names the move: %+v", moves)
		}
		want := map[string]any{"workspace_from": finance, "workspace_to": legal, "department_from": "Finance", "department_to": "Legal"}
		for k, v := range want {
			if moved.meta[k] != v {
				t.Errorf("meta[%s] = %v, want %v", k, moved.meta[k], v)
			}
		}
		if moved.actor != adminActor {
			t.Errorf("the move is recorded as %q, want the administrator who moved it, %q", moved.actor, adminActor)
		}
	})

	t.Run("an edit that keeps the department names no move", func(t *testing.T) {
		got := h.do("PATCH", path, editor, map[string]any{"name": "legal reports", "kind": "assistant", "workspace_id": legal}, hdr)
		if got.code != http.StatusOK {
			t.Fatalf("editor's edit: %d %s", got.code, got.raw)
		}
		moves := agentUpdates(t, h, tenant, agent)
		if last := moves[len(moves)-1]; last.meta["workspace_to"] != nil {
			t.Fatalf("an edit in place names a move: %v", last.meta)
		}
	})
}

type agentUpdate struct {
	actor string
	meta  map[string]any
}

// agentUpdates is every agent.update entry of agent in the tenant's record, oldest first, with
// its stored metadata (the audit list blinds it; the canonical walk carries it).
func agentUpdates(t *testing.T, h *harness, tenant model.TenantID, agent string) []agentUpdate {
	t.Helper()
	var out []agentUpdate
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(context.Background(), 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != "agent.update" || ev.TargetID.String() != agent {
				return nil
			}
			row := agentUpdate{actor: ev.Actor, meta: map[string]any{}}
			if meta != "" {
				if err := json.Unmarshal([]byte(meta), &row.meta); err != nil {
					return err
				}
			}
			out = append(out, row)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
