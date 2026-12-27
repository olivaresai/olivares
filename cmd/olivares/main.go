// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Command olivares is the single self-hosted binary for Olivares AI: engine,
// embedded web console and store in one artifact. It exposes `quickstart`
// (guided secure first run), `serve` (REST + gRPC, TLS-on-by-default),
// `license`, `audit`, `dr` (disaster-recovery backup/restore) and `version`
// subcommands (plus a hidden web-asset diagnostic). The stable core contract does not
// change within a major version; the module routes (/v1/m/) and the commands over them
// may (docs-site reference/api-stability).
package main

import (
	"crypto/fips140"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/envconfig"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/release"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/core/runtime/sandboxrt"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/webui"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/gitguard"
)

// Build metadata is stamped by scripts/build-ldflags.sh, shared by all engine builds.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	// In a person's terminal this binary stands for git (an internal design note (not shipped)): it runs the real
	// git only in a repository whose configuration runs nothing, or that the person accepted.
	if gitguard.Invoked(os.Args) {
		os.Exit(gitguard.Main(os.Args))
	}
	// The process that delivers a red-team probe is this binary too, inside the confinement
	// (core/runtime/sandboxrt/confined.go). It stands before the next check, which reads /proc:
	// this process may not. It opens no connection, so that domain's network grant would give it
	// nothing.
	if len(os.Args) == 2 && os.Args[1] == sandboxrt.ConfinedGuestArg {
		os.Exit(sandboxrt.RunConfinedGuest())
	}
	// On the Server, in the PEP hook's SELinux domain, only claude-hook runs.
	if err := hookDomainArgs(os.Args[1:]); err != nil {
		_ = printCLIError(os.Stderr, err)
		os.Exit(exitcode.From(err))
	}
	// A session child is started through this binary re-executed as the
	// confinement helper; it never reaches the CLI.
	if len(os.Args) > 1 && os.Args[1] == confine.HelperArg {
		if coreconfine.IsExplicitPolicy(os.Args[2:]) {
			os.Exit(coreconfine.RunHelper(os.Args[2:]))
		}
		os.Exit(sessions.RunConfinementHelper(os.Args[2:]))
	}
	// A DNS provider that reads its credentials only from the environment or a default chain
	// is built in this binary re-executed as the DNS-01 helper (core/secure/acme_helper.go),
	// with an environment the engine wrote whole; it never reaches the CLI.
	if len(os.Args) == 2 && os.Args[1] == secure.DNS01HelperArg {
		os.Exit(secure.RunDNS01Helper())
	}
	// Person-home retirement runs in this binary re-executed inside olivares_dr_t so the
	// engine's own domain (olivares_t) never lists, reads, writes or unlinks in a person's home.
	if len(os.Args) == 2 && os.Args[1] == sessions.PersonHomeRetireHelperArg {
		os.Exit(sessions.RunPersonHomeRetireHelper(os.Stdin, os.Stderr))
	}
	handOverIfApplied()
	os.Exit(runMain())
}

func runMain() int {
	cliProcess = true
	airgap.FenceDefaultTransport()
	// ExecuteC (not Execute) so the resolved command is available to the
	// classifier: it is the only way to classify the failures cobra reports
	// past every hook, and the rejected invocations it reports as success.
	cmd, err := newRootCmd().ExecuteC()
	// A server that asked to restart itself has drained and closed: start the
	// same binary again in this process (selfrestart.go).
	var restart *selfRestartError
	if errors.As(err, &restart) {
		err = fmt.Errorf("the engine could not restart itself: %w", reexecSelf(restart.env))
	}
	code, printable := classifyOutcome(cmd, err)
	if printable != nil {
		// SilenceErrors (set on the root) stops cobra from printing, so surface
		// the message here — otherwise every command failure exits 1 with NO
		// explanation (e.g. the release-build `license sign` hint would never
		// reach the operator).
		_ = printCLIErrorAs(os.Stderr, printable, cmd != nil && outputIsJSON(cmd))
	}
	return code
}

