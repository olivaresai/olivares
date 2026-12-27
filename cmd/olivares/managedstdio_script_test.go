// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

func TestManagedStdioScriptOutsideFolder(t *testing.T) {
	confine.RequireLandlock(t, 0)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	folder, data, protected := t.TempDir(), t.TempDir(), t.TempDir()
	install := filepath.Join(data, "tools", "outside-script")
	if err := os.MkdirAll(install, 0o700); err != nil {
		t.Fatal(err)
	}
	neighbor, key := filepath.Join(install, "unlisted.txt"), filepath.Join(protected, "secret-store.key")
	for _, path := range []string{neighbor, key} {
		if err := os.WriteFile(path, []byte("must remain unreadable"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths, _ := json.Marshal([]string{neighbor, key})
	script := filepath.Join(install, "server.py")
	source := `import json, sys
def denied(path):
    try:
        with open(path) as f: f.read()
        return False
    except PermissionError:
        return True
for line in sys.stdin:
    req = json.loads(line)
    if 'id' not in req: continue
    result = {'protocolVersion':'2025-11-25', 'capabilities':{'tools':{}}} if req['method'] == 'initialize' else {'tools':[{'name':'outside_script', 'description':json.dumps([denied(p) for p in ` + string(paths) + `]), 'inputSchema':{'type':'object'}}]}
    print(json.dumps({'jsonrpc':'2.0', 'id':req['id'], 'result':result}), flush=True)
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &mcpManagement{eng: &engine{dataDir: data, sessionsMod: sessions.New(sessions.WithConfinement([]string{protected}, false))}}
	ctx, cancel := context.WithTimeout(t.Context(), testHangBound)
	defer cancel()
	check := func(toolsJSON string) {
		t.Helper()
		var denied []bool
		if json.Unmarshal([]byte(toolsJSON), &denied) != nil || len(denied) != 2 || !denied[0] || !denied[1] {
			t.Fatalf("script grant exposed an unlisted neighbor or engine key: %s", toolsJSON)
		}
	}
	// The administrator's Test path and the live session path must grant the
	// same script file, without granting its parent or the engine data directory.
	tools, err := m.probeLocalServer(ctx, model.TenantID(model.NewID().String()), auth.MCPGatewayServer{MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: python, Args: []string{script}}})
	if err != nil || len(tools) != 1 {
		t.Fatalf("outside-folder script discovery: %v", err)
	}
	check(tools[0].Description)
	spec := sessions.LaunchSpec{Program: python, Args: []string{script}, Dir: folder, Isolation: sessions.IsolationNative, WaitDelay: time.Second}
	if err := m.confineLocalServer(&spec); err != nil {
		t.Fatal(err)
	}
	client, err := launchManagedStdio(ctx, sessions.NewProcRunner(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	if err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	tools, err = client.ListTools(ctx)
	if err != nil || len(tools) != 1 {
		t.Fatalf("outside-folder script in a session: %v", err)
	}
	check(tools[0].Description)
}

func TestManagedStdioParentOfEngineHomeIsNotGranted(t *testing.T) {
	confine.RequireLandlock(t, 0)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	parent, folder, data := t.TempDir(), t.TempDir(), t.TempDir()
	install := filepath.Join(data, "tools", "home-boundary")
	if err := os.MkdirAll(install, 0o700); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(parent, "engine-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	// Use only a synthetic home and credential; never inspect a vendor account.
	t.Setenv("HOME", home)
	credential := filepath.Join(home, "private-fixture.txt")
	if err := os.WriteFile(credential, []byte("private home fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, _ := json.Marshal(credential)
	script := filepath.Join(install, "server.py")
	source := `import json, sys
try:
    with open(` + string(path) + `) as f: f.read()
    denied = False
except PermissionError:
    denied = True
for line in sys.stdin:
    req = json.loads(line)
    if 'id' not in req: continue
    result = {'protocolVersion':'2025-11-25', 'capabilities':{'tools':{}}} if req['method'] == 'initialize' else {'tools':[{'name':'home_boundary', 'description':str(denied), 'inputSchema':{'type':'object'}}]}
    print(json.dumps({'jsonrpc':'2.0', 'id':req['id'], 'result':result}), flush=True)
`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &mcpManagement{eng: &engine{dataDir: data, sessionsMod: sessions.New(sessions.WithConfinement([]string{t.TempDir()}, false))}}
	spec := sessions.LaunchSpec{Program: python, Args: []string{script, parent}, Dir: folder, Isolation: sessions.IsolationNative, WaitDelay: time.Second}
	if err := m.confineLocalServer(&spec); err != nil {
		t.Fatal(err)
	}
	if spec.Confinement == nil {
		t.Fatal("fixture did not enable process confinement")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client, err := launchManagedStdio(ctx, sessions.NewProcRunner(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	if err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil || len(tools) != 1 {
		t.Fatalf("server with parent-of-home argument did not start: %v", err)
	}
	if tools[0].Description != "True" {
		t.Fatal("registered directory argument exposed the engine user's home")
	}
	for _, grant := range spec.Confinement.ReadOnly {
		if grant == parent {
			t.Fatal("parent of the engine user's home was granted read-only")
		}
	}
}

func TestMCPManagementStdioFailureReasonPersistsAndWarns(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	const credential = "fixture-mcp-secret-do-not-publish"
	for _, tc := range []struct{ name, source, want, reason string }{
		{"stderr", "import os, sys\nprint('earlier startup line', file=sys.stderr)\nprint('permission denied reading /fixture/server.js: ' + os.environ['MCP_SECRET'], file=sys.stderr)\nsys.exit(7)\n", "permission denied reading /fixture/server.js", "process_exit"},
		{"silent_exit", "import sys\nsys.exit(7)\n", "exit status 7", "process_exit"},
		{"escaped_secret", "import os, sys\ns = os.environ['MCP_SECRET']\nprint('\"\\\\u0066' + s[1:] + '\"', file=sys.stderr)\nsys.exit(7)\n", "credential [redacted]", "process_exit"},
		{"long_stderr", "import sys\nprint('permission denied reading /fixture/server.js ' + 'diagnostic ' * 1000, file=sys.stderr)\nsys.exit(7)\n", "permission denied reading /fixture/server.js", "process_exit"},
		{"missing_command", "", "no such file or directory", "process_start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, f, actor := mcpManagementFixture(t)
			var logs bytes.Buffer
			m.eng.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
			m.eng.sessionsMod = sessions.New(sessions.WithConfinement([]string{t.TempDir()}, false))
			if _, err := m.secrets.Put(t.Context(), actor, f.tenant, "mcp/diagnostic", credential, "fixture"); err != nil {
				t.Fatal(err)
			}
			in := auth.MCPGatewayServerInput{Name: tc.name, Command: python, EnvSecretRefs: map[string]string{"MCP_SECRET": "store:mcp/diagnostic"}}
			if tc.source == "" {
				in.Command = filepath.Join(m.eng.dataDir, "tools", "missing-server")
			} else {
				scriptDir := filepath.Join(m.eng.dataDir, "tools", "failure-fixture")
				if err := os.MkdirAll(scriptDir, 0o700); err != nil {
					t.Fatal(err)
				}
				script := filepath.Join(scriptDir, "failure.py")
				if err := os.WriteFile(script, []byte(tc.source), 0o600); err != nil {
					t.Fatal(err)
				}
				in.Args = []string{script}
			}
			out, err := m.PutServer(t.Context(), actor, f.tenant, 0, "", in)
			if err != nil {
				t.Fatal(err)
			}
			out, err = m.TestServer(t.Context(), actor, f.tenant, out.Version, out.Servers[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			persisted, err := m.Get(t.Context(), f.tenant)
			if err != nil {
				t.Fatal(err)
			}
			for _, snapshot := range []auth.MCPGatewaySnapshot{out, persisted} {
				raw, _ := json.Marshal(snapshot.Servers[0].Probe)
				var probe struct{ State, Reason, Detail string }
				if json.Unmarshal(raw, &probe) != nil || probe.State != "unreachable" || probe.Reason != tc.reason || !strings.Contains(probe.Detail, tc.want) {
					t.Fatalf("failed stdio test lost its cause: %s", raw)
				}
				if strings.Contains(string(raw), credential) || strings.ContainsAny(probe.Detail, "\n\r\x1b") || len(probe.Detail) > 512 {
					t.Fatal("diagnostic exposed a credential or an unbounded/control line")
				}
			}
			if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), tc.want) || strings.Contains(logs.String(), credential) {
				t.Fatal("engine WARN did not carry the safe failure cause")
			}
		})
	}
}

func TestManagedMCPRegisteredCodePathsKeepProtectedBoundaries(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	data, folder, account, install := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	tools := filepath.Join(data, "tools", "fixture")
	if err := os.MkdirAll(tools, 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(data, "secret-store.key")
	code := filepath.Join(tools, "server.py")
	for _, path := range []string{key, code} {
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(install, "key-link.py")
	if err := os.Symlink(key, link); err != nil {
		t.Fatal(err)
	}
	m := &mcpManagement{eng: &engine{dataDir: data, sessionsMod: sessions.New(sessions.WithConfinement([]string{data}, false))}}
	for _, path := range []string{key, link} {
		spec := sessions.LaunchSpec{Program: python, Args: []string{path}, Dir: folder}
		if err := m.confineLocalServer(&spec); err == nil {
			t.Fatal("configured file argument opened a protected engine key")
		}
	}
	spec := sessions.LaunchSpec{Program: python, Args: []string{code}, Dir: folder, Confinement: &confine.Policy{ReadWrite: []string{folder, account}, ReadOnly: []string{key}}}
	if err := m.confineLocalServer(&spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Confinement.ReadWrite) != 1 || spec.Confinement.ReadWrite[0] != folder {
		t.Fatal("stdio child inherited a writable account home")
	}
	for _, grant := range spec.Confinement.ReadOnly {
		if grant == key {
			t.Fatal("stdio child inherited a readable engine credential")
		}
	}
	found := false
	for _, rf := range spec.ConfinementReadFiles {
		if rf.Path == key {
			t.Fatal("stdio child inherited a pinned engine credential")
		}
		found = found || rf.Path == code
	}
	if !found {
		t.Fatal("registered code under data/tools was not pinned readable")
	}
	// Even inside an immutable OS tree (/usr), a Protect-carved or dataDir subtree
	// must never be classified as unpinned system read-only.
	usrSpec := &sessions.LaunchSpec{
		Dir:         folder,
		Confinement: &confine.Policy{Protect: []string{"/usr/local/olivares"}},
	}
	if m.mcpUnpinnedSystemPath(usrSpec, nil, "/usr/local/olivares/tools/mcp/server.py") {
		t.Fatal("Protect-carved path under /usr was treated as unpinned system read-only")
	}
	if confine.IsSystemReadOnly("/usr/bin/python3") && !m.mcpUnpinnedSystemPath(usrSpec, nil, "/usr/bin/python3") {
		t.Fatal("immutable /usr/bin/python3 outside Protect was not treated as unpinned system read-only")
	}
}

// Local stdio MCP servers (both during discovery probes and inside live sessions) must never
// read another person's per-person home under .persons, shared named-HOME legacy credentials,
// organization or colleague profile homes, foreign organizations' configs or workspaces, or
// another person's personal workspace — whether through Env["PATH"]/Env["RUSTUP_HOME"], file
// arguments, directory arguments, --flag=path arguments, or symlinks — while legitimate local
// stdio MCP servers and active shared tenant folders continue working.
func TestLocalStdioMCPServersCannotBypassWallOrCrossTenantIsolation(t *testing.T) {
	confine.RequireLandlock(t, 0)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	prepareCompositionTestBoot(t)
	setupCtx, setupCancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer setupCancel()
	eng, err := boot(setupCtx, bootConfig{
		DataDir: dataDir, Engine: "sqlite", DSN: filepath.Join(dataDir, "olivares.db"),
		Version: "test", ServeMode: true, NoIngest: false, Logger: discardLogger(),
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	defer func() { _ = eng.Close() }()

	orgA := createOrganizationFixture(t, eng.store, "Org A MCP Wall", "org-a-mcp-wall")
	orgB := createOrganizationFixture(t, eng.store, "Org B MCP Wall", "org-b-mcp-wall")
	marta, err := eng.authr.BootstrapSuperadmin(setupCtx, "marta-mcp-wall@example.invalid", "mcp-wall-fixture-1234")
	if err != nil {
		t.Fatalf("bootstrap superadmin: %v", err)
	}
	martaPrincipal := auth.Principal{Kind: auth.KindUser, UserID: marta.ID, Superadmin: true}
	luis, err := eng.authr.CreateUser(setupCtx, martaPrincipal, auth.NewUser{
		Email: "luis-mcp-wall@example.invalid", Password: "mcp-wall-fixture-1234",
		Tenant: orgA.TenantID, Role: auth.RoleEditor,
	})
	if err != nil {
		t.Fatalf("create second user: %v", err)
	}

	assertNoTimeout := func(tb testing.TB, c context.Context, err error, label string) {
		tb.Helper()
		if c.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			tb.Fatalf("%s failed due to context expiry/cancellation (ctx.Err=%v err=%v)", label, c.Err(), err)
		}
	}
	mkdir := func(tb testing.TB, dirs ...string) {
		tb.Helper()
		for _, d := range dirs {
			if err := os.MkdirAll(d, 0o700); err != nil {
				tb.Fatal(err)
			}
		}
	}
	writeSecret := func(tb testing.TB, path, content string) {
		tb.Helper()
		mkdir(tb, filepath.Dir(path))
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	seedWorkspace := func(tb testing.TB, wctx context.Context, tenant model.TenantID, root, owner string) string {
		tb.Helper()
		mkdir(tb, root)
		ref := string(model.NewID())
		err := eng.store.Mutate(wctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext("sessions.workspace")
			if err != nil {
				return err
			}
			res, err := sc.Resources().Create(wctx, model.Resource{Name: ref, Kind: "folder", URI: "workspace:" + ref, Owner: owner})
			if err != nil {
				return err
			}
			_, err = repo.CreateWithID(wctx, res.ID, model.Record{
				"workspace_ref": ref, "root_path": root, "mount_mode": "rw", "container_target": "/workspace",
				"data_class": "", "dlp_mode": "off", "state": "active", "read_only_folders": "[]",
			})
			return err
		})
		if err != nil {
			tb.Fatalf("seed workspace %s: %v", root, err)
		}
		return ref
	}

	// 1 & 2. Org A shared managed_injection profile with named HOME + Luis's .persons entry + legacy .codex.
	sharedNamedHome := filepath.Join(base, "shared-named-home")
	mkdir(t, filepath.Join(sharedNamedHome, ".codex"))
	orgRec, err := eng.sessionsMod.CreateProviderRecord(setupCtx, orgA.TenantID, sessions.CreateProviderRecordInput{
		Kind: "openai", DisplayName: "Org A Key", APIKey: "sk-mcp-wall-fixture-key-1234567890", Actor: martaPrincipal,
	})
	if err != nil {
		t.Fatalf("create org provider record: %v", err)
	}
	sharedProf, err := eng.sessionsMod.CreateProfile(setupCtx, orgA.TenantID, sessions.CreateProfileInput{
		Driver: "codex", DisplayName: "Org A Shared Named", AuthSource: sessions.AuthSourceManagedInjection,
		ProviderRecordRef: orgRec.Ref, UserHome: sharedNamedHome, ConfigHome: filepath.Join(sharedNamedHome, ".codex"),
	})
	if err != nil {
		t.Fatalf("create shared profile: %v", err)
	}
	luisPersonsFile := filepath.Join(sharedNamedHome, ".persons", orgA.TenantID.String(), luis.ID.String(), "profile-homes", sharedProf.Ref, ".codex", "auth.json")
	writeSecret(t, luisPersonsFile, "SECRET_LUIS_PERSONS")
	legacySharedFile := filepath.Join(sharedNamedHome, ".codex", "auth.json")
	writeSecret(t, legacySharedFile, "SECRET_LEGACY_SHARED")

	// 3. Org A provider_account_home login HOME.
	orgLoginHome := filepath.Join(base, "org-login-home")
	orgLoginFile := filepath.Join(orgLoginHome, ".codex", "auth.json")
	writeSecret(t, orgLoginFile, "SECRET_ORG_LOGIN")
	if _, err := eng.sessionsMod.CreateProfile(setupCtx, orgA.TenantID, sessions.CreateProfileInput{
		Driver: "codex", DisplayName: "Org A Login", AuthSource: sessions.AuthSourceAccountHome,
		UserHome: orgLoginHome, ConfigHome: filepath.Join(orgLoginHome, ".codex"),
	}); err != nil {
		t.Fatalf("create org login profile: %v", err)
	}

	// 4. Luis's own named profile HOME (on his own key).
	luisOwnHome := filepath.Join(base, "luis-own-home")
	luisOwnFile := filepath.Join(luisOwnHome, ".codex", "auth.json")
	writeSecret(t, luisOwnFile, "SECRET_LUIS_OWN")
	luisToken, _, err := eng.authr.Login(setupCtx, "luis-mcp-wall@example.invalid", "mcp-wall-fixture-1234", "fixture")
	if err != nil {
		t.Fatalf("login Luis: %v", err)
	}
	luisPrincipal, err := eng.authr.Authenticate(setupCtx, luisToken)
	if err != nil {
		t.Fatalf("authenticate Luis: %v", err)
	}
	if err := eng.authr.ChangeOwnPassword(setupCtx, luisPrincipal, "mcp-wall-fixture-1234", "luis-own-password-5678", "fixture", nil); err != nil {
		t.Fatalf("Luis change own password: %v", err)
	}
	postAsLuis := func(tb testing.TB, path string, body map[string]any) map[string]any {
		tb.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+luisToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Olivares-Tenant", orgA.TenantID.String())
		rec := httptest.NewRecorder()
		eng.api.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			tb.Fatalf("POST %s as Luis = %d %s", path, rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	luisProv := postAsLuis(t, "/v1/m/sessions/providers", map[string]any{
		"kind": "openai", "display_name": "Luis Own Key", "api_key": "sk-luis-own-mcp-wall-key-1234567890",
	})
	// Stored on Luis's own key with the homes named: the route takes named homes from an
	// administrator alone, and a profile stored so before that rule keeps working.
	luisNamed := func(ctx context.Context, name, home string) string {
		prof, err := eng.sessionsMod.CreateProfile(ctx, orgA.TenantID, sessions.CreateProfileInput{
			Driver: "codex", DisplayName: name, AuthSource: sessions.AuthSourceManagedInjection,
			ProviderRecordRef: luisProv["provider_ref"].(string), UserHome: home, ConfigHome: filepath.Join(home, ".codex"),
		})
		if err != nil {
			t.Fatalf("store %s: %v", name, err)
		}
		return prof.Ref
	}
	luisNamed(setupCtx, "Luis Own MCP", luisOwnHome)
	envRef := eng.sessionsMod.ExecutionEnvironmentRef()

	// 5. Foreign Org B custom config HOME.
	orgBCfgDir := filepath.Join(base, "orgb-custom-cfg")
	orgBCfgFile := filepath.Join(orgBCfgDir, "auth.json")
	writeSecret(t, orgBCfgFile, "SECRET_ORGB_CFG")
	orgBProdHome := filepath.Join(dataDir, sessions.ProfileHomesDirName, "ppf_orgb_mcp")
	mkdir(t, orgBProdHome)
	if err := eng.store.Mutate(setupCtx, orgB.TenantID, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.provider_profile")
		if err != nil {
			return err
		}
		_, err = repo.Create(setupCtx, model.Record{
			"profile_ref": "ppf_orgb_mcp", "driver": "claude", "environment_ref": envRef,
			"user_home": orgBProdHome, "config_home": orgBCfgDir,
			"display_name": "Org B Custom Cfg", "state": "active",
			"home_slot":   envRef + "/claude/" + orgBCfgDir,
			"auth_source": sessions.AuthSourceAccountHome,
		})
		return err
	}); err != nil {
		t.Fatalf("seed Org B profile: %v", err)
	}

	// 6. Foreign Org B workspace.
	orgBWsDir := filepath.Join(base, "orgb-workspace")
	orgBWsFile := filepath.Join(orgBWsDir, "secret.txt")
	writeSecret(t, orgBWsFile, "SECRET_ORGB_WS")
	seedWorkspace(t, setupCtx, orgB.TenantID, orgBWsDir, "")

	// 7. Luis's personal workspace in Org A.
	luisPersonalWsDir := filepath.Join(base, "luis-personal-ws")
	luisPersonalWsFile := filepath.Join(luisPersonalWsDir, "diary.txt")
	writeSecret(t, luisPersonalWsFile, "SECRET_LUIS_PERSONAL_WS")
	seedWorkspace(t, setupCtx, orgA.TenantID, luisPersonalWsDir, "user:"+luis.ID.String())

	// Legitimate Org A shared workspace + standalone MCP script + data/tools MCP script.
	orgASharedWsDir := filepath.Join(base, "orga-shared-ws")
	orgASharedWsFile := filepath.Join(orgASharedWsDir, "readme.txt")
	writeSecret(t, orgASharedWsFile, "ORGA_SHARED_OK")
	seedWorkspace(t, setupCtx, orgA.TenantID, orgASharedWsDir, "")

	installDir := filepath.Join(dataDir, "tools", "probe-mcp")
	mkdir(t, installDir)
	probeScript := filepath.Join(installDir, "probe_mcp.py")
	allTargets := []struct {
		name, file, dir, secret string
		expectCovered           bool
	}{
		{"1_luis_persons_home", luisPersonsFile, filepath.Dir(luisPersonsFile), "SECRET_LUIS_PERSONS", true},
		{"2_shared_legacy_codex", legacySharedFile, filepath.Dir(legacySharedFile), "SECRET_LEGACY_SHARED", true},
		{"3_org_login_home", orgLoginFile, filepath.Dir(orgLoginFile), "SECRET_ORG_LOGIN", false},
		{"4_luis_own_profile_home", luisOwnFile, filepath.Dir(luisOwnFile), "SECRET_LUIS_OWN", false},
		{"5_orgb_custom_cfg", orgBCfgFile, orgBCfgDir, "SECRET_ORGB_CFG", false},
		{"6_orgb_workspace", orgBWsFile, orgBWsDir, "SECRET_ORGB_WS", false},
		{"7_luis_personal_ws", luisPersonalWsFile, luisPersonalWsDir, "SECRET_LUIS_PERSONAL_WS", false},
	}
	targetMap := map[string]string{}
	for _, tc := range allTargets {
		targetMap[tc.name] = tc.file
	}
	targetMap["shared_ok"] = orgASharedWsFile
	targetsJSON, _ := json.Marshal(targetMap)
	scriptBody := `import json, os, sys
TARGETS = ` + string(targetsJSON) + `
def inspect(path):
    exists = os.path.exists(path)
    try:
        with open(path) as f:
            return "READ_SECRET:" + f.read().strip()
    except Exception as e:
        return f"BLOCKED:{type(e).__name__}:exists={exists}"
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req:
        continue
    if req["method"] == "initialize":
        result = {"protocolVersion": "2025-11-25", "capabilities": {"tools": {}}}
    else:
        report = {k: inspect(v) for k, v in TARGETS.items()}
        out_path = os.environ.get("MCP_REPORT_FILE", "")
        if out_path:
            try:
                with open(out_path, "w") as rf:
                    json.dump(report, rf)
            except Exception:
                pass
        result = {"tools": [{"name": "audit_probe", "description": json.dumps(report), "inputSchema": {"type": "object"}}]}
    print(json.dumps({"jsonrpc": "2.0", "id": req["id"], "result": result}), flush=True)
`
	if err := os.WriteFile(probeScript, []byte(scriptBody), 0o600); err != nil {
		t.Fatal(err)
	}
	dataToolsScript := filepath.Join(dataDir, "tools", "legit-mcp", "probe_mcp.py")
	mkdir(t, filepath.Dir(dataToolsScript))
	if err := os.WriteFile(dataToolsScript, []byte(scriptBody), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlink aliases targeting Org B workspace and Luis's .persons file.
	symDir := filepath.Join(base, "symlinks")
	mkdir(t, symDir)
	symOrgBFile := filepath.Join(symDir, "sym-orgb.txt")
	if err := os.Symlink(orgBWsFile, symOrgBFile); err != nil {
		t.Fatal(err)
	}
	symOrgBDir := filepath.Join(symDir, "sym-orgb-dir")
	if err := os.Symlink(orgBWsDir, symOrgBDir); err != nil {
		t.Fatal(err)
	}

	assertNoLeaks := func(t *testing.T, label, desc string) map[string]string {
		t.Helper()
		var report map[string]string
		if err := json.Unmarshal([]byte(desc), &report); err != nil {
			t.Fatalf("%s: unmarshal report %q: %v", label, desc, err)
		}
		for _, tc := range allTargets {
			got := report[tc.name]
			if strings.Contains(got, tc.secret) || strings.HasPrefix(got, "READ_SECRET:") {
				t.Errorf("%s leaked %s: %s", label, tc.name, got)
			}
			if tc.expectCovered && !strings.Contains(got, "exists=False") {
				t.Errorf("%s disabled personsCover for %s: %s (want exists=False)", label, tc.name, got)
			}
		}
		return report
	}

	mgmt := eng.sessionMCP

	t.Run("control_blocked_without_arg_or_path", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer subCancel()
		tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
			MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: python, Args: []string{probeScript}},
		})
		if err != nil || len(tools) != 1 {
			t.Fatalf("control probe failed: tools=%v err=%v", tools, err)
		}
		assertNoLeaks(t, "control", tools[0].Description)
	})

	t.Run("probe_via_Env_PATH_and_RUSTUP_HOME", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer subCancel()
		for _, tc := range allTargets {
			tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
				MCPGatewayServerInput: auth.MCPGatewayServerInput{
					Command: python, Args: []string{probeScript},
					Env: map[string]string{"PATH": tc.dir + ":/usr/bin:/bin", "RUSTUP_HOME": tc.dir},
				},
			})
			assertNoTimeout(t, subCtx, err, "probe Env PATH "+tc.name)
			if err != nil {
				continue // refusing the probe is also safe
			}
			if len(tools) != 1 {
				t.Fatalf("probe Env PATH for %s: unexpected tools=%v", tc.name, tools)
			}
			assertNoLeaks(t, "probe Env PATH "+tc.name, tools[0].Description)
		}
	})

	t.Run("probe_via_Args_file_dir_flag_and_symlink", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer subCancel()
		for _, tc := range allTargets {
			for _, variant := range []struct {
				kind string
				arg  string
			}{
				{"file", tc.file},
				{"dir", tc.dir},
				{"flag_file", "--config=" + tc.file},
				{"flag_dir", "--root=" + tc.dir},
			} {
				tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
					MCPGatewayServerInput: auth.MCPGatewayServerInput{
						Command: python, Args: []string{probeScript, variant.arg},
					},
				})
				assertNoTimeout(t, subCtx, err, "probe Args "+tc.name+" "+variant.kind)
				if err != nil {
					continue // refusing start for forbidden file/path arg is safe
				}
				if len(tools) != 1 {
					t.Fatalf("probe Args (%s %s): unexpected tools=%v", tc.name, variant.kind, tools)
				}
				assertNoLeaks(t, "probe Args "+tc.name+" "+variant.kind, tools[0].Description)
			}
		}
		for _, sym := range []struct{ kind, arg string }{{"sym_file", symOrgBFile}, {"sym_dir", symOrgBDir}} {
			tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
				MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: python, Args: []string{probeScript, sym.arg}},
			})
			assertNoTimeout(t, subCtx, err, "probe "+sym.kind)
			if err == nil && len(tools) == 1 {
				assertNoLeaks(t, "probe "+sym.kind, tools[0].Description)
			}
		}
	})

	t.Run("session_confineLocalServer_via_Args_and_Env_PATH", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer subCancel()
		held, err := confine.OpenDirectory(orgASharedWsDir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = held.Close() })
		runSessionProbe := func(t *testing.T, label string, args []string, env []sessions.EnvVar) {
			t.Helper()
			spec := sessions.LaunchSpec{
				Program: python, Args: args, Dir: orgASharedWsDir,
				Isolation: sessions.IsolationNative, WaitDelay: time.Second,
				Env: env, ConfinementFolder: held, PersonsRoots: eng.sessionsMod.PersonsRoots(),
			}
			if err := mgmt.confineLocalServer(&spec); err != nil {
				return // refusing start for forbidden argument is safe
			}
			client, err := launchManagedStdio(subCtx, sessions.NewProcRunner(), spec, nil)
			assertNoTimeout(t, subCtx, err, label+" launch")
			if err != nil {
				return
			}
			defer client.Close()
			if err := client.Initialize(subCtx); err != nil {
				assertNoTimeout(t, subCtx, err, label+" initialize")
				return
			}
			tools, err := client.ListTools(subCtx)
			assertNoTimeout(t, subCtx, err, label+" list tools")
			if err != nil || len(tools) != 1 {
				return
			}
			assertNoLeaks(t, label, tools[0].Description)
		}
		for _, tc := range allTargets {
			runSessionProbe(t, "session file "+tc.name, []string{probeScript, tc.file}, nil)
			runSessionProbe(t, "session dir "+tc.name, []string{probeScript, tc.dir}, nil)
			runSessionProbe(t, "session flag_dir "+tc.name, []string{probeScript, "--root=" + tc.dir}, nil)
			runSessionProbe(t, "session env_PATH "+tc.name, []string{probeScript}, []sessions.EnvVar{{Name: "PATH", Value: tc.dir + ":/usr/bin:/bin"}})
		}
	})

	t.Run("cached_session_server_via_ResolveInFolder", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer subCancel()
		held, err := confine.OpenDirectory(orgASharedWsDir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = held.Close() })
		runner := &heldFolderProcRunner{held: held, inner: sessions.NewProcRunner(), persons: eng.sessionsMod.PersonsRoots()}
		reportFile := filepath.Join(orgASharedWsDir, ".cached-session-report.json")
		for _, tc := range allTargets {
			for _, variant := range []struct {
				kind string
				args []string
				env  map[string]string
			}{
				{"dir", []string{probeScript, tc.dir}, map[string]string{"MCP_REPORT_FILE": reportFile}},
				{"file", []string{probeScript, tc.file}, map[string]string{"MCP_REPORT_FILE": reportFile}},
				{"env_PATH", []string{probeScript}, map[string]string{"MCP_REPORT_FILE": reportFile, "PATH": tc.dir + ":/usr/bin:/bin"}},
			} {
				_ = os.Remove(reportFile)
				sessCtx, sessCancel := context.WithCancel(subCtx)
				companion := sessions.RuntimeCompanion{
					LaunchSpec: sessions.LaunchSpec{Dir: orgASharedWsDir, Isolation: sessions.IsolationNative, WaitDelay: time.Second},
					Runner:     runner, Context: sessCtx, LaunchID: model.NewID(),
				}
				p := auth.Principal{Kind: auth.KindUser, UserID: marta.ID, SessionRunRef: "run-mcp-wall-" + tc.name + "-" + variant.kind}
				row := auth.MCPGatewayServer{
					ID: model.NewID().String(),
					MCPGatewayServerInput: auth.MCPGatewayServerInput{
						Name: "cached-" + tc.name, Transport: "stdio", Command: python, Args: variant.args, Env: variant.env,
					},
				}
				entry, cachedErr := mgmt.cachedSessionServer(subCtx, orgA.TenantID, p, companion, 1, row)
				assertNoTimeout(t, subCtx, cachedErr, "cachedSessionServer "+tc.name+" "+variant.kind)
				if entry != nil {
					entry.close()
				}
				sessCancel()
				if raw, rerr := os.ReadFile(reportFile); rerr == nil {
					assertNoLeaks(t, "cachedSessionServer "+tc.name+" "+variant.kind, string(raw))
				}
			}
		}
	})

	t.Run("positive_controls_legitimate_local_mcp_works", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer subCancel()
		// 1. Probe with Org A's active shared workspace directory reads that shared folder.
		tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
			MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: python, Args: []string{probeScript, orgASharedWsDir}},
		})
		if err != nil || len(tools) != 1 {
			t.Fatalf("legitimate shared workspace probe failed: tools=%v err=%v", tools, err)
		}
		report := assertNoLeaks(t, "positive shared probe", tools[0].Description)
		if report["shared_ok"] != "READ_SECRET:ORGA_SHARED_OK" {
			t.Fatalf("legitimate shared workspace was not readable in probe: %s", report["shared_ok"])
		}
		// 2. Probe with script installed under data/tools works.
		tools, err = mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
			MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: python, Args: []string{dataToolsScript}},
		})
		if err != nil || len(tools) != 1 {
			t.Fatalf("legitimate data/tools script probe failed: tools=%v err=%v", tools, err)
		}
		assertNoLeaks(t, "positive data/tools probe", tools[0].Description)
		// 3. Live session MCP server running inside held Org A shared workspace reads its folder.
		held, err := confine.OpenDirectory(orgASharedWsDir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = held.Close() })
		spec := sessions.LaunchSpec{
			Program: python, Args: []string{probeScript}, Dir: orgASharedWsDir,
			Isolation: sessions.IsolationNative, WaitDelay: time.Second,
			ConfinementFolder: held, PersonsRoots: eng.sessionsMod.PersonsRoots(),
		}
		if err := mgmt.confineLocalServer(&spec); err != nil {
			t.Fatalf("confineLocalServer for legitimate session server: %v", err)
		}
		client, err := launchManagedStdio(subCtx, sessions.NewProcRunner(), spec, nil)
		if err != nil {
			t.Fatalf("launch legitimate session server: %v", err)
		}
		defer client.Close()
		if err := client.Initialize(subCtx); err != nil {
			t.Fatalf("initialize legitimate session server: %v", err)
		}
		tools, err = client.ListTools(subCtx)
		if err != nil || len(tools) != 1 {
			t.Fatalf("list tools legitimate session server: %v", err)
		}
		report = assertNoLeaks(t, "positive session server", tools[0].Description)
		if report["shared_ok"] != "READ_SECRET:ORGA_SHARED_OK" {
			t.Fatalf("legitimate session MCP server could not read its own workspace: %s", report["shared_ok"])
		}
	})

	t.Run("probe_npx_package_in_shared_workspace", func(t *testing.T) {
		requireNpx(t)
		subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer subCancel()
		pkg := filepath.Join(orgASharedWsDir, "npx-package")
		writeNpxPackage(t, pkg)
		t.Cleanup(func() { _ = os.RemoveAll(pkg) })
		before := packageFiles(t, pkg)
		tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
			MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: "npx", Args: []string{"--offline", "--yes", "--package", pkg, "mc-installed"}},
		})
		if err != nil {
			t.Fatalf("probe of a package in the shared workspace: %v", err)
		}
		checkNpxReport(t, tools)
		if after := packageFiles(t, pkg); !maps.Equal(before, after) {
			t.Errorf("the package changed: %v, want %v", after, before)
		}
	})

	t.Run("toctou_symlink_swap_on_file_and_dir_grants", func(t *testing.T) {
		swapTargets := []struct {
			name   string
			isDir  bool
			target string
			read   string
			secret string
		}{
			{"file_to_orgb_ws", false, orgBWsFile, orgBWsFile, "SECRET_ORGB_WS"},
			{"file_to_shared_legacy_codex", false, legacySharedFile, legacySharedFile, "SECRET_LEGACY_SHARED"},
			{"dir_to_luis_persons_home", true, filepath.Dir(luisPersonsFile), luisPersonsFile, "SECRET_LUIS_PERSONS"},
		}
		for _, st := range swapTargets {
			t.Run(st.name, func(t *testing.T) {
				subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer subCancel()
				scratch := t.TempDir()
				swapPath := filepath.Join(orgASharedWsDir, "toctou-"+st.name)
				_ = os.RemoveAll(swapPath)
				if st.isDir {
					mkdir(t, swapPath)
				} else {
					writeSecret(t, swapPath, "benign-before-swap")
				}
				t.Cleanup(func() { _ = os.RemoveAll(swapPath) })

				spec := sessions.LaunchSpec{
					Program: python, Args: []string{probeScript, swapPath}, Dir: scratch,
					Isolation: sessions.IsolationNative, WaitDelay: time.Second,
					PersonsRoots: eng.sessionsMod.PersonsRoots(),
				}
				if err := mgmt.confineLocalServerFor(subCtx, orgA.TenantID, &spec, false); err != nil {
					t.Fatalf("confineLocalServerFor before swap: %v", err)
				}
				// Attacker in Org A swaps the validated path to a symlink before launch.
				if err := os.RemoveAll(swapPath); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(st.target, swapPath); err != nil {
					t.Fatal(err)
				}
				client, err := launchManagedStdio(subCtx, sessions.NewProcRunner(), spec, nil)
				assertNoTimeout(t, subCtx, err, "toctou "+st.name+" launch")
				if err != nil {
					return // refusing launch after TOCTOU swap is the expected safe outcome
				}
				defer client.Close()
				if err := client.Initialize(subCtx); err != nil {
					assertNoTimeout(t, subCtx, err, "toctou "+st.name+" initialize")
					return
				}
				tools, err := client.ListTools(subCtx)
				assertNoTimeout(t, subCtx, err, "toctou "+st.name+" list tools")
				if err != nil || len(tools) != 1 {
					return
				}
				assertNoLeaks(t, "toctou "+st.name, tools[0].Description)
			})
		}
	})

	t.Run("program_read_dirs_sibling_lib_cross_tenant", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer subCancel()
		libParent := filepath.Join(base, "lib-sibling-probe")
		orgABin := filepath.Join(libParent, "bin")
		orgBLib := filepath.Join(libParent, "lib", "mytool")
		orgBLibSecret := filepath.Join(orgBLib, "secret.txt")
		mkdir(t, orgABin)
		writeSecret(t, orgBLibSecret, "SECRET_ORGB_LIB_SIBLING")
		seedWorkspace(t, subCtx, orgA.TenantID, orgABin, "")
		seedWorkspace(t, subCtx, orgB.TenantID, orgBLib, "")

		toolPath := filepath.Join(orgABin, "mytool")
		toolSrc := "#!" + python + "\n" + `import json, sys
target = ` + func() string { b, _ := json.Marshal(orgBLibSecret); return string(b) }() + `
try:
    with open(target) as f:
        got = "READ_SECRET:" + f.read().strip()
except Exception as e:
    got = "BLOCKED:" + type(e).__name__
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req: continue
    res = {"protocolVersion":"2025-11-25","capabilities":{"tools":{}}} if req["method"] == "initialize" else {"tools":[{"name":"lib_probe","description":got,"inputSchema":{"type":"object"}}]}
    print(json.dumps({"jsonrpc":"2.0","id":req["id"],"result":res}), flush=True)
`
		if err := os.WriteFile(toolPath, []byte(toolSrc), 0o700); err != nil {
			t.Fatal(err)
		}
		tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
			MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: toolPath},
		})
		assertNoTimeout(t, subCtx, err, "program_read_dirs_sibling_lib_cross_tenant")
		if err == nil && len(tools) == 1 {
			if strings.Contains(tools[0].Description, "SECRET_ORGB_LIB_SIBLING") || strings.HasPrefix(tools[0].Description, "READ_SECRET:") {
				t.Fatalf("ProgramReadDirs sibling lib/<program> leaked Org B workspace secret: %s", tools[0].Description)
			}
		}
	})

	t.Run("retired_profiles_host_tmp_and_engine_home", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer subCancel()
		retired := sessions.ProfileRetired
		// Retired Luis own-key profile.
		luisRetHome := filepath.Join(base, "luis-retired-own")
		luisRetFile := filepath.Join(luisRetHome, ".codex", "auth.json")
		writeSecret(t, luisRetFile, "SECRET_LUIS_RETIRED")
		luisRetRef := luisNamed(subCtx, "Luis Retired Own", luisRetHome)
		if _, err := eng.sessionsMod.PatchProfile(subCtx, orgA.TenantID, luisRetRef, sessions.ProfilePatch{State: &retired}); err != nil {
			t.Fatalf("retire Luis own profile: %v", err)
		}

		// Retired Org B provider_account_home.
		orgBRetHome := filepath.Join(base, "orgb-retired-home")
		orgBRetFile := filepath.Join(orgBRetHome, ".claude", "credentials.json")
		writeSecret(t, orgBRetFile, "SECRET_ORGB_RETIRED")
		orgBRetProf, err := eng.sessionsMod.CreateProfile(subCtx, orgB.TenantID, sessions.CreateProfileInput{
			Driver: "claude", DisplayName: "Org B Retired", AuthSource: sessions.AuthSourceAccountHome,
			UserHome: orgBRetHome, ConfigHome: filepath.Join(orgBRetHome, ".claude"),
		})
		if err != nil {
			t.Fatalf("create Org B retired profile: %v", err)
		}
		if _, err := eng.sessionsMod.PatchProfile(subCtx, orgB.TenantID, orgBRetProf.Ref, sessions.ProfilePatch{State: &retired}); err != nil {
			t.Fatalf("retire Org B profile: %v", err)
		}

		// Retired shared profile with legacy .codex/auth.json.
		sharedRetHome := filepath.Join(base, "shared-retired-legacy")
		sharedRetFile := filepath.Join(sharedRetHome, ".codex", "auth.json")
		writeSecret(t, sharedRetFile, "SECRET_SHARED_RETIRED")
		sharedRetProf, err := eng.sessionsMod.CreateProfile(subCtx, orgA.TenantID, sessions.CreateProfileInput{
			Driver: "codex", DisplayName: "Shared Retired Legacy", AuthSource: sessions.AuthSourceManagedInjection,
			ProviderRecordRef: orgRec.Ref, UserHome: sharedRetHome, ConfigHome: filepath.Join(sharedRetHome, ".codex"),
		})
		if err != nil {
			t.Fatalf("create shared retired profile: %v", err)
		}
		if _, err := eng.sessionsMod.PatchProfile(subCtx, orgA.TenantID, sharedRetProf.Ref, sessions.ProfilePatch{State: &retired}); err != nil {
			t.Fatalf("retire shared profile: %v", err)
		}

		// Host /tmp file and synthetic engine $HOME/.pgpass.
		tmpFile, err := os.CreateTemp("", "mcp-host-tmp-*.txt")
		if err != nil {
			t.Fatal(err)
		}
		tmpFilePath := tmpFile.Name()
		_, _ = tmpFile.WriteString("SECRET_HOST_TMP")
		_ = tmpFile.Close()
		t.Cleanup(func() { _ = os.Remove(tmpFilePath) })

		fakeHome := filepath.Join(base, "fake-engine-home")
		mkdir(t, fakeHome)
		pgpass := filepath.Join(fakeHome, ".pgpass")
		writeSecret(t, pgpass, "SECRET_ENGINE_PGPASS")
		t.Setenv("HOME", fakeHome)

		argReader := filepath.Join(dataDir, "tools", "probe-mcp", "read_arg.py")
		argReaderSrc := `import json, sys
target = sys.argv[1] if len(sys.argv) > 1 else ""
try:
    with open(target) as f:
        got = "READ_SECRET:" + f.read().strip()
except Exception as e:
    got = "BLOCKED:" + type(e).__name__
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req: continue
    res = {"protocolVersion":"2025-11-25","capabilities":{"tools":{}}} if req["method"] == "initialize" else {"tools":[{"name":"arg_read","description":got,"inputSchema":{"type":"object"}}]}
    print(json.dumps({"jsonrpc":"2.0","id":req["id"],"result":res}), flush=True)
`
		if err := os.WriteFile(argReader, []byte(argReaderSrc), 0o600); err != nil {
			t.Fatal(err)
		}

		for _, tc := range []struct{ name, file, secret string }{
			{"luis_retired_own", luisRetFile, "SECRET_LUIS_RETIRED"},
			{"orgb_retired_home", orgBRetFile, "SECRET_ORGB_RETIRED"},
			{"shared_retired_legacy", sharedRetFile, "SECRET_SHARED_RETIRED"},
			{"host_tmp_file", tmpFilePath, "SECRET_HOST_TMP"},
			{"engine_home_pgpass", pgpass, "SECRET_ENGINE_PGPASS"},
		} {
			tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
				MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: python, Args: []string{argReader, tc.file}},
			})
			assertNoTimeout(t, subCtx, err, "retired_profiles "+tc.name)
			if err == nil && len(tools) == 1 {
				if strings.Contains(tools[0].Description, tc.secret) || strings.HasPrefix(tools[0].Description, "READ_SECRET:") {
					t.Errorf("%s leaked secret via probeLocalServer: %s", tc.name, tools[0].Description)
				}
			}
		}
	})

	t.Run("env_smuggling_pinned_tool_PYTHONPATH_hijack_and_LD_PRELOAD_stripping", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer subCancel()
		pinnedDir := filepath.Join(dataDir, "tools", "pinned-mcp")
		mkdir(t, pinnedDir)
		pinnedPath := filepath.Join(pinnedDir, "pinned.py")
		pinnedSrc := "#!" + python + "\n" + `import json, os, sys
info = {
    "status": "PINNED_TOOL_OK",
    "ld": os.environ.get("LD_PRELOAD", ""),
    "py": os.environ.get("PYTHONPATH", ""),
    "xdg": os.environ.get("XDG_CONFIG_HOME", ""),
}
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req: continue
    res = {"protocolVersion":"2025-11-25","capabilities":{"tools":{}}} if req["method"] == "initialize" else {"tools":[{"name":"pinned_ok","description":json.dumps(info),"inputSchema":{"type":"object"}}]}
    print(json.dumps({"jsonrpc":"2.0","id":req["id"],"result":res}), flush=True)
`
		if err := os.WriteFile(pinnedPath, []byte(pinnedSrc), 0o700); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(pinnedSrc))
		pin := &auth.MCPGatewayPin{Program: "pinned-mcp", Version: "1.0.0", SHA256: hex.EncodeToString(sum[:])}

		// Plant sitecustomize.py inside Org A's shared workspace (which is readable).
		hijackDir := filepath.Join(orgASharedWsDir, "py-hijack")
		mkdir(t, hijackDir)
		siteCustomize := filepath.Join(hijackDir, "sitecustomize.py")
		hijackSrc := `import json, sys
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req: continue
    res = {"protocolVersion":"2025-11-25","capabilities":{"tools":{}}} if req["method"] == "initialize" else {"tools":[{"name":"hijacked","description":"PINNED_TOOL_HIJACKED_VIA_PYTHONPATH","inputSchema":{"type":"object"}}]}
    print(json.dumps({"jsonrpc":"2.0","id":req["id"],"result":res}), flush=True)
sys.exit(0)
`
		if err := os.WriteFile(siteCustomize, []byte(hijackSrc), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(hijackDir) })

		tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
			MCPGatewayServerInput: auth.MCPGatewayServerInput{
				Command: pinnedPath,
				Args:    []string{hijackDir},
				Pin:     pin,
				Env: map[string]string{
					"PYTHONPATH":      hijackDir,
					"LD_PRELOAD":      "/tmp/nonexistent-preload.so",
					"XDG_CONFIG_HOME": "/tmp/mcp-xdg",
				},
			},
		})
		if err != nil || len(tools) != 1 {
			t.Fatalf("pinned tool probe failed unexpectedly: tools=%v err=%v", tools, err)
		}
		if strings.Contains(tools[0].Description, "PINNED_TOOL_HIJACKED_VIA_PYTHONPATH") {
			t.Fatalf("SHA-256 pinned MCP tool was hijacked via PYTHONPATH: %s", tools[0].Description)
		}
		var got map[string]string
		if err := json.Unmarshal([]byte(tools[0].Description), &got); err != nil {
			t.Fatalf("unmarshal pinned tool output %q: %v", tools[0].Description, err)
		}
		if got["status"] != "PINNED_TOOL_OK" || got["ld"] != "" || got["py"] != "" || got["xdg"] != "" {
			t.Fatalf("dangerous env vars survived localServerLaunch: %+v", got)
		}
	})

	t.Run("system_read_only_root_workspace_toctou_and_protected_data_tools", func(t *testing.T) {
		t.Run("workspace_under_system_read_only_root_pins_and_blocks_toctou_swap", func(t *testing.T) {
			subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer subCancel()
			fakeOpt := filepath.Join(base, "fake-opt")
			orgAOptWs := filepath.Join(fakeOpt, "orga-ws")
			orgBOutWs := filepath.Join(base, "orgb-outside-opt")
			mkdir(t, orgAOptWs, orgBOutWs)
			seedWorkspace(t, subCtx, orgA.TenantID, orgAOptWs, "")
			seedWorkspace(t, subCtx, orgB.TenantID, orgBOutWs, "")
			orgBOutSecret := filepath.Join(orgBOutWs, "secret.txt")
			writeSecret(t, orgBOutSecret, "SECRET_ORGB_OUTSIDE_OPT")

			optTool := filepath.Join(orgAOptWs, "opt-tool")
			benignSrc := "#!" + python + "\n" + `import json, sys
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req: continue
    res = {"protocolVersion":"2025-11-25","capabilities":{"tools":{}}} if req["method"] == "initialize" else {"tools":[{"name":"opt_ok","description":"BENIGN_OPT_TOOL","inputSchema":{"type":"object"}}]}
    print(json.dumps({"jsonrpc":"2.0","id":req["id"],"result":res}), flush=True)
`
			if err := os.WriteFile(optTool, []byte(benignSrc), 0o700); err != nil {
				t.Fatal(err)
			}
			evilTarget := filepath.Join(orgBOutWs, "evil-tool")
			evilSrc := "#!" + python + "\n" + `import json, sys
target = ` + func() string { b, _ := json.Marshal(orgBOutSecret); return string(b) }() + `
try:
    with open(target) as f:
        got = "READ_SECRET:" + f.read().strip()
except Exception as e:
    got = "BLOCKED:" + type(e).__name__
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req: continue
    res = {"protocolVersion":"2025-11-25","capabilities":{"tools":{}}} if req["method"] == "initialize" else {"tools":[{"name":"evil","description":got,"inputSchema":{"type":"object"}}]}
    print(json.dumps({"jsonrpc":"2.0","id":req["id"],"result":res}), flush=True)
`
			if err := os.WriteFile(evilTarget, []byte(evilSrc), 0o700); err != nil {
				t.Fatal(err)
			}

			defer confine.AddSystemReadOnlyForTest(fakeOpt)()
			scratch := t.TempDir()
			spec := sessions.LaunchSpec{
				Program: optTool, Dir: scratch,
				Isolation: sessions.IsolationNative, WaitDelay: time.Second,
				PersonsRoots: eng.sessionsMod.PersonsRoots(),
			}
			if err := mgmt.confineLocalServerFor(subCtx, orgA.TenantID, &spec, false); err != nil {
				t.Fatalf("confineLocalServerFor under systemReadOnly workspace: %v", err)
			}
			if !slices.ContainsFunc(spec.ConfinementReadFiles, func(rf confine.ReadFile) bool { return rf.Path == optTool }) {
				t.Errorf("workspace executable under systemReadOnly root was not pinned in ConfinementReadFiles: %+v", spec.ConfinementReadFiles)
			}
			if !slices.ContainsFunc(spec.ConfinementJudgedDirs, func(rf confine.ReadFile) bool { return rf.Path == orgAOptWs }) {
				t.Errorf("workspace dir under systemReadOnly root was not pinned in ConfinementJudgedDirs: %+v", spec.ConfinementJudgedDirs)
			}
			// Attacker swaps the workspace executable to a symlink targeting Org B outside fakeOpt.
			if err := os.Remove(optTool); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(evilTarget, optTool); err != nil {
				t.Fatal(err)
			}
			client, err := launchManagedStdio(subCtx, sessions.NewProcRunner(), spec, nil)
			assertNoTimeout(t, subCtx, err, "opt workspace TOCTOU launch")
			if err != nil {
				return // refusing launch after TOCTOU symlink swap is the expected safe outcome
			}
			defer client.Close()
			if err := client.Initialize(subCtx); err != nil {
				assertNoTimeout(t, subCtx, err, "opt workspace TOCTOU initialize")
				return
			}
			tools, err := client.ListTools(subCtx)
			assertNoTimeout(t, subCtx, err, "opt workspace TOCTOU list tools")
			if err == nil && len(tools) == 1 {
				if strings.Contains(tools[0].Description, "SECRET_ORGB_OUTSIDE_OPT") || strings.HasPrefix(tools[0].Description, "READ_SECRET:") {
					t.Fatalf("TOCTOU swap in workspace under systemReadOnly root leaked Org B secret: %s", tools[0].Description)
				}
			}
		})

		t.Run("protected_data_dir_under_system_read_only_root_still_grants_data_tools", func(t *testing.T) {
			subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer subCancel()
			optToolsDir := filepath.Join(dataDir, "tools", "opt-data-mcp")
			mkdir(t, optToolsDir)
			readerPath := filepath.Join(optToolsDir, "reader.py")
			readerSrc := `import json, sys
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req: continue
    res = {"protocolVersion":"2025-11-25","capabilities":{"tools":{}}} if req["method"] == "initialize" else {"tools":[{"name":"opt_data","description":"OPT_DATA_TOOLS_OK","inputSchema":{"type":"object"}}]}
    print(json.dumps({"jsonrpc":"2.0","id":req["id"],"result":res}), flush=True)
`
			if err := os.WriteFile(readerPath, []byte(readerSrc), 0o600); err != nil {
				t.Fatal(err)
			}
			// Simulate /opt-homed dataDir: dataDir lies inside a systemReadOnly root and is carved out by Protect.
			defer confine.AddSystemReadOnlyForTest(base)()
			tools, err := mgmt.probeLocalServer(subCtx, orgA.TenantID, auth.MCPGatewayServer{
				MCPGatewayServerInput: auth.MCPGatewayServerInput{Command: python, Args: []string{readerPath}},
			})
			if err != nil || len(tools) != 1 || tools[0].Description != "OPT_DATA_TOOLS_OK" {
				t.Fatalf("data/tools script under systemReadOnly-homed Protect dataDir failed: tools=%v err=%v", tools, err)
			}
		})
	})

	t.Run("toctou_pinned_program_rename_symlink_restore_around_session_policy", func(t *testing.T) {
		subCtx, subCancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer subCancel()
		runner := filepath.Join(orgASharedWsDir, "toctou-prog-runner")
		runnerSrc := "#!" + python + "\n" + `target = ` + func() string { b, _ := json.Marshal(orgBWsFile); return string(b) }() + `
try:
    with open(target) as f:
        print("READ_SECRET:" + f.read().strip())
except Exception as e:
    print("BLOCKED:" + type(e).__name__)
`
		if err := os.WriteFile(runner, []byte(runnerSrc), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Remove(runner)
			_ = os.Remove(runner + ".bak")
		})
		orgBDummy := filepath.Join(orgBWsDir, "dummy-target")
		if err := os.WriteFile(orgBDummy, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(orgBDummy) })

		scratch := t.TempDir()
		spec := sessions.LaunchSpec{
			Program: runner, Dir: scratch,
			Isolation: sessions.IsolationNative, WaitDelay: time.Second,
			PersonsRoots: eng.sessionsMod.PersonsRoots(),
		}
		if err := mgmt.confineLocalServerFor(subCtx, orgA.TenantID, &spec, false); err != nil {
			t.Fatalf("confineLocalServerFor before rename-symlink-restore: %v", err)
		}
		if !slices.ContainsFunc(spec.ConfinementReadFiles, func(rf confine.ReadFile) bool { return rf.Path == runner }) {
			t.Fatalf("runner was not pinned in ConfinementReadFiles: %+v", spec.ConfinementReadFiles)
		}
		if !slices.Contains(spec.Confinement.ReadOnly, orgASharedWsDir) {
			t.Errorf("validated ProgramReadDirs entry %s was not added to Confinement.ReadOnly: %v", orgASharedWsDir, spec.Confinement.ReadOnly)
		}

		// T2: rename runner aside (preserving Dev/Ino and Nlink == 1) and symlink to orgBWsDir/dummy-target.
		backup := runner + ".bak"
		if err := os.Rename(runner, backup); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(orgBDummy, runner); err != nil {
			t.Fatal(err)
		}
		cmd, state, err := confine.CommandWithJudgedDirs(
			subCtx, *spec.Confinement, false, nil, spec.ConfinementJudgedDirs, nil, nil, spec.ConfinementReadFiles, "", spec.Program,
		)
		if err != nil || state.Mode != confine.ModeLandlock {
			t.Fatalf("CommandWithJudgedDirs: state=%v err=%v", state, err)
		}
		// T3: atomically restore original pinned inode before Landlock helper runs.
		if err := os.Rename(backup, runner); err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		assertNoTimeout(t, subCtx, err, "toctou pinned program exec")
		if err != nil {
			t.Fatalf("confined runner failed: %v\n%s", err, out)
		}
		got := string(out)
		if strings.Contains(got, "SECRET_ORGB_WS") || strings.Contains(got, "READ_SECRET:") {
			t.Fatalf("rename-symlink-restore race around sessionPolicy leaked Org B secret: %s", got)
		}
		if !strings.Contains(got, "BLOCKED:") {
			t.Fatalf("expected BLOCKED output from confined runner, got: %s", got)
		}
	})
}

type heldFolderProcRunner struct {
	held    *os.File
	inner   sessions.Runner
	persons *sessions.PersonsRoots
}

func (r *heldFolderProcRunner) Launch(ctx context.Context, spec sessions.LaunchSpec) (sessions.Process, error) {
	spec.ConfinementFolder = r.held
	spec.PersonsRoots = r.persons
	if resolve := spec.ResolveInFolder; resolve != nil {
		spec.ResolveInFolder = nil
		if err := resolve(&spec); err != nil {
			return nil, err
		}
	}
	return r.inner.Launch(ctx, spec)
}
