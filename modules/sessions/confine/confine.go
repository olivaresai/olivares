// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package confine runs a child process that can write only where it was told
// to and cannot read the engine's own files.
//
// Every program the engine starts for a session (the agent tool and its stdio
// MCP servers) runs as the engine's OS user. Without confinement that child can
// read the database and the key that seals every stored secret. On Linux the
// engine re-executes itself as a small helper (HelperArg) that applies a
// Landlock allow-list and then execs the program: the child may write its
// ReadWrite paths, read its ReadOnly paths and the system directories a program
// needs, and nothing else. Protected paths are carved out of every grant.
// Landlock needs no root, no namespaces and no extra binary. The native session
// runner adds its separate network namespace/proxy before entering this helper.
// This filesystem policy alone does not restrict networking. Other systems
// report ModeNone with the reason.
package confine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// HelperArg is argv[1] of the engine binary re-executed as the confinement
// helper. The engine's main hands such an invocation to RunHelper before
// anything else runs.
const HelperArg = coreconfine.HelperArg

// TerminalDomain is the SELinux domain of a person's terminal shell on the Olivares Server
// (CommandWithExecDomain).
const TerminalDomain = coreconfine.TerminalDomain

// ModelServerDomain is the SELinux domain of a llama.cpp or vLLM the engine runs on the Olivares Server
// (WithExecDomain).
const ModelServerDomain = coreconfine.ModelServerDomain

// CheckpointGitDomain is the SELinux domain of a session's checkpoint git on the Olivares Server (StartInDomain).
const CheckpointGitDomain = coreconfine.CheckpointGitDomain

// EngineDomain is the engine's own SELinux domain, which it names for its exec of systemd-run when it asks the engine
// user's user manager for a session's scope (StartInDomain).
const EngineDomain = coreconfine.EngineDomain

// StartInDomain starts cmd so that its exec enters domain under the Olivares Server policy, and plainly anywhere else.
func StartInDomain(cmd *exec.Cmd, domain string) error { return coreconfine.StartInDomain(cmd, domain) }

// SelfImage is the program a stage starts the next stage from: the engine's own image
// (coreconfine.SelfImage).
func SelfImage() (string, error) { return coreconfine.SelfImage() }

// OwnImage is the descriptor of the engine's own image another program it starts executes
// (coreconfine.OwnImage).
func OwnImage() (*os.File, error) { return coreconfine.OwnImage() }

// ImageDescriptor is the descriptor a stage was executed through, from its argv0
// (coreconfine.ImageDescriptor).
func ImageDescriptor(argv0 string) (int, bool) { return coreconfine.ImageDescriptor(argv0) }

// EngineReplacedRemedy is the remedy of a launch refused while the engine runs the binary an
// update replaced (coreconfine.EngineReplacedRemedy).
const EngineReplacedRemedy = coreconfine.EngineReplacedRemedy

// ImageReplaced reports whether an update replaced the engine's binary at its path while it ran.
func ImageReplaced() bool { return coreconfine.ImageReplaced() }

// ReleaseMismatch is what a helper's refusal adds when its engine runs the binary an update
// replaced (coreconfine.ReleaseMismatch).
func ReleaseMismatch() string { return coreconfine.ReleaseMismatch() }

// The session limits the helper sets on Linux (limits_linux.go).
const (
	// SessionNice is how much lower than the engine a session runs, so the
	// console and the API keep answering while sessions build. On an idle node
	// a session is not slower.
	SessionNice = 10
	// SessionFileSizeLimit is the largest file one session process may write.
	SessionFileSizeLimit = 64 << 30
)

// SessionLimits describes the session limits for logs and doctor.
func SessionLimits() string {
	return "nice +10, no core dumps, files up to 64 GiB"
}