// classifyOutcome turns the (command, error) pair ExecuteC returns into the
// process exit code and the message to print, if any — a nil message meaning
// print nothing.
//
// It is a named function and not runMain's tail because one class of defect is
// invisible from the error alone: cobra answers `<group> <typo> --help` with a
// NIL error (unknownSubcommandAfterHelp), so no error-shaped witness can ever
// see it. A test drives classifyOutcome(root.ExecuteC()) and observes exactly
// what the process would do.
func classifyOutcome(cmd *cobra.Command, err error) (int, error) {
	if err == nil {
		// cobra's help and version short-circuits return BEFORE ValidateArgs,
		// so a group never got to refuse what the caller typed. Ask it now,
		// through its own validator. Nothing to refuse: the run succeeded.
		if err = unknownSubcommandAfterHelp(cmd); err == nil {
			return exitcode.OK, nil
		}
	}
	// `security check` signals "this version is affected" as a non-zero exit with
	// its report already on stdout; it is not a failure to explain, so exit
	// quietly (Degraded) rather than print an empty "Error:" line.
	if errors.Is(err, errAffected) {
		return exitcode.Degraded, nil
	}
	code := exitcode.From(err)
	// A missing required flag, or a violated flag group, is a USAGE error — but
	// cobra raises both inside execute() AFTER every hook this tree can install
	// (command.go:1007-1012), as a plain error that exitcode.From can only read
	// as generic. Re-ask cobra's OWN exported validators about the command it
	// resolved: no reimplementation to drift, and if cobra ever stops agreeing
	// the answer stays 1 rather than a wrongly confident 2. Reached only when
	// the invocation already failed, and a command whose RunE ran at all had
	// its required flags satisfied by definition.
	if code == exitcode.Err && cmd != nil {
		if cmd.ValidateRequiredFlags() != nil || cmd.ValidateFlagGroups() != nil {
			code = exitcode.Usage
		}
	}
	// A silent coded error already printed its report (e.g. `status` on a
	// degraded engine) — the wrapper exists only for the exit code.
	if exitcode.Silent(err) {
		return code, nil
	}
	return code, err
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "olivares",
		Short:       "Olivares AI: one AI server for several people",
		Long: "olivares runs the official AI tools (Claude Code, Antigravity, OpenCode, Codex, Grok Build, Cursor CLI and others) and\n" +
			"local models on your own Linux server: one binary for the server, its console in the browser and\n" +
			"this CLI.\n" +
			"Run `olivares` alone to see this installation's state and the next step.\n" +
			"Exit codes: olivares help exit-codes\n" +
			"Environment reference: olivares config --help",
		Example: "  olivares quickstart\n" +
			"  olivares login\n" +
			"  olivares tool install claude\n" +
			"  olivares session start . \"explain this repository\"",
		// Wire the stamped build metadata into cobra so `olivares --version`
		// exists and reports the SAME provenance as the `version` subcommand
		// (E2 traceability; the full key/FIPS report stays in `version`).
		Version:       fmt.Sprintf("%s (commit %s, built %s)", version, commit, date),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// The edition and this host's license state are read when --version is asked, not
	// on every command.
	root.SetVersionTemplate("{{.DisplayName}} version {{versionLine}}\n")
	// Exit contract: a flag-parse failure is a USAGE error — carry the
	// code so scripts can distinguish a typo from a real failure. Cobra prints
	// the usage hint itself; the wrapper only classifies.
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		// A command this build withholds has no node, so its flags reach the group above it:
		// its use is answered with its refusal, whatever flags it carries.
		if path := withheldUse(cmd, cmd.Flags().Args()); path != "" {
			return withheldCommandRefusal(path)
		}
		// A flag before the command words stops the command that knows none of them before it
		// reads the words: the root for a withheld group, the group for a withheld subcommand
		// («olivares --tenant t security drill»). The words are read from the root's invocation.
		if path := withheldUseOfInvocation(cmd.Root()); path != "" {
			return withheldCommandRefusal(path)
		}
		return exitcode.New(exitcode.Usage, err)
	})
	// The trailing note is not padding. Cobra renders `(default "text")` off this flag's
	// value, and for REPORT commands that is not what happens: renderReportOut (render.go)
	// deliberately keeps JSON when nobody asked, a decision taken in 41382bdd0 because
	// flipping it broke 13 tests and `audit verify --strict` tells operators to read "the
	// JSON report above". That asymmetry was recorded only in a Go comment, so `-o` still
	// advertised a text default it does not honor on those commands — measured 2026-08-07
	// against the real binary: `olivares license status` prints JSON, `-o text` prints a
	// table. Say it where operators read it. Deliberately no list of which commands: a
	// hand-written one goes stale the day a report command is added.
	root.PersistentFlags().VarP(&outputFlagValue{value: "text"}, "output", "o",
		"global output format: text or json (report commands keep json unless -o is given)")
	_ = root.RegisterFlagCompletionFunc("output", completeOutput)
	addCommands(root, newFilesCmd(), newUICmd(), newQuickstartCmd(), newFirstBootCmd(), newSetupCmd(), newConfigCmd(), newHostCmd(), newCertificateCmd(), newPortCmd(), newAuthCmd(), newDBCmd(), newMigrateCmd(), newVersionCmd(), newStatusCmd(), newReadyzCmd(), newDoctorCmd(), newWebUIFilesCmd(), newServeCmd(), withheldCommand("collector"), newLicenseCmd(), newUpgradeCmd(), newUninstallCmd(), newReleaseCmd(), newAirgapCmd(), newAuditCmd(), newDDILCmd(), newDRCmd(), newOpenAPICmd(), newClaudeHookCmd(), newCodexHookCmd(), newGrokHookCmd(), newHookPEPCmd(), newKeysCmd(), withheldCommand("evals"), newAgentCmd(), newSessionCmd(), withheldCommand("ask"), newToolCmd(), newAuthLoginCmd(), newAuthLogoutCmd(), newProviderCmd(), withheldCommand("work"), withheldCommand("message"), withheldCommand("codex"), withheldCommand("grok"), withheldCommand("mcp"), withheldCommand("threatintel"), newHooksCmd(), newSecretsCmd(), newVaultCmd(), newSourcesCmd(), newConnectorCmd(), newSuperadminCmd(), newAdminCmd(), withheldCommand("eventing"), newSecurityCmd(), withheldCommand("findings"), withheldCommand("compliance"), newSupportCmd(), newCompletionCmd(root), newManCmd(), newCommandsCmd(), newFirstPartyBinsCmd(), newExtractCmd(), newPlaceInstallManifestCmd(), newRepairLicenseOwnerCmd(), newCPUFloorCmd(), newTokensCmd(), newUsersCmd(), newMembersCmd(), withheldCommand("groups"), newTenantsCmd(), newWorkspacesCmd(), withheldCommand("netfolder"), newGovernanceCmd(), newPolicyCmd(), withheldCommand("capabilities"))
	for _, build := range optionalRootCommands {
		root.AddCommand(build())
	}
	for _, build := range communityRootCommands {
		root.AddCommand(build())
	}
	root.AddCommand(newAccountCmd(), newModulesCmd(), newActivateCmd(), newDeactivateCmd(), newEditionSwitchCmd())
	// The observe-and-report commands: one top-level command per module namespace it
	// covers, named after the namespace so `olivares <ns>` and /v1/m/<ns>/ are the
	// same word. Their shared transport is cmd_observeplane.go.
	addCommands(root, withheldCommand("reporting"), withheldCommand("notify"), withheldCommand("health"), withheldCommand("accessmap"),
		newObservabilityCmd(), newConsoleViewsCmd(), withheldCommand("adoption"), newIdentityCmd(),
		withheldCommand("inventory"))
	// The model stack: the model estate and its governance, the
	// gateway in front of it, and what it costs.
	addCommands(root, withheldCommand("models"), withheldCommand("inference-proxy"), withheldCommand("finops"))
	// The governed-data group: the corpus, who may reach it, and the
	// admission gate the connectors and MCP servers carrying it pass through.
	addCommands(root, withheldCommand("knowledge"), withheldCommand("sourcescope"), withheldCommand("catalog"), withheldCommand("skills"), withheldCommand("wiki"))
	// The git publication group: the /v1/m/gitpublish routes as
	// scriptable verbs — targets, the three effects, and the intents that
	// follow them.
	root.AddCommand(newGitpublishCmd(), newGitCmd())
	// The agent-execution plane: everything that runs an agent or
	// governs its execution — how it is orchestrated, where it is tried out, what
	// is recorded of it, how it is deployed, how it is attacked on purpose, how it
	// speaks, and the Claude-managed policy and sessions behind it.
	addCommands(root, newOrchestrationCmd(), withheldCommand("sandbox"), withheldCommand("recording"), withheldCommand("deploy"),
		withheldCommand("redteam"), withheldCommand("voice"), withheldCommand("claude-policy"), newClaudeAgentsCmd())
	// Enterprise-only top-level commands (`enterprise enable/disable/status/promote`).
	// The default (AGPL) build adds none — it has no rootCommands port, so the
	// community binary never links the activation writer;
	// the -tags enterprise overlay wires the real command group.
	root.AddCommand(thisEdition.rootCommands.get()...)
	root.AddCommand(newExitCodesTopic())
	groupRootCommands(root)
	hideUnavailableAddOns(root)
	// Last, so it sees every command this build registered: make the exit-code
	// contract above true for the whole tree. Before this, an unknown
	// subcommand inside a group printed the group's help to STDOUT and exited
	// 0 — `olivares agent typo` was indistinguishable from success to `set -e`.
	enforceSubcommandContract(root)
	enforcePositiveLimits(root)
	// Every secret-bearing flag keeps its argv form and says once that it leaks.
	enforceSecretArgvNotices(root)
	// After the stubs exist, so every RunE (theirs included) answers a Business
	// capability the same way.
	installEditionAnswers(root)
	// Last: the edition answers hide the paid groups, which can leave a group empty.
	hideInternalCommands(root)
	// After every command is registered, so the first-hour path is stamped onto
	// the real tree and a rename shows up as a missing path.
	installFirstHourHelp(root)
	return root
}

