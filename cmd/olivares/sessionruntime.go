// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/driverfacts"
	executor "github.com/olivaresai/olivares/core/runtime/executor"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// sessionruntime.go is the OPERATE seam adapter: it wires the concrete
// session RUNNER (the native streaming process launcher) and the secret-less
// inference CREDENTIAL source into module II's operate runtime. Like
// deployexec.go (deploy↔executor) and sandboxrt.go, it is a composition-root
// adapter — the ONLY layer that bridges the AGPL module to the AGPL core runtime.
// The module never imports the runner/credential implementations; it depends only
// on its own deny-closed seams, so can later swap the credential source for a
// full per-tenant claude-wif exchange behind the SAME seam.
//
// DENY-CLOSED: no runner ⇒ no launch. The Community host runner bridges stdio
// PIPES, because the transport this module launches is a stdio protocol.
//
// ⛔ IT IS NOT A PSEUDO-TERMINAL, AND THAT IS MEASURED, NOT PREFERRED. This line
// wired sessions.NewPTYRunner in an earlier revision. Claude Code 2.1.275
// with the stream-json argv this module builds (`--print`) REFUSES a terminal on
// stdin: it writes `Error: Input must be provided either through stdin or as a
// prompt argument when using --print` on stderr and exits 1 without a single
// protocol frame, so every managed Community run would have failed against the
// real binary. sessions.NewPTYRunner stays implemented and covered for the
// interactive form that will need it; the transport a launch form requires is
// declared once, in cliruntime.LaunchTransport. The overlay Identity & Scale
// listener is neither of these runners.
//
// ⛔ AND THE RUNNER IS NO LONGER NAMED HERE: IT IS ASKED FOR. Naming the right
// runner in this file made the declaration decorative — sessionRunnerOption
// resolves it through sessions.NewOfficialRunner, so changing
// cliruntime.LaunchTransport for a kind changes what production launches.
//
// The inference credential is the load-bearing deny-closed default — without a
// configured short-lived token source, a stream-json launch fails closed (no
// static key). Two credential sources, both opt-in and deny-closed (the module is
// unchanged either way — it only sees a Credential whose Token it injects as
// ANTHROPIC_AUTH_TOKEN):
//   - WIF (preferred): the in-process claude-wif/SPIFFE exchange — wifbroker.go
//     mints a short-lived sk-ant-oat per launch under the tenant's federation rule,
//     removing the operator's external attester sidecar. Opt-in via
//     OLIVARES_SESSION_RUNTIME_WIF; a mint failure denies the launch (no static fallback).
//   - FILE (compat): the executor's rotated FILE source — an EXTERNAL WIF/SPIFFE
//     refresher the operator already runs writes a short-lived token to the path; we read
//     it per launch and discard it. The compatibility path for deployments not yet on WIF.

const (
	// envSessionTokenFile is the path template of the rotated, short-lived
	// inference token an external WIF/SPIFFE refresher writes (deny-closed when unset).
	envSessionTokenFile = "OLIVARES_SESSION_RUNTIME_TOKEN_FILE"
	// envSessionTokenTTL is the asserted lifetime of a freshly-read token
	// (match the refresher's rotation cadence; default 15m).
	envSessionTokenTTL = "OLIVARES_SESSION_RUNTIME_TOKEN_TTL"
	// envSessionBaseURL routes operated sessions' inference through Olivares' own
	// gateway (ANTHROPIC_BASE_URL) so it is PEP/budget/model-governed.
	envSessionBaseURL = "OLIVARES_SESSION_RUNTIME_BASE_URL"
	// envSessionClaudeBin overrides the launched executable (default "claude").
	envSessionClaudeBin = driverfacts.ClaudeRuntimeBinEnv
	// envSessionCodexBin names the OFFICIAL Codex CLI this node may operate, and
	// naming it is what REGISTERS the driver. Readiness is per driver on purpose
	// (RATIFIED §3): there is no shared switch that turns several providers on, and
	// an operator who has not pinned an official binary gets a profile that is
	// honestly observable and honestly not launchable rather than a launch that
	// resolves some `codex` off the PATH.
	envSessionCodexBin = driverfacts.CodexRuntimeBinEnv
	// envSessionGrokBin names the OFFICIAL Grok CLI this node may operate. It is a
	// SEPARATE registration from the Codex one, deliberately: readiness is per driver
	// (RATIFIED §3), so an operator who has pinned one official binary and not the
	// other gets exactly one operable driver, and the Claude path is unaffected by
	// both. There is no switch that turns several providers on at once.
	envSessionGrokBin = driverfacts.GrokRuntimeBinEnv
	// envSessionOpenCodeBin names the OFFICIAL OpenCode CLI this node may operate.
	// Readiness is per driver (RATIFIED §3): pinning this binary registers the
	// OpenCode ACP driver and does not turn Codex, Grok or Claude on.
	envSessionOpenCodeBin = driverfacts.OpenCodeRuntimeBinEnv
	// envSessionGeminiBin names the OFFICIAL Gemini CLI this node may operate;
	// pinning it registers the Gemini ACP driver and turns no other driver on.
	envSessionGeminiBin = driverfacts.GeminiRuntimeBinEnv
	// envSessionCursorBin names the OFFICIAL Cursor CLI (`agent`) this node may operate;
	// pinning it registers the Cursor ACP driver and turns no other driver on.
	envSessionCursorBin = driverfacts.CursorRuntimeBinEnv
	// envSessionAntigravityBin overrides the Antigravity ACP executable (`agy_acp_server.par`).
	envSessionAntigravityBin = driverfacts.AntigravityRuntimeBinEnv
	// envSessionsSFTPListen is the address (host:port) the SFTP and SCP access to a folder
	// listens on. Unset it is off, the console shows no Connect card and nothing listens.
	envSessionsSFTPListen = "OLIVARES_SESSIONS_SFTP_LISTEN"
	// sessionSFTPHostKeyFile keeps the listener's host key in the data directory.
	sessionSFTPHostKeyFile = "sftp-host-key"
)

