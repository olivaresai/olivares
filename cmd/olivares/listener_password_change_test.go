// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/sessions/hookpep"
)

// inferenceProxyPasswordProbe is the inference proxy listener's probe, set by the build
// that carries the proxy (appsgateway_test.go).
var inferenceProxyPasswordProbe func(t *testing.T, ctx context.Context, eng *engine, token string)

// TestEveryListenerRefusesAPasswordSomeoneElseTyped walks the engine's listener
// registry: every listener that admits a person's browser or token session
// refuses one whose account still holds a password an administrator typed, as
// REST and gRPC do. A listener added to the registry fails here until it names
// its probe, or why it admits no person session.
func TestEveryListenerRefusesAPasswordSomeoneElseTyped(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "typed.db"), DataDir: dir,
		Version: "typed-password-test", Logger: log, NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	const adminPassword, typed = "typed-admin-password-1", "typed-by-admin-1"
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "admin@typed.example", adminPassword); err != nil {
		t.Fatal(err)
	}
	adminToken, _, err := eng.authr.Login(ctx, "admin@typed.example", adminPassword, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := eng.authr.Authenticate(ctx, adminToken)
	if err != nil {
		t.Fatal(err)
	}
	tenant := createOrganizationFixture(t, eng.store, "Typed", "typed").TenantID
	person, err := eng.authr.CreateUser(ctx, admin, auth.NewUser{Email: "person@typed.example", Password: typed, Tenant: tenant, Role: auth.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.authr.SetPassword(ctx, admin, person.ID, typed); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(ctx, person.Email, typed, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := eng.authr.Authenticate(ctx, token); err != nil || !p.PasswordChangeRequired {
		t.Fatalf("fixture session = %+v %v, want one marked PasswordChangeRequired", p, err)
	}
	bearer := func(r *http.Request) *http.Request {
		r.Header.Set("Authorization", "Bearer "+token)
		return r
	}

	// Each probe runs the authentication step its listener runs, on the engine's
	// own authenticator, and fails the test when the session is admitted.
	probes := map[string]func(t *testing.T){
		"http": func(t *testing.T) {
			rec := httptest.NewRecorder()
			eng.api.Handler().ServeHTTP(rec, bearer(httptest.NewRequest(http.MethodGet, "/v1/tenants", nil)))
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "password_change_required") {
				t.Errorf("REST = %d %s, want 403 password_change_required", rec.Code, rec.Body)
			}
		},
		"grpc": func(t *testing.T) {
			lis, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			gs := eng.api.NewGRPCServer()
			go func() { _ = gs.Serve(lis) }()
			t.Cleanup(gs.Stop)
			conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			rpc := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
			_, err = apiv1.NewControlPlaneClient(conn).ListAgents(rpc, &apiv1.ListAgentsRequest{Tenant: tenant.String()})
			if status.Code(err) != codes.PermissionDenied {
				t.Errorf("gRPC ListAgents = %v, want PermissionDenied", err)
			}
		},
		"hitl":          nil, // webhook signatures; decisions go through the REST chain
		"voice-webhook": nil, // the call webhook's signature and its configured tenant
		"agent-gateway": func(t *testing.T) {
			eng.gatewayConfig = &mcpgateway.Config{SessionTools: true}
			srv, err := buildAgentGatewayServer(eng, log)
			if err != nil || srv == nil {
				t.Fatalf("agent gateway = %v %v", srv, err)
			}
			rec := httptest.NewRecorder()
			srv.Handler.ServeHTTP(rec, bearer(httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(`{}`))))
			if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Errorf("session MCP = %d %s, want 401 or 403", rec.Code, rec.Body)
			}
		},
		"codex-hook-pep": func(t *testing.T) {
			if _, _, tier := (&codexHookDecider{authr: eng.authr}).principalOf(ctx, token); tier != hookpep.TierUnknown {
				t.Errorf("Codex hook identity tier = %q, want %q", tier, hookpep.TierUnknown)
			}
		},
		"grok-hook-pep": func(t *testing.T) {
			if _, _, tier := (&grokHookDecider{authr: eng.authr}).principalOf(ctx, token); tier != hookpep.TierUnknown {
				t.Errorf("Grok hook identity tier = %q, want %q", tier, hookpep.TierUnknown)
			}
		},
		"claude-hook-pep": func(t *testing.T) {
			if _, err := eng.hookCredentials().Authenticate(ctx, token); !errors.Is(err, auth.ErrPasswordChangeRequired) {
				t.Errorf("Claude hook credential = %v, want ErrPasswordChangeRequired", err)
			}
		},
	}
	// The inference proxy is Olivares AI Engineer's (EDITIONS.md P10): a Community build
	// mounts no proxy listener, and the licensed build's probe is appsgateway_test.go's.
	probes["inference-proxy"] = nil
	if probe := inferenceProxyPasswordProbe; probe != nil {
		probes["inference-proxy"] = func(t *testing.T) { probe(t, ctx, eng, token) }
	}
	server := func() *http.Server { return &http.Server{Addr: "127.0.0.1:0"} }
	specs := serveListenerRegistry(serveOptions{grpcListen: "127.0.0.1:0"},
		server(), server(), server(), server(), server(), server(), server(), server())
	for _, spec := range specs {
		probe, ok := probes[spec.name]
		if !ok {
			t.Errorf("listener %q has no probe: give it one, or nil with why it admits no person session", spec.name)
			continue
		}
		if probe != nil {
			t.Run(spec.name, probe)
		}
	}
}