// Policy says where a confined child may write and read.
type Policy struct {
	// ReadWrite are the paths the child may read, create, change and run
	// (the session folder, the tool's account home, the session's temp dir).
	ReadWrite []string
	// ReadOnly are extra paths the child may read and run (a tool install).
	ReadOnly []string
	// Protect are paths the child may never reach, even when a grant contains
	// them (the engine data directory, its configuration).
	Protect []string
	// Sealed are paths the child may read and must never change (the folder of a
	// read-only session). Landlock grants add up, so no writable path may be the
	// same as one, lie inside one or contain one: not ReadWrite, not the runner's
	// temporary directory, not a directory the helper grants by default. A policy
	// that would reopen a sealed path is refused before anything starts. On ABI 1/2,
	// Landlock does not handle truncation: there the command binds every sealed path
	// read-only in the child's own mount namespace, which the helper checks where the
	// child starts. On a host that gives no such namespace the default continues and
	// reports that kernel limit, and a launch that requires the protection is refused.
	Sealed []string
}

// HostLimitError is a refusal because this host cannot give a session the confinement it
// needs: its text names the cause in fixed words and may name a path of this server, so the
// person who started the session may be shown it.
type HostLimitError = coreconfine.HostLimitError

// ManagedLauncherOptions controls managed-tool launcher unwrapping.
type ManagedLauncherOptions = coreconfine.ManagedLauncherOptions

// ManagedLauncherResult is the result of inspecting or resolving a managed launcher.
type ManagedLauncherResult = coreconfine.ManagedLauncherResult

// ManagedLauncherMismatchError reports that an Olivares launcher points to an
// unrecognized vendor script on a host where falling back cannot run.
type ManagedLauncherMismatchError = coreconfine.ManagedLauncherMismatchError

// InspectManagedLauncher checks a managed launcher for vendor script drift without
// keeping any descriptor open.
func InspectManagedLauncher(program string, argv, env []string, opts ManagedLauncherOptions) (ManagedLauncherResult, error) {
	return coreconfine.InspectManagedLauncher(program, argv, env, opts)
}

// SELinuxEnforcingConfined reports whether the host runs SELinux in enforcing mode and
// the current thread is in the Olivares engine or container-relay domain.
func SELinuxEnforcingConfined() bool {
	return coreconfine.SELinuxEnforcingConfined()
}

// Mode is how a child is confined.
type Mode string

const (
	// ModeLandlock is the Linux Landlock allow-list.
	ModeLandlock Mode = Mode(coreconfine.ModeLandlock)
	// ModeNone means the child runs unconfined; State.Reason says why.
	ModeNone Mode = Mode(coreconfine.ModeNone)
)

// State is what this host can enforce.
type State struct {
	Mode Mode
	// ABI is the Landlock ABI version (0 when unavailable).
	ABI int
	// Reason says why Mode is ModeNone, or which protection a confined run lacks.
	Reason string
}

// lacking is s for a child that starts without what limit says.
func (s State) lacking(limit string) State {
	if s.Reason != "" && limit != "" {
		limit = "; " + limit
	}
	s.Reason += limit
	return s
}

// CheckRestReadOnly asks, when the engine starts, whether this host gives a confined child the
// read-only mounts that keep it from changing what it may not write (coreconfine.KeepRestReadOnly).
func CheckRestReadOnly(dataDir string) error { return coreconfine.CheckRestReadOnly(dataDir) }

// RestReadOnlyAnswer is the host's final answer for those mounts: given, or refused, where that check
// met a refusal: the child then starts without them and its State says so. Both are empty while the
// host has not answered.
func RestReadOnlyAnswer() (given bool, refused error) { return coreconfine.RestReadOnlyAnswer() }

// String is the one-line form recorded with a session.
func (s State) String() string {
	if s.Mode == ModeLandlock {
		text := fmt.Sprintf("landlock (ABI %d)", s.ABI)
		if s.Reason != "" {
			text += ": " + s.Reason
		}
		return text
	}
	return "none: " + s.Reason
}

// Probe reports what this host can enforce.
func Probe() State { return probe() }

