// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	sessionegress "github.com/olivaresai/olivares/modules/sessions/egress"
)

func (m *mcpManagement) localEnvironment(ctx context.Context, tenant model.TenantID, row auth.MCPGatewayServer, use auth.SecretUse) ([]sessions.EnvVar, []string, error) {
	env := []sessions.EnvVar{}
	patterns := []string{}
	keys := []string{}
	for key := range row.Env {
		keys = append(keys, key)
	}
	for key := range row.EnvSecretRefs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := row.Env[key]
		if reference := row.EnvSecretRefs[key]; reference != "" {
			ref, ok := secret.ParseReference(reference)
			if !ok || m.secrets == nil || ref.Scheme != secret.SchemeStore || reference != "store:"+ref.Locator || !strings.HasPrefix(ref.Locator, "mcp/") {
				return nil, nil, auth.ErrSecretNotFound
			}
			raw, err := m.secrets.ResolveFor(ctx, tenant, ref.Locator, use)
			if err != nil {
				return nil, nil, auth.ErrSecretNotFound
			}
			value = string(raw)
			if len(value) < 8 || len(value) > 8192 || strings.ContainsRune(value, 0) {
				return nil, nil, auth.ErrMCPGatewayInvalid
			}
			patterns = append(patterns, value)
		}
		env = append(env, sessions.EnvVar{Name: key, Value: value})
	}
	return env, patterns, nil
}

func (m *mcpManagement) probeLocalServer(ctx context.Context, tenant model.TenantID, row auth.MCPGatewayServer) ([]mcpc.Tool, error) {
	env, patterns, err := m.localEnvironment(ctx, tenant, row, mcpSecretUse(row))
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "olivares-mcp-test-")
	if err != nil {
		return nil, auth.ErrMCPGatewayUnavailable
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	spec := sessions.LaunchSpec{Program: row.Command, Args: row.Args, Dir: dir, Isolation: sessions.IsolationNative, WaitDelay: time.Second, Env: env}
	if err := m.confineLocalServer(&spec, row.EgressHosts...); err != nil {
		return nil, newManagedStdioFailure("process_start", err, patterns)
	}
	if err := checkPinnedProgram(spec.Program, row.Pin); err != nil {
		return nil, newManagedStdioFailure("process_start", err, patterns)
	}
	if m.eng != nil && m.eng.sessionsMod != nil {
		policy, err := m.eng.sessionsMod.MCPProbePolicy(ctx, tenant, dir, filepath.Dir(spec.Program), row.Args)
		if err != nil {
			return nil, newManagedStdioFailure("process_start", err, patterns)
		}
		if policy != nil {
			// Registry discovery cannot reopen a protected or broad directory.
			readOnly := append([]string{}, spec.Confinement.ReadOnly...)
			for _, path := range policy.ReadOnly {
				if m.allowedMCPCodePath(&spec, path, true) {
					readOnly = append(readOnly, path)
				}
			}
			policy.ReadOnly = readOnly
			spec.Confinement = policy
		}
	}
	client, err := launchManagedStdio(ctx, sessions.NewProcRunner(), spec, patterns)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	if err := client.Initialize(ctx); err != nil {
		return nil, err
	}
	return client.ListTools(ctx)
}

// The agent's resolved launch grants the writable paths. Configured script and
// file arguments add exact read/execute grants, never their parent directory.
// Named code directories are read-only; the session folder is the only writer.
// Egress hosts replace the launch's network with exactly those HTTPS hosts, at
// public addresses only; with none, the command keeps the network of its launch.
func (m *mcpManagement) confineLocalServer(spec *sessions.LaunchSpec, egressHosts ...string) error {
	localServerLaunch(spec, egressHosts...)
	return m.resolveLocalServer(spec)
}

// localServerLaunch is the part of a local server's launch that names no file: that it must
// be confined, its network and its environment.
func localServerLaunch(spec *sessions.LaunchSpec, egressHosts ...string) {
	spec.ConfinementRequired = true
	if len(egressHosts) > 0 {
		spec.NetworkPolicy = &sessionegress.Policy{PublicOnly: true}
		for _, host := range egressHosts {
			spec.NetworkPolicy.Providers = append(spec.NetworkPolicy.Providers, "https://"+host)
		}
	}
	// Each MCP child gets its own HOME and TMPDIR from the confined runner.
	// Never reuse the agent's home or the user's project for package caches.
	env := make([]sessions.EnvVar, 0, len(spec.Env))
	for _, item := range spec.Env {
		switch item.Name {
		case "HOME", "TMPDIR", "TMP", "TEMP":
			continue
		}
		env = append(env, item)
	}
	spec.Env = env
}

