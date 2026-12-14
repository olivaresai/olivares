// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestARemovedPersonsOldCredentialsOpenNoRoute is the census of every way in over
// HTTP: it walks every route and method of the production router, so a route added
// later is in it without anyone listing it. A person removed from the only
// organization they belonged to keeps, on their side, every credential they held:
// the browser session (as a bearer and as the browser cookie), a paired CLI session
// and an API token bound to the organization. Each of them must buy nothing: on
// every route, the answer to a request carrying it is the answer to the same request
// carrying a forged credential of the same kind, one the server never issued. The
// person's own sessions, terminals and runs on the routes behind those credentials
// are therefore out of reach too, whatever the route.
func TestARemovedPersonsOldCredentialsOpenNoRoute(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "removed.db"), DataDir: dir,
		Version: "removed-census-test", Logger: log, NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "census-owner@example.invalid", "census-owner-fixture-123"); err != nil {
		t.Fatal(err)
	}
	ownerTok, _, err := eng.authr.Login(ctx, "census-owner@example.invalid", "census-owner-fixture-123", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := eng.authr.Authenticate(ctx, ownerTok)
	if err != nil {
		t.Fatal(err)
	}
	tenant := createOrganizationFixture(t, eng.store, "Census", "census").TenantID

	const email, password = "leaver@census.example", "leaver-fixture-12345"
	person, err := eng.authr.CreateUser(ctx, owner, auth.NewUser{Email: email, DisplayName: "Leaver", Password: password})
	if err != nil {
		t.Fatalf("create the person: %v", err)
	}
	// An account of the deployment that joins one organization: its sessions are
	// account-scope, the case a removal used to leave signed in.
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Memberships().Create(ctx, model.Membership{UserID: person.ID, TargetTenantID: tenant, Role: auth.RoleEditor})
		return err
	}); err != nil {
		t.Fatalf("make the person a member: %v", err)
	}
	session, _, err := eng.authr.Login(ctx, email, password, "fixture")
	if err != nil {
		t.Fatalf("the person signs in: %v", err)
	}
	signedIn, err := eng.authr.Authenticate(ctx, session)
	if err != nil {
		t.Fatalf("the person's session: %v", err)
	}
	pairing, _, err := eng.authr.CreateSessionPairing(ctx, signedIn, "census cli")
	if err != nil {
		t.Fatalf("pair a CLI: %v", err)
	}
	cli, _, err := eng.authr.AcceptSessionPairing(ctx, pairing, "fixture")
	if err != nil {
		t.Fatalf("accept the CLI pairing: %v", err)
	}
	bound, _, err := eng.authr.IssueToken(ctx, signedIn, auth.TokenSpec{Name: "census bound", BoundTenant: tenant, Role: auth.RoleEditor})
	if err != nil {
		t.Fatalf("issue a token bound to the organization: %v", err)
	}
	// A token bound to no organization is a superadmin's alone; a member never holds
	// one. Should that change, this refusal fails and the new token joins the walk.
	if _, _, err := eng.authr.IssueToken(ctx, signedIn, auth.TokenSpec{Name: "census unbound"}); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("a member was given a token bound to no organization (%v): walk it below", err)
	}
	credentials := map[string]string{"browser session": session, "paired CLI session": cli, "bound API token": bound}
	// A refused credential is answered as one: a public route may answer it 401 where
	// it answers a bare request 200. The yardstick is therefore a credential of the
	// same kind that the server never issued, which authenticates nobody.
	forge := func(prefix string) string {
		c, err := auth.NewCredential(prefix)
		if err != nil {
			t.Fatal(err)
		}
		return c.Token
	}
	forged := map[string]string{"browser session": forge(auth.PrefixSession), "paired CLI session": forge(auth.PrefixSession), "bound API token": forge(auth.PrefixToken)}
	for name, cred := range credentials {
		issued, _, _, _ := auth.ParseToken(cred)
		if made, _, _, _ := auth.ParseToken(forged[name]); made != issued {
			t.Fatalf("the forged %s is %q, the issued one %q", name, made, issued)
		}
	}

	handler := thisEdition.routes(eng.api.Handler(), eng, log)
	router, ok := handler.(chi.Routes)
	if !ok {
		t.Fatal("the production HTTP wrapper does not expose its registered routes")
	}
	serve := func(method, path, bearer, cookie string) int {
		reqCtx, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		req := httptest.NewRequestWithContext(reqCtx, method, path, strings.NewReader("{}"))
		req.RemoteAddr = "192.0.2.10:5555"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Olivares-Tenant", tenant.String())
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-olivares-session", Value: cookie})
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	// Before the removal each credential opens the person's own account: the walk
	// below would prove nothing if they never did.
	for name, cred := range credentials {
		if code := serve(http.MethodGet, "/v1/auth/whoami", cred, ""); code != http.StatusOK {
			t.Fatalf("before the removal, GET /v1/auth/whoami with the %s = %d, want 200", name, code)
		}
	}
	if code := serve(http.MethodGet, "/v1/auth/whoami", "", session); code != http.StatusOK {
		t.Fatalf("before the removal, GET /v1/auth/whoami with the browser cookie = %d, want 200", code)
	}

	if err := eng.authr.RemoveMember(ctx, owner, tenant, person.ID); err != nil {
		t.Fatalf("remove the person: %v", err)
	}

	checked := 0
	err = chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.ReplaceAll(strings.TrimSuffix(route, "/*"), "/*/", "/")
		path := routeParam.ReplaceAllString(route, model.NewID().String())
		if route == "/session/preview" {
			path += "/" + model.NewID().String() + "/index.html"
		}
		for name, cred := range credentials {
			if got, want := serve(method, path, cred, ""), serve(method, path, forged[name], ""); got != want {
				t.Errorf("%s %s with the removed person's %s = %d, with a forged one = %d", method, route, name, got, want)
			}
		}
		if method == http.MethodGet || method == http.MethodHead {
			if got, want := serve(method, path, "", session), serve(method, path, "", forged["browser session"]); got != want {
				t.Errorf("%s %s with the removed person's browser cookie = %d, with a forged one = %d", method, route, got, want)
			}
		}
		checked++
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	// A floor, as in TestNoAnonymousWriteOrAdminFromLoopback: far below the router, the
	// walk is no longer it.
	if checked < 600 {
		t.Fatalf("the walk checked only %d routes; this test would pass vacuously", checked)
	}
	t.Logf("checked %d routes with %d credentials of a removed person", checked, len(credentials))
}
