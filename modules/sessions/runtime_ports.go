// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// This file declares the OPERATE seams of the governed session runtime. They live
// in modules/sessions rather than a module of their own: the observe overlay
// (sessions.live/timeline) and the operate runtime share the "sessions" plane.
//
// Every seam is declared in the module's OWN terms and defaults DENY-CLOSED for
// the load-bearing ones (Runner, CredentialSource — without them nothing
// launches) and permissive-no-op for the additive governance gates
// (LaunchGate/StopGate/Recorder), exactly as the rest of the product does
// (deploy.StopGate, the budget gates): the runtime works standalone, and the
// composition root late-binds the real PEP/budget/kill-switch/recording adapters from the
// composition root WITHOUT this module ever importing governance.

// ---------------------------------------------------------------------------
// Vocabulary: transport, isolation, state.
// ---------------------------------------------------------------------------

// Transport is how Olivares drives the launched `claude` process.
type Transport string

const (
	// TransportStreamJSON is the GOVERNED default: `claude --input-format
	// stream-json --output-format stream-json`, a bidirectional NDJSON channel
	// over stdin/stdout that Olivares bridges and governs in full.
	TransportStreamJSON Transport = "stream-json"
	// TransportRemoteControl is LIFECYCLE-ONLY: `claude --remote-control` relays
	// its I/O to Anthropic's cloud (claude.ai / mobile), so Olivares manages the
	// process lifecycle but cannot bridge the I/O (honestly declared, never faked).
	TransportRemoteControl Transport = "remote-control"
)

// ValidTransport reports whether t is a supported transport.
func ValidTransport(t Transport) bool {
	return t == TransportStreamJSON || t == TransportRemoteControl
}

// Isolation is the launched process's containment posture.
type Isolation string

const (
	// IsolationNative runs `claude` as a host process (the default, fully
	// implemented and tested, for self-hosted single-tenant).
	IsolationNative Isolation = "native"
	// IsolationContainer runs the tool in a container of its own (container_runner.go):
	// podman, rootless where it can be, or Docker, driven through the CLI with the
	// same stdio bridge as a native child. It is available only where the composition
	// root found a container CLI and wired NewRunnerWithContainers; the native runner
	// REFUSES this value rather than run unisolated (procrunner.go).
	IsolationContainer Isolation = "container"
	// IsolationSandbox is a FORWARD-COMPAT seam value (gVisor/Firecracker + egress
	// control via core/runtime/sandboxrt). NOT wired this release — same as container.
	IsolationSandbox Isolation = "sandbox"
)

// ValidIsolation reports whether i is a supported isolation posture.
func ValidIsolation(i Isolation) bool {
	return i == IsolationNative || i == IsolationContainer || i == IsolationSandbox
}

// Run lifecycle states (the stored state machine — the OPPOSITE of the observe
// overlay, which stores no state because the cooperative stream carries no
// end/failure signal; here the runtime OWNS the process so it knows).
const (
	stateWaitingApproval = "waiting_approval"
	stateDeclined        = "declined"
	stateExpired         = "expired"
	statePending         = "pending" // row created/resume reserved, process not yet started
	stateRunning         = "running" // process alive, I/O flowing
	stateIdle            = "idle"    // alive but no activity within the idle window (derived)
	stateStopped         = "stopped" // terminated by request or clean exit; Claude transcript persists → resumable
	stateFailed          = "failed"  // process died non-zero or launch failed
	stateCleaned         = "cleaned" // Claude session state released → not resumable
)

// The permission modes accepted by Claude Code's --permission-mode (verified against the
// deployed claude binary: default|acceptEdits|plan|auto|dontAsk|bypassPermissions) are
// permissionModes, in their order. bypassPermissions is accepted but the container/sandbox
// boundary — not the flag — is the real safety frontier under it.