// commandGroups maps every VISIBLE top-level command to its help group:
// with ~30 commands a flat "Available Commands" list buries the daily verbs.
// TestEveryVisibleCommandIsGrouped enforces the map stays total, so a new visible
// command cannot land ungrouped, and TestCadaGrupoDeAyudaNombraUnComandoQueExiste that
// every key is a command this build registers. The commands the Community export
// withholds (edition_withheld_cmds.go) take their group where their files are: a
// file withheld with them adds it, as cmd_reach.go adds reach's.
var commandGroups = map[string]string{
	"files": "manage",
	// Start here and Manage hold the commands over the stable contract (setup/auth, users and
	// workspaces, tools, accounts, sessions, approvals, policies, MCP servers, audit, license,
	// publishing), then running the engine. The commands over the other module routes, which the
	// API stability contract lets change within the major version, are listed under Modules,
	// whose group keeps the ID "beta": the licensed build places its own commands by that ID.
	// Nothing here is removed; a command that is internal is hidden instead.
	"account": "manage",
	"modules": "manage",
	"ui":      "start", "quickstart": "start", "login": "start", "tool": "start", "session": "start", "status": "start", "doctor": "start",
	"auth": "manage", "git": "manage", "gitpublish": "manage", "logout": "manage", "users": "manage", "members": "manage", "tenants": "manage", "workspaces": "manage", "tokens": "manage", "provider": "manage", "audit": "manage", "license": "manage", "activate": "manage", "deactivate": "manage", "agent": "manage",
	"serve": "engine", "setup": "engine", "config": "engine", "db": "engine", "migrate": "engine", "first-boot": "engine", "readyz": "engine", "keys": "engine", "dr": "engine", "support": "engine", "upgrade": "engine", "airgap": "engine", "edition-switch": "engine", "uninstall": "engine", "version": "engine", "completion": "engine", "superadmin": "engine", "admin": "engine", "openapi": "engine", "host": "engine", "certificate": "engine", "port": "engine",
	"connector": "beta", "sources": "beta", "secrets": "beta", "hookpep": "beta", "claude-hook": "beta", "codex-hook": "beta",
	"grok-hook": "beta", "hooks": "beta", "ddil": "beta", "security": "beta", "orchestration": "beta", "claude-agents": "beta",
	"observability": "beta", "consoleviews": "beta", "identity": "beta", "governance": "beta", "policy": "beta", "vault": "beta",
}