// buildSessionRuntimeOptions assembles the operate-runtime options for module II
// from the environment. The runner is wired from the launch-form declaration
// (sessionRunnerOption) and is absent only when that declaration cannot be
// served by one runner; the credential source is wired only when a token file
// is configured (otherwise launches stay deny-closed). The governance gates (LaunchGate/StopGate/Recorder) are left at
// their additive defaults here — Late-binds the real PEP/budget/kill-switch/
// recording adapters.
func buildSessionRuntimeOptions(getenv func(string) string, broker *wifCredentialBroker, dataDir string, log *slog.Logger) []sessions.Option {
	opts := sessionRunnerOption(getenv, exec.LookPath, dataDir, log)
	// HC1: the host-tools read's adapter. It captures its locations here and
	// detects nothing until a request asks (hosttools.go). It is given the ENGINE's
	// own data directory, never the environment default: an official CLI installed
	// into `<data-dir>/tools` is what registers its driver at the next boot, and
	// re-deriving the root here made that fail for every engine started with
	// --data-dir (measured 2026-09-18).
	obs := newHostToolObserverForDataDir(dataDir, getenv)
	opts = append(opts, sessions.WithHostToolObserver(obs))
	// OpenCode's glob and grep run the ripgrep installing OpenCode placed.
	if obs.rootErr == nil {
		opts = append(opts, sessions.WithOpenCodeSearchDir(toolinstall.Ripgrep(obs.root)))
		// A person's terminal runs the tools installed there, and only those.
		opts = append(opts, sessions.WithManagedToolRoot(obs.root))
	}
	// the session-workspace root is NOT wired here. It is bound after
	// construction by useSessionWorkspaceRoot, through the door that REPORTS a
	// refusal — an Option cannot return one, and a refused root that nobody hears
	// about is a node whose unworkspaced launches all fail with a reason only the
	// caller of the first one ever reads.

	if bin := strings.TrimSpace(getenv(envSessionClaudeBin)); bin != "" {
		opts = append(opts, sessions.WithProgram(bin))
	}
	// A driver with no pinned binary runs the tool installed on this node, found
	// AT LAUNCH: the newest verified managed install, then the engine's PATH. A
	// tool installed from the console is used at once, with no restart and no
	// environment variable; the variables above stay as explicit overrides.
	opts = append(opts, sessions.WithProgramResolver(func(driver string) string {
		return installedSessionProgram(obs, driver, exec.LookPath)
	}, func(ctx context.Context, driver, version string) (string, error) {
		if obs.rootErr != nil {
			return "", obs.rootErr
		}
		in, err := toolInstallEngine(ctx).InstalledVersion(ctx, obs.root, driver, version)
		return in.Executable, err
	}), sessions.WithInstalledVersions(func(ctx context.Context, driver string) ([]string, error) {
		if obs.rootErr != nil {
			return nil, obs.rootErr
		}
		releases, err := toolInstallEngine(ctx).InstalledReleases(ctx, obs.root, driver)
		versions := make([]string, len(releases))
		for i, in := range releases {
			versions[i] = in.Version
		}
		return versions, err
	}))
	// A profile's binary path: chosen only from the executables this engine's own
	// detection treats as the tool (toolBinaries.list, which runs none of them), and
	// version-probed before each launch by the same bounded, confined probe an
	// administrator's Detect runs (toolBinaries.probe).
	if obs.rootErr == nil {
		installer := toolInstallEngine(context.Background())
		installer.SetTrackedChildCommand(confinedToolCommand(dataDir))
		home, _ := os.UserHomeDir()
		b := toolBinaries{detect: installer.Detect, root: obs.root, home: home, path: getenv("PATH")}
		opts = append(opts, sessions.WithToolBinaries(b.list, b.probe))
	}
	// GET /tools carries the compatibility of the release a session runs. It
	// only informs: nothing above reads it, so a launch is never refused because of it.
	if obs.rootErr == nil {
		opts = append(opts, sessions.WithToolCompatibility(func(ctx context.Context, driver string) (string, string, string) {
			return toolCompatibility(ctx, obs.root, driver, exec.LookPath)
		}))
	}
	// Claude sessions get Olivares' tool-call hooks when the PEP is mounted.
	if self, err := os.Executable(); err == nil && filepath.IsAbs(dataDir) {
		opts = append(opts, sessions.WithClaudeHookPEP(dataDir, self))
	}
	// Images attached to a message are kept under the data directory, per tenant and
	// session, never in the folder a session works in.
	opts = append(opts, sessions.WithAttachmentRoot(filepath.Join(dataDir, sessionAttachmentDirName)))
	// So are the copies of its folder that each turn starts from (run_checkpoints.go).
	opts = append(opts, sessions.WithCheckpointRoot(filepath.Join(dataDir, sessionCheckpointDirName)))
	// And the output history of each open terminal, so it is read again after a restart.
	opts = append(opts, sessions.WithTerminalHistoryRoot(filepath.Join(dataDir, sessionTerminalHistoryDirName)))
	// SFTP and SCP to a folder is optional: off until an address is named.
	if addr := strings.TrimSpace(getenv(envSessionsSFTPListen)); addr != "" && filepath.IsAbs(dataDir) {
		opts = append(opts, sessions.WithSFTP(addr, filepath.Join(dataDir, sessionSFTPHostKeyFile)))
	}
	// The version Olivares presents to an official CLI's handshake is the BUILD's,
	// never a constant the module invented.
	opts = append(opts, sessions.WithProductVersion(version))
	pinOfficialSessionDriver(&opts, getenv, log, obs, envSessionCodexBin, "codex", firstHourCodexDriver,
		"authentication", "per profile: "+sessions.AuthSourceAccountHome+" or "+sessions.AuthSourceManagedInjection+" (managed needs its own governed adapter)")
	pinOfficialSessionDriver(&opts, getenv, log, obs, envSessionGrokBin, "grok", sessions.NewGrokDriver,
		"transport", "agent --no-leader stdio (owned child, ACP over stdio; never a leader, server or relay)")
	pinOfficialSessionDriver(&opts, getenv, log, obs, envSessionOpenCodeBin, "opencode", sessions.NewOpenCodeDriver,
		"transport", "acp --hostname 127.0.0.1 --print-logs --log-level ERROR, on OpenCode 2 acp (owned child, ACP over stdio; never serve, web, attach or an external listener)")
	pinOfficialSessionDriver(&opts, getenv, log, obs, envSessionGeminiBin, "gemini-cli", sessions.NewGeminiDriver,
		"transport", "--acp (owned child, ACP over stdio; never a relaunched copy)")
	pinOfficialSessionDriver(&opts, getenv, log, obs, envSessionCursorBin, "cursor", sessions.NewCursorDriver,
		"transport", "acp (owned child, ACP over stdio; the account login stays in the profile home, never a browser on this host)")
	// Every ACP Registry agent with sessions runs on the one generic ACP driver; its program
	// is resolved at launch like the others' (a managed install, else PATH), unless pinned by
	// its declared RuntimeBinEnv override.
	for _, key := range sessions.ACPDriverKeys() {
		d, err := sessions.NewACPDriver(key)
		if err != nil {
			if log != nil {
				log.Warn("session runtime: an ACP Registry agent has no driver on this node", "driver", key, "error", err)
			}
			continue
		}
		opts = append(opts, sessions.WithProviderDriver(d))
		if facts, ok := driverfacts.Lookup(key); ok && facts.RuntimeBinEnv != "" {
			if bin := strings.TrimSpace(getenv(facts.RuntimeBinEnv)); bin != "" {
				opts = append(opts, sessions.WithDriverProgram(key, bin))
			}
		}
	}
	if base := strings.TrimSpace(getenv(envSessionBaseURL)); base != "" {
		opts = append(opts, sessions.WithInferenceBaseURL(base))
	}
	if src, kind := sessionCredentialSourceWithDiagnostics(getenv, broker, log); src != nil {
		opts = append(opts, sessions.WithCredentialSource(src))
		if log != nil {
			log.Info("session runtime: inference credential source wired", "source", kind)
		}
	} else if log != nil {
		log.Info("session runtime: no inference credential source configured; stream-json launches are deny-closed",
			"set", envSessionRuntimeWIF+" (in-process WIF mint) or "+envSessionTokenFile+" (rotated token file)")
	}
	// wire the DLP classifier for governed file reads (the deterministic
	// catalog — zero-egress, reproducible). Default-on: a `label`-mode workspace gets
	// sensitivity labels, and a `deny`-mode workspace can refuse a sensitive read
	// (without it, deny-mode fails closed — see the module seam).
	opts = append(opts, sessions.WithClassifier(securityWorkspaceClassifier{}))
	opts = append(opts, sessionConfinementOption(dataDir, log))
	if opt := sessionConfinementEnvOption(getenv, log); opt != nil {
		opts = append(opts, opt)
	}
	opts = append(opts, sessionLimitsOption(getenv, log))
	opts = append(opts, sessionStartsOption(getenv, log))
	return opts
}

