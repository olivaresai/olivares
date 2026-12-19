// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/audit"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

func TestGRPCListAgentsWorkspaceConfinement(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "workspace-list")
	otherTenant := h.createOrg(admin, "other-tenant")
	h.elevate(admin)
	workspaces := make(map[string]string)
	for _, name := range []string{"alpha", "beta", "empty"} {
		r := h.do("POST", "/v1/workspaces", admin, map[string]any{"name": name, "slug": name}, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("create workspace %s = %d %s", name, r.code, r.raw)
		}
		workspaces[name] = r.body["id"].(string)
	}
	list := h.do("GET", "/v1/workspaces", admin, nil, tenantHdr(tenant))
	for _, item := range list.body["items"].([]any) {
		if ws := item.(map[string]any); ws["slug"] == "default" {
			workspaces["default"] = ws["id"].(string)
		}
	}
	agents := make(map[string]string)
	for _, row := range []struct{ name, workspace string }{
		{"alpha-first", "alpha"}, {"beta-agent", "beta"}, {"unassigned", ""}, {"alpha-last", "alpha"},
	} {
		r := h.do("POST", "/v1/agents", admin, map[string]any{
			"name": row.name, "kind": "test", "workspace_id": workspaces[row.workspace],
		}, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("create agent %s = %d %s", row.name, r.code, r.raw)
		}
		agents[row.name] = r.body["id"].(string)
	}
	if r := h.do("POST", "/v1/agents", admin, map[string]any{"name": "other-tenant-agent", "kind": "test"}, tenantHdr(otherTenant)); r.code != http.StatusCreated {
		t.Fatalf("create other tenant agent = %d %s", r.code, r.raw)
	}
	tokens := make(map[string]string)
	for _, name := range []string{"alpha", "beta", "empty", "default", "tenant-wide"} {
		email := name + "@workspace.test"
		r := h.do("POST", "/v1/users", admin, map[string]any{
			"email": email, "password": "workspace-list-test1", "tenant": tenant.String(),
			"role": auth.RoleViewer, "workspace_id": workspaces[name],
		}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create user %s = %d %s", name, r.code, r.raw)
		}
		r = h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "workspace-list-test1"}, nil)
		if r.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", name, r.code, r.raw)
		}
		tokens[name] = r.body["token"].(string)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := h.srv.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cl := apiv1.NewControlPlaneClient(conn)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	for _, tc := range []struct {
		name string
		want []string
	}{
		{"alpha", []string{agents["alpha-first"], agents["alpha-last"]}},
		{"beta", []string{agents["beta-agent"]}},
		{"empty", nil},
		// A row created without a workspace belongs to the default workspace.
		{"default", []string{agents["unassigned"]}},
		{"tenant-wide", []string{agents["alpha-first"], agents["alpha-last"], agents["beta-agent"], agents["unassigned"]}},
	} {
		for _, limit := range []int{1, 50} {
			t.Run(tc.name+"/limit="+strconv.Itoa(limit), func(t *testing.T) {
				authCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+tokens[tc.name])
				var got []string
				cursor := ""
				for page := 0; ; page++ {
					if page > len(agents) {
						t.Fatal("pagination did not terminate")
					}
					rest := h.do("GET", "/v1/agents?limit="+strconv.Itoa(limit)+"&cursor="+url.QueryEscape(cursor), tokens[tc.name], nil, tenantHdr(tenant))
					if rest.code != http.StatusOK {
						t.Fatalf("REST list = %d %s", rest.code, rest.raw)
					}
					list, err := cl.ListAgents(authCtx, &apiv1.ListAgentsRequest{Tenant: tenant.String(), Limit: int32(limit), Cursor: cursor})
					if err != nil {
						t.Fatalf("gRPC list: %v", err)
					}
					var restIDs, grpcIDs []string
					for _, item := range rest.body["items"].([]any) {
						restIDs = append(restIDs, item.(map[string]any)["id"].(string))
					}
					for _, agent := range list.GetAgents() {
						grpcIDs = append(grpcIDs, agent.GetId())
						if agent.GetTenantId() != tenant.String() {
							t.Errorf("agent %s belongs to tenant %s", agent.GetId(), agent.GetTenantId())
						}
					}
					restCursor, _ := rest.body["cursor"].(string)
					if !slices.Equal(grpcIDs, restIDs) || list.GetCursor() != restCursor || list.GetHasMore() != rest.body["has_more"] {
						t.Fatalf("page %d: gRPC IDs=%v cursor=%q has_more=%v; REST IDs=%v cursor=%q has_more=%v",
							page, grpcIDs, list.GetCursor(), list.GetHasMore(), restIDs, restCursor, rest.body["has_more"])
					}
					got = append(got, grpcIDs...)
					if !list.GetHasMore() {
						break
					}
					cursor = list.GetCursor()
				}
				slices.Sort(got)
				want := slices.Clone(tc.want)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Fatalf("agent IDs = %v, want %v", got, want)
				}
			})
		}
	}
	for _, tc := range []struct {
		name, token string
		wantHTTP    int
		wantGRPC    codes.Code
	}{
		{"anonymous", "", http.StatusUnauthorized, codes.Unauthenticated},
		{"other-tenant", tokens["alpha"], http.StatusForbidden, codes.PermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authCtx := ctx
			if tc.token != "" {
				authCtx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+tc.token)
			}
			_, err := cl.ListAgents(authCtx, &apiv1.ListAgentsRequest{Tenant: otherTenant.String()})
			rest := h.do("GET", "/v1/agents", tc.token, nil, tenantHdr(otherTenant))
			if status.Code(err) != tc.wantGRPC || rest.code != tc.wantHTTP {
				t.Fatalf("gRPC=%v REST=%d, want %v/%d", status.Code(err), rest.code, tc.wantGRPC, tc.wantHTTP)
			}
		})
	}
}