// helperExecutable is the engine binary that serves HelperArg: the engine's own image
// (coreconfine.SelfImage), never a newer file an update put at its path.
var helperExecutable = coreconfine.SelfImage

// Command returns the command that runs program confined by p. The program is
// resolved on the engine's PATH, as exec.CommandContext would. When the host
// cannot confine, the returned command runs the program unconfined and State
// says why: the caller decides whether to start it.
func Command(ctx context.Context, p Policy, program string, args ...string) (*exec.Cmd, State, error) {
	return CommandWithTruncateProtection(ctx, p, false, program, args...)
}

// CommandWithTruncateProtection applies an optional strict kernel requirement
// without changing the published four-field Policy or Command signature.
func CommandWithTruncateProtection(ctx context.Context, p Policy, required bool, program string, args ...string) (*exec.Cmd, State, error) {
	state := Probe()
	if state.Mode != ModeLandlock {
		return exec.CommandContext(ctx, program, args...), state, nil // #nosec G204 -- the caller's own program and argv; no shell
	}
	trees, whole := splitSealed(p.Sealed, fileTrees(ctx))
	bound, unbound := bindsSealed(state, trees, whole)
	state, err := p.validateSealedABI(state, required, bound, unbound)
	if err != nil {
		return nil, state, err
	}
	if err := p.validate(); err != nil {
		return nil, state, err
	}
	if err := p.sealedConflict(defaultWritable()); err != nil {
		return nil, state, err
	}
	devices := devicesOf(ctx)
	if err := checkDevices(devices); err != nil {
		return nil, state, err
	}
	resolved, err := exec.LookPath(program)
	if err != nil {
		return nil, state, err
	}
	if resolved, err = filepath.Abs(resolved); err != nil {
		return nil, state, err
	}
	self, err := helperExecutable()
	if err != nil {
		return nil, state, fmt.Errorf("confine: locate the engine binary: %w", err)
	}
	policyArgs := p.encode()
	for i := len(trees) - 1; i >= 0; i-- {
		policyArgs = append([]string{sealedFilesArg, trees[i]}, policyArgs...)
	}
	if root := ManagedToolsRoot(ctx); root != "" {
		policyArgs = append([]string{managedToolsRootArg, root}, policyArgs...)
	}
	if source, dirs := ownTempOf(ctx); source != "" {
		for i := len(dirs) - 1; i >= 0; i-- {
			policyArgs = append([]string{ownTempArg, source, dirs[i]}, policyArgs...)
		}
	}
	for i := len(devices) - 1; i >= 0; i-- {
		policyArgs = append([]string{deviceArg, devices[i]}, policyArgs...)
	}
	if required {
		policyArgs = append([]string{"--require-truncate-protection"}, policyArgs...)
	}
	helperArgs := append(policyArgs, "--", resolved)
	helperArgs = append(helperArgs, args...)
	cmd := exec.CommandContext(ctx, self, append([]string{HelperArg}, helperArgs...)...) // #nosec G204 -- the engine re-executes itself with a fixed helper argument
	hideUserBus(cmd)
	if bound {
		if state, err = bindSealed(cmd, state, trees, whole, required); err != nil {
			return nil, state, err
		}
	}
	q := sessionPolicy(p, resolved)
	q.OwnTempSource, _ = ownTempOf(ctx)
	q.SealedFileTrees = trees
	q.Devices = append(q.Devices, deviceRules(devices)...)
	limit, err := coreconfine.KeepRestReadOnly(cmd, q)
	if err != nil {
		return nil, state, err
	}
	return cmd, state.lacking(limit), nil
}

// mountsUnavailable says why this host cannot give a child a user and mount namespace of its
// own, or nil when it can; a test replaces it.
var mountsUnavailable = coreconfine.MountsUnavailable

// truncationLimit is the reason a run states when nothing keeps its sealed paths from truncation.
const truncationLimit = "this kernel cannot block truncation of existing files"

