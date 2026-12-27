// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func wantExternalIDTaken(t *testing.T, what string, got resp) {
	t.Helper()
	e, _ := got.body["error"].(map[string]any)
	if got.code != http.StatusConflict || e["code"] != "conflict" || e["message"] != "Another agent of this organization has this external ID: give each agent its own." {
		t.Errorf("%s: %d %s, want 409 conflict that names the external ID", what, got.code, got.raw)
	}
}

// What an agent may do is looked up by its external id, so no request gives an agent the one
// another agent has, whoever asks and wherever the other agent is.
func TestTwoAgentsAreNotGivenTheSameExternalID(t *testing.T) {
	w := newBindingWorld(t, newHarness(t))
	hdr := tenantHdr(w.tenant)
	dept := w.do("POST", "/v1/workspaces", w.super, map[string]any{"name": "Payments", "slug": "payments"}, hdr)
	if dept.code != http.StatusCreated {
		t.Fatalf("create department = %d %s", dept.code, dept.raw)
	}
	ws := dept.body["id"].(string)
	const email, password = "confined@agent-binding.example", "memberpass1"
	if r := w.do("POST", "/v1/users", w.super, map[string]any{"email": email, "password": password,
		"tenant": w.tenant.String(), "role": auth.RoleEditor, "workspace_id": ws}, nil); r.code != http.StatusCreated {
		t.Fatalf("create user = %d %s", r.code, r.raw)
	}
	login := w.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password}, nil)
	if login.code != http.StatusOK {
		t.Fatalf("login = %d %s", login.code, login.raw)
	}
	confined := login.body["token"].(string)

	for who, c := range map[string]struct{ token, ws string }{
		"editor": {w.editor, ""}, "administrator": {w.admin, ""}, "editor of a department": {confined, ws},
	} {
		body := func(ext string) map[string]any {
			return map[string]any{"name": "twin of " + who, "kind": "assistant", "external_id": ext, "workspace_id": c.ws}
		}
		wantExternalIDTaken(t, who+" creates", w.do("POST", "/v1/agents", c.token, body("ext-reports"), hdr))
		made := w.do("POST", "/v1/agents", c.token, body("ext of "+who), hdr)
		if made.code != http.StatusCreated {
			t.Fatalf("%s creates with a free external id = %d %s", who, made.code, made.raw)
		}
		path := "/v1/agents/" + made.body["id"].(string)
		wantExternalIDTaken(t, who+" updates", w.do("PATCH", path, c.token, body("ext-reports"), hdr))
		if a := w.stored(made.body["id"].(string)); a.ExternalID != "ext of "+who {
			t.Errorf("%s: the refused update gave the external id %q", who, a.ExternalID)
		}
		for name, ext := range map[string]string{"its own": "ext of " + who, "another free one": "other ext of " + who, "none": ""} {
			if got := w.do("PATCH", path, c.token, body(ext), hdr); got.code != http.StatusOK {
				t.Errorf("%s gives the agent %s: %d %s", who, name, got.code, got.raw)
			}
		}
	}
	// No external id is nobody's: any number of agents may have none.
	for range 2 {
		if got := w.do("POST", "/v1/agents", w.editor, map[string]any{"name": "plain", "kind": "assistant"}, hdr); got.code != http.StatusCreated {
			t.Errorf("an agent with no external id = %d %s", got.code, got.raw)
		}
	}
}

// Agents that shared an external id before it was refused can still be edited and told apart.
func TestAgentsThatShareAnExternalIDAreStillEdited(t *testing.T) {
	w := newBindingWorld(t, newHarness(t))
	var twin model.Agent
	if err := w.st.Mutate(context.Background(), w.tenant, func(sc store.Scope) error {
		var err error
		twin, err = sc.Agents().Create(context.Background(), model.Agent{
			Name: "twin", Kind: "assistant", ExternalID: "ext-reports", Status: model.StatusActive,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	path := "/v1/agents/" + twin.ID.String()
	for _, ext := range []string{"ext-reports", "ext-twin"} {
		got := w.do("PATCH", path, w.editor, map[string]any{"name": "renamed", "kind": "assistant", "external_id": ext}, tenantHdr(w.tenant))
		if got.code != http.StatusOK || got.body["external_id"] != ext {
			t.Fatalf("external id %s: %d %s, want the edit", ext, got.code, got.raw)
		}
	}
	wantExternalIDTaken(t, "back to the shared one",
		w.do("PATCH", path, w.editor, map[string]any{"name": "renamed", "kind": "assistant", "external_id": "ext-reports"}, tenantHdr(w.tenant)))
}

func TestGRPCDoesNotGiveTwoAgentsTheSameExternalID(t *testing.T) {
	w := newBindingWorld(t, newHarness(t))
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := w.srv.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+w.editor)
	cl := apiv1.NewControlPlaneClient(conn)

	create := func(ext string) error {
		_, err := cl.CreateAgent(ctx, &apiv1.CreateAgentRequest{Tenant: w.tenant.String(), Name: "twin", Kind: "assistant", ExternalId: ext})
		return err
	}
	if err := create("ext-reports"); status.Code(err) != codes.Aborted {
		t.Errorf("the external id of another agent: %v, want %s, the conflict of REST", err, codes.Aborted)
	}
	if err := create("ext-free"); err != nil {
		t.Errorf("a free external id: %v", err)
	}
}