func TestGRPCControlPlane(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := h.srv.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cl := apiv1.NewControlPlaneClient(conn)
	ctx := context.Background()
	authCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+admin)

	// GetServerInfo needs no auth.
	info, err := cl.GetServerInfo(ctx, &apiv1.Empty{})
	if err != nil || info.GetSetupRequired() {
		t.Fatalf("server info = %v %v", info, err)
	}

	// CreateAgent through the auth interceptor (same authz path as REST).
	ag, err := cl.CreateAgent(authCtx, &apiv1.CreateAgentRequest{Tenant: tenant.String(), Name: "grpc-bot", Kind: "claude-code"})
	if err != nil || ag.GetId() == "" {
		t.Fatalf("create agent = %v %v", ag, err)
	}
	if ag.GetTenantId() != tenant.String() {
		t.Fatalf("agent tenant = %s, want %s", ag.GetTenantId(), tenant)
	}

	// It is listable.
	list, err := cl.ListAgents(authCtx, &apiv1.ListAgentsRequest{Tenant: tenant.String()})
	if err != nil || len(list.GetAgents()) != 1 {
		t.Fatalf("list = %v %v", list, err)
	}

	// Unauthenticated mutation is rejected.
	if _, err := cl.CreateAgent(ctx, &apiv1.CreateAgentRequest{Tenant: tenant.String(), Name: "x", Kind: "y"}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("unauth create code = %v, want Unauthenticated", status.Code(err))
	}

	// VerifyAudit returns a healthy report.
	vr, err := cl.VerifyAudit(authCtx, &apiv1.VerifyAuditRequest{Tenant: tenant.String()})
	if err != nil || !vr.GetChainOk() {
		t.Fatalf("verify audit = %v %v", vr, err)
	}

	// ...AND IT CAN SAY WHICH OF THREE THINGS IS TRUE OF THE CHECKPOINTS (2026-08-06).
	// `checkpoints_ok` is a boolean and a young chain has no checkpoints yet, so `false` meant
	// two opposite things: "a checkpoint exists and did NOT verify" (tamper, act now) and
	// "nothing has been attested yet" (normal, wait). REST has carried ok|failed|pending from
	// the start; this surface could not express it, so a client saw ok=true beside
	// checkpoints_ok=false and had nothing to go on. This fixture IS a young chain — no
	// checkpoint has been written — which is precisely the case the boolean could not name.
	if got := vr.GetCheckpointStatus(); got != string(audit.CheckpointStatusPending) {
		t.Errorf("checkpoint_status = %q, want %q on a chain with nothing attested yet",
			got, audit.CheckpointStatusPending)
	}
	if vr.GetCheckpointsOk() {
		t.Errorf("checkpoints_ok = true with no checkpoint written; the boolean must keep its old meaning")
	}
	// The overall verdict must NOT be dragged down by a pending checkpoint: structural
	// verification already proves chain integrity, and refusing here would report every fresh
	// ledger as broken.
	if !vr.GetOk() {
		t.Errorf("ok = false on a healthy young chain; pending is not failed")
	}
}

