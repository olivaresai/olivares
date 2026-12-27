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
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/olivaresai/olivares/core/model"

	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// THE PERSONS FOLDERS ARE COVERED IN EVERY CONFINED CHILD.
//
// Each person's homes live in a persons folder (accounthome.PersonsDir): under the accounts root,
// and under a HOME an administrator named for a shared profile (ownerHomes). Landlock denies a
// confined child listing or reading what it was not granted there, but Linux still answers
// stat(2) and chdir(2) on a path the engine user owns, so without more a child learns which
// other people have homes there, and their owner, by naming a path. In the child's mount
// namespace every persons folder is therefore a private tmpfs holding only the one entry
// (<tenant>/<person>, .launcher-<digest> or .session-<digest>) its own grants lie in, bound back
// at its own path; another person's homes do not exist for it at all.
//
// Which folders those are is one answer, PersonsRoots: what the engine knows, never a name found
// in a path. The accounts root's persons folder is named and made when the root is bound
// (UseAccountsRoot); a named HOME's when its profile is saved, at start for every stored one, and
// whenever a launch resolves it (namePersonsRootOf). Only a profile nobody owns keeps other
// people's homes under its HOME, so only such a profile's HOME has one, and only while the profile
// is not retired (namedPersonsRoot). Every confined child gets every one of them covered,
// whatever it was launched for: the runner computes the cover (procRunner.command), and the
// engine starts no child except through Module.launch and Module.confinedCommand, which hand it
// the engine's roots (TestEveryLaunchNamesThePersonsFolder); a child the process starts outside
// the engine gets the process's (UsePersonsRoots).
//
// A refusal stays where the homes are. A root whose directory does not exist holds nothing to
// hide and is not covered; it is made when a launch keeps a home in it, and from that moment it
// counts as named again (below). A root that exists and that this host cannot cover (it cannot be
// resolved, or the mount helper is refused on it: a directory one SELinux policy does not let the
// engine mount on) is named in each child's run, and only a launch that would keep a home in it is
// refused, on a server of several people (refuseUncoverable).
//
// A child keeps the cover it was started with: a mount namespace cannot be given one more cover
// from outside. So a root that is named while children run (an administrator names a HOME for a
// new profile), or whose directory becomes another one (made where there was none, or moved
// aside and made again, by a hand on the host or by a program whose folder holds it), is not
// covered for the children started before. The registry keeps each root's directory (its device,
// inode and birth) and looks again whenever a child starts and whenever a home is admitted: a
// root whose path now leads to another directory counts as named now. Nobody's home is used in
// a root while one of the older children still runs (PersonsRoots.admit): on a server of several
// people a launch whose home lies in that root is refused, with that reason, until they have
// ended. A restart ends them.
//
// A program whose writable folder holds a root could move it aside, and the homes in it with it,
// where no cover is. On a server of several people such a program is not started
// (refuseGrantAboveRoots); a HOME for a shared profile is not named inside a folder the server
// gives to sessions (refuseHomeInFolders), nor is a folder registered over one.

// PersonsRoots is the roots of people's homes on this server: the accounts root's persons folder,
// and the persons folder of the HOME of every profile an administrator named one for. It also
// counts the confined children that run, each with the moment it was started, so that a root
// that is named after a child started is known not to be covered for it. Its methods are safe
// for concurrent use.
type PersonsRoots struct {
	mu    sync.Mutex
	clock uint64               // moves on each new root, each root whose directory changed, each child counted
	roots []personsRootEntry   // in the order named
	live  map[uint64]liveChild // a counted child that runs
	next  uint64               // the next child's key in live
	// warn is the engine's log (Module.warnf), for the refusals the registry answers.
	warn func(msg string, args ...any)
	// toolExclusions returns additional paths (server data, registered workspaces,
	// profile homes including retired ones) that inferred PATH tool grants must never overlap.
	toolExclusions func() ([]string, error)
}

// liveChild is one counted confined child: when it was started, what it is for the log, and any
// roots strictly beneath its writable grants (admitted on a 1-person server; refused once a second
// person arrives until this child ends).
type liveChild struct {
	started  uint64
	label    string
	above    []string
	writable []string
}

// personsRootEntry is one root of people's homes: its path as the engine names it, how deep an
// entry lies in it (<tenant>/<entry>: 2), the clock when it was named or its directory last
// changed, how it is made, the directory its path led to when last looked at, its last metadata
// change time (tracked separately from dir so restorecon/chmod re-probes failed covers without
// bumping clock), whether this host's mount helper can cover that directory, and the profiles
// that keep homes in it.
type personsRootEntry struct {
	path    string
	depth   int
	named   uint64
	remake  func() error
	dir     rootIdentity
	ctime   rootCtime
	looked  bool
	probed  bool
	cover   string // why the mount helper cannot cover dir, "" when it can or was not asked
	keepers []rootKeeper
	// home marks a HOME an administrator named for a shared profile, covered whole: each
	// launcher's home is an entry of its persons folder (namedHomeDepth down), and what lies beside
	// that folder (a tool's state a release before per-person homes kept there for everyone) is
	// no child's.
	home bool
}

// rootKeeper is a profile whose people's homes a root keeps: its tenant, reference, name and
// the HOME an administrator named for it.
type rootKeeper struct {
	tenant model.TenantID
	ref    string
	name   string
	home   string
}

// personsEntryDepth is how deep one launcher's entry lies in a persons folder: <tenant>/<entry>.
const personsEntryDepth = 2