// Effort levels accepted by --effort (GA set; matches connectors/claude-api
// OutputConfig.Effort). "ultracode" is a session-orchestration mode, NOT an
// --effort value, so it is deliberately absent.
var validEffortLevels = map[string]bool{
	"low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

// ---------------------------------------------------------------------------
// Runner — the injectable process launcher (DENY-CLOSED default).
// ---------------------------------------------------------------------------

// errNoRunner is the deny-closed sentinel: no runner is wired, so no session may
// launch. The composition root wires a concrete runner (native procRunner, or a
// container runner over core/runtime/executor); absent it, every launch fails
// closed rather than pretending a session started.
var errNoRunner = errors.New("sessions: no session runner wired; launch denied")

// EnvVar is one explicit environment entry for the launched process. The value
// is held in memory for the launch and discarded; only a credential's
// NON-SENSITIVE id is ever persisted (never the token).
type EnvVar struct {
	Name  string
	Value string
}

// LaunchFile is one bounded, non-secret helper file a remote node materializes
// before launch. Paths name the central original only so arguments and read grants
// can be rewritten; the node chooses the destination under its own data directory.
type LaunchFile struct {
	Path string
	Data []byte
	Mode os.FileMode
}

// LaunchSpec is the neutral, transport-agnostic launch request the module builds
// from a run's parameters and hands to the Runner. The module owns argv
// construction (a proper []string, never a shell-split string); the Runner only
// spawns and bridges.
type LaunchSpec struct {
	// RunOn is the enrolled node selected for this launch. Empty is the local engine.
	RunOn string `json:"run_on,omitempty"`
	// TenantID is the already authenticated tenant, verified again at the transport boundary.
	TenantID string `json:"tenant_id,omitempty"`
	// RunRef and WorkspaceDirOwned let a remote runner recreate an owned workspace
	// under its own data directory instead of using the central host's path.
	RunRef            string `json:"run_ref,omitempty"`
	WorkspaceDirOwned bool   `json:"workspace_dir_owned,omitempty"`
	// Person is whom the child is launched for: its tenant and the account that launched it
	// (launchPerson, terminalPerson), "" for a child of the engine's own. On a server of two or
	// more people a confined child that names one shares that person's temporary directory with
	// the person's other sessions and terminals, and with no other person's.
	Person string `json:"-"`
	// DedicatedTemp gives the child its own private ChildTempDir removed immediately on
	// exit even when Person is set, preventing self-unpacking archives (.par) or extracted
	// native caches (such as GitHub Copilot's SEA package cache) from sharing or accumulating
	// in the person's shared temporary directory.
	DedicatedTemp bool `json:"-"`
	// LaunchFiles and HelperPath carry governed hook configuration, never credentials.
	LaunchFiles []LaunchFile `json:"launch_files,omitempty"`
	// toolHooks: this launch carries the command hook, so its other half is registered on
	// the tool's own input (claude_tool_hooks.go).
	toolHooks  bool
	HelperPath string `json:"helper_path,omitempty"`
	// Program is the executable ("claude").
	Program string
	// ManagedToolsRoot is the configured root directory owning Olivares-managed tool
	// installations (<root>/<driver>/<release>/bin/<program>). Only launchers under this
	// root are unwrapped.
	ManagedToolsRoot string `json:"-"`
	// Args is the fully-formed argv (no shell, no quoting hazards).
	Args []string
	// Dir is the working directory (the workspace).
	Dir string
	// Env is the EXPLICIT environment (the governed token by value) the runner sets
	// on the child; it is authoritative over any host value.
	Env []EnvVar
	// SessionMCPReach names the enabled servers assigned by the MCP gateway.
	SessionMCPReach []string `json:"-"`
	// SessionMCPTransport is each of those servers' transport by its name ("stdio", "http").
	SessionMCPTransport map[string]string `json:"-"`
	// SessionMCPURL and SessionMCPTokenEnv describe the server carried by ACP.
	// The credential remains in Env until sent over the owned child's stdin.
	SessionMCPURL      string `json:"-"`
	SessionMCPTokenEnv string `json:"-"`
	// EngineControls are engine control URLs a launch's tool calls that no environment
	// variable names: the session MCP server a Claude config file or a Codex argument
	// carries. A container runner relays them; a launch with a NetworkPolicy lists them there.
	EngineControls []string `json:"-"`
	// BoundProvider is the non-secret provider authority resolved for this spawn.
	BoundProvider BoundProvider
	// NetworkPolicy is server-resolved launch authority. A non-nil empty policy
	// refuses launch; it never falls back to the host network.
	NetworkPolicy *egress.Policy `json:"-"`
	// EnvAllow is the operator-chosen ALLOWLIST of host environment variable NAMES
	// to pass through to the child, ON TOP of the runner's minimal safe base. Nothing
	// else is inherited — the control-plane's OLIVARES_* secrets never reach the child.
	EnvAllow []string
	// Isolation is the containment posture.
	Isolation Isolation
	// WaitDelay bounds how long a graceful stop waits before SIGKILL.
	WaitDelay time.Duration
	// KillTreeOnExit selects the guard's one-shot stage for a setup command: it also
	// reports, on a channel of its own, whether it could kill every descendant. On Linux
	// every session's guard ends what the session left running when its program exits.
	KillTreeOnExit bool `json:"-"`
	// Workspace is the RESOLVED, governed workspace mount. It is nil for a
	// session with no workspace and for the NATIVE runner (which uses Dir directly).
	// A container/sandbox runner binds Workspace.HostPath at
	// Workspace.ContainerTarget (read-only when Workspace.ReadOnly), with the rest of
	// the container hardened read-only. The HostPath is already canonicalized/jailed
	// by the module — the runner never resolves a path.
	Workspace *WorkspaceMount
	// Binds are the other host paths a container launch needs, each already
	// decided by the module: the profile's homes, the folders a workspace holds
	// read-only, the Git hooks and configuration the session may not change. Only
	// the container runner reads them; they are empty for a native child.
	Binds []ContainerBind
	// Confinement, when set, is where the child may write and read; the native
	// runner starts it through package confine. Nil runs the child unconfined.
	Confinement *confine.Policy
	// ConfinementFiles are borrowed native launch handles, never a serialized policy.
	ConfinementFiles []*os.File `json:"-"`
	// ConfinementFolder is the borrowed handle of the folder the child works in, held since
	// the folder was judged (resolveLaunchWorkspace): the confinement grants Dir through it
	// and the child starts in it, never in what the name Dir leads to later.
	ConfinementFolder *os.File `json:"-"`
	// ConfinementReadFiles are files a confined child may read that were checked as regular
	// files of their own (AllowReadFile); the helper grants each only while its path still
	// leads, with no link, to the file that was checked.
	ConfinementReadFiles []confine.ReadFile `json:"-"`
	// ConfinementJudgedDirs are directories of the confinement policy that no held folder
	// holds: those inside the registered folder of a session that does not work in that
	// folder itself (a worktree session's Git directories), and the Git directories of a
	// registered folder that is a linked worktree, which lie outside it. Each is named as it
	// was when the launch was resolved: the child is granted them only while they are still
	// those directories.
	ConfinementJudgedDirs []confine.ReadFile `json:"-"`
	// ConfinementJudgedHomes are profile, account, skill-cache, and terminal home directories
	// judged without symlinks at launch resolution time and forwarded into Policy.JudgedDirs
	// alongside ConfinementJudgedDirs so a concurrent session cannot swap a home path for a
	// symlink before confinement is installed. Kept separate from ConfinementJudgedDirs so
	// tool-file secret masking does not treat profile homes as excluded workspace folders.
	ConfinementJudgedHomes []confine.ReadFile `json:"-"`
	// ConfinementNoDelete are folders the child may write but never remove a name
	// from or move one out of (workspace mount_mode write_no_delete). They are not in
	// Confinement.ReadWrite: a writable grant over one would give the rights back.
	ConfinementNoDelete []string `json:"-"`
	// ConfinementDevices are the device nodes of the profile's device allowances
	// (provider_profile_devices.go): a confined native child may open, read, write and send
	// ioctl to exactly these beside the ordinary ones every child has.
	ConfinementDevices []string `json:"-"`
	// CDIDevices are the Container Device Interface names of the same allowances
	// (nvidia.com/gpu=0): the container runtime is given each with --device.
	CDIDevices []string `json:"-"`
	// ConfinementMounts name paths of a writable grant the child sees read-only
	// (a mount namespace of its own; Landlock cannot deny inside a grant). A host
	// without namespaces starts the child without them and says so in the state.
	ConfinementMounts confine.Mounts `json:"-"`
	// PersonsRoots is the roots of people's homes on this server (the accounts root's persons
	// folder and every named HOME's). The runner covers each one, keeping only the one entry the
	// child's grants are in (personsCover). Module.launch and Module.confinedCommand set it: the
	// engine starts no child another way.
	PersonsRoots *PersonsRoots `json:"-"`
	// ownTemp names, in the mount table, the /tmp and /var/tmp of the child's own that its process
	// init mounts (confine.OwnTemp.Source): pr.command grants them under that name and
	// withPrivateProcesses hands the name to the init.
	ownTemp string
	// ConfinementSealedTrees are paths of Confinement.Sealed that the engine wrote for this
	// launch (the session's skills trees in its HOME): below Landlock ABI 3 each regular file in
	// them is bound read-only and no directory is (confine.SealFileByFile), so a tool's start-up
	// write beside them meets Landlock's refusal, as on a newer kernel, never a read-only file
	// system. Any other sealed path is bound whole.
	ConfinementSealedTrees []string `json:"-"`
	// ConfinementMountsNote says what the mounts could not cover; the run's
	// confinement reason carries it.
	ConfinementMountsNote string `json:"-"`
	// ConfinementExecDomain is the SELinux domain the confined program's exec enters on the
	// Olivares Server (confine.TerminalDomain for a person's shell); empty leaves the exec to
	// the policy's own transitions.
	ConfinementExecDomain string `json:"-"`
	// files is where the engine may write a file the provider's agent asks its
	// client for; nil refuses every such request (acp_fs.go).
	files *fileScope
	// reads is where the engine may read a text file on behalf of an ACP agent
	// inside the session's workspace jail; nil refuses every such request (acp_fs.go).
	reads *readScope
	// ConfinementRequireTruncateProtection is the saved template launch requirement.
	ConfinementRequireTruncateProtection bool `json:"-"`
	// HeldFolders are the folders a legal hold covers that this child works in or reaches,
	// found by the hold-aware resolution (resolveLaunchWorkspace, runOwnFolderHeld). The
	// native runner keeps each read-only to the child whatever its policy grants
	// (holdConfinement): a writable grant that overlaps one becomes read-only and sealed,
	// truncation is stopped, and the folder is bound read-only in the child's mount
	// namespace at every Landlock ABI, so its files' contents, modes, times and extended
	// attributes stay as they are. A host that cannot do all of that starts no such child.
	HeldFolders []string `json:"-"`
	// gitDirs are the Git directories this child is granted outside Dir and outside its
	// registered folder (gitDirsOutside): its launch is recorded with them, so a legal hold
	// placed on the repository later finds the child.
	gitDirs []string
	// allowHeldWithoutMounts is set only for read-only SFTP (sftp-server -R), whose protocol
	// refuses every write and metadata change: when a host lacks mount namespaces, reading
	// through SFTP keeps working under Landlock read-only confinement while terminals, sessions
	// and Git in a held folder are refused (423 legal_hold).
	allowHeldWithoutMounts bool
	// ConfinementRequired refuses the launch when the host cannot confine.
	ConfinementRequired bool
	// ProcessViewRequired refuses the launch even on a single-person server when the host
	// cannot give the confined child a private PID and mount namespace (/proc view).
	ProcessViewRequired bool `json:"-"`
	// MemoryMax and TasksMax are the ceilings of the child's transient systemd scope
	// (SessionLimits); only the native runner reads them, and empty sets none.
	MemoryMax, TasksMax string `json:"-"`
	// NoCeilings says the server configures no memory and no task ceiling for sessions
	// (SessionLimits), so this session runs without any, and its run says so. A child that
	// is no session (a terminal, a setup command) leaves it false and says nothing of them.
	NoCeilings bool `json:"-"`
	// ScratchHome, when set, is called by the native runner with the private temporary
	// directory it has just made and named HOME for a confined child whose Env names
	// none. An error refuses the launch. It is how a launch learns a home that does not
	// exist until the runner makes it.
	ScratchHome func(home string) error `json:"-"`
	// Origin is the run's stamp (run_origin.go): every proxy of the run stamps it on the
	// requests it carries to the engine's control endpoints. bindRunOrigin puts it on the
	// launch's network policy, and a runner that builds a policy of its own later (the container
	// runner's relay, engineLoopbackPolicy) takes it from here.
	Origin string `json:"-"`
	// KeyDir, when set, is the run's own directory under the data directory, where the
	// container runner keeps the keys of the container's relay and folder check, mounted in the
	// container read-only (run_origin.go): a place no other session's child is granted.
	KeyDir string `json:"-"`
	// ContainerIDFile, when set, is where the container runner has the runtime write the id
	// of the run's container (--cidfile), and removes it when the container ends: the run's
	// origin reads it to tell the container's processes (run_origin.go).
	ContainerIDFile string `json:"-"`
	// engineProgram is the engine's own program for this launch, set by the container runner.
	engineProgram engineProgram
	// OnContainer, when set, is called once by the container runner when it has started the
	// run's container, with how to name that container's control group (from the pid the
	// runtime reports for it): the run's origin names it at the first request it needs it for
	// (run_origin.go). A companion's container is not the run's and gets none.
	OnContainer func(groupOf func() (string, error)) `json:"-"`
	// OnStart, when set, is called once with the process id of the child as soon as the
	// runner has started it, before the runner returns. What must tell the run's processes from
	// every other one, and exists before the child does, learns the child here: the run's origin
	// (run_origin.go).
	OnStart func(pid int) `json:"-"`
	// ResolveInFolder, when set, completes a launch that names files in the folder the child
	// works in (a companion's command and file arguments). The runner that judges and holds
	// that folder at each start (RuntimeCompanion.Runner) calls it once, after the judgement and
	// before the process exists, with ConfinementFolder set to the folder it holds (nil for a
	// launch outside a registered folder, and where the host cannot confine): what the launch
	// names in the folder is found from that handle, never by the folder's path. An error
	// refuses the launch. No other runner calls it.
	ResolveInFolder func(spec *LaunchSpec) error `json:"-"`
	// StripImageData drops the bytes of every inline image (a data URL) from the child's
	// stdout, keeping its `data:<type>;base64,` head. Only the stored-conversation reader
	// sets it: the tool lists every image a person attached in its history answers, and
	// one screenshot would be a line over the pump's limit. Honored by the pipe and the
	// terminal runner alike.
	StripImageData bool `json:"-"`
}

// AllowRead lets a confined child read path (a file the launch wrote for it,
// such as hook settings under the engine data directory). A container child gets the
// same as a read-only mount, except under the system directories its image provides
// itself. It does nothing for an unconfined native launch.
func (s *LaunchSpec) AllowRead(path string) {
	switch {
	case path == "":
	case s.Confinement != nil:
		s.Confinement.ReadOnly = append(s.Confinement.ReadOnly, path)
	case s.Isolation == IsolationContainer && !underImageSystemDir(path):
		s.Binds = append(s.Binds, ContainerBind{HostPath: path, Target: path, ReadOnly: true})
	}
}

// AllowReadFile is AllowRead for a file the core checked as a regular file of its own and judged
// where it really is (a credential broker's result). A confined native child is granted it
// through a descriptor opened when the grant is made, so a name swapped since the check for a
// link, a folder or another file refuses the launch instead of granting what it leads to.
func (s *LaunchSpec) AllowReadFile(file confine.ReadFile) {
	if s.Confinement != nil && file.Path != "" {
		s.ConfinementReadFiles = append(s.ConfinementReadFiles, file)
		return
	}
	s.AllowRead(file.Path)
}

// WorkspaceMount is one resolved workspace bind for a containerized launch.
// HostPath is the canonical host root, ContainerTarget is where it mounts inside the
// container, and ReadOnly reflects the workspace's mount_mode. The native runner
// ignores it (it uses LaunchSpec.Dir); a container runner consumes it.
type WorkspaceMount struct {
	HostPath        string
	ContainerTarget string
	ReadOnly        bool
	// Held is the directory the engine holds open for HostPath since it judged the folder.
	// The container's first process compares the mounted target with it (the folder check).
	Held *HeldDirectory
}

// HeldDirectory is the identity of a directory or file the engine holds open: its device
// and inode, read from the engine's handle, never from a name.
type HeldDirectory struct {
	Dev, Ino uint64
}

// ContainerBind is one host path made visible in a container. The module decides
// which paths a session may see; the runner only renders them as mounts.
type ContainerBind struct {
	HostPath string
	Target   string
	ReadOnly bool
	// NoRelabel keeps SELinux from relabelling the host path for the container: for a
	// file the host itself executes or reads as policy, such as the engine's own program.
	NoRelabel bool
	// Held is what the engine holds open for HostPath, when HostPath lies in a folder it
	// judged; the container's first process compares the mounted target with it.
	Held *HeldDirectory
}

// engineProgram is the engine's own program in a container: path is where the container sees it, and
// source the file the runtime mounts there (the same file, or a private copy of the running image).
type engineProgram struct {
	path, source string
}

// OutputFrame is one chunk of the process's output stream, tagged with which
// stream it came from. For stream-json the Data is one NDJSON line.
type OutputFrame struct {
	// Stream is "stdout" or "stderr".
	Stream string
	// Data is the raw bytes of the frame (one line for stdout NDJSON).
	Data []byte
}

const (
	streamStdout = "stdout"
	streamStderr = "stderr"
)

// Process is a launched, live `claude` process. It is the long-running,
// streamed handle that core/runtime/executor (detached reconcile) and
// core/runtime/sandboxrt (one-shot capture) deliberately do NOT provide — this
// is the surface this runtime adds, adapted from the connectors/mcp stdio
// transport pattern.
type Process interface {
	// Send writes one line to the process's stdin (a stream-json user/control
	// message). It is a no-op error for a transport with no bridged input.
	//
	// The context is the bound, and an implementation owes it. A caller that
	// wraps this in a deadline — every driver dispatch does — is promised a return
	// by then even if the child has stopped reading its stdin; io.Writer has no
	// context, so honoring it takes a mechanism the writer actually supports
	// (procrunner.go uses the pipe's write deadline). An implementation that only
	// reads ctx before writing turns that promise into an unbounded wait.
	//
	// The error tells the caller WHAT HAPPENED TO THE BYTES, which is what it must
	// record: "not attempted" means none of them crossed and the frame may be
	// retried; anything else may have crossed in part, and an implementation that
	// left a frame half written must refuse every later Send rather than continue a
	// corrupted stream.
	Send(ctx context.Context, line []byte) error
	// Output returns the channel of output frames; it is closed when the process
	// exits and the output pumps drain.
	Output() <-chan OutputFrame
	// Wait blocks until the process exits and bounded output drain finishes.
	// ErrOutputAbandoned reports incomplete output after confirmed reaping;
	// ErrChildNotReaped takes precedence when collection is unconfirmed. Other
	// errors leave collection unconfirmed unless they retain positive OS wait
	// evidence. Ordinary nonzero exits are codes.
	Wait() (exitCode int, err error)
	// Stop gracefully terminates the process group (close stdin, SIGTERM, then
	// SIGKILL after WaitDelay) so grandchildren holding the pipe cannot wedge it.
	// It is BOUNDED and it reaps: returning nil means the child is gone, and a
	// teardown that had to give something up to get there says so in its error.
	//
	// The two outcomes are told apart by classification, not by text, because the
	// runtime redacts the text: ErrOutputAbandoned means the child WAS collected and
	// output was lost doing it, ErrChildNotReaped means it was not collected at all.
	// childWasReaped is how a caller reads that verdict; a report about output must
	// never be read as a process that is still running.
	Stop(ctx context.Context) error
	// PID is the non-sensitive process id (0 when not applicable, e.g. a fake).
	PID() int
}

// outputCompletionReporter is optional evidence available after Wait. It keeps
// explicit Stop's successful-collection Wait contract while exposing output loss.
type outputCompletionReporter interface{ OutputIncomplete() bool }

// RunPlacement checks and launches on an enrolled remote node. Implementations
// belong to Business; the local Runner remains the only path when RunOn is empty.
type RunPlacement interface {
	// Check returns ErrRunNodeUnavailable or ErrRunNodeOutdated for a placement refusal; other
	// errors are service outages.
	Check(ctx context.Context, tenant model.TenantID, node string, principal auth.Principal) error
	// Launch returns a RemoteLaunchError for a session its node did not start, and
	// ErrRemoteNodeUnavailable when the node left first.
	Launch(ctx context.Context, spec LaunchSpec) (Process, error)
}

// HoldEnforcingPlacement is a RunPlacement that can say whether a node keeps a folder under a
// legal hold read-only to the programs it starts there (LaunchSpec.HeldFolders: its version
// applies them, it runs Linux with Landlock and user and mount namespaces). A placement that
// does not implement it, or a node it does not vouch for, is given no session whose folder a
// hold covers (refuseHeldRemote).
type HoldEnforcingPlacement interface {
	EnforcesLegalHolds(ctx context.Context, tenant model.TenantID, node string) (bool, error)
}

// Runner launches a `claude` process and returns a live handle. The default
// (unwiredRunner) denies; the composition root wires a real one.
type Runner interface {
	Launch(ctx context.Context, spec LaunchSpec) (Process, error)
}

// unwiredRunner is the deny-closed default.
type unwiredRunner struct{}

func (unwiredRunner) Launch(context.Context, LaunchSpec) (Process, error) {
	return nil, errNoRunner
}

// ---------------------------------------------------------------------------
// CredentialSource — the secret-less inference credential (DENY-CLOSED default).
// ---------------------------------------------------------------------------

// errNoCredential is the deny-closed sentinel: no credential source is wired, so
// a stream-json launch (which needs a governed inference credential) fails
// closed. There is no default and no long-lived static key anywhere here.
var errNoCredential = errors.New("sessions: no inference credential source wired; launch denied (no static key)")

// CredentialRequest scopes a mint to one launch.
type CredentialRequest struct {
	Tenant    model.TenantID
	RunRef    string
	Transport Transport
}

// Credential is a SHORT-LIVED inference credential. Token is the bearer material
// (injected as ANTHROPIC_AUTH_TOKEN, used, discarded — NEVER persisted/logged);
// ID and Scheme are non-sensitive and the only parts that reach the ledger.
type Credential struct {
	// localModelEndpoint is non-secret first-party endpoint authority. Only a
	// validated Ollama record sets it; it is never persisted or read from env.
	localModelEndpoint string
	// localModels are the models that record's provider probe listed (non-secret).
	localModels []string
	// bound is the launch authority of a record-bound launch (non-secret): the
	// record's kind and the one endpoint the session may reach. Only the record
	// mint sets it.
	bound BoundProvider
	// heldKey is the organization's provider key a record-bound launch opened, and
	// sessionToken the token its child holds in place of it (providerSessionToken). The
	// key goes to the session proxy in this process's memory (egress.Policy.ProviderKey)
	// and nowhere else: never an environment, a file, an argument, a row or a log.
	heldKey      []byte
	sessionToken string
	ID           string
	Token        string
	Scheme       string
	NotAfter     time.Time
}

// withheld are the values of a held provider key that the run's output never carries:
// the session's token, and the key itself in case a provider's answer echoes it.
func (c Credential) withheld() []string {
	if len(c.heldKey) == 0 {
		return nil
	}
	return []string{c.sessionToken, string(c.heldKey)}
}

// Expired reports whether the credential is past its lifetime (a zero NotAfter is
// treated as expired — fail-closed, mirroring executor.Credential).
func (c Credential) Expired(now time.Time) bool {
	return c.NotAfter.IsZero() || !now.Before(c.NotAfter)
}

// CredentialSource mints a short-lived inference credential at launch time. The
// production source is a WIF/OIDC exchange (connectors/claude-wif) wired in
// cmd/olivares; a source that cannot attest MUST return an error, never a
// default credential.
type CredentialSource interface {
	Mint(ctx context.Context, req CredentialRequest) (Credential, error)
}

// denyCredentialSource is the deny-closed default.
type denyCredentialSource struct{}

func (denyCredentialSource) Mint(context.Context, CredentialRequest) (Credential, error) {
	return Credential{}, errNoCredential
}

// CredentialSourceFunc adapts a function to a CredentialSource (the cmd/olivares
// adapter wraps claude-wif; tests inject a short-lived mock).
type CredentialSourceFunc func(ctx context.Context, req CredentialRequest) (Credential, error)

// Mint calls the wrapped function.
func (f CredentialSourceFunc) Mint(ctx context.Context, req CredentialRequest) (Credential, error) {
	return f(ctx, req)
}

// WorkSessionCredentialRequest is the server-proven launch identity used to
// mint an Olivares API bearer for the exact canonical SID. The module calls this
// only after admission acquired the live Claim.
type WorkSessionCredentialRequest struct {
	// Only Mint receives the server-resolved grant snapshot. Cleanup and renewal
	// re-prove the stored runtime binding and never accept a launch override.
	OrchestrationProfileRef string
	OrchestrationGrant      string
	Tenant                  model.TenantID
	SessionRef              string
	RunRef                  string
	AgentRef                string
	ClaimFence              int64
}

// WorkSessionCredential is a short-lived, purpose-restricted kernel bearer.
// ID is a non-sensitive revocation handle; Token is held only in LaunchSpec.
type WorkSessionCredential struct {
	ID         model.ID
	Token      string
	Tenant     model.TenantID
	SessionRef string
	RunRef     string
	AgentRef   string
	ClaimFence int64
	NotAfter   time.Time
}

// Expired reports whether the credential has any usable lifetime.
func (c WorkSessionCredential) Expired(now time.Time) bool {
	return c.NotAfter.IsZero() || !now.Before(c.NotAfter)
}

// WorkSessionCredentialSource is implemented by the composition root over
// core/auth. Mint and Revoke are deliberately paired so process death removes
// authority immediately; token expiry is the crash/outage backstop.
type WorkSessionCredentialSource interface {
	Mint(context.Context, WorkSessionCredentialRequest) (WorkSessionCredential, error)
	Renew(context.Context, model.ID, WorkSessionCredentialRequest) (time.Time, error)
	Revoke(context.Context, model.ID, WorkSessionCredentialRequest) error
}

// CommunicationSessionCredentialRequest is the complete server-proven binding
// for the second runtime bearer. WorkspaceID is the core authorization
// workspace resolved from the canonical session identity; it is deliberately
// unrelated to WorkspaceRef, which names a filesystem mount.
type CommunicationSessionCredentialRequest struct {
	Tenant      model.TenantID
	WorkspaceID model.ID
	SessionRef  string
	RunRef      string
	AgentRef    string
	ClaimFence  int64
}

// CommunicationSessionCredential is the purpose-restricted bearer used only by
// an admitted session process to reach the communication surface. Token is
// show-once launch material; ID and NotAfter are non-sensitive recovery data.
type CommunicationSessionCredential struct {
	ID          model.ID
	Token       string
	Tenant      model.TenantID
	WorkspaceID model.ID
	SessionRef  string
	RunRef      string
	AgentRef    string
	ClaimFence  int64
	NotAfter    time.Time
}

// Expired reports whether the credential has any usable lifetime.
func (c CommunicationSessionCredential) Expired(now time.Time) bool {
	return c.NotAfter.IsZero() || !now.Before(c.NotAfter)
}

// CommunicationSessionCredentialSource is the narrow composition seam over
// core/auth's communication-session issuer. It cannot mint a general role token
// or widen the credential's immutable four-permission ceiling.
type CommunicationSessionCredentialSource interface {
	Mint(context.Context, CommunicationSessionCredentialRequest) (CommunicationSessionCredential, error)
	Renew(context.Context, model.ID, CommunicationSessionCredentialRequest) (time.Time, error)
	Revoke(context.Context, model.ID, CommunicationSessionCredentialRequest) error
}

// ---------------------------------------------------------------------------
// LaunchGate — the PEP/budget/model-governance pre-flight (additive).
// ---------------------------------------------------------------------------

// LaunchAction is what the gate is consulted for.
type LaunchAction string

const (
	// LaunchActionCreate gates a fresh launch.
	LaunchActionCreate LaunchAction = "create"
	// LaunchActionResume gates a resume of a stopped session.
	LaunchActionResume LaunchAction = "resume"
)

// ScheduledLaunch names the schedule of a scheduled run, the approval a second
// administrator granted for its period and the plan hash that approval binds.
type ScheduledLaunch struct {
	ScheduleRef string
	ApprovalRef string
	PlanHash    string
}

// OwnerScheduledLaunch names the recurring session schedule a start was made by, for
// its owner (schedule_worker.go). Only the module's own schedule worker sets it, after
// every check of the start passed for the owner as their account is now; the session
// credential issuer then mints the owner's schedule-launch credential for that one run
// (auth.IssueScheduleLaunchCredential). No request can carry it: the create body has
// no such field, and it never leaves the process.
type OwnerScheduledLaunch struct {
	ScheduleRef  string
	ScheduleName string
	OwnerUserID  model.ID
	// Node is the cluster node whose schedule worker made the start.
	Node string
}

// LaunchIntent is the references-only attribution the launch gate scopes on. It
// carries NO secrets/payloads: only the actor/agent references the
// budget/HITL/kill-switch decisions key on and the launch parameters the CRITICAL
// determination reads. The workspace flags are derived by the module from the
// RESOLVED workspace so the gate need not re-read the workspace table.
type LaunchIntent struct {
	CostCapMicroUSD int64  `json:",omitempty"`
	RunDeadlineAt   string `json:",omitempty"`

	// LauncherPrincipal is the authenticated current launch authority, carried
	// only in memory to the single session credential issuer. A queued launch
	// rebuilds it from its pinned initiating credential after approval.
	LauncherPrincipal auth.Principal `json:"-"`
	// Schedule is the provenance of a scheduled launch, which has no launcher: the gate
	// verifies its approval and launches as the owner agent (AgentRef).
	Schedule *ScheduledLaunch `json:"-"`
	// OwnerSchedule is the provenance of a recurring session schedule's start: the owner
	// is the launcher (LauncherPrincipal, at base assurance), with no credential of their
	// own behind it, and the issuer mints the owner's schedule-launch credential.
	OwnerSchedule       *OwnerScheduledLaunch `json:"-"`
	ToolSurface         []string
	ToolSurfaceDeclared bool
	// ApprovalRef is server-owned and pins a queued launch to its original approval.
	ApprovalRef    string
	Action         LaunchAction
	RunRef         string
	Transport      Transport
	PermissionMode string
	Model          string
	RunOn          string `json:",omitempty"`
	WorkspaceRef   string
	// FolderPath is the RESOLVED folder the child works in, as the child sees it: the
	// workspace's real host path for a native run, its mount target in a container, or
	// the run's own directory when no workspace was named. The session credential's
	// scope takes it from here (server-resolved launch state, never hook input).
	FolderPath string
	// HostFolderPath is the same folder as this engine's host names it, for the engine to read;
	// empty when the run is on another node.
	HostFolderPath string `json:",omitempty"`
	// Actor / ActorKind is the RBAC principal that requested the launch (the audit
	// actor + the budget identity + the HITL requester).
	Actor     string
	ActorKind string
	// UserGroupRefs are the directory groups that bind the principal that requested the
	// launch, a token's person's included (nil for a launch with no caller): the budgets and
	// the stops that name a group scope on them.
	UserGroupRefs []string
	// AgentRef is the agent dimension the kill-switch / budget scope on (the actor
	// when it is an agent NHI; empty ⇒ only the estate graduation applies).
	AgentRef string
	// WorkspaceClassified is true when the resolved workspace declares a DLP posture
	// (dlp_mode != off) — i.e. it is marked as holding classifiable/sensitive content.
	WorkspaceClassified bool
	// WorkspaceReadWrite is true when the resolved workspace mounts read-write.
	// Classified && read-write is a CRITICAL launch signal.
	WorkspaceReadWrite bool
	// StartedOutside is the folder another session starts this one in, by its path on this
	// server, when that is a registered folder other than its own (WithAgentStart); empty for
	// any other launch. A person approves such a start before it runs, and the runtime refuses
	// one its gate allows without naming that approval.
	StartedOutside string `json:",omitempty"`
	// RecordRequested is the operator's per-launch opt-in to full I/O recording for a
	// non-CRITICAL session (a CRITICAL session is recorded regardless).
	RecordRequested bool

	// TemplateRef / TemplateVersion / AllowedTools are the workspace template's governed
	// terms as MERGED by the module before this gate ran. They are here so a gate
	// that opens a human approval can bind it to what was approved: a template is mutable
	// and is re-read on every launch, so an approval keyed only on transport/mode/model/
	// workspace could be opened for one tool allowlist and spent on a wider one. References
	// and a version — never the template body, never instructions (minimal data).
	TemplateRef     string
	TemplateVersion int64
	AllowedTools    []string
	// TemplateBuiltin is true when that template is one of the engine's built-ins
	// (resolved from the store), so its allowlist is the engine's own confinement.
	TemplateBuiltin bool
	// SecretEnv names the vault secrets the child will receive as environment
	// variables: variable and secret NAMES, never values. Here for the same reason
	// as AllowedTools: an approval opened for these secrets cannot be spent on more.
	SecretEnv []SecretEnvRef `json:"SecretEnv,omitempty"`
	// RegistrySecrets names the vault secrets holding the package registry tokens
	// the profile's registries open for the launch (provider_profile_packages.go).
	// They are not the child's environment, so they are not SecretEnv and not in the
	// approval's plan hash; the session credential's scope names them so the hook
	// and the approval apply the run's redactor to the tool input.
	RegistrySecrets []SecretEnvRef `json:"RegistrySecrets,omitempty"`
	// GitRead names the repository binding the child gets a read credential for
	// (session_git_read.go): an approval opened without it cannot be spent with it.
	GitRead string `json:"GitRead,omitempty"`
	// Credentials names the managed credentials the child gets a way to use
	// (session_credentials.go): names only, so an approval opened without one cannot be
	// spent with it.
	Credentials []string `json:"Credentials,omitempty"`

	// --- The admission plane's three references. ---
	//
	// A launch ACQUIRES the claim on the session it is about to drive; it does not
	// verify one the caller presents, because a launch carries no claim token. These three carry the acquisition's outcome to
	// the gate, and the same holder/fence pair is STAMPED on the run row so every later
	// governed write compares against something durable rather than against a value the
	// server looked up for itself at the moment of asking.

	// Holder is WHO is launching, in the admission plane's terms. Over HTTP it is the
	// authenticated principal (runtime_api.go:69) and the request body has no way to
	// reach it — the create body carries no such field and the decoder rejects unknown
	// ones. It is NOT unforgeable to an in-process Go caller that builds this struct by
	// hand: LaunchIntent is exported and a gate takes it whole.
	Holder string
	// Fence is the authority token of the claim acquired for this launch, minted by the
	// store inside Claim. No caller-supplied value ever reaches it.
	Fence int64
	// ClaimSID is the canonical session the claim is over, resolved by the runtime so
	// the gate need not resolve it again — which also stops a DENIED launch from minting
	// identity as a side effect of the gate's own lookup.
	ClaimSID string

	// ProviderProfileRef / ProviderEnvironmentRef are the profile and execution
	// environment every launch was resolved to, references only — no home
	// path reaches a gate. They are here so a gate's
	// decision is bound to the terms the launch will actually run under.
	ProviderProfileRef     string
	ProviderEnvironmentRef string
	// ProviderRef is the provider the spend ledger records the run under, which a budget on
	// a provider names. Every launch computes it again, so no approval's terms carry it.
	ProviderRef string `json:"-"`

	// KeepLiveBearer asks the launch gate to evaluate all governance controls for an
	// already-running session (such as a live_hot model/effort switch) WITHOUT minting a
	// new session bearer, so the live child's active credential is never revoked.
	KeepLiveBearer bool `json:"-"`
	// DryRun asks the launch gate to evaluate governance controls read-only without
	// writing FinOps admission rows, opening or spending HITL approvals, or minting a
	// session bearer.
	DryRun bool `json:"-"`
}

// LaunchDecision is the gate's verdict AND the governance instructions the module
// applies to the launch. DENY-CLOSED BY CONTRACT when wired: a gate error or
// Allowed=false blocks the launch.
type LaunchDecision struct {
	Allowed bool
	Reason  string
	// InjectEnv is the governance environment the gate wants set on the launched
	// child ON TOP of the module's own env (e.g. the OLIVARES_HOOK_PEP_* the managed
	// PreToolUse hook reads to reach the governed PEP). It is authoritative over any
	// host value and is held in memory for the launch only — a per-session PEP bearer
	// is used and discarded, never persisted. Empty for the no-op default.
	InjectEnv []EnvVar
	// ContextPolicySummary is a short, non-sensitive description of the effective
	// launch context policy. The runtime records it in the lifecycle ledger's launch
	// event detail. Empty means no context policy was applied.
	ContextPolicySummary string
	// RecordIO instructs the runtime to record this run's bridged I/O as governed
	// ledger evidence (the gate sets it for CRITICAL/privileged or opted-in runs).
	RecordIO bool
	// DeniedStatus is the HTTP status the API should return for a denial (Allowed
	// false). 0 ⇒ 403 Forbidden (the deny-closed default). The budget gate sets 402
	// (PaymentRequired, hard cap) or 429 (TooManyRequests, throttle) so a session at
	// its budget cap fails the launch with the right code.
	DeniedStatus int
	// Critical marks a privileged launch — bypassPermissions/dontAsk, or a read-write
	// mount of a classified workspace — the launch that drove the CRITICAL HITL + the
	// mandatory I/O-recording floor. The runtime persists it on the run (non-sensitive)
	// so the portal can explain the session's governance posture.
	Critical bool
	// ApprovalRef is the governed HITL approval opened for a CRITICAL launch, or for one
	// another session starts outside its own folder (LaunchIntent.StartedOutside), so the
	// portal can deep-link the approval's live status. Empty when no approval was opened
	// (any other launch). A reference only — never the approval's contents.
	ApprovalRef string
}

// LaunchGate authorizes a launch/resume and returns the governance instructions
// (PEP env to inject, whether to record I/O). The budget, the CRITICAL-launch HITL
// and the PEP provisioning are wired behind this single seam; the
// default allows with no instructions so the runtime works standalone.
type LaunchApprovalReader interface {
	ApprovalStatus(context.Context, model.TenantID, LaunchIntent, string) (string, error)
}

type LaunchGate interface {
	Authorize(ctx context.Context, tenant model.TenantID, intent LaunchIntent) (LaunchDecision, error)
}

// allowLaunchGate is the unwired default (no policy → allow, no governance env, no
// recording).
type allowLaunchGate struct{}

func (allowLaunchGate) Authorize(context.Context, model.TenantID, LaunchIntent) (LaunchDecision, error) {
	return LaunchDecision{Allowed: true}, nil
}

// ---------------------------------------------------------------------------
// StopGate — the estate kill-switch pre-flight (additive).
// ---------------------------------------------------------------------------

// StopDims is the references-only attribution the stop check scopes on.
type StopDims struct {
	RunRef   string
	AgentRef string
	// The session's subject for the scoped stops (A9 row 9.2): the account that
	// launched it, that account's groups at launch, the references of its provider
	// (the AI tool, the provider profile, the provider record) and the node it runs
	// on ("" is this engine). An empty field matches no scoped stop.
	OwnerRef     string
	GroupRefs    []string
	ProviderRefs []string
	NodeRef      string
}

// stopDimsOf builds a session's stop dimensions from what its launch or resume knows. A
// provider stop names the AI tool (the profile's driver: claude, codex …), the provider
// profile or the provider record; the transport is how the process is driven and names no
// provider.
func stopDimsOf(runRef, agentRef string, owner model.ID, groups []string, node string, home *ProviderHomeSnapshot) StopDims {
	d := StopDims{RunRef: runRef, AgentRef: agentRef, NodeRef: strings.TrimSpace(node), GroupRefs: slices.Clone(groups)}
	if !owner.IsZero() {
		d.OwnerRef = owner.String()
	}
	add := func(ref string) {
		if ref = strings.TrimSpace(ref); ref != "" && !slices.Contains(d.ProviderRefs, ref) {
			d.ProviderRefs = append(d.ProviderRefs, ref)
		}
	}
	if home != nil {
		add(home.Driver)
		add(home.ProfileID)
		add(home.ProviderRecordRef)
	}
	return d
}

// StopDecision is the kill-switch verdict. DENY-CLOSED BY CONTRACT when wired:
// callers treat a gate ERROR as stopped (an unreadable stop state never means go).
type StopDecision struct {
	Stopped bool
	StopRef string
	Scope   string
}

// StopGate reports whether an active emergency stop freezes a launch/resume.
type StopGate interface {
	Check(ctx context.Context, tenant model.TenantID, dims StopDims) (StopDecision, error)
}

// allowStopGate is the unwired default (no stop state → allow).
type allowStopGate struct{}

func (allowStopGate) Check(context.Context, model.TenantID, StopDims) (StopDecision, error) {
	return StopDecision{}, nil
}

// ---------------------------------------------------------------------------
// PreviewGate — the browser-preview pre-flight (additive).
// ---------------------------------------------------------------------------

// PreviewIntent is what a preview is opened for: who asks, and which run and port.
type PreviewIntent struct {
	// Principal is the authenticated caller, carried in memory to the gate only.
	Principal auth.Principal `json:"-"`
	RunRef    string
	// WorkspaceID is the run's stored workspace, the one the route authorized.
	WorkspaceID model.ID
	Port        int
}

// PreviewDecision is the gate's verdict. DENY-CLOSED BY CONTRACT when wired: a
// gate error or Allowed=false opens no preview.
type PreviewDecision struct {
	Allowed bool
	Reason  string
	// Authority retains a wired gate's exact mutation question through issuance.
	// Nil is the standalone default; a non-nil value must be verified and pinned
	// in the same transaction that records the preview link.
	Authority *PreviewAuthority `json:"-"`
}

// PreviewAuthority binds the retained authorization to this preview intent.
// It is process-local evidence, never a durable permit or a bearer credential.
type PreviewAuthority struct {
	Intent        PreviewIntent
	Request       auth.Request
	Authorization auth.RouteMutationAuthorization
}

// PreviewGate authorizes a browser preview of a run's port before its link is
// minted. The default allows, so the runtime works standalone.
type PreviewGate interface {
	Authorize(ctx context.Context, tenant model.TenantID, intent PreviewIntent) (PreviewDecision, error)
}

// allowPreviewGate is the unwired default (no policy → allow).
type allowPreviewGate struct{}

func (allowPreviewGate) Authorize(context.Context, model.TenantID, PreviewIntent) (PreviewDecision, error) {
	return PreviewDecision{Allowed: true}, nil
}

// ---------------------------------------------------------------------------
// Recorder — governed I/O recording (additive).
// ---------------------------------------------------------------------------

// RecordedFrame is one bridged I/O frame offered to the governed recorder. The
// default sink drops it; recording, when wired, anchors a PayloadHash
// and applies its own redaction — this seam never decides retention itself.
type RecordedFrame struct {
	Seq    int64
	Stream string
	Data   []byte
	At     time.Time
}

// SessionCostSample is what ONE governed turn of an operated session cost, as the
// provider itself reported it on its own result frame. It is the module's own
// shape on purpose: the composition root maps it onto the estate's cost-sample
// bus (cmd/olivares), so this module depends on no observation vocabulary and no
// FinOps type.
//
// Every field is a reference, a count or money. There is no prompt, no
// completion, no credential and no path.
type SessionCostSample struct {
	// RunRef is the operated session; SessionRef is its canonical session identity
	// when admission gave it one.
	RunRef     string
	SessionRef string
	// ModelRef is the model the provider reported using. Empty means the driver
	// reported a cost without naming a model, which is recorded as such.
	ModelRef string
	// ProviderRef is the driver that was billed (claude, codex, grok, …).
	ProviderRef string
	// WorkspaceRef is the operator-facing workspace this run named, for the
	// finance workspace dimension. Empty when the run named none.
	WorkspaceRef string
	// AgentRef is the authenticated agent identity that drove the launch, for
	// per-agent chargeback. Empty for a human-driven session.
	AgentRef string

	// InputTokens is the TOTAL input volume (uncached + cache-write + cache-read),
	// which is the meaning the estate's cost sample documents; the two cache
	// counters below are a breakdown OF it, not an addition to it.
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	// CostMicroUSD is this turn's cost in millionths of a US dollar.
	CostMicroUSD int64
	// CostFromProviderClient records that the money above came from the official
	// CLI's OWN result frame rather than from a token count this plane priced.
	//
	// It is not "billed". The estate's cost vocabulary reserves `billed` for a
	// figure the provider's own COST API reported and a finance team can reconcile
	// against an invoice; an official CLI's `total_cost_usd` is the client's own
	// arithmetic over its own usage. The consumer therefore labels these samples
	// estimated, and this flag says which shape produced them instead of implying
	// an authority nobody granted.
	CostFromProviderClient bool
	// OccurredAt is when the turn's result frame arrived.
	OccurredAt time.Time
}

// TurnTokens is one turn's metered tokens, split the way list prices are.
type TurnTokens struct {
	UncachedInput, CacheRead, CacheWrite, Output int64
}

// ListPricer is the cost of t at provider's declared list price for modelRef,
// in micro-USD; ok is false when it has no price for them. The composition root
// supplies the release-embedded genai-prices table.
type ListPricer func(provider, modelRef string, t TurnTokens) (costMicroUSD int64, ok bool)

// LimitResetSource is when the used-up usage windows of one AI tools login lift: the
// windows `olivares tool providers` shows for that instance. ok is false when none of
// them is used up, or the login has not reported its windows yet. The run's limit falls
// back to it when its tool's own result names no reset time (runtime_limit.go).
type LimitResetSource func(ctx context.Context, tenant model.TenantID, instance string) (resetsAt time.Time, ok bool)

// SessionCostSink posts a governed turn's cost to the tenant's spend ledger.
//
// Unwired is a named gap, not a default. There is no no-op implementation here:
// the module warns once per run that the session's cost reaches no ledger (a real
// turn with a real price and no sample on the ledger), so that state can never look
// like success. The session's own counters are recorded either way.
type SessionCostSink interface {
	PublishSessionCost(ctx context.Context, tenant model.TenantID, sample SessionCostSample) error
}

// Recorder receives the live I/O of an operated session for governed recording.
// Record is offered one bridged frame; Finalize is called once when the session's
// I/O ends (the process exited and the output drained) so the recorder can flush and
// seal its evidence chain. A recording failure stops a recorded run and a seal
// failure makes its terminal state failed, with a safe I/O evidence reason. The
// bridge keeps draining output during teardown. The recorder retains a failed
// seal for retry. The LaunchGate flags every CRITICAL session for recording, and
// the engine composition wires its recorder together with that gate.
type Recorder interface {
	Record(ctx context.Context, tenant model.TenantID, runRef string, frame RecordedFrame) error
	Finalize(ctx context.Context, tenant model.TenantID, runRef string) error
}

// noopRecorder is the unwired default: it records nothing.
type noopRecorder struct{}

func (noopRecorder) Record(context.Context, model.TenantID, string, RecordedFrame) error {
	return nil
}

func (noopRecorder) Finalize(context.Context, model.TenantID, string) error { return nil }
