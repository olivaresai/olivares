// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package accounthome is the naming rule of a provider account's home: where
// the homes of a node live, which directory one account's home is, what a
// reader of an account is shown instead of the absolute path, and which
// components are refused before any of them reaches a filesystem call.
//
// It is pure on purpose. It opens nothing, creates nothing and stats nothing:
// it turns identities into relative paths and refuses the ones it cannot turn
// into a path safely. The module beside it does the filesystem work, through
// os.Root, and then asks the profile plane's own canonicalHome what the finished
// directory really is — there is exactly one home resolver and this package is
// not it.
//
// ⛔ A NAME IS NOT PART OF A PATH. An account's home is kept under the stable
// tuple of its tenant, its execution environment and its account reference. A
// name is a label an operator may change, so keeping it out of the path is what
// makes a rename a rename and not a move; and two tenants, or two environments,
// that happen to choose the same name never meet in one directory.
package accounthome

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
)

// Home modes: who made the home, which decides who may archive or recreate it.
const (
	// ModeManaged is a home the product built under the accounts root.
	ModeManaged = "managed"
	// ModeAdopted is a home the operator already had, somewhere of their own
	// choosing. It has no path under the accounts root, and the product never
	// archives or recreates it.
	ModeAdopted = "adopted"
)

// The directories of one account's home, and the tree a build happens in.
const (
	// ConfigDir holds the driver's own configuration state.
	ConfigDir = "config"
	// UserDir is the HOME the launched child runs under. It is kept apart from
	// ConfigDir so a driver's state and its user home are never one directory.
	UserDir = "home"
	// StagingDir is where a home is built before it is published. It starts with
	// a dot, which no component this package accepts may do, so no account's
	// custody can ever be confused with it.
	StagingDir = ".staging"
	// PersonsDir holds one home per person beside the accounts' homes: the HOME
	// that person's terminal runs under. It starts with a dot for the same reason
	// as StagingDir: no account's custody can ever be confused with it.
	PersonsDir = ".persons"
	// GitTrustRootDir holds each person's accepted Git repositories beside the accounts'
	// homes and outside PersonsDir (Person.GitTrustRelative), so a session's terminal
	// (whose HOME is a session entry of PersonsDir) reads its person's accepted
	// repositories without ever reaching two entries of PersonsDir. It starts with a dot
	// for the same reason as StagingDir and PersonsDir.
	GitTrustRootDir = ".git-trust"
	// LaunchersDir holds, beside a person's own home, the launchers the engine writes for
	// the tools that person's own terminal runs on their own accounts (Person.LaunchersRelative).
	// They are the engine's: the person's shell runs them and does not write them, and the
	// engine writes nothing in a person's home.
	LaunchersDir = "own-logins"
	// GitTrustDir holds a person's accepted Git repositories (an internal design note (not shipped)) under
	// GitTrustRootDir/<tenant>/<user>/GitTrustDir: the engine alone writes it, the
	// person's terminal reads it.
	GitTrustDir = "git-trust"
	// ProfileHomesDir holds, beside a person's own home, the HOME of that person's sessions
	// on each provider profile that is not their own account (Person.ProfileHomeRelative):
	// a profile the organization shares keeps each person's tool state apart.
	ProfileHomesDir = "profile-homes"
	// launcherPrefix starts the directory that holds the homes of a launcher that is not a
	// person, an agent or a credential with no account (LauncherProfileHomeRelative).
	launcherPrefix = ".launcher-"
	// sessionHomePrefix starts the directory that holds what is one session's alone: the
	// home of the person's terminals opened from it (Person.SessionHomeRelative), and the
	// session's own home on its provider profile when it is handed a value its launcher's
	// other sessions are not (Person.SessionProfileHomeRelative).
	sessionHomePrefix = ".session-"
	// accountsDir is what the accounts root is called under a data directory.
	accountsDir = "accounts"
)