// namedHomeDepth is how deep one launcher's entry lies in a named HOME: .persons/<tenant>/<entry>.
const namedHomeDepth = 3

// processPersonsRoots is the roots this process keeps, as the composition root names them once
// (UsePersonsRoots): the runner covers them for a child whose spec names none, such as an MCP
// server's probe that the composition root starts itself.
var processPersonsRoots atomic.Pointer[PersonsRoots]

// UsePersonsRoots names, once for this process, the roots of people's homes: every confined
// child the process starts, through the engine or not, sees no other person's home in them.
func UsePersonsRoots(roots *PersonsRoots) {
	processPersonsRoots.Store(roots)
}

// ClearPersonsRoots clears the process's persons roots when they are still roots.
func ClearPersonsRoots(roots *PersonsRoots) {
	if roots != nil {
		processPersonsRoots.CompareAndSwap(roots, nil)
	}
}

// PersonsRoots is the roots of people's homes this engine keeps.
func (m *Module) PersonsRoots() *PersonsRoots { return m.persons }

// NewPersonsRoots makes each of roots (the owner's only, 0700) and returns a registry naming them
// as roots of people's homes whose entries lie depth directories down. A runner outside the
// engine hands it in LaunchSpec.PersonsRoots: every confined child it starts sees, in each root,
// only the entry its own grants are in. A fleet node keeps each run's homes in a directory of
// their own under one folder (depth 1).
func NewPersonsRoots(depth int, roots ...string) (*PersonsRoots, error) {
	if depth < 1 {
		return nil, errors.New("sessions: the entries of a root of people's homes lie at least one directory down")
	}
	r := &PersonsRoots{}
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			return nil, fmt.Errorf("sessions: the root of people's homes %q is not an absolute path", root)
		}
		root = filepath.Clean(root)
		if err := os.MkdirAll(root, 0o700); err != nil {
			return nil, err
		}
		if err := os.Chmod(root, 0o700); err != nil {
			return nil, err
		}
		_ = r.name(root, depth, nil)
	}
	return r, nil
}

// index is root's place in r.roots, or -1. The caller holds r.mu.
func (r *PersonsRoots) index(root string) int {
	return slices.IndexFunc(r.roots, func(p personsRootEntry) bool { return p.path == root })
}

// paths is every root's path.
func (r *PersonsRoots) paths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.roots))
	for _, p := range r.roots {
		out = append(out, p.path)
	}
	return out
}

// extraToolExclusions returns any additional restricted paths registered by the
// owning module (server data, registered folders, provider profile homes) that
// inferred PATH tool grants must never overlap.
func (r *PersonsRoots) extraToolExclusions() ([]string, error) {
	if r == nil || r.toolExclusions == nil {
		return nil, nil
	}
	return r.toolExclusions()
}

// toolPathExclusions returns paths owned by the server, registered workspaces, or
// provider profiles (active, disabled, and retired) that confine.PathToolsFor
// must never grant. Read errors are returned so callers fail closed.
func (m *Module) toolPathExclusions() ([]string, error) {
	if m == nil {
		return nil, nil
	}
	v := m.serverDataPaths()
	var out []string
	add := func(p string) {
		if p != "" && filepath.IsAbs(p) {
			out = append(out, filepath.Clean(p))
		}
	}
	for _, list := range [][]string{v.protected, v.homes, v.folderHome, v.personalFiles} {
		for _, p := range list {
			add(p)
		}
	}
	if m.Data != nil {
		folders, err := m.registeredFolders(model.TenantID(""), true)
		if err != nil {
			m.warnf("sessions: cannot read registered folders for PATH tool exclusions; failing closed", "err", redactErr(err))
			return nil, err
		}
		for _, f := range folders {
			add(f.root)
		}
		others, err := m.storedProfilesOnEnvAll(model.TenantID(""), "")
		if err != nil {
			m.warnf("sessions: cannot read provider profiles for PATH tool exclusions; failing closed", "err", redactErr(err))
			return nil, err
		}
		for _, other := range others {
			if !isEngineUserHome(other.UserHome) {
				add(other.UserHome)
			}
			add(other.ConfigHome)
		}
	}
	return out, nil
}

// name adds root, made by mk, unless it is named already, and makes it now. A root that cannot
// be made stays named: a launch that would keep a home in it fails, and the cause is returned
// for the log. A root whose directory is made, or found to be another one, counts as named now.
func (r *PersonsRoots) name(root string, depth int, mk func() error) error {
	return r.nameFor(root, depth, mk, nil)
}

// nameFor is name for a root that k keeps homes in (nil for the accounts root's).
func (r *PersonsRoots) nameFor(root string, depth int, mk func() error, k *rootKeeper) error {
	root = filepath.Clean(root)
	r.mu.Lock()
	i := r.index(root)
	if i < 0 {
		r.clock++
		r.roots = append(r.roots, personsRootEntry{path: root, depth: depth, named: r.clock, remake: mk})
		i = len(r.roots) - 1
	}
	if k != nil {
		keepers := slices.DeleteFunc(slices.Clone(r.roots[i].keepers), func(o rootKeeper) bool { return o.tenant == k.tenant && o.ref == k.ref })
		r.roots[i].keepers = append(keepers, *k)
	}
	r.mu.Unlock()
	var err error
	if mk != nil {
		err = mk()
	}
	r.look(root)
	return err
}