// sessionConfinementEnvOption wires OLIVARES_SESSION_CONFINEMENT when set.
func sessionConfinementEnvOption(getenv func(string) string, log *slog.Logger) sessions.Option {
	raw := strings.TrimSpace(getenv(sessions.SessionConfinementEnv))
	switch strings.ToLower(raw) {
	case "", "auto":
		return nil
	case "required":
		if log != nil {
			log.Info("session runtime: full process confinement is required for every session", "configured_by", sessions.SessionConfinementEnv)
		}
		return sessions.WithRequiredProcessView(true)
	default:
		if log != nil {
			log.Error("session runtime: unrecognized session confinement mode; session launches will fail closed",
				"configured_by", sessions.SessionConfinementEnv,
				"expected", "required or auto")
		}
		return sessions.WithRequiredProcessView(true)
	}
}

// sessionConfinementOption confines every session child: it may write its
// folder, its account homes and its own temporary directory, and can never
// reach the engine data directory (the database, secret-store.key), the engine
// configuration or the CLI credentials of the user the engine runs as.
func sessionConfinementOption(dataDir string, log *slog.Logger) sessions.Option {
	protect := sessionProtectPaths(dataDir)
	if log != nil {
		state := confine.Probe()
		if state.Mode == confine.ModeLandlock {
			log.Info("session runtime: session processes are confined to their folder", "confinement", state.String(), "protected", protect, "limits", confine.SessionLimits())
		} else {
			log.Warn("session runtime: session launches are refused on this node; enable Landlock and run olivares doctor", "reason", state.Reason)
		}
	}
	confinement := sessions.WithConfinement(protect, true)
	credentials := sessions.WithCredentialDataDir(dataDir)
	// The names the edition keeps in the data directory are server data entries too.
	entries := sessions.WithServerDataEntries(thisEdition.serverDataEntries...)
	home := sessions.WithFolderHome("")
	if filepath.IsAbs(dataDir) { // as boot takes it, spaces included
		home = sessions.WithFolderHome(filepath.Join(filepath.Clean(dataDir), folderHomeDirName))
	}
	return func(m *sessions.Module) {
		confinement(m)
		credentials(m)
		entries(m)
		home(m)
	}
}