// readOnlyBindUnavailable says why a child cannot have a path bound read-only with what is
// mounted inside it; a test replaces it.
var readOnlyBindUnavailable = coreconfine.ReadOnlyBindUnavailable

// sealedFilesArg names, in front of the helper's policy, a sealed path bound file by file.
const sealedFilesArg = "--sealed-files"

// managedToolsRootArg names, in front of the helper's policy, the configured managed tools root.
const managedToolsRootArg = "--managed-tools-root"

type sealedTreesKey struct{}

type managedToolsRootKey struct{}

// WithManagedToolsRoot returns ctx carrying the configured root directory that owns
// Olivares-managed tool installations. Only launchers under that root are unwrapped.
func WithManagedToolsRoot(ctx context.Context, root string) context.Context {
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." || !filepath.IsAbs(root) {
		return ctx
	}
	return context.WithValue(ctx, managedToolsRootKey{}, root)
}

// ManagedToolsRoot returns the configured managed tools root stored on ctx, or "".
func ManagedToolsRoot(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	root, _ := ctx.Value(managedToolsRootKey{}).(string)
	return root
}

type execDomainKey struct{}

// WithExecDomain returns ctx naming the SELinux domain the program of a tool child built with it enters on the
// Olivares Server (CommandWithExecDomain): ModelServerDomain for a model server.
func WithExecDomain(ctx context.Context, domain string) context.Context {
	return context.WithValue(ctx, execDomainKey{}, domain)
}

// ExecDomain returns the domain stored on ctx, or "" for the policy's own transitions.
func ExecDomain(ctx context.Context) string {
	domain, _ := ctx.Value(execDomainKey{}).(string)
	return domain
}

// SealFileByFile returns ctx naming trees, paths of a launch's Sealed, that the command built
// with it binds file by file below Landlock ABI 3 rather than whole (bindsSealed): a session's
// own skills trees, which the engine writes before the launch and nothing changes after it. Any
// other sealed path, a read-only folder above all, is bound whole.
func SealFileByFile(ctx context.Context, trees ...string) context.Context {
	return context.WithValue(ctx, sealedTreesKey{}, append(fileTrees(ctx), trees...))
}

func fileTrees(ctx context.Context) []string {
	trees, _ := ctx.Value(sealedTreesKey{}).([]string)
	return slices.Clone(trees)
}

type ownTempKey struct{}

// ownTemp is what GrantOwnTemp names: the directories and the name of the tmpfs mounted there.
type ownTemp struct {
	source string
	dirs   []string
}

// ownTempArg names, in front of the helper's policy, the tmpfs name of a launch's own /tmp and
// /var/tmp; each directory follows it.
const ownTempArg = "--own-temp"

// GrantOwnTemp returns ctx naming dirs (/tmp, /var/tmp) where the child's process init mounts a
// tmpfs of the launch's own named source (PrivateTemp.Own): the command built with it grants each
// one only where the helper finds that tmpfs there (coreconfine.Policy.OwnTemp), never the server's
// directory at that path. The published Policy is unchanged.
func GrantOwnTemp(ctx context.Context, source string, dirs ...string) context.Context {
	return context.WithValue(ctx, ownTempKey{}, ownTemp{source: source, dirs: slices.Clone(dirs)})
}

func ownTempOf(ctx context.Context) (source string, dirs []string) {
	o, _ := ctx.Value(ownTempKey{}).(ownTemp)
	return o.source, slices.Clone(o.dirs)
}

// splitSealed parts sealed into the paths bound file by file (named in trees) and the rest.
func splitSealed(sealed, trees []string) (files, whole []string) {
	for _, path := range sealed {
		if slices.Contains(trees, path) {
			files = append(files, path)
		} else {
			whole = append(whole, path)
		}
	}
	return files, whole
}