// nameHome names home, the HOME an administrator named for the shared profile k, as a root
// covered whole (personsRootEntry.home). Naming makes nothing.
func (r *PersonsRoots) nameHome(home string, k *rootKeeper) {
	_ = r.nameFor(home, namedHomeDepth, nil, k)
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := r.index(filepath.Clean(home)); i >= 0 {
		r.roots[i].home = true
	}
}

// forget ends k's keeping of root: a root nobody keeps any more is no root of people's homes, and
// nothing is covered or refused for it. The accounts root's is never forgotten.
func (r *PersonsRoots) forget(root string, tenant model.TenantID, ref string) {
	if r == nil {
		return
	}
	root = filepath.Clean(root)
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.index(root)
	if i < 0 || len(r.roots[i].keepers) == 0 {
		return
	}
	r.roots[i].keepers = slices.DeleteFunc(slices.Clone(r.roots[i].keepers), func(o rootKeeper) bool { return o.tenant == tenant && o.ref == ref })
	if len(r.roots[i].keepers) == 0 {
		r.roots = slices.Delete(r.roots, i, i+1)
	}
}

// hasOtherKeepers reports whether any profile other than (tenant, ref) still keeps root.
func (r *PersonsRoots) hasOtherKeepers(root string, tenant model.TenantID, ref string) bool {
	if r == nil {
		return false
	}
	root = filepath.Clean(root)
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.index(root)
	if i < 0 {
		return false
	}
	for _, k := range r.roots[i].keepers {
		if k.tenant != tenant || k.ref != ref {
			return true
		}
	}
	return false
}

