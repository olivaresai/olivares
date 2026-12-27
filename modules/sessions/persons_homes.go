// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// persons_homes.go keeps a profile's home, and a folder, from reaching where this server keeps
// other people's homes (persons_cover.go covers them in every child; this keeps them from being
// granted to one).
//
// A session runs in its profile's homes (sessionConfinement grants them), so a home that lies
// inside a root of people's homes, that holds one, or that lies inside or holds the home the
// product made for another profile, would give one person's session another person's home. Such
// a home is refused when the profile is saved, and again at every launch, because a profile
// stored by 1.0.0 or 1.0.1 may already name one (peoplesHomesOverlap). The HOME of a shared
// profile (one nobody owns, on a key) is the administrator's: sessions on it run each in a
// directory of their own under it, and no other profile's home may be, hold or lie inside it.
//
// A HOME for a shared profile is where every person's home on it is kept, so on a server of
// several people it is not named inside a folder the server gives to sessions, nor does it hold
// one, and a folder is not registered over it (refuseHomeInFolders, peoplesHomesTouchedFor): a
// program given that folder could move those homes aside, where no cover is. A HOME stored like
// that by an earlier release keeps its sessions; the programs given the folder are refused
// (errGrantAboveRoots), and olivares doctor names the profile (SharedHomesInFolders). Retiring
// the profile ends it: its people's homes move out of the HOME, into the accounts root's persons
// folder at the same place, and its HOME is no root any more (retirePersonsHomes).

// homeOverlap is how a home a profile names touches where this server keeps other people's
// homes: the field and path, and what it touches, as a clause after the path.
type homeOverlap struct {
	field, home, clause string
}

// errProfileIndexUnread answers a save/adopt check that could not read the stored provider
// profiles across tenants, failing closed rather than accepting a potentially overlapping home.
var errProfileIndexUnread = &runErr{http.StatusServiceUnavailable, "The provider profiles could not be read to check this home, so it was not saved now. Try again in a moment."}

// allProfileTenants returns every tenant whose provider profiles bear on home overlap on this
// node, always including tenant when non-zero.
func (m *Module) allProfileTenants(ctx context.Context, tenant model.TenantID) ([]model.TenantID, error) {
	var tenants []model.TenantID
	add := func(t model.TenantID) {
		if !t.IsZero() && !slices.Contains(tenants, t) {
			tenants = append(tenants, t)
		}
	}
	add(tenant)
	if m.rt != nil && m.rt.ApprovalRecoveryTenants != nil {
		named, err := m.rt.ApprovalRecoveryTenants(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range named {
			add(t)
		}
	}
	if m.Dependencies != nil && m.RegisteredFolderTenants != nil {
		named, err := m.RegisteredFolderTenants(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range named {
			add(t)
		}
	}
	return tenants, nil
}

// storedProfilesOnEnv reads every non-retired provider profile on env (defaulting to this node's
// local execution environment) across all served tenants, using the engine's own authority so a
// caller's confined request context never hides another person's or organization's profiles.
func (m *Module) storedProfilesOnEnv(tenant model.TenantID, env string) ([]ProviderProfile, error) {
	return m.storedProfilesOnEnvWithRetired(tenant, env, false)
}

// storedProfilesOnEnvAll reads every provider profile on env (active, disabled, and retired)
// across all served tenants so MCP path checks and PATH tool exclusions keep retired profile
// homes excluded while credentials or transcripts remain on disk.
func (m *Module) storedProfilesOnEnvAll(tenant model.TenantID, env string) ([]ProviderProfile, error) {
	return m.storedProfilesOnEnvWithRetired(tenant, env, true)
}

func (m *Module) storedProfilesOnEnvWithRetired(tenant model.TenantID, env string, includeRetired bool) ([]ProviderProfile, error) {
	if m.Data == nil {
		return nil, nil
	}
	if env == "" {
		env = m.rt.environmentRef
	}
	if env == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), folderIndexReadTimeout)
	defer cancel()
	tenants, err := m.allProfileTenants(ctx, tenant)
	if err != nil {
		return nil, err
	}
	var out []ProviderProfile
	for _, t := range tenants {
		q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env)}, Limit: accountNamePageSize}
		for {
			var recs []model.Record
			var page model.Page
			if err := m.Data.View(ctx, t, func(sc store.Scope) error {
				repo, err := sc.Ext(providerProfileKind)
				if err != nil {
					return err
				}
				recs, page, err = repo.List(ctx, q)
				return err
			}); err != nil {
				return nil, err
			}
			for _, rec := range recs {
				p := profileFromRecord(rec)
				if includeRetired || p.State != ProfileRetired {
					out = append(out, p)
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			if page.Cursor == q.Cursor {
				return nil, errors.New("provider profile listing cursor did not advance")
			}
			q.Cursor = page.Cursor
		}
	}
	return out, nil
}

// isForeignPeoplesRoot reports whether r is a shared-profile persons root kept solely by
// organization(s) other than tenant, so its path must never be disclosed to tenant.
func isForeignPeoplesRoot(r peoplesRoot, tenant model.TenantID) bool {
	if len(r.keepers) == 0 {
		return false
	}
	for _, k := range r.keepers {
		if k.tenant == tenant {
			return false
		}
	}
	return true
}

// profileOwnProductPath reports whether path is an engine-managed home directory that belongs
// solely to prof inside the server's data directory:
//   - under accountsRoot for an engine-managed account (HomeMode == AccountHomeManaged),
//   - under prof's own <profile-homes>/<prof.Ref>, or
//   - under prof's own <tool-logins>/<tenant>/<driver> (excluding personal own-key profiles,
//     which never own an organization's tool login).
func (m *Module) profileOwnProductPath(prof ProviderProfile, path string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	p := resolvedPath(path)
	if prof.HomeMode == AccountHomeManaged && m.accountsRoot != "" {
		if root, err := plannedAccountRoot(m.accountsRoot); err == nil && p != root && pathWithin(p, root) {
			return true
		}
	}
	if m.profileHomesRoot != "" && validProfileRef(prof.Ref) {
		own := resolvedPath(filepath.Join(m.profileHomesRoot, prof.Ref))
		if pathWithin(p, own) {
			return true
		}
	}
	if prof.OwnerRef == "" || prof.AuthSource == AuthSourceAccountHome {
		if toolHome, _, ok := ToolLoginHome(m.toolLoginsRoot, prof.Tenant, prof.Driver); ok {
			if pathWithin(p, resolvedPath(toolHome)) {
				return true
			}
		}
	}
	return false
}

// profileCheckHomes returns the non-product home paths of prof that must be checked against
// people's homes, server data and registered folders.
func (m *Module) profileCheckHomes(prof ProviderProfile) []struct{ field, path string } {
	shared := prof.OwnerRef == "" && m.personsFolderOf(prof) != ""
	candidates := []struct{ field, path string }{{"user_home", prof.UserHome}, {"config_home", prof.ConfigHome}}
	if !shared && isEngineUserHome(prof.UserHome) {
		candidates = candidates[1:] // the engine user's own HOME is never given whole (sessionConfinement)
	}
	var out []struct{ field, path string }
	for _, h := range candidates {
		if h.path == "" || !filepath.IsAbs(h.path) || m.profileOwnProductPath(prof, h.path) {
			continue
		}
		out = append(out, h)
	}
	return out
}

