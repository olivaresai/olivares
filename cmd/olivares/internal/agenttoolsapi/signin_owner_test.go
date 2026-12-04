// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// TestSignInBelongsToStarter is B1 step 4's check (, J5.4): the owner of a person's own account runs the
// vendor's own login for it, unmodified, in that account's home: start, status, code and
// cancel, with no system administrator. The flow is bound to that person and account:
// another person, the same person on another account, and the operator's system routes
// neither read, complete nor cancel it; the operator still cannot start one or read the
// account's status there.
func TestSignInBelongsToStarter(t *testing.T) {
	const owned, other = "ppf_ivan", "ppf_other"
	var module *Module
	call, home, st := newSignInServerWithStore(t, func(m *Module, _ string) {
		module = m
		m.SetPersonOwned(func(_ context.Context, _ model.TenantID, ref string) (bool, error) { return ref == owned, nil })
	})
	tenant := model.TenantID(filepath.Base(home))
	ivan, luis := model.NewID(), model.NewID()
	ctxFor := func(person model.ID) api.ModuleContext {
		return api.ModuleContext{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: person}, Data: api.NewScopedData(st, tenant)}
	}
	run := func(person model.ID, body string, f func(*httptest.ResponseRecorder, api.ModuleContext, *http.Request)) (int, map[string]any) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", bytes.NewReader([]byte(body)))
		r.Header.Set("Content-Type", "application/json")
		f(w, ctxFor(person), r)
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("an own sign-in answer has Cache-Control %q, want no-store", got)
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	status := func(person model.ID, ref string) (int, map[string]any) {
		return run(person, "", func(w *httptest.ResponseRecorder, mc api.ModuleContext, r *http.Request) {
			module.OwnSignInStatus(w, r, mc, "claude", ref, person.String())
		})
	}
	start := func(person model.ID, ref, body string) (int, map[string]any) {
		return run(person, body, func(w *httptest.ResponseRecorder, mc api.ModuleContext, r *http.Request) {
			module.OwnSignInStart(w, r, mc, "claude", ref, person.String(), nil)
		})
	}
	get := func(person model.ID, ref, id string) (int, map[string]any) {
		return run(person, "", func(w *httptest.ResponseRecorder, mc api.ModuleContext, r *http.Request) {
			module.OwnSignInGet(w, r, mc, ref, person.String(), id)
		})
	}
	code := func(person model.ID, ref, id, pasted string) (int, map[string]any) {
		body, _ := json.Marshal(map[string]string{"code": pasted})
		return run(person, string(body), func(w *httptest.ResponseRecorder, mc api.ModuleContext, r *http.Request) {
			module.OwnSignInCode(w, r, mc, ref, person.String(), id)
		})
	}
	cancel := func(person model.ID, ref, id string) (int, map[string]any) {
		return run(person, "", func(w *httptest.ResponseRecorder, mc api.ModuleContext, r *http.Request) {
			module.OwnSignInCancel(w, r, mc, ref, person.String(), id)
		})
	}

	// The owner starts the tool's own login, with no body (the default method).
	c, flow := start(ivan, owned, "")
	if c != 202 || flow["state"] != "needs_code" || !strings.HasPrefix(flow["url"].(string), "https://claude.com/") || flow["account_ref"] != owned {
		t.Fatalf("Ivan starts his own sign-in = %d %v, want needs_code with the tool's link", c, flow)
	}
	id := flow["id"].(string)
	if c, st := status(ivan, owned); c != 200 || st["installed"] != true || st["signed_in"] != false {
		t.Fatalf("Ivan's status = %d %v, want installed and not signed in", c, st)
	} else if p, _ := st["pending"].(map[string]any); p["id"] != id {
		t.Fatalf("Ivan's status does not resume his login: %v", st)
	}
	if c, got := get(ivan, owned, id); c != 200 || got["id"] != id {
		t.Fatalf("Ivan reads his login = %d %v", c, got)
	}

	// Nobody else reaches it: another person, the same person on another account, the operator.
	if c, st := status(luis, owned); c != 200 || st["pending"] != nil {
		t.Fatalf("Luis's status shows Ivan's login: %d %v", c, st)
	}
	for who, read := range map[string]func() (int, map[string]any){
		"Luis":                    func() (int, map[string]any) { return get(luis, owned, id) },
		"Luis pasting":            func() (int, map[string]any) { return code(luis, owned, id, "good-code") },
		"Ivan on another account": func() (int, map[string]any) { return get(ivan, other, id) },
		"the operator reading":    func() (int, map[string]any) { return call("GET", "/v1/m/agenttools/sign-in/"+id, nil) },
		"the operator pasting": func() (int, map[string]any) {
			return call("POST", "/v1/m/agenttools/sign-in/"+id+"/code", map[string]string{"code": "good-code"})
		},
		"the operator's status": func() (int, map[string]any) {
			return call("GET", "/v1/m/agenttools/sign-in?driver=claude&account_ref="+owned, nil)
		},
		"the operator's new start": func() (int, map[string]any) {
			return call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "claude", "account_ref": owned})
		},
		"Luis canceling (ignored)": func() (int, map[string]any) { return cancel(luis, owned, id) },
		"the operator canceling":   func() (int, map[string]any) { return call("DELETE", "/v1/m/agenttools/sign-in/"+id, nil) },
	} {
		c, body := read()
		want := 404
		switch who {
		case "Luis canceling (ignored)", "the operator canceling":
			want = 200 // the answer an ended login gets; nothing is stopped
		}
		if c != want {
			t.Fatalf("%s = %d %v, want %d", who, c, body, want)
		}
		if raw, _ := json.Marshal(body); strings.Contains(string(raw), "claude.com") {
			t.Fatalf("%s was shown Ivan's sign-in link: %s", who, raw)
		}
	}
	if c, got := get(ivan, owned, id); c != 200 || got["state"] != "needs_code" {
		t.Fatalf("Ivan's login after the others tried = %d %v, want it still waiting for his code", c, got)
	}

	// The owner completes it: the tool stores the login in his account's own home.
	if c, got := code(ivan, owned, id, "good-code"); c != 202 || got["state"] != "signed_in" {
		t.Fatalf("Ivan pastes his code = %d %v, want signed_in", c, got)
	}
	if _, err := os.Stat(filepath.Join(home, "claude", owned, ".claude", ".credentials.json")); err != nil {
		t.Fatalf("the login was not stored in Ivan's own account home: %v", err)
	}
	if c, st := status(ivan, owned); c != 200 || st["signed_in"] != true {
		t.Fatalf("Ivan's status after = %d %v, want signed in", c, st)
	}

	// And cancels a login he started again.
	c, again := start(ivan, owned, `{}`)
	if c != 202 {
		t.Fatalf("Ivan starts again = %d %v", c, again)
	}
	if c, _ := cancel(ivan, owned, again["id"].(string)); c != 200 {
		t.Fatalf("Ivan cancels = %d", c)
	}
	if c, got := get(ivan, owned, again["id"].(string)); c != 404 {
		t.Fatalf("Ivan's canceled login = %d %v, want 404", c, got)
	}
}