// addOnOnlyCommands are the top-level groups whose every verb answers
// "not available" unless this binary links the commercial add-ons.
var addOnOnlyCommands = []string{"hooks", "threatintel"}

// hideUnavailableAddOns keeps a command group out of `olivares --help` when
// nothing under it can succeed in this build (E6).
//
// Measured on the community artifact: all two `hooks` verbs and all five
// `threatintel` verbs fail, every time, with an error that used to say "build
// with -tags enterprise" — a path that does not exist here either
// (the commercial tree moved to its own distribution). So the root help
// advertised seven verbs that this artifact can only ever refuse, and pointed
// at a repair that does not work.
//
// The size of that missing path, re-measured in because the figure here was
// four times too small: `go build -tags enterprise ./cmd/olivares` reports
// 47 `undefined:` errors over 43 unique symbols in 17 files — but ONLY with
// `-gcflags=-e`. Plain `go build` stops at 10 and prints "too many errors", and
// 10 is what this comment used to record. Anyone re-measuring without the flag
// will reach the same wrong number, so it is written down here once.
//
// What that does NOT mean is that the capability is broken. The same hub revision
// builds GREEN from the enterprise distribution, where the overlay supplies these
// symbols; the errors are the expected shape of an overlay that lives elsewhere,
// not a defect. Since that claim is not a matter of belief: the enterprise
// repository runs `hub-sha-verify`, which builds and tests the overlay against a
// given hub revision and fails when the core breaks it.
//
// They are HIDDEN, not removed. The commands stay registered and invocable, so
// an existing script gets the same honest refusal rather than "unknown
// command", `olivares hooks --help` still documents what the add-on does, and
// the enterprise build (where thisEdition.addOnsLinked is true) lists them
// normally. What goes away is the false offer to a first-time reader.
func hideUnavailableAddOns(root *cobra.Command) {
	if thisEdition.addOnsLinked {
		return
	}
	for _, c := range root.Commands() {
		for _, name := range addOnOnlyCommands {
			if c.Name() == name {
				c.Hidden = true
			}
		}
	}
}

