// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

func TestMCPProbePolicyReadsOnlyNamedRegisteredTenantFolders(t *testing.T) {
	protected, own, foreign, scratch, tool := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	m := New(WithConfinement([]string{protected}, false))
	h := newHarness(t, m)
	admin := h.adminLogin()
	a, b := h.createOrg(admin, "mcp-own"), h.createOrg(admin, "mcp-other")
	for tenant, root := range map[string]string{a.String(): own, b.String(): foreign} {
		response := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root, "dlp_mode": "off"}, map[string]string{"X-Olivares-Tenant": tenant})
		if response.code != 201 {
			t.Fatalf("register folder: %d %s", response.code, response.raw)
		}
	}
	link := filepath.Join(own, "foreign-link")
	if err := os.Symlink(foreign, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	policy, err := m.MCPProbePolicy(t.Context(), a, scratch, tool, []string{own, foreign, link})
	if err != nil {
		t.Fatal(err)
	}
	if policy == nil || len(policy.ReadWrite) != 1 || policy.ReadWrite[0] != scratch || len(policy.Protect) != 1 || policy.Protect[0] != protected {
		t.Fatal("probe lost private scratch or protected-path policy")
	}
	if len(policy.ReadOnly) != 2 || policy.ReadOnly[0] != tool || policy.ReadOnly[1] != own {
		t.Fatalf("probe escaped named tenant folder: %v", policy.ReadOnly)
	}
}

func TestMCPProbePolicyExcludesPersonalWorkspaces(t *testing.T) {
	protected, sharedDir, personalDir, scratch, tool := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	m := New(WithConfinement([]string{protected}, false))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "mcp-personal-exclude")
	if _, err := m.createWorkspace(t.Context(), tenant, CreateWorkspaceParams{
		RootPath: sharedDir, Actor: "user:admin", ActorKind: "user",
	}); err != nil {
		t.Fatalf("register shared workspace: %v", err)
	}
	if _, err := m.createWorkspace(t.Context(), tenant, CreateWorkspaceParams{
		RootPath: personalDir, Owner: "user:person-1", Actor: "user:person-1", ActorKind: "user",
	}); err != nil {
		t.Fatalf("register personal workspace: %v", err)
	}
	policy, err := m.MCPProbePolicy(t.Context(), tenant, scratch, tool, []string{sharedDir, personalDir})
	if err != nil {
		t.Fatal(err)
	}
	if policy == nil {
		t.Fatal("expected confinement policy")
	}
	if !slices.Contains(policy.ReadOnly, sharedDir) {
		t.Fatalf("shared workspace %s was not granted: %v", sharedDir, policy.ReadOnly)
	}
	if slices.Contains(policy.ReadOnly, personalDir) {
		t.Fatalf("personal workspace %s was granted to tenant-wide MCP probe: %v", personalDir, policy.ReadOnly)
	}
	unregisteredDir := t.TempDir()
	dataDir := t.TempDir()
	toolsDir := filepath.Join(dataDir, "tools", "mcp-helper")
	if err := os.MkdirAll(toolsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	check := m.NewMCPPathCheck(t.Context(), tenant, dataDir)
	if !check.AllowedDirectoryArg(sharedDir) {
		t.Fatalf("expected active shared workspace %s to be allowed as MCP directory arg", sharedDir)
	}
	if !check.AllowedDirectoryArg(toolsDir) {
		t.Fatalf("expected data/tools dir %s to be allowed as MCP directory arg", toolsDir)
	}
	if check.AllowedDirectoryArg(personalDir) {
		t.Fatalf("personal workspace %s must not be allowed as MCP directory arg", personalDir)
	}
	if check.AllowedDirectoryArg(unregisteredDir) {
		t.Fatalf("unregistered host directory %s must not be allowed as MCP directory arg", unregisteredDir)
	}
}