// resolveLocalServer finds the server's command and the files its arguments name, and grants
// them. For a session's server it runs at the start, once the session's runner has judged the
// folder and holds it (LaunchSpec.ResolveInFolder): a name in the folder is followed from
// that handle (localServerPath), and what is found inside the folder gets no grant of its
// own, because the folder's grant, made through the same handle, already covers it. A grant
// by name would be resolved again when the confinement is built, and would then give the
// command whatever that name had come to lead to.
func (m *mcpManagement) resolveLocalServer(spec *sessions.LaunchSpec) error {
	resolved, inFolder, err := localServerCommand(spec)
	if err != nil {
		return newManagedStdioFailure("process_start", err, nil)
	}
	spec.Program = resolved
	if m.eng == nil || m.eng.sessionsMod == nil {
		return errMCPEgressUnconfined(spec)
	}
	rw := []string{spec.Dir}
	var ro []string
	if !inFolder {
		ro = []string{resolved}
	}
	spec.Confinement = m.eng.sessionsMod.ConfinementPolicy(rw, ro)
	if spec.Confinement == nil {
		return errMCPEgressUnconfined(spec)
	}
	// The server writes the folder too: it gets the same read-only Git hooks and configuration.
	spec.ConfinementMounts, spec.ConfinementMountsNote = m.eng.sessionsMod.GitMounts(spec.Dir)
	// The runner also reads the executable's install directory. Refuse a
	// command placed directly in a broad/protected directory before spawning.
	if !m.allowedMCPCodePath(spec, resolved, false) || !m.allowedMCPCodePath(spec, filepath.Dir(resolved), true) {
		return newManagedStdioFailure("process_start", &os.PathError{Op: "execute configured MCP command", Path: resolved, Err: os.ErrPermission}, nil)
	}
	for _, arg := range spec.Args {
		name := arg
		if strings.HasPrefix(name, "-") {
			var ok bool
			_, name, ok = strings.Cut(name, "=")
			if !ok {
				continue
			}
		}
		path, info, inFolder, err := localServerPath(spec, name)
		if err != nil || (!info.Mode().IsRegular() && !info.IsDir()) {
			continue // package names, flags and nonexistent files grant nothing
		}
		if inFolder {
			continue
		}
		if !m.allowedMCPCodePath(spec, path, info.IsDir()) {
			if info.IsDir() {
				continue
			}
			return newManagedStdioFailure("process_start", &os.PathError{Op: "read configured MCP argument", Path: path, Err: os.ErrPermission}, nil)
		}
		spec.Confinement.ReadOnly = append(spec.Confinement.ReadOnly, path)
	}
	return nil
}

// localServerCommand is the executable the server's command names, where it really is, and
// whether that is inside the held folder. A bare name is looked up in PATH; a path is
// followed as localServerPath follows it.
func localServerCommand(spec *sessions.LaunchSpec) (string, bool, error) {
	program := spec.Program
	if !filepath.IsAbs(program) && strings.ContainsRune(program, filepath.Separator) {
		program = filepath.Join(spec.Dir, program)
	}
	if spec.ConfinementFolder != nil && filepath.IsAbs(program) && mcpPathWithin(spec.Dir, program) {
		resolved, info, inFolder, err := localServerPath(spec, program)
		switch {
		case err != nil:
			return "", false, &exec.Error{Name: spec.Program, Err: err}
		case info.IsDir():
			return "", false, &exec.Error{Name: spec.Program, Err: syscall.EISDIR}
		case info.Mode().Perm()&0o111 == 0:
			return "", false, &exec.Error{Name: spec.Program, Err: fs.ErrPermission}
		}
		return resolved, inFolder, nil
	}
	resolved, err := exec.LookPath(program)
	if err != nil {
		return "", false, err
	}
	if resolved, err = filepath.Abs(resolved); err != nil {
		return "", false, err
	}
	if resolved, err = filepath.EvalSymlinks(resolved); err != nil {
		return "", false, err
	}
	return resolved, localServerInFolder(spec, resolved), nil
}

// localServerPath is where name, a command or a file argument of a local server, really is,
// its os.Stat, and whether that is inside the held folder. A relative name is one in the
// server's working directory. With the folder held (spec.ConfinementFolder, whose name is
// spec.Dir), a name in it is followed from the handle: it is found in the folder that was
// judged, whatever the folder's path leads to by now. A link may still lead out of the
// folder, and the answer is then where the link leads. Any other name is resolved as a path.
func localServerPath(spec *sessions.LaunchSpec, name string) (string, fs.FileInfo, bool, error) {
	abs := name
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(spec.Dir, name)
	}
	if folder := spec.ConfinementFolder; folder != nil && mcpPathWithin(spec.Dir, abs) {
		inside, err := filepath.Rel(spec.Dir, abs)
		if err != nil {
			return "", nil, false, err
		}
		path, info, err := confine.FindInFolder(folder, inside)
		if err != nil {
			return "", nil, false, err
		}
		return path, info, localServerInFolder(spec, path), nil
	}
	path, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", nil, false, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, false, err
	}
	return path, info, localServerInFolder(spec, path), nil
}

// localServerInFolder reports whether path, where a file really is, lies inside the held
// folder, so that the folder's own grant covers it. A launch that holds no folder has none
// to be inside.
func localServerInFolder(spec *sessions.LaunchSpec, path string) bool {
	return spec.ConfinementFolder != nil && localServerFolderHolds(spec, path)
}