// internalCommands stay invocable and out of the help: the tools' hook clients are
// run by Claude Code, Codex and Grok Build, not by people, and the session
// communication plane is not offered in 26.10.1 (ARCH TARGET §11, Root 2026-10-01).
var internalCommands = []string{"claude-hook", "codex-hook", "grok-hook", "message"}

func hideInternalCommands(root *cobra.Command) {
	for _, c := range root.Commands() {
		for _, name := range internalCommands {
			if c.Name() == name {
				c.Hidden = true
			}
		}
		// A group whose every command is hidden offers nothing: `mcp` in a Community
		// build, until its server commands exist.
		if c.HasSubCommands() && !c.HasAvailableSubCommands() {
			c.Hidden = true
		}
	}
}

// groupRootCommands registers the help groups and assigns each visible command.
func groupRootCommands(root *cobra.Command) {
	root.AddGroup(
		&cobra.Group{ID: "start", Title: "Start here:"},
		&cobra.Group{ID: "manage", Title: "Manage:"},
		&cobra.Group{ID: "engine", Title: "Run the engine:"},
		// The ID stays "beta" (the licensed build's commands name it); the title says what the API
		// stability contract says of these commands: their module routes may change.
		&cobra.Group{ID: "beta", Title: "Modules (their options may still change):"},
	)
	root.SetHelpCommandGroupID("engine")
	for _, c := range root.Commands() {
		if g, ok := commandGroups[c.Name()]; ok {
			c.GroupID = g
		}
	}
}