// The gRPC GetServerInfo mirrors the REST badge: it carries the same attested
// display-only license labels (plan, support tier) and gates nothing.
func TestGRPCServerInfoLicenseLabels(t *testing.T) {
	// CHANGED BY: a TERM, because v8 is term-only. What this test is about — the
	// display-only labels and the fact that nothing is gated — is unaffected.
	licNow := time.Now().UTC()
	blob, err := license.Sign(license.Claims{
		Licensee: "Beta Corp", Plan: "commercial", SupportTier: "standard",
		IssuedAt: licNow, ExpiresAt: licNow.Add(365 * 24 * time.Hour),
	}, license.DevPrivateKey())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	h := newHarnessOpts(t, func(o *api.Options) {
		o.LicenseBlob = blob
		o.LicensePublicKey = license.DefaultPublicKey()
	})

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := h.srv.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	info, err := apiv1.NewControlPlaneClient(conn).GetServerInfo(context.Background(), &apiv1.Empty{})
	if err != nil {
		t.Fatalf("server info = %v", err)
	}
	if info.GetLicenseStatus() != "valid" || info.GetLicenseLicensee() != "Beta Corp" {
		t.Fatalf("license status/licensee = (%q,%q)", info.GetLicenseStatus(), info.GetLicenseLicensee())
	}
	if info.GetLicensePlan() != "commercial" || info.GetLicenseSupportTier() != "standard" {
		t.Fatalf("license labels = (plan=%q, support=%q); want commercial/standard", info.GetLicensePlan(), info.GetLicenseSupportTier())
	}
}

