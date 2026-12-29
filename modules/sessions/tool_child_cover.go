// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/driverfacts"
	coreegress "github.com/olivaresai/olivares/core/egress"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// ToolChildOwner says on whose behalf a child outside the sessions runner runs a tool.
type ToolChildOwner int

const (
	// ServerToolChild is a child the server starts for one of its people: a tool's login, its
	// sign-in status, a provider probe, a model list, the version probe of an install or a
	// detection, the local Ollama.
	ServerToolChild ToolChildOwner = iota
	// HostAdministratorToolChild is a child of a command an administrator runs on the host
	// itself (the olivares command line: `agent tool install`, `agent tool detect`), with that
	// administrator's own rights. It is no person's program, and the process that runs it has no
	// count of the server's people.
	HostAdministratorToolChild
)

// ErrToolChildNotWalled refuses a tool child on a server of two or more people whose host
// cannot keep it from the other people's homes.
var ErrToolChildNotWalled = errors.New("the tool was not started")

// ConfinedToolCommand builds a child that runs a tool outside the sessions runner (what names it
// in a refusal: "a tool's login, sign-in check, probe or version check", "a terminal"), confined by
// policy like a session's child, and with the same cover of the folders of people's homes
// (personsCover): the persons folder and the homes folders of the data directory dataDir, and
// the roots this process names (UsePersonsRoots), hold, in its view, only the one
// entry its grants lie in; another person's homes do not exist for it.
//
// A ServerToolChild is counted in PersonsRoots while it runs (so a directory registered or replaced
// after it started is not used until it ends), and the returned release function is idempotent and
// must be called on start error or after the child exits.
//
// On a server of two or more people (UseServerPeople; a count that cannot be read, or none named,
// is more than one) a host that cannot confine the child, gives it no read-only mounts, or cannot cover those folders, refuses
// it: the error wraps ErrToolChildNotWalled and names the cause and the remedy. A server of one
// person runs it as before, and the state's reason names what this host cannot give. A host
// administrator's command (HostAdministratorToolChild) runs as before too.
func ConfinedToolCommand(ctx context.Context, owner ToolChildOwner, what, dataDir string, policy confine.Policy, program string, args ...string) (*exec.Cmd, confine.State, func(), error) {
	return ConfinedToolCommandInDomain(ctx, owner, what, dataDir, policy, "", program, args...)
}

// ConfinedToolCommandInDomain is ConfinedToolCommand with the SELinux domain the program's exec
// enters on a host that enforces the Olivares policy (confine.CommandWithExecDomain): a person's
// shell names confine.TerminalDomain, which the policy lets it enter from the engine; "" names none,
// as ConfinedToolCommand. Off the policy the domain changes nothing.
func ConfinedToolCommandInDomain(ctx context.Context, owner ToolChildOwner, what, dataDir string, policy confine.Policy, domain, program string, args ...string) (*exec.Cmd, confine.State, func(), error) {
	if owner == HostAdministratorToolChild && confine.Probe().Mode == confine.ModeLandlock {
		// The engine checks the host's read-only mounts when it starts; this process is not the engine
		// and checks here, on the same directory. What it meets, the child's own launch says.
		if info, err := os.Stat(dataDir); err == nil && info.IsDir() {
			_ = checkRestReadOnly(dataDir)
		}
	}
	cmd, state, err := toolChildCommand(ctx, policy, domain, program, args...)
	noteSessionMounts()
	if err != nil {
		return nil, state, nil, err
	}
	if state.Mode != confine.ModeLandlock {
		if owner != HostAdministratorToolChild && !onePersonServer(ctx) {
			return nil, state, nil, fmt.Errorf("%w: this server cannot confine %s (%s), and with more than one person on it the tool would run with the engine's rights beside every person's homes; enable Landlock on the engine host and run olivares doctor (session-confinement)", ErrToolChildNotWalled, what, state.Reason)
		}
		return cmd, state, func() {}, nil
	}
	if owner != HostAdministratorToolChild {
		if refusal := SeveralPeopleNeedReadOnlyMounts(ctx); refusal != "" {
			return nil, state, nil, fmt.Errorf("%w: %s was not started: %s", ErrToolChildNotWalled, what, refusal)
		}
	}
	reason, release, err := coverPeoplesHomes(ctx, cmd, LaunchSpec{PersonsRoots: dataDirRoots(dataDir)}, policy, owner == HostAdministratorToolChild, what)
	if err != nil {
		return nil, state, nil, err
	}
	state.Reason = joinReasons(state.Reason, reason)
	return cmd, state, release, nil
}