// newExitCodesTopic is `olivares help exit-codes`: the exit-code contract, out of the
// first screen of the root help and still one command away.
func newExitCodesTopic() *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "exit-codes",
		Short:       "What the exit codes of olivares mean",
		Hidden:      true,
		Long: "Exit codes:\n" +
			"  0  success; from `activate`, the license is in place: when the\n" +
			"     licensed build still has to follow, the output names the next step\n" +
			"  1  generic error\n" +
			"  2  usage error (unknown flag or bad arguments); `doctor` and `readyz`\n" +
			"     also use 2 when a required local check cannot be measured\n" +
			"  3  authentication/authorization rejected\n" +
			"  4  entity not found\n" +
			"  5  conflict with current state\n" +
			"  6  server or network failure\n" +
			"  7  degraded (`status` on an engine reporting a FAULT — an install\n" +
			"     that merely has optional capabilities unconfigured exits 0 and\n" +
			"     names them; `security check` on an affected version; `activate`\n" +
			"     when the activation is stored and its license waits for this\n" +
			"     server's clock or has already ended at it, or the server keeps\n" +
			"     another license; `deactivate` when the key is released and the\n" +
			"     server still uses a license or keeps an add-on on; `license\n" +
			"     uninstall` when the license is removed and the add-ons it turned\n" +
			"     on could not be turned off; `dr backup`,\n" +
			"     `dr verify`, and `dr drill --from` when the data directory or bundle\n" +
			"     contains undeclared content omitted from the bundle)\n" +
			"  8  indeterminate — the answer could not be established (`security\n" +
			"     check` on a build that declares no version; `audit verify\n" +
			"     --strict` on a ledger no signed checkpoint attests yet). NOT a\n" +
			"     clean result: treat it as unanswered, not as safe\n" +
			"  9  a feature of Olivares AI Engineer or Olivares AI Business that this build\n" +
			"     or its license does not include\n" +
			" 10  session --wait: turn or session failed\n" +
			" 11  session --wait: waiting for approval\n" +
			" 12  session --wait: run timed out\n" +
			" 13  session --wait: run cost cap reached\n" +
			" 14  session --wait: another limit or stop ended the run\n" +
			" 15  the engine refused to boot on a configuration or store only an\n" +
			"     operator can change (a store a newer release migrated, a permanent\n" +
			"     store-guard refusal, or a PostgreSQL package upgrade without\n" +
			"     --admin-dsn); applies to serve and commands that start the engine's\n" +
			"     store, such as audit (not audit verify), dr, eventing, admin, keys,\n" +
			"     secrets, sources, superadmin, support, and ddil import; systemd does\n" +
			"     not restart it",
	}
}

func newVersionCmd() *cobra.Command {
	var dataDir string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "version",
		Short:       "Print the olivares version, build metadata and FIPS 140-3 mode",
		Long: "version prints the binary's semantic version, its build (Olivares AI Community, or Olivares AI Business\n" +
			"for the licensed build that an Olivares AI Engineer or Olivares AI Business license activates; the licensed\n" +
			"build adds this host's license state, as the offline `license status` reports it), git commit,\n" +
			"build date, OS/arch and Go runtime, its FIPS 140-3 mode (self-reported, not a validation claim), and the origins +\n" +
			"fingerprints of the independent license and OTA verification keys compiled into it.\n\n" +
			"The edition and the license state are those of one server: the one whose data directory --data-dir or\n" +
			"OLIVARES_DATA_DIR names, else this account's own, else the packaged service's. For a server with its data\n" +
			"anywhere else, name it, or it reads as a server with no license.",
		Example: "  olivares version\n" +
			"  olivares version --data-dir /srv/olivares",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// FIPS 140-3 MODE of this process, self-verified in-process (SCP-09): the
			// module version is the one GOFIPS140 linked at build time, and enabled
			// reports the GODEBUG=fips140 runtime toggle. This states MODE, never a
			// validation claim (docs/SCP-09-FIPS-STIG.md owns the honest wording).
			fips := "off"
			if fips140.Enabled() {
				fips = "on"
			}
			// license-key reports WHICH offline verification key this binary was BUILT
			// with (origin in {release,dev,none,misconfigured} + an 8-hex fingerprint).
			// It is a build-provenance aid, NOT an attestation — a binary self-reports
			// its compiled-in key; trust comes from the signed release pipeline
			// (cosign/SLSA — docs/RELEASE-VERIFICATION.md), not from this string.
			licKey := license.KeyOrigin()
			if fp := license.KeyFingerprint(); fp != "" {
				licKey += "/" + fp
			}
			otaKey := release.KeyOrigin()
			if fp := release.KeyFingerprint(); fp != "" {
				otaKey += "/" + fp
			}
			build := runningBuildInfo()
			info := versionOutput{
				Version: version, Commit: build.Commit, Date: build.Date, OS: build.OS, Arch: build.Arch,
				Go: runtime.Version(), FIPS: fips, Module: fips140.Version(), LicenseKey: licKey, OTAKey: otaKey,
				Edition: thisEdition.name,
			}
			if err := renderOut(cmd, func(out io.Writer) error {
				_, err := fmt.Fprintf(out,
					"olivares %s %s (commit %s, built %s, %s/%s, %s, fips140=%s module=%s, license-key=%s, ota-key=%s)\n",
					info.Version, editionSummary(dataDir), info.Commit, info.Date, info.OS, info.Arch, info.Go,
					info.FIPS, info.Module, info.LicenseKey, info.OTAKey)
				return err
			}, info); err != nil {
				return err
			}
			if w := keyDomainCollisionWarning(); w != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), "WARNING: "+w)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory of the server whose edition and license to name (default $OLIVARES_DATA_DIR, else this account's, else /var/lib/olivares)")
	return cmd
}