// peoplesHomesOverlap is the first home of prof that a session on it would be given and that
// lies inside, or holds, a root of people's homes, the home the product made for another
// profile, the HOME of a shared profile, or another person's or organization's named profile
// home on the same execution environment; nil when there is none. Each path is judged on its own:
// paths the product made for prof are exempt, while any non-product home is checked.
func (m *Module) peoplesHomesOverlap(prof ProviderProfile) *homeOverlap {
	if len(m.profileCheckHomes(prof)) == 0 {
		return nil
	}
	others, err := m.storedProfilesOnEnv(prof.Tenant, prof.EnvironmentRef)
	if err != nil {
		m.warnf("sessions: cannot read provider profiles to check home overlap; failing closed", "err", redactErr(err))
		field, home := "user_home", prof.UserHome
		if home == "" {
			field, home = "config_home", prof.ConfigHome
		}
		return &homeOverlap{field, home, "could not be checked against other provider profiles on this server"}
	}
	return m.peoplesHomesOverlapWith(prof, others)
}

// peoplesHomesOverlapWith is peoplesHomesOverlap using a preloaded slice of stored profiles on
// the same execution environment (used inside transactions and offline doctor checks).
func (m *Module) peoplesHomesOverlapWith(prof ProviderProfile, others []ProviderProfile) *homeOverlap {
	homes := m.profileCheckHomes(prof)
	if len(homes) == 0 {
		return nil
	}
	own := m.personsFolderOf(prof)
	shared := prof.OwnerRef == "" && own != ""
	roots := m.peoplesRoots()
	for _, h := range homes {
		home := resolvedPath(h.path)
		for _, root := range roots {
			if root.depth == homeEntryDepth {
				continue // a homes folder: below
			}
			switch {
			case pathWithin(home, root.path):
				if isForeignPeoplesRoot(root, prof.Tenant) {
					return &homeOverlap{h.field, h.path, "lies inside where another organization's shared provider profile keeps each person's own home, so a session on this profile would run in another person's home"}
				}
				return &homeOverlap{h.field, h.path, fmt.Sprintf("lies inside %s, where this server keeps each person's own home on a shared provider profile, so a session on this profile would run in another person's home", root.path)}
			case !shared && pathWithin(root.path, home):
				if isForeignPeoplesRoot(root, prof.Tenant) {
					return &homeOverlap{h.field, h.path, "holds where another organization's shared provider profile keeps each person's own home, so a session on this profile would reach other people's homes"}
				}
				return &homeOverlap{h.field, h.path, fmt.Sprintf("holds %s, where this server keeps each person's own home on a shared provider profile, so a session on this profile would reach other people's homes", root.path)}
			}
		}
		for _, f := range m.homesFoldersOf(prof) {
			switch {
			case pathWithin(home, f.path) && (f.own == "" || !pathWithin(home, f.own)):
				return &homeOverlap{h.field, h.path, fmt.Sprintf("lies inside %s, where this server keeps %s, so a session on this profile would run in %s", f.path, f.keeps, f.another)}
			case !shared && pathWithin(f.path, home):
				return &homeOverlap{h.field, h.path, fmt.Sprintf("holds %s, where this server keeps %s, so a session on this profile would reach %s", f.path, f.keeps, f.others)}
			}
		}
		if shared {
			continue
		}
		for _, root := range roots {
			for _, k := range root.keepers {
				if k.tenant == prof.Tenant && k.ref == prof.Ref {
					continue
				}
				if pathsOverlap(home, k.home) {
					if k.tenant != prof.Tenant {
						return &homeOverlap{h.field, h.path, "is, holds or lies inside a HOME another organization named for a shared provider profile, under which each person's own home on it is kept"}
					}
					return &homeOverlap{h.field, h.path, fmt.Sprintf("is, holds or lies inside %s, the HOME an administrator named for a shared provider profile, under which each person's own home on it is kept", k.home)}
				}
			}
		}
	}
	// Check overlap with every other non-retired profile's named homes on the same execution
	// environment owned by another person or organization, across drivers and tenants, without
	// disclosing another person's or organization's path.
	for _, other := range others {
		if other.State == ProfileRetired {
			continue
		}
		if other.Tenant == prof.Tenant && other.Ref == prof.Ref {
			continue
		}
		if prof.EnvironmentRef != "" && other.EnvironmentRef != "" && other.EnvironmentRef != prof.EnvironmentRef {
			continue
		}
		if other.Tenant == prof.Tenant && other.OwnerRef == prof.OwnerRef {
			continue
		}
		otherHomes := m.profileCheckHomes(other)
		if len(otherHomes) == 0 {
			continue
		}
		for _, h := range homes {
			home := resolvedPath(h.path)
			for _, oh := range otherHomes {
				if !pathsOverlap(home, resolvedPath(oh.path)) {
					continue
				}
				switch {
				case other.Tenant != prof.Tenant:
					return &homeOverlap{h.field, h.path, "is, holds or lies inside a home named for another organization's provider profile"}
				case other.OwnerRef != "":
					return &homeOverlap{h.field, h.path, "is, holds or lies inside a home named for another person's provider profile"}
				default:
					return &homeOverlap{h.field, h.path, "is, holds or lies inside a home named for an organization provider profile"}
				}
			}
		}
	}
	return nil
}

// profileHomeServerDataOverlap reports whether any non-product user_home or config_home of prof
// touches the server's protected data (confineProtect, engine data directory, run/backups/
// mask-unproven, login home roots, engine temp dir, folderHome root, or personalFilesRoot).
// Product-managed homes and the tenant's own tool-login directory are excluded by profileCheckHomes.
func (m *Module) profileHomeServerDataOverlap(prof ProviderProfile) *homeOverlap {
	homes := m.profileCheckHomes(prof)
	if len(homes) == 0 {
		return nil
	}
	v := m.serverDataPaths()
	for _, h := range homes {
		home := resolvedPath(h.path)
		if t := m.serverDataTouched(prof.Tenant, home, false); t.touches() {
			return &homeOverlap{h.field, h.path, t.clause(h.path)}
		}
		if fsName, isKernel, kerr := pathKernelVirtualFSWithTimeout(context.Background(), home); isKernel {
			return &homeOverlap{h.field, h.path, (folderTouch{fsName, touchIs, touchKernelFS}).clause(h.path)}
		} else if errors.Is(kerr, errRootNotResponding) {
			m.warnf("sessions: provider-profile home filesystem type not checked (folder not responding)",
				"field", h.field, "path", home)
		} else if kerr != nil && !errors.Is(kerr, fs.ErrNotExist) && !errors.Is(kerr, fs.ErrPermission) && !errors.Is(kerr, context.Canceled) && !errors.Is(kerr, context.DeadlineExceeded) {
			m.warnUndecidedFSOnce(home, "sessions: could not verify provider-profile home filesystem type; allowing use",
				"field", h.field, "path", home, "err", redactErr(kerr))
		}
		// serverDataTouched admits workspace paths strictly inside folderHome, but a provider
		// profile home must never lie inside a protected engine data directory either.
		for _, p := range v.protected {
			if within(p, home) {
				return &homeOverlap{h.field, h.path, fmt.Sprintf("lies inside %s, where this server keeps its own data", p)}
			}
		}
		for _, pf := range v.personalFiles {
			if within(pf, home) {
				return &homeOverlap{h.field, h.path, "lies inside where this server keeps personal folders"}
			}
			if within(home, pf) {
				return &homeOverlap{h.field, h.path, "holds where this server keeps personal folders"}
			}
		}
	}
	return nil
}

