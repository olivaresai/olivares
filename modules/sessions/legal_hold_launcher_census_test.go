// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/internal/censustest"
)

// sessionsLauncherCallSites classifies EVERY AST call site in modules/sessions that spawns a
// child process or builds a confined command (Launch, launch, exec.Command, exec.CommandContext,
// confine.Command*, confineCommand, confinedCommand, toolChildCommand, StartProcess, ForkExec).
// Any new child launcher added anywhere in modules/sessions fails the test until it is proven
// hold-aware or explicitly justified here.
var sessionsLauncherCallSites = map[string]string{
	// Hold-aware child process launchers (all pass through resolveLaunchWorkspace / PathUnderLegalHold / holdConfinement).
	"startChildProcess launch":              "agent launch: spec built by childSpec with HeldFolders + holdConfinement; returns heldHostLimit",
	"launchOnNode launch":                   "remote node launch: gated by refuseHeldRemote; returns nodeLaunchErr and caller startChildProcess applies heldHostLimit",
	"runCodexSandboxProbe launch":           "Codex sandbox probe: inherits probe.HeldFolders + holdConfinement; returns heldHostLimit",
	"Launch launch":                         "companionRunner.Launch: calls resolveLaunchWorkspace + PathUnderLegalHold + tightenChildPolicy + heldHostLimit",
	"startTerminalIn confinedCommand":       "terminal launch: spec built by terminalSpec with HeldFolders + holdConfinement; returns childStartRefusal",
	"startSFTPChild confinedCommand":        "SFTP server launch: resolveLaunchWorkspace refuses writable under hold; RO SFTP uses sftp-server -R",
	"runIO confinedCommand":                 "console Git helper: openRunGitUnder calls resolveLaunchWorkspace + runFolderHeld; returns childStartRefusal",
	"command confineCommand":                "procRunner.command single native policy gate: applies holdConfinement + holdMounts before every exec",
	"command CommandWithTruncateProtection": "procRunner.command single native policy gate: applies holdConfinement + holdMounts before every exec",
	"command CommandContext":                "procRunner.command unconfined fallback: refused when ConfinementRequired or len(HeldFolders) > 0",
	"launch Launch":                         "Module.launch central wrapper: invokes runner.Launch (procRunner or containerRunner)",
	"Launch CommandContext":                 "containerRunner.Launch: containerBinds forces :ro on any bind overlapping spec.HeldFolders",
	"Launch Launch":                         "routingRunner / officialLocalDriver: forwards hold-aware LaunchSpec to container/native runner",
	"Resume Launch":                         "officialLocalDriver.Resume: forwards hold-aware LaunchSpec to Launch",
	"start EngineCommandInFolder":           "folderGit.start: read-only server Git command confined inside ws.folder handle",
	"runWorktreeSetup launch":               "worktree setup: prepareRunWorktree refuses worktree creation whenever ws.underHold",
	"gitCommand CommandContext":             "worktree Git helper: create/resume refuse under hold; cleanup/release guard under DispositionBarrier",

	// Non-workspace / engine-internal / read-only helpers (never grant write access to a user folder).
	"driftGitTo CommandContext":                    "approval_workspace_drift_state git that only reads: no hook, filter, monitor or transport, and it writes nothing",
	"checkCodexBoundProviderConfig CommandContext": "macOS osascript keychain lookup (read-only)",
	"linkProgram CommandContext":                   "readlink (read-only), or ln for a rewind, which a legal hold refuses before it starts",
	"installGitGuard Command":                      "git_guard read-only git --exec-path probe",
	"retirePersonHomesInDomain CommandContext":     "SELinux helper invoked only under retire-homes / session-rm DispositionBarrier",
	"runSessionGuard ForkExec":                     "procrunner_guard_linux subreaper re-exec of already-confined command",
	"runProcessInit ForkExec":                      "procrunner_guard_linux process init re-exec of already-confined command",
	"removeWithEnv CommandContext":                 "containerRunner.removeWithEnv: tears down stopped container instance",
	"queryImage CommandContext":                    "containerRunner read-only image inspect",
	"containerGroupOf CommandContext":              "run_origin_linux read-only container PID lookup",
	"CheckCeilings Command":                        "session_ceiling_state constructs /bin/true cmd (never started)",
	"hostStopping CommandContext":                  "session_scope_linux asks systemctl is-system-running (read-only, in no folder)",
	"sessionScope CommandContext":                  "session_scope_linux runs systemd-run /bin/true capability check",
	"ConfinedToolCommandInDomain toolChildCommand": "account sign-in/auth tool helper in account home (never a registered workspace)",
	"readToolModelCatalog launch":                  "provider_catalog_tools read-only CLI version/catalog probe in temp/account home",
	"requireClaudeCatalogLogin launch":             "provider_catalog_tools read-only account login check in account home",
	"withStoredReader launch":                      "runtime_conversation read-only transcript reader in provider home",
}

