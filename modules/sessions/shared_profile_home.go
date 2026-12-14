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
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// shared_profile_home.go keeps each person's tool state to themselves on a provider profile
// the organization shares.
//
// A key-backed profile (its credential is injected at launch; its homes hold no login) has
// one HOME the product made for it, <profile homes root>/<ref>, with the tool's configuration
// home inside. Every session on it was given that HOME read-write, so everyone assigned the
// profile shared one tool state: OpenCode's database, Claude Code's and Codex's transcripts,
// each session's tool inputs and outputs. All sessions run as one OS user, so the boundary
// between people is each session's confinement, and it granted them the same directory.
//
// Now a session on such a profile runs in its launcher's own home for that profile, beside the
// person's own home under the accounts root (accounthome.Person.ProfileHomeRelative), private
// (0700) and kept across sessions and restarts; it alone is granted. The run stores that home
// in its snapshot, so a resume, a transcript read, a move and a handoff use the same one. A
// launch no person made (an agent's work, a credential with no account) gets a home of its own
// the same way (accounthome.LauncherProfileHomeRelative). A key-backed profile whose HOME an
// administrator named gets the same per-launcher directory under that named HOME instead
// (makePrivateDirUnder), and the named HOME itself is granted to nobody. A person's own
// account keeps its homes: they are already theirs. A profile on the tool's own login is a
// subscription seat, one person's (provider_profile_seat.go): its login lives in the
// configuration home, and a copy per person would hand every session the organization's login.
//
// The profile's own homes stay, empty: nothing launches in them. At start the engine moves
// what sessions left in them out of every session's reach (retireSharedProfileHomes).

// homeOwner is whose home a session on a shared profile runs in: a person's account, or for
// a launch no person made, its agent or its credential.
type homeOwner struct {
	user  string // the launcher's account id
	other string // "agent:<ref>" or "actor:<actor>" when no account launched it
}

// ownerOf is the owner of a launch by actor with credential, driven by agent: the account,
// as launched reads it, else the agent, else the actor.
func ownerOf(actor, actorKind, agent string, credential auth.QueuedCredential) homeOwner {
	if id := credential.UserID; !id.IsZero() {
		return homeOwner{user: id.String()}
	}
	if user := auth.PersonRefFromActor(actor).User; user != "" {
		return homeOwner{user: user}
	}
	if agent == "" && actorKind == model.ActorAgent {
		agent = actor
	}
	if agent != "" {
		return homeOwner{other: "agent:" + agent}
	}
	if actor != "" {
		return homeOwner{other: "actor:" + actor}
	}
	return homeOwner{}
}

// launchHomeOwner is the owner of the launch p.
func launchHomeOwner(p CreateRunParams) homeOwner {
	return ownerOf(p.Actor, p.ActorKind, p.AgentRef, p.queuedCredential)
}

// runHomeOwner is the owner of the stored run rec: who launched it (runLauncher), else its
// agent, else the actor its claim names.
func runHomeOwner(rec model.Record) homeOwner {
	if user := runLauncher(rec).User; user != "" {
		return homeOwner{user: user}
	}
	if agent := rec.String(colRunAgentRef); agent != "" {
		return homeOwner{other: "agent:" + agent}
	}
	if actor := rec.String(colClaimHolder); actor != "" {
		return homeOwner{other: "actor:" + actor}
	}
	return homeOwner{}
}

// errNoHomeOwner refuses a launch on a shared profile that names nobody to keep its tool state.
var errNoHomeOwner = forbiddenErr("a session on a shared provider profile runs in its launcher's own home, and this launch names no launcher")

// errSharedHomeRetired refuses to continue a run stored on a profile's shared home.
var errSharedHomeRetired = &runErr{http.StatusConflict,
	"this session ran in the provider profile's shared home, which every person's session on that profile could read; " +
		"it was retired so that each person's sessions keep their own, and the session cannot continue there. Start a new session"}

// productProfileHome reports whether prof's HOME is the one the product made for it
// (<profile homes root>/<ref>, managedProfileHomes), which the upgrade may retire; a HOME an
// administrator named is theirs, and only a directory under it is ever given to a session.
func (m *Module) productProfileHome(prof ProviderProfile) bool {
	if m.profileHomesRoot == "" || !validProfileRef(prof.Ref) {
		return false
	}
	own, err := filepath.EvalSymlinks(filepath.Join(m.profileHomesRoot, prof.Ref))
	return err == nil && own == prof.UserHome
}

