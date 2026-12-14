// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/license"
)

// Two account homes must remain independent all the way through the real engine.
// This stub only reaches the vendor URL/code step; it authenticates no vendor.
func TestToolSignInUsesTheSelectedProviderAccount(t *testing.T) {
	withoutEditionRouteGate(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			for _, name := range []string{"OLIVARES_SOURCES_CONFIG", "OLIVARES_AGENT_GATEWAY_CONFIG", "OLIVARES_HOOK_PEP_CONFIG", "OLIVARES_COMMUNICATION_ACTIVATION", envSessionTokenFile, envSessionRuntimeWIF} {
				t.Setenv(name, "")
			}
			dir, bin := t.TempDir(), filepath.Join(t.TempDir(), "claude.py")
			stub := "#!" + python + "\nimport json, os, sys\n" +
				"home = os.environ['HOME']; config = os.environ['CLAUDE_CONFIG_DIR']\n" +
				"assert os.getcwd() == home\n" +
				"if sys.argv[1:3] == ['auth', 'status']:\n" +
				" print(json.dumps({'loggedIn': False, 'authMethod': 'none'}))\n" +
				"elif sys.argv[1:3] == ['auth', 'login']:\n" +
				" open(os.path.join(home, 'login-observed.txt'), 'w').write(home+'\\n'+config)\n" +
				" print('https://claude.com/cai/oauth/authorize?state=account-fixture', flush=True)\n" +
				" sys.stdin.readline()\n"
			if err := os.WriteFile(bin, []byte(stub), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv(envSessionClaudeBin, bin)
			cfg := bootConfig{DataDir: dir, Engine: "sqlite", Version: version, Logger: discardLogger(), ApplyModuleProfile: true}
			if backend == "postgres" {
				pg := enginetest.IsolatedPostgresSplitOwner(t)
				cfg.Engine, cfg.DSN, cfg.OwnerDSN = "postgres", pg.App, pg.Owner
			}
			var current atomic.Value
			current.Store(license.EditionEngineer)
			previous := thisEdition.grantEdition
			thisEdition.grantEdition = func() string { return current.Load().(string) }
			t.Cleanup(func() { thisEdition.grantEdition = previous })
			eng, err := boot(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = eng.Close() })
			var token, tenant string
			call := func(method, path string, body any, want int) map[string]any {
				t.Helper()
				code, result, raw := doDemoViewJSON(t, eng.api.Handler(), method, path, token, tenant, body)
				if code != want {
					t.Fatalf("%s %s = %d, want %d: %s", method, path, code, want, raw)
				}
				return result
			}
			setup, _, err := eng.setupTok.Ensure()
			if err != nil {
				t.Fatal(err)
			}
			created := call("POST", "/v1/setup", map[string]any{"token": setup, "email": "acct@olivares.ai", "password": "fixture-password-2026!"}, 201)
			login := call("POST", "/v1/auth/login", map[string]any{"email": "acct@olivares.ai", "password": "fixture-password-2026!"}, 200)
			token = login["token"].(string)
			tenant = created["organization"].(map[string]any)["tenant_id"].(string)
			var refs, ids []string
			for _, name := range []string{"claude-1", "claude-b"} {
				account := call("POST", "/v1/m/sessions/provider-accounts", map[string]any{"driver": "claude", "name": name}, 201)
				ref := account["account_ref"].(string)
				refs = append(refs, ref)
				statusPath := "/v1/m/agenttools/sign-in?driver=claude&tenant_id=" + url.QueryEscape(tenant) + "&account_ref=" + url.QueryEscape(ref)
				call("GET", statusPath, nil, 200)
				flow := call("POST", "/v1/m/agenttools/sign-in", map[string]any{"driver": "claude", "tenant_id": tenant, "account_ref": ref}, 202)
				if flow["state"] != "needs_code" || flow["account_ref"] != ref {
					t.Fatalf("flow = %v", flow)
				}
				ids = append(ids, flow["id"].(string))
				profile := call("GET", "/v1/m/sessions/provider-profiles/"+url.PathEscape(ref)+"/configuration", nil, 200)
				home, config := profile["user_home"].(string), profile["config_home"].(string)
				raw, err := os.ReadFile(filepath.Join(home, "login-observed.txt"))
				if err != nil || string(raw) != home+"\n"+config {
					t.Fatalf("login used another home: %s (%v)", raw, err)
				}
			}
			for i, id := range ids {
				flow := call("GET", "/v1/m/agenttools/sign-in/"+id, nil, 200)
				if flow["account_ref"] != refs[i] || flow["state"] != "needs_code" {
					t.Fatalf("second account canceled the first: %v", flow)
				}
			}
			call("GET", "/v1/m/agenttools/sign-in?driver=codex&tenant_id="+tenant+"&account_ref="+refs[0], nil, 409)
			call("GET", "/v1/m/agenttools/sign-in?driver=claude&tenant_id="+tenant+"&account_ref=ppf_missing", nil, 404)
			// The booted engine must read the current license for the stored shared accounts.
			current.Store(license.EditionCommunity)
			for i, id := range ids {
				failure := call("POST", "/v1/m/agenttools/sign-in/"+id+"/code", map[string]any{"code": "fixture-code"}, 403)
				reason, _ := failure["error"].(map[string]any)
				if reason["code"] != "edition_required" || reason["edition"] != license.EditionEngineer {
					t.Fatal("the pending shared login did not refuse for its edition")
				}
				flow := call("GET", "/v1/m/agenttools/sign-in/"+id, nil, 200)
				if flow["state"] != "needs_code" || flow["account_ref"] != refs[i] {
					t.Fatal("the refused code changed a waiting login")
				}
				call(http.MethodDelete, "/v1/m/agenttools/sign-in/"+id, nil, 200)
			}
		})
	}
}