// nestedNamedHome is how the HOME prof would be named with strictly nests inside or holds another
// shared profile's named HOME, or touches another organization's shared HOME; nil when it touches
// none, shares the exact same HOME within the same organization, or prof is no shared profile
// with a named HOME. Each launcher's home lies in its own HOME's persons folder, so one HOME
// strictly inside another puts people's homes outside the outer HOME's persons folder; a profile
// saved so is refused. One an earlier release stored keeps working under the stricter cover
// (personsCover) and olivares doctor names it.
func (m *Module) nestedNamedHome(prof ProviderProfile) *homeOverlap {
	if m.namedPersonsRoot(prof) == "" || !filepath.IsAbs(prof.UserHome) {
		return nil
	}
	home := resolvedPath(prof.UserHome)
	for _, root := range m.peoplesRoots() {
		for _, k := range root.keepers {
			if k.tenant == prof.Tenant && k.ref == prof.Ref || k.home == "" {
				continue
			}
			other := resolvedPath(k.home)
			if !pathsOverlap(home, other) {
				continue
			}
			if k.tenant == prof.Tenant && home == other {
				continue
			}
			if k.tenant != prof.Tenant {
				how := "lies inside"
				if pathWithin(other, home) {
					how = "holds"
				}
				if home == other {
					how = "is"
				}
				return &homeOverlap{"user_home", prof.UserHome, fmt.Sprintf("%s the HOME another organization named for a shared provider profile; organizations cannot share a named HOME", how)}
			}
			named := fmt.Sprintf("%s, the HOME named for the shared provider profile %q", k.home, k.name)
			how := "lies inside"
			if pathWithin(other, home) {
				how = "holds"
			}
			return &homeOverlap{"user_home", prof.UserHome, fmt.Sprintf("%s %s; each person's own home on a shared provider profile is kept under its HOME, so one HOME in another would keep people's homes outside the other HOME's persons folder", how, named)}
		}
	}
	return nil
}

// errHomeOverPeoplesHomes is the refusal to save a profile whose home o is: what is wrong, and
// what to name instead.
func errHomeOverPeoplesHomes(o *homeOverlap) error {
	return &runErr{http.StatusUnprocessableEntity, fmt.Sprintf(
		"%s %s %s. Name a directory of your own that holds no other person's home and lies in none", o.field, o.home, o.clause)}
}

// errStoredHomeOverPeoplesHomes is the refusal to launch on a stored profile whose home o is.
func errStoredHomeOverPeoplesHomes(o *homeOverlap) error {
	return &runErr{http.StatusConflict, fmt.Sprintf(
		"this provider profile's %s %s %s, so the session was not started. An administrator retires the profile and, if it is still needed, adds it again with a home of its own that holds no other person's home and lies in none",
		o.field, o.home, o.clause)}
}

// peoplesRoot is one root of people's homes as the home rules read it.
type peoplesRoot struct {
	path    string
	depth   int
	keepers []rootKeeper
}

// homesFolderRule is one homes folder as the home rules read it: its path, the one entry in it
// that is the profile's own ("" when none is), and what it keeps, for a refusal.
type homesFolderRule struct {
	path, own              string
	keeps, another, others string
}

// homesFoldersOf are this engine's homes folders as they bear on prof's homes: in the own-key
// profile homes only prof's own home is its own; in the tools' logins only its organization's;
// in the sessions' private HOMEs, none. Any other homes folder the registry names keeps one
// home per entry, none of them a profile's.
func (m *Module) homesFoldersOf(prof ProviderProfile) []homesFolderRule {
	var out []homesFolderRule
	seen := map[string]bool{}
	add := func(root, own, keeps, another, others string) {
		if root == "" || !filepath.IsAbs(root) {
			return
		}
		root = resolvedPath(root)
		if seen[root] {
			return
		}
		seen[root] = true
		if own != "" {
			own = filepath.Join(root, own)
		}
		out = append(out, homesFolderRule{root, own, keeps, another, others})
	}
	own := ""
	if validProfileRef(prof.Ref) {
		own = prof.Ref
	}
	add(m.profileHomesRoot, own, "each provider profile's own home", "another profile's home", "other profiles' homes")
	toolOwn := ""
	if prof.OwnerRef == "" || prof.AuthSource == AuthSourceAccountHome {
		if toolHome, _, ok := ToolLoginHome(m.toolLoginsRoot, prof.Tenant, prof.Driver); ok {
			if rel, err := filepath.Rel(filepath.Clean(m.toolLoginsRoot), toolHome); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				toolOwn = rel
			}
		}
	}
	add(m.toolLoginsRoot, toolOwn, "each organization's own logins of the tools", "another organization's login", "other organizations' logins")
	add(m.rt.sessionSkillHomesRoot, "", "each session's private HOME", "another session's HOME", "other sessions' HOMEs")
	for _, root := range m.peoplesRoots() {
		if root.depth == homeEntryDepth {
			add(root.path, "", "one person's home in each of its directories", "another person's home", "other people's homes")
		}
	}
	return out
}

// peoplesRoots are the roots of people's homes this engine keeps, the accounts root's persons
// folder among them even before it is made.
func (m *Module) peoplesRoots() []peoplesRoot {
	var out []peoplesRoot
	if m.persons != nil {
		m.persons.mu.Lock()
		for _, e := range m.persons.roots {
			if e.home {
				continue // a named HOME: its persons folder is the root these rules read, with the same keepers
			}
			out = append(out, peoplesRoot{path: e.path, depth: e.depth, keepers: slices.Clone(e.keepers)})
		}
		m.persons.mu.Unlock()
	}
	if root := m.personsRoot(); root != "" && !slices.ContainsFunc(out, func(p peoplesRoot) bool { return p.path == root }) {
		out = append(out, peoplesRoot{path: root, depth: personsEntryDepth})
	}
	if root := m.gitTrustRoot(); root != "" && !slices.ContainsFunc(out, func(p peoplesRoot) bool { return p.path == root }) {
		out = append(out, peoplesRoot{path: root, depth: personsEntryDepth})
	}
	return out
}