// folderHomeDirName is the subdirectory of the data directory a deployment keeps the
// folders it registers in: the packages create it (packaging/systemd/olivares.service.d/agentops.conf),
// the Server appliance labels it for the tools (appliance/selinux/olivares.fc) and the
// documentation registers folders there, so a refused registration names it
// (sessions.WithFolderHome). It holds no server data and is no server data entry; the folder
// home itself holds every person's folders and is never one folder.
const folderHomeDirName = "workspaces"

// serverConfigDir holds the configuration that the operator writes for the engine. Only a test
// changes it.
var serverConfigDir = "/etc/olivares"

// sessionProtectPaths are what a confined child never reaches: the engine data
// directory, the engine configuration and the engine user's olivares configuration. A
// relative data directory is the one the engine opens from its working directory. One of the
// engine's own MCP servers reads single files of the configuration (ownMCPServerFile).
func sessionProtectPaths(dataDir string) []string {
	protect := []string{serverConfigDir}
	if dataDir != "" { // as boot takes it, spaces included
		protect = append(protect, absOrSame(dataDir))
	}
	if dir, err := os.UserConfigDir(); err == nil {
		protect = append(protect, filepath.Join(dir, "olivares"))
	}
	return protect
}

// sessionWorkspaceDirName is the subdirectory of the data directory that holds
// one directory per session that named no registered workspace. It sits beside
// `tools` and the store, under the data directory's own 0700 and its .gitignore.
const sessionWorkspaceDirName = "session-workspaces"

// personalFilesDirName is the subdirectory of the data directory that holds each
// person's own folder, "My files" (<data>/files/<user-id>), so the backup and the
// pre-upgrade snapshot of the data directory cover it.
const personalFilesDirName = "files"

// sessionWorkspaceRootFor derives that root from the engine's resolved data
// directory. An empty or relative data directory yields NO root, which the module
// treats as deny-closed: a guessed absolute path would be worse than a refusal,
// because it would put a session's files somewhere nobody configured.
func sessionWorkspaceRootFor(dataDir string) string {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" || !filepath.IsAbs(dataDir) {
		return ""
	}
	return filepath.Join(filepath.Clean(dataDir), sessionWorkspaceDirName)
}