// The file modes of the tree.
const (
	// HomeMode is private to the owner: a home, and the account directory that
	// holds one, are readable by nobody else.
	HomeMode fs.FileMode = 0o700
	// StagingMode is the same, because a half-built home is no more public than
	// a finished one.
	StagingMode fs.FileMode = 0o700
	// ParentMode permits traversal for other Unix users, not directory listing.
	// The service UID owns it and CAN list it; provider accounts share that UID.
	ParentMode fs.FileMode = 0o711
)

// maxComponent bounds one path component. It is well above every identity this
// package is handed and well below any filesystem's own limit.
const maxComponent = 255

var (
	// ErrRoot is wrapped by every refusal of an accounts root.
	ErrRoot = errors.New("unusable accounts root")
	// ErrComponent is wrapped by every refusal of a path component.
	ErrComponent = errors.New("unusable account home component")
	// ErrMode is wrapped when a home mode is not one this package knows.
	ErrMode = errors.New("unknown account home mode")
)

// Root reports the directory a node keeps its account homes under.
//
// A deployment that states its own root gets that root: the layer that
// configured it knows something the data directory does not — on an appliance,
// for instance, that account homes must sit outside the system snapshot so a
// rollback does not rewind a login. Every other node derives the root from its
// data directory, so one backup unit covers the store and the homes together.
//
// Both forms must be absolute. A relative root would be resolved against
// whatever directory the process happened to start in, which is the one answer
// that is never correct.
func Root(dataDir, configured string) (string, error) {
	if p := strings.TrimSpace(configured); p != "" {
		return absoluteRoot("the configured accounts root", p)
	}
	if p := strings.TrimSpace(dataDir); p != "" {
		base, err := absoluteRoot("the data directory", p)
		if err != nil {
			return "", err
		}
		return filepath.Join(base, accountsDir), nil
	}
	return "", fmt.Errorf("%w: this node states neither a data directory nor an accounts root", ErrRoot)
}

func absoluteRoot(what, p string) (string, error) {
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: %s contains a control character", ErrRoot, what)
		}
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%w: %s %q is not an absolute path", ErrRoot, what, p)
	}
	return filepath.Clean(p), nil
}

// Custody is the tuple an account's home is kept under for the whole life of
// the account. Every field is an identity the product minted or resolved, never
// a label an operator may change.
type Custody struct {
	// Tenant is the tenant the account belongs to.
	Tenant string
	// Environment is the execution environment whose node holds the directory.
	Environment string
	// AccountRef is the account's own reference, which is its profile's.
	AccountRef string
}

// Relative returns the account's home directory under the accounts root. It is
// the ONLY form of the path a reader of an account is shown: it says which
// directory the home is without saying where on the node the root sits.
func (c Custody) Relative() (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	return path.Join(c.Tenant, c.Environment, c.AccountRef), nil
}

// ParentRelative returns the directory an account's home sits in: one per
// tenant and execution environment. Mode 0711 restricts listing by other Unix
// users, not by provider accounts running as the shared service UID.
func (c Custody) ParentRelative() (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	return path.Join(c.Tenant, c.Environment), nil
}

// ConfigRelative returns the account's configuration home.
func (c Custody) ConfigRelative() (string, error) { return c.under(ConfigDir) }

// UserRelative returns the account's user home.
func (c Custody) UserRelative() (string, error) { return c.under(UserDir) }

func (c Custody) under(dir string) (string, error) {
	rel, err := c.Relative()
	if err != nil {
		return "", err
	}
	return path.Join(rel, dir), nil
}

func (c Custody) validate() error {
	if err := component("the tenant", c.Tenant); err != nil {
		return err
	}
	if err := component("the execution environment", c.Environment); err != nil {
		return err
	}
	return component("the account reference", c.AccountRef)
}

// Person is the tuple one person's own home is kept under: the tenant and the
// person's user id, both identities the product minted, never a name.
type Person struct {
	Tenant string
	User   string
}