// refusedHome is how the composition's login home answers an account it no longer
// signs in (sessions.ProviderLoginHome: retired, disabled, another tool's).
type refusedHome struct{}

func (refusedHome) Error() string       { return "provider profile is retired" }
func (refusedHome) HTTPStatusCode() int { return 409 }

// TestPastedCodeRechecksTheAccount (review of, finding 2): a code goes to the tool
// only for an account that still takes it. An operator's login on an ownerless account
// that a person then claimed (404, as an account that is gone), and a person's login on
// their own account that was then retired (409), both refuse the code and end, and the tool
// stores no login.
func TestPastedCodeRechecksTheAccount(t *testing.T) {
	const claimed, retired = "ppf_claimed", "ppf_retired"
	var module *Module
	owned := map[string]bool{}
	refused := map[string]bool{}
	call, home, st := newSignInServerWithStore(t, func(m *Module, _ string) {
		module = m
		m.SetPersonOwned(func(_ context.Context, _ model.TenantID, ref string) (bool, error) { return owned[ref], nil })
	})
	root := filepath.Dir(home)
	module.SetLoginHome(func(ctx context.Context, tenant model.TenantID, driver, ref string) (string, string, error) {
		if refused[ref] {
			return "", "", refusedHome{}
		}
		return testLoginHome(root)(ctx, tenant, driver, ref)
	})
	tenant := model.TenantID(filepath.Base(home))
	stored := func(ref string) bool {
		_, err := os.Stat(filepath.Join(home, "claude", ref, ".claude", ".credentials.json"))
		return err == nil
	}

	// The operator starts a login on an account nobody owns; then a person claims it.
	c, flow := call("POST", "/v1/m/agenttools/sign-in", map[string]string{"driver": "claude", "account_ref": claimed})
	if c != 202 || flow["state"] != "needs_code" {
		t.Fatalf("operator's start = %d %v", c, flow)
	}
	owned[claimed] = true
	if c, got := call("POST", "/v1/m/agenttools/sign-in/"+flow["id"].(string)+"/code", map[string]string{"code": "good-code"}); c != 404 {
		t.Fatalf("operator pastes into a claimed account = %d %v, want 404, as for an account that is gone", c, got)
	}
	if stored(claimed) {
		t.Fatal("the operator's code stored a login in what is now a person's own home")
	}
	if c, got := call("GET", "/v1/m/agenttools/sign-in/"+flow["id"].(string), nil); c != 404 {
		t.Fatalf("the refused operator login = %d %v, want 404 (ended)", c, got)
	}

	// Ivan starts a login on his own account; then it is retired.
	ivan := model.NewID()
	mc := api.ModuleContext{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: ivan}, Data: api.NewScopedData(st, tenant)}
	w := httptest.NewRecorder()
	module.OwnSignInStart(w, httptest.NewRequest("POST", "/", nil), mc, "claude", retired, ivan.String(), nil)
	var own map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &own)
	if w.Code != 202 || own["state"] != "needs_code" {
		t.Fatalf("Ivan's start = %d %v", w.Code, own)
	}
	refused[retired] = true
	w = httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"code":"good-code"}`))
	module.OwnSignInCode(w, r, mc, retired, ivan.String(), own["id"].(string))
	if w.Code != 409 {
		t.Fatalf("Ivan pastes into his retired account = %d %s, want 409", w.Code, w.Body.String())
	}
	if stored(retired) {
		t.Fatal("a code stored a login in a retired account's home")
	}
	w = httptest.NewRecorder()
	module.OwnSignInGet(w, httptest.NewRequest("GET", "/", nil), mc, retired, ivan.String(), own["id"].(string))
	if w.Code != 404 {
		t.Fatalf("the refused own login = %d %s, want 404 (ended)", w.Code, w.Body.String())
	}
}