// bindsSealed reports whether a launch keeps its sealed paths, the paths whose files must not
// change, with read-only binds in the child's own mount namespace: where Landlock cannot block
// truncation (ABI 1 and 2) and this host gives the child that namespace. trees are the sealed
// paths bound file by file (SealFileByFile): each regular file in them is bound read-only and no
// directory is, so the binds add exactly what Landlock ABI 3 adds. Its files cannot be written or
// truncated (EROFS), and making or removing a name there is refused by Landlock (EACCES) as on every
// ABI: a tool that writes its own state beside its skills at start, and goes on where Landlock
// refuses it (OpenCode's HOME/.opencode/.gitignore), starts as it does on a newer kernel. whole are
// the other sealed paths and the held read-only folders, a person's folders that change outside the
// session: each is bound whole with what is mounted inside it, so a file put there later is kept
// too, which needs this host to make a mount inside it read-only as well. unbound says why such a
// launch cannot bind them, as the clause a refusal names.
func bindsSealed(state State, trees, whole []string) (bound bool, unbound error) {
	if len(trees)+len(whole) == 0 || state.Mode != ModeLandlock || state.ABI >= 3 {
		return false, nil
	}
	if err := mountsUnavailable(); err != nil {
		return false, fmt.Errorf("it gives a session no user and mount namespace to bind them read-only (%v); olivares doctor names the step", err)
	}
	for _, path := range whole {
		if err := readOnlyBindUnavailable(path); err != nil {
			return false, fmt.Errorf("they cannot be bound read-only for the session: %v", err)
		}
	}
	return true, nil
}

// bindSealed binds, for cmd, every regular file of trees read-only and every path of whole
// whole (bindsSealed), in the mount layer the helper applies before any policy (joined with one
// already there, such as the user bus's). Where that cannot be done, a launch that requires the
// protection is refused, and any other states the limit.
func bindSealed(cmd *exec.Cmd, state State, trees, whole []string, required bool) (State, error) {
	err := coreconfine.WrapMounts(cmd, coreconfine.Mounts{ReadOnlyFiles: trees, ReadOnly: whole})
	if err == nil {
		return state, nil
	}
	state.Reason = truncationLimit
	if !required {
		return state, nil
	}
	return state, &HostLimitError{Msg: fmt.Sprintf("this host's Landlock (ABI %d) cannot keep the session's read-only paths (its skills, a read-only folder) from truncation, which needs ABI 3 (Linux 6.2), and they could not be bound read-only for the session (%v); the session was not started", state.ABI, err)}
}

// validateSealedABI is the engine's check before a launch: on Landlock ABI 1 and 2 the sealed
// paths are kept only when they are bound read-only (bound; unbound says why not). A launch that
// requires the protection is refused without it, naming why; any other starts and its state names
// the limit.
func (p Policy) validateSealedABI(state State, required, bound bool, unbound error) (State, error) {
	if len(p.Sealed) != 0 && state.ABI < 3 && !bound {
		state.Reason = truncationLimit
		if required {
			return state, sealedRefusal(state, unbound)
		}
	}
	return state, nil
}

// sealedRefusal is the refusal of a launch whose sealed paths nothing keeps from truncation:
// Landlock below ABI 3, and the binds cannot be made for the reason unbound gives.
func sealedRefusal(state State, unbound error) error {
	return &HostLimitError{Msg: fmt.Sprintf("this host's Landlock (ABI %d) cannot keep the session's read-only paths (its skills, a read-only folder) from truncation, which needs ABI 3 (Linux 6.2), and %v; the session was not started", state.ABI, unbound)}
}