// useSessionWorkspaceRoot binds that root at BOOT, through the module's
// error-returning door, and reports what the node ended up able to do.
//
// ⛔ WHY NOT THE OPTION, MEASURED 2026-09-18. `WithSessionWorkspaceRoot` cannot
// return anything — an Option is `func(*Module)` — so a refused root left this
// engine silently unable to launch any session without a registered workspace,
// and the only place that said so was the 503 the FIRST such launch returned to
// whoever happened to make it. The validation existed and had no production
// caller: the refusal is a configuration fact, and configuration facts belong in
// the boot log, once, with their remedy.
//
// The state is READ BACK from the module rather than inferred from the return,
// so the line describes what the node is actually doing. A refusal is not fatal
// to the engine: every other launch, and every launch that names a registered
// workspace, is unaffected — so this reports and continues.
func useSessionWorkspaceRoot(m *sessions.Module, dataDir string, log *slog.Logger) error {
	if m == nil {
		return nil
	}
	root := sessionWorkspaceRootFor(dataDir)
	if root == "" {
		if log != nil {
			log.Warn("session runtime: no data directory is known here, so a session without a workspace cannot be given a directory of its own and is refused",
				"effect", "launches that name a registered workspace are unaffected",
				"why", "the alternative would be the engine's own working directory, which a governed session must never inherit")
		}
		return nil
	}
	err := m.UseSessionWorkspaceRoot(root)
	if err == nil && m.SessionWorkspaceRootConfigured() {
		if log != nil {
			log.Info("session runtime: a session with no registered workspace gets a directory of its own",
				"root", root,
				"removed", "when the operator releases the session, unless a registered workspace claims that path")
		}
		return nil
	}
	if err == nil {
		err = errors.New("the module did not take the root and reported no reason")
	}
	if log != nil {
		log.Error("session runtime: the session-workspace root derived from this engine's data directory was REFUSED, so a session with no registered workspace is deny-closed on this node",
			"root", root,
			"remedy", err.Error(),
			"unaffected", "launches that name a registered workspace")
	}
	return err
}

// sessionAttachmentDirName is the subdirectory of the data directory that holds the
// images attached to session messages.
const sessionAttachmentDirName = "session-attachments"

// sessionCheckpointDirName is the subdirectory of the data directory that holds the
// copies of a session's folder that each of its turns started from.
const sessionCheckpointDirName = "session-checkpoints"

// sessionTerminalHistoryDirName is the subdirectory of the data directory that holds the
// output history of each open terminal, read again after a restart.
const sessionTerminalHistoryDirName = "terminal-history"

const (
	// sessionWorktreeDirName is the subdirectory of the data directory that holds
	// the git worktree of every session launched with the "new worktree" option.
	sessionWorktreeDirName = "session-worktrees"
	// envSessionWorktreeDir moves that directory; envSessionWorktreeBranchPrefix
	// changes the prefix of the branch each worktree gets (default "olivares/").
	// Bootstrap overrides, like the other OLIVARES_SESSION_* variables: the defaults
	// work with neither set.
	envSessionWorktreeDir          = "OLIVARES_SESSION_WORKTREE_DIR"
	envSessionWorktreeBranchPrefix = "OLIVARES_SESSION_WORKTREE_BRANCH_PREFIX"
)

// sessionWorktreeRootFor is the directory session worktrees live in: the operator's
// override when one is set, else a directory of the engine's own beside the session
// workspaces. Neither known yields no root, and the option is then refused (only
// that option), never guessed.
func sessionWorktreeRootFor(dataDir, override string) string {
	if override = strings.TrimSpace(override); override != "" {
		return override
	}
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" || !filepath.IsAbs(dataDir) {
		return ""
	}
	return filepath.Join(filepath.Clean(dataDir), sessionWorktreeDirName)
}

// useSessionWorktrees binds that directory and the branch prefix at boot through the
// module's error-returning door, and reports what the node ended up able to do. A
// refusal does not stop the engine: it refuses the worktree option and nothing else.
func useSessionWorktrees(m *sessions.Module, dataDir string, getenv func(string) string, log *slog.Logger) error {
	if m == nil {
		return nil
	}
	root := sessionWorktreeRootFor(dataDir, getenv(envSessionWorktreeDir))
	if root == "" {
		if log != nil {
			log.Warn("session runtime: no data directory is known here, so the new worktree option is refused",
				"effect", "sessions in the workspace folder itself are unaffected",
				"set", envSessionWorktreeDir)
		}
		return nil
	}
	if err := m.UseSessionWorktrees(root, getenv(envSessionWorktreeBranchPrefix)); err != nil {
		if log != nil {
			log.Error("session runtime: the session worktree directory was REFUSED, so the new worktree option is refused on this node",
				"root", root,
				"remedy", err.Error(),
				"unaffected", "sessions in the workspace folder itself")
		}
		return err
	}
	if log != nil {
		log.Info("session runtime: a session launched with a new worktree gets a git worktree and branch of its own",
			"root", root,
			"removed", "when the session is released, if its branch is merged and the worktree is clean, or the person confirms")
	}
	return nil
}