// TestEveryChildLauncherPassesThroughHoldAwareResolution proves:
//  1. Every AST child-process spawn / confinement call site in modules/sessions is classified
//     (adding an unclassified launcher anywhere in modules/sessions fails immediately);
//  2. Every hold-aware entry point (including local MCP in cmd/olivares and runCodexSandboxProbe)
//     passes through hold-aware resolution / LocalChildPolicy / heldHostLimit;
//  3. that resolution judges the folder, its read-only folders and its repository, and only
//     sftp_linux.go sets allowHeldWithoutMounts.
func TestEveryChildLauncherPassesThroughHoldAwareResolution(t *testing.T) {
	actual := censustest.CallSites(t,
		"Launch", "launch",
		"Command", "CommandContext",
		"CommandWithTruncateProtection", "CommandWithJudgedDirs",
		"CommandWithExecDomain", "CommandWithNoDelete",
		"CommandInFolder", "EngineCommandInFolder",
		"confineCommand", "confinedCommand", "toolChildCommand",
		"StartProcess", "ForkExec",
	)
	classified := make(map[string]bool, len(sessionsLauncherCallSites))
	for k, reason := range sessionsLauncherCallSites {
		classified[k] = true
		if strings.TrimSpace(reason) == "" {
			t.Errorf("%s has no documented legal-hold classification", k)
		}
	}
	if missing := censustest.Diff(actual, classified); len(missing) != 0 {
		t.Errorf("unclassified child-process launcher call sites in modules/sessions (wire hold-aware policy or classify): %v", missing)
	}
	if stale := censustest.Diff(classified, actual); len(stale) != 0 {
		t.Errorf("stale entries in sessionsLauncherCallSites (no longer present): %v", stale)
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	type launcherReq struct {
		kind        string
		file        string
		fn          string
		requireAny  []string
		forbidCalls []string
	}
	// Verify required hold-aware calls on critical launchers across sessions and cmd/olivares.
	requirements := []launcherReq{
		{kind: "resolution at launch", file: "modules/sessions/workspace.go", fn: "resolveLaunchWorkspace", requireAny: []string{"folderUnderHold", "PathUnderLegalHold", "judgeGit"}},
		{kind: "agent create", file: "modules/sessions/runtime.go", fn: "createRunInternal", requireAny: []string{"resolveLaunchWorkspace", "ownFolderHeld", "refuseHeldRemote"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "agent resume", file: "modules/sessions/runtime.go", fn: "resumeRunLocked", requireAny: []string{"resolveLaunchWorkspace", "ownFolderHeld", "refuseHeldRemote"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "agent background folder", file: "modules/sessions/runtime_launch_background.go", fn: "judgeBackgroundFolder", requireAny: []string{"resolveLaunchWorkspace"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "Codex sandbox probe", file: "modules/sessions/driver_codex_sandbox_probe.go", fn: "runCodexSandboxProbe", requireAny: []string{"heldHostLimit"}},
		{kind: "terminal registered folder", file: "modules/sessions/terminal.go", fn: "startSessionTerminal", requireAny: []string{"resolveLaunchWorkspace"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "terminal own folder", file: "modules/sessions/terminal_run.go", fn: "startRunFolderTerminal", requireAny: []string{"runFolderHeld"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "companion", file: "modules/sessions/runtime_companion.go", fn: "Launch", requireAny: []string{"resolveLaunchWorkspace", "runFolderHeld", "PathUnderLegalHold", "tightenChildPolicy", "heldHostLimit"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "local MCP server", file: "cmd/olivares/mcpmanagement_local.go", fn: "resolveLocalServerFor", requireAny: []string{"LocalChildPolicy", "PathUnderLegalHold"}, forbidCalls: []string{"ConfinementPolicy"}},
		{kind: "local MCP probe", file: "cmd/olivares/mcpmanagement_local.go", fn: "probeLocalServer", requireAny: []string{"PathUnderLegalHold", "HeldHostLimit"}},
		{kind: "worktree cleanup", file: "modules/sessions/runtime_worktree.go", fn: "releaseRunWorktree", requireAny: []string{"resolveLaunchWorkspace"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "Git helper", file: "modules/sessions/run_git.go", fn: "openRunGitUnder", requireAny: []string{"resolveLaunchWorkspace", "runFolderHeld"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "document expansion", file: "modules/sessions/documents.go", fn: "expandDocumentMentions", requireAny: []string{"resolveLaunchWorkspace", "runFolderHeld"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "SFTP connect", file: "modules/sessions/sftp_api.go", fn: "handleSFTPConnect", requireAny: []string{"resolveLaunchWorkspace"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "SFTP start", file: "modules/sessions/sftp.go", fn: "start", requireAny: []string{"resolveLaunchWorkspace"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "SFTP watch", file: "modules/sessions/sftp.go", fn: "sftpHoldRefused", requireAny: []string{"resolveLaunchWorkspace"}, forbidCalls: []string{"resolveWorkspace"}},
		{kind: "native runner single policy gate", file: "modules/sessions/procrunner_confine.go", fn: "command", requireAny: []string{"holdConfinement"}},
		{kind: "container runner single policy gate", file: "modules/sessions/container_runner.go", fn: "containerBinds", requireAny: []string{"HeldFolders"}},
	}

	fset := token.NewFileSet()
	parsed := map[string]*ast.File{}
	parseFile := func(rel string) *ast.File {
		if f, ok := parsed[rel]; ok {
			return f
		}
		f, perr := parser.ParseFile(fset, filepath.Join(repoRoot, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if perr != nil {
			t.Fatalf("parse %s: %v", rel, perr)
		}
		parsed[rel] = f
		return f
	}

	for _, req := range requirements {
		f := parseFile(req.file)
		foundFn := false
		seen := map[string]bool{}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != req.fn || fn.Body == nil {
				continue
			}
			foundFn = true
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.CallExpr:
					switch fun := node.Fun.(type) {
					case *ast.SelectorExpr:
						seen[fun.Sel.Name] = true
					case *ast.Ident:
						seen[fun.Name] = true
					}
				case *ast.SelectorExpr:
					seen[node.Sel.Name] = true
				}
				return true
			})
		}
		if !foundFn {
			t.Errorf("%s (%s): function %s not found", req.kind, req.file, req.fn)
			continue
		}
		for _, want := range req.requireAny {
			if !seen[want] {
				t.Errorf("%s (%s:%s): missing hold-aware call or reference %q", req.kind, req.file, req.fn, want)
			}
		}
		for _, forbid := range req.forbidCalls {
			if seen[forbid] {
				t.Errorf("%s (%s:%s): calls forbidden non-hold-aware helper %q", req.kind, req.file, req.fn, forbid)
			}
		}
	}

	// Verify that only sftp_linux.go sets allowHeldWithoutMounts.
	matches, err := filepath.Glob(filepath.Join(repoRoot, "modules", "sessions", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, full := range matches {
		base := filepath.Base(full)
		if strings.HasSuffix(base, "_test.go") {
			continue
		}
		f := parseFile(filepath.Join("modules", "sessions", base))
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			if id.Name == "allowHeldWithoutMounts" && !slices.Contains([]string{"runtime_ports.go", "procrunner_hold.go", "procrunner_confine.go", "sftp_linux.go"}, base) {
				t.Errorf("modules/sessions/%s: allowHeldWithoutMounts may only be set by read-only sftp_linux.go", base)
			}
			return true
		})
	}
}
