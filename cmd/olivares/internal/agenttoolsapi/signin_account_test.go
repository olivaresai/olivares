// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestAConfirmedSignInOfANamedAccountTellsWhichAccount (, the «Expired» state): the
// engine keeps when a named account's sign-in completed, so the module tells the composition
// root the tenant and the account of each sign-in the tool confirmed. A sign-in of the
// default login names no account and tells nothing; a refused one tells nothing either.
func TestAConfirmedSignInOfANamedAccountTellsWhichAccount(t *testing.T) {
	type told struct {
		tenant model.TenantID
		ref    string
	}
	var mu sync.Mutex
	var got []told
	tells := func() []told { mu.Lock(); defer mu.Unlock(); return append([]told(nil), got...) }
	call, _ := newSignInServer(t, func(m *Module, _ string) {
		m.OnAccountSignedIn(func(tenant model.TenantID, accountRef string) {
			mu.Lock()
			got = append(got, told{tenant, accountRef})
			mu.Unlock()
		})
	})

	// The default login's sign-in: no account, so nothing to record.
	_, s := call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "codex"})
	pollSignIn(t, call, s["id"].(string), "signed_in")
	time.Sleep(100 * time.Millisecond)
	if got := tells(); len(got) != 0 {
		t.Fatalf("told after a default login = %v, want nothing", got)
	}

	// A refused sign-in of a named account: nothing.
	_, s = call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "claude", "account_ref": "ppf_refused"})
	id := s["id"].(string)
	call("POST", "/v1/m/agenttools/sign-in/"+id+"/code", map[string]string{"code": "wrong"})
	pollSignIn(t, call, id, "failed")
	time.Sleep(100 * time.Millisecond)
	if got := tells(); len(got) != 0 {
		t.Fatalf("told after a refused sign-in = %v, want nothing", got)
	}

	// A confirmed sign-in of a named account: its tenant and its reference, once.
	code, s := call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "opencode", "account_ref": "ppf_selected"})
	if code != 202 {
		t.Fatalf("sign-in start = %d %v", code, s)
	}
	pollSignIn(t, call, s["id"].(string), "signed_in")
	deadline := time.Now().Add(testHangBound)
	for len(tells()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	seen := tells()
	if len(seen) != 1 || seen[0].ref != "ppf_selected" || seen[0].tenant.IsZero() {
		t.Fatalf("told after a confirmed sign-in = %v, want once, for ppf_selected in the tenant", seen)
	}
}