// HomeRelative returns the person's home under the accounts root:
// PersonsDir/<tenant>/<user>/UserDir. A person in two tenants has two homes.
func (p Person) HomeRelative() (string, error) {
	if err := component("the tenant", p.Tenant); err != nil {
		return "", err
	}
	if err := component("the person", p.User); err != nil {
		return "", err
	}
	return path.Join(PersonsDir, p.Tenant, p.User, UserDir), nil
}

// LaunchersRelative returns the directory of the person's own-login launchers:
// PersonsDir/<tenant>/<user>/LaunchersDir, beside the person's own home and never inside it.
func (p Person) LaunchersRelative() (string, error) {
	home, err := p.HomeRelative()
	if err != nil {
		return "", err
	}
	return path.Join(path.Dir(home), LaunchersDir), nil
}

// GitTrustRelative returns the directory of the person's accepted Git repositories:
// GitTrustRootDir/<tenant>/<user>/GitTrustDir, under a sibling root beside PersonsDir so a
// session's terminal (whose HOME is a session entry of PersonsDir) reads it without ever
// reaching two entries of PersonsDir.
func (p Person) GitTrustRelative() (string, error) {
	if err := component("the tenant", p.Tenant); err != nil {
		return "", err
	}
	if err := component("the person", p.User); err != nil {
		return "", err
	}
	return path.Join(GitTrustRootDir, p.Tenant, p.User, GitTrustDir), nil
}

// ProfileHomeRelative returns the HOME of the person's sessions on the provider profile
// profile: PersonsDir/<tenant>/<user>/ProfileHomesDir/<profile>, beside the person's own home
// and never inside it, so neither their terminal nor another person's session is given it.
func (p Person) ProfileHomeRelative(profile string) (string, error) {
	home, err := p.HomeRelative()
	if err != nil {
		return "", err
	}
	if err := component("the provider profile", profile); err != nil {
		return "", err
	}
	return path.Join(path.Dir(home), ProfileHomesDir, profile), nil
}

// LauncherProfileHomeRelative returns the HOME of the sessions on the provider profile
// profile that a launcher who is not a person starts (an agent, a credential with no
// account): PersonsDir/<tenant>/.launcher-<digest>/ProfileHomesDir/<profile>. The digest is
// of the launcher's identity, so each has its own, and its leading dot keeps it apart from
// every person's directory.
func LauncherProfileHomeRelative(tenant, launcher, profile string) (string, error) {
	if err := component("the tenant", tenant); err != nil {
		return "", err
	}
	if launcher == "" || strings.ContainsFunc(launcher, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("%w: the launcher is empty or holds a control character", ErrComponent)
	}
	if err := component("the provider profile", profile); err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(launcher))
	return path.Join(PersonsDir, tenant, launcherPrefix+hex.EncodeToString(digest[:]), ProfileHomesDir, profile), nil
}

// SessionHomeRelative returns the home of the person's terminals opened from the
// session session: PersonsDir/<tenant>/.session-<digest>/UserDir, beside the
// person's own home and never inside it. The digest is of the person and the
// session together, so each pair has its own, and its leading dot keeps it apart
// from every person's directory, whose name never starts with one (component).
// It has the same depth as a person's own home, so it is typed as one.
func (p Person) SessionHomeRelative(session string) (string, error) {
	if _, err := p.HomeRelative(); err != nil {
		return "", err
	}
	if err := component("the session", session); err != nil {
		return "", err
	}
	// Neither name holds a control character (component), so NUL separates them.
	digest := sha256.Sum256([]byte(p.User + "\x00" + session))
	return path.Join(PersonsDir, p.Tenant, sessionHomePrefix+hex.EncodeToString(digest[:]), UserDir), nil
}

// IsSessionEntry reports whether name is a session's entry of a persons folder: the directory
// that holds what is one session's alone (SessionHomeRelative, SessionProfileHomeRelative).
func IsSessionEntry(name string) bool {
	return len(name) > len(sessionHomePrefix) && strings.HasPrefix(name, sessionHomePrefix)
}