// refuseHomeInFolders refuses to name a non-product user_home or config_home that overlaps a
// registered folder not solely owned by (tenant, prof.OwnerRef), or, for a shared key-backed
// profile on a server of several people, any folder this server gives to sessions. Foreign
// organizations', other people's, and restricted shared folder paths are never disclosed.
func (m *Module) refuseHomeInFolders(ctx context.Context, tenant model.TenantID, prof ProviderProfile) error {
	if prof.Tenant.IsZero() {
		prof.Tenant = tenant
	}
	if len(m.profileCheckHomes(prof)) == 0 {
		return nil
	}
	folders, err := m.registeredFolders(prof.Tenant, true)
	if err != nil {
		m.warnf("sessions: cannot read the registered folders to check a provider profile's HOME; the profile is not saved", "err", redactErr(err))
		return errFolderIndexUnread
	}
	return m.refuseHomeInFoldersWith(ctx, prof, folders)
}

// refuseHomeInFoldersWith checks prof against a preloaded slice of registered folders for save,
// patch, and adopt operations (422 on overlap).
func (m *Module) refuseHomeInFoldersWith(ctx context.Context, prof ProviderProfile, folders []registeredFolder) error {
	return m.refuseHomeInFoldersWithHeadcount(prof, folders, !onePersonServer(ctx))
}

// refuseHomeInFoldersWithHeadcount checks prof against preloaded folders with a precomputed
// server headcount so callers holding a write transaction never open a nested AuthView.
func (m *Module) refuseHomeInFoldersWithHeadcount(prof ProviderProfile, folders []registeredFolder, several bool) error {
	o, sharedFolder, sharedWhere, sharedHow := m.profileFoldersOverlapDetailWithHeadcount(prof, folders, false, several)
	if o == nil {
		return nil
	}
	if sharedFolder {
		return &runErr{http.StatusUnprocessableEntity, fmt.Sprintf(
			"%s %s %s %s, which this server gives to sessions; the provider profile %q would keep each person's own home under it, where a program given that folder could move them out of reach of the wall between people. Keep the HOME outside the folders people work in",
			o.field, o.home, sharedHow, sharedWhere, prof.DisplayName)}
	}
	return errHomeOverPeoplesHomes(o)
}

// profileFoldersOverlap checks whether any non-product home of stored profile prof overlaps a
// registered folder it may not access at launch or resume (409).
func (m *Module) profileFoldersOverlap(ctx context.Context, prof ProviderProfile, atLaunch bool) *homeOverlap {
	if len(m.profileCheckHomes(prof)) == 0 {
		return nil
	}
	folders, err := m.registeredFolders(prof.Tenant, true)
	if err != nil {
		m.warnf("sessions: cannot read the registered folders to check a provider profile's home; failing closed", "err", redactErr(err))
		field, home := "user_home", prof.UserHome
		if home == "" {
			field, home = "config_home", prof.ConfigHome
		}
		return &homeOverlap{field, home, "could not be checked against registered folders on this server"}
	}
	o, _, _, _ := m.profileFoldersOverlapDetail(ctx, prof, folders, atLaunch)
	return o
}

// profileFoldersOverlapDetail evaluates every non-product home of prof against folders (both
// each registered workspace root and its read_only_folders) and folderHome. Non-owned folder
// overlaps (another organization's, another person's, or a shared folder not named by the
// organization's own shared key-backed profile) return one uniform clause with no path,
// owner-class, or containment-relation distinction.
func (m *Module) profileFoldersOverlapDetail(ctx context.Context, prof ProviderProfile, folders []registeredFolder, atLaunch bool) (overlap *homeOverlap, sharedFolder bool, sharedWhere, sharedHow string) {
	return m.profileFoldersOverlapDetailWithHeadcount(prof, folders, atLaunch, !onePersonServer(ctx))
}

func (m *Module) profileFoldersOverlapDetailWithHeadcount(prof ProviderProfile, folders []registeredFolder, atLaunch, several bool) (overlap *homeOverlap, sharedFolder bool, sharedWhere, sharedHow string) {
	const nonOwnedFolderClause = "is, holds or lies inside a folder another organization or person registered"
	homes := m.profileCheckHomes(prof)
	if len(homes) == 0 {
		return nil, false, "", ""
	}
	sharedKey := m.namedPersonsRoot(prof) != ""
	relation := func(home, target string) string {
		switch {
		case home == target:
			return "is"
		case pathWithin(home, target):
			return "lies inside"
		default:
			return "holds"
		}
	}
	checkFolderPath := func(h struct{ field, path string }, home string, f registeredFolder, rawTarget string) (overlap *homeOverlap, sharedFolder bool, sharedWhere, sharedHow string) {
		target := resolvedPath(rawTarget)
		if !pathsOverlap(home, target) {
			return nil, false, "", ""
		}
		if f.tenant != prof.Tenant {
			return &homeOverlap{h.field, h.path, nonOwnedFolderClause}, false, "", ""
		}
		if f.owner != "" {
			ownerUser := auth.PersonRefFromActor(f.owner).User
			if prof.OwnerRef != "" && ownerUser != "" && ownerUser == prof.OwnerRef {
				return nil, false, "", "" // belongs solely to (prof.Tenant, prof.OwnerRef)
			}
			return &homeOverlap{h.field, h.path, nonOwnedFolderClause}, false, "", ""
		}
		// Same-organization shared folder (f.owner == "").
		if prof.OwnerRef != "" {
			return &homeOverlap{h.field, h.path, nonOwnedFolderClause}, false, "", ""
		}
		if sharedKey {
			if !atLaunch && several {
				verb := "lies inside"
				if !pathWithin(home, target) {
					verb = "holds"
				}
				return &homeOverlap{h.field, h.path, ""}, true, target, verb
			}
			return nil, false, "", ""
		}
		if several {
			return &homeOverlap{h.field, h.path, nonOwnedFolderClause}, false, "", ""
		}
		return nil, false, "", ""
	}
	for _, h := range homes {
		home := resolvedPath(h.path)
		for _, f := range folders {
			if o, sf, sw, sh := checkFolderPath(h, home, f, f.root); o != nil {
				return o, sf, sw, sh
			}
			for _, ro := range f.readOnlyFolders {
				if o, sf, sw, sh := checkFolderPath(h, home, f, ro); o != nil {
					return o, sf, sw, sh
				}
			}
		}
		if m.rt != nil && m.rt.folderHome != "" && filepath.IsAbs(m.rt.folderHome) {
			fh := resolvedPath(m.rt.folderHome)
			if pathsOverlap(home, fh) {
				how := relation(home, fh)
				if prof.OwnerRef != "" {
					return &homeOverlap{h.field, h.path, how + " the server's folder home"}, false, "", ""
				}
				if several {
					if sharedKey && !atLaunch {
						verb := "lies inside"
						if !pathWithin(home, fh) {
							verb = "holds"
						}
						return &homeOverlap{h.field, h.path, ""}, true, fh, verb
					}
					if !sharedKey {
						return &homeOverlap{h.field, h.path, how + " the server's folder home"}, false, "", ""
					}
				}
			}
		}
	}
	return nil, false, "", ""
}