// TestSignInStatusCarriesWhenTheAccountWasLastSignedIn (, the «Expired» state, the
// Community half): the status read of a NAMED account says when the product last confirmed
// its sign-in, so the console can tell a login that ended from one that never was. The time
// comes from the composition root's port for the tenant and account asked; the default login
// asks nothing and carries none, and an account the port knows nothing of carries none.
func TestSignInStatusCarriesWhenTheAccountWasLastSignedIn(t *testing.T) {
	at := time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
	var mu sync.Mutex
	var asked []string
	call, _ := newSignInServer(t, func(m *Module, _ string) {
		m.SetSignedInAt(func(_ context.Context, tenant model.TenantID, accountRef string) (time.Time, bool) {
			mu.Lock()
			asked = append(asked, accountRef)
			mu.Unlock()
			if tenant.IsZero() || accountRef != "ppf_known" {
				return time.Time{}, false
			}
			return at, true
		})
	})
	_, st := call("GET", "/v1/m/agenttools/sign-in?driver=opencode&account_ref=ppf_known", nil)
	if st["last_signed_in_at"] != "2026-11-16T09:30:00Z" {
		t.Fatalf("known account status = %v, want last_signed_in_at 2026-11-16T09:30:00Z", st)
	}
	_, st = call("GET", "/v1/m/agenttools/sign-in?driver=opencode&account_ref=ppf_other", nil)
	if _, has := st["last_signed_in_at"]; has {
		t.Fatalf("an account the port does not know carries a time: %v", st)
	}
	_, st = call("GET", "/v1/m/agenttools/sign-in?driver=opencode", nil)
	if _, has := st["last_signed_in_at"]; has {
		t.Fatalf("the default login carries a time: %v", st)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, ref := range asked {
		if ref == "" {
			t.Fatalf("the port was asked about the default login: %v", asked)
		}
	}
}

// A named account the product signed in before, which the tool now reports
// signed out, says why by what the engine sees of the tool's credential file: gone (a
// sign-out, or its files were cleared) or still there and no longer accepted (expired or
// revoked). A signed-in account, the default login and an account never signed in
// through the product carry no reason.
func TestSignInStatusSaysWhyANamedAccountsSignInEnded(t *testing.T) {
	at := time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
	var mod *Module
	refusing := ""
	call, home := newSignInServer(t, func(m *Module, bin string) {
		mod = m
		m.SetSignedInAt(func(_ context.Context, _ model.TenantID, accountRef string) (time.Time, bool) {
			return at, accountRef == "ppf_known"
		})
		// A Claude Code whose stored login is refused: it answers signed out whatever
		// its credential file holds.
		refusing = filepath.Join(bin, "claude-refusing")
		if err := os.WriteFile(refusing, []byte("#!/bin/sh\necho '{\"loggedIn\":false,\"authMethod\":\"none\"}'; exit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	})
	credentials := filepath.Join(home, "claude", "ppf_known", ".claude", ".credentials.json")
	status := func(account string) map[string]any {
		t.Helper()
		path := "/v1/m/agenttools/sign-in?driver=claude"
		if account != "" {
			path += "&account_ref=" + account
		}
		code, st := call("GET", path, nil)
		if code != 200 {
			t.Fatalf("status %s = %d %v", account, code, st)
		}
		return st
	}

	// Signed in here before, and its credential file is gone.
	if st := status("ppf_known"); st["signed_in"] != false || st["ended_reason"] != "credential_removed" {
		t.Fatalf("no credential file: %v, want signed out with ended_reason credential_removed", st)
	}
	// Signed in: no reason.
	if err := os.MkdirAll(filepath.Dir(credentials), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credentials, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := status("ppf_known"); st["signed_in"] != true {
		t.Fatalf("with its credential file: %v, want signed in", st)
	} else if _, has := st["ended_reason"]; has {
		t.Fatalf("a signed-in account carries a reason: %v", st)
	}
	// The file is still there and the tool no longer accepts it: expired or revoked.
	stub := filepath.Dir(refusing)
	mod.SetProgramResolver(func(driver string) string {
		if driver == "claude" {
			return refusing
		}
		return filepath.Join(stub, driver)
	})
	if st := status("ppf_known"); st["signed_in"] != false || st["ended_reason"] != "credential_refused" {
		t.Fatalf("a refused credential file: %v, want signed out with ended_reason credential_refused", st)
	}
	// Other accounts and the default login: no reason, whatever their files.
	for _, account := range []string{"ppf_other", ""} {
		if st := status(account); st["ended_reason"] != nil {
			t.Fatalf("account %q carries a reason: %v", account, st)
		}
	}
}

func TestSharedAccountSignInChecksTheLiveEditionAtStartAndCode(t *testing.T) {
	const route = "/v1/m/agenttools/sign-in"
	const account = "ppf_selected"
	for _, state := range []string{"none", "community", "engineer", "lapsed"} {
		t.Run(state, func(t *testing.T) {
			var module *Module
			shared := true
			classify := func(_ context.Context, _ model.TenantID, ref string) (bool, error) {
				return ref == account && shared, nil
			}
			current := license.EditionEngineer
			call, home, st := newSignInServerWithStore(t, func(m *Module, _ string) {
				module = m
				m.SetSignInPlacement(classify, func() string { return current })
			})
			apply := func() {
				switch state {
				case "none":
					module.SetSignInPlacement(classify, nil)
				case "community", "lapsed":
					current = license.EditionCommunity
				}
			}
			countStarts := func() int {
				t.Helper()
				var count int
				if err := st.View(t.Context(), model.SystemTenantID, func(sc store.Scope) error {
					return sc.Audit().Walk(t.Context(), 0, func(event model.AuditEvent) error {
						if event.Action == "agenttools.signin.start" {
							count++
						}
						return nil
					})
				}); err != nil {
					t.Fatal(err)
				}
				return count
			}
			requireRefusal := func(status int, body map[string]any) {
				t.Helper()
				result, _ := body["error"].(map[string]any)
				if status != http.StatusForbidden || result["code"] != "edition_required" || result["capability"] != "shared_providers" || result["edition"] != license.EditionEngineer {
					t.Fatalf("shared sign-in returned %d, want Engineer edition refusal", status)
				}
			}
			start := func(ref string) (int, map[string]any) {
				return call("POST", route, map[string]string{"driver": "claude", "account_ref": ref})
			}
			startID := func(ref string) string {
				t.Helper()
				status, body := start(ref)
				if status != http.StatusAccepted || body["state"] != "needs_code" {
					t.Fatalf("start %q returned %d, state %v", ref, status, body["state"])
				}
				return body["id"].(string)
			}
			code := func(id string) (int, map[string]any) {
				return call("POST", route+"/"+id+"/code", map[string]string{"code": "good-code"})
			}
			apply()
			if state != "engineer" {
				before := countStarts()
				requireRefusal(start(account))
				if _, err := os.Stat(filepath.Join(home, "claude", account)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("refused start touched the account home")
				}
				module.mu.Lock()
				flows := len(module.signIns)
				module.mu.Unlock()
				if flows != 0 || countStarts() != before {
					t.Fatal("refused start registered a flow or wrote a sign-in audit event")
				}
			}

			// Both the default login and an operator-local named home work at each edition.
			for _, local := range []string{"", "ppf_local"} {
				if status, body := code(startID(local)); status != http.StatusAccepted || body["state"] != "signed_in" {
					t.Fatalf("local code returned %d, state %v", status, body["state"])
				}
			}

			current = license.EditionEngineer
			module.SetSignInPlacement(classify, func() string { return current })
			before := countStarts()
			id := startID(account)
			if countStarts() != before+1 {
				t.Fatal("admitted start did not write one sign-in event")
			}
			apply()
			// The account was shared at start even if its current classification changes.
			shared = false
			if state != "engineer" {
				requireRefusal(code(id))
				status, flow := call("GET", route+"/"+id, nil)
				if status != http.StatusOK || flow["state"] != "needs_code" || countStarts() != before+1 {
					t.Fatal("refusal consumed or changed the waiting login")
				}
				if _, err := os.Stat(filepath.Join(home, "claude", account, ".claude", ".credentials.json")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("refused code reached the login home")
				}
				if status, _ := call("DELETE", route+"/"+id, nil); status != http.StatusOK {
					t.Fatalf("canceling a waiting login returned %d", status)
				}
				// A login started while local must also respect a later decision to share it.
				id = startID(account)
				shared = true
				requireRefusal(code(id))
				status, flow = call("GET", route+"/"+id, nil)
				if status != http.StatusOK || flow["state"] != "needs_code" || countStarts() != before+2 {
					t.Fatal("sharing a pending local account allowed the code to be consumed")
				}
				if status, _ := call("DELETE", route+"/"+id, nil); status != http.StatusOK {
					t.Fatalf("canceling the reclassified login returned %d", status)
				}
				return
			}
			if status, flow := code(id); status != http.StatusAccepted || flow["state"] != "signed_in" {
				t.Fatalf("Engineer code returned %d, state %v", status, flow["state"])
			}
		})
	}
}