// sharedHome reports whether sessions on prof run in their launcher's own home: a key-backed
// profile with the product's homes, launched by someone other than its owner.
func (m *Module) sharedHome(prof ProviderProfile, owner homeOwner) bool {
	if prof.AuthSource == AuthSourceAccountHome {
		return false // the login is the configuration home (own-login profiles)
	}
	if prof.OwnerRef != "" && prof.OwnerRef == owner.user {
		return false
	}
	return m.productProfileHome(prof) || namedKeyHome(prof)
}

// namedKeyHome reports a key-backed profile whose homes an administrator named when it was
// made (config_home and user_home): it is shared like the product's own, and each launcher's
// home is a directory under that named HOME (ownerHomes). A profile with no authorized source
// (a legacy Claude profile on the host's credential) keeps its named homes.
func namedKeyHome(prof ProviderProfile) bool {
	return prof.AuthSource == AuthSourceManagedInjection && prof.UserHome != ""
}

// ownerHomeRelative is owner's home for profile ref under the accounts root.
func ownerHomeRelative(tenant model.TenantID, owner homeOwner, ref string) (string, error) {
	switch {
	case owner.user != "":
		return accounthome.Person{Tenant: tenant.String(), User: owner.user}.ProfileHomeRelative(ref)
	case owner.other != "":
		return accounthome.LauncherProfileHomeRelative(tenant.String(), owner.other, ref)
	}
	return "", errNoHomeOwner
}

// ownerHomes returns owner's homes for prof: HOME, and the tool's configuration directory
// inside it, as managedProfileHomes lays out a profile's. With create, every directory is made
// private through one handle on the accounts root (makePrivateAccountDir); without, the paths
// are only named, for proving a stored snapshot.
func (m *Module) ownerHomes(tenant model.TenantID, prof ProviderProfile, owner homeOwner, create bool) (configHome, userHome string, err error) {
	home, err := ownerHomeRelative(tenant, owner, prof.Ref)
	if err != nil {
		return "", "", homeNameErr(err)
	}
	return m.homesAt(prof, home, m.underNamedHome(prof), create)
}

// homeNameErr is the refusal of a home that cannot be named for its launcher.
func homeNameErr(err error) error {
	if errors.Is(err, accounthome.ErrComponent) {
		return errNoHomeOwner
	}
	return err
}

// underNamedHome reports a profile whose HOME an administrator named: the homes the product
// makes for its launchers are directories under that HOME, not under the accounts root.
func (m *Module) underNamedHome(prof ProviderProfile) bool {
	return !m.productProfileHome(prof) && prof.HomeMode != AccountHomeManaged
}

// homesAt returns the HOME at home (a path under a persons folder) and prof's tool's
// configuration directory inside it: under the HOME an administrator named for prof when
// named, else under the accounts root. With create every directory is made private.
func (m *Module) homesAt(prof ProviderProfile, home string, named, create bool) (configHome, userHome string, err error) {
	rel, ok := standardConfigDir(prof.Driver)
	if !ok {
		return "", "", badRequest("config_home and user_home are required for this driver")
	}
	config := filepath.ToSlash(filepath.Join(home, rel))
	var abs string
	switch {
	case named:
		// An administrator named the profile's HOME: each launcher's home is under it, and
		// every directory made there is the owner's only.
		if create {
			abs, err = makePrivateDirUnder(prof.UserHome, config)
		} else {
			abs = filepath.Join(prof.UserHome, filepath.FromSlash(config))
		}
	case m.accountsRoot == "":
		return "", "", &runErr{http.StatusServiceUnavailable,
			"this server has no accounts root, where each person's own home on a shared provider profile is kept, so the session was not started"}
	case create:
		abs, err = m.makePrivateAccountDir(config)
	default:
		canonical, perr := plannedAccountRoot(m.accountsRoot)
		if perr != nil {
			return "", "", ErrAccountsRootUnavailable
		}
		abs = filepath.Join(canonical, filepath.FromSlash(config))
	}
	if err != nil {
		m.warnf("sessions: a launcher's own home on a shared provider profile could not be made", "profile", prof.Ref, "error", err.Error())
		return "", "", &runErr{http.StatusServiceUnavailable,
			"your own home on this provider profile could not be prepared, so the session was not started; an administrator finds the cause in the server log"}
	}
	return abs, strings.TrimSuffix(abs, string(filepath.Separator)+rel), nil
}