func TestMCPProbePolicyPathCheckAndPathToolsRefuseRetiredProfilesScratchHomeAndFolderHome(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(base, "data")
	folderHome := filepath.Join(base, "external-folder-home")
	fakeHome := filepath.Join(base, "engine-home")
	for _, d := range []string{
		filepath.Join(dataDir, "tools", "legit-mcp"),
		filepath.Join(dataDir, ProfileHomesDirName),
		filepath.Join(folderHome, "orphan"),
		filepath.Join(folderHome, "orga-shared"),
		fakeHome,
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", fakeHome)

	m := New(
		WithConfinement([]string{dataDir}, false),
		WithCredentialDataDir(dataDir),
		WithFolderHome(folderHome),
	)
	m.UseExecutionEnvironmentRef("env-mcp-wall")
	m.UseProfileHomesRoot(filepath.Join(dataDir, ProfileHomesDirName))
	h := newHarness(t, m)
	admin := h.adminLogin()
	orgA := h.createOrg(admin, "mcp-wall-orga")
	orgB := h.createOrg(admin, "mcp-wall-orgb")
	m.rt.ApprovalRecoveryTenants = func(_ context.Context) ([]model.TenantID, error) {
		return []model.TenantID{orgA, orgB}, nil
	}
	m.RegisteredFolderTenants = func(_ context.Context) ([]model.TenantID, error) {
		return []model.TenantID{orgA, orgB}, nil
	}

	// Register an active shared workspace for Org A inside external folderHome.
	orgAShared := filepath.Join(folderHome, "orga-shared")
	orgASharedFile := filepath.Join(orgAShared, "readme.txt")
	if err := os.WriteFile(orgASharedFile, []byte("orga-ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.createWorkspace(t.Context(), orgA, CreateWorkspaceParams{
		RootPath: orgAShared, Actor: "user:admin", ActorKind: "user",
	}); err != nil {
		t.Fatalf("create Org A shared workspace: %v", err)
	}

	// Retired profiles across Org A (own-key & shared) and Org B (provider_account_home).
	luisRetiredHome := filepath.Join(base, "luis-retired-own")
	luisRetiredBin := filepath.Join(luisRetiredHome, "bin")
	luisRetiredAuth := filepath.Join(luisRetiredHome, ".codex", "auth.json")
	orgBRetiredHome := filepath.Join(base, "orgb-retired-home")
	orgBRetiredAuth := filepath.Join(orgBRetiredHome, ".claude", "credentials.json")
	sharedRetiredHome := filepath.Join(base, "shared-retired-home")
	sharedRetiredAuth := filepath.Join(sharedRetiredHome, ".codex", "auth.json")
	for _, f := range []string{luisRetiredAuth, orgBRetiredAuth, sharedRetiredAuth} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("retired-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(luisRetiredBin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(luisRetiredBin, "retired-tool"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	retired := ProfileRetired
	createAndRetire := func(tenant model.TenantID, driver, userHome, cfgHome string) {
		t.Helper()
		prof, err := m.CreateProfile(t.Context(), tenant, CreateProfileInput{
			Driver: driver, DisplayName: "Retired " + filepath.Base(userHome),
			AuthSource: AuthSourceAccountHome, UserHome: userHome, ConfigHome: cfgHome,
		})
		if err != nil {
			t.Fatalf("create profile %s: %v", userHome, err)
		}
		if _, err := m.PatchProfile(t.Context(), tenant, prof.Ref, ProfilePatch{State: &retired}); err != nil {
			t.Fatalf("retire profile %s: %v", prof.Ref, err)
		}
	}
	createAndRetire(orgA, "codex", luisRetiredHome, filepath.Join(luisRetiredHome, ".codex"))
	createAndRetire(orgB, "claude", orgBRetiredHome, filepath.Join(orgBRetiredHome, ".claude"))
	createAndRetire(orgA, "codex", sharedRetiredHome, filepath.Join(sharedRetiredHome, ".codex"))

	// External folderHome orphan, /tmp host file, engine $HOME dotfiles, and legitimate data/tools file.
	orphanFile := filepath.Join(folderHome, "orphan", "secret.txt")
	if err := os.WriteFile(orphanFile, []byte("orphan-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	tmpProbe, err := os.CreateTemp("", "mcp-tmp-probe-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	tmpProbePath := tmpProbe.Name()
	_, _ = tmpProbe.WriteString("host-tmp-secret")
	_ = tmpProbe.Close()
	t.Cleanup(func() { _ = os.Remove(tmpProbePath) })

	pgpass := filepath.Join(fakeHome, ".pgpass")
	bashHist := filepath.Join(fakeHome, ".bash_history")
	for _, f := range []string{pgpass, bashHist} {
		if err := os.WriteFile(f, []byte("home-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dataToolsFile := filepath.Join(dataDir, "tools", "legit-mcp", "server.py")
	if err := os.WriteFile(dataToolsFile, []byte("print('ok')\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	check := m.NewMCPPathCheck(t.Context(), orgA, dataDir)
	for _, tc := range []struct {
		name string
		path string
		dir  bool
	}{
		{"retired_luis_own_file", luisRetiredAuth, false},
		{"retired_luis_own_dir", luisRetiredHome, true},
		{"retired_orgb_file", orgBRetiredAuth, false},
		{"retired_orgb_dir", orgBRetiredHome, true},
		{"retired_shared_file", sharedRetiredAuth, false},
		{"retired_shared_dir", sharedRetiredHome, true},
		{"external_folderHome_orphan_file", orphanFile, false},
		{"external_folderHome_root", folderHome, true},
		{"host_tmp_file", tmpProbePath, false},
		{"engine_home_pgpass", pgpass, false},
		{"engine_home_bash_history", bashHist, false},
	} {
		if check.Allowed(tc.path, tc.dir) {
			t.Errorf("MCPPathCheck.Allowed(%s: %q, dir=%v) = true, want false", tc.name, tc.path, tc.dir)
		}
	}

	// Positive controls must remain allowed.
	if !check.Allowed(dataToolsFile, false) {
		t.Errorf("MCPPathCheck.Allowed(data/tools file %q) = false, want true", dataToolsFile)
	}
	if !check.Allowed(orgASharedFile, false) {
		t.Errorf("MCPPathCheck.Allowed(active Org A shared ws file %q) = false, want true", orgASharedFile)
	}
	if !check.AllowedDirectoryArg(orgAShared) {
		t.Errorf("MCPPathCheck.AllowedDirectoryArg(active Org A shared ws %q) = false, want true", orgAShared)
	}

	// Host PATH containing $HOME itself must still refuse $HOME/.pgpass, while a
	// non-secret toolchain bin dir under $HOME (e.g. ~/.nvm/.../bin) on host PATH
	// is allowed for MCP executables without opening $HOME dotfiles.
	nvmBin := filepath.Join(fakeHome, ".nvm", "versions", "node", "v22", "bin")
	nvmNpx := filepath.Join(nvmBin, "npx")
	if err := os.MkdirAll(nvmBin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nvmNpx, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeHome+string(os.PathListSeparator)+nvmBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	checkWithPath := m.NewMCPPathCheck(t.Context(), orgA, dataDir)
	if checkWithPath.Allowed(pgpass, false) {
		t.Errorf("MCPPathCheck.Allowed($HOME/.pgpass) = true when $HOME is on PATH, want false")
	}
	if !checkWithPath.Allowed(nvmNpx, false) {
		t.Errorf("MCPPathCheck.Allowed(trusted host PATH toolchain %q) = false, want true", nvmNpx)
	}

	// PathToolsFor with toolPathExclusions must refuse retired profile bins.
	exclusions, exErr := m.toolPathExclusions()
	if exErr != nil {
		t.Fatalf("toolPathExclusions: %v", exErr)
	}
	tools := confine.PathToolsFor(luisRetiredBin, func(string) string { return "" }, confine.Policy{Protect: []string{dataDir}}, nil, exclusions...)
	for _, d := range tools.Dirs {
		if d.Path == luisRetiredBin || strings.HasPrefix(d.Path, luisRetiredHome) {
			t.Errorf("PathToolsFor granted retired profile bin %q", d.Path)
		}
	}

	// homeGrantAllowedUnderProtect must fail closed on nil/invalid ProfileID under profile-homes.
	otherProfHome := filepath.Join(dataDir, ProfileHomesDirName, "ppf_other")
	if err := os.MkdirAll(otherProfHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if m.homeGrantAllowedUnderProtect(nil, otherProfHome) {
		t.Errorf("homeGrantAllowedUnderProtect(nil, %q) = true, want false", otherProfHome)
	}
	if m.homeGrantAllowedUnderProtect(&ProviderHomeSnapshot{ProfileID: "not-a-valid-ref"}, otherProfHome) {
		t.Errorf("homeGrantAllowedUnderProtect(invalid ref, %q) = true, want false", otherProfHome)
	}

	// CreateProfile 422 refusal on a symlink pointing at an existing profile home must not echo the symlink target.
	activeOtherHome := filepath.Join(base, "orgb-active-secret-target")
	if err := os.MkdirAll(filepath.Join(activeOtherHome, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateProfile(t.Context(), orgB, CreateProfileInput{
		Driver: "claude", DisplayName: "Org B Active", AuthSource: AuthSourceAccountHome,
		UserHome: activeOtherHome, ConfigHome: filepath.Join(activeOtherHome, ".claude"),
	}); err != nil {
		t.Fatalf("create Org B active profile: %v", err)
	}
	symLink := filepath.Join(base, "caller-symlink-probe")
	if err := os.Symlink(activeOtherHome, symLink); err != nil {
		t.Fatal(err)
	}
	cleanCfg := filepath.Join(base, "caller-clean-cfg")
	if err := os.MkdirAll(cleanCfg, 0o700); err != nil {
		t.Fatal(err)
	}
	_, cerr := m.CreateProfile(t.Context(), orgA, CreateProfileInput{
		Driver: "claude", DisplayName: "Symlink Probe", AuthSource: AuthSourceAccountHome,
		UserHome: symLink, ConfigHome: cleanCfg,
	})
	if cerr == nil {
		t.Fatalf("CreateProfile accepted symlink to Org B active home")
	}
	var re *runErr
	if !strings.Contains(cerr.Error(), symLink) || strings.Contains(cerr.Error(), "orgb-active-secret-target") {
		t.Errorf("CreateProfile 422 echoed canonicalized symlink target or hid caller path: %v", cerr)
	}
	_ = re
	_ = http.StatusUnprocessableEntity

	// launchGrants must not follow a swapped symlink on ConfinementReadFiles or ConfinementJudgedDirs.
	swapDir := filepath.Join(base, "lg-swap-dir")
	swapFile := filepath.Join(base, "lg-swap-file")
	if err := os.Symlink(activeOtherHome, swapDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(activeOtherHome, ".claude"), swapFile); err != nil {
		t.Fatal(err)
	}
	grants := launchGrants(LaunchSpec{
		Dir:                   orgAShared,
		ConfinementJudgedDirs: []confine.ReadFile{{Path: swapDir}},
		ConfinementReadFiles:  []confine.ReadFile{{Path: swapFile}},
	}, confine.Policy{ReadOnly: []string{swapDir}})
	for _, g := range grants {
		if strings.Contains(g, "orgb-active-secret-target") {
			t.Errorf("launchGrants followed swapped judged symlink into %q: %v", g, grants)
		}
	}

	// forbiddenToolPaths must propagate toolExclusions DB read errors so callers fail closed.
	errRoots := &PersonsRoots{toolExclusions: func() ([]string, error) { return nil, os.ErrPermission }}
	if _, err := forbiddenToolPaths(LaunchSpec{PersonsRoots: errRoots}); err == nil {
		t.Errorf("forbiddenToolPaths ignored toolExclusions error")
	}
}
