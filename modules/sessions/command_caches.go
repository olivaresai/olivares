// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"log/slog"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// giveCommandCaches gives the commands of a person's session a folder for the caches of npm, uv, Go
// and Cargo where SELinux confines the session, and returns it, "" when it gave none. These keep
// their caches in the home, which holds the tool's sign-in: the policy lets the tool write there and
// not the commands it runs (olivares_cmd_t), so each of them stopped at its first write. The folder
// is the person's own and stays between sessions (confine.PersonCacheDir).
//
// Anywhere else the caches in the home work and stay where they are, as do those of a terminal,
// whose home its commands may write, and of a child that names no HOME, which gets a new one it may
// write. A variable the launch names or inherits wins, and so does one a command sets for itself.
// Nothing a command could read is hidden by CARGO_HOME or GOPATH: the policy keeps commands from
// reading the home's files too.
// ponytail: npm and uv put a variable before a project's own .npmrc, uv.toml or pyproject.toml, so a
// cache named there is not used here; read those files if somebody needs a cache kept in a project.
func giveCommandCaches(spec *LaunchSpec) string {
	if spec.Person == "" || spec.ConfinementExecDomain != "" || !envNamed(spec.Env, envUserHome) ||
		!selinuxEnforcing() || !selinuxEngineConfined() {
		return ""
	}
	dir, err := confine.PersonCacheDir(spec.Person)
	if err != nil {
		slog.Warn("sessions: no folder for the package caches of a session's commands; npm, uv, Go and Cargo stop there where SELinux keeps them out of the home", "err", err)
		return ""
	}
	policy := *spec.Confinement
	policy.ReadWrite = append(slices.Clone(policy.ReadWrite), dir)
	spec.Confinement = &policy
	given := sanitizedEnv(spec.EnvAllow, spec.Env)
	env := slices.Clone(spec.Env)
	for _, v := range []EnvVar{
		{Name: "npm_config_cache", Value: filepath.Join(dir, ".npm")},
		{Name: "UV_CACHE_DIR", Value: filepath.Join(dir, ".cache", "uv")},
		// uv links a package's files from its cache into the project. A linked file keeps the
		// cache's label, which a backup may not read; a copy gets the project's.
		{Name: "UV_LINK_MODE", Value: "copy"},
		{Name: "GOPATH", Value: filepath.Join(dir, "go")},
		{Name: "GOCACHE", Value: filepath.Join(dir, goBuildCacheDir)},
		{Name: "CARGO_HOME", Value: filepath.Join(dir, ".cargo")},
	} {
		if !slices.ContainsFunc(given, func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return strings.EqualFold(name, v.Name) // npm reads NPM_CONFIG_CACHE as well
		}) {
			env = append(env, v)
		}
	}
	spec.Env = env
	return dir
}