// makePrivateDirUnder makes rel under base, a HOME an administrator named, through one handle on
// base without following a link: every directory it makes or finds there must be a real
// directory, is the owner's only (0700), and base must still be the directory it opened.
func makePrivateDirUnder(base, rel string) (string, error) {
	root, err := os.OpenRoot(base)
	if err != nil {
		return "", fmt.Errorf("the named home cannot be opened: %w", err)
	}
	defer root.Close()
	parts := strings.Split(rel, "/")
	for i := range parts {
		name := filepath.Join(parts[:i+1]...)
		if err := ensureAccountDir(root, name, accounthome.HomeMode); err != nil {
			return "", fmt.Errorf("%s could not be made: %w", name, err)
		}
		if err := root.Chmod(name, accounthome.HomeMode); err != nil {
			return "", fmt.Errorf("%s could not be made private: %w", name, err)
		}
	}
	held, err := root.Stat(".")
	if err != nil {
		return "", err
	}
	if named, err := os.Lstat(base); err != nil || !os.SameFile(held, named) {
		return "", fmt.Errorf("the named home moved while %s was made", rel)
	}
	return filepath.Join(base, filepath.FromSlash(rel)), nil
}

// sessionHomes is the snapshot a session of owner runs under on prof: snap, the profile's own,
// or on a shared profile owner's own homes for it, made when missing. Before anything is made
// the root of people's homes it lies in (the accounts root's persons folder, or a named HOME's)
// is made and named, so it is one of the roots every confined child started from then on has
// covered; a home is not used in a root this host cannot cover, on a server of several people,
// nor in one that a child still running does not have covered (persons_cover.go).
func (m *Module) sessionHomes(ctx context.Context, tenant model.TenantID, prof ProviderProfile, snap ProviderHomeSnapshot, owner homeOwner) (ProviderHomeSnapshot, error) {
	if !m.sharedHome(prof, owner) {
		// Its own homes may lie in a homes folder (profile-homes, tool-logins): a folder this host
		// cannot cover (a stale SELinux label) refuses this launch alone, with the way out.
		for _, home := range []string{snap.UserHome, snap.ConfigHome} {
			for _, root := range m.persons.within(home) {
				if err := m.persons.refuseUncoverable(ctx, root); err != nil {
					return ProviderHomeSnapshot{}, err
				}
			}
		}
		return snap, nil
	}
	m.usesAccountsRoot()
	m.namePersonsRootOf(prof)
	if _, planned, err := m.ownerHomes(tenant, prof, owner, false); err == nil {
		for _, root := range m.persons.within(planned) {
			if err := m.persons.refuseUncoverable(ctx, root); err != nil {
				return ProviderHomeSnapshot{}, err
			}
		}
		if err := m.persons.admit(ctx, planned); err != nil {
			return ProviderHomeSnapshot{}, err
		}
	}
	configHome, userHome, err := m.ownerHomes(tenant, prof, owner, true)
	if err != nil {
		return ProviderHomeSnapshot{}, err
	}
	snap.ConfigHome, snap.UserHome = configHome, userHome
	return snap, nil
}

// provenRunHomes proves the homes a stored snapshot names against its profile: the profile's
// own, on a shared profile its launcher's own for it, or the home of the one session run
// (shared_profile_home_session.go). A run stored on the shared home is refused (errSharedHomeRetired),
// never given it again; any other mismatch is an unproven home.
func (m *Module) provenRunHomes(tenant model.TenantID, prof ProviderProfile, stored ProviderHomeSnapshot, owner homeOwner, run string) error {
	if prof.Driver != stored.Driver || prof.EnvironmentRef != stored.EnvironmentRef {
		return errUnprovenRunHome
	}
	if m.storedInSessionHome(tenant, prof, stored, owner, run) {
		if err := revalidateHome("config_home", stored.ConfigHome); err != nil {
			return err
		}
		return revalidateHome("user_home", stored.UserHome)
	}
	if !m.sharedHome(prof, owner) {
		if prof.ConfigHome != stored.ConfigHome || prof.UserHome != stored.UserHome {
			return errUnprovenRunHome
		}
		return nil
	}
	if stored.UserHome == prof.UserHome || stored.ConfigHome == prof.ConfigHome {
		return errSharedHomeRetired
	}
	configHome, userHome, err := m.ownerHomes(tenant, prof, owner, false)
	if err != nil {
		return err
	}
	if stored.ConfigHome != configHome || stored.UserHome != userHome {
		return errUnprovenRunHome
	}
	if err := revalidateHome("config_home", stored.ConfigHome); err != nil {
		return err
	}
	return revalidateHome("user_home", stored.UserHome)
}

