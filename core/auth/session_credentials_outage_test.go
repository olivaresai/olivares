// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// outageAuthStore fails the auth partition's reads while down is set, the way
// the first request after a pool reset does: with the store's own unavailable
// sentinel and the driver's cause. Everything else is the real store.
type outageAuthStore struct {
	store.Store
	down atomic.Bool
}

func (s *outageAuthStore) AuthView(ctx context.Context, fn func(store.AuthScope) error) error {
	if s.down.Load() {
		return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, errors.New("conn closed"))
	}
	return s.Store.AuthView(ctx, fn)
}

// the regression: a store that could not be read says nothing about a session
// credential. The request that met the outage is told so (503 at the endpoints),
// and the same bearer works on the next request once the store answers again. A
// credential cached as revoked by the outage would turn the retryable 503 into
// a permanent 401 for the whole session.
func TestSessionCredentialSurvivesAStoreOutage(t *testing.T) {
	ctx := t.Context()
	flaky := &outageAuthStore{Store: testStore(t)}
	a := auth.NewAuthenticator(flaky, nil)
	admin := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, flaky, "session-outage")
	var workspace model.ID
	if err := flaky.View(ctx, tenant, func(sc store.Scope) error { ws, err := sc.DefaultWorkspace(ctx); workspace = ws.ID; return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateUser(ctx, admin, auth.NewUser{Email: "outage@example.invalid", Password: "launcher-password-1", Tenant: tenant, Role: auth.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	login, _, err := a.Login(ctx, "outage@example.invalid", "launcher-password-1", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	launcher, err := a.Authenticate(ctx, login)
	if err != nil {
		t.Fatal(err)
	}
	service := auth.NewSessionCredentials(a, func(context.Context, auth.SessionScope) error { return nil })
	run := model.NewID().String()
	token, err := service.Mint(ctx, launcher, auth.SessionScope{
		TenantID: tenant, WorkspaceID: workspace, FolderRef: "folder", SessionRef: "session-" + run, RunRef: run})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(ctx, token); err != nil {
		t.Fatalf("before the outage: %v", err)
	}

	flaky.down.Store(true)
	_, err = service.Authenticate(ctx, token)
	if !errors.Is(err, store.ErrStoreUnavailable) {
		t.Fatalf("during the outage: err = %v, want store.ErrStoreUnavailable in its chain", err)
	}
	if errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("during the outage: err = %v, told the session its credential is invalid", err)
	}

	flaky.down.Store(false)
	if _, err := service.Authenticate(ctx, token); err != nil {
		t.Fatalf("after the store came back: err = %v, want the session credential to work again", err)
	}
}

// A request that ended before its credential was resolved says nothing about the credential
// either. The first prompt of a session started with one is answered while the request that
// started it may already have returned: a canceled context then reached the resolve, which
// revoked the session's generation, and every later tool approval and cost post of that
// session was refused as unauthenticated (an OpenCode read: «the approval service is
// unavailable»). The canceled request is refused; the next one resolves.
func TestSessionCredentialSurvivesACanceledRequest(t *testing.T) {
	ctx := t.Context()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	admin := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "session-canceled")
	var workspace model.ID
	if err := st.View(ctx, tenant, func(sc store.Scope) error { ws, err := sc.DefaultWorkspace(ctx); workspace = ws.ID; return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateUser(ctx, admin, auth.NewUser{Email: "canceled@example.invalid", Password: "launcher-password-1", Tenant: tenant, Role: auth.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	login, _, err := a.Login(ctx, "canceled@example.invalid", "launcher-password-1", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	launcher, err := a.Authenticate(ctx, login)
	if err != nil {
		t.Fatal(err)
	}
	// The engine's validator reads the run's claim with the request's context.
	service := auth.NewSessionCredentials(a, func(ctx context.Context, _ auth.SessionScope) error { return ctx.Err() })
	run := model.NewID().String()
	token, err := service.Mint(ctx, launcher, auth.SessionScope{
		TenantID: tenant, WorkspaceID: workspace, FolderRef: "folder", SessionRef: "session-" + run, RunRef: run})
	if err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := service.Authenticate(ended, token); err == nil {
		t.Fatal("a request whose context ended was authenticated")
	}
	if _, _, err := service.ResolveRun(ended, tenant, run); err == nil {
		t.Fatal("an approval whose context ended resolved the run's launcher")
	}
	if _, err := service.Authenticate(ctx, token); err != nil {
		t.Fatalf("after a canceled request: err = %v, want the session credential to work", err)
	}
	if _, _, err := service.ResolveRun(ctx, tenant, run); err != nil {
		t.Fatalf("after a canceled request: the run's launcher = %v, want it resolved", err)
	}
}

// A refusal that arrives together with a request that ended is not lost: that request is
// refused and nobody is told (its error says nothing certain), and the next request finds the
// refusal, ends the credential and has the runtime retire the scope, on a context that has not
// ended even when the request that found it ends while the runtime works.
func TestSessionCredentialRefusalWithAnEndedRequestIsFoundByTheNext(t *testing.T) {
	ctx := t.Context()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	admin := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "session-refused-ended")
	var workspace model.ID
	if err := st.View(ctx, tenant, func(sc store.Scope) error { ws, err := sc.DefaultWorkspace(ctx); workspace = ws.ID; return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateUser(ctx, admin, auth.NewUser{Email: "refused@example.invalid", Password: "launcher-password-1", Tenant: tenant, Role: auth.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	login, _, err := a.Login(ctx, "refused@example.invalid", "launcher-password-1", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	launcher, err := a.Authenticate(ctx, login)
	if err != nil {
		t.Fatal(err)
	}
	var refused atomic.Bool
	var cancelRequest atomic.Pointer[context.CancelFunc]
	var changes atomic.Int32
	var changeCtxErr atomic.Value
	service := auth.NewSessionCredentials(a,
		func(context.Context, auth.SessionScope) error {
			if refused.Load() {
				return auth.ErrSessionAccessChanged
			}
			return nil
		},
		func(ctx context.Context, _ auth.SessionScope, _ string) error {
			changes.Add(1)
			// The request that found the refusal ends while the runtime retires the scope.
			if cancel := cancelRequest.Load(); cancel != nil {
				(*cancel)()
			}
			changeCtxErr.Store(fmt.Sprint(ctx.Err()))
			return nil
		})
	run := model.NewID().String()
	token, err := service.Mint(ctx, launcher, auth.SessionScope{
		TenantID: tenant, WorkspaceID: workspace, FolderRef: "folder", SessionRef: "session-" + run, RunRef: run})
	if err != nil {
		t.Fatal(err)
	}
	refused.Store(true)
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := service.Authenticate(ended, token); err == nil {
		t.Fatal("a refused request whose context ended was authenticated")
	}
	if n := changes.Load(); n != 0 {
		t.Fatalf("a refusal with an ended request told the runtime %d time(s); it says nothing certain", n)
	}
	live, cancelLive := context.WithCancel(ctx)
	defer cancelLive()
	cancelRequest.Store(&cancelLive)
	if _, err := service.Authenticate(live, token); err == nil {
		t.Fatal("the next request was authenticated, want the refusal found")
	}
	if n := changes.Load(); n != 1 {
		t.Fatalf("the next request told the runtime %d time(s), want once", n)
	}
	if got := changeCtxErr.Load(); got != "<nil>" {
		t.Fatalf("the runtime retired the scope on a context that had ended: %v", got)
	}
	if _, err := service.Authenticate(ctx, token); err == nil {
		t.Fatal("the credential works after its refusal was found")
	}
}
