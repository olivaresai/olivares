// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The managed tools a person's terminal runs (journey 7 row J7.5). Each test starts a
// REAL shell under the folder's real confinement, with the server's data directory protected
// as the engine protects it, and installs every session tool of the catalog the way the
// server does: <data>/tools/<driver>/<release>/bin/<program>, whose launcher runs code from
// the release's lib/<program> (as Gemini CLI's does), with the install's receipt beside them.

// managedToolsFixture is a module whose data directory holds a managed release of every
// session tool in the catalog, resolved as the engine resolves them, and a person's
// terminal API context.
type managedToolsFixture struct {
	m        *Module
	tenant   model.TenantID
	folder   workspaceDTO
	data     string // resolved
	access   *fakeProfileAccess
	mc       api.ModuleContext
	programs map[string]string // driver key -> executable
	releases map[string]string // driver key -> release directory
}

// isolateHostPathFromSessionTools strips unmanaged session-tool executables from the test
// process's PATH so a CLI installed globally on a CI runner (for example under setup-node's
// toolcache bin) cannot masquerade as an engine-offered tool inside the terminal tests.
func isolateHostPathFromSessionTools(t *testing.T) {
	t.Helper()
	toolNames := map[string]bool{}
	for _, key := range driverfacts.SessionKeys() {
		if facts, ok := driverfacts.Lookup(key); ok && facts.Program != "" {
			toolNames[facts.Program] = true
		}
	}
	var clean []string
	var scrubRoot string
	for i, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		dirty := false
		for prog := range toolNames {
			if _, err := os.Lstat(filepath.Join(dir, prog)); err == nil {
				dirty = true
				break
			}
		}
		if !dirty {
			clean = append(clean, dir)
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		if scrubRoot == "" {
			scrubRoot, err = filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
		}
		mirror := filepath.Join(scrubRoot, strconv.Itoa(i))
		if err := os.MkdirAll(mirror, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if toolNames[e.Name()] {
				continue
			}
			if err := os.Symlink(filepath.Join(dir, e.Name()), filepath.Join(mirror, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
		clean = append(clean, mirror)
	}
	t.Setenv("PATH", strings.Join(clean, string(os.PathListSeparator)))
}

func newManagedToolsFixture(t *testing.T) *managedToolsFixture {
	t.Helper()
	isolateHostPathFromSessionTools(t)
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(data, "tools")
	f := &managedToolsFixture{data: data, programs: map[string]string{}, releases: map[string]string{}}
	for _, key := range driverfacts.SessionKeys() {
		facts, _ := driverfacts.Lookup(key)
		release := filepath.Join(root, key, "1.0.0-linux-x64")
		writeFixtureFile(t, filepath.Join(release, "lib", facts.Program, "main.js"), "TOOL-"+key+"-RAN\n", 0o644)
		writeFixtureFile(t, filepath.Join(release, "bin", facts.Program),
			"#!/bin/sh\nexec cat \"$(dirname \"$0\")/../lib/"+facts.Program+"/main.js\"\n", 0o755)
		writeFixtureFile(t, filepath.Join(release, "receipt.json"), "RECEIPT-"+key+"\n", 0o644)
		f.programs[key] = filepath.Join(release, "bin", facts.Program)
		f.releases[key] = release
	}
	resolve := func(driver string) string { return f.programs[driver] }
	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{data}, false),
		WithProgramResolver(resolve), WithManagedToolRoot(root))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	f.access = &fakeProfileAccess{}
	m.rt.ProfileAccess = f.access
	f.m, f.tenant = m, tenant
	f.folder = mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	f.mc = api.ModuleContext{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: model.ID("u1")}}
	return f
}

func writeFixtureFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// start opens the person's terminal in the fixture's folder as the start route does.
func (f *managedToolsFixture) start(t *testing.T) *terminal {
	t.Helper()
	return f.startIn(t, f.folder)
}

// startIn opens the person's terminal in folder as the start route does.
func (f *managedToolsFixture) startIn(t *testing.T, folder workspaceDTO) *terminal {
	t.Helper()
	ctx := context.Background()
	term, err := f.m.startTerminal(ctx, f.tenant, folder.WorkspaceRef, terminalWhoOf(f.mc), 24, 80,
		f.m.terminalTools(ctx, f.tenant, folder.WorkspaceRef, f.mc.Principal)...)
	if err != nil {
		t.Fatalf("start the terminal: %v", err)
	}
	t.Cleanup(func() { term.close("test") })
	return term
}