// peopleTouch is how a folder touches where this server keeps people's homes: the clause after
// "The folder <root>", and whether it is a HOME it holds (refused on a server of several people
// only) rather than a root it lies in (refused always).
type peopleTouch struct {
	clause string
	home   bool
}

// peoplesHomesTouchedFor is how a folder whose canonical root is root and owner is folderOwner
// ("user:<id>" for a personal folder, "" for a shared organization folder) touches where this
// server keeps people's homes, in tenant: a folder that is or lies inside a root of people's
// homes, always; one that holds the HOME of a shared profile, on a server of several people;
// and one that is, holds, or lies inside another person's or another organization's own named
// profile home. Another person's or organization's profile and its path are never disclosed.
func (m *Module) peoplesHomesTouchedFor(ctx context.Context, tenant model.TenantID, folderOwner, root string) (peopleTouch, bool) {
	root = filepath.Clean(root)
	several := !onePersonServer(ctx)
	for _, r := range m.peoplesRoots() {
		if pathWithin(root, r.path) {
			if isForeignPeoplesRoot(r, tenant) {
				return peopleTouch{clause: "lies inside where another organization's shared provider profile keeps each person's own homes"}, true
			}
			return peopleTouch{clause: fmt.Sprintf("lies inside %s, where this server keeps each person's own homes", r.path)}, true
		}
		if !several {
			continue
		}
		for _, k := range r.keepers {
			if !pathsOverlap(root, k.home) {
				continue
			}
			if k.tenant != tenant {
				return peopleTouch{clause: "is, holds or lies inside the HOME of another organization's shared provider profile, under which each person's own home on it is kept"}, true
			}
			if pathWithin(k.home, root) {
				return peopleTouch{clause: fmt.Sprintf("holds %s, the HOME of the shared provider profile %q (%s), under which each person's own home on it is kept", k.home, k.name, k.ref), home: true}, true
			}
			return peopleTouch{clause: fmt.Sprintf("lies inside %s, the HOME of the shared provider profile %q (%s), under which each person's own home on it is kept", k.home, k.name, k.ref)}, true
		}
	}
	ownerUser := auth.PersonRefFromActor(folderOwner).User
	others, err := m.storedProfilesOnEnv(tenant, "")
	if err != nil {
		m.warnf("sessions: cannot read provider profiles to check a folder; failing closed", "err", redactErr(err))
		return peopleTouch{clause: "could not be checked against provider profiles on this server"}, true
	}
	for _, other := range others {
		if other.State == ProfileRetired {
			continue
		}
		if other.Tenant == tenant {
			if other.OwnerRef == "" {
				if !several {
					continue
				}
			} else if other.OwnerRef == ownerUser {
				continue
			}
		}
		otherHomes := m.profileCheckHomes(other)
		if len(otherHomes) == 0 {
			continue
		}
		for _, oh := range otherHomes {
			if !pathsOverlap(root, resolvedPath(oh.path)) {
				continue
			}
			switch {
			case other.Tenant != tenant:
				return peopleTouch{clause: "is, holds or lies inside a home named for another organization's provider profile"}, true
			case other.OwnerRef == "":
				return peopleTouch{clause: "is, holds or lies inside a home named for an organization provider profile"}, true
			default:
				return peopleTouch{clause: "is, holds or lies inside a home named for another person's provider profile"}, true
			}
		}
	}
	return peopleTouch{}, false
}

// errFolderOverPeoplesHomes refuses to register the folder typed whose root touches people's
// homes (t), saying what to register instead.
func errFolderOverPeoplesHomes(typed string, t peopleTouch) error {
	if !t.home {
		return badRequest(fmt.Sprintf("The folder %s %s, so it cannot be registered. Choose a folder outside it.", typed, t.clause))
	}
	return badRequest(fmt.Sprintf("The folder %s %s, so it cannot be registered on a server of several people: a program given it could move those homes out of reach of the wall between people. "+
		"Register a folder that does not hold that HOME; an administrator who retires that provider profile moves its people's homes out of it.", typed, t.clause))
}

// errFolderUseOverPeoplesHomes is the answer to every use of a registered folder whose canonical
// root touches people's homes (t).
func errFolderUseOverPeoplesHomes(root string, t peopleTouch) *runErr {
	if !t.home {
		return &runErr{http.StatusConflict, fmt.Sprintf("The folder %s %s, so it is not used; its registration and its files were kept as they are: move the project to a folder outside it, then register the new path.", root, t.clause)}
	}
	return &runErr{http.StatusConflict, fmt.Sprintf("The folder %s %s, so it is not used on a server of several people; its registration and its files were kept as they are. "+
		"An administrator retires that provider profile (its people's homes then move to this server's data directory), or the project moves to a folder that does not hold that HOME.", root, t.clause)}
}

// personsHomeMove is one person's home on a retired shared profile, under its HOME, and where it
// goes under the accounts root (relative to it).
type personsHomeMove struct {
	from, rel string
}

// retiredPersonsHomes are the people's homes prof keeps under its named HOME:
// <HOME>/.persons/<tenant>/<entry>/profile-homes/<ref>, one per launcher, regardless of prof's
// current AuthSource or State.
func (m *Module) retiredPersonsHomes(prof ProviderProfile) []personsHomeMove {
	root := m.namedHomePersonsDir(prof)
	if root == "" || !validProfileRef(prof.Ref) || prof.Tenant.IsZero() {
		return nil
	}
	tenantDir := filepath.Join(root, prof.Tenant.String())
	entries, err := os.ReadDir(tenantDir)
	if err != nil {
		return nil
	}
	var out []personsHomeMove
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		from := filepath.Join(tenantDir, e.Name(), accounthome.ProfileHomesDir, prof.Ref)
		if info, err := os.Lstat(from); err != nil || !info.IsDir() {
			continue
		}
		out = append(out, personsHomeMove{from: from, rel: filepath.ToSlash(filepath.Join(accounthome.PersonsDir, prof.Tenant.String(), e.Name(), accounthome.ProfileHomesDir, prof.Ref))})
	}
	return out
}

// retireDeferredKey keys a profile whose retired home moves are waiting on a live run to finish
// masking its tool files.
func retireDeferredKey(tenant model.TenantID, ref string) string {
	return tenant.String() + "|" + ref
}

// personsDirHasEntries reports whether root exists and holds any remaining entry (or cannot be
// inspected, failing closed so a root whose state is unknown stays covered).
func personsDirHasEntries(root string) bool {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	return len(entries) > 0
}

