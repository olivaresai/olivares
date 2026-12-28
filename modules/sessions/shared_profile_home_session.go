// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// shared_profile_home_session.go keeps a value handed to one session in that session.
//
// A tool writes what its session holds into its own files while it runs: its conversation, its
// history, its copies of edited files. Every session a launcher starts on a provider profile
// runs in one home (shared_profile_home.go), so those files are in reach of the launcher's
// other sessions there. What every session of that home is handed alike (the profile's
// provider credential, its package registry tokens) adds nothing by that. A value handed to
// one launch does: a secret an administrator attached, a repository read credential, a managed
// credential, a variable of the server's environment an administrator forwarded
// (handedOwnValues). The mask at the session's end (tool_files_mask.go) closes what is left
// behind; it cannot close the time the session runs.
//
// The rule: a value handed to one session never reaches another session through a tool home.
//
//   - A launch handed such a value runs in a home of its own for the profile, made at launch
//     as its launcher's own is, in the session's entry of the persons folder
//     (accounthome.Person.SessionProfileHomeRelative). It is typed, covered and private as
//     the launcher's own, the run stores it in its snapshot, and every later launch and read
//     of the run proves that home (provenRunHomes). It stays with the session and leaves when
//     the session is deleted (retireSessionHome) or with the person, as their other homes do.
//   - Where the home cannot be the session's own, because the tool's sign-in lives in it (a
//     profile on the tool's own login) or a conversation the launch continues does, the
//     sessions running in one home are all handed the same values: a launch handed others
//     waits for them to end, and says so (homeUses).

// handedOwnValues names what the launch p hands its session that its launcher's other
// sessions on the profile are not handed: each secret an administrator attached, the
// repository whose read credential it gets, each managed credential and each forwarded
// variable of the server's environment. It is "" for a launch handed none. A secret granted
// to the launcher is not one: its value stays in the server (session_secret_door.go). Two
// launches with the same answer are handed the same values.
func handedOwnValues(p CreateRunParams) string {
	var names []string
	for _, ref := range p.SecretEnv {
		names = append(names, "secret\x00"+ref.Env+"\x00"+ref.Secret)
	}
	if p.GitRead != "" {
		names = append(names, "repository\x00"+p.GitRead)
	}
	for _, name := range p.Credentials {
		names = append(names, "credential\x00"+name)
	}
	for _, name := range p.EnvAllow {
		names = append(names, "environment\x00"+name)
	}
	slices.Sort(names)
	return strings.Join(slices.Compact(names), "\n")
}

// sessionHomeRelative is the home of owner's one session run on the profile ref, under a
// persons folder.
func sessionHomeRelative(tenant model.TenantID, owner homeOwner, run, ref string) (string, error) {
	switch {
	case owner.user != "":
		return accounthome.Person{Tenant: tenant.String(), User: owner.user}.SessionProfileHomeRelative(run, ref)
	case owner.other != "":
		return accounthome.LauncherSessionProfileHomeRelative(tenant.String(), owner.other, run, ref)
	}
	return "", errNoHomeOwner
}

// sessionHomePossible reports whether a session of owner on prof can run in a home of its
// own: the product lays the tool's home out itself (standardConfigDir), and the tool's sign-in
// does not live in the home, because the session already runs in a home the product made for
// its launcher (sharedHome) or the profile's credential is injected at launch. A profile on
// the tool's own login, and one with no authorized source, keep their sign-in in the home.
func (m *Module) sessionHomePossible(prof ProviderProfile, owner homeOwner) bool {
	if _, ok := standardConfigDir(prof.Driver); !ok {
		return false
	}
	if m.sharedHome(prof, owner) {
		return true
	}
	return prof.AuthSource == AuthSourceManagedInjection && m.accountsRoot != ""
}

// sessionOwnHomes returns the homes of owner's one session run on prof, laid out as the
// launcher's own are (ownerHomes): under the HOME an administrator named for a shared profile
// when named, else under the accounts root, never inside a home another session runs in.
func (m *Module) sessionOwnHomes(tenant model.TenantID, prof ProviderProfile, owner homeOwner, run string, named, create bool) (configHome, userHome string, err error) {
	home, err := sessionHomeRelative(tenant, owner, run, prof.Ref)
	if err != nil {
		return "", "", homeNameErr(err)
	}
	return m.homesAt(prof, home, named, create)
}

