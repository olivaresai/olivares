// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestRemovingAPersonEndsTheirTerminals (, owner decision): removing a person ends their
// terminals at once, attached or detached. The removal's retirement step (the one that ends
// their own vendor logins and retires their homes) ends the detached shell and its process is
// gone when the step returns: nothing waits for the terminal rights watch, whose interval is
// left at its default here. A colleague's shell in the same tenant keeps running.
func TestRemovingAPersonEndsTheirTerminals(t *testing.T) {
	// The confinement, personal folders, accounts root (each person's terminal HOME) and
	// request authority a watched terminal needs.
	f, admin, tenant := detachedTerminalFixture(t)
	ctx := context.Background()
	start := func(token string) *terminal {
		t.Helper()
		listed := f.do("GET", "/v1/m/sessions/workspaces", token, tenantHdr(tenant))
		items, _ := listed.body["items"].([]any)
		if listed.code != http.StatusOK || len(items) != 1 {
			t.Fatalf("list folders: %d %s; want the person's own folder", listed.code, listed.raw)
		}
		ref := items[0].(map[string]any)["workspace_ref"].(string)
		started := f.doJSON("POST", "/v1/m/sessions/workspaces/"+ref+"/terminals", token, map[string]any{}, tenantHdr(tenant))
		id, _ := started.body["terminal"].(string)
		term := f.m.terminals.get(id)
		if started.code != http.StatusCreated || term == nil {
			t.Fatalf("start = %d %s", started.code, started.raw)
		}
		t.Cleanup(func() { term.close("test"); <-term.done() })
		return term
	}
	removed := f.member(t, admin, tenant, "term-removed@test.io", model.ID(""))
	stays := f.member(t, admin, tenant, "term-stays@test.io", model.ID(""))
	gone, kept := start(removed), start(stays)
	pid := gone.cmd.Process.Pid
	// Nobody reads either shell: both are detached.
	select {
	case <-gone.done():
		t.Fatalf("the shell ended before its person was removed (%s)", gone.closeReason())
	case <-time.After(300 * time.Millisecond):
	}

	person, err := f.authr.Authenticate(ctx, removed)
	if err != nil {
		t.Fatal(err)
	}
	operator, err := f.authr.Authenticate(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	act := time.Now()
	if err := f.authr.RemoveMember(ctx, operator, tenant, person.UserID); err != nil {
		t.Fatalf("remove the person: %v", err)
	}
	if _, err := f.m.RetirementStep().RetireUser(ctx, removalRequest(t, f.st, tenant, person.UserID)); err != nil {
		t.Fatalf("the removal's retirement step: %v", err)
	}
	select {
	case <-gone.done():
	default:
		t.Fatal("the removed person's detached shell still runs after the removal's retirement step")
	}
	// dev: the time from the act to each refusal is measured and written.
	t.Logf("act-to-refusal times after the administrator removed the person (1 measured):\n  %8s  their detached shell ended",
		time.Since(act).Round(time.Millisecond))
	if got := gone.closeReason(); got != "access_revoked" {
		t.Errorf("close reason = %q, want access_revoked", got)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the removed person's shell process %d still exists: kill(0) = %v", pid, err)
	}
	select {
	case <-kept.done():
		t.Errorf("a colleague's shell ended with the removal (%s)", kept.closeReason())
	default:
	}
}

// removalRequest is the retirement request the pass makes for a person removed from tenant:
// the account and the authority version the offboard left.
func removalRequest(t *testing.T, st store.Store, tenant model.TenantID, user model.ID) auth.RetirementRequest {
	t.Helper()
	ctx := context.Background()
	req := auth.RetirementRequest{Tenant: tenant, User: user, Generation: 1}
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		reader, ok := as.(store.AuthUserAuthorityEvidenceScope)
		if !ok {
			return errors.New("store exposes no user authority evidence")
		}
		fact, err := reader.ReadUserAuthorityFact(ctx, user)
		req.UserAuthority = fact.Version
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return req
}