// ToolChildNetwork is the network of its own a tool child runs in (WallToolChild): the
// organization's network, never this server's loopback, addresses, metadata services or Unix
// sockets, as a session's. A nil one is a child that keeps this server's network.
type ToolChildNetwork struct {
	ready   func() error
	release func()
	preview string
}

// Ready waits, after the child was started, until its network stands. On an error the child has not
// run its tool, and its caller ends it.
func (n *ToolChildNetwork) Ready() error {
	if n == nil {
		return nil
	}
	return toolNetworkErr(n.ready())
}

// toolNetworkErr is err, why a tool child has no network of its own, as the refusal of that child.
func toolNetworkErr(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: a network of its own could not be set up: %w", ErrToolChildNotWalled, err)
}

// Release ends the network. The caller calls it on a start error or once the child has exited.
func (n *ToolChildNetwork) Release() {
	if n != nil {
		n.release()
	}
}

// Dial connects to address, a loopback host:port of the child's own network, which nothing else on
// this server reaches: where a tool's login waits for its callback.
func (n *ToolChildNetwork) Dial(ctx context.Context, address string) (net.Conn, error) {
	if n == nil {
		return nil, errors.New("this child keeps the server's network")
	}
	return egress.DialPreview(ctx, n.preview, address)
}

// WallToolChild puts cmd, a command ConfinedToolCommand built with its environment set, in a network
// of its own. A session can write the home such a child reads, so what it left in the tool's
// configuration must reach from here no more than it reaches from the session. The child goes out
// through the proxy its environment names for this server (HTTPS_PROXY and the like), which the
// engine dials for it.
//
// A host that gives no user and network namespaces refuses the child (ErrToolChildNotWalled) on a
// server of two or more people, and on a server of one person keeps it on the server's network, as
// every other cover of these children does; the engine's log says so. A command that does not start
// through the confinement helper is left as it is: ConfinedToolCommand gives one only where this
// host cannot confine at all, and has already refused it for two or more people.
func WallToolChild(ctx context.Context, what string, cmd *exec.Cmd) (*ToolChildNetwork, error) {
	if len(cmd.Args) < 3 || cmd.Args[1] != confine.HelperArg {
		return nil, nil
	}
	if missing := hostBoundaryMissing(); missing != "" {
		if !onePersonServer(ctx) {
			return nil, fmt.Errorf("%w: this server cannot keep %s off its own network (this host does not give the engine %s), and it has more than one person; run olivares doctor (session-confinement)%s", ErrToolChildNotWalled, what, missing, toAllow(errors.New(missing)))
		}
		noteToolOnServerNetwork(what, missing)
		return nil, nil
	}
	ready, release, preview, err := egress.Wrap(ctx, cmd, toolReadPolicy(cmd.Env))
	if err != nil {
		return nil, toolNetworkErr(err)
	}
	return &ToolChildNetwork{ready: ready, release: release, preview: preview}, nil
}

// toolReadPolicy is the network of a tool that reads an account's state or signs it in: held to no
// host, as a session of a tool that lists none, from a namespace of its own. env names the proxy
// this server goes out through, if any.
func toolReadPolicy(env []string) egress.Policy {
	return egress.Policy{Open: true, Upstream: coreegress.UpstreamFromEnv(env)}
}

// toolReadNetwork is toolReadPolicy for a read the sessions runner starts (a tool's model list, the
// sign-in it needs). It is nil only on a server of one person whose host gives no namespaces
// (WallToolChild's rule); a server of more people keeps the policy, and the runner refuses the read
// with what its host lacks.
func toolReadNetwork(ctx context.Context, what string) *egress.Policy {
	if onePersonServer(ctx) {
		if missing := hostBoundaryMissing(); missing != "" {
			noteToolOnServerNetwork(what, missing)
			return nil
		}
	}
	policy := toolReadPolicy(serverProxyEnv())
	return &policy
}

// serverProxyEnv is the proxy this server goes out through, from the engine's own environment, less
// a variable the engine reads as a secret: that one is the engine's, not its host's way out.
func serverProxyEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if proxy, _ := driverfacts.NetworkEnv(name); proxy && !engineSecretEnvName(name) &&
			!engineSecretEnvName(strings.ToUpper(name)) && !engineSecretEnvName(strings.ToLower(name)) {
			env = append(env, kv)
		}
	}
	return env
}

// toolsOnServerNetwork is what was already logged by noteToolOnServerNetwork.
var toolsOnServerNetwork sync.Map