// storedInSessionHome reports whether stored names the homes of owner's one session run on
// prof: the ones settleSessionHome made for it, under the accounts root or under the HOME an
// administrator named for the profile.
func (m *Module) storedInSessionHome(tenant model.TenantID, prof ProviderProfile, stored ProviderHomeSnapshot, owner homeOwner, run string) bool {
	if run == "" {
		return false
	}
	for _, named := range []bool{false, true} {
		if named && (prof.UserHome == "" || !m.underNamedHome(prof)) {
			continue
		}
		configHome, userHome, err := m.sessionOwnHomes(tenant, prof, owner, run, named, false)
		if err == nil && stored.ConfigHome == configHome && stored.UserHome == userHome {
			return true
		}
	}
	return false
}

// ranInSessionHome reports whether the stored run rec ran in a home of its own: its snapshot
// names the home sessionHomeRelative gives that run of its launcher on its profile.
func ranInSessionHome(tenant model.TenantID, rec model.Record) bool {
	stored := storedProfileSnapshot(rec)
	if stored.ProfileID == "" || stored.UserHome == "" {
		return false
	}
	rel, err := sessionHomeRelative(tenant, runHomeOwner(rec), rec.String(colRunRef), stored.ProfileID)
	return err == nil && strings.HasSuffix(filepath.ToSlash(stored.UserHome), "/"+rel)
}

// settleSessionHome settles where the new session run of the launch p keeps its tool's state,
// once what the launch hands it is known and before anything durable names its home. A launch
// handed a value of its own gets a home of its own when the profile's home can be one; any
// other launch on this node enters the home it was resolved to (homeUses.enter), and is
// refused while a session handed anything else runs there. The hold it returns is released
// when the session ends, or by the caller when the launch does not start one.
func (m *Module) settleSessionHome(ctx context.Context, tenant model.TenantID, run string, p *CreateRunParams) (*homeHold, error) {
	if p.ProviderHome == nil || p.RunOn != "" {
		return nil, nil
	}
	values := handedOwnValues(*p)
	// A launch that continues a conversation of its launcher's home has to run where that
	// conversation is.
	if values != "" && p.ImportConversationID == "" {
		prof, err := m.GetProfile(launchConfig(ctx), tenant, p.ProviderProfileRef)
		if err != nil {
			return nil, err
		}
		owner := launchHomeOwner(*p)
		if m.sessionHomePossible(prof, owner) {
			named := m.sharedHome(prof, owner) && m.underNamedHome(prof)
			// The root the home lies in is one every confined child has covered, as for the
			// launcher's own (sessionHomes): named before anything is made in it, and not
			// used while a child that still runs was started before it was named.
			m.namePersonsRootOf(prof)
			if _, planned, perr := m.sessionOwnHomes(tenant, prof, owner, run, named, false); perr == nil {
				if err := m.persons.admit(ctx, planned); err != nil {
					return nil, err
				}
			}
			configHome, userHome, err := m.sessionOwnHomes(tenant, prof, owner, run, named, true)
			if err != nil {
				return nil, err
			}
			snap := *p.ProviderHome
			snap.ConfigHome, snap.UserHome = configHome, userHome
			p.ProviderHome = &snap
			return nil, nil
		}
	}
	return m.rt.homes.enter(*p.ProviderHome, run, values)
}

// enterStoredHome enters the home the stored run rec continues in for its launch p: nothing
// to hold in a home of its own, else the home its snapshot names, with what this launch hands
// it (settleSessionHome).
func (m *Module) enterStoredHome(tenant model.TenantID, rec model.Record, p CreateRunParams) (*homeHold, error) {
	if p.ProviderHome == nil || p.RunOn != "" || ranInSessionHome(tenant, rec) {
		return nil, nil
	}
	return m.rt.homes.enter(*p.ProviderHome, rec.String(colRunRef), handedOwnValues(p))
}