// validateSealedMounted is validateSealedABI where the child starts, after its mounts. It takes
// nothing on trust: on a kernel whose Landlock cannot block truncation, a sealed path is kept only
// when it is on a read-only mount. A launch that requires the protection starts only when every
// sealed path is; any other starts and its state names the limit.
func (p Policy) validateSealedMounted(state State, required bool, trees []string) (State, error) {
	if len(p.Sealed) == 0 || state.ABI >= 3 {
		return state, nil
	}
	for _, path := range p.Sealed {
		kept := coreconfine.ReadOnlyMounted(path)
		if slices.Contains(trees, path) {
			kept = coreconfine.SealedKept(path)
		}
		if kept {
			continue
		}
		state.Reason = truncationLimit
		if required {
			return state, &HostLimitError{Msg: fmt.Sprintf("this host's Landlock (ABI %d) cannot keep the session's read-only path %s from truncation, which needs ABI 3 (Linux 6.2), and it is not bound read-only for the session; the session was not started", state.ABI, path)}
		}
		break
	}
	return state, nil
}

func (p Policy) validate() error {
	for _, group := range [][]string{p.ReadWrite, p.ReadOnly, p.Protect, p.Sealed} {
		for _, path := range group {
			if !filepath.IsAbs(path) {
				return fmt.Errorf("confine: %q is not an absolute path", path)
			}
		}
	}
	if len(p.ReadWrite) == 0 {
		return errors.New("confine: a confined child needs at least one writable path")
	}
	return nil
}

func (p Policy) encode() []string {
	var out []string
	for _, path := range p.ReadWrite {
		out = append(out, "--rw", path)
	}
	for _, path := range p.ReadOnly {
		out = append(out, "--ro", path)
	}
	for _, path := range p.Protect {
		out = append(out, "--protect", path)
	}
	for _, path := range p.Sealed {
		out = append(out, "--sealed", path)
	}
	return out
}

// sealedConflict refuses a writable path (ReadWrite or one of defaults, the
// helper's own writable grants) that is the same as a sealed path, lies inside
// it or contains it.
func (p Policy) sealedConflict(defaults []string) error {
	writable := append(append([]string{}, p.ReadWrite...), defaults...)
	for _, sealed := range p.Sealed {
		s := realPath(sealed)
		for _, path := range writable {
			w := realPath(path)
			if contains(s, w) || contains(w, s) {
				return fmt.Errorf("confine: the read-only path %q would be writable through %q; the session was not started", sealed, path)
			}
		}
	}
	return nil
}

// decode is encode's inverse; it returns the policy and the program argv.
func decode(args []string) (Policy, []string, error) {
	var p Policy
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--":
			if i+1 >= len(args) {
				return p, nil, errors.New("no program after --")
			}
			return p, args[i+1:], nil
		case "--rw", "--ro", "--protect", "--sealed":
			if i+1 >= len(args) {
				return p, nil, fmt.Errorf("%s needs a path", args[i])
			}
			path := filepath.Clean(args[i+1])
			switch args[i] {
			case "--rw":
				p.ReadWrite = append(p.ReadWrite, path)
			case "--ro":
				p.ReadOnly = append(p.ReadOnly, path)
			case "--sealed":
				p.Sealed = append(p.Sealed, path)
			default:
				p.Protect = append(p.Protect, path)
			}
			i++
		default:
			return p, nil, errors.New("unexpected confinement argument")
		}
	}
	return p, nil, errors.New("no program after --")
}

// decodeSessionArgs reads the session helper's own policy arguments, once the mount layer and the
// socket filter in front of them are taken: the truncation requirement, the launch's devices, the
// sealed trees bound file by file, the policy flags and the program's argv.
func decodeSessionArgs(args []string) (required bool, devices []string, ownSource string, ownDirs []string, managedRoot string, trees []string, p Policy, argv []string, err error) {
	required = len(args) != 0 && args[0] == "--require-truncate-protection"
	if required {
		args = args[1:]
	}
	for len(args) >= 2 && args[0] == deviceArg {
		devices = append(devices, args[1])
		args = args[2:]
	}
	for len(args) >= 3 && args[0] == ownTempArg {
		ownSource = args[1]
		ownDirs = append(ownDirs, filepath.Clean(args[2]))
		args = args[3:]
	}
	if len(args) >= 2 && args[0] == managedToolsRootArg {
		managedRoot = filepath.Clean(args[1])
		args = args[2:]
	}
	for len(args) >= 2 && args[0] == sealedFilesArg {
		trees = append(trees, filepath.Clean(args[1]))
		args = args[2:]
	}
	p, argv, err = decode(args)
	return required, devices, ownSource, ownDirs, managedRoot, trees, p, argv, err
}