// look reads again the directory each of roots (every root when none are named) leads to, and a
// root whose directory is now another one counts as named from now on: the children started
// before have the old one covered, or none. When the same directory's metadata time (ctime)
// changes on a previously uncoverable root (such as restorecon -R or chmod), the cached cover
// refusal is cleared so coverable probes again without bumping r.clock.
func (r *PersonsRoots) look(roots ...string) {
	if r == nil {
		return
	}
	if len(roots) == 0 {
		roots = r.paths()
	}
	seen := make([]rootIdentity, len(roots))
	ctimes := make([]rootCtime, len(roots))
	for i, root := range roots {
		seen[i], ctimes[i] = identityAndCtimeOf(root)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, root := range roots {
		j := r.index(filepath.Clean(root))
		if j < 0 {
			continue
		}
		e := &r.roots[j]
		if e.looked && e.dir == seen[i] {
			if e.ctime != ctimes[i] {
				e.ctime = ctimes[i]
				if e.probed && e.cover != "" {
					e.probed, e.cover = false, ""
				}
			}
			continue
		}
		changed := e.dir != seen[i]
		e.looked, e.dir, e.ctime = true, seen[i], ctimes[i]
		if changed {
			e.probed, e.cover = false, ""
			if seen[i].exists() {
				r.clock++
				e.named = r.clock
			}
		}
	}
}

// coverable reads, once per directory, whether this host's mount helper may cover each root that
// exists: a host can refuse the mount on one directory and not on others (an SELinux policy that
// lets the engine mount only on a persons folder's type). A host that has no mount namespaces
// at all is not asked: the runner's rule for such a host applies.
func (r *PersonsRoots) coverable() {
	if r == nil || confine.MountsUnavailable() != nil {
		return
	}
	type ask struct {
		path  string
		dir   rootIdentity
		ctime rootCtime
	}
	var asks []ask
	r.mu.Lock()
	for _, e := range r.roots {
		if e.dir.exists() && !e.probed {
			asks = append(asks, ask{e.path, e.dir, e.ctime})
		}
	}
	r.mu.Unlock()
	for _, a := range asks {
		cause := ""
		if err := probeCover(a.path); err != nil {
			cause = "the mount helper was refused on it: " + err.Error()
		}
		r.mu.Lock()
		if j := r.index(a.path); j >= 0 && r.roots[j].dir == a.dir && r.roots[j].ctime == a.ctime {
			r.roots[j].probed, r.roots[j].cover = true, cause
		}
		r.mu.Unlock()
	}
}

// probeCover runs the mount helper's cover on dir in a namespace of its own; a test replaces it
// to stand for a host whose helper is refused on one directory.
var probeCover = confine.ProbeCover

// start counts a confined child started now and returns the roots it is to be covered with,
// and the function that ends its count (idempotent). A root that is named, or whose directory
// changes, after this call is one this child does not have covered (admit).
func (r *PersonsRoots) start() ([]personsRootEntry, func()) {
	return r.startFor("a confined program")
}

// startFor is start for the child label names (for the log).
func (r *PersonsRoots) startFor(label string) ([]personsRootEntry, func()) {
	return r.startForWithGrants(label, nil)
}

// startForWithGrants is startFor, also recording any roots strictly beneath the child's writable
// grants so admit refuses creating or using homes in those roots on a server of several people
// while this child still runs (for example, a child started while the server had only one person).
func (r *PersonsRoots) startForWithGrants(label string, writable []string) ([]personsRootEntry, func()) {
	r.look()
	r.coverable()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clock++
	if r.live == nil {
		r.live = map[uint64]liveChild{}
	}
	var above []string
	for _, root := range r.roots {
		realRoot := resolvedPath(root.path)
		for _, g := range writable {
			if pathWithin(root.path, g) && realRoot != g {
				above = append(above, root.path)
				break
			}
		}
	}
	r.next++
	key := r.next
	r.live[key] = liveChild{started: r.clock, label: label, above: above, writable: slices.Clone(writable)}
	var once sync.Once
	roots := slices.Clone(r.roots)
	for i := range roots {
		roots[i].keepers = slices.Clone(roots[i].keepers)
	}
	return roots, func() {
		once.Do(func() {
			r.mu.Lock()
			delete(r.live, key)
			r.mu.Unlock()
		})
	}
}

// snapshot is the roots a child started now is to be covered with, without counting it: a child
// built outside the runner, whose end the engine does not see (ConfinedToolCommand).
func (r *PersonsRoots) snapshot() []personsRootEntry {
	r.look()
	r.coverable()
	r.mu.Lock()
	defer r.mu.Unlock()
	roots := slices.Clone(r.roots)
	for i := range roots {
		roots[i].keepers = slices.Clone(roots[i].keepers)
	}
	return roots
}

// holders are the children that run and were started before root was named or its directory
// last changed.
func (r *PersonsRoots) holders(root string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.index(root)
	if i < 0 {
		return nil
	}
	var out []string
	for _, c := range r.live {
		if c.started < r.roots[i].named {
			out = append(out, c.label)
		}
	}
	slices.Sort(out)
	return out
}

// aboveHolders are the running children that hold a writable grant strictly above root: on a
// server of several people, such a child could move root or an ancestor directory aside, where
// no cover is, so no home in root is used while it runs.
func (r *PersonsRoots) aboveHolders(root string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	root = filepath.Clean(root)
	realRoot := resolvedPath(root)
	var out []string
	for _, c := range r.live {
		held := slices.Contains(c.above, root)
		if !held {
			for _, g := range c.writable {
				if pathWithin(root, g) && realRoot != g {
					held = true
					break
				}
			}
		}
		if held {
			out = append(out, c.label)
		}
	}
	slices.Sort(out)
	return out
}

// within are the roots path lies in.
func (r *PersonsRoots) within(path string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var roots []string
	for _, p := range r.roots {
		if pathWithin(path, p.path) {
			roots = append(roots, p.path)
		}
	}
	return roots
}

// admit refuses to use a home at path while a child that runs has the root it lies in not
// covered, or holds a writable grant strictly above that root, on a server of several people.
// The refusal is logged with the programs that hold it.
func (r *PersonsRoots) admit(ctx context.Context, path string) error {
	if r == nil {
		return nil
	}
	roots := r.within(path)
	r.look(roots...)
	for _, root := range roots {
		held := r.holders(root)
		if len(held) > 0 && !onePersonServer(ctx) {
			r.logf("sessions: a home was not used: the root of people's homes it lies in was named, or its directory changed, after confined programs that still run were started; it is used once they have ended",
				"root", root, "home", path, "programs", strings.Join(held, "; "))
			return errPersonsRootNamedLate(root, len(held))
		}
		above := r.aboveHolders(root)
		if len(above) > 0 && !onePersonServer(ctx) {
			r.logf("sessions: a home was not used: confined programs that still run hold a writable folder above the root of people's homes it lies in; it is used once they have ended",
				"root", root, "home", path, "programs", strings.Join(above, "; "))
			return errPersonsRootHeldAbove(root, len(above))
		}
	}
	return nil
}

// errPersonsRootHeldAbove refuses a launch whose home lies in root while n running children hold
// a writable grant strictly above root.
func errPersonsRootHeldAbove(root string, n int) error {
	return &runErr{http.StatusConflict, fmt.Sprintf(
		"the people's homes in %s lie under a writable folder held by %d confined program(s) that still run, which could move them out of reach of the wall between people; "+
			"a home there is used once they have ended (or after the server restarts), so it was not used now", root, n)}
}

// logf writes one warning to the engine's log, when the registry has one.
func (r *PersonsRoots) logf(msg string, args ...any) {
	if r != nil && r.warn != nil {
		r.warn(msg, args...)
	}
}

// errPersonsRootNamedLate refuses a launch whose home lies in root while n children started
// before root was named still run.
func errPersonsRootNamedLate(root string, n int) error {
	return &runErr{http.StatusConflict, fmt.Sprintf(
		"the people's homes in %s were named after %d confined program(s) that still run were started, and those programs do not have them hidden; "+
			"a home there is used once they have ended (or after the server restarts), so it was not used now", root, n)}
}

// refuseUncoverable refuses, on a server of several people, a launch that would keep a home in
// root when this host cannot cover root for the other children: it exists, and it cannot be
// resolved or the mount helper is refused on it. Only that launch is refused; every other child
// starts, and its run names the folder.
func (r *PersonsRoots) refuseUncoverable(ctx context.Context, root string) error {
	if r == nil {
		return nil
	}
	root = filepath.Clean(root)
	r.look(root)
	r.coverable()
	r.mu.Lock()
	var cause string
	if i := r.index(root); i >= 0 {
		e := r.roots[i]
		if e.dir.exists() {
			cause = e.cover
			if _, why := coverableRoot(e); why != "" && why != errNothingToCover {
				cause = why
			}
		}
	}
	r.mu.Unlock()
	if cause == "" || onePersonServer(ctx) {
		return nil
	}
	r.logf("sessions: a home was not used: this host cannot hide the people's homes in its root from other programs", "root", root, "cause", cause)
	return errUncoverableRoot(root, cause)
}

// errUncoverableRoot refuses a launch that would keep, or be given, a home in root, which this host
// cannot cover for the other children (cause).
func errUncoverableRoot(root, cause string) error {
	return &runErr{http.StatusBadGateway, fmt.Sprintf(
		"this server cannot hide the people's homes in %s from other people's programs (%s), so no home is kept there and the session was not started; "+
			"an administrator gives the engine the right to mount on that folder (on SELinux, its type: restorecon -R on it), or retires the profile", root, cause)}
}

// homeInUncoveredRoot is the first root of list a grant of spec lies in: on a server of several
// people that child is refused (errUncoverableRoot), and every other child starts.
func homeInUncoveredRoot(spec LaunchSpec, policy confine.Policy, list []uncoveredRoot) (uncoveredRoot, bool) {
	for _, u := range list {
		for _, g := range launchGrants(spec, policy) {
			if pathWithin(g, u.root) {
				return u, true
			}
		}
	}
	return uncoveredRoot{}, false
}

// personsRootsOf is every PersonsRoots a child of spec is covered with: the engine's (the
// spec's) and the process's, once each.
func personsRootsOf(spec LaunchSpec) []*PersonsRoots {
	var out []*PersonsRoots
	for _, r := range []*PersonsRoots{spec.PersonsRoots, processPersonsRoots.Load()} {
		if r != nil && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// usesAccountsRoot names the accounts root's persons folder and git-trust folder and makes them,
// as the root is bound.
func (m *Module) usesAccountsRoot() {
	if m.accountsRoot == "" {
		return
	}
	if root := m.personsRoot(); root != "" {
		if err := m.persons.name(root, personsEntryDepth, func() error {
			_, err := m.makePrivateAccountDir(accounthome.PersonsDir)
			return err
		}); err != nil {
			m.warnf("sessions: the persons folder of the accounts root could not be made; a session that keeps a home there is not started until it is", "folder", root, "error", err.Error())
		}
	}
	if root := m.gitTrustRoot(); root != "" {
		if err := m.persons.name(root, personsEntryDepth, func() error {
			_, err := m.makePrivateAccountDir(accounthome.GitTrustRootDir)
			return err
		}); err != nil {
			m.warnf("sessions: the git-trust folder of the accounts root could not be made; a terminal that reads accepted Git repositories is not started until it is", "folder", root, "error", err.Error())
		}
	}
}

// personsRoot is the accounts root's persons folder, or "" when this engine has no accounts root.
func (m *Module) personsRoot() string {
	if m.accountsRoot == "" {
		return ""
	}
	canonical, err := plannedAccountRoot(m.accountsRoot)
	if err != nil {
		return ""
	}
	return filepath.Join(canonical, accounthome.PersonsDir)
}

// gitTrustRoot is the accounts root's git-trust folder, or "" when this engine has no accounts root.
func (m *Module) gitTrustRoot() string {
	if m.accountsRoot == "" {
		return ""
	}
	canonical, err := plannedAccountRoot(m.accountsRoot)
	if err != nil {
		return ""
	}
	return filepath.Join(canonical, accounthome.GitTrustRootDir)
}

// namedPersonsRoot is the persons folder under the HOME an administrator named for prof, where
// each launcher's home on it is kept (ownerHomes), or "" when sessions on prof keep nobody's home
// there for anybody else to find: a profile that is one person's own (only its owner runs on
// it, in that HOME itself), a retired one (nothing launches on it; its people's homes left the
// HOME when it was retired: retirePersonsHomes), one whose HOME the product made.
func (m *Module) namedPersonsRoot(prof ProviderProfile) string {
	if prof.OwnerRef != "" || prof.State == ProfileRetired {
		return ""
	}
	return m.personsFolderOf(prof)
}

// personsFolderOf is the persons folder under prof's named HOME, whoever owns prof and whatever
// its state, or "" when prof has no named key-backed HOME.
func (m *Module) personsFolderOf(prof ProviderProfile) string {
	if !namedKeyHome(prof) {
		return ""
	}
	return m.namedHomePersonsDir(prof)
}

// namedHomePersonsDir is <HOME>/.persons for any non-product, non-managed profile with an
// absolute named UserHome, regardless of its current AuthSource or State: used to keep any
// existing people's homes under <HOME>/.persons retired and covered even after a profile retires
// or switches away from managed_injection.
func (m *Module) namedHomePersonsDir(prof ProviderProfile) string {
	if prof.UserHome == "" || !filepath.IsAbs(prof.UserHome) || m.productProfileHome(prof) || prof.HomeMode == AccountHomeManaged {
		return ""
	}
	return filepath.Join(prof.UserHome, accounthome.PersonsDir)
}

// keeperOf is prof as a keeper of its HOME's persons folder.
func keeperOf(prof ProviderProfile) *rootKeeper {
	return &rootKeeper{tenant: prof.Tenant, ref: prof.Ref, name: prof.DisplayName, home: prof.UserHome}
}

// namePersonsRootOf names and makes the persons folder of the HOME an administrator named for
// prof, if it has one: when the profile is saved, at start for every stored one, and when a
// launch resolves it.
func (m *Module) namePersonsRootOf(prof ProviderProfile) {
	root := m.namedPersonsRoot(prof)
	if root == "" {
		return
	}
	m.namePersonsFolder(prof, root)
}

// namePersonsFolder names root, prof's HOME's persons folder, and makes it.
func (m *Module) namePersonsFolder(prof ProviderProfile, root string) {
	if err := m.persons.nameFor(root, personsEntryDepth, func() error {
		_, err := makePrivateDirUnder(prof.UserHome, accounthome.PersonsDir)
		return err
	}, keeperOf(prof)); err != nil {
		m.warnf("sessions: the persons folder of a provider profile's named HOME could not be made; a session that keeps a home there is not started until it is",
			"profile", prof.Ref, "folder", root, "error", err.Error())
	}
	m.persons.nameHome(prof.UserHome, keeperOf(prof))
}

// startPersonsRoots readies the roots of people's homes at start, before any child: a restore that
// put the data directory elsewhere moves the homes the store names first (restored_homes.go), so
// the roots are named from the rows as they are now and none at the path the backup was taken
// from; the homes folders are made (MakeHomesFolders); the people's homes a retired shared profile left in its HOME move out of it
// (persons_homes.go); then every stored named HOME's persons folder is named, covered from the
// first child.
func (m *Module) startPersonsRoots(ctx context.Context) {
	m.relocateRestoredHomes(ctx)
	m.MakeHomesFolders()
	m.retireStoredPersonsHomes(ctx)
	m.nameStoredPersonsRoots(ctx)
}

// nameStoredPersonsRoots names the persons folder of every stored profile's named HOME on this
// node, at start and before any child: an engine upgraded from a release that made them on
// demand has them covered from its first child. Any retired profile or profile switched away from
// managed_injection whose <HOME>/.persons still holds entries keeps its persons folder named
// until it is empty (retirePersonsHomes).
func (m *Module) nameStoredPersonsRoots(ctx context.Context) {
	m.eachStoredProfile(ctx, "named HOMEs", func(tenant model.TenantID, prof ProviderProfile) {
		if prof.OwnerRef == "" && (prof.State == ProfileRetired || prof.AuthSource != AuthSourceManagedInjection) {
			if root := m.namedHomePersonsDir(prof); root != "" && personsDirHasEntries(root) {
				m.namePersonsFolder(prof, root)
			}
			return
		}
		m.namePersonsRootOf(prof)
		m.noteNamedProfileHome(tenant, prof)
	})
}

// eachStoredProfile calls visit with every stored profile of this node's environment, in every
// tenant this engine serves; what cannot be read is logged as about what.
func (m *Module) eachStoredProfile(ctx context.Context, what string, visit func(model.TenantID, ProviderProfile)) {
	if m.Data == nil || m.rt.ApprovalRecoveryTenants == nil {
		return
	}
	env, err := m.localEnvironment()
	if err != nil {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(ctx)
	if err != nil {
		m.warnf("sessions: the provider profiles' "+what+" could not be read: the tenants cannot be listed; each is read when a launch resolves it", "err", redactErr(err))
		return
	}
	for _, tenant := range tenants {
		q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env)}, Limit: accountNamePageSize}
		for {
			profiles, page, err := m.ListProfiles(ctx, tenant, "", q)
			if err != nil {
				m.warnf("sessions: a tenant's provider profiles could not be read for their "+what+"; each is read when a launch resolves it",
					"tenant", tenant.String(), "err", redactErr(err))
				break
			}
			for _, prof := range profiles {
				visit(tenant, prof)
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			q.Cursor = page.Cursor
		}
	}
}

// launch starts spec on runner with the engine's persons roots. Every runner launch of the
// engine goes through it, so that no tool starts in a home another server's sessions use
// (leaderGate): not for a list of models or to read a stored conversation either. Those two enter
// the gate first, so that the end of this server's turn waits for them too.
func (m *Module) launch(ctx context.Context, runner Runner, spec LaunchSpec) (Process, error) {
	if err := m.rt.leads.refusal(); err != nil {
		return nil, err
	}
	spec.PersonsRoots = m.persons
	return runner.Launch(ctx, spec)
}

// confinedCommand builds spec's confined command with the engine's persons roots: a child the
// engine starts itself (a terminal, an SFTP session, the engine's git) goes through it.
func (m *Module) confinedCommand(ctx context.Context, pr *procRunner, spec *LaunchSpec) (*exec.Cmd, []EnvVar, confine.State, func(), error) {
	spec.PersonsRoots = m.persons
	return pr.command(ctx, spec)
}

// uncoveredRoot is a root of people's homes a child cannot have covered, and why.
type uncoveredRoot struct{ root, cause string }

// personsCover is the cover of every root of people's homes for a confined child of spec, each
// keeping the one entry the child's grants are in, or nothing when none are; and the roots it
// cannot cover, with their cause. A root whose directory does not exist holds nothing to hide and
// is left out. A child whose grants reach a root above one entry, or two entries of one, is
// refused.
func personsCover(spec LaunchSpec, policy confine.Policy, roots []personsRootEntry) ([]confine.DirIsolate, []uncoveredRoot, error) {
	grants := launchGrants(spec, policy)
	// A named HOME is covered whole, keeping the child's own entry of a persons folder in it,
	// unless a grant of the child lies in it outside every named HOME's persons folder (the
	// HOME's owner's session runs in the HOME itself): that child keeps the HOME, and only its
	// persons folder is covered. A launcher's home under a HOME named inside another lies in that
	// inner HOME's persons folder, so it makes nobody the outer HOME's owner. A HOME covered
	// whole inside another one covered whole goes with the outer one, and so does every other
	// root inside it.
	var homePersons []string
	for _, root := range roots {
		if resolved, why := coverableRoot(root); root.home && why == "" {
			homePersons = append(homePersons, filepath.Join(resolved, accounthome.PersonsDir))
		}
	}
	owns := func(home string) bool {
		return slices.ContainsFunc(grants, func(g string) bool {
			return pathWithin(g, home) && !slices.ContainsFunc(homePersons, func(p string) bool { return pathWithin(g, p) })
		})
	}
	var whole []string
	for _, root := range roots {
		if resolved, why := coverableRoot(root); root.home && why == "" && !owns(resolved) {
			whole = append(whole, resolved)
		}
	}
	// One cover per folder as it really is: two names of one folder are one cover.
	var out []confine.DirIsolate
	var uncovered []uncoveredRoot
	seen, named := map[string]bool{}, map[string]bool{}
	for _, root := range roots {
		if named[root.path] {
			continue
		}
		named[root.path] = true
		resolved, why := coverableRoot(root)
		if why == "" && (root.home && owns(resolved) || slices.ContainsFunc(whole, func(h string) bool { return h != resolved && pathWithin(resolved, h) })) {
			continue
		}
		if why == "" && root.cover != "" {
			if id, ct := identityAndCtimeOf(root.path); root.dir == id && root.ctime == ct {
				why = root.cover
			}
		}
		switch {
		case why == errNothingToCover:
			continue
		case why != "":
			uncovered = append(uncovered, uncoveredRoot{root.path, why})
			continue
		}
		if seen[resolved] {
			continue
		}
		seen[resolved] = true
		keep, err := personsKeep(resolved, root.depth, grants)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, confine.DirIsolate{Root: resolved, Keep: keep})
	}
	slices.SortFunc(out, func(a, b confine.DirIsolate) int { return strings.Compare(a.Root, b.Root) })
	return out, uncovered, nil
}

// errNothingToCover is what coverableRoot answers for a root that holds nothing: its path leads to no
// directory.
const errNothingToCover = "nothing"

// coverableRoot is root as it really is, or why it cannot be covered: errNothingToCover when
// nothing is there to hide (no directory at its path; it is made when a launch keeps a home in
// it, and counts as named then).
func coverableRoot(root personsRootEntry) (string, string) {
	resolved, err := filepath.EvalSymlinks(root.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errNothingToCover
	}
	if err != nil {
		return "", "it could not be resolved: " + err.Error()
	}
	info, err := os.Stat(resolved)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errNothingToCover
	}
	if err != nil {
		return "", "it could not be resolved: " + err.Error()
	}
	if !info.IsDir() {
		return "", errNothingToCover
	}
	return resolved, ""
}