// runningBuildInfo is shared by CLI version and the live server-info projection.
// It reports stamped identity and platform, never release-signature verification.
func runningBuildInfo() *api.BuildInfo {
	return &api.BuildInfo{Commit: commit, Date: date, OS: runtime.GOOS, Arch: runtime.GOARCH}
}

type versionOutput struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	Date       string `json:"date"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Go         string `json:"go"`
	FIPS       string `json:"fips"`
	Module     string `json:"module"`
	LicenseKey string `json:"license_key"`
	OTAKey     string `json:"ota_key"`
	// Edition is what `upgrade` asks of a binary it replaces: Business X.Y is cut from the
	// same version as Community X.Y, so the version alone cannot say which one is installed.
	Edition string `json:"edition"`
}

// versionLine is the --version text after "version". The stamped values reach it as
// data, never as template text.
func init() {
	cobra.AddTemplateFunc("versionLine", func() string {
		return fmt.Sprintf("%s %s (commit %s, built %s)", version, editionSummary(""), commit, date)
	})
}

// unitLicenseDataDir is where the packaged unit keeps its data (serve --data-dir in
// the systemd and OpenRC units); tests point it elsewhere.
var unitLicenseDataDir = defaultUnitDataDir

// editionSummary is what both version lines print after the version: the edition (editionName)
// and, on the licensed build, the state of the license. dataDir is the server's data directory, ""
// for the one localLicense finds.
func editionSummary(dataDir string) string {
	label, state := editionName(dataDir)
	if state == "" {
		return label
	}
	return label + ", license " + state
}

// editionName names the edition of this host's server, with the offline state of its license on
// the licensed build ("" on the Community build). The licensed build names the edition the license
// on this host names (license.Verified.NamedEdition, the reading `olivares license status` and the
// console's license read give), so an Engineer license reads Engineer on the build Engineer and
// Business share; with no license, or one that does not verify, it serves Community and says so.
// When the license cannot be read here (the unit's directory refuses this account) the edition is
// not known either, and it names both editions the build serves rather than guess one.
func editionName(dataDir string) (label, state string) {
	if thisEdition.name == license.EditionCommunity {
		return editionLabel(thisEdition.name), ""
	}
	state, named := localLicense(dataDir)
	switch {
	case named != "":
		return licensedEditionLabel(named), state
	case state == "unknown":
		return "Olivares AI Engineer or Olivares AI Business (its license is not readable here)", state
	default:
		return licensedEditionLabel(license.EditionCommunity), state
	}
}

// editionLabelHere is editionName without the license state: what the terminal interface names
// the edition of this host's server.
func editionLabelHere() string {
	label, _ := editionName("")
	return label
}

// licensedEditionLabel is the product name of an edition a license names.
func licensedEditionLabel(edition string) string {
	switch edition {
	case license.EditionCommunity:
		return "Community"
	case license.EditionEngineer:
		return "Engineer"
	case license.EditionBusiness:
		return "Business"
	case license.EditionEnterprise:
		return "Enterprise"
	default:
		return edition
	}
}

// localLicense is the offline `license status` word for the license on this host, and the edition
// that license names (license.Verified.NamedEdition, "" when none verifies here). The word is valid,
// grace or expired; none; invalid; or unknown when its source, its data directory or a verification
// key is missing or unreadable (`license status` says why), or why a valid license covers nothing
// here (a renewal the license service refused, a lease not renewed).
//
// A dataDir that is given is the only one it reads. Without it, and with no OLIVARES_DATA_DIR and
// no license source in the account's data directory, it
// reads the packaged unit's directory, where the documented install puts the license.
// A shell the unit's 0750 directory refuses gets unknown, never none.
func localLicense(dataDir string) (state, named string) {
	dir, err := dataDir, error(nil)
	if dir == "" {
		dir, err = defaultDataDir()
	}
	src := licenseSource{Kind: licenseSourceNone}
	if err == nil {
		src, err = resolveLicense("", dir, osGetenv)
	}
	if src.Kind == licenseSourceNone && dataDir == "" && envconfig.Get("OLIVARES_DATA_DIR") == "" {
		dir = unitLicenseDataDir
		src, err = resolveLicense("", dir, osGetenv)
	}
	if err != nil {
		return "unknown", ""
	}
	if src.Blob == "" {
		return "none", ""
	}
	kr, err := licenseKeyringForDataDir(dir)
	if err != nil {
		return "invalid", ""
	}
	if kr.Len() == 0 {
		return "unknown", ""
	}
	now := time.Now().UTC()
	lic, err := kr.Verify(src.Blob, now)
	if err != nil {
		return "invalid", ""
	}
	named = lic.NamedEdition()
	status := string(lic.Status(now))
	// A valid or grace license whose lease the license service ended, or that ran out unrenewed, covers nothing here.
	switch state, _, until, since := licenseRenewalDetail(lic, status, dir); {
	case state == license.RenewalRefused && until == nil:
		if !since.IsZero() {
			return "no longer covering this server since " + since.UTC().Format(time.RFC3339) + " (renewal refused)", named
		}
		return "no longer covering this server (renewal refused)", named
	case state == license.RenewalNotRenewed && until != nil:
		return "not renewed on this server since " + until.UTC().Format(time.RFC3339), named
	case state == license.RenewalNotRenewed:
		return "not renewed on this server", named
	}
	return status, named
}

// keyDomainCollisionWarning reports, AT RUNTIME, that this binary was built with
// the SAME Ed25519 public key as both its license anchor and its OTA anchor — the
// exact key-reuse the trust-domain split exists to prevent. It returns "" when the
// anchors are distinct or when either is absent (a dev build embeds no OTA key;
// that is a different, already-signaled condition — `upgrade` fails closed).
//
// Why a RUNTIME signal and not only the build gate: scripts/check-release-pubkey.sh
// rejects equal anchors, but it only runs on the goreleaser/`task build:repro`
// paths. A direct `go build -tags release -ldflags "-X …license.releasePublicKeyB64=K
// -X …release.artifactVerifyKeyB64=K"` — the recipe documented in both packages and
// used by scripts/fips-verify.sh — bypasses the gate entirely and would ship a
// silently key-reusing binary. With one key in both domains an actor who can make
// the online license Worker sign is one domain-tag mistake away from minting an OTA
// manifest, so the collision must be visible on the artifact itself, not just in the
// pipeline that was supposed to have built it.
func keyDomainCollisionWarning() string {
	lic := license.DefaultPublicKey()
	ota := release.EmbeddedKey()
	if len(lic) == 0 || len(ota) == 0 || !lic.Equal(ota) {
		return ""
	}
	return fmt.Sprintf("this build embeds the SAME key (%s) as its license anchor AND its OTA anchor. "+
		"The two trust domains MUST use independent keypairs: the license private key is online in the "+
		"fulfillment Worker, while the OTA private key must stay off-box. Rebuild with distinct "+
		"OLIVARES_LICENSE_PUBKEY / OLIVARES_OTA_PUBKEY anchors (scripts/check-release-pubkey.sh) "+
		"and do not trust this binary's updates.", release.Fingerprint(ota))
}

// newWebUIFilesCmd is a hidden diagnostic that lists the web assets embedded in
// the binary. It also forces the webui package (and thus the go:embed bundle)
// to be linked into the binary, so the placeholder UI ships from commit one.
func newWebUIFilesCmd() *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "webui-files",
		Short:       "List the web UI assets embedded in this binary (diagnostic)",
		Long: "webui-files is a hidden diagnostic that lists every web UI asset embedded in this\n" +
			"binary's go:embed bundle and prints their total count; it also forces the webui\n" +
			"package to link so the bundle ships from commit one.",
		Example: "  olivares webui-files",
		Hidden:  true,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			count := 0
			walkErr := fs.WalkDir(webui.FS(), ".", func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					return nil
				}
				count++
				_, werr := fmt.Fprintln(out, path)
				return werr
			})
			if walkErr != nil {
				return walkErr
			}
			_, err := fmt.Fprintf(out, "%d embedded web asset(s)\n", count)
			return err
		},
	}
}
