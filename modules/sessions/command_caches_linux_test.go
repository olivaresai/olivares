// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// commandCacheNames are the variables giveCommandCaches sets.
var commandCacheNames = []string{"npm_config_cache", "UV_CACHE_DIR", "UV_LINK_MODE", "GOPATH", "GOCACHE", "CARGO_HOME"}

// cacheSpec is a session's launch as childSpec makes it: for a person, with the HOME of the tool's
// account, confined to its folder and that home.
func cacheSpec(t *testing.T, env ...EnvVar) LaunchSpec {
	t.Helper()
	folder, home := t.TempDir(), t.TempDir()
	return LaunchSpec{
		Program: "/bin/sh", Dir: folder, Person: "acme\x00account:somebody",
		Env:         append([]EnvVar{{Name: envUserHome, Value: home}}, env...),
		Confinement: &confine.Policy{ReadWrite: []string{folder, home}},
	}
}

func cacheTempRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "tool-tmp")
	t.Cleanup(confine.UseChildTempRoot(root))
	return root
}

// Where SELinux confines the session, the policy keeps the commands a tool runs out of the home, and
// npm, uv, Go and Cargo stopped when they wrote their caches there. They have a folder of the person's
// for them, which the next session of the person finds again.
func TestCommandsHaveCachesTheyMayWriteWhereSELinuxConfines(t *testing.T) {
	selinuxEngineHost(t, "1", true, "system_u:system_r:olivares_t:s0")
	root := cacheTempRoot(t)
	spec := cacheSpec(t)
	launched := spec
	dir := giveCommandCaches(&spec)
	if filepath.Dir(dir) != root || !slices.Contains(spec.Confinement.ReadWrite, dir) {
		t.Fatalf("the caches' folder %q is not a folder of %s the child may write (%v)", dir, root, spec.Confinement.ReadWrite)
	}
	for _, name := range commandCacheNames {
		value := firstEnv(spec.Env, name)
		if name == "UV_LINK_MODE" {
			if value != "copy" {
				t.Errorf("UV_LINK_MODE = %q, want copy: a linked file keeps the cache's label in the project", value)
			}
			continue
		}
		if !liesIn(value, dir) {
			t.Errorf("%s = %q, want a path in %s", name, value, dir)
		}
	}
	if len(launched.Confinement.ReadWrite) != 2 || len(launched.Env) != 1 {
		t.Errorf("the caller's launch was changed: %v, %v", launched.Confinement.ReadWrite, launched.Env)
	}

	next, other := cacheSpec(t), cacheSpec(t)
	other.Person = "acme\x00account:somebody-else"
	if again := giveCommandCaches(&next); again != dir {
		t.Errorf("the person's next session has its caches in %q, want %q again", again, dir)
	}
	if theirs := giveCommandCaches(&other); theirs == "" || theirs == dir {
		t.Errorf("another person's session has its caches in %q, want a folder of its own", theirs)
	}
}

// A cache somebody named stays where they named it: in the launch, under npm's other spelling too, or
// in the engine's environment with the name in env_allow.
func TestACacheSomebodyNamedStaysTheirs(t *testing.T) {
	selinuxEngineHost(t, "1", true, "system_u:system_r:olivares_t:s0")
	cacheTempRoot(t)
	t.Setenv("CARGO_HOME", "/srv/cargo")
	t.Setenv("GOPATH", "/srv/go") // in the engine's environment, and not allowed to the child
	spec := cacheSpec(t, EnvVar{Name: "NPM_CONFIG_CACHE", Value: "/srv/npm"}, EnvVar{Name: "UV_CACHE_DIR", Value: "/srv/uv"})
	spec.EnvAllow = []string{"CARGO_HOME"}
	dir := giveCommandCaches(&spec)
	if dir == "" {
		t.Fatal("the session has no folder for the caches nobody named")
	}
	child := sanitizedEnv(spec.EnvAllow, spec.Env)
	for _, want := range []string{"NPM_CONFIG_CACHE=/srv/npm", "UV_CACHE_DIR=/srv/uv", "CARGO_HOME=/srv/cargo", "GOPATH=" + filepath.Join(dir, "go")} {
		if !slices.Contains(child, want) {
			t.Errorf("the child's environment lacks %s: %v", want, child)
		}
	}
	if envNamed(spec.Env, "npm_config_cache") {
		t.Error("npm has two caches named: npm_config_cache was set beside NPM_CONFIG_CACHE")
	}
}

// Everywhere else the caches in the home work, so nothing changes there.
func TestTheCachesStayInTheHomeWhereCommandsMayWriteIt(t *testing.T) {
	const engine = "system_u:system_r:olivares_t:s0"
	for _, c := range []struct {
		why, enforce, context string
		change                func(*LaunchSpec)
	}{
		{"the host has no SELinux", "", engine, nil},
		{"SELinux is permissive", "0", engine, nil},
		{"the engine is not confined", "1", "unconfined_u:unconfined_r:unconfined_t:s0", nil},
		{"a terminal writes its home", "1", engine, func(s *LaunchSpec) { s.ConfinementExecDomain = confine.TerminalDomain }},
		{"a child of the engine's own", "1", engine, func(s *LaunchSpec) { s.Person = "" }},
		{"a child with a new home", "1", engine, func(s *LaunchSpec) { s.Env = nil }},
	} {
		t.Run(c.why, func(t *testing.T) {
			selinuxEngineHost(t, c.enforce, true, c.context)
			root := cacheTempRoot(t)
			spec := cacheSpec(t)
			if c.change != nil {
				c.change(&spec)
			}
			dir := giveCommandCaches(&spec)
			for _, name := range commandCacheNames {
				if envNamed(spec.Env, name) {
					t.Errorf("%s was set to %q", name, firstEnv(spec.Env, name))
				}
			}
			if _, err := os.Stat(root); dir != "" || !os.IsNotExist(err) {
				t.Errorf("a folder for caches was made: %q (%v)", dir, err)
			}
		})
	}
}

// The confined program itself writes each cache, and what it wrote is there after it ended.
func TestAConfinedCommandWritesItsCaches(t *testing.T) {
	confine.RequireLandlock(t, 0)
	selinuxEngineHost(t, "1", true, "system_u:system_r:olivares_t:s0")
	cacheTempRoot(t)
	spec := cacheSpec(t)
	spec.Args = []string{"-ec", `for d in "$npm_config_cache" "$UV_CACHE_DIR" "$GOPATH" "$GOCACHE" "$CARGO_HOME"; do mkdir -p "$d"; echo x > "$d/kept"; done`}
	cmd, env, _, release, err := (&procRunner{}).command(t.Context(), &spec)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir, cmd.Env = spec.Dir, sanitizedEnv(spec.EnvAllow, env)
	out, err := cmd.CombinedOutput()
	release()
	if err != nil {
		t.Fatalf("the command could not write its caches: %v\n%s", err, out)
	}
	for _, name := range commandCacheNames {
		if name == "UV_LINK_MODE" {
			continue
		}
		kept := filepath.Join(firstEnv(env, name), "kept")
		if b, err := os.ReadFile(kept); err != nil || strings.TrimSpace(string(b)) != "x" {
			t.Errorf("%s: %s was not kept (%q, %v)", name, kept, b, err)
		}
	}
}
