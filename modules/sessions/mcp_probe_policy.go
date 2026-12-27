// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// MCPProbePolicy permits discovery in private scratch space. A filesystem
// server may inspect an argument directory only when it is inside an active
// shared folder registered by this tenant (excluding individual users' personal
// workspaces). Discovery cannot write that folder, reach another tenant's folder
// or bypass the node's protected paths.
func (m *Module) MCPProbePolicy(ctx context.Context, tenant model.TenantID, scratch, toolDir string, args []string) (*confine.Policy, error) {
	policy := m.ConfinementPolicy([]string{scratch}, []string{toolDir})
	if policy == nil {
		return nil, nil
	}
	paths := []string{}
	for _, arg := range args {
		if !filepath.IsAbs(arg) {
			continue
		}
		path, err := filepath.EvalSymlinks(arg)
		if err != nil {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 || m.Data == nil {
		return policy, nil
	}
	var rows []model.Record
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		query := model.Query{Limit: 200, Filters: []model.Filter{eq(colWsState, wsActive)}}
		for {
			page, next, err := repo.List(ctx, query)
			if err != nil {
				return err
			}
			for _, row := range page {
				// Personal workspaces owned by an individual user are never granted to a
				// tenant-wide MCP discovery probe.
				if row.String(colWsPersonalRoot) != "" {
					continue
				}
				id, err := model.ParseID(row.String(model.ColID))
				if err != nil {
					continue
				}
				resource, err := sc.Resources().Get(ctx, id)
				switch {
				case err == nil && resource.Owner != "":
					continue
				case err != nil && !errors.Is(err, store.ErrNotFound):
					return err
				}
				rows = append(rows, row)
			}
			if !next.HasMore {
				return nil
			}
			query.Cursor = next.Cursor
		}
	})
	if err != nil {
		return policy, err
	}
	// Judged once the registry's transaction is over: the check reads every organization's
	// folders (workspace_folder_overlap.go).
	for _, row := range rows {
		root := row.String(colWsRootPath)
		if root == "" {
			continue
		}
		if resolvedRoot, rerr := filepath.EvalSymlinks(root); rerr != nil || resolvedRoot != filepath.Clean(root) {
			continue
		}
		if m.folderUseRefusal(tenant, row, root) != nil {
			continue // a folder that holds the server's data or overlaps another's grants nothing
		}
		for _, path := range paths {
			rel, err := filepath.Rel(root, path)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				if m.serverDataTouched(tenant, path, false).touches() {
					continue
				}
				if !slices.Contains(policy.ReadOnly, path) {
					policy.ReadOnly = append(policy.ReadOnly, path)
				}
				if !slices.Contains(policy.Sealed, path) {
					policy.Sealed = append(policy.Sealed, path)
				}
			}
		}
	}
	return policy, err
}

// MCPPathCheck judges whether a local stdio MCP server running for one tenant
// may be granted read/execute access to a host path outside its session folder.
type MCPPathCheck struct {
	m               *Module
	tenant          model.TenantID
	dataDir         string
	toolsRoot       string
	homeDirs        []string
	trustedToolDirs []string
	roots           []string
	profiles        []ProviderProfile
	folders         []registeredFolder
	loadFailed      bool
}

// safeSystemMCPCodeRoots are read-only system executable and package trees
// outside the engine user's home, temporary directories, and server data.
var safeSystemMCPCodeRoots = []string{
	"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/opt", "/snap", "/nix",
}