// errUnprovenRunHome refuses a run whose stored homes are not what its profile gives it.
var errUnprovenRunHome = &runErr{http.StatusConflict, "the run's persisted home does not match its profile; refusing to continue on an unproven home"}

// makePrivateAccountDir makes rel under the accounts root through one handle on it, without
// following a link: the persons and tenant directories may be passed through (ParentMode);
// every directory below them is private (HomeMode), and an existing one is made private again.
// It returns rel's absolute path.
func (m *Module) makePrivateAccountDir(rel string) (string, error) {
	if m.accountsRoot == "" {
		return "", ErrAccountsRootUnavailable
	}
	canonical, err := plannedAccountRoot(m.accountsRoot)
	if err != nil {
		return "", fmt.Errorf("the accounts root cannot be resolved: %w", err)
	}
	root, err := openAccountRoot(m.accountsRoot, canonical)
	if err != nil {
		return "", fmt.Errorf("the accounts root cannot be opened: %w", err)
	}
	defer root.Close()
	parts := strings.Split(rel, "/")
	for i := range parts {
		name := filepath.Join(parts[:i+1]...)
		mode := accounthome.ParentMode
		if i >= 2 {
			mode = accounthome.HomeMode
		}
		if err := ensureAccountDir(root, name, mode); err != nil {
			return "", fmt.Errorf("%s could not be made: %w", name, err)
		}
		if mode == accounthome.HomeMode {
			if err := root.Chmod(name, mode); err != nil {
				return "", fmt.Errorf("%s could not be made private: %w", name, err)
			}
		}
	}
	if err := verifyAccountRoot(root, m.accountsRoot, canonical); err != nil {
		return "", fmt.Errorf("the accounts root moved while %s was made: %w", rel, err)
	}
	return filepath.Join(canonical, filepath.FromSlash(rel)), nil
}

// retiredProfileHomesDir is where retireSharedProfileHomes moves a shared profile home's tool
// state: beside the profile homes, under a name no profile reference takes, private, and
// granted to no session.
const retiredProfileHomesDir = ".retired"

// auditSharedHomeRetired is the audit action of one retirement.
const auditSharedHomeRetired = "sessions.provider_profile.shared_home_retired"

// retireSharedProfileHomes runs at start, once per profile: a shared profile's home (one
// sharedHome gives its launchers their own) that holds anything beyond its empty directories is
// moved, whole, to <profile homes root>/.retired/<ref> (0700), the profile gets an empty home
// again, and one audit record names the profile and where its state went. Nothing is deleted.
// A profile already retired is left as it is. A tenant or a profile that cannot be read or
// moved is logged and tried again at the next start.
func (m *Module) retireSharedProfileHomes(ctx context.Context) {
	if m.profileHomesRoot == "" || m.Data == nil || m.rt.ApprovalRecoveryTenants == nil {
		return
	}
	env, err := m.localEnvironment()
	if err != nil {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(ctx)
	if err != nil {
		m.warnf("sessions: the shared provider profile homes could not be retired: the tenants cannot be listed; the next start tries again", "err", redactErr(err))
		return
	}
	for _, tenant := range tenants {
		q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env)}, Limit: accountNamePageSize}
		for {
			profiles, page, err := m.ListProfiles(ctx, tenant, "", q)
			if err != nil {
				m.warnf("sessions: the shared provider profile homes of a tenant could not be read; the next start tries again",
					"tenant", tenant.String(), "err", redactErr(err))
				break
			}
			for _, prof := range profiles {
				if err := m.retireSharedProfileHome(ctx, tenant, prof); err != nil {
					m.warnf("sessions: a shared provider profile home could not be retired; no session is given it, and the next start tries again",
						"profile", prof.Ref, "err", redactErr(err))
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			q.Cursor = page.Cursor
		}
	}
}