// uncoveredReason is the confinement reason of a child the roots in list could not be covered
// for.
func uncoveredReason(list []uncoveredRoot) string {
	var parts []string
	for _, u := range list {
		parts = append(parts, fmt.Sprintf("people's homes in the persons folder %s remain reachable by path (%s); no new home is kept there on a server of several people", u.root, u.cause))
	}
	return strings.Join(parts, "; ")
}

// errUncoveredPersons refuses a child the roots in list could not be covered for, where the
// server's administrator requires full confinement (OLIVARES_SESSION_CONFINEMENT=required).
func errUncoveredPersons(list []uncoveredRoot) error {
	var parts []string
	for _, u := range list {
		parts = append(parts, fmt.Sprintf("people's homes in the persons folder %s could not be hidden (%s)", u.root, u.cause))
	}
	return &runErr{http.StatusBadGateway, fmt.Sprintf(
		"this server could not hide other people's homes from this child (%s), and it requires full confinement (%s=required); the child was not started", strings.Join(parts, "; "), SessionConfinementEnv)}
}

// launchGrants are the paths a confined child is given: its folder and working directory, and
// every directory or file its policy and judged grants name. A file stands for its directory.
// Held handles and (Dev, Ino)-pinned paths are kept verbatim without re-resolving symlinks so
// a TOCTOU symlink swap cannot redirect personsCover or personsKeep.
func launchGrants(spec LaunchSpec, policy confine.Policy) []string {
	judged := map[string]bool{}
	if spec.ConfinementFolder != nil {
		judged[filepath.Clean(spec.ConfinementFolder.Name())] = true
	}
	for _, f := range spec.ConfinementFiles {
		if f != nil {
			judged[filepath.Clean(f.Name())] = true
		}
	}
	for _, rf := range spec.ConfinementReadFiles {
		if rf.Path != "" {
			judged[filepath.Clean(rf.Path)] = true
		}
	}
	for _, rf := range spec.ConfinementJudgedDirs {
		if rf.Path != "" {
			judged[filepath.Clean(rf.Path)] = true
		}
	}
	for _, rf := range spec.ConfinementJudgedHomes {
		if rf.Path != "" {
			judged[filepath.Clean(rf.Path)] = true
		}
	}
	var out []string
	add := func(p string, file, exact bool) {
		if p == "" || !filepath.IsAbs(p) {
			return
		}
		clean := filepath.Clean(p)
		if exact || judged[clean] {
			p = clean
		} else {
			p = resolvedPath(p)
		}
		if file {
			p = filepath.Dir(p)
		}
		out = append(out, p)
	}
	add(spec.Dir, false, false)
	if spec.ConfinementFolder != nil {
		add(spec.ConfinementFolder.Name(), false, true)
	}
	for _, f := range spec.ConfinementFiles {
		if f != nil {
			add(f.Name(), false, true)
		}
	}
	for _, list := range [][]string{policy.ReadWrite, policy.ReadOnly, policy.Sealed, spec.ConfinementSealedTrees, spec.ConfinementNoDelete} {
		for _, p := range list {
			add(p, false, false)
		}
	}
	for _, rf := range spec.ConfinementReadFiles {
		add(rf.Path, true, true)
	}
	for _, rf := range spec.ConfinementJudgedDirs {
		add(rf.Path, false, true)
	}
	for _, rf := range spec.ConfinementJudgedHomes {
		add(rf.Path, false, true)
	}
	return out
}