// pruneEmptyParents removes empty directories from dir upward, stopping before stop.
func pruneEmptyParents(dir, stop string) {
	dir = filepath.Clean(dir)
	stop = filepath.Clean(stop)
	for dir != stop && pathWithin(dir, stop) {
		if err := os.Remove(dir); err != nil {
			return
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return
		}
		dir = parent
	}
}

// liveRunHoldsPathLocked reports whether any live run whose tool files have not yet finished
// masking holds a home, tool root, file or XDG directory overlapping path. Caller holds retireMu.
func (m *Module) liveRunHoldsPathLocked(path string) bool {
	if m.rt == nil {
		return false
	}
	m.rt.mu.Lock()
	runs := make([]*liveRun, 0, len(m.rt.live))
	for _, lr := range m.rt.live {
		runs = append(runs, lr)
	}
	m.rt.mu.Unlock()
	target := resolvedPath(path)
	for _, lr := range runs {
		lr.mu.Lock()
		done := lr.toolFilesDone
		var paths []string
		if !done {
			paths = append(paths, lr.toolFiles.homes...)
			paths = append(paths, lr.toolFiles.roots...)
			paths = append(paths, lr.toolFiles.files...)
			paths = append(paths, lr.toolFiles.xdg...)
			if lr.profile != nil {
				paths = append(paths, lr.profile.UserHome, lr.profile.ConfigHome)
			}
		}
		lr.mu.Unlock()
		if done {
			continue
		}
		for _, p := range paths {
			if p != "" && filepath.IsAbs(p) && pathsOverlap(resolvedPath(p), target) {
				return true
			}
		}
	}
	return false
}

// auditPersonsHomesMoved is the audit action of a retirement that moved a shared profile's
// people's homes out of its named HOME.
const auditPersonsHomesMoved = "sessions.provider_profile.persons_homes_moved"

// retirePersonsHomes runs when a shared profile with a named HOME is retired or switched away
// from managed_injection, when a live session finishes masking a deferred home, and at start for
// every retired or switched one whose people's homes are still there: each person's home on it
// moves, whole, out of the HOME to the same place under the accounts root's persons folder (a
// root every confined child has covered, and no folder holds), the runs that name it are
// rewritten in the same transaction, with one audit record, and once none is left (and no other
// entry remains under <HOME>/.persons) the HOME is no root of people's homes any more. A home
// held by a live session whose tool files have not yet been masked stays in place (keeping the
// HOME covered) until that session finishes masking, then moves automatically. A home that cannot
// move (another filesystem, a name already taken there) stays, the HOME stays a root, and the
// cause is logged; the next start tries again.
// cancelDeferredRetirementAndNameRoot clears any pending deferred retirement for prof and
// registers its named HOME persons folder under retireMu, serialized against concurrent
// retirePersonsHomes retries so a stale deferred snapshot can never forget an active
// managed_injection profile's roots, and re-reading the stored profile under retireMu so a
// stale active snapshot racing behind a retirement never re-adds retired roots or drops an
// active deferred retirement.
func (m *Module) cancelDeferredRetirementAndNameRoot(tenant model.TenantID, prof ProviderProfile) {
	if tenant.IsZero() {
		tenant = prof.Tenant
	}
	if m.rt != nil {
		m.rt.retireMu.Lock()
		defer m.rt.retireMu.Unlock()
	}
	if m.Data != nil && validProfileRef(prof.Ref) && !tenant.IsZero() {
		readCtx, cancel := context.WithTimeout(context.Background(), folderIndexReadTimeout)
		current, err := m.GetProfile(readCtx, tenant, prof.Ref)
		cancel()
		switch {
		case err == nil:
			prof = current
			if prof.State == ProfileRetired || prof.AuthSource != AuthSourceManagedInjection {
				return
			}
		case errors.Is(err, ErrProfileNotFound):
			return
		default:
			// Fail closed on read error: keep the HOME covered and preserve any deferred retirement.
			m.warnf("sessions: could not re-read provider profile before canceling deferred retirement; keeping the HOME covered",
				"profile", prof.Ref, "err", redactErr(err))
			m.namePersonsRootOf(prof)
			return
		}
	}
	if m.rt != nil && m.rt.deferredRetirements != nil {
		delete(m.rt.deferredRetirements, retireDeferredKey(tenant, prof.Ref))
	}
	m.namePersonsRootOf(prof)
}

func (m *Module) retirePersonsHomes(ctx context.Context, tenant model.TenantID, prof ProviderProfile) {
	if tenant.IsZero() {
		tenant = prof.Tenant
	}
	root := m.namedHomePersonsDir(prof)
	if root == "" || prof.OwnerRef != "" || (prof.State != ProfileRetired && prof.AuthSource == AuthSourceManagedInjection) {
		return
	}
	type moveFail struct {
		from string
		err  error
	}
	var moved []RestoredTree
	var failures []moveFail
	deferred := 0
	leftEntries := false
	if m.rt != nil {
		m.rt.retireMu.Lock()
	}
	// Re-read the current stored profile under retireMu so a stale deferred snapshot can never
	// move homes or forget roots of a profile switched back to active managed_injection.
	if m.Data != nil && validProfileRef(prof.Ref) && !tenant.IsZero() {
		readCtx, cancel := context.WithTimeout(context.Background(), folderIndexReadTimeout)
		current, err := m.GetProfile(readCtx, tenant, prof.Ref)
		cancel()
		switch {
		case err == nil:
			prof = current
			if prof.OwnerRef != "" || (prof.State != ProfileRetired && prof.AuthSource == AuthSourceManagedInjection) {
				if m.rt != nil {
					if m.rt.deferredRetirements != nil {
						delete(m.rt.deferredRetirements, retireDeferredKey(tenant, prof.Ref))
					}
					m.rt.retireMu.Unlock()
				}
				return
			}
			root = m.namedHomePersonsDir(prof)
			if root == "" {
				if m.rt != nil {
					if m.rt.deferredRetirements != nil {
						delete(m.rt.deferredRetirements, retireDeferredKey(tenant, prof.Ref))
					}
					m.rt.retireMu.Unlock()
				}
				return
			}
		case errors.Is(err, ErrProfileNotFound):
			// No stored row; proceed only with the passed retired snapshot.
		default:
			if m.rt != nil {
				m.rt.retireMu.Unlock()
			}
			m.warnf("sessions: could not re-read provider profile before retiring its people's homes; keeping the HOME covered",
				"profile", prof.Ref, "err", redactErr(err))
			return
		}
	}
	moves := m.retiredPersonsHomes(prof)
	for _, mv := range moves {
		if m.liveRunHoldsPathLocked(mv.from) {
			deferred++
			continue
		}
		to, err := m.moveRetiredHome(mv)
		if err != nil {
			failures = append(failures, moveFail{from: mv.from, err: err})
			continue
		}
		pruneEmptyParents(filepath.Dir(mv.from), root)
		moved = append(moved, RestoredTree{From: mv.from, To: to})
	}
	if m.rt != nil {
		key := retireDeferredKey(tenant, prof.Ref)
		if deferred > 0 {
			if m.rt.deferredRetirements == nil {
				m.rt.deferredRetirements = map[string]ProviderProfile{}
			}
			p := prof
			p.Tenant = tenant
			m.rt.deferredRetirements[key] = p
		} else if m.rt.deferredRetirements != nil {
			delete(m.rt.deferredRetirements, key)
		}
	}
	if len(failures) == 0 && deferred == 0 {
		if m.persons.hasOtherKeepers(root, tenant, prof.Ref) {
			m.persons.forget(root, tenant, prof.Ref)
			m.persons.forget(prof.UserHome, tenant, prof.Ref)
		} else if !personsDirHasEntries(root) {
			_ = os.Remove(root)
			m.persons.forget(root, tenant, prof.Ref)
			m.persons.forget(prof.UserHome, tenant, prof.Ref)
		} else {
			leftEntries = true
		}
	}
	if m.rt != nil {
		m.rt.retireMu.Unlock()
	}
	for _, f := range failures {
		m.warnf("sessions: a person's home on a retired provider profile could not leave its named HOME; the HOME stays a root of people's homes, and the next start tries again",
			"profile", prof.Ref, "home", f.from, "error", f.err.Error())
	}
	if len(moved) > 0 && m.Data != nil {
		if err := m.recordPersonsHomesMoved(ctx, tenant, prof, moved); err != nil {
			m.warnf("sessions: the runs on a retired provider profile could not be told where its people's homes moved; a read of those runs finds no home until it is", "profile", prof.Ref, "err", redactErr(err))
		}
	}
	if leftEntries {
		m.warnf("sessions: the persons folder of a provider profile's named HOME still holds other entries; the HOME stays covered as a root of people's homes until it is empty",
			"profile", prof.Ref, "folder", root)
	}
}

