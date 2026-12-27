// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// terminal_tools.go: the official tools a person's terminal runs by name.
//
// A session runs its tool from the managed release this server installed under its data
// directory (<tools>/<driver>/<release>/bin/<program>), which no confined child reaches
// otherwise. A terminal is a session's confinement with a shell in the tool's place, so it
// offers the same releases: for each official tool the person may use (the assignment a
// session launch asks, callerMayUse), the release's bin directory goes first on the shell's
// PATH, and the shell may read and run exactly what a session of that tool may
// (confine.ProgramReadDirs: its bin and its lib/<program>). Nothing there is writable, and
// nothing else under the data directory is granted: not the release's receipt, not another
// tool's tree, not the tools' logins. A tool the person may not use is neither on the PATH
// nor readable.
//
// The terminal still holds no provider key and no session token: a tool started by hand runs
// on the person's own sign-in, kept in the shell's private HOME (terminalHome): their own
// home, or, in a terminal opened from a session, that session's terminal home, where they
// sign in apart. The tools' configuration-home variables (CODEX_HOME and the like) are not
// passed to the shell (sanitizedEnv), so no tool is pointed at a login the server keeps.

// WithManagedToolRoot names the directory where this server installs the official tools
// (<data>/tools). A person's terminal offers a tool only from there: its managed release,
// the version the server runs for a session, never a program found elsewhere on the
// engine's PATH (terminalTools).
func WithManagedToolRoot(root string) Option {
	return func(m *Module) {
		m.managedToolRoot = ""
		if filepath.IsAbs(root) {
			m.managedToolRoot = filepath.Clean(root)
		}
	}
}

// ManagedToolRoot is the directory a person's terminal offers the official tools from, or ""
// when none was named (WithManagedToolRoot).
func (m *Module) ManagedToolRoot() string { return m.managedToolRoot }

// terminalTools are the executables of the managed tools principal may use in the folder
// folderRef, in catalog order. A tool that is not installed here, whose program is not a
// managed release, or whose assignment cannot be read is left out.
//
// They are judged when the terminal starts, as a session's launch judges its tool: a tool
// withdrawn from the person later stays usable in a terminal already open, and the next
// terminal does not offer it. What ends the person's access (their removal, the folder
// rights) ends the terminal itself (terminalWatch, closePerson).
func (m *Module) terminalTools(ctx context.Context, tenant model.TenantID, folderRef string, principal auth.Principal) []string {
	root := m.managedToolRoot
	if root == "" {
		return nil
	}
	var programs []string
	for _, key := range driverfacts.SessionKeys() {
		program := m.terminalToolProgram(ctx, tenant, folderRef, key)
		if program == "" || !managedRelease(program, root, key) {
			continue
		}
		// A terminal runs the tool in the person's own home, on their own account of it: the
		// question is the tool's withdrawal (ownToolMayUse), not the organization login's assignment.
		if m.ownToolMayUse(ctx, tenant, principal, key) != nil {
			continue
		}
		programs = append(programs, program)
	}
	return programs
}

// terminalToolProgram is the executable a person's session of the tool key would run in the
// folder folderRef (resolveRunProgram, with no agent): the operator's pin, else the release that
// the folder's version selection names, or the organization's, else the installed program the
// resolver finds (driverProgram, without the bare-name fallback, which names no file). So
// `claude` typed in a terminal is the version a session beside it runs. A selection that cannot
// be read, or that names a release not installed here, offers no release of that tool rather
// than another one.
func (m *Module) terminalToolProgram(ctx context.Context, tenant model.TenantID, folderRef, key string) string {
	if p := m.explicitToolProgram(key); p != "" {
		return p
	}
	if m.rt.VersionProgramResolver != nil {
		version, err := m.ToolVersion(launchConfig(ctx), tenant, key, folderRef, "") // the organization's selection
		if err != nil {
			return ""
		}
		if version != "" {
			program, err := m.versionProgram(ctx, key, version)
			if err != nil {
				return ""
			}
			return program
		}
	}
	if m.rt.ProgramResolver != nil {
		return m.rt.ProgramResolver(key)
	}
	return ""
}

// managedRelease reports whether program is the executable of a release of the tool key under
// root (<root>/<key>/<release>/bin/<name>), a regular executable file, and whether every
// directory a confined child is granted to run it lies inside that release and is not the
// release itself, so the grant can reach nothing else under root.
func managedRelease(program, root, key string) bool {
	if !filepath.IsAbs(program) {
		return false
	}
	resolved := resolvedPath(program)
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	base := resolvedPath(root)
	rel, err := filepath.Rel(base, resolved)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 4 || parts[0] != key || parts[1] == ".." || parts[2] != "bin" {
		return false
	}
	release := filepath.Join(base, parts[0], parts[1])
	node := confine.PinnedNodeDir(resolved)
	for _, dir := range confine.ProgramReadDirs(program) {
		if node != "" && dir == node && filepath.Dir(node) == filepath.Join(base, confine.NodeFolder) {
			continue // the Node.js installed with an npm agent, beside the tools
		}
		if !pathWithin(dir, release) || resolvedPath(dir) == release {
			return false
		}
	}
	return true
}

// withTerminalTools puts each program's directory first on the shell's PATH, ahead of the
// engine's own, and grants the shell read and execute on what running it needs
// (confine.ProgramReadDirs), the grant a session of that tool gets. No program changes
// nothing: the shell keeps the engine's PATH and no further grant.
func withTerminalTools(spec *LaunchSpec, programs []string) {
	if len(programs) == 0 {
		return
	}
	var path []string
	for _, program := range programs {
		if bin := filepath.Dir(program); !slices.Contains(path, bin) {
			path = append(path, bin)
		}
		for _, dir := range confine.ProgramReadDirs(program) {
			spec.AllowRead(dir)
		}
	}
	if host := os.Getenv("PATH"); host != "" {
		path = append(path, host)
	}
	setLaunchEnv(spec, "PATH", strings.Join(path, string(os.PathListSeparator)))
}