// SessionHomeLeft is the home of its own a deleted session's tool kept its files in, when the
// deletion left it on disk, and why. The deletion answers it (omitting Path for non-admin callers
// to minimize host-layout disclosure), and its record keeps the full path for the administrator
// (sessions.run.deleted: home_left, home_left_reason).
type SessionHomeLeft struct {
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

// sessionHomeUnproven is why a deletion leaves a home it cannot prove the session's own.
const sessionHomeUnproven = "it is under no folder this server can prove holds it (the provider profile was deleted, or the home it names was changed, since the session started), so it was left as it is. " + sessionHomeLeftHolds

// sessionHomeLeftHolds says what a session's own home a deletion left holds, and what to do.
const sessionHomeLeftHolds = "It holds the tool's files of that session alone (its conversation, and what the session was handed), and no other session runs in it, so leaving it is safe; an administrator who no longer needs that conversation removes the folder"

// retireSessionHome removes the home of its own that the session rec, being deleted, kept its
// tool's state in (settleSessionHome): a session that is gone is resumed by nobody. It goes by the
// retirement that removes a removed person's homes (retirePersonHomesInDomain), under the
// root the row is proven against: the accounts root, or the HOME an administrator named for
// its profile. Only the session's homes on its profile go; the home of its terminals, in the
// same entry of the persons folder, stays as it did. A home that cannot be proven, or that cannot
// be removed, is left and answered with why: the session is deleted all the same, and its
// deletion's record names the home for the administrator.
func (m *Module) retireSessionHome(ctx context.Context, tenant model.TenantID, rec model.Record) *SessionHomeLeft {
	if !ranInSessionHome(tenant, rec) {
		return nil
	}
	run, stored, owner := rec.String(colRunRef), storedProfileSnapshot(rec), runHomeOwner(rec)
	rel, err := sessionHomeRelative(tenant, owner, run, stored.ProfileID)
	if err != nil {
		return nil
	}
	// The profile says whether an administrator named its HOME. One that is gone leaves the
	// accounts root, where naming the home needs the tool alone.
	prof, err := m.GetProfile(launchConfig(ctx), tenant, stored.ProfileID)
	if err != nil {
		prof = ProviderProfile{Ref: stored.ProfileID, Driver: stored.Driver}
	}
	root := ""
	for _, named := range []bool{false, true} {
		if named && (prof.UserHome == "" || !m.underNamedHome(prof)) || !named && m.accountsRoot == "" {
			continue
		}
		if _, userHome, herr := m.sessionOwnHomes(tenant, prof, owner, run, named, false); herr != nil || userHome != stored.UserHome {
			continue
		}
		if root = m.accountsRoot; named {
			root = prof.UserHome
		}
	}
	if root == "" {
		m.warnf("sessions: a deleted session's own tool home is under no root this server can prove, and was left", "run_ref", run, "home", stored.UserHome)
		return &SessionHomeLeft{Path: stored.UserHome, Reason: sessionHomeUnproven}
	}
	// The session's entry of the persons folder goes with the home when the home is all it
	// holds; the home of the session's terminals, kept in the same entry, is not removed here.
	retire := path.Dir(rel)
	if names, lerr := namesUnder(root, path.Dir(retire)); lerr == nil && len(names) == 1 && names[0] == accounthome.ProfileHomesDir {
		retire = path.Dir(retire)
	}
	if err := retirePersonHomesInDomain(root, []string{retire}); err != nil {
		m.warnf("sessions: a deleted session's own tool home could not be removed", "run_ref", run, "home", stored.UserHome, "error", err.Error())
		return &SessionHomeLeft{Path: stored.UserHome, Reason: "it could not be removed (the server log names the cause), so it was left as it is. " + sessionHomeLeftHolds}
	}
	return nil
}

// namesUnder lists the directory rel under root through one handle on root, following no link
// out of it.
func namesUnder(root, rel string) ([]string, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	dir, err := r.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	return dir.Readdirnames(-1)
}

// homeUses is the sessions running in each tool home that is not one session's own, with what
// each is handed. It is this process's, like the live runs: a session that is not running
// holds nothing.
type homeUses struct {
	mu   sync.Mutex
	runs map[string]map[string]*homeHold // home → run → its place
}

// homeHold is one session's place in a home, until it is released.
type homeHold struct {
	uses      *homeUses
	home, run string
	// paths are the home's HOME and configuration home: a session in another home that holds
	// or lies in either of them reaches the tool's files here too (homesMeet).
	paths  []string
	values string // handedOwnValues of the launch
	kept   bool
}

// handedValueKinds names, in a refusal, what a launch can hand one session alone.
const handedValueKinds = "(a secret an administrator attached, a repository credential, a managed credential or a variable of the server's environment)"

// errOwnValueHomeInUse refuses a launch handed a value of its own in a home where sessions
// handed anything else run.
var errOwnValueHomeInUse = conflictErr("this session is handed a value of its own " + handedValueKinds +
	", and it runs in the home the sessions on this provider profile share, because the tool's sign-in or the conversation it continues is kept there. " +
	"It starts only while every session running there is handed the same, so that none reads the value from the tool's files. " +
	"Stop the others or wait for them to end, then start it again")

// errHomeHeldForOwnValue refuses a launch in a home where a session handed a value of its own runs.
var errHomeHeldForOwnValue = conflictErr("a session that was handed a value of its own " + handedValueKinds +
	" is running in the home the sessions on this provider profile share, where the tool keeps its sign-in or the conversation that session continues. " +
	"Until it ends, only sessions handed the same start there, so that none reads the value from the tool's files. " +
	"Stop it or wait for it to end, then start this session again")

// canEnter checks read-only whether run handed values may enter the home snap names without
// recording a hold (used by Tier-2 switch dry_run and pre-stop validation).
func (u *homeUses) canEnter(snap ProviderHomeSnapshot, run, values string) error {
	if snap.UserHome == "" && snap.ConfigHome == "" {
		return nil
	}
	home, paths := homeKeyAndPaths(snap)
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.conflictLocked(home, paths, run, values)
}

func homeKeyAndPaths(snap ProviderHomeSnapshot) (string, []string) {
	home := snap.UserHome + "\x00" + snap.ConfigHome
	var paths []string
	for _, p := range []string{snap.UserHome, snap.ConfigHome} {
		if p != "" {
			paths = append(paths, filepath.Clean(p))
		}
	}
	return home, paths
}

func (u *homeUses) conflictLocked(home string, paths []string, run, values string) error {
	for key, runs := range u.runs {
		for other, held := range runs {
			if other == run || held.values == values || (key != home && !homesMeet(held.paths, paths)) {
				continue
			}
			if values != "" {
				return errOwnValueHomeInUse
			}
			return errHomeHeldForOwnValue
		}
	}
	return nil
}

// enter gives run a place in the home snap names, handed values: refused while a session
// handed anything else runs there, or in another home that holds or lies in this one's HOME or
// configuration home (two profiles an administrator pointed at one HOME, or at one login).
func (u *homeUses) enter(snap ProviderHomeSnapshot, run, values string) (*homeHold, error) {
	if snap.UserHome == "" && snap.ConfigHome == "" {
		return nil, nil
	}
	home, paths := homeKeyAndPaths(snap)
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := u.conflictLocked(home, paths, run, values); err != nil {
		return nil, err
	}
	if u.runs == nil {
		u.runs = map[string]map[string]*homeHold{}
	}
	if u.runs[home] == nil {
		u.runs[home] = map[string]*homeHold{}
	}
	hold := &homeHold{uses: u, home: home, run: run, paths: paths, values: values}
	u.runs[home][run] = hold
	return hold, nil
}

// homesMeet reports whether a path of a equals or lies in a path of b, or the other way round.
func homesMeet(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y || liesIn(x, y) || liesIn(y, x) {
				return true
			}
		}
	}
	return false
}

// keep hands the hold to the session that started: only its end releases it now.
func (h *homeHold) keep() *homeHold {
	if h != nil {
		h.kept = true
	}
	return h
}

// releaseUnkept gives the place back when the launch started no session.
func (h *homeHold) releaseUnkept() {
	if h != nil && !h.kept {
		h.release()
	}
}

// release gives the session's place in its home back. A second release, or one after a later
// launch of the same session took the place again, changes nothing.
func (h *homeHold) release() {
	if h == nil {
		return
	}
	h.uses.mu.Lock()
	defer h.uses.mu.Unlock()
	if h.uses.runs[h.home][h.run] != h {
		return
	}
	delete(h.uses.runs[h.home], h.run)
	if len(h.uses.runs[h.home]) == 0 {
		delete(h.uses.runs, h.home)
	}
}