// noteToolOnServerNetwork says once, per kind of child, that it keeps this server's network.
func noteToolOnServerNetwork(what, missing string) {
	if _, said := toolsOnServerNetwork.LoadOrStore(what, true); !said {
		slog.Warn("sessions: "+what+" runs on this server's own network, because this host gives it none of its own; run olivares doctor (session-confinement)", "missing", missing)
	}
}

// toolChildCommand builds the confined command of ConfinedToolCommand; a test replaces it to
// stand for a host that cannot confine.
var toolChildCommand = func(ctx context.Context, policy confine.Policy, domain, program string, args ...string) (*exec.Cmd, confine.State, error) {
	if domain == "" {
		return confine.Command(ctx, policy, program, args...)
	}
	return confine.CommandWithExecDomain(ctx, policy, false, nil, nil, nil, nil, domain, program, args...)
}

// coverPeoplesHomes applies the cover of the roots of people's homes (personsCover: the
// registries spec names and the process's) to cmd, a confined command built for policy, outside
// the sessions runner. A child whose grants lie in a root a running child does not have covered
// is refused (PersonsRoots.admit), and so, on a server of two or more people, is one whose
// writable folder holds a root. On a host without user and mount namespaces it refuses what
// (wrapping ErrToolChildNotWalled) on a server of two or more people unless administrator;
// otherwise it returns the reason the child's confinement states.
func coverPeoplesHomes(ctx context.Context, cmd *exec.Cmd, spec LaunchSpec, policy confine.Policy, administrator bool, what string) (string, func(), error) {
	var roots []personsRootEntry
	release := func() {}
	writable := writableGrants(spec, policy)
	for _, r := range personsRootsOf(spec) {
		if administrator {
			roots = append(roots, r.snapshot()...)
			continue
		}
		named, done := r.startForWithGrants(what, writable)
		roots = append(roots, named...)
		release = afterRelease(release, done)
	}
	var once sync.Once
	idempotentRelease := func() { once.Do(release) }
	isolate, uncovered, err := personsCover(spec, policy, roots)
	if err == nil && !administrator {
		err = admitPersonsGrants(ctx, spec, policy)
	}
	if err != nil {
		idempotentRelease()
		return "", nil, err
	}
	var reason string
	if above := grantsAboveRoots(spec, policy, roots); len(above) > 0 {
		if !administrator && !onePersonServer(ctx) {
			idempotentRelease()
			return "", nil, errGrantAboveRoots(above)
		}
		reason = grantsAboveRootsReason(above)
	}
	if len(uncovered) > 0 {
		reason = joinReasons(reason, uncoveredReason(uncovered))
	}
	err = wrapMounts(cmd, confine.Mounts{Isolate: isolate})
	switch {
	case errors.Is(err, confine.ErrMountsUnavailable):
		if !administrator && !onePersonServer(ctx) {
			idempotentRelease()
			return "", nil, fmt.Errorf("%w: this server cannot hide the other people's homes from %s (%v), and it has more than one person%s", ErrToolChildNotWalled, what, err, toAllow(err))
		}
		return joinReasons(reason, "other people's homes remain reachable by path ("+err.Error()+")"), idempotentRelease, nil
	case err != nil:
		idempotentRelease()
		return "", nil, fmt.Errorf("sessions: cover the people's homes: %w", err)
	}
	return reason, idempotentRelease, nil
}

// dataDirRoots are the roots of people's homes of the data directory dataDir, as the engine names
// them: the persons folder of its accounts root and its homes folders (DataDirHomesFolders),
// named once per data directory and never made here (a command an administrator runs on the
// host must not make the server's folders). A relative or empty dataDir names none.
func dataDirRoots(dataDir string) *PersonsRoots {
	if !filepath.IsAbs(dataDir) {
		return nil
	}
	dataDir = filepath.Clean(dataDir)
	if r, ok := dataDirRegistries.Load(dataDir); ok {
		return r.(*PersonsRoots)
	}
	r := &PersonsRoots{}
	if accounts, err := accounthome.Root(dataDir, ""); err == nil {
		_ = r.name(filepath.Join(accounts, accounthome.PersonsDir), personsEntryDepth, nil)
		_ = r.name(filepath.Join(accounts, accounthome.GitTrustRootDir), personsEntryDepth, nil)
	}
	for _, root := range DataDirHomesFolders(dataDir) {
		_ = r.name(root, homeEntryDepth, nil)
	}
	got, _ := dataDirRegistries.LoadOrStore(dataDir, r)
	return got.(*PersonsRoots)
}

// dataDirRegistries holds dataDirRoots' registry of each data directory.
var dataDirRegistries sync.Map
