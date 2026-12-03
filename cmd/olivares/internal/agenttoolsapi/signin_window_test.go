// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// TestRetireDuringStartLeavesNoCredential ( A): a retire that commits after the start
// read the account, and whose stop of the account's logins runs before the new login is
// registered, misses that login. A device login (Codex) needs no code, so without a check
// after the registration it finishes on its own in the retired account's home.
func TestRetireDuringStartLeavesNoCredential(t *testing.T) {
	const ref = "ppf_retiring"
	var module *Module
	call, home := newSignInServer(t, func(m *Module, _ string) { module = m })
	root, tenant := filepath.Dir(home), model.TenantID(filepath.Base(home))
	var mu sync.Mutex
	retired := false
	module.SetLoginHome(func(ctx context.Context, tn model.TenantID, driver, accountRef string) (string, string, error) {
		mu.Lock()
		was := retired
		if accountRef == ref {
			retired = true
		}
		mu.Unlock()
		if accountRef == ref && was {
			return "", "", refusedHome{}
		}
		if accountRef == ref {
			// The start has read the account; the retire commits now and stops the
			// account's logins, before this one is registered.
			module.CancelAccountSignIns(tenant, ref)
		}
		return testLoginHome(root)(ctx, tn, driver, accountRef)
	})

	code, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "codex", "account_ref": ref})
	// The stub stores its login one second after it prints the code.
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(home, "codex", ref, ".codex", "auth.json")); err == nil {
		t.Fatalf("a device login started as its account was retired stored a credential in the retired home (start = %d %v)", code, flow)
	}
	if code == 202 {
		if id, _ := flow["id"].(string); id != "" {
			if c, got := call("GET", "/v1/m/agenttools/sign-in/"+id, nil); c != 404 {
				t.Fatalf("the login on the retired account is still served: %d %v", c, got)
			}
		}
	}
}

// TestCancelAccountSignInsEndsOnlyThatAccountsLogins ( C): the stop a retire, disable
// or claim asks for ends every login of the named account of the named organization,
// whoever started it, and no other.
func TestCancelAccountSignInsEndsOnlyThatAccountsLogins(t *testing.T) {
	one, two := model.TenantID("t_one"), model.TenantID("t_two")
	m := &Module{}
	var ended []string
	flow := func(name string, tenant model.TenantID, ref, owner string) *SignIn {
		return &SignIn{AccountRef: ref, tenant: tenant, owner: owner, cancel: func() { ended = append(ended, name) }}
	}
	m.signIns = map[model.ID]*SignIn{
		"f1": flow("operator's on one/a", one, "ppf_a", ""),
		"f2": flow("owner's on one/a", one, "ppf_a", "owner-key"),
		"f3": flow("one/b", one, "ppf_b", ""),
		"f4": flow("two/a", two, "ppf_a", ""),
		"f5": flow("one, no account", one, "", ""),
	}
	m.CancelAccountSignIns(one, "ppf_a")
	slices.Sort(ended)
	if want := []string{"operator's on one/a", "owner's on one/a"}; !slices.Equal(ended, want) {
		t.Fatalf("ended %q, want %q", ended, want)
	}
	var left []string
	for id := range m.signIns {
		left = append(left, string(id))
	}
	slices.Sort(left)
	if want := []string{"f3", "f4", "f5"}; !slices.Equal(left, want) {
		t.Fatalf("logins left %q, want %q", left, want)
	}
	ended = nil
	m.CancelAccountSignIns(one, "")
	if len(ended) != 0 || len(m.signIns) != 3 {
		t.Fatalf("a stop naming no account ended %q, left %d logins", ended, len(m.signIns))
	}
}

// TestWithdrawingTheToolEndsARunningDeviceLogin ( D): a person's own device login
// (Codex) runs with no further request from them, so a withdrawal of the tool made while
// it runs is seen only if the login asks. It asks while it runs; the tool's login process
// ends and the flow reads as failed.
func TestWithdrawingTheToolEndsARunningDeviceLogin(t *testing.T) {
	prev := accessRecheck
	accessRecheck = 50 * time.Millisecond
	t.Cleanup(func() { accessRecheck = prev })
	const ref = "ppf_ivan_codex"
	var module *Module
	_, home, st := newSignInServerWithStore(t, func(m *Module, _ string) { module = m })
	tenant := model.TenantID(filepath.Base(home))
	accountHome := filepath.Join(home, "codex", ref)
	if err := os.MkdirAll(accountHome, 0o700); err != nil {
		t.Fatal(err)
	}
	// The stub's slow login only ends after an hour, far past testHangBound.
	if err := os.WriteFile(filepath.Join(accountHome, ".slow-login"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var assigned atomic.Bool
	assigned.Store(true)
	ivan := model.NewID()
	mc := api.ModuleContext{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: ivan}, Data: api.NewScopedData(st, tenant)}
	w := httptest.NewRecorder()
	module.OwnSignInStart(w, httptest.NewRequest("POST", "/", nil), mc, "codex", ref, ivan.String(),
		func(context.Context) bool { return assigned.Load() })
	var flow map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &flow)
	if w.Code != 202 || flow["state"] != "waiting" {
		t.Fatalf("Ivan's device login = %d %s", w.Code, w.Body.String())
	}
	var pid int
	deadline := time.Now().Add(testHangBound)
	for pid == 0 && time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(accountHome, ".login.pid")); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("the stub login never started")
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	time.Sleep(5 * accessRecheck)
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("the login ended while the tool was still assigned: %v", err)
	}

	assigned.Store(false) // the administrator withdraws the tool from Ivan
	deadline = time.Now().Add(testHangBound)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatal("the device login kept running after the tool was withdrawn")
	}
	w = httptest.NewRecorder()
	module.OwnSignInGet(w, httptest.NewRequest("GET", "/", nil), mc, ref, ivan.String(), flow["id"].(string))
	var got map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 200 || got["state"] != "failed" {
		t.Fatalf("the withdrawn login reads %d %s, want 200 failed", w.Code, w.Body.String())
	}
}