// End-to-end check of `olivares tool login` across the three roles on a real
// booted Community engine:
//   - viewer: refused (403 / exitcode.Auth), lacks sessions:own-account:write
//   - editor (developer): allowed to sign in their own personal account both
//     without --account and with --account <own profile>, and can read its status
//   - admin (superadmin): allowed to sign in the default home and their own
//     personal account, and refused on another person's personal account.
func TestToolLoginCLIRolesViewerDeveloperAdmin(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"OLIVARES_SOURCES_CONFIG", "OLIVARES_AGENT_GATEWAY_CONFIG", "OLIVARES_HOOK_PEP_CONFIG", "OLIVARES_COMMUNICATION_ACTIVATION", envSessionTokenFile, envSessionRuntimeWIF} {
		t.Setenv(name, "")
	}
	dir, bin := t.TempDir(), filepath.Join(t.TempDir(), "claude.py")
	stub := "#!" + python + "\nimport json, os, sys\n" +
		"home = os.environ['HOME']\n" +
		"flag = os.path.join(home, 'signed-in.flag')\n" +
		"if sys.argv[1:3] == ['auth', 'status']:\n" +
		" if os.path.exists(flag):\n" +
		"  print(json.dumps({'loggedIn': True, 'authMethod': 'claudeai', 'email': 'signed@example.com'}))\n" +
		" else:\n" +
		"  print(json.dumps({'loggedIn': False, 'authMethod': 'none'}))\n" +
		"elif sys.argv[1:3] == ['auth', 'login']:\n" +
		" print('https://claude.com/cai/oauth/authorize?state=role-fixture', flush=True)\n" +
		" code = sys.stdin.readline().strip()\n" +
		" if code:\n" +
		"  open(flag, 'w').write(code)\n" +
		"  sys.exit(0)\n" +
		" sys.exit(1)\n"
	if err := os.WriteFile(bin, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envSessionClaudeBin, bin)

	eng, err := boot(t.Context(), bootConfig{
		DataDir:            dir,
		Engine:             "sqlite",
		Version:            version,
		Logger:             discardLogger(),
		ApplyModuleProfile: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	srv := httptest.NewServer(eng.api.Handler())
	defer srv.Close()

	call := func(method, path, tok, tenant string, body any, want int) map[string]any {
		t.Helper()
		code, result, raw := doDemoViewJSON(t, eng.api.Handler(), method, path, tok, tenant, body)
		if code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, code, want, raw)
		}
		return result
	}

	setup, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	created := call("POST", "/v1/setup", "", "", map[string]any{
		"token": setup, "email": "admin@roles.example", "password": "fixture-password-2026!",
	}, 201)
	tenant := created["organization"].(map[string]any)["tenant_id"].(string)
	adminToken := call("POST", "/v1/auth/login", "", "", map[string]any{
		"email": "admin@roles.example", "password": "fixture-password-2026!",
	}, 200)["token"].(string)

	createUser := func(email, role string) string {
		t.Helper()
		const initialPW = "fixture-password-2026!"
		const ownPW = "fixture-password-2026!-own"
		call("POST", "/v1/users", adminToken, "", map[string]any{
			"email": email, "password": initialPW, "tenant": tenant, "role": role,
		}, 201)
		firstTok := call("POST", "/v1/auth/login", "", "", map[string]any{
			"email": email, "password": initialPW,
		}, 200)["token"].(string)
		call("POST", "/v1/account/password", firstTok, "", map[string]any{
			"current_password": initialPW, "new_password": ownPW,
		}, 204)
		return call("POST", "/v1/auth/login", "", "", map[string]any{
			"email": email, "password": ownPW,
		}, 200)["token"].(string)
	}
	devToken := createUser("dev@roles.example", auth.RoleEditor)
	viewerToken := createUser("viewer@roles.example", auth.RoleViewer)

	creds := func(tok string) []string {
		return []string{"--server", srv.URL, "--token", tok, "--tenant", tenant}
	}

	// 1. Viewer: refused with exitcode.Auth (403).
	if _, _, err := execSessionCLI(t, strings.NewReader("code\n"),
		append([]string{"tool", "login", "claude"}, creds(viewerToken)...)...); exitcode.From(err) != exitcode.Auth {
		t.Fatalf("viewer tool login = %v (exit %d), want exitcode.Auth", err, exitcode.From(err))
	}

	// 2. Developer (editor) without --account: creates own account and reaches vendor URL.
	out, errb, err := execSessionCLI(t, strings.NewReader(""),
		append([]string{"tool", "login", "claude"}, creds(devToken)...)...)
	if !strings.Contains(out, "https://claude.com/cai/oauth/authorize?state=role-fixture") {
		t.Fatalf("developer login without --account did not reach vendor authorize URL: out=%q errb=%q err=%v", out, errb, err)
	}

	// Read the developer's own account ref created by step 2.
	mine := call("GET", "/v1/m/sessions/provider-accounts/mine", devToken, tenant, nil, 200)
	items, _ := mine["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("developer own accounts = %v, want 1", mine)
	}
	devRef := items[0].(map[string]any)["account_ref"].(string)

	// 3. Developer with --account <own ppf_ref>: status and login both succeed.
	stOut, stErr, err := execSessionCLI(t, nil,
		append([]string{"tool", "status", "--account", devRef}, creds(devToken)...)...)
	if err != nil || !strings.Contains(stOut, "not signed in") {
		t.Fatalf("developer tool status --account %s: out=%q errb=%q err=%v", devRef, stOut, stErr, err)
	}
	out, errb, err = execSessionCLI(t, strings.NewReader("dev-auth-code\n"),
		append([]string{"tool", "login", "claude", "--account", devRef}, creds(devToken)...)...)
	if err != nil || !strings.Contains(out, "Claude Code is signed in.") {
		t.Fatalf("developer login --account %s: out=%q errb=%q err=%v", devRef, out, errb, err)
	}

	// 4. Admin (superadmin): default login succeeds, own personal account succeeds,
	// and another person's personal account is refused (404/403).
	out, errb, err = execSessionCLI(t, strings.NewReader("admin-auth-code\n"),
		append([]string{"tool", "login", "claude"}, creds(adminToken)...)...)
	if err != nil || !strings.Contains(out, "Claude Code is signed in.") {
		t.Fatalf("admin default login: out=%q errb=%q err=%v", out, errb, err)
	}
	adminOwn := call("POST", "/v1/m/sessions/provider-accounts/mine", adminToken, tenant, map[string]any{"driver": "claude"}, 201)
	adminOwnRef := adminOwn["account_ref"].(string)
	out, errb, err = execSessionCLI(t, strings.NewReader("admin-own-code\n"),
		append([]string{"tool", "login", "claude", "--account", adminOwnRef}, creds(adminToken)...)...)
	if err != nil || !strings.Contains(out, "Claude Code is signed in.") {
		t.Fatalf("admin own account login --account %s: out=%q errb=%q err=%v", adminOwnRef, out, errb, err)
	}
	if _, _, err := execSessionCLI(t, strings.NewReader("code\n"),
		append([]string{"tool", "login", "claude", "--account", devRef}, creds(adminToken)...)...); exitcode.From(err) != exitcode.NotFound && exitcode.From(err) != exitcode.Auth {
		t.Fatalf("admin login on developer's own account = %v (exit %d), want refusal (NotFound or Auth)", err, exitcode.From(err))
	}
}