// moveRetiredHome moves one person's home on a retired profile under the accounts root, and
// returns where it is now.
func (m *Module) moveRetiredHome(mv personsHomeMove) (string, error) {
	parent, err := m.makePrivateAccountDir(filepath.ToSlash(filepath.Dir(filepath.FromSlash(mv.rel))))
	if err != nil {
		return "", err
	}
	to := filepath.Join(parent, filepath.Base(mv.from))
	if _, err := os.Lstat(to); err == nil {
		return "", fmt.Errorf("%s exists already", to)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.Rename(mv.from, to); err != nil {
		return "", err
	}
	return to, nil
}

// recordPersonsHomesMoved rewrites the homes stored on tenant's runs that lie in moved, and records
// the move once.
func (m *Module) recordPersonsHomesMoved(ctx context.Context, tenant model.TenantID, prof ProviderProfile, moved []RestoredTree) error {
	env, err := m.localEnvironment()
	if err != nil {
		return err
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := relocateRunHomes(ctx, sc, env, moved)
		if err != nil {
			return err
		}
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: auditPersonsHomesMoved, TargetKind: providerProfileKind, TargetID: prof.ID,
			Meta: map[string]any{"profile_ref": prof.Ref, "homes": len(moved), "runs": runs},
		})
		if err == nil && event.Seq == 0 {
			return errors.New("the move of a retired profile's people's homes was not recorded")
		}
		return err
	})
}

// retireStoredPersonsHomes runs at start, before the roots are named: every retired or switched
// shared profile whose people's homes are still under its HOME moves them out (retirePersonsHomes).
func (m *Module) retireStoredPersonsHomes(ctx context.Context) {
	if m.accountsRoot == "" {
		return
	}
	m.eachStoredProfile(ctx, "retired homes", func(tenant model.TenantID, prof ProviderProfile) {
		if prof.OwnerRef == "" && (prof.State == ProfileRetired || prof.AuthSource != AuthSourceManagedInjection) && len(m.retiredPersonsHomes(prof)) > 0 {
			m.retirePersonsHomes(ctx, tenant, prof)
		}
	})
}

// SharedHomeInFolder is a stored shared profile whose HOME lies inside a folder the server gives to
// sessions, or holds one: on a server of several people a program given that folder is not
// started until the profile is retired.
type SharedHomeInFolder struct {
	Tenant  model.TenantID
	Profile string
	Name    string
	Home    string
	Folder  string
}