func TestGRPCCreateAgentWorkspaceConfinement(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) {
		o.Authorizer = auth.NewAuthorizer(nil, auth.WithScopedGrants(forbidsIndeterminateWrites{}))
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "workspace-create")
	h.elevate(admin)

	workspaces := make(map[string]string)
	for _, name := range []string{"alpha", "beta"} {
		r := h.do("POST", "/v1/workspaces", admin, map[string]any{"name": name, "slug": name}, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("create workspace %s = %d %s", name, r.code, r.raw)
		}
		workspaces[name] = r.body["id"].(string)
	}

	// Confined admin in workspace alpha, plus a viewer in beta to verify placement.
	tokens := make(map[string]string)
	for _, spec := range []struct{ key, role, ws string }{
		{"alpha-admin", auth.RoleAdmin, workspaces["alpha"]},
		{"beta-viewer", auth.RoleViewer, workspaces["beta"]},
		{"alpha-viewer", auth.RoleViewer, workspaces["alpha"]},
	} {
		email := spec.key + "@workspace.test"
		r := h.do("POST", "/v1/users", admin, map[string]any{
			"email": email, "password": "workspace-create-test1", "tenant": tenant.String(),
			"role": spec.role, "workspace_id": spec.ws,
		}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create user %s = %d %s", spec.key, r.code, r.raw)
		}
		r = h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "workspace-create-test1"}, nil)
		if r.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", spec.key, r.code, r.raw)
		}
		tokens[spec.key] = r.body["token"].(string)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := h.srv.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cl := apiv1.NewControlPlaneClient(conn)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	// 1. Confined admin creating in own workspace succeeds (matching REST 201) and lands in alpha.
	alphaAdminCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+tokens["alpha-admin"])
	restOwn := h.do("POST", "/v1/agents", tokens["alpha-admin"], map[string]any{
		"name": "rest-alpha-agent", "kind": "test", "workspace_id": workspaces["alpha"],
	}, tenantHdr(tenant))
	if restOwn.code != http.StatusCreated {
		t.Fatalf("REST confined create in own workspace = %d %s", restOwn.code, restOwn.raw)
	}
	grpcOwn, err := cl.CreateAgent(alphaAdminCtx, &apiv1.CreateAgentRequest{
		Tenant: tenant.String(), Name: "grpc-alpha-agent", Kind: "test", WorkspaceId: workspaces["alpha"],
	})
	if err != nil || grpcOwn.GetId() == "" {
		t.Fatalf("gRPC confined create in own workspace = (%v, %v), want success", grpcOwn, err)
	}

	// Verify the gRPC-created agent is visible in alpha and NOT in beta.
	alphaViewCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+tokens["alpha-viewer"])
	alphaList, err := cl.ListAgents(alphaViewCtx, &apiv1.ListAgentsRequest{Tenant: tenant.String()})
	if err != nil {
		t.Fatalf("list alpha: %v", err)
	}
	var alphaIDs []string
	for _, a := range alphaList.GetAgents() {
		alphaIDs = append(alphaIDs, a.GetId())
	}
	if !slices.Contains(alphaIDs, grpcOwn.GetId()) {
		t.Fatalf("gRPC-created agent %s not visible in alpha workspace list %v", grpcOwn.GetId(), alphaIDs)
	}
	betaViewCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+tokens["beta-viewer"])
	betaList, err := cl.ListAgents(betaViewCtx, &apiv1.ListAgentsRequest{Tenant: tenant.String()})
	if err != nil {
		t.Fatalf("list beta: %v", err)
	}
	for _, a := range betaList.GetAgents() {
		if a.GetId() == grpcOwn.GetId() {
			t.Fatalf("gRPC-created alpha agent %s leaked into beta workspace", grpcOwn.GetId())
		}
	}

	// 2. Confined admin attempting to create in another workspace, omitting workspace_id,
	// or passing an invalid/unknown workspace_id matches REST status codes.
	for _, tc := range []struct {
		name        string
		workspaceID string
		wantHTTP    int
		wantGRPC    codes.Code
	}{
		{"other-workspace", workspaces["beta"], http.StatusForbidden, codes.PermissionDenied},
		{"missing-workspace", "", http.StatusForbidden, codes.PermissionDenied},
		{"invalid-workspace", "not-a-uuid", http.StatusBadRequest, codes.InvalidArgument},
		{"unknown-workspace", "00000000-0000-0000-0000-000000000099", http.StatusForbidden, codes.PermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]any{"name": "rest-" + tc.name, "kind": "test"}
			if tc.workspaceID != "" {
				body["workspace_id"] = tc.workspaceID
			}
			rest := h.do("POST", "/v1/agents", tokens["alpha-admin"], body, tenantHdr(tenant))
			_, err := cl.CreateAgent(alphaAdminCtx, &apiv1.CreateAgentRequest{
				Tenant: tenant.String(), Name: "grpc-" + tc.name, Kind: "test", WorkspaceId: tc.workspaceID,
			})
			if rest.code != tc.wantHTTP || status.Code(err) != tc.wantGRPC {
				t.Fatalf("REST=%d (%s) gRPC=%v (%v), want %d/%v", rest.code, rest.raw, status.Code(err), err, tc.wantHTTP, tc.wantGRPC)
			}
		})
	}

	// 3. Tenant-wide admin can still create with or without workspace_id.
	adminCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+admin)
	agBeta, err := cl.CreateAgent(adminCtx, &apiv1.CreateAgentRequest{
		Tenant: tenant.String(), Name: "admin-beta-agent", Kind: "test", WorkspaceId: workspaces["beta"],
	})
	if err != nil || agBeta.GetId() == "" {
		t.Fatalf("tenant admin create in beta = (%v, %v), want success", agBeta, err)
	}
	betaList, err = cl.ListAgents(betaViewCtx, &apiv1.ListAgentsRequest{Tenant: tenant.String()})
	if err != nil {
		t.Fatalf("list beta after admin create: %v", err)
	}
	var betaIDs []string
	for _, a := range betaList.GetAgents() {
		betaIDs = append(betaIDs, a.GetId())
	}
	if !slices.Contains(betaIDs, agBeta.GetId()) {
		t.Fatalf("tenant admin beta agent %s missing from beta list %v", agBeta.GetId(), betaIDs)
	}
}