// J7.5: every managed tool the person may use is found by its own name in their terminal, is
// the release the server manages, and runs, its launcher reading its release's lib. A tool the
// person was not assigned is neither on the PATH nor readable.
func TestTerminalRunsEachManagedToolThePersonMayUseByName(t *testing.T) {
	f := newManagedToolsFixture(t)
	denied := "codex"
	f.access.deny("tool:" + denied)
	term := f.start(t)
	for i, key := range driverfacts.SessionKeys() {
		facts, _ := driverfacts.Lookup(key)
		tag := "tool" + strconv.Itoa(i)
		where := shellSays(t, term, tag+"where", "$(command -v "+facts.Program+" || echo none)")
		ran := shellSays(t, term, tag+"ran", "$("+facts.Program+" 2>/dev/null || echo failed)")
		if key == denied {
			if where != "none" || ran != "failed" {
				t.Errorf("%s, which the person may not use, is found at %q and ran %q in their terminal; want none and failed", facts.Name, where, ran)
			}
			if read := shellSays(t, term, tag+"read", "$(cat "+f.programs[key]+" >/dev/null 2>&1; echo $?)"); read == "0" {
				t.Errorf("%s, which the person may not use, is readable from their terminal", facts.Name)
			}
			continue
		}
		if where != f.programs[key] {
			t.Errorf("`command -v %s` in the person's terminal = %q, want the managed release %q", facts.Program, where, f.programs[key])
		}
		if want := "TOOL-" + key + "-RAN"; ran != want {
			t.Errorf("`%s` in the person's terminal printed %q, want %q", facts.Program, ran, want)
		}
	}
}

// The grant is the tools' bin and lib/<program> and nothing else: from the terminal, the
// server's data directory stays closed everywhere else, whether or not any tool is offered.
// This held before the managed tools were offered and must keep holding: it is the guard that the tools' grant did
// not widen further. It needs a host that confines (Landlock).
func TestTerminalReadsNothingElseUnderTheDataDirectory(t *testing.T) {
	f := newManagedToolsFixture(t)
	writeFixtureFile(t, filepath.Join(f.data, "tool-logins", f.tenant.String(), "codex", "auth.json"), "LOGIN\n", 0o600)
	writeFixtureFile(t, filepath.Join(f.data, "accounts", ".persons", f.tenant.String(), "u2", "home", "note"), "OTHER\n", 0o600)
	writeFixtureFile(t, filepath.Join(f.data, "tools", "claude", "notes.txt"), "TREE\n", 0o644)
	writeFixtureFile(t, filepath.Join(f.data, "secret.key"), "KEY\n", 0o600)
	// Beside the release a terminal offers: another release of the same tool, an install's
	// unfinished staging directory, and siblings of the release's lib/<program>.
	older := filepath.Join(f.data, "tools", "claude", "0.9.0-linux-x64")
	writeFixtureFile(t, filepath.Join(older, "bin", "claude"), "#!/bin/sh\necho OLDER\n", 0o755)
	writeFixtureFile(t, filepath.Join(older, "lib", "claude", "main.js"), "OLDER-LIB\n", 0o644)
	staging := filepath.Join(f.data, "tools", "claude", ".staging.1")
	writeFixtureFile(t, filepath.Join(staging, "bin", "claude"), "#!/bin/sh\necho STAGED\n", 0o755)
	writeFixtureFile(t, filepath.Join(f.releases["claude"], "libexec", "helper"), "SIBLING\n", 0o644)
	writeFixtureFile(t, filepath.Join(f.releases["claude"], "lib", "other", "main.js"), "OTHER-LIB\n", 0o644)
	term := f.start(t)
	if term.confinement.Mode != "landlock" {
		confine.RequireConfined(t, fmt.Errorf("the terminal started without Landlock: %s", term.confinement.Reason))
	}
	closed := map[string]string{
		"the server's tool logins":           filepath.Join(f.data, "tool-logins", f.tenant.String(), "codex", "auth.json"),
		"another person's home":              filepath.Join(f.data, "accounts", ".persons", f.tenant.String(), "u2", "home", "note"),
		"a file of the data directory":       filepath.Join(f.data, "secret.key"),
		"a file beside a tool's releases":    filepath.Join(f.data, "tools", "claude", "notes.txt"),
		"the receipt of a release it offers": filepath.Join(f.releases["claude"], "receipt.json"),
		"another release of the same tool":   filepath.Join(older, "bin", "claude"),
		"another release's lib":              filepath.Join(older, "lib", "claude", "main.js"),
		"an unfinished staging directory":    filepath.Join(staging, "bin", "claude"),
		"a sibling of the release's lib":     filepath.Join(f.releases["claude"], "libexec", "helper"),
		"another program's lib in a release": filepath.Join(f.releases["claude"], "lib", "other", "main.js"),
	}
	i := 0
	for what, path := range closed {
		i++
		if read := shellSays(t, term, "closed"+strconv.Itoa(i), "$(cat "+path+" 2>/dev/null; echo :$?)"); read != ":1" {
			t.Errorf("the person's terminal read %s (%s): %q, want a refusal (:1)", what, path, read)
		}
	}
	for j, dir := range []string{f.data, filepath.Join(f.data, "tools"), filepath.Join(f.data, "tools", "claude"), f.releases["claude"]} {
		if listed := shellSays(t, term, "list"+strconv.Itoa(j), "$(ls "+dir+" >/dev/null 2>&1; echo $?)"); listed == "0" {
			t.Errorf("the person's terminal listed %s", dir)
		}
	}
	if wrote := shellSays(t, term, "write", "$(echo x > "+filepath.Join(filepath.Dir(f.programs["claude"]), "planted")+" 2>/dev/null; echo $?)"); wrote == "0" {
		t.Error("the person's terminal wrote into a managed release's bin")
	}
}