func pinOfficialSessionDriver(
	opts *[]sessions.Option,
	getenv func(string) string,
	log *slog.Logger,
	obs *hostToolObserver,
	envName, driver string,
	newDriver func() sessions.ProviderDriver,
	extraKey, extraVal string,
) {
	// The driver is registered whether or not its CLI is installed yet: the
	// program is resolved at launch (WithProgramResolver), so installing it from
	// the console makes it launchable without a restart. A missing CLI is
	// reported by the launch-readiness program check, with the action.
	*opts = append(*opts, sessions.WithProviderDriver(newDriver()))
	bin := strings.TrimSpace(getenv(envName))
	if bin != "" {
		*opts = append(*opts, sessions.WithDriverProgram(driver, bin))
	}
	if log == nil {
		return
	}
	pin, source := bin, "environment"
	if pin == "" {
		pin, source = installedSessionProgram(obs, driver, exec.LookPath), "installed"
	}
	if pin == "" {
		log.Info("session runtime: the "+driver+" driver is registered; its CLI is not installed on this node yet",
			"install", "AI tools in the console, or olivares agent tool install --driver "+driver,
			"or", envName+" to a pinned official binary")
		return
	}
	args := []any{"program", pin, "pin", source}
	if extraKey != "" {
		args = append(args, extraKey, extraVal)
	}
	log.Info("session runtime: the official "+driver+" driver is operable on this node", args...)
}

// firstHourCodexDriver is the Codex driver every product session uses: it writes
// inside its workspace, retaining its own sandbox when the actual startup probe
// succeeds (modules/sessions/driver_codex_sandbox_probe.go), and asks before every
// command and edit it does not consider
// trusted (approval "untrusted"). Each request is answered at once by the
// session's Olivares policy (authorizeProviderApproval): allow approves, deny
// declines, ask waits in the in-process approval queue. It used to send none
// (approval "never"), so no policy could ask about or deny a Codex command.
// "Full" gets the same: a deny or ask rule can apply at any time during a
// session, so the policy is always asked.
func firstHourCodexDriver() sessions.ProviderDriver {
	d, err := sessions.NewCodexDriverWithPolicy(sessions.CodexPolicy{
		Approval: sessions.CodexApprovalPolicy{Mode: sessions.CodexApprovalUntrusted},
		Sandbox:  sessions.CodexSandboxWorkspaceWrite,
	})
	if err != nil {
		return sessions.NewCodexDriver()
	}
	return d
}

// installedSessionProgram is the executable a driver with no pinned binary runs:
// the newest verified managed install under the engine's data directory, then
// the official program name on the engine's PATH, else "". Cursor is the exception:
// its program is the generic name `agent`, so only its managed install or an explicit
// administrator pin is executed; an arbitrary PATH entry never receives its login home.
//
// Claude Code goes through the verified check first. The observer cannot call a
// Claude release installed (its verifier is unavailable on purpose), so its verdict is
// never kept and asking it first hashed the whole executable on every lookup: 251 MB per
// AI tools status, resolve and launch, which stalled the first hour on a busy disk
// . The verified check keeps its result while the release is unchanged. The verified
// check's "" is final for Claude: the observer would only hash the executable again and still
// not call it installed, so the lookup goes to the PATH. This "claude" and the one in
// verifiedManagedProgram change together.
func installedSessionProgram(obs *hostToolObserver, driver string, lookPath func(string) (string, error)) string {
	if managed := verifiedManagedProgram(obs, driver); managed != "" {
		return managed
	}
	if driver != "claude" {
		if managed := obs.latestProgram(driver); managed != "" {
			return managed
		}
	}
	facts, ok := driverfacts.Lookup(driver)
	if !ok || !facts.Session {
		return ""
	}
	if facts.NoPATHFallback {
		return ""
	}
	if p, err := lookPath(facts.Program); err == nil {
		return p
	}
	return ""
}

// verifiedManagedProgram re-checks a managed Claude install's retained signature
// with the pinned release key (in process, no network), the check the host-tool
// observer deliberately never runs because it executes nothing. It runs whenever a
// program lookup asks for Claude's (a launch, the AI tools status, the resolve rule)
// and keeps its result while the release is unchanged. A variable so tests stay hermetic.
var verifiedManagedProgram = func(obs *hostToolObserver, driver string) string {
	if driver != "claude" || obs == nil || obs.rootErr != nil || obs.root == "" {
		return ""
	}
	in, ok, err := toolInstallEngine(context.Background()).LatestInstalled(context.Background(), obs.root, driver)
	if err != nil || !ok || strings.TrimSpace(in.Executable) == "" {
		return ""
	}
	return in.Executable
}