// writableGrants are the directories a confined child may change: its policy's writable grants
// and its held folder unless the policy gives that folder read-only.
func writableGrants(spec LaunchSpec, policy confine.Policy) []string {
	var out []string
	for _, p := range policy.ReadWrite {
		if filepath.IsAbs(p) {
			out = append(out, resolvedPath(p))
		}
	}
	if spec.ConfinementFolder != nil {
		folder := resolvedPath(spec.ConfinementFolder.Name())
		if !slices.ContainsFunc(policy.ReadOnly, func(p string) bool { return resolvedPath(p) == folder }) {
			out = append(out, folder)
		}
	}
	return out
}

// grantAboveRoot is a writable grant of a child that holds a root of people's homes: the child
// could move the root aside, and the homes in it with it, where no cover is.
type grantAboveRoot struct {
	grant   string
	root    string
	keepers []rootKeeper
}

// grantsAboveRoots are the roots of people's homes a writable grant of spec holds, strictly above
// each root (a grant that is a root, or lies in one, is personsKeep's).
func grantsAboveRoots(spec LaunchSpec, policy confine.Policy, roots []personsRootEntry) []grantAboveRoot {
	var out []grantAboveRoot
	grants := writableGrants(spec, policy)
	for _, root := range roots {
		if root.home {
			continue // a grant above a named HOME is above its persons folder, a root of its own
		}
		for _, g := range grants {
			if pathWithin(root.path, g) && resolvedPath(root.path) != g {
				out = append(out, grantAboveRoot{grant: g, root: root.path, keepers: root.keepers})
				break
			}
		}
	}
	return out
}