// NewMCPPathCheck preloads the server's persons roots, provider profiles
// (active, disabled, and retired), and registered workspaces across all tenants
// so local stdio MCP launch checks can validate command and argument paths
// without repeating database queries.
func (m *Module) NewMCPPathCheck(_ context.Context, tenant model.TenantID, dataDir string) *MCPPathCheck {
	c := &MCPPathCheck{m: m, tenant: tenant, dataDir: dataDir} // as the engine takes it, spaces included
	if c.dataDir == "" && m != nil && m.rt != nil {
		c.dataDir = m.rt.credentialDataDir
	}
	if c.dataDir != "" && filepath.IsAbs(c.dataDir) {
		c.toolsRoot = filepath.Join(resolvedPath(c.dataDir), "tools")
	}
	addHome := func(h string) {
		if h == "" || !filepath.IsAbs(h) {
			return
		}
		for _, spelling := range serverDataSpellings(h) {
			if !slices.Contains(c.homeDirs, spelling) {
				c.homeDirs = append(c.homeDirs, spelling)
			}
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		addHome(h)
	}
	if u, err := user.Current(); err == nil {
		addHome(u.HomeDir)
	}
	var scratchRoots []string
	if m != nil {
		scratchRoots = append(scratchRoots, m.serverDataPaths().scratch...)
	}
	scratchRoots = append(scratchRoots, serverDataSpellings(sharedTemp)...)
	addTrustedToolDir := func(p string) {
		if p == "" || !filepath.IsAbs(p) {
			return
		}
		rp := resolvedPath(p)
		if rp == string(filepath.Separator) || confine.IsSystemReadOnly(rp) ||
			within("/etc", rp) || within("/proc", rp) || within("/sys", rp) ||
			confine.HomeSecretOverlap(rp) {
			return
		}
		if slices.ContainsFunc(c.homeDirs, func(h string) bool { return within(rp, h) }) {
			return
		}
		if slices.ContainsFunc(scratchRoots, func(sc string) bool { return within(rp, sc) }) {
			return
		}
		if fi, err := os.Stat(rp); err == nil && fi.Mode().Perm()&0o002 != 0 {
			return
		}
		if !slices.Contains(c.trustedToolDirs, rp) {
			c.trustedToolDirs = append(c.trustedToolDirs, rp)
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		rd := resolvedPath(dir)
		addTrustedToolDir(rd)
		if filepath.Base(rd) == "bin" {
			nodeMods := filepath.Join(filepath.Dir(rd), "lib", "node_modules")
			if fi, err := os.Stat(nodeMods); err == nil && fi.IsDir() {
				addTrustedToolDir(nodeMods)
			}
		}
	}
	addRoot := func(p string) {
		if p != "" && filepath.IsAbs(p) {
			clean := filepath.Clean(p)
			if !slices.Contains(c.roots, clean) {
				c.roots = append(c.roots, clean)
			}
		}
	}
	if m != nil {
		if m.persons != nil {
			for _, p := range m.persons.paths() {
				addRoot(p)
			}
		}
		for _, pr := range m.peoplesRoots() {
			addRoot(pr.path)
			for _, k := range pr.keepers {
				addRoot(k.home)
			}
		}
	}
	if procRoots := processPersonsRoots.Load(); procRoots != nil && (m == nil || procRoots != m.persons) {
		for _, p := range procRoots.paths() {
			addRoot(p)
		}
	}
	if m != nil && m.Data != nil {
		profiles, err := m.storedProfilesOnEnvAll(tenant, "")
		if err != nil {
			m.warnf("sessions: cannot read provider profiles to validate local MCP paths; failing closed", "err", redactErr(err))
			c.loadFailed = true
			return c
		}
		c.profiles = profiles
		folders, err := m.registeredFolders(tenant, true)
		if err != nil {
			m.warnf("sessions: cannot read registered folders to validate local MCP paths; failing closed", "err", redactErr(err))
			c.loadFailed = true
			return c
		}
		c.folders = folders
	}
	return c
}

// InActiveSharedWorkspace reports whether path lies inside an active shared
// workspace registered by this check's tenant (canonical root, not personal,
// not disabled).
func (c *MCPPathCheck) InActiveSharedWorkspace(path string) bool {
	if c == nil || c.loadFailed || c.tenant.IsZero() || path == "" || !filepath.IsAbs(path) {
		return false
	}
	clean := filepath.Clean(path)
	resolved, err := plannedAccountRoot(clean)
	if err != nil {
		return false
	}
	return c.inActiveSharedWorkspace(clean, resolved)
}

func (c *MCPPathCheck) inActiveSharedWorkspace(clean, resolved string) bool {
	if c.tenant.IsZero() {
		return false
	}
	for _, f := range c.folders {
		if f.tenant != c.tenant || f.owner != "" || f.personal || f.state == wsDisabled {
			continue
		}
		fRoot, rerr := filepath.EvalSymlinks(f.root)
		if rerr != nil || fRoot != filepath.Clean(f.root) {
			continue
		}
		if within(fRoot, clean) && within(fRoot, resolved) {
			return true
		}
	}
	return false
}

// Allowed reports whether path (a file when directory is false, a directory when
// true) may be granted read/execute access to a local stdio MCP server. It
// refuses engine home files and secrets, host scratch/temp files, external
// folderHome orphans, protected server data (outside dataDir/tools),
// PersonsRoots, provider profile homes (active, disabled, and retired), foreign
// organizations' folders, individual users' personal folders, and (when a store
// is present) arbitrary host files outside data/tools, active shared tenant
// workspaces, and safe system executable roots.
func (c *MCPPathCheck) Allowed(path string, directory bool) bool {
	if c == nil || c.m == nil || c.loadFailed {
		return false
	}
	if path == "" || !filepath.IsAbs(path) || strings.ContainsRune(path, '\x00') {
		return false
	}
	clean := filepath.Clean(path)
	resolved, err := plannedAccountRoot(clean)
	if err != nil {
		return false
	}
	candidates := []string{clean}
	if resolved != clean {
		candidates = append(candidates, resolved)
	}
	for _, cand := range candidates {
		if directory && cand == string(filepath.Separator) {
			return false
		}
		if confine.HomeSecretOverlap(cand) {
			return false
		}
	}
	inDataTools := c.toolsRoot != "" && within(c.toolsRoot, resolved) &&
		(within(c.toolsRoot, clean) || (c.dataDir != "" && within(filepath.Join(filepath.Clean(c.dataDir), "tools"), clean)))
	inActiveShared := c.inActiveSharedWorkspace(clean, resolved)
	inTrustedHostTool := slices.ContainsFunc(c.trustedToolDirs, func(td string) bool {
		return within(td, clean) && within(td, resolved)
	})
	for _, cand := range candidates {
		for _, r := range c.roots {
			if pathsOverlap(cand, r) {
				return false
			}
		}
	}
	v := c.m.serverDataPaths()
	var dataSpellings []string
	if c.dataDir != "" {
		dataSpellings = serverDataSpellings(c.dataDir)
	}
	scratchDirs := append(slices.Clone(v.scratch), serverDataSpellings(sharedTemp)...)
	for _, cand := range candidates {
		for _, h := range c.homeDirs {
			if directory && within(cand, h) {
				return false
			}
			if !inDataTools && !inActiveShared && !inTrustedHostTool && pathsOverlap(cand, h) {
				return false
			}
		}
		for _, h := range v.homes {
			if pathsOverlap(cand, h) {
				return false
			}
		}
		for _, pf := range v.personalFiles {
			if pathsOverlap(cand, pf) {
				return false
			}
		}
		for _, sc := range scratchDirs {
			if within(cand, sc) {
				return false
			}
			if !inDataTools && !inActiveShared && !inTrustedHostTool && pathsOverlap(cand, sc) {
				return false
			}
		}
		for _, fh := range v.folderHome {
			if within(cand, fh) {
				return false
			}
			if !inActiveShared && !inDataTools && pathsOverlap(cand, fh) {
				return false
			}
		}
		if !inDataTools {
			if c.m.serverDataTouched(c.tenant, cand, false).touches() {
				return false
			}
			inFolderHome := slices.ContainsFunc(v.folderHome, func(fh string) bool { return within(fh, cand) && cand != fh })
			for _, p := range v.protected {
				if inActiveShared && inFolderHome && slices.Contains(dataSpellings, p) {
					continue
				}
				if pathsOverlap(cand, p) {
					return false
				}
			}
		} else {
			for _, p := range v.protected {
				if !slices.Contains(dataSpellings, p) && pathsOverlap(cand, p) {
					return false
				}
			}
		}
	}
	for _, other := range c.profiles {
		for _, hp := range []string{other.UserHome, other.ConfigHome} {
			if hp == "" || !filepath.IsAbs(hp) {
				continue
			}
			if hp == other.UserHome && isEngineUserHome(hp) {
				continue
			}
			for _, cand := range candidates {
				if pathsOverlap(cand, hp) {
					return false
				}
			}
		}
	}
	for _, f := range c.folders {
		fRoot := resolvedPath(f.root)
		if c.tenant.IsZero() || f.tenant != c.tenant || f.owner != "" || f.personal || f.state == wsDisabled {
			for _, cand := range candidates {
				if pathsOverlap(cand, fRoot) {
					return false
				}
			}
			continue
		}
		for _, cand := range candidates {
			if directory && within(cand, fRoot) && resolvedPath(cand) != fRoot {
				return false
			}
		}
	}
	if c.m.Data != nil && !inDataTools && !inActiveShared && !inTrustedHostTool {
		inSafeSystem := false
		for _, sysRoot := range safeSystemMCPCodeRoots {
			if within(sysRoot, resolved) && (within(sysRoot, clean) || within(resolvedPath(sysRoot), resolved)) {
				inSafeSystem = true
				break
			}
		}
		if !inSafeSystem {
			return false
		}
	}
	return true
}

// AllowedDirectoryArg reports whether a directory argument outside the session
// folder may be granted read-only to a local stdio MCP server. Beyond Allowed,
// when a workspace store is present, directory arguments must lie under the
// server's data/tools tree or an active shared workspace registered by this
// tenant (matching MCPProbePolicy and never opening arbitrary host directories).
func (c *MCPPathCheck) AllowedDirectoryArg(path string) bool {
	if !c.Allowed(path, true) {
		return false
	}
	if c.m.Data == nil {
		return true
	}
	resolved, err := plannedAccountRoot(filepath.Clean(path))
	if err != nil {
		return false
	}
	if c.toolsRoot != "" && within(c.toolsRoot, resolved) {
		return true
	}
	if c.tenant.IsZero() {
		return false
	}
	for _, f := range c.folders {
		if f.tenant != c.tenant || f.owner != "" || f.personal || f.state == wsDisabled {
			continue
		}
		fRoot, rerr := filepath.EvalSymlinks(f.root)
		if rerr != nil || fRoot != filepath.Clean(f.root) {
			continue
		}
		if within(fRoot, resolved) {
			return true
		}
	}
	return false
}