// SessionProfileHomeRelative returns the HOME of one session of the person on the provider
// profile profile, for a session that is handed a value its other sessions on that profile
// are not: PersonsDir/<tenant>/.session-<digest>/ProfileHomesDir/<profile>, in the entry that
// holds the home of the session's terminals (SessionHomeRelative) and beside it, so it is
// typed and covered as the person's own home for the profile is (ProfileHomeRelative) and
// leaves with the person as that entry does, or earlier with its session.
func (p Person) SessionProfileHomeRelative(session, profile string) (string, error) {
	home, err := p.SessionHomeRelative(session)
	if err != nil {
		return "", err
	}
	if err := component("the provider profile", profile); err != nil {
		return "", err
	}
	return path.Join(path.Dir(home), ProfileHomesDir, profile), nil
}

// LauncherSessionProfileHomeRelative returns the HOME of one session on the provider profile
// profile that a launcher who is not a person started:
// PersonsDir/<tenant>/.session-<digest>/ProfileHomesDir/<profile>. The digest is of the
// launcher's identity and the session together, as a person's is of the person and the session.
func LauncherSessionProfileHomeRelative(tenant, launcher, session, profile string) (string, error) {
	if _, err := LauncherProfileHomeRelative(tenant, launcher, profile); err != nil {
		return "", err
	}
	if err := component("the session", session); err != nil {
		return "", err
	}
	// Neither name holds a control character, so NUL separates them.
	digest := sha256.Sum256([]byte(launcher + "\x00" + session))
	return path.Join(PersonsDir, tenant, sessionHomePrefix+hex.EncodeToString(digest[:]), ProfileHomesDir, profile), nil
}

// Staging returns the directory one build works in, named by the identity of
// that build and of no other. The identity is never reused, so a cleanup can
// only ever reach what its own operation made.
func Staging(operation string) (string, error) {
	if err := component("the build identity", operation); err != nil {
		return "", err
	}
	return path.Join(StagingDir, operation), nil
}

// RelativeFor is what an account of the given home mode shows a reader.
//
// A managed home is the product's own directory under the accounts root, so it
// has a relative path. An adopted home is the operator's directory somewhere
// else entirely: there is no path under the accounts root to show, and the
// answer is nothing at all rather than a guess.
func RelativeFor(mode string, c Custody) (string, error) {
	switch mode {
	case ModeManaged:
		return c.Relative()
	case ModeAdopted:
		return "", nil
	default:
		return "", fmt.Errorf("%w: %q is neither %s nor %s", ErrMode, mode, ModeManaged, ModeAdopted)
	}
}

// component refuses everything that could make a joined path mean something
// other than one directory inside the tree it was joined into.
//
// The execution-environment reference is why this is not paranoia: the profile
// plane accepts every printable character in it except ':' and '|', so '/',
// '\' and ".." all reach this package, and a component starting with '.' could
// name the staging tree itself. The refusal happens here, once, rather than in
// each caller that remembers to check.
func component(what, s string) error {
	if s == "" {
		return fmt.Errorf("%w: %s is empty", ErrComponent, what)
	}
	if len(s) > maxComponent {
		return fmt.Errorf("%w: %s is longer than %d bytes", ErrComponent, what, maxComponent)
	}
	if s == "." || s == ".." {
		return fmt.Errorf("%w: %s is a relative reference and not a name", ErrComponent, what)
	}
	if strings.HasPrefix(s, ".") {
		return fmt.Errorf("%w: %s starts with a dot, which only this package's own directories may do", ErrComponent, what)
	}
	for _, r := range s {
		switch {
		case r < 0x20, r == 0x7f:
			return fmt.Errorf("%w: %s contains a control character", ErrComponent, what)
		case r == '/', r == '\\':
			return fmt.Errorf("%w: %s contains a path separator, so it names more than one directory", ErrComponent, what)
		}
	}
	return nil
}