// A tool typed in the terminal holds no key or token of the server's: its configuration home
// is the person's own private home, never a login the server keeps under its data directory,
// even when the engine's own environment names one.
func TestTerminalToolsUseThePersonsOwnHome(t *testing.T) {
	f := newManagedToolsFixture(t)
	logins := filepath.Join(f.data, "tool-logins", f.tenant.String())
	var named []string
	for _, facts := range driverfacts.All() {
		if facts.Session && facts.ConfigHomeEnv != "" {
			t.Setenv(facts.ConfigHomeEnv, filepath.Join(logins, facts.Key))
			named = append(named, facts.ConfigHomeEnv)
		}
	}
	t.Setenv(envWorkToken, "session-token-of-the-engine")
	term := f.start(t)
	home := filepath.Join(f.data, "accounts", ".persons", f.tenant.String(), "u1", "home")
	if got := shellSays(t, term, "home", "$HOME"); got != home {
		t.Fatalf("the terminal's HOME = %q, want the person's own home %q", got, home)
	}
	for i, name := range append(named, envWorkToken) {
		if got := shellSays(t, term, "env"+strconv.Itoa(i), "${"+name+"-unset}"); got != "unset" {
			t.Errorf("the terminal carries %s=%q; a tool there must use the person's own home", name, got)
		}
	}
}

// A program that is not a managed release of its own tool is never offered: the resolver's
// answer from the engine's PATH, an operator pin elsewhere, another tool's tree, a link that
// leads out of the release, a link from outside the root that leads into one, a release whose
// grant would be the whole release (one named node_modules), a release's root and a
// non-executable file.
func TestManagedReleaseIsOnlyAToolsOwnRelease(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "bin", "codex")
	writeFixtureFile(t, outside, "#!/bin/sh\n", 0o755)
	good := filepath.Join(root, "codex", "1.0.0-linux-x64", "bin", "codex")
	writeFixtureFile(t, good, "#!/bin/sh\n", 0o755)
	link := filepath.Join(root, "codex", "2.0.0-linux-x64", "bin", "codex")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	// A link outside the root that leads into a release: its own directory would be granted.
	into := filepath.Join(t.TempDir(), "bin", "codex")
	if err := os.MkdirAll(filepath.Dir(into), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(good, into); err != nil {
		t.Fatal(err)
	}
	// A release named node_modules: the package-tree grant would be the release itself.
	packaged := filepath.Join(root, "codex", "node_modules", "bin", "codex")
	writeFixtureFile(t, packaged, "#!/bin/sh\n", 0o755)
	flat := filepath.Join(root, "codex", "codex")
	writeFixtureFile(t, flat, "#!/bin/sh\n", 0o755)
	plain := filepath.Join(root, "codex", "3.0.0-linux-x64", "bin", "codex")
	writeFixtureFile(t, plain, "not a program\n", 0o644)
	for _, tc := range []struct {
		program, key string
		want         bool
	}{
		{good, "codex", true},
		{good, "opencode", false},
		{outside, "codex", false},
		{link, "codex", false},
		{into, "codex", false},
		{packaged, "codex", false},
		{flat, "codex", false},
		{plain, "codex", false},
		{"codex", "codex", false},
	} {
		if got := managedRelease(tc.program, root, tc.key); got != tc.want {
			t.Errorf("managedRelease(%s, %s) = %v, want %v", tc.program, tc.key, got, tc.want)
		}
	}
}