// aboveRootClause says what one grant above a root holds, for a refusal and a run's reason.
func aboveRootClause(a grantAboveRoot) string {
	if len(a.keepers) == 0 {
		return fmt.Sprintf("the folder %s holds %s, where this server keeps each person's own homes", a.grant, a.root)
	}
	var who []string
	for _, k := range a.keepers {
		who = append(who, fmt.Sprintf("the provider profile %q (%s, HOME %s)", k.name, k.ref, k.home))
	}
	return fmt.Sprintf("the folder %s holds %s, where %s keeps each person's own home", a.grant, a.root, strings.Join(who, " and "))
}

// errGrantAboveRoots refuses, on a server of several people, a child whose writable folder holds a
// root of people's homes: it could move those homes aside, where other people's programs reach
// them. The way out is the administrator's: retire the profile, whose people's homes then leave
// its HOME (retirePersonsHomes), and add it again with a HOME outside the folders people work in.
func errGrantAboveRoots(list []grantAboveRoot) error {
	var parts []string
	for _, a := range list {
		parts = append(parts, aboveRootClause(a))
	}
	return &runErr{http.StatusConflict, fmt.Sprintf(
		"%s; a program given that folder could move those homes where other people's programs reach them, so on a server of several people it was not started. "+
			"An administrator retires that provider profile (its people's homes then move to this server's data directory) and, if it is still needed, adds it again with a HOME outside the folders people work in; olivares doctor lists every such profile",
		strings.Join(parts, "; "))}
}