// localServerFolderHolds reports whether path, where a file really is, lies in the server's
// working directory. The name of a held folder is compared as it is and never followed again:
// it was canonical when the folder was judged, and what it leads to later is not that folder.
func localServerFolderHolds(spec *sessions.LaunchSpec, path string) bool {
	if spec.ConfinementFolder != nil {
		return mcpPathWithin(spec.Dir, path)
	}
	return mcpPathContains(spec.Dir, path)
}

// pinDeclaredTool resolves a pinned local server to the verified install of its
// catalog declaration (olivares tool install --from): the release's executable
// becomes the command and its SHA-256 the pin. A pin naming another digest or
// command than that install, or a release that is not installed, is refused.
// The stored pin sent back unchanged (disable, assign) is kept as stored, so a
// server whose install changed can still be turned off or reassigned.
func (m *mcpManagement) pinDeclaredTool(ctx context.Context, tenant model.TenantID, id string, in *auth.MCPGatewayServerInput) error {
	pin := in.Pin
	if pin == nil {
		return nil
	}
	if id != "" {
		snapshot, err := m.store.Get(ctx, tenant)
		if err != nil {
			return err
		}
		for _, row := range snapshot.Servers {
			if row.ID == id && row.Pin != nil && *row.Pin == *pin && (in.Command == "" || in.Command == row.Command) {
				in.Command = row.Command
				return nil
			}
		}
	}
	if m.eng == nil || m.eng.dataDir == "" {
		return auth.ErrMCPGatewayUnavailable
	}
	inv, err := toolInstallEngine(ctx).List(ctx, filepath.Join(absOrSame(m.eng.dataDir), "tools"))
	if err != nil {
		return fmt.Errorf("%w: %w", auth.ErrMCPGatewayUnavailable, err)
	}
	for _, release := range inv.Installed {
		if release.Driver != "declared-"+pin.Program || release.Version != pin.Version {
			continue
		}
		if release.State != toolinstall.StateInstalled || release.SHA256 == "" {
			// The reason stays out of the answer: the installer builds it from its own errors,
			// which can name the server's data directory and the engine's uid. The state is a
			// fixed class; the reason reaches the log through the wrapper.
			refusal := auth.ClientErrorf(auth.ErrMCPGatewayInvalid, "%s %s is %s here; install it again with olivares tool install --from <url> --version %s", pin.Program, pin.Version, release.State, pin.Version)
			return fmt.Errorf("%w (%s)", refusal, release.Reason)
		}
		if pin.SHA256 != "" && pin.SHA256 != release.SHA256 || in.Command != "" && in.Command != release.Executable {
			return auth.ClientErrorf(auth.ErrMCPGatewayInvalid, "the pin differs from the installed %s %s", pin.Program, pin.Version)
		}
		in.Command, pin.SHA256 = release.Executable, release.SHA256
		return nil
	}
	return auth.ClientErrorf(auth.ErrMCPGatewayInvalid, "%s %s is not installed here; install it with olivares tool install --from <url> --version %s", pin.Program, pin.Version, pin.Version)
}

// checkPinnedProgram refuses a launch whose resolved executable is not the one
// the server was pinned to.
// ponytail: hashes the executable, then the runner opens it again; verify the opened file when the runner can exec by descriptor.
func checkPinnedProgram(program string, pin *auth.MCPGatewayPin) error {
	if pin == nil {
		return nil
	}
	f, err := os.Open(program)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != pin.SHA256 {
		return fmt.Errorf("the pinned %s %s executable changed since it was pinned; reinstall it or pin the server again", pin.Program, pin.Version)
	}
	return nil
}

// The network boundary runs inside the filesystem confinement helper. Without
// it an egress profile cannot hold, so the command does not start.
func errMCPEgressUnconfined(spec *sessions.LaunchSpec) error {
	if spec.NetworkPolicy == nil {
		return nil
	}
	return newManagedStdioFailure("process_start", errors.New("egress hosts need process confinement (Landlock) on the engine host"), nil)
}

func (m *mcpManagement) allowedMCPCodePath(spec *sessions.LaunchSpec, path string, directory bool) bool {
	if directory {
		home, _ := os.UserHomeDir()
		if resolved, err := filepath.EvalSymlinks(home); err == nil {
			home = resolved
		}
		if path == string(filepath.Separator) || (home != "" && mcpPathContains(path, home)) || (path != spec.Dir && mcpPathContains(path, spec.Dir)) {
			return false
		}
	}
	for _, protected := range spec.Confinement.Protect {
		if !mcpPathContains(protected, path) {
			continue
		}
		// No inherited account/config grants. Only the already scoped folder
		// and product-managed code below data/tools may cross the data carve-out.
		if m.eng.dataDir != "" && mcpPathContains(protected, m.eng.dataDir) &&
			(localServerFolderHolds(spec, path) || mcpPathContains(filepath.Join(m.eng.dataDir, "tools"), path)) {
			continue
		}
		return false
	}
	return true
}

func mcpPathContains(root, path string) bool {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	return mcpPathWithin(root, path)
}

// mcpPathWithin reports whether path is root or lies under it, comparing the names as given.
func mcpPathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