// TestTerminalOffersTheFoldersPinnedRelease: a person's terminal offers the release a
// session in that folder would run. Where the folder selects a version, `claude` typed in its
// terminal is that release, not the node's newest; a folder with no selection gets the
// organization's, or the newest when the organization has none; a folder that selects a
// release not installed here gets no `claude` at all, as a session there would not start.
func TestTerminalOffersTheFoldersPinnedRelease(t *testing.T) {
	f := newManagedToolsFixture(t)
	ctx := context.Background()
	pinned := filepath.Join(f.data, "tools", "claude", "0.9.0-linux-x64")
	writeFixtureFile(t, filepath.Join(pinned, "lib", "claude", "main.js"), "TOOL-claude-0.9.0-RAN\n", 0o644)
	writeFixtureFile(t, filepath.Join(pinned, "bin", "claude"),
		"#!/bin/sh\nexec cat \"$(dirname \"$0\")/../lib/claude/main.js\"\n", 0o755)
	f.m.rt.VersionProgramResolver = func(_ context.Context, driver, version string) (string, error) {
		if driver == "claude" && version == "0.9.0" {
			return filepath.Join(pinned, "bin", "claude"), nil
		}
		return "", nil
	}
	newest := mkWorkspace(t, f.m, f.tenant, CreateWorkspaceParams{})
	missing := mkWorkspace(t, f.m, f.tenant, CreateWorkspaceParams{})
	for _, pin := range []ToolVersionPin{
		{Driver: "claude", WorkspaceRef: f.folder.WorkspaceRef, Version: "0.9.0"},
		{Driver: "claude", WorkspaceRef: missing.WorkspaceRef, Version: "9.9.9"},
	} {
		if err := f.m.SetToolVersionPin(ctx, f.tenant, pin, "user:admin", "user"); err != nil {
			t.Fatalf("pin %+v: %v", pin, err)
		}
	}
	for _, tc := range []struct {
		name         string
		folder       workspaceDTO
		organization string // what the organization selects before the terminal starts
		where, ran   string
	}{
		{"the folder's pinned release", f.folder, "", filepath.Join(pinned, "bin", "claude"), "TOOL-claude-0.9.0-RAN"},
		{"the newest release where nothing is pinned", newest, "", f.programs["claude"], "TOOL-claude-RAN"},
		{"no release where the pinned one is not installed", missing, "", "none", "failed"},
		{"the organization's release where the folder has none", newest, "0.9.0", filepath.Join(pinned, "bin", "claude"), "TOOL-claude-0.9.0-RAN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			own := ToolVersionPin{Driver: "claude", Organization: true, Version: tc.organization}
			if err := f.m.SetToolVersionPin(ctx, f.tenant, own, "user:admin", "user"); err != nil {
				t.Fatal(err)
			}
			term := f.startIn(t, tc.folder)
			if where := shellSays(t, term, "where", "$(command -v claude || echo none)"); where != tc.where {
				t.Errorf("`command -v claude` = %q, want %q", where, tc.where)
			}
			if ran := shellSays(t, term, "ran", "$(claude 2>/dev/null || echo failed)"); ran != tc.ran {
				t.Errorf("`claude` printed %q, want %q", ran, tc.ran)
			}
		})
	}
}

// TestAToolWithdrawnWhileATerminalIsOpenIsJudgedAtItsStart: the tools a terminal offers
// are judged when it starts, as a session's launch judges its tool. A tool withdrawn from the
// person afterwards stays usable in the terminal already open, and the next terminal does not
// offer it.
func TestAToolWithdrawnWhileATerminalIsOpenIsJudgedAtItsStart(t *testing.T) {
	f := newManagedToolsFixture(t)
	open := f.start(t)
	f.access.deny("tool:codex")
	if ran := shellSays(t, open, "open", "$(codex 2>/dev/null || echo failed)"); ran != "TOOL-codex-RAN" {
		t.Errorf("`codex` in the terminal opened before the withdrawal printed %q, want it to run", ran)
	}
	next := f.start(t)
	if where := shellSays(t, next, "next", "$(command -v codex || echo none)"); where != "none" {
		t.Errorf("the next terminal offers the withdrawn tool at %q", where)
	}
}