// sessionRunnerOption wires the session RUNNER the launch forms DECLARE they
// need, and wires none when the declaration cannot be resolved.
//
// ⛔ IT DOES NOT NAME A RUNNER, AND THAT IS THE POINT. This line used to read
// `sessions.WithRunner(sessions.NewProcRunner())`: the right runner, chosen for
// the right reason, by a line that did not read the reason. An independent
// review measured the consequence on 2026-09-18 — the transport declaration
// (cliruntime.LaunchTransport) governed only the cliruntime driver, which has no
// production caller, so this line and the declaration could disagree for ever
// and every managed session would die on stderr with nothing red. Asking the
// factory is what makes the declaration decide what production launches.
//
// A refusal leaves the module DENY-CLOSED (no runner ⇒ every launch fails
// closed) and says so at ERROR. That is the honest answer to "the declared
// transports of the official CLIs disagree, and I hold one runner": launching
// some of them on a transport their own CLI refuses would be worse than
// launching none, because the refusal is visible and the wrong transport is a
// child that exits 1 before its first protocol frame.
func sessionRunnerOption(getenv func(string) string, lookPath func(string) (string, error), dataDir string, log *slog.Logger) []sessions.Option {
	runner, err := sessions.NewOfficialRunner(cliruntime.Kinds()...)
	if err != nil {
		if log != nil {
			log.Error("session runtime: the declared launch transports of the official CLIs cannot be served by one runner; NO runner is wired and every managed launch is denied",
				"error", err.Error(),
				"declared_by", "modules/sessions/cliruntime.LaunchTransport",
				"remedy", "one runner serves one transport: split the runner per kind before declaring two")
		}
		return nil
	}
	if log != nil {
		// The transport is read back from the runner rather than restated, so this
		// line cannot claim one thing while the factory returned another. A runner
		// that does not implement the optional read says nothing, and nothing is
		// logged as "not reported" instead of being assumed.
		transport := "not reported by this runner"
		if reporter, ok := runner.(sessions.RunnerTransportReporter); ok {
			transport = string(reporter.ProvidesTransport())
		}
		log.Info("session runtime: the runner wired is the one the official launch forms declare",
			"transport", transport,
			"declared_for", strings.Join(cliruntime.Kinds(), ","),
			"why", "the owned operate forms are stdio protocols; Claude Code's --print form refuses a terminal on stdin",
			"limit", "the OpenCode driver registered below is outside that declaration: its ACP child speaks the same standard streams, but nothing declares that here")
	}
	return []sessions.Option{sessions.WithRunner(withContainerIsolation(runner, getenv, lookPath, dataDir, log))}
}

// withContainerIsolation lets isolation=container run on this node when it has a
// container runtime, and changes nothing when it has none: the native runner then
// keeps refusing a container launch, as before. Native launches never reach the
// container runner.
func withContainerIsolation(native sessions.Runner, getenv func(string) string, lookPath func(string) (string, error), dataDir string, log *slog.Logger) sessions.Runner {
	rt, err := sessions.DetectContainerRuntime(getenv, lookPath)
	switch {
	case errors.Is(err, sessions.ErrNoContainerRuntime), errors.Is(err, sessions.ErrContainerRuntimeOff):
		return native
	case err != nil:
		if log != nil {
			log.Error("session runtime: container isolation is not available because a setting is wrong", "error", err.Error())
		}
		return native
	}
	// The container runner bridges stdio pipes; a runner that declares another
	// transport would need its own container form.
	if reporter, ok := native.(sessions.RunnerTransportReporter); !ok || reporter.ProvidesTransport() != cliruntime.TransportStdio {
		if log != nil {
			log.Warn("session runtime: container isolation is not wired: the session runner does not use the stdio transport the container runner bridges", "runtime", rt.Path)
		}
		return native
	}
	if log != nil {
		log.Info("session runtime: isolation=container is available",
			"runtime", rt.Path, "image", rt.Image, "selinux_labels", rt.SELinux)
	}
	if dataDir != "" {
		rt.ClientDir = filepath.Join(dataDir, "podman-client")
	}
	// A container the runner cannot remove after its session ended has no caller to tell:
	// the log is where an operator finds it.
	rt.Warn = func(msg string, kv ...any) {
		if log != nil {
			log.Warn(msg, kv...)
		}
	}
	return sessions.NewRunnerWithContainers(native, rt)
}

// logSessionLaunchInspection records, once at boot, whether the wired Runner can
// be inspected WITHOUT launching. It is not decoration: the inspection seam is
// optional by design, so a Runner that lacks it makes the console's launch
// requirements panel report the runner and the program as "could not check" on
// every profile — correctly, and with no other trace anywhere. Naming it here is
// what turns that into something an operator can look up instead of deduce.
func logSessionLaunchInspection(m *sessions.Module, log *slog.Logger) {
	if log == nil || m == nil {
		return
	}
	if m.LaunchInspectionAvailable() {
		log.Info("session runtime: the wired runner reports launch requirements without executing anything",
			"observes", "the resolved program's metadata and the requested isolation posture",
			"never", "the provider program, a login file or a credential mint")
		return
	}
	log.Warn("session runtime: the wired runner cannot be inspected without launching; the console will report the runner and the program as not checked",
		"effect", "launch readiness answers unknown for those two requirements and never promotes them to ready",
		"unchanged", "launching itself, which keeps all of its own validations")
}