// grantsAboveRootsReason is the confinement reason of a child on a server of one person whose
// writable folder holds a root of people's homes.
func grantsAboveRootsReason(list []grantAboveRoot) string {
	var parts []string
	for _, a := range list {
		parts = append(parts, aboveRootClause(a))
	}
	return strings.Join(parts, "; ") + "; from two people on, a program given that folder is not started until an administrator retires that provider profile or the HOME lies outside the folder"
}

// errPersonsGrant refuses a child whose grants would show it more than one entry of a root of
// people's homes (depth: personsEntryDepth for a persons folder, homeEntryDepth for a homes
// folder).
func errPersonsGrant(root string, depth int) error {
	if depth == homeEntryDepth {
		return &runErr{http.StatusConflict, fmt.Sprintf(
			"this child would be given more of the homes folder %s than one home in it, so it was not started", root)}
	}
	return &runErr{http.StatusConflict, fmt.Sprintf(
		"this child would be given more of the persons folder %s than one person's own entry, so it was not started", root)}
}

// personsKeep is the entry of root (depth directories down: <tenant>/<entry> in a persons folder)
// holding every grant under it, or "" when none lies there: the deepest directory they share,
// never above that entry.
func personsKeep(root string, depth int, grants []string) (string, error) {
	var under []string
	for _, g := range grants {
		if pathWithin(g, root) {
			under = append(under, resolvedPath(g))
		}
	}
	if len(under) == 0 {
		return "", nil
	}
	keep := under[0]
	for _, g := range under[1:] {
		for !pathWithin(g, keep) {
			keep = filepath.Dir(keep)
		}
	}
	rel, err := filepath.Rel(root, keep)
	if err != nil || rel == "." || strings.Count(filepath.ToSlash(rel), "/")+1 < depth {
		return "", errPersonsGrant(root, depth)
	}
	return keep, nil
}