// retireSharedProfileHome retires one profile's shared home (retireSharedProfileHomes).
func (m *Module) retireSharedProfileHome(ctx context.Context, tenant model.TenantID, prof ProviderProfile) error {
	if prof.OwnerRef != "" || !m.sharedHome(prof, homeOwner{}) || !m.productProfileHome(prof) {
		return nil // a person's own profile's home is theirs; a named home is the administrator's
	}
	rel, ok := standardConfigDir(prof.Driver)
	if !ok || !strings.HasPrefix(prof.ConfigHome, prof.UserHome+string(filepath.Separator)) {
		return nil
	}
	retired := filepath.Join(m.profileHomesRoot, retiredProfileHomesDir)
	dest := filepath.Join(retired, prof.Ref)
	if _, err := os.Lstat(dest); err == nil {
		return nil // retired already
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	empty, err := onlyEmptyDirs(prof.UserHome, strings.Split(rel, string(filepath.Separator)))
	if err != nil || empty {
		return err
	}
	if err := os.Mkdir(retired, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if info, err := os.Lstat(retired); err != nil || !info.IsDir() {
		return fmt.Errorf("the retired homes directory is not a directory")
	}
	if err := os.Chmod(retired, 0o700); err != nil {
		return err
	}
	if err := os.Rename(prof.UserHome, dest); err != nil {
		return err
	}
	if err := os.Chmod(dest, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(prof.ConfigHome, 0o700); err != nil {
		return fmt.Errorf("the profile's empty home could not be made again: %w", err)
	}
	if err := os.Chmod(prof.UserHome, 0o700); err != nil {
		return err
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: orSystem(""), ActorKind: orSystemKind(""),
			Action: auditSharedHomeRetired, TargetKind: providerProfileKind, TargetID: prof.ID,
			Meta: map[string]any{"profile_ref": prof.Ref, "retired_to": dest},
		})
		if err == nil && event.Seq == 0 {
			return errors.New("the retirement of a shared provider profile home was not recorded")
		}
		return err
	})
}

// onlyEmptyDirs reports whether dir holds nothing but the chain of directories chain (the
// tool's configuration directory, made with the profile), each empty but for the next.
func onlyEmptyDirs(dir string, chain []string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	switch {
	case len(entries) == 0:
		return true, nil
	case len(chain) == 0 || len(entries) > 1 || entries[0].Name() != chain[0] || !entries[0].IsDir():
		return false, nil
	}
	return onlyEmptyDirs(filepath.Join(dir, chain[0]), chain[1:])
}

// noteNamedProfileHome tells an administrator, in the log, of a HOME named for the shared profile
// prof that still holds more than its persons folder and the tool's configuration directory made
// with the profile, each empty: what sessions kept there for everyone before each person had a
// home of their own. It has no one owner, so it is not moved; no session is given it, and every
// confined child has the HOME covered whole (personsCover).
func (m *Module) noteNamedProfileHome(tenant model.TenantID, prof ProviderProfile) {
	if m.namedPersonsRoot(prof) == "" {
		return
	}
	rel, ok := standardConfigDir(prof.Driver)
	if !ok {
		return
	}
	entries, err := os.ReadDir(prof.UserHome)
	if err != nil {
		return // a HOME that is not there holds nothing; one the engine cannot read, no session reads either
	}
	chain := strings.Split(rel, string(filepath.Separator))
	for _, e := range entries {
		switch {
		case e.Name() == accounthome.PersonsDir:
			continue
		case e.Name() == chain[0] && e.IsDir():
			if empty, err := onlyEmptyDirs(filepath.Join(prof.UserHome, chain[0]), chain[1:]); err == nil && empty {
				continue
			}
		}
		m.warnf("sessions: a HOME an administrator named for a shared provider profile still holds what sessions kept there for everyone "+
			"before each person had a home of their own; it has no one owner, so it was not moved, no session is given it and no "+
			"confined child sees it; an administrator moves it out of that HOME or removes it",
			"tenant", tenant.String(), "profile", prof.Ref, "home", prof.UserHome, "entry", e.Name())
		return
	}
}