// RunHelper applies the policy encoded in args and execs the program. It
// returns only when it cannot: the exit code then says the program never ran.
func RunHelper(args []string) int {
	return RunHelperWithReady(args, nil)
}

// RunHelperWithReady reports readiness to the network supervisor after Landlock.
func RunHelperWithReady(args []string, ready *os.File) int {
	if coreconfine.IsMountsProbe(args) {
		return coreconfine.RunMountsProbe(args)
	}
	if coreconfine.IsProcessViewProbe(args) {
		return coreconfine.RunProcessViewProbe()
	}
	// The mount layer, when a launch asked for one, comes before any policy; the socket filter
	// (DenyUnixSockets) after it.
	args, err := coreconfine.ConsumeMounts(args)
	if err != nil {
		return refuse(ready, err)
	}
	args, noUnixSockets := coreconfine.ConsumeNoUnixSockets(args)
	if coreconfine.IsExplicitPolicy(args) {
		if noUnixSockets {
			args = coreconfine.WithNoUnixSockets(args)
		}
		return coreconfine.RunHelperWithReady(args, ready)
	}
	required, devices, ownSource, ownDirs, managedRoot, trees, p, argv, err := decodeSessionArgs(args)
	if err == nil {
		err = p.validate()
	}
	if err == nil {
		err = checkDevices(devices)
	}
	if err == nil {
		if state := Probe(); state.Mode != ModeLandlock {
			err = errors.New(state.Reason)
		} else if _, err = p.validateSealedMounted(state, required, trees); err == nil {
			// A refusal of validateSealedMounted stays in err. The helper repeats the same
			// strict check before the native installer.
			if !filepath.IsAbs(argv[0]) {
				err = fmt.Errorf("program %q is not an absolute path", argv[0])
			} else {
				policy := sessionPolicy(p, argv[0])
				policy.OwnTemp, policy.OwnTempSource = ownDirs, ownSource
				policy.Devices = append(policy.Devices, deviceRules(devices)...)
				policy.Ready = ready
				policy.NoUnixSockets = noUnixSockets
				policy.ManagedToolsRoot = managedRoot
				err = coreconfine.Exec(policy, argv[0], argv)
			}
		}
	}
	return refuse(ready, err)
}

// refuse reports that the program never ran: to the launcher over ready, and to stderr.
func refuse(ready *os.File, err error) int {
	if why := coreconfine.ReleaseMismatch(); why != "" {
		err = fmt.Errorf("%w; %s", err, why)
	}
	if ready != nil {
		_, _ = fmt.Fprintln(ready, "filesystem confinement failed:", err)
	}
	fmt.Fprintln(os.Stderr, "olivares: the session program was not started because it could not be confined:", err)
	return 126
}

// realPath resolves symlinks; a path that does not exist keeps its clean form.
func realPath(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return filepath.Clean(path)
}

// contains reports whether path is dir or lies under it.
func contains(dir, path string) bool {
	if dir == path {
		return true
	}
	return strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// AddSystemReadOnlyForTest adds paths to the directories every session child may read and run
// (systemReadOnly), so a test on a host whose toolchain lives outside them (a CI host's node under
// its own opt directory) can run that toolchain in a confined child the engine starts itself, a
// person's terminal among them. It returns the function that restores the list. Tests only; it is
// not safe while a child is being launched.
func AddSystemReadOnlyForTest(paths ...string) (restore func()) {
	saved := systemReadOnly
	systemReadOnly = append(append([]string{}, saved...), paths...)
	return func() { systemReadOnly = saved }
}