// SharedHomesInFolders lists every stored shared profile of tenants (one nobody owns, not retired,
// whose HOME an administrator named) whose HOME lies inside a registered folder of any of
// tenants, or holds one. It reads the folders with folderRows and the profiles with
// profileRows (the engine's own authority, or doctor's offline readers) and changes nothing.
func (m *Module) SharedHomesInFolders(ctx context.Context, tenants []model.TenantID, folderRows, profileRows folderView) ([]SharedHomeInFolder, error) {
	var folders []string
	err := visitFolderRegistrations(ctx, tenants, folderRows, func(_ model.TenantID, rec model.Record) error {
		if root := rec.String(colWsRootPath); root != "" && rec.String(colWsState) != wsDisabled {
			folders = append(folders, filepath.Clean(root))
			if roFolders, derr := decodeWorkspaceReadOnlyFolders(rec); derr == nil {
				for _, ro := range roFolders {
					folders = append(folders, filepath.Clean(ro))
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if m.rt.personalFilesRoot != "" {
		folders = append(folders, filepath.Clean(m.rt.personalFilesRoot))
	}
	if m.rt.folderHome != "" {
		folders = append(folders, filepath.Clean(m.rt.folderHome))
	}
	var out []SharedHomeInFolder
	for _, tenant := range tenants {
		q := model.Query{Limit: accountNamePageSize}
		for {
			var recs []model.Record
			var page model.Page
			if err := profileRows(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(providerProfileKind)
				if err != nil {
					return err
				}
				recs, page, err = repo.List(ctx, q)
				return err
			}); err != nil {
				return out, err
			}
			for _, rec := range recs {
				prof := ProviderProfile{Tenant: tenant, Ref: rec.String(colPPRef), DisplayName: rec.String(colPPDisplayName),
					UserHome: rec.String(colPPUserHome), State: rec.String(colPPState), OwnerRef: rec.String(colPPOwnerRef),
					AuthSource: rec.String(colPPAuthSource), HomeMode: rec.String(colPPHomeMode)}
				if m.namedPersonsRoot(prof) == "" {
					continue
				}
				home := filepath.Clean(prof.UserHome)
				for _, f := range folders {
					if within(f, home) || within(home, f) {
						out = append(out, SharedHomeInFolder{Tenant: tenant, Profile: prof.Ref, Name: prof.DisplayName, Home: prof.UserHome, Folder: f})
						break
					}
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			if page.Cursor == q.Cursor {
				return out, errors.New("provider profile listing cursor did not advance")
			}
			q.Cursor = page.Cursor
		}
	}
	return out, nil
}

// HomeOverPeoplesHomes is a stored provider profile whose home lies inside, or holds, where this
// server keeps other people's homes: it is refused at every launch (snapshotForLaunch).
type HomeOverPeoplesHomes struct {
	Tenant  model.TenantID
	Profile string
	Name    string
	Field   string
	Home    string
	Clause  string
}

// StoredHomesOverPeoplesHomes lists every stored provider profile of tenants, not retired, whose
// user_home or config_home lies inside, or holds, a root of people's homes of the data directory
// dataDir (its accounts root's persons folder, its homes folders, the persons folder of every
// stored shared profile's named HOME) other than its own, or is, holds or lies inside a shared
// profile's named HOME (the profiles a launch refuses), and every stored shared profile whose
// named HOME lies inside, or holds, another's (they keep working under the stricter cover). It reads the profiles with profileRows
// (doctor's offline reader) and changes nothing: no folder is made.
func StoredHomesOverPeoplesHomes(ctx context.Context, dataDir string, tenants []model.TenantID, profileRows folderView) ([]HomeOverPeoplesHomes, error) {
	var opts []Option
	if dataDir != "" && filepath.IsAbs(dataDir) {
		opts = append(opts, WithConfinement([]string{dataDir}, false), WithCredentialDataDir(dataDir))
	}
	m := New(opts...)
	if accounts, err := accounthome.Root(dataDir, ""); err == nil {
		m.accountsRoot = accounts
	}
	folders := DataDirHomesFolders(dataDir)
	m.profileHomesRoot, m.toolLoginsRoot, m.rt.sessionSkillHomesRoot = folders[0], folders[1], folders[2]
	for _, root := range folders {
		m.nameHomesFolder(root)
	}
	stored, err := storedProfileHomes(ctx, tenants, profileRows)
	if err != nil {
		return nil, err
	}
	for _, prof := range stored {
		if root := m.namedPersonsRoot(prof); root != "" {
			_ = m.persons.nameFor(root, personsEntryDepth, nil, keeperOf(prof))
		} else if prof.OwnerRef == "" && (prof.State == ProfileRetired || prof.AuthSource != AuthSourceManagedInjection) {
			if root := m.namedHomePersonsDir(prof); root != "" && personsDirHasEntries(root) {
				_ = m.persons.nameFor(root, personsEntryDepth, nil, keeperOf(prof))
			}
		}
	}
	var out []HomeOverPeoplesHomes
	for _, prof := range stored {
		if prof.State == ProfileRetired {
			continue
		}
		o := m.peoplesHomesOverlapWith(prof, stored)
		if o == nil {
			o = m.nestedNamedHome(prof)
		}
		if o == nil {
			o = m.profileHomeServerDataOverlap(prof)
		}
		if o != nil {
			out = append(out, HomeOverPeoplesHomes{Tenant: prof.Tenant, Profile: prof.Ref, Name: prof.DisplayName, Field: o.field, Home: o.home, Clause: o.clause})
		}
	}
	return out, nil
}

// storedProfileHomes reads the provider profiles of tenants, with the fields of
// SharedProfileHomesProjection.
func storedProfileHomes(ctx context.Context, tenants []model.TenantID, profileRows folderView) ([]ProviderProfile, error) {
	var stored []ProviderProfile
	for _, tenant := range tenants {
		q := model.Query{Limit: accountNamePageSize}
		for {
			var recs []model.Record
			var page model.Page
			if err := profileRows(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(providerProfileKind)
				if err != nil {
					return err
				}
				recs, page, err = repo.List(ctx, q)
				return err
			}); err != nil {
				return nil, err
			}
			for _, rec := range recs {
				stored = append(stored, ProviderProfile{Tenant: tenant, Ref: rec.String(colPPRef), EnvironmentRef: rec.String(colPPEnvRef), DisplayName: rec.String(colPPDisplayName),
					Driver: rec.String(colPPDriver), UserHome: rec.String(colPPUserHome), ConfigHome: rec.String(colPPConfigHome),
					State: rec.String(colPPState), OwnerRef: rec.String(colPPOwnerRef), AuthSource: rec.String(colPPAuthSource), HomeMode: rec.String(colPPHomeMode)})
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			if page.Cursor == q.Cursor {
				return nil, errors.New("provider profile listing cursor did not advance")
			}
			q.Cursor = page.Cursor
		}
	}
	return stored, nil
}

// NamedProfileHomes is a stored provider profile with a home outside the folders this server makes
// homes in.
type NamedProfileHomes struct {
	Tenant     model.TenantID
	Profile    string
	Name       string
	ConfigHome string
	UserHome   string
}

// StoredNamedHomes lists every stored provider profile of tenants, not retired, with a home that
// lies in none of the folders where the server of the data directory dataDir makes homes: someone
// named it by path. A new profile takes such a home from an administrator alone
// (errHomesNeedAdministrator); a stored one keeps it, and the store does not say who named it.
func StoredNamedHomes(ctx context.Context, dataDir string, tenants []model.TenantID, profileRows folderView) ([]NamedProfileHomes, error) {
	stored, err := storedProfileHomes(ctx, tenants, profileRows)
	if err != nil {
		return nil, err
	}
	made := DataDirHomesFolders(dataDir)
	if accounts, err := accounthome.Root(dataDir, ""); err == nil {
		made = append(made, accounts)
	}
	for i, root := range made { // a home is stored with its links resolved (canonicalHome)
		if resolved, err := plannedAccountRoot(root); err == nil {
			made[i] = resolved
		}
	}
	named := func(home string) bool {
		return home != "" && !slices.ContainsFunc(made, func(root string) bool { return pathWithin(home, root) })
	}
	var out []NamedProfileHomes
	for _, prof := range stored {
		if prof.State != ProfileRetired && prof.HomeMode != AccountHomeManaged && (named(prof.ConfigHome) || named(prof.UserHome)) {
			out = append(out, NamedProfileHomes{Tenant: prof.Tenant, Profile: prof.Ref, Name: prof.DisplayName, ConfigHome: prof.ConfigHome, UserHome: prof.UserHome})
		}
	}
	return out, nil
}

// SharedProfileHomesProjection contains the provider profile fields doctor reads for
// SharedHomesInFolders, StoredHomesOverPeoplesHomes and StoredNamedHomes.
func SharedProfileHomesProjection() model.EntityDescriptor {
	return model.EntityDescriptor{Kind: providerProfileKind, Table: providerProfileTable, Fields: []model.FieldSpec{
		{Name: colPPRef, Kind: model.KindText}, {Name: colPPEnvRef, Kind: model.KindText},
		{Name: colPPDisplayName, Kind: model.KindText},
		{Name: colPPUserHome, Kind: model.KindText}, {Name: colPPState, Kind: model.KindText},
		{Name: colPPOwnerRef, Kind: model.KindText, Nullable: true}, {Name: colPPAuthSource, Kind: model.KindText, Nullable: true},
		{Name: colPPHomeMode, Kind: model.KindText, Nullable: true},
		{Name: colPPDriver, Kind: model.KindText}, {Name: colPPConfigHome, Kind: model.KindText},
	}}
}