// sessionCredentialSource selects the inference credential source for operated sessions, in
// order of precedence, and returns it with a non-secret label (or nil,"" leaving the module
// deny-closed):
//  1. the in-process WIF broker when OLIVARES_SESSION_RUNTIME_WIF is opted in — mints a
//     short-lived sk-ant-oat per launch under the tenant's federation rule; a mint failure
//     denies the launch, with NO downgrade to the static file (that would defeat the posture);
//  2. the rotated token FILE an external attester writes (the compat path);
//  3. none (deny-closed).
func sessionCredentialSource(getenv func(string) string, broker *wifCredentialBroker) (sessions.CredentialSource, string) {
	return sessionCredentialSourceWithDiagnostics(getenv, broker, nil)
}

// sessionCredentialSourceWithDiagnostics is the same selection with the boot logger
// available, so a WIRED token file that cannot be read says so once in the operator's
// log at the moment it denies a launch. A nil logger is the silent form the inference
// proxy composes with; it changes no decision, only whether the refusal is visible.
func sessionCredentialSourceWithDiagnostics(
	getenv func(string) string,
	broker *wifCredentialBroker,
	log *slog.Logger,
) (sessions.CredentialSource, string) {
	if broker != nil && sessionWIFEnabled(getenv(envSessionRuntimeWIF)) {
		return broker.sessionSource(strings.TrimSpace(getenv(envSessionWIFRule))), "wif (in-process ephemeral mint)"
	}
	path := strings.TrimSpace(getenv(envSessionTokenFile))
	if path == "" {
		return nil, ""
	}
	ttl := 15 * time.Minute
	if raw := strings.TrimSpace(getenv(envSessionTokenTTL)); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			ttl = d
		}
	}
	src := executor.NewFileTokenSource(executor.FileTokenConfig{
		PathTemplate: path, TTL: ttl, Scheme: "session-token-file",
	})
	return sessions.CredentialSourceFunc(func(ctx context.Context, req sessions.CredentialRequest) (sessions.Credential, error) {
		c, err := src.Mint(ctx, executor.MintRequest{
			Environment: "operate",
			Runtime:     "claude-code",
			Target:      req.RunRef,
			Mode:        executor.ModeRead,
		})
		if err != nil {
			return sessions.Credential{}, classifyTokenFileMintErr(ctx, err, log)
		}
		// Carry only the non-sensitive id/scheme/expiry onto the module credential;
		// the Token is used at launch and never persisted.
		return sessions.Credential{ID: c.ID, Token: c.Token, Scheme: c.Scheme, NotAfter: c.NotAfter}, nil
	}), "rotated token file (external attester)"
}

// sessionWIFEnabled reports the operator's opt-in to the in-process WIF broker for the
// sessions plane (the codebase truthy convention).
func sessionWIFEnabled(v string) bool {
	v = strings.TrimSpace(v)
	return v == "1" || strings.EqualFold(v, "true")
}

// classifyTokenFileMintErr turns a WIRED token file that could not be read into the
// module's deny-closed credential classification, and nothing else into it.
//
// Measured before this existed: with OLIVARES_SESSION_RUNTIME_TOKEN_FILE set to a
// path the process cannot read, `POST /runs` with transport stream-json answered
// 500 {"error":{"message":"internal error"}}. The executor's mint error carries
// executor.ErrNoCredentialSource, which is NOT the module's errNoCredential, so
// denyClosedErr left it unclassified and writeRunErr called it internal. The engine
// knew the deployment fault and reported a bug in itself.
//
// The two non-firing directions are the point of the function:
//   - a canceled or expired request is the caller going away, not the credential
//     source refusing, so it travels untouched;
//   - anything that is not the source's own deny-closed cause (an unreachable
//     backend, an unexpected failure) stays unclassified, because "I could not reach
//     it" is still not "I refuse" (P1-R6-01).
//
// The cause is WRAPPED, not replaced: executor.ErrNoCredentialSource stays reachable
// for internal inspection while the module answers a fixed public sentence.
func classifyTokenFileMintErr(ctx context.Context, err error, log *slog.Logger) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if cause := ctx.Err(); cause != nil {
		// The file read itself does not observe the context, so a mint that failed
		// under a canceled request cannot be told apart from one that would have
		// failed anyway. Both identities are kept and the CANCELLATION is the one
		// that leads, so the module's cancellation taxonomy answers instead of the
		// credential one — the deployment is not reported as broken because a client
		// hung up.
		return fmt.Errorf("%w: %w", cause, err)
	}
	if !errors.Is(err, executor.ErrNoCredentialSource) {
		return err
	}
	if log != nil {
		// The operator diagnostic boundary, and only it. The variable NAME is the
		// locator: the expanded path, the configured template and the token itself
		// stay out of this line exactly as they stay out of the API body.
		log.Warn("session runtime: the configured inference token file could not be read; this launch is denied",
			"source", "rotated token file (external attester)",
			"configured_by", envSessionTokenFile,
			"remedy", "the external refresher must keep a non-empty, readable short-lived token at the configured path")
	}
	return fmt.Errorf("%w: %w", sessions.ErrCredentialUnavailable, err)
}
