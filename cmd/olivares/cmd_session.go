// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions"
)

// cmd_session.go is `olivares session`: the one path a person takes to work with an
// agent session. It is a client of the SAME endpoints `agent session` calls
// (/v1/m/sessions/runs*, /workspaces, /provider-profiles); what it adds is the part a
// person should not have to do by hand:
//
//   - a session is named by its NAME or its id, everywhere;
//   - `start` takes a folder and an optional first prompt, registers the folder and
//     the tool's profile when they are missing, and gives the session a unique name;
//   - `send` takes plain text for every tool: a Claude run gets the user frame the
//     console sends (web/src/features/agentops/session-turn.ts), any other driver
//     gets `text`, by the same rule (provider-contract.ts runInputMode);
//   - `follow` renders the stream the way the console does, and `-o json` keeps the
//     raw frames.

// sessionRunsPath, sessionSourceItemsPath and sessionWorkspacesPath are the endpoints this
// file speaks to.
const (
	sessionRunsPath = "/v1/m/sessions/runs"
	sessionLivePath = "/v1/m/sessions/live"
	// sessionToolsPath lists the tools the engine knows and the release sessions run of each.
	sessionToolsPath = "/v1/m/sessions/tools"
	// observedAddressPrefix starts the id of a session Olivares only observes (no run
	// launched here): live:<live_ref>, the address the console shows too.
	observedAddressPrefix  = "live:"
	sessionSourceItemsPath = "/v1/m/sessions/source-items"
	sessionWorkspacesPath  = "/v1/m/sessions/workspaces"
	// sessionListLimit bounds the one list read a name lookup makes. The API sorts
	// runs newest first, so a name resolves to its newest session.
	sessionListLimit = 500
)

// runRefPattern is the shape of a run reference (a UUID). Anything else is a name.
var runRefPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func newSessionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "session",
		Aliases:     []string{"sessions"},
		Short:       "Start, follow, send to, stop and resume agent sessions",
		Long: "Run an AI tool (Claude Code, Antigravity, OpenCode, Codex and others)\n" +
			"in a folder on the server and talk to it from here. Sessions keep running when this\n" +
			"terminal closes. Refer to a session by its name or its id.",
		Example: "  olivares session start . \"fix the failing test\"\n" +
			"  olivares session send my-app \"now run the linter\"\n" +
			"  olivares session follow my-app\n" +
			"  olivares session stop my-app",
	}
	addCommands(cmd,
		newSessionStartCmd(),
		newSessionRaceCmd(),
		newSessionSendCmd(),
		newSessionFollowCmd(),
		newSessionListCmd(),
		newSessionShowCmd(),
		newSessionMessagesCmd(),
		newSessionDiffCmd(),
		newSessionPeersCmd(),
		withheldCommand("session usage"),
		withheldCommand("session schedule"),
		withheldCommand("session template"),
		withheldCommand("session bridge"),
		newSessionLifecycleCmd("stop", "Stop a session", "/stop", "Stopped"),
		newSessionLifecycleCmd("resume", "Resume a stopped session", "/resume", "Resumed"),
		newSessionPinCmd("pin", "Pin a session to the top of your list", http.MethodPost, "Pinned"),
		newSessionPinCmd("unpin", "Unpin a session", http.MethodDelete, "Unpinned"),
		newSessionSnoozeCmd(),
		newSessionDoneCmd(),
		newSessionUnreadCmd(),
		newSessionRenameCmd(),
		newSessionTitleCmd(),
		newSessionArchiveCmd(),
		newSessionMoveCmd(),
		newSessionHandoffCmd(),
		newSessionInterruptCmd(),
		newSessionDecisionCmd("approve", "Allow the tool request a session is waiting on", "approve", "Allowed"),
		newSessionDecisionCmd("deny", "Refuse the tool request a session is waiting on", "reject", "Denied"),
		newSessionShipCmd(),
		newSessionRemoveCmd(),
		newSessionMaskForwardedCmd(),
		newSessionGiveUpMaskCmd(),
		newSessionEventsCmd(),
		newSessionStatusCmd(),
	)
	return cmd
}

// --- start -------------------------------------------------------------------

func newSessionStartCmd() *cobra.Command {
	return newSessionStartCmdWithConfig(&agentClientConfig{}, nil)
}

func newSessionStartCmdWithConfig(cfg *agentClientConfig, registered *map[string]any) *cobra.Command {
	return newSessionStartCmdWithResult(cfg, registered, nil)
}

// The race composes normal launches without rendering or sending a turn twice.
func newSessionStartCmdWithResult(cfg *agentClientConfig, registered *map[string]any, launched func(map[string]any) error) *cobra.Command {
	var (
		tool, name, profile, template string
		account                       string
		model, effort, permission     string
		dlp                           string
		credentials                   []string
		detach, worktree, noSetup     bool
		worktreeFrom                  string
		isolation                     string
		wait                          bool
		repository, repositoryRef     string
		from, runOn                   string
		costCap                       int64
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "start [folder] [prompt]",
		Short:       "Start an agent session in a folder, optionally with a first prompt",
		Long: "start runs the agent tool in the folder (default: the current folder) and names the\n" +
			"session after it. With a prompt, it sends the prompt and shows the reply. A supervised\n" +
			"session shows each tool request it waits on and, at a terminal, asks your answer.\n\n" +
			"The first time, it registers the folder for sessions; a folder it registers carries no\n" +
			"DLP label unless you pass --dlp. Without --tool it runs the first tool that is ready, in this\n" +
			"order: " + sessionToolDisplayNames() + ", as the console's New session does. Without\n" +
			"--profile the engine picks how the tool runs (its own login, or a key or local model\n" +
			"from Providers), and one line says which. When the tool has provider accounts whose\n" +
			"usage shows capacity, it runs on the first of them, and when every one is at its limit\n" +
			"the start is refused before anything is made. --account <name> launches under a provider\n" +
			"account instead (olivares provider account ls); the account fixes the tool.\n\n" +
			"With --worktree the session works in a git worktree of its own, on a new branch of the\n" +
			"folder's repository, so two sessions on one repository do not share files. The folder\n" +
			"must be the repository's top folder. --worktree-from <commit or branch> starts that\n" +
			"worktree at a commit or a local branch of the repository instead of its current\n" +
			"commit, which is how you open the work a handoff names (it implies --worktree).\n\n" +
			"--from <GitHub issue or pull request page> starts in a worktree of the folder on a branch\n" +
			"named after the item (issue-17 or pr-17) and sends its title and body as the first\n" +
			"message; session show links back to the page. The engine reads the page with the\n" +
			"repository credential an administrator registered for the folder, so it needs tenant\n" +
			"administration, and a page of a repository no registered credential lists is refused.\n\n" +
			"--isolation container runs the tool in a container of its own, with the folder and the\n" +
			"tool's account home mounted, when this server has podman or Docker. A session bound to a\n" +
			"provider from Providers keeps its network restricted to that endpoint.\n\n" +
			"--run-on <node ID> runs the session on an enrolled, online node (Olivares AI Business)\n" +
			"instead of this server; olivares node enroll prints the ID. The node gives the session a\n" +
			"new folder of its own, so pass no folder: the only argument is the prompt. A node runs\n" +
			"Claude Code on a key from Providers.\n\n" +
			"--permission picks what the agent may do: read-only, supervised, auto-accept-edits,\n" +
			"edits-and-commands (the default), auto or full; the older names ask and edits-only still\n" +
			"work. Auto is the tool's own reviewed automatic mode: a tool without one asks, as\n" +
			"supervised does. The docs list what each tool receives for each.\n\n" +
			"--permission full runs every tool without asking, as the console's full permissions do.\n" +
			"Only an administrator can start it; the engine refuses anyone else with one sentence and\n" +
			"no session is created. A saved template supplies its own mode, so full does not go with\n" +
			"--template.",
		Example: "  olivares session start\n" +
			"  olivares session start ~/code/my-app \"explain this repository\"\n" +
			"  olivares session start . --tool codex --name review\n" +
			"  olivares session start . --account work\n" +
			"  olivares session start . --credential prod-db\n" +
			"  olivares session start . --worktree --name feature\n" +
			"  olivares session start . --from https://github.com/acme/widgets/issues/17\n" +
			"  olivares session start . --isolation container\n" +
			"  olivares session start --run-on NODE_ID \"check the build tools\"\n" +
			"  olivares session start . \"fix the failing test\" --permission full\n" +
			"  olivares session start . --worktree-from 0123456789abcdef0123456789abcdef01234567 --name review",
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			runTimeout := cfg.timeout
			if wait && detach {
				return sentence(exitcode.Usage, "--wait and --detach cannot be combined.")
			}
			if costCap < 0 || (wait && cmd.Flags().Changed("timeout") && (cfg.timeout <= 0 || cfg.timeout > 30*24*time.Hour)) {
				return sentence(exitcode.Usage, "Use a non-negative cost cap and a positive timeout up to 720h.")
			}
			if repository == "" && repositoryRef != "" {
				return sentence(exitcode.Usage, "--repository-ref needs --repository.")
			}
			if repository != "" && (len(args) > 1 || worktree || worktreeFrom != "" || registered != nil) {
				return sentence(exitcode.Usage, "With --repository, pass only an optional prompt and no folder or worktree.")
			}
			if from != "" && repository != "" {
				return sentence(exitcode.Usage, "--from starts in a worktree of a folder; it cannot be combined with --repository.")
			}
			runOn = strings.TrimSpace(runOn)
			if cmd.Flags().Changed("run-on") && runOn == "" {
				return sentence(exitcode.Usage, "--run-on needs the ID of an enrolled node.")
			}
			if runOn != "" && (len(args) > 1 || repository != "" || worktree || worktreeFrom != "" || from != "" ||
				len(credentials) > 0 || isolation != "native" || registered != nil) {
				return sentence(exitcode.Usage, "With --run-on, pass only an optional prompt: a node session has a new folder on the node, and no --repository, --worktree, --from, --credential or --isolation container.")
			}
			// A checkout and a node session have no folder of this server.
			ownFolder := repository == "" && runOn == ""
			folder := "."
			if len(args) > 0 {
				folder = args[0]
			}
			root := ""
			var err error
			if ownFolder {
				root, err = sessionFolder(folder)
				if err != nil {
					return err
				}
			}
			prompt := ""
			if !ownFolder && len(args) > 0 {
				prompt = args[0]
			} else if len(args) > 1 {
				prompt = args[1]
			}
			tool = strings.ToLower(strings.TrimSpace(tool))
			if tool != "" && driverConfigHome(tool, "/") == "" {
				return sentence(exitcode.Usage, "Unknown tool %q. Use %s.", tool, sessionToolNames())
			}
			templateID := strings.TrimSpace(template)
			if templateID != "" && !cmd.Flags().Changed("permission") {
				permission = "" // the selected template supplies its mode
			}
			// A name, or an older name, is the same permission: from here on only the name is used.
			var permissionMode string
			if permission != "" || templateID == "" {
				named, ok := sessions.ResolvePermission(permission)
				if !ok {
					return sentence(exitcode.Usage, "Unknown permission %q. Use read-only, supervised, auto-accept-edits, edits-and-commands, auto or full (the older names ask and edits-only also work).", permission)
				}
				permission, permissionMode = named.Name, named.Mode
			}
			if templateID != "" && permission == "edits-and-commands" {
				return sentence(exitcode.Usage, "A saved template cannot replace the edits-and-commands preset. Choose read-only, auto-accept-edits or supervised, or omit --permission to use the template's mode.")
			}
			// The engine lets a template's mode win over a narrower or equal named one, so full
			// with a template could start narrower than asked, with no word about it.
			if templateID != "" && permission == "full" {
				return sentence(exitcode.Usage, "A saved template supplies its own mode and can narrow full permissions. Omit --permission to use the template's mode, or omit --template to run in full.")
			}
			if isolation != "native" && isolation != "container" {
				return sentence(exitcode.Usage, "Unknown isolation %q. Use native or container.", isolation)
			}
			// The engine owns every rule about the names; the count it states here too, so a
			// start it would refuse registers no folder and resolves no profile.
			if len(credentials) > sessions.CredentialMaxNames {
				return sentence(exitcode.Usage, "A session may use at most %d managed credentials. Name fewer: --credential <name>.",
					sessions.CredentialMaxNames)
			}
			if wait && cmd.Flags().Changed("timeout") {
				cfg.timeout = 30 * time.Second
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			ctx := cmd.Context()
			// The profile first: a start the engine refuses registers no folder. Its
			// "Using …" line is said once the engine accepts the start, never before a refusal.
			var profileRef string
			var using bytes.Buffer
			if cmd.Flags().Changed("account") {
				profileRef, err = cfg.accountProfile(ctx, &using, tool, profile, account)
			} else if tool == "" && strings.TrimSpace(profile) == "" && runOn == "" {
				profileRef, err = cfg.readyToolProfile(ctx, &using)
			} else {
				if tool == "" {
					tool = "claude"
				}
				profileRef, err = cfg.toolProfile(ctx, &using, tool, profile)
			}
			if err != nil {
				return err
			}
			// The folder next, read only: the permission it stores applies when the person
			// named none, and a start the engine refuses still registers no folder.
			var ws map[string]any
			if registered != nil && str(*registered, "workspace_ref") != "" {
				ws = *registered
			} else if ownFolder {
				ws, err = cfg.findFolder(ctx, root)
				if err != nil {
					return err
				}
			}
			if !cmd.Flags().Changed("permission") && templateID == "" && ws != nil {
				if named, ok := sessions.ResolvePermission(str(ws, "default_permission")); ok && (named.Name == "full" || named.Name == "auto") {
					// A command line has no prompt to see Full or Auto on, so neither is taken
					// from the folder: it takes the flag, and the line says what to type.
					fmt.Fprintf(cmd.ErrOrStderr(), "This folder's default is %s; pass --permission %s to use it\n", named.Name, named.Name)
				} else if ok {
					permission, permissionMode = named.Name, named.Mode
					fmt.Fprintf(cmd.ErrOrStderr(), "Using permission %s (this folder's default)\n", named.Name)
				}
			}
			// The preset next, for the same reason: edits-and-commands is the engine's
			// own rules, named by their reference, and a start without them could run under
			// the profile's stored mode instead of the one the person chose.
			if permission == "edits-and-commands" {
				templateID = sessions.EditsAndCommandsRef
			}
			if ws == nil && ownFolder {
				if ws, err = cfg.registerFolder(ctx, root, dlp); err != nil {
					return err
				}
			}
			// An item is read before the session exists, so a page the engine cannot read
			// leaves no session behind. Its title and body are the first message.
			if from != "" {
				item, err := cfg.sourceItem(ctx, str(ws, "workspace_ref"), from)
				if err != nil {
					return err
				}
				prompt = sourceItemPrompt(item, prompt)
			}
			base := strings.TrimSpace(name)
			if base == "" {
				base = filepath.Base(root)
				if repository != "" {
					u, _ := url.Parse(repository)
					if u != nil {
						base = strings.TrimSuffix(filepath.Base(u.Path), ".git")
					}
				}
				if base == "" || base == "." || base == "/" {
					base = "session"
				}
				// The engine refuses a name over 200 characters; room is left for -2, -3 ….
				if r := []rune(base); len(r) > 190 {
					base = string(r[:190])
				}
			}
			taken, err := cfg.takenSessionNames(ctx)
			if err != nil {
				return err
			}
			nextName := freeSessionNames(base, taken)
			runName := nextName()
			body := map[string]any{
				"name": runName, "transport": "stream-json", "permission_mode": "",
				"effort": effort, "model": model, "workspace_ref": str(ws, "workspace_ref"),
				"isolation": isolation, "provider_profile_ref": profileRef,
			}
			if repository != "" {
				body["repository_url"] = repository
				body["repository_ref"] = repositoryRef
			}
			// Sent only when asked for: the engine works in a worktree named after the item.
			if from != "" {
				body["source_url"] = from
			}
			if runOn != "" {
				body["run_on"] = runOn
			}
			if costCap > 0 {
				body["cost_cap_micro_usd"] = costCap
			}
			if wait && cmd.Flags().Changed("timeout") {
				body["timeout_seconds"] = runTimeout.Seconds()
			}
			// The preset goes with every tool: the engine applies it in the tool's
			// own settings, or refuses one the tool cannot honor with a sentence printed as
			// is. Sent only for Claude Code, Codex, Grok and OpenCode ran with "default".
			body["permission_mode"] = permissionMode
			if templateID != "" {
				body["template_id"] = templateID
			}
			// Sent only when asked for: a start without the flag is the request it always was.
			if worktree || worktreeFrom != "" {
				body["worktree"] = true
			}
			if worktreeFrom != "" {
				body["worktree_from"] = worktreeFrom
			}
			if noSetup {
				body["no_setup"] = true
			}
			// Sent only when asked for: a start without the flag is the request it always was.
			if len(credentials) > 0 {
				body["credentials"] = credentials
			}
			// 202: the launch needs a person's approval; the session exists and waits.
			_, b, err := cfg.do(ctx, "POST", sessionRunsPath, body, http.StatusCreated, http.StatusAccepted)
			// The engine keeps a name unique among the caller's sessions, and the list above
			// may lack one (older than its page, started since, or another person's on an
			// engine that counted those): a name it refuses as held is taken, so the next one
			// is tried, as --name says (-2, -3 … when taken).
			// The refusal comes before anything starts, so a retry leaves nothing behind.
			for tries := 1; tries < maxSessionNameTries && heldSessionNameRefusal(err, runName); tries++ {
				runName = nextName()
				body["name"] = runName
				_, b, err = cfg.do(ctx, "POST", sessionRunsPath, body, http.StatusCreated, http.StatusAccepted)
			}
			var refusal *apiRefusal
			if err != nil && (worktree || worktreeFrom != "") && errors.As(err, &refusal) && refusal.status == http.StatusUnprocessableEntity {
				// The worktree the flags asked for cannot be made here: a wrong argument.
				return exitcode.New(exitcode.Usage, refusal)
			}
			if err != nil {
				return err
			}
			run := map[string]any{}
			if err := json.Unmarshal(b, &run); err != nil {
				return err
			}
			_, _ = using.WriteTo(cmd.ErrOrStderr())
			if launched != nil {
				return launched(run)
			}
			// A tool without an automatic mode asks instead; the engine stored that mode.
			if stored := str(run, "permission_mode"); permissionMode == "auto" && stored != "" && stored != "auto" {
				fmt.Fprintf(cmd.ErrOrStderr(), "%s has no automatic mode: it asks before each action instead (supervised)\n", sessionDriver(run))
			}
			if wait {
				return cfg.waitPipeline(cmd, run, prompt, costCap)
			}
			if str(run, "state") == sessionWaitingApproval {
				prompted := strings.TrimSpace(prompt) != ""
				return renderOut(cmd, func(w io.Writer) error {
					return printSessionWaitsForApproval(w, run, cfg.approvalsPage(), prompted)
				}, run)
			}
			if err := renderOut(cmd, func(w io.Writer) error {
				return printSessionStarted(w, run)
			}, run); err != nil {
				return err
			}
			if strings.TrimSpace(prompt) == "" {
				return nil
			}
			if outputIsJSON(cmd) {
				return cfg.postTurn(cmd.Context(), run, prompt, nil)
			}
			return cfg.sendTurn(cmd, run, prompt, nil, detach)
		},
	}
	cfg.addFlags(cmd)
	addDeprecatedJSONFlag(cmd)
	cmd.Flags().BoolVar(&wait, "wait", false, "wait for the turn or session to finish; return a pipeline outcome and stop a completed run")
	cmd.Flags().StringVar(&repository, "repository", "", "HTTPS repository URL to check out on the engine instead of a folder; the optional argument is the prompt")
	cmd.Flags().StringVar(&repositoryRef, "repository-ref", "", "repository branch, tag or commit (default HEAD)")
	cmd.Flags().StringVar(&runOn, "run-on", "", "run on this enrolled node, by ID, instead of this server (Olivares AI Business); the optional argument is the prompt")
	cmd.Flags().StringVar(&from, "from", "", "start from this GitHub issue or pull request page: a worktree on a branch named after it, its title and body as the first message")
	cmd.Flags().Int64Var(&costCap, "cost-cap-micro-usd", 0, "per-run cost ceiling in millionths of a US dollar; enforced by the engine on reported usage")
	cmd.Flags().Lookup("timeout").Hidden = false
	cmd.Flags().Lookup("timeout").Usage = "request timeout; with --wait, an explicit value sets the run deadline instead (positive, up to 720h)"
	cmd.Flags().StringVar(&tool, "tool", "", "agent tool: "+sessionToolNames()+" (default: the first one that is ready)")
	cmd.Flags().StringVar(&name, "name", "", "session name (default: the folder's name; -2, -3 … when taken)")
	cmd.Flags().StringVar(&profile, "profile", "", "provider profile to launch under (default: the one the engine picks, as in the console)")
	cmd.Flags().StringVar(&account, "account", "", "launch under this provider account (its name or profile reference; see olivares provider account ls)")
	cmd.Flags().StringVar(&model, "model", "", "model alias or id (default: the tool's own; Claude Code launches an alias, or none, on its exact id)")
	cmd.Flags().StringVar(&effort, "effort", "", "low|medium|high|xhigh|max")
	cmd.Flags().StringVar(&template, "template", "", "saved session template ID; its terms apply at launch and resume")
	cmd.Flags().StringVar(&permission, "permission", sessions.DefaultPermission,
		"what the agent may do: read-only, supervised, auto-accept-edits, edits-and-commands, auto (the tool decides each call; administrators only), or full (every tool, no prompts; administrators only)")
	cmd.Flags().StringVar(&dlp, "dlp", "off", "DLP posture for a folder this command registers: off, label or deny")
	cmd.Flags().StringVar(&isolation, "isolation", "native", "native (a process beside the engine) or container (podman or Docker on this server; see olivares doctor)")
	cmd.Flags().BoolVar(&detach, "detach", false, "with a prompt, send it and return without showing the reply")
	cmd.Flags().BoolVar(&noSetup, "no-setup", false, "skip the folder's setup command for this start")
	cmd.Flags().BoolVar(&worktree, "worktree", false, "work in a git worktree of its own, on a new branch (the folder must be a git repository's top folder)")
	cmd.Flags().StringVar(&worktreeFrom, "worktree-from", "", "start the worktree at this commit id or local branch instead of the current commit (implies --worktree)")
	cmd.Flags().StringArrayVar(&credentials, "credential", nil, fmt.Sprintf("managed credential the session may use, by name, sealed for the tenant (Olivares AI Business; repeatable, at most %d)", sessions.CredentialMaxNames))
	_ = cmd.RegisterFlagCompletionFunc("tool", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return driverfacts.SessionKeys(), cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("permission", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		var names []string
		for _, n := range sessions.PermissionNames() {
			names = append(append(names, n.Name), n.Aliases...)
		}
		return names, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("dlp", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{"off", "label", "deny"}, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

// sessionFolder turns the folder argument into the absolute path the engine
// registers. A relative path only means something on this host, so it must exist
// here; an absolute path that does not exist here is passed on, because the engine
// may run on another host and it checks the path itself.
func sessionFolder(arg string) (string, error) {
	p := strings.TrimSpace(arg)
	if p == "" {
		p = "."
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", exitcode.New(exitcode.Usage, err)
	}
	info, statErr := os.Stat(abs)
	switch {
	case statErr == nil && !info.IsDir():
		return "", sentence(exitcode.Usage, "%s is a file, not a folder.", abs)
	case statErr != nil && !filepath.IsAbs(p):
		return "", sentence(exitcode.Usage,
			"No folder named %q here. Give the folder first, then the prompt: olivares session start . %q", arg, arg)
	}
	return abs, nil
}

// findFolder returns the active workspace registered at root, or nil when there is none.
func (c *agentClientConfig) findFolder(ctx context.Context, root string) (map[string]any, error) {
	_, b, err := c.do(ctx, "GET", sessionWorkspacesPath, nil)
	if err != nil {
		return nil, err
	}
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(b, &page); err != nil {
		return nil, err
	}
	for _, ws := range page.Items {
		if str(ws, "root_path") == root && str(ws, "state") == "active" {
			return ws, nil
		}
	}
	return nil, nil
}

// registerFolder registers root as a workspace for sessions.
func (c *agentClientConfig) registerFolder(ctx context.Context, root, dlp string) (map[string]any, error) {
	body := map[string]any{
		"root_path": root, "name": filepath.Base(root), "mount_mode": "rw",
		"container_target": "/workspace", "dlp_mode": dlp,
	}
	_, b, err := c.do(ctx, "POST", sessionWorkspacesPath, body, http.StatusCreated)
	if err != nil {
		return nil, err
	}
	ws := map[string]any{}
	return ws, json.Unmarshal(b, &ws)
}

// sessionToolOrder is the order of the tools a session runs: the driver table's, which the
// console reads from GET /v1/m/sessions/tools.
var sessionToolOrder = driverfacts.SessionKeys()

// firstReadyTool is the first tool, in the console's order, that the engine's one
// readiness answer (provider-profiles/readiness, the console's too) says can start a
// session now; "" when none can or the answer cannot be read. With none ready,
// refused is the answer's sentence for the first tool whose key its provider refused
// ("Codex would run on the API key …, which its provider refused at the last test."),
// so the person reads the cause instead of a step for another tool. `olivares` and `tool ls` read readiness
// here, so they cannot disagree with each other or with the console: a key its
// provider refused is not ready in any of them. `session start` without --tool
// resolves the tool it names (readyToolProfile).
func (c *agentClientConfig) firstReadyTool(ctx context.Context) (tool, refused string) {
	tool, refused, _ = c.readyTool(ctx)
	return tool, refused
}

// readyTool is firstReadyTool with the reason a readiness could not be read, for
// the screen that says so instead of showing "nothing is ready". A 404 is an
// engine without the route, not a failure.
func (c *agentClientConfig) readyTool(ctx context.Context) (tool, refused string, err error) {
	status, b, err := c.do(ctx, "GET", profilesPath+"/readiness", nil, http.StatusOK, http.StatusNotFound)
	if err != nil {
		return "", "", err
	}
	if status != http.StatusOK {
		return "", "", nil
	}
	var res struct {
		Tools []struct {
			Driver  string `json:"driver"`
			Ready   bool   `json:"ready"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return "", "", err
	}
	for _, name := range sessionToolOrder {
		for _, t := range res.Tools {
			switch {
			case t.Driver != name:
			case t.Ready:
				return name, "", nil
			case t.Code == readinessKeyRefused && refused == "":
				refused = termSafe(t.Message)
			}
		}
	}
	return "", refused, nil
}

// sessionToolDisplayNames names the tools a session runs, in sessionToolOrder, so the help that
// says which one a start without --tool picks reads the same table it picks from.
func sessionToolDisplayNames() string {
	names := make([]string, 0, len(sessionToolOrder))
	for _, key := range sessionToolOrder {
		if facts, ok := driverfacts.Lookup(key); ok {
			names = append(names, facts.Name)
		}
	}
	return strings.Join(names, ", ")
}

// readinessKeyRefused is the readiness code of a tool whose only key its provider
// refused at the last test.
const readinessKeyRefused = "key_refused"

// sessionToolNames lists the tools a session runs, from the one tool table
// (driverConfigHome accepts exactly these): "claude, codex, … or mistral-vibe".
func sessionToolNames() string {
	keys := driverfacts.SessionKeys()
	if len(keys) < 2 {
		return strings.Join(keys, "")
	}
	return strings.Join(keys[:len(keys)-1], ", ") + " or " + keys[len(keys)-1]
}

// toolProfile returns the profile a session of this tool launches under: the one
// named by --profile, else the one the engine resolves for the tool (the same choice
// the console makes), and says which in one line.
func (c *agentClientConfig) toolProfile(ctx context.Context, stderr io.Writer, tool, explicit string) (string, error) {
	if ref := strings.TrimSpace(explicit); ref != "" {
		return ref, nil
	}
	if driverConfigHome(tool, "/") == "" {
		return "", sentence(exitcode.Usage, "Unknown tool %q. Use %s.", tool, sessionToolNames())
	}
	return c.launchProfile(ctx, stderr, tool)
}

// accountProfile is the profile a session launches under when the person named an
// account: found the way `tool login --account` finds it (exact name once, or a
// profile reference), with the same exit codes, and without asking the engine to
// choose. The account fixes the tool, so --tool may only repeat it.
func (c *agentClientConfig) accountProfile(ctx context.Context, stderr io.Writer, tool, profile, account string) (string, error) {
	if strings.TrimSpace(profile) != "" {
		return "", sentence(exitcode.Usage, "Use --account or --profile, not both.")
	}
	found, err := c.findToolAccount(ctx, account)
	if err != nil {
		return "", err
	}
	if tool != "" && tool != found.Driver {
		return "", sentence(exitcode.Conflict, "This account uses %s. Run olivares session start --tool %s --account %s.", toolName(found.Driver), found.Driver, termSafe(account))
	}
	fmt.Fprintf(stderr, "Using %s (account %s)\n", toolName(found.Driver), termSafe(found.Name))
	return found.Ref, nil
}

// resolveProfile asks the engine to choose the tool's profile, as for the console
// (provider-profiles/resolve): the tool's own login when it is signed in, else a
// Providers key or local model it can use; it reuses or creates the profile. The CLI
// keeps no rule of its own.
func (c *agentClientConfig) resolveProfile(ctx context.Context, tool string) (int, []byte, error) {
	return c.do(ctx, "POST", profilesPath+"/resolve", map[string]any{"driver": tool},
		http.StatusOK, http.StatusForbidden, http.StatusConflict, http.StatusServiceUnavailable, http.StatusNotFound)
}

func (c *agentClientConfig) previewProfile(ctx context.Context, tool string) (int, []byte, error) {
	q := url.Values{"driver": {tool}}
	return c.do(ctx, "GET", profilesPath+"/resolve?"+q.Encode(), nil,
		http.StatusOK, http.StatusForbidden, http.StatusConflict, http.StatusServiceUnavailable, http.StatusNotFound)
}

// readyToolProfile is the profile of the tool a start without --tool runs: the first,
// in the console's order, that the engine's readiness answer says can start now
// (firstReadyTool, the answer `olivares` and `tool ls` name as the next step), so a
// tool whose only key its provider refused is not launched. It was always Claude Code,
// even with only OpenCode and a local model set up. With none ready, or the answer
// unreadable, it is the refused key's sentence when a tool has one (the launch's own
// refusal, without a resolve), else Claude Code's resolve, whose refusal says what to
// set up.
func (c *agentClientConfig) readyToolProfile(ctx context.Context, stderr io.Writer) (string, error) {
	tool, refused := c.firstReadyTool(ctx)
	switch {
	case tool != "":
	case refused != "":
		return "", exitcode.New(exitcode.Conflict, &apiRefusal{status: http.StatusConflict, code: readinessKeyRefused, text: refused})
	default:
		tool = "claude"
	}
	return c.launchProfile(ctx, stderr, tool)
}

// launchProfile is the profile a session of the tool launches under when the person named
// neither an account nor a profile: the first account with capacity, else the engine's
// own choice.
func (c *agentClientConfig) launchProfile(ctx context.Context, stderr io.Writer, tool string) (string, error) {
	account, err := c.accountWithCapacity(ctx, tool)
	if err != nil {
		return "", err
	}
	if account.Ref != "" {
		fmt.Fprintf(stderr, "Using %s (account %s)\n", toolName(tool), termSafe(account.Name))
		return account.Ref, nil
	}
	status, b, err := c.resolveProfile(ctx, tool)
	if err == nil && status == http.StatusForbidden {
		// Members and workspace-confined developers cannot create profiles via POST /resolve,
		// so reuse an already-prepared profile from GET /resolve when one exists.
		if pStatus, pBody, pErr := c.previewProfile(ctx, tool); pErr == nil && pStatus == http.StatusOK {
			var preview struct {
				Profile map[string]any `json:"profile"`
			}
			if json.Unmarshal(pBody, &preview) == nil {
				if ref, _ := preview.Profile["profile_ref"].(string); ref != "" {
					return profileRefOf(stderr, tool, pStatus, pBody, nil)
				}
			}
		}
	}
	return profileRefOf(stderr, tool, status, b, err)
}

// accountUsageWindow is one window of the usage the tool reported for an account.
type accountUsageWindow struct {
	Window      string   `json:"window"`
	Utilization *float64 `json:"utilization"`
	ResetsAt    string   `json:"resets_at"`
}

// accountLimit reads the usage the tool reported for an account: known when the tool
// reported a percent for any window, and, when a window of the account itself (not one
// model's: seven_day:<model>) is used up and has not yet reset, the time the last of
// those resets (zero when the tool gave none).
func accountLimit(usage []accountUsageWindow, now time.Time) (known bool, resets time.Time, full bool) {
	for _, w := range usage {
		if w.Utilization == nil {
			continue
		}
		known = true
		if *w.Utilization < 100 || strings.Contains(w.Window, ":") {
			continue
		}
		at, err := time.Parse(time.RFC3339, w.ResetsAt)
		if err == nil && !at.After(now) {
			continue
		}
		full = true
		if at.After(resets) {
			resets = at
		}
	}
	return known, resets, full
}

// accountWithCapacity is the first active account of the tool, in the engine's order,
// whose tool reported its usage and shows no window used up: the account a start with
// no --account runs on, instead of the engine's choice of the host's own login, which
// can be at its limit and which a start would register as a profile with no name. It is
// the zero account when none is known to have capacity (no usage reported, the caller
// may not read accounts, or the engine lists none), and the refusal when every account
// the list holds is at its limit.
func (c *agentClientConfig) accountWithCapacity(ctx context.Context, tool string) (toolAccount, error) {
	q := url.Values{"driver": {tool}, "state": {"active"}, "limit": {"200"}}
	var listed, atLimit int
	var soonest time.Time
	seen := map[string]bool{}
	now := time.Now()
	for {
		status, b, err := c.do(ctx, "GET", providerAccountsPath+"?"+q.Encode(), nil,
			http.StatusOK, http.StatusForbidden, http.StatusNotFound)
		if err != nil {
			return toolAccount{}, err
		}
		if status != http.StatusOK {
			return toolAccount{}, nil
		}
		var page struct {
			Items []struct {
				Ref   string               `json:"account_ref"`
				Name  string               `json:"name"`
				Usage []accountUsageWindow `json:"usage"`
			} `json:"items"`
			HasMore bool   `json:"has_more"`
			Cursor  string `json:"cursor"`
		}
		if err := json.Unmarshal(b, &page); err != nil {
			return toolAccount{}, err
		}
		for _, a := range page.Items {
			known, resets, full := accountLimit(a.Usage, now)
			listed++
			if known && !full && a.Ref != "" {
				return toolAccount{Ref: a.Ref, Name: a.Name, Driver: tool}, nil
			}
			if full {
				atLimit++
				if !resets.IsZero() && (soonest.IsZero() || resets.Before(soonest)) {
					soonest = resets
				}
			}
		}
		if !page.HasMore || page.Cursor == "" || seen[page.Cursor] {
			break
		}
		seen[page.Cursor] = true
		q.Set("cursor", page.Cursor)
	}
	if listed == 0 || atLimit < listed {
		return toolAccount{}, nil
	}
	return toolAccount{}, sentence(exitcode.Conflict, "Every %s account is at its limit%s. Add one (olivares provider account add --driver %s) or wait for a reset.",
		toolName(tool), resetClause(soonest), tool)
}

// resetClause is ", the first resets <time>" for a known reset, else nothing.
func resetClause(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return ", the first resets " + at.UTC().Format("Jan 2 15:04 MST")
}

// profileRefOf is the profile reference in the engine's answer to a resolve, and
// says which profile in one line.
func profileRefOf(stderr io.Writer, tool string, status int, b []byte, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		// Readiness and operational refusals keep their engine status and code (-o json);
		// the step that fixes one is the command, not the console page.
		return "", startRemedy(tool, httpErr(status, b))
	}
	var res struct {
		Profile  map[string]any `json:"profile"`
		Reason   string         `json:"reason"`
		Provider struct {
			Kind        string `json:"kind"`
			DisplayName string `json:"display_name"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return "", err
	}
	ref := str(res.Profile, "profile_ref")
	if ref == "" {
		return "", sentence(exitcode.Server, "The engine chose no profile for %s. Name one: olivares session start --profile <profile>", toolName(tool))
	}
	name := termSafe(str(res.Profile, "display_name"))
	if name == "" {
		name = toolName(tool)
	}
	provider := termSafe(res.Provider.DisplayName)
	if res.Reason == "api_key" && provider != "" {
		// The engine names a profile it creates after its provider ("Claude Code
		// (Anthropic test)"); the line names the provider once.
		name = strings.TrimSuffix(name, " ("+provider+")")
	}
	switch {
	case str(res.Profile, "account_name") != "":
		// The rule chose an account (its own login had used up its plan): name it as --account does.
		fmt.Fprintf(stderr, "Using %s (account %s)\n", toolName(tool), termSafe(str(res.Profile, "account_name")))
	case res.Reason == "api_key" && res.Provider.Kind == "ollama":
		fmt.Fprintf(stderr, "Using %s (local model %s)\n", name, provider)
	case res.Reason == "api_key":
		fmt.Fprintf(stderr, "Using %s (API key %s)\n", name, provider)
	default:
		fmt.Fprintf(stderr, "Using %s (own login)\n", name)
	}
	return ref, nil
}

// startRemedy gives a launch refusal its next step as a command: the engine's sentence
// is for both clients and names the console's AI tools and Providers pages. The
// engine's diagnosis is kept; any other refusal is returned as it is.
func startRemedy(tool string, err error) error {
	var r *apiRefusal
	facts, ok := driverfacts.Lookup(tool)
	if !ok || !errors.As(err, &r) {
		return err
	}
	switch r.code {
	case "tool_not_installed":
		if strings.HasPrefix(r.text, "Install ") { // not Grok's missing sandbox package
			r.text = fmt.Sprintf("%s is not installed here. Install it: olivares agent tool install --driver %s --yes", facts.Name, facts.Key)
		}
	case "nothing_to_run_on":
		var steps []string
		if facts.SignIn != "" {
			steps = append(steps, "sign it in: olivares tool login "+facts.NameStem())
		}
		if len(facts.Bindings) > 0 {
			kind := facts.OwnKind
			if kind == "" {
				kind = "anthropic"
			}
			steps = append(steps, "add a key: olivares provider add --kind "+kind+" < key.txt")
		}
		if len(steps) == 0 {
			return err // its sentence already names the flag (--profile)
		}
		diagnosis, _, _ := strings.Cut(r.text, ". ")
		next := strings.Join(steps, ", or ")
		r.text = strings.TrimSuffix(diagnosis, ".") + ". " + strings.ToUpper(next[:1]) + next[1:]
	}
	return err
}

// freeSessionNames returns the names a new session may take, one per call: base,
// then base-2, base-3 …, skipping each one a session that is not cleaned and that
// the caller lists already carries: a name must pick one session.
func freeSessionNames(base string, taken map[string]string) func() string {
	i := 1
	return func() string {
		for {
			name := base
			if i > 1 {
				name = fmt.Sprintf("%s-%d", base, i)
			}
			i++
			if taken[name] == "" {
				return name
			}
		}
	}
}

// maxSessionNameTries bounds the names `session start` offers the engine when each
// one is held by a session the list did not show.
const maxSessionNameTries = 20

// heldSessionName is the engine's refusal of a name a session holds
// (modules/sessions heldRunNameErr), which `session rename` also prints.
func heldSessionName(name string) string {
	return fmt.Sprintf("Another session is already named %q. Choose another name, or rename that session first.", name)
}

// heldSessionNameRefusal reports whether err is the engine's refusal of name as held.
func heldSessionNameRefusal(err error, name string) bool {
	var refusal *apiRefusal
	return errors.As(err, &refusal) && refusal.status == http.StatusConflict && refusal.text == heldSessionName(name)
}

// takenSessionNames maps each name a session that is not cleaned carries to that
// session's reference: the names `start` and `rename` keep unique.
func (c *agentClientConfig) takenSessionNames(ctx context.Context) (map[string]string, error) {
	runs, err := c.listRuns(ctx, nil)
	if err != nil {
		return nil, err
	}
	taken := map[string]string{}
	for _, r := range runs {
		if str(r, "state") != "cleaned" && str(r, "name") != "" {
			taken[str(r, "name")] = str(r, "run_ref")
		}
	}
	return taken, nil
}

// sessionWaitingApproval is the state of a run whose launch waits for a person.
const sessionWaitingApproval = "waiting_approval"

// approvalsPage is the console page where an approver accepts or rejects a launch;
// the console is served by the engine itself.
func (c *agentClientConfig) approvalsPage() string {
	return strings.TrimRight(c.server, "/") + "/permissions?tab=approvals"
}

// sessionPlace says where a session works: its folder on this server, or the node it runs on. The
// folder of a session on a node is on that node, and the engine's record does not name it.
func sessionPlace(run map[string]any) string {
	if node := termSafe(str(run, "run_on")); node != "" {
		return "on the node " + node
	}
	where := "in " + termSafe(str(run, "workspace_path"))
	if branch := termSafe(str(run, "worktree_branch")); branch != "" {
		where += " on branch " + branch
	}
	return where
}

func printSessionWaitsForApproval(w io.Writer, run map[string]any, page string, prompted bool) error {
	name := sessionLabel(run)
	_, err := fmt.Fprintf(w, "%s (%s) waits for approval before it starts, %s.\n  An approver decides in the console: %s\n"+
		"  then: olivares session send %s \"<text>\"\n",
		name, sessionDriver(run), sessionPlace(run), page, shellWord(name))
	if err == nil && prompted {
		_, err = fmt.Fprintf(w, "Your message was not sent: send it once %s is running.\n", name)
	}
	return err
}

func printSessionStarted(w io.Writer, run map[string]any) error {
	name := sessionLabel(run)
	_, err := fmt.Fprintf(w, "Started %s (%s) %s\n  send:    olivares session send %s \"<text>\"\n"+
		"  follow:  olivares session follow %s\n  stop:    olivares session stop %s\n",
		name, sessionDriver(run), sessionPlace(run), shellWord(name), shellWord(name), shellWord(name))
	// A secret the person was granted that this session does not have: said now, before the
	// work that needs it fails.
	if notice := termSafe(str(run, "secret_grant_notice")); err == nil && notice != "" {
		_, err = fmt.Fprintf(w, "  %s\n", notice)
	}
	return err
}

// --- send and follow ---------------------------------------------------------

func newSessionSendCmd() *cobra.Command {
	var (
		cfg    agentClientConfig
		detach bool
		attach []string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "send <session> [text]",
		Short:       "Send a message to a session and show the reply",
		Long: "send gives the session one turn of input. Without text, it reads the message from\n" +
			"standard input. For Claude Code and Codex it shows the reply until the turn ends; for\n" +
			"other tools it returns once the engine accepts the message (follow shows the output).\n" +
			"A supervised session shows each tool request it waits on and, at a terminal, asks your answer.\n\n" +
			"--attach adds an image (PNG, JPEG, WebP or GIF) to the message, up to four. The tool must take\n" +
			"images (Claude Code and Codex do); another tool refuses, and nothing is sent.",
		Example: "  olivares session send my-app \"run the tests and fix what fails\"\n" +
			"  olivares session send my-app --attach shot.png \"what is wrong here?\"\n" +
			"  cat prompt.md | olivares session send my-app",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			text := ""
			if len(args) > 1 {
				text = args[1]
			} else {
				b, err := readSessionInputBytes(cmd.InOrStdin())
				if err != nil {
					return err
				}
				text = string(b)
			}
			if strings.TrimSpace(text) == "" {
				return sentence(exitcode.Usage, "Say what to send: olivares session send %s \"<text>\"", shellWord(args[0]))
			}
			if err := checkSessionInputBytes([]byte(text)); err != nil {
				return err
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var images []string
			if len(attach) > 0 {
				// Every image is stored, and the tool's refusal heard, before the message goes.
				if err := cfg.sendable(run); err != nil {
					return err
				}
				if images, err = cfg.uploadImages(cmd.Context(), run, attach); err != nil {
					return err
				}
			}
			return cfg.sendTurn(cmd, run, text, images, detach || outputIsJSON(cmd))
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&detach, "detach", false, "return once the message is accepted, without showing the reply")
	cmd.Flags().StringArrayVar(&attach, "attach", nil, "attach an image file (PNG, JPEG, WebP or GIF) to the message; repeat for several")
	return cmd
}

// sessionTurnBody is the console's rule (web/src/features/agentops/session-turn.ts):
// a run whose driver is claude (or that has no driver, a legacy run) takes a raw
// stream-json line, so the sentence is wrapped as a user frame; any other driver
// owns a protocol and takes the sentence as `text`.
func sessionTurnBody(run map[string]any, text string) (map[string]any, error) {
	if d := strings.TrimSpace(str(run, "provider_driver")); d != "" && d != "claude" {
		return map[string]any{"text": text}, nil
	}
	line, err := json.Marshal(map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": text},
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"line": string(line)}, nil
}

// sendable says why a run cannot take input now, before anything is attached or sent:
// the engine refuses a waiting run's stream with its own wording (refresh 04).
func (c *agentClientConfig) sendable(run map[string]any) error {
	switch state := str(run, "state"); state {
	case "running", "idle", "pending":
		return nil
	case sessionWaitingApproval:
		return sentence(exitcode.Conflict, "%s is waiting for approval before it starts. Send once an approver accepts it: %s",
			sessionLabel(run), c.approvalsPage())
	case "failed":
		// A failed session says what the engine recorded. Resuming it before the cause is
		// fixed fails the same way (refresh 08b: "exit 1: Not logged in").
		reason := strings.TrimRight(strings.TrimSpace(termSafe(str(run, "reason"))), ".")
		if reason == "" {
			return sentence(exitcode.Conflict, "Session %s failed. See why: olivares session show %s",
				sessionLabel(run), shellWord(sessionLabel(run)))
		}
		return sentence(exitcode.Conflict, "Session %s failed: %s. Resume it once that is fixed: olivares session resume %s",
			sessionLabel(run), reason, shellWord(sessionLabel(run)))
	default:
		return sentence(exitcode.Conflict, "Session %s is %s. Resume it first: olivares session resume %s",
			sessionLabel(run), state, shellWord(sessionLabel(run)))
	}
}

// sessionImageReadMax stops the CLI reading a file that no tool would take. It is
// not the limit: the engine states that, with the tool's own number.
const sessionImageReadMax = 16 << 20

// uploadImages stores each image file with the session and returns their ids, in the
// order given. The type is read from the bytes, as the engine will check it.
func (c *agentClientConfig) uploadImages(ctx context.Context, run map[string]any, paths []string) ([]string, error) {
	ids := make([]string, 0, len(paths))
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			reason := err.Error()
			var pathErr *fs.PathError
			if errors.As(err, &pathErr) {
				reason = pathErr.Err.Error()
			}
			return nil, sentence(exitcode.Usage, "Cannot read %s: %s", path, reason)
		}
		data, err := io.ReadAll(io.LimitReader(f, sessionImageReadMax+1))
		_ = f.Close()
		if err != nil {
			return nil, sentence(exitcode.Usage, "Cannot read %s: %s", path, err)
		}
		if len(data) > sessionImageReadMax {
			return nil, sentence(exitcode.Usage, "%s is too large to attach", path)
		}
		_, body, err := c.do(ctx, "POST", sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+"/attachments", map[string]any{
			"media_type": http.DetectContentType(data),
			"data":       base64.StdEncoding.EncodeToString(data),
		}, http.StatusCreated)
		if err != nil {
			return nil, err
		}
		var stored struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(body, &stored); err != nil || stored.ID == "" {
			return nil, sentence(exitcode.Err, "The engine did not store %s", path)
		}
		ids = append(ids, stored.ID)
	}
	return ids, nil
}

// postTurn sends one turn of input to a live run, with the stored images attached to
// it by id.
func (c *agentClientConfig) postTurn(ctx context.Context, run map[string]any, text string, images []string) error {
	if err := c.sendable(run); err != nil {
		return err
	}
	body, err := sessionTurnBody(run, text)
	if err != nil {
		return err
	}
	if len(images) > 0 {
		// The engine encodes the message for the run's tool; no raw frame is sent.
		body = map[string]any{"text": text, "attachments": images}
	}
	if _, _, err := c.do(ctx, "POST", sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+"/input", body, http.StatusAccepted); err != nil {
		return err
	}
	return nil
}

// sendTurn sends one turn and, unless detached, shows the reply. It opens the
// output stream first and lets the replay settle, so only frames written after the
// turn was sent are shown.
func (c *agentClientConfig) sendTurn(cmd *cobra.Command, run map[string]any, text string, images []string, detach bool) error {
	if err := c.sendable(run); err != nil {
		return err
	}
	if detach || !sessionShowsTurns(run) {
		if err := c.postTurn(cmd.Context(), run, text, images); err != nil {
			return err
		}
		return renderOut(cmd, func(w io.Writer) error {
			_, err := fmt.Fprintf(w, "Sent to %s. See the reply: olivares session follow %s\n",
				sessionLabel(run), shellWord(sessionLabel(run)))
			return err
		}, map[string]any{"run_ref": str(run, "run_ref"), "sent": true})
	}
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	frames, errs := c.openFrames(ctx, str(run, "run_ref"), 0)
	view := newSessionView(cmd.OutOrStdout())
	last, err := settleReplay(frames, errs, view.replayed)
	if errors.Is(err, errSessionEnded) {
		// The tool may have exited before its first turn; the engine records why.
		if now, rerr := c.findSession(ctx, str(run, "run_ref")); rerr == nil {
			if serr := c.sendable(now); serr != nil {
				return serr
			}
		}
	}
	if err != nil {
		return err
	}
	if err := c.postTurn(ctx, run, text, images); err != nil {
		return err
	}
	defer c.watchToolApproval(ctx, cmd, run)()
	view.driver, view.engineSupplied, view.readyShown = sessionDriver(run), engineSupplied(run), true
	view.noOneAsked = noOneAsked(run)
	// A reply received before the stream stopped is shown before any failure sentence.
	defer view.finish()
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				select {
				case err := <-errs:
					return err
				default:
				}
				return sentence(exitcode.Err, "The session's output ended before the turn finished. See it: olivares session show %s",
					shellWord(sessionLabel(run)))
			}
			if f.Seq <= last {
				continue
			}
			if view.render(f.Line) {
				if view.failed {
					// The turn's failure is already on screen; the code is for scripts.
					return exitcode.New(exitcode.Err, nil)
				}
				return nil
			}
		case err := <-errs:
			return err
		case <-ctx.Done():
			return nil
		}
	}
}

// sessionShowsTurns reports whether this CLI can tell when a turn of this run ends:
// a Claude stream-json run emits a `result` frame, a Codex run `turn/completed`, an
// OpenCode, Grok Build, Gemini CLI, Cursor CLI or ACP Registry agent run (ACP) the session/prompt
// result with its stopReason. Another driver's frames are its own protocol, so send returns once
// the engine accepts the message.
func sessionShowsTurns(run map[string]any) bool {
	switch d := strings.TrimSpace(str(run, "provider_driver")); {
	case d == "", d == "claude", d == "codex", acpSessionDriver(d):
		return str(run, "transport") != "remote-control"
	}
	return false
}

// acpSessionDriver reports a driver whose session speaks ACP: the four with their own
// driver, and every ACP Registry agent the generic ACP driver runs.
func acpSessionDriver(driver string) bool {
	switch driver {
	case "opencode", "grok", "gemini-cli", "cursor":
		return true
	}
	f, ok := driverfacts.Lookup(driver)
	return ok && f.Registry != "" && f.Session
}

// sessionFrame is one output frame of the attach stream.
type sessionFrame struct {
	Seq  int64  `json:"seq"`
	Line string `json:"line"`
}

// errSessionNotLive is the attach `notice` for a run with no bridged I/O.
var errSessionNotLive = errors.New("session output is not available")

// errSessionEnded is a stream that ended before input could be sent.
var errSessionEnded = sentence(exitcode.Conflict, "The session's output has ended, so it cannot take a message. Resume it first.")

// followErr turns a refused or absent stream into the sentence follow prints.
func followErr(run map[string]any, err error) error {
	if errors.Is(err, errSessionNotLive) {
		return sentence(exitcode.Conflict, "Session %s is %s and has no live output. See it: olivares session show %s",
			sessionLabel(run), str(run, "state"), shellWord(sessionLabel(run)))
	}
	return err
}

// openFrames streams the run's output frames. frames closes when the stream ends;
// errs carries at most one error.
func (c *agentClientConfig) openFrames(ctx context.Context, ref string, from int64) (<-chan sessionFrame, <-chan error) {
	frames := make(chan sessionFrame, 256)
	errs := make(chan error, 1)
	fail := func(err error) {
		select {
		case errs <- err:
		default:
		}
	}
	go func() {
		defer close(frames)
		err := c.readAttach(ctx, ref, from, func(event, data string) bool {
			switch event {
			case "output":
				var f sessionFrame
				if json.Unmarshal([]byte(data), &f) == nil {
					select {
					case frames <- f:
					case <-ctx.Done():
						return false
					}
				}
			case "notice":
				var n struct {
					State, Detail string
					IOUnavailable string `json:"io_unavailable"`
				}
				_ = json.Unmarshal([]byte(data), &n)
				if n.IOUnavailable != "" {
					fail(exitcode.New(exitcode.Conflict, fmt.Errorf("%w: the session is %s (%s)", errSessionNotLive, n.State, n.Detail)))
					return false
				}
			case "end":
				return false
			}
			return true
		})
		if err != nil && ctx.Err() == nil {
			fail(err)
		}
	}()
	return frames, errs
}

// readAttach opens GET /runs/{ref}/attach and calls fn for every SSE event until fn
// returns false or the stream ends.
func (c *agentClientConfig) readAttach(ctx context.Context, ref string, from int64, fn func(event, data string) bool) error {
	path := fmt.Sprintf("%s/%s/attach?from=%d", sessionRunsPath, url.PathEscape(ref), from)
	req, err := c.newRequest(ctx, "GET", path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	client, err := c.streamTransport()
	if err != nil {
		return err
	}
	resp, err := cliDo(client, req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, readErr := readCLIResponse(resp, req, 1<<20, false)
		return guardCLIRefusalError(httpErr(resp.StatusCode, b), resp.StatusCode, cliRequestSecrets(req), readErr)
	}
	return scanSSE(resp.Body, fn)
}

// settleReplay drains the frames the attach stream replays at once and returns
// the last sequence number it saw. The server writes the whole replay before it
// waits for new output, so a short quiet period marks its end.
func settleReplay(frames <-chan sessionFrame, errs <-chan error, seen func(line string)) (int64, error) {
	const quiet, ceiling = 400 * time.Millisecond, 3 * time.Second
	var last int64
	deadline := time.After(ceiling)
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				// The stream ended during the replay: either it was refused (the error
				// is waiting) or the session's output is over. Never send into either.
				select {
				case err := <-errs:
					return 0, err
				default:
				}
				return 0, errSessionEnded
			}
			if f.Seq > last {
				last = f.Seq
			}
			if seen != nil {
				seen(f.Line)
			}
		case err := <-errs:
			return 0, err
		case <-time.After(quiet):
			return last, nil
		case <-deadline:
			return last, nil
		}
	}
}

func newSessionFollowCmd() *cobra.Command {
	var (
		cfg  agentClientConfig
		from int64
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "follow <session>",
		Short:       "Show a session's output as it happens",
		Long: "follow shows what the session has written so far and keeps showing new output\n" +
			"until the session ends or you press Ctrl-C. -o json prints the raw frames.\n\n" +
			"A supervised session that waits on your answer to a tool request shows the request here: at a\n" +
			"terminal follow asks and records your answer, elsewhere it prints the command that answers.",
		Example:           "  olivares session follow my-app\n  olivares session follow my-app -o json",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			raw := outputIsJSON(cmd)
			view := newSessionView(cmd.OutOrStdout())
			view.driver, view.engineSupplied = sessionDriver(run), engineSupplied(run)
			view.noOneAsked, view.showsPrompts = noOneAsked(run), true
			defer view.finish()
			defer cfg.watchToolApproval(cmd.Context(), cmd, run)()
			frames, errs := cfg.openFrames(cmd.Context(), str(run, "run_ref"), from)
			for {
				select {
				case f, ok := <-frames:
					if !ok {
						select {
						case err := <-errs:
							return followErr(run, err)
						default:
						}
						return nil
					}
					if raw {
						fmt.Fprintln(cmd.OutOrStdout(), f.Line)
						continue
					}
					view.render(f.Line)
				case err := <-errs:
					return followErr(run, err)
				case <-cmd.Context().Done():
					return nil
				}
			}
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().Int64Var(&from, "from", 0, "start from this output sequence number")
	return cmd
}

// --- ls, show, stop, resume, interrupt, rm, events ------------------------------

func newSessionListCmd() *cobra.Command {
	var (
		cfg      agentClientConfig
		all      bool
		archived bool
		observed bool
		state    string
		account  string
		limit    int
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List sessions, pinned first, then newest first",
		Long: "ls prints one row per session: name, state, tool, folder, when it started and its id.\n" +
			"Sessions you pinned come first, in the order you pinned them (-o json carries pinned and\n" +
			"pinned_at; the table shows the order), then the rest newest first. A session Olivares only\n" +
			"observes (one you did not start here) is listed once you pin it, with its id live:<id>, which\n" +
			"pin and unpin take; --observed lists all of them.\n" +
			"Stopped and failed sessions are listed until you remove them. Archived sessions are left\n" +
			"out unless --all or --state is given; --archived lists only those. The table holds every\n" +
			"open session and the newest --limit finished ones (20), and says how many it left out;\n" +
			"--all lists every session, and -o json always does. Use the name, the start of the name\n" +
			"or the id with the other session commands.",
		Example: "  olivares session ls\n  olivares session ls --limit 50\n  olivares session ls --state running -o json\n  olivares session ls --state running --account work-2 -o json\n  olivares session ls --archived\n  olivares session ls --observed",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return sentence(exitcode.Usage, "--limit must be at least 1. For every session: olivares session ls --all")
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			// The engine applies both filters before it pages. An engine older than
			// this CLI ignores the account, so what it answers is checked again here:
			// a list that says "this account" must never hold another's sessions.
			filter := url.Values{}
			if state != "" {
				filter.Set("state", state)
			}
			accountRef := ""
			if strings.TrimSpace(account) != "" {
				target, err := cfg.findToolAccount(cmd.Context(), account)
				if err != nil {
					return err
				}
				accountRef = target.Ref
				filter.Set("provider_profile_ref", accountRef)
			}
			runs, err := cfg.listRuns(cmd.Context(), filter)
			if err != nil {
				return err
			}
			shown := make([]map[string]any, 0, len(runs))
			hidden := 0 // archived sessions the plain list left out
			for _, r := range runs {
				s := str(r, "state")
				// The engine lists archived sessions with archived_at and leaves the
				// choice to its clients: the plain list leaves them out, as it
				// leaves released ones, and --all or a state asked by name keeps them.
				shelved := str(r, "archived_at") != ""
				if (state != "" && s != state) || (state == "" && !all && s == "cleaned") ||
					(accountRef != "" && str(r, "provider_profile_ref") != accountRef) ||
					(archived && !shelved) {
					continue
				}
				if !archived && state == "" && !all && shelved {
					hidden++
					continue
				}
				shown = append(shown, r)
			}
			// Sessions Olivares only observes join the list when pinned, or all of
			// them with --observed. A state, an account or --archived names runs only.
			if state == "" && accountRef == "" && !archived {
				seen, err := cfg.listObserved(cmd.Context(), !observed)
				if err != nil {
					return err
				}
				shown = append(shown, seen...)
			}
			// The caller's own pins first, in the order they were pinned, then the
			// rest newest first. Stable, so the newest-first order survives
			// among the unpinned, and JSON keeps the order the table shows.
			sort.SliceStable(shown, func(i, j int) bool { return pinnedBefore(shown[i], shown[j]) })
			// The table holds every open session and the newest `limit` finished ones;
			// --all lists them all. -o json gets `shown` whole: a script reads it.
			listed := shown
			if !all {
				listed = make([]map[string]any, 0, len(shown))
				finished := 0
				for _, r := range shown {
					switch str(r, "state") {
					case "pending", sessionWaitingApproval, "running", "idle":
					default:
						if finished++; finished > limit {
							continue
						}
					}
					listed = append(listed, r)
				}
			}
			table := termrender.Table{
				Header: []string{"name", "state", "tool", "folder", "started", "id"},
				Empty:  "No sessions yet. Start one: olivares session start <folder>",
			}
			switch {
			case archived:
				table.Empty = "No archived sessions."
			case hidden > 0:
				// Every session is archived: "none yet" would be false.
				table.Empty = fmt.Sprintf("No sessions in the list; %d archived. List them: olivares session ls --archived", hidden)
			}
			return renderOut(cmd, func(out io.Writer) error {
				folderLabels := make(map[string]string)
				now := time.Now()
				waiting := 0
				for _, r := range listed {
					s := str(r, "state")
					if s == sessionWaitingApproval {
						waiting++
						s = "needs approval"
					}
					if q, ok := r["start_queue"].(map[string]any); ok {
						if pos, ok := q["position"].(float64); ok {
							s = fmt.Sprintf("queued %d", int(pos))
						}
					}
					folder := homeShort(termSafe(str(r, "workspace_path")))
					if ref := str(r, "workspace_ref"); ref != "" {
						label, ok := folderLabels[ref]
						if !ok {
							status, body, err := cfg.do(cmd.Context(), http.MethodGet, sessionWorkspacesPath+"/"+url.PathEscape(ref), nil, http.StatusOK, http.StatusForbidden, http.StatusNotFound)
							if err != nil {
								return err
							}
							label = "(folder unavailable)"
							if status == http.StatusOK {
								var ws map[string]any
								if err := json.Unmarshal(body, &ws); err != nil {
									return err
								}
								if name := strings.TrimSpace(str(ws, "name")); name != "" {
									label = termSafe(name)
								} else {
									label = homeShort(termSafe(str(ws, "root_path")))
								}
							}
							folderLabels[ref] = label
						}
						folder = label
					}
					if str(r, "workspace_ref") == "" && folder != "" && r["observed"] != true {
						// The engine made this folder for the session; its path is an id.
						folder = "(its own folder)"
					}
					table.Marks = append(table.Marks, toolMark(sessionDriver(r)))
					table.Rows = append(table.Rows, []string{sessionDisplay(r), s, sessionDriver(r),
						folder, sinceText(str(r, "created_at"), now), termSafe(sessionShortID(r))})
					table.Roles = append(table.Roles, []termrender.Role{termrender.RoleNone, sessionStateRole(s)})
				}
				r := renderTo(out)
				r.Table(table)
				if len(listed) < len(shown) {
					// The read holds the newest sessionListLimit runs: past that the count is a floor.
					of := fmt.Sprint(len(shown))
					if len(runs) >= sessionListLimit {
						of += " or more"
					}
					r.Line(fmt.Sprintf("Showing %d of %s sessions. More: --limit N, or --all for every session.", len(listed), of))
				}
				if waiting > 0 {
					noun := "session needs"
					if waiting > 1 {
						noun = "sessions need"
					}
					r.Line(r.Paint(fmt.Sprintf("%d %s approval: %s", waiting, noun, cfg.approvalsPage()), termrender.RoleWarn))
				}
				return nil
			}, shown)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&all, "all", false, "list every session: released (cleaned) and archived ones too, and no limit")
	cmd.Flags().IntVar(&limit, "limit", 20, "how many finished sessions the table lists (open sessions are always listed)")
	cmd.Flags().BoolVar(&observed, "observed", false, "also list sessions Olivares only observes (not started here), not just the ones you pinned")
	cmd.Flags().BoolVar(&archived, "archived", false, "list only archived sessions")
	cmd.Flags().StringVar(&state, "state", "", "only sessions in this state (pending|waiting_approval|running|idle|stopped|failed|cleaned)")
	cmd.Flags().StringVar(&account, "account", "", "only sessions of this account (its name or profile reference; see olivares provider account ls)")
	return cmd
}

func newSessionShowCmd() *cobra.Command {
	var cfg agentClientConfig
	var activity bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "show <session>",
		Aliases:     []string{"get"},
		Short:       "Show one session",
		Long: "show prints one session's details: name, state, tool, folder, start time, cost so far\n" +
			"and its id. Use it to check a session before you send to it, stop it or remove it.\n\n" +
			"Inside a session, self or current names the session in OLIVARES_WORK_SESSION_ID.\n\n" +
			"With --activity it prints what the session's tool is doing instead, as the console's side\n" +
			"panel shows it: the agents it spawned, its background tasks, the files it changed, its own\n" +
			"task list and its context. It is read from the tool's own transcript (Claude Code).",
		Example:           "  olivares session show my-app\n  olivares session show my-app -o json\n  olivares session show my-app --activity -o json",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			run, err := cfg.findSessionTarget(cmd.Context(), args)
			if err != nil {
				return err
			}
			if activity {
				raw, err := cfg.fetchSessionActivity(cmd.Context(), run)
				if err != nil {
					return err
				}
				return renderOut(cmd, func(w io.Writer) error {
					return printSessionActivity(w, raw, str(run, "workspace_path"))
				}, raw)
			}
			return renderOut(cmd, func(w io.Writer) error {
				printSessionFields(w, run, cfg.profileName(cmd.Context(), str(run, "provider_profile_ref")))
				return nil
			}, run)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&activity, "activity", false, "print what the session's tool is doing: agents, background tasks, files, task list, context")
	return cmd
}

// profileName is the account name of a session's profile, else its display name; ""
// when the session names none or the engine does not answer (the line is left out).
func (c *agentClientConfig) profileName(ctx context.Context, ref string) string {
	if ref == "" {
		return ""
	}
	status, b, err := c.do(ctx, "GET", profilesPath+"/"+url.PathEscape(ref), nil)
	if err != nil || status != http.StatusOK {
		return ""
	}
	var p struct {
		AccountName string `json:"account_name"`
		DisplayName string `json:"display_name"`
	}
	if json.Unmarshal(b, &p) != nil {
		return ""
	}
	if p.AccountName != "" {
		return p.AccountName
	}
	return p.DisplayName
}

// permissionOfMode is the permission name of a mode the tool reported (supervised for
// Claude Code's "default"), else the report as the tool gave it (Codex's on-request · …).
func permissionOfMode(mode string) string {
	for _, n := range sessions.PermissionNames() {
		if n.Mode != "" && n.Mode == mode {
			return n.Name
		}
	}
	return mode
}

// printSessionFields prints one session; account is the name of the account or profile
// it runs under ("" when unknown).
func printSessionFields(w io.Writer, run map[string]any, account string) {
	state := str(run, "state")
	fields := []termrender.Field{
		{Key: "name", Value: sessionLabel(run)},
	}
	// The title the engine cut from the first message is shown beside the name and
	// never in place of it: a session is addressed by its name or id.
	if title := termSafe(str(run, "title")); title != "" {
		fields = append(fields, termrender.Field{Key: "title", Value: title})
	}
	fields = append(fields, termrender.Field{Key: "state", Value: state, Role: sessionStateRole(state)})
	if queued := startQueueSentence(run); queued != "" {
		fields = append(fields, termrender.Field{Key: "queued", Value: queued})
	}
	// A failed session always says why; a stopped one says so when the engine gave a
	// reason a person acts on ("Access changed for <user>; resume to continue ...").
	if reason := termSafe(str(run, "reason")); state == "failed" || (state == "stopped" && strings.TrimSpace(reason) != "") {
		fields = append(fields, termrender.Field{Key: "reason", Value: reason})
	}
	fields = append(fields, termrender.Field{Key: "tool", Value: sessionDriver(run)})
	if account != "" {
		fields = append(fields, termrender.Field{Key: "account", Value: termSafe(account)})
	}
	// A turn the tool ended on a usage or rate limit says so, and until when.
	if sentence := limitSentence(run, time.Now()); sentence != "" {
		fields = append(fields, termrender.Field{Key: "limit", Value: sentence, Role: termrender.RoleWarn})
	}
	// The mode the tool itself last reported, by the permission name a person picks when
	// it is one (supervised, not Claude Code's "default"); any other report as the tool said it.
	if mode := termSafe(permissionOfMode(str(run, "tool_mode"))); mode != "" {
		fields = append(fields, termrender.Field{Key: "mode", Value: mode})
	}
	// A session on a node works in a folder of that node; the path in the record is one of this server.
	if node := termSafe(str(run, "run_on")); node != "" {
		fields = append(fields, termrender.Field{Key: "node", Value: node})
	} else {
		fields = append(fields, termrender.Field{Key: "folder", Value: termSafe(str(run, "workspace_path"))})
	}
	// A session in its own git worktree says on which branch.
	if branch := termSafe(str(run, "worktree_branch")); branch != "" {
		fields = append(fields, termrender.Field{Key: "branch", Value: branch})
	}
	// A session started from a GitHub issue or pull request links back to it.
	if item := termSafe(str(run, "source_url")); item != "" {
		fields = append(fields, termrender.Field{Key: "from", Value: item})
	}
	fields = append(fields, termrender.Field{Key: "started", Value: str(run, "started_at")})
	if stopped := str(run, "stopped_at"); stopped != "" {
		fields = append(fields, termrender.Field{Key: "stopped", Value: stopped})
	}
	fields = append(fields,
		termrender.Field{Key: "cost", Value: strings.TrimPrefix(runCostLine(run), "cost ")},
		termrender.Field{Key: "id", Value: str(run, "run_ref")},
	)
	// The canonical osn_ ID is what another session's peer send names.
	if sid := termSafe(str(run, "canonical_sid")); sid != "" {
		fields = append(fields, termrender.Field{Key: "session id", Value: sid})
	}
	renderTo(w).Fields(fields)
}

// newSessionLifecycleCmd is stop and resume: one POST, one sentence.
// sessionLifecycleLong is the Long of stop and resume.
var sessionLifecycleLong = map[string]string{
	"stop": "stop ends the tool's process and keeps the session, its folder and its conversation.\n" +
		"It prints \"Stopped <name>.\" Resume it later, or remove it: olivares session rm <name>.",
	"resume": "resume starts the tool again for a stopped session, in the same folder and with the\n" +
		"same conversation. It prints \"Resumed <name>.\" Then send to it or follow it.",
}

func newSessionLifecycleCmd(use, short, suffix, done string) *cobra.Command {
	var atReset bool
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations:       map[string]string{"changes_data": "write"},
		Use:               use + " <session>",
		Short:             short,
		Long:              sessionLifecycleLong[use],
		Example:           "  olivares session " + use + " my-app",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var body any
			if atReset {
				body = map[string]any{"at_reset": true}
			}
			_, b, err := cfg.do(cmd.Context(), "POST", sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+suffix, body, http.StatusOK)
			if err != nil {
				return err
			}
			updated := map[string]any{}
			if err := json.Unmarshal(b, &updated); err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				if atReset {
					_, err := fmt.Fprintf(w, "Resumes %s.\n", str(updated, "resume_at"))
					return err
				}
				_, err := fmt.Fprintf(w, "%s %s.\n", done, sessionLabel(updated))
				return err
			}, updated)
		},
	}
	if use == "resume" {
		cmd.Flags().BoolVar(&atReset, "at-reset", false, "resume after the account usage reset")
	}
	cfg.addFlags(cmd)
	return cmd
}

// sessionPinLong is the Long of pin and unpin.
var sessionPinLong = map[string]string{
	"pin": "pin keeps a session first in YOUR list: the console's rail and \"olivares session ls\" put it\n" +
		"above the usual order, in the order you pinned. The pin is stored on the server, follows you\n" +
		"to another browser or machine, and changes no one else's list. A session Olivares only observes\n" +
		"(one you did not start here; \"olivares session ls --observed\" lists them) is named by its id\n" +
		"as that list prints it, live:<id>. It prints \"Pinned <name>.\"",
	"unpin": "unpin removes your pin; the session returns to the usual order. It prints \"Unpinned <name>.\"",
}

// newSessionPinCmd is pin and unpin: the caller's own mark, one call, one
// sentence. The pin lives on the server, so it follows the person to the console
// and other machines.
func newSessionPinCmd(use, short, method, done string) *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations:       map[string]string{"changes_data": "write"},
		Use:               use + " <session>",
		Short:             short,
		Long:              sessionPinLong[use],
		Example:           "  olivares session " + use + " my-app",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			// The pin routes differ by what is pinned: a run, or the live row of a session
			// Olivares only observes, named as "olivares session ls --observed" prints it.
			var run map[string]any
			var pinPath string
			if liveRef, observed := strings.CutPrefix(strings.TrimSpace(args[0]), observedAddressPrefix); observed {
				row, err := cfg.getObserved(cmd.Context(), liveRef)
				if err != nil {
					return err
				}
				run, pinPath = row, sessionLivePath+"/by-id/"+url.PathEscape(liveRef)+"/pin"
			} else {
				found, err := cfg.findSession(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				run, pinPath = found, sessionRunsPath+"/"+url.PathEscape(str(found, "run_ref"))+"/pin"
			}
			_, b, err := cfg.do(cmd.Context(), method, pinPath, nil, http.StatusOK)
			if err != nil {
				return err
			}
			pinState := map[string]any{}
			if err := json.Unmarshal(b, &pinState); err != nil {
				return fmt.Errorf("%s %s, but the engine's answer was unreadable: %w", strings.ToLower(done), sessionLabel(run), err)
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "%s %s.\n", done, sessionLabel(run))
				return err
			}, pinState)
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

// newSessionSnoozeCmd is snooze: the caller's own mark that takes a session out of
// their list in the console until a moment, kept on the server like the pin.
func newSessionSnoozeCmd() *cobra.Command {
	var (
		cfg  agentClientConfig
		undo bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "snooze <session> <for|until>",
		Short:       "Hide a session from your list until a moment",
		Long: "snooze takes a session out of YOUR list in the console until the moment you name: a duration\n" +
			"from now (90m, 2h, 48h) or a time (2026-10-20T09:00:00Z). It comes back by itself then; a\n" +
			"second snooze moves the moment and --undo brings it back now. The mark is stored on the server\n" +
			"and changes no one else's list. It prints \"Snoozed <name> until <time>.\"",
		Example: "  olivares session snooze my-app 2h\n" +
			"  olivares session snooze my-app 2026-10-20T09:00:00Z\n" +
			"  olivares session snooze my-app --undo",
		Args: func(cmd *cobra.Command, args []string) error {
			if undo {
				return cobra.ExactArgs(1)(cmd, args)
			}
			return cobra.ExactArgs(2)(cmd, args)
		},
		ValidArgsFunction: completeFirstSession,
		RunE: func(cmd *cobra.Command, args []string) error {
			method, done, body := http.MethodDelete, "Unsnoozed", any(nil)
			if !undo {
				until, err := snoozeUntil(args[1], time.Now())
				if err != nil {
					return err
				}
				method, done, body = http.MethodPost, "Snoozed", map[string]any{"until": until}
			}
			return markSession(cmd, &cfg, args[0], method, "/snooze", body, func(run, mark map[string]any) string {
				if undo {
					return done + " " + sessionLabel(run) + "."
				}
				return fmt.Sprintf("%s %s until %s.", done, sessionLabel(run), str(mark, "snoozed_until"))
			})
		},
	}
	cmd.Flags().BoolVar(&undo, "undo", false, "End the snooze now")
	cfg.addFlags(cmd)
	return cmd
}

// newSessionDoneCmd is done: the caller's own mark that files a session under Earlier in
// the console, kept on the server like the pin.
func newSessionDoneCmd() *cobra.Command {
	var (
		cfg  agentClientConfig
		undo bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "done <session>",
		Short:       "Mark a session done in your list",
		Long: "done files a session under Earlier in YOUR list in the console, whatever it is doing; --undo\n" +
			"returns it to the usual group. The mark is stored on the server and changes no one else's\n" +
			"list. It prints \"Marked <name> done.\"",
		Example:           "  olivares session done my-app\n  olivares session done my-app --undo",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeFirstSession,
		RunE: func(cmd *cobra.Command, args []string) error {
			method, state := http.MethodPost, "done"
			if undo {
				method, state = http.MethodDelete, "not done"
			}
			return markSession(cmd, &cfg, args[0], method, "/done", nil, func(run, _ map[string]any) string {
				return "Marked " + sessionLabel(run) + " " + state + "."
			})
		},
	}
	cmd.Flags().BoolVar(&undo, "undo", false, "Remove the done mark")
	cfg.addFlags(cmd)
	return cmd
}

// newSessionUnreadCmd is unread: the caller's own mark that makes a session read as
// unread in the console, kept on the server like the pin.
func newSessionUnreadCmd() *cobra.Command {
	var (
		cfg  agentClientConfig
		undo bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "unread <session>",
		Short:       "Mark a session unread in your list",
		Long: "unread makes a session read as unread in YOUR list in the console, until you open it or\n" +
			"mark it read; --undo marks it read now. The console marks a session read when you open\n" +
			"it, and a session reads as unread once it does something after that. The mark is stored on\n" +
			"the server and changes no one else's list. It prints \"Marked <name> unread.\"",
		Example:           "  olivares session unread my-app\n  olivares session unread my-app --undo",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeFirstSession,
		RunE: func(cmd *cobra.Command, args []string) error {
			method, state := http.MethodPost, "unread"
			if undo {
				method, state = http.MethodDelete, "read"
			}
			return markSession(cmd, &cfg, args[0], method, "/unread", nil, func(run, _ map[string]any) string {
				return "Marked " + sessionLabel(run) + " " + state + "."
			})
		},
	}
	cmd.Flags().BoolVar(&undo, "undo", false, "Mark the session read")
	cfg.addFlags(cmd)
	return cmd
}

// completeFirstSession completes the session argument and nothing after it.
func completeFirstSession(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return completeSessions(cmd, args, toComplete)
}

// snoozeUntil reads a snooze's moment, a duration from now or an RFC 3339 time, as the
// RFC 3339 UTC time the engine takes. The engine refuses a moment that has passed;
// a negative or zero duration is refused here, before any call.
func snoozeUntil(arg string, now time.Time) (string, error) {
	if d, err := time.ParseDuration(arg); err == nil {
		if d <= 0 {
			return "", fmt.Errorf("snooze for %q: the duration must be positive, for example 2h", arg)
		}
		return now.Add(d).UTC().Format(time.RFC3339), nil
	}
	t, err := time.Parse(time.RFC3339, arg)
	if err != nil {
		return "", fmt.Errorf("snooze until %q: give a duration (90m, 2h) or a time (2026-10-20T09:00:00Z)", arg)
	}
	return t.UTC().Format(time.RFC3339), nil
}

// markSession is one call of snooze or done on the named session: the caller's own mark,
// one sentence, and the engine's answer as the JSON output.
func markSession(cmd *cobra.Command, cfg *agentClientConfig, name, method, route string, body any, say func(run, mark map[string]any) string) error {
	if err := cfg.resolve(); err != nil {
		return err
	}
	run, err := cfg.findSession(cmd.Context(), name)
	if err != nil {
		return err
	}
	_, b, err := cfg.do(cmd.Context(), method, sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+route, body, http.StatusOK)
	if err != nil {
		return err
	}
	mark := map[string]any{}
	if err := json.Unmarshal(b, &mark); err != nil {
		return fmt.Errorf("the engine marked %s, but its answer was unreadable: %w", sessionLabel(run), err)
	}
	return renderOut(cmd, func(w io.Writer) error {
		_, err := fmt.Fprintln(w, say(run, mark))
		return err
	}, mark)
}

// newSessionRenameCmd is rename: the session's own name, one PUT, one sentence. The
// name is the session's, so every person and client sees the new one.
func newSessionRenameCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "rename <session> <name>",
		Short:       "Rename a session",
		Long: "rename gives a session a new name, the one every list, the console and the other session\n" +
			"commands show. It prints \"Renamed <old> to <new>.\" An empty name (\"\") clears it, and the\n" +
			"session is shown by its id; it prints \"Cleared the name of <old>.\"",
		Example:           "  olivares session rename my-app release-notes\n  olivares session rename release-notes \"\"",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			// A name must pick one session, as `start` keeps it: a second session with
			// this name would take the other's place in every later command. The name the
			// session already has changes nothing, so it is never refused.
			if name := strings.TrimSpace(args[1]); name != str(run, "name") {
				taken, err := cfg.takenSessionNames(cmd.Context())
				if err != nil {
					return err
				}
				if holder := taken[name]; holder != "" && holder != str(run, "run_ref") {
					return sentence(exitcode.Conflict, "%s", heldSessionName(name))
				}
			}
			_, b, err := cfg.do(cmd.Context(), "PUT", sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+"/name",
				map[string]any{"name": args[1]}, http.StatusOK)
			if err != nil {
				return err
			}
			updated := map[string]any{}
			if err := json.Unmarshal(b, &updated); err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				if strings.TrimSpace(str(updated, "name")) == "" {
					_, err := fmt.Fprintf(w, "Cleared the name of %s.\n", sessionLabel(run))
					return err
				}
				_, err := fmt.Fprintf(w, "Renamed %s to %s.\n", sessionLabel(run), sessionLabel(updated))
				return err
			}, updated)
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

// sessionTitleStyles are the styles the engine cuts a title in (modules/sessions run_title.go).
var sessionTitleStyles = []string{"short", "sentence", "long"}

// newSessionTitleCmd is title: the engine cuts the session's title from its first message,
// on its own host, and the session shows it where it has no name. One POST.
func newSessionTitleCmd() *cobra.Command {
	var cfg agentClientConfig
	var style string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "title <session> [--style short|sentence|long]",
		Short:       "Make a session's title from its first message",
		Long: "title has the engine cut a short title from the first message you sent the session, and\n" +
			"keeps it on the session: the list and the console show it where the session has no name. No\n" +
			"model is asked, so nothing leaves the machine. The name stays yours: a title never replaces\n" +
			"it, and `rename` is how you choose a name. Run it again, with another --style, to cut the\n" +
			"title again: short keeps 28 characters, sentence 60 (the default), long 100. It needs the\n" +
			"permission to write the session and to read its output.",
		Example:           "  olivares session title my-app\n  olivares session title my-app --style short",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if style != "" && !slices.Contains(sessionTitleStyles, style) {
				return sentence(exitcode.Usage, "--style is short, sentence or long, not %q.", style)
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			body := map[string]any{}
			if style != "" {
				body["style"] = style
			}
			_, b, err := cfg.do(cmd.Context(), "POST", sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+"/title",
				body, http.StatusOK)
			if err != nil {
				return err
			}
			updated := map[string]any{}
			if err := json.Unmarshal(b, &updated); err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Titled %s: %s.\n", sessionLabel(updated), termSafe(str(updated, "title")))
				return err
			}, updated)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&style, "style", "", "how much of the first message the title keeps: short, sentence (default) or long")
	return cmd
}

// newSessionArchiveCmd is archive and, with --undo, unarchive: the session's own
// mark, one call, one sentence. An archived session keeps running or stays stopped
// as it was; lists leave it out until it is unarchived.
func newSessionArchiveCmd() *cobra.Command {
	var cfg agentClientConfig
	var undo bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "archive <session>",
		Short:       "Archive a session, or unarchive it with --undo",
		Long: "archive takes a session out of your lists without stopping or removing it: \"olivares\n" +
			"session ls\" and the console leave archived sessions out, and \"olivares session ls --archived\"\n" +
			"lists them. The mark is the session's, so it is archived for everyone. It prints \"Archived\n" +
			"<name>.\" With --undo it returns the session to the lists and prints \"Unarchived <name>.\"",
		Example:           "  olivares session archive my-app\n  olivares session archive my-app --undo",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			method, done := http.MethodPost, "Archived"
			if undo {
				method, done = http.MethodDelete, "Unarchived"
			}
			_, b, err := cfg.do(cmd.Context(), method, sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+"/archive", nil, http.StatusOK)
			if err != nil {
				return err
			}
			updated := map[string]any{}
			if err := json.Unmarshal(b, &updated); err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "%s %s.\n", done, sessionLabel(updated))
				return err
			}, updated)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&undo, "undo", false, "unarchive the session")
	return cmd
}

// runIsPinned reads a run read's per-caller pinned flag; absent means
// the server did not say, which is not pinned.
func runIsPinned(run map[string]any) bool {
	pinned, _ := run["pinned"].(bool)
	return pinned
}

// pinnedBefore is the list order of two runs: a pinned run before an unpinned one,
// and two pinned runs by when the caller pinned them, oldest first (the server's
// RFC 3339 UTC stamps compare as text).
func pinnedBefore(a, b map[string]any) bool {
	if runIsPinned(a) != runIsPinned(b) {
		return runIsPinned(a)
	}
	return runIsPinned(a) && str(a, "pinned_at") < str(b, "pinned_at")
}

func newSessionInterruptCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "interrupt <session>",
		Short:       "Cancel the current turn and keep the session running",
		Long: "interrupt stops what the tool is doing now and keeps the session and its conversation.\n" +
			"It prints \"Interrupted the current turn of <name>.\" Use it when a turn goes the wrong\n" +
			"way; then send a new message. If the session's tool cannot interrupt a turn, it says so\n" +
			"and names the stop command instead.",
		Example:           "  olivares session interrupt my-app",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			status, b, err := cfg.do(cmd.Context(), "POST", sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+"/interrupt", nil,
				http.StatusOK, http.StatusConflict, http.StatusGatewayTimeout)
			if err != nil {
				return err
			}
			var refusal apiErrorEnvelope
			if (status == http.StatusConflict || status == http.StatusGatewayTimeout) && json.Unmarshal(b, &refusal) == nil {
				name := shellWord(sessionLabel(run))
				switch msg := strings.TrimRight(termSafe(refusal.Error.Message), ". "); {
				case strings.Contains(msg, "no turn interruption"):
					// The engine decides which runs interrupt (a relayed run does not); the
					// sentence names the session, never a tool that may be able to.
					return sentence(exitcode.Conflict, "Session %s cannot interrupt a turn. Stop it instead: olivares session stop %s",
						sessionLabel(run), name)
				case status == http.StatusGatewayTimeout && msg != "":
					// No answer in time: the turn may still be running, so the outcome is unknown.
					return sentence(exitcode.Indeterminate, "%s. See it: olivares session follow %s; to end it: olivares session stop %s",
						msg, name, name)
				case strings.HasPrefix(msg, "Claude Code refused the interrupt"):
					return sentence(exitcode.Conflict, "%s. The turn goes on; to end it: olivares session stop %s", msg, name)
				case strings.Contains(msg, "no active provider turn"):
					// Nothing is running: there is nothing to interrupt, which is not a failure.
					return renderOut(cmd, func(w io.Writer) error {
						_, err := fmt.Fprintf(w, "No turn is running in %s; nothing to interrupt.\n", sessionLabel(run))
						return err
					}, map[string]any{"interrupted": false, "session": sessionLabel(run)})
				case msg != "":
					// Any other refusal the engine explains (the session ended first, …).
					return sentence(exitcode.Conflict, "%s.", msg)
				}
			}
			if status != http.StatusOK {
				return httpErr(status, b)
			}
			return renderOut(cmd, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "Interrupted the current turn of %s.\n", sessionLabel(run))
				return err
			}, json.RawMessage(b))
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

func newSessionRemoveCmd() *cobra.Command {
	var cfg agentClientConfig
	var discardWorktree bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <session>",
		Aliases:     []string{"delete", "remove"},
		Short:       "Remove a stopped session",
		Long: "rm releases a session that stopped, failed or never started (its launch was rejected or\n" +
			"expired) and deletes its record. A folder you gave the session is kept; a folder the\n" +
			"engine created for it is removed.\n\n" +
			"A session started with --worktree has a git worktree and a branch. rm removes them when\n" +
			"the branch is merged and the worktree has no uncommitted files, and otherwise refuses and\n" +
			"says what would be lost. Add --discard-worktree to remove them anyway.",
		Example:           "  olivares session rm my-app\n  olivares session rm feature --discard-worktree",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			run, err := cfg.findSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			name, ref := sessionLabel(run), url.PathEscape(str(run, "run_ref"))
			switch str(run, "state") {
			case "stopped", "failed", "declined", "expired":
				// A body only when the person confirmed: the call is otherwise what it always was.
				var confirm any
				if discardWorktree {
					confirm = map[string]any{"discard_worktree": true}
				}
				if _, _, err := cfg.do(cmd.Context(), "POST", sessionRunsPath+"/"+ref+"/cleanup", confirm, http.StatusOK); err != nil {
					// A refusal about the session's worktree says which flag confirms it.
					var refusal *apiRefusal
					if !discardWorktree && str(run, "worktree_branch") != "" && errors.As(err, &refusal) &&
						refusal.status == http.StatusConflict && strings.Contains(refusal.text, "worktree") {
						return sentence(exitcode.Conflict, "%s. Add --discard-worktree to go on anyway.", strings.TrimRight(refusal.text, ". "))
					}
					return err
				}
			case "cleaned":
			default:
				return sentence(exitcode.Conflict, "Session %s is %s. Stop it first: olivares session stop %s",
					name, str(run, "state"), shellWord(name))
			}
			_, b, err := cfg.do(cmd.Context(), "DELETE", sessionRunsPath+"/"+ref, nil, http.StatusOK)
			if err != nil {
				return err
			}
			// A home of its own the deletion left on disk is said, with why (an engine before
			// this version answers no such field).
			var deleted struct {
				HomeLeft *struct {
					Path   string `json:"path"`
					Reason string `json:"reason"`
				} `json:"home_left"`
			}
			_ = json.Unmarshal(b, &deleted)
			out := map[string]any{"run_ref": str(run, "run_ref"), "deleted": true}
			if deleted.HomeLeft != nil {
				leftOut := map[string]any{"reason": deleted.HomeLeft.Reason}
				if deleted.HomeLeft.Path != "" {
					leftOut["path"] = deleted.HomeLeft.Path
				}
				out["home_left"] = leftOut
			}
			return renderOut(cmd, func(w io.Writer) error {
				if _, err := fmt.Fprintf(w, "Removed %s.\n", name); err != nil || deleted.HomeLeft == nil {
					return err
				}
				if deleted.HomeLeft.Path != "" {
					_, err := fmt.Fprintf(w, "Its tool's own home was left on disk at %s: %s.\n", deleted.HomeLeft.Path, deleted.HomeLeft.Reason)
					return err
				}
				_, err := fmt.Fprintf(w, "Its tool's own home was left on disk: %s.\n", deleted.HomeLeft.Reason)
				return err
			}, out)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&discardWorktree, "discard-worktree", false, "also remove the session's git worktree and branch when its work is not merged or has uncommitted files")
	return cmd
}

func newSessionEventsCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "events <session>",
		Short:       "Show a session's lifecycle record (start, stop, failures)",
		Long: "events prints the engine's record of the session as JSON: when it was launched, stopped\n" +
			"and resumed, and why it failed if it did. It does not show the conversation (use\n" +
			"olivares session follow). Use it to find out why a session stopped.\n\n" +
			"Inside a session, self or current names the session in OLIVARES_WORK_SESSION_ID.",
		Example:           "  olivares session events my-app",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			run, err := cfg.findSessionTarget(cmd.Context(), args)
			if err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), "GET", sessionRunsPath+"/"+url.PathEscape(str(run, "run_ref"))+"/events", nil)
			if err != nil {
				return err
			}
			return printRaw(cmd, b)
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

// --- lookup and formatting -----------------------------------------------------

// findSessionTarget adds child-session aliases only to show, events and peers.
// The child carries a canonical session ID, not necessarily a run reference;
// resolve it exactly, without the name/prefix fallbacks used for explicit targets.
func (c *agentClientConfig) findSessionTarget(ctx context.Context, args []string) (map[string]any, error) {
	arg := strings.TrimSpace(args[0])
	self := arg == "self" || arg == "current"
	sid := strings.TrimSpace(os.Getenv("OLIVARES_WORK_SESSION_ID"))
	if self && sid == "" {
		return nil, sentence(exitcode.Usage, "Self or current requires OLIVARES_WORK_SESSION_ID inside a session.")
	}
	if !self && (runRefPattern.MatchString(arg) || strings.HasPrefix(arg, "osn_")) {
		for _, peer := range args[1:] {
			if (peer == "self" || peer == "current") && arg != sid {
				return nil, sentence(exitcode.Usage, "Self or current cannot be combined with a different session id.")
			}
		}
	}
	if err := c.resolve(); err != nil {
		return nil, err
	}
	if !self {
		return c.findSession(ctx, arg)
	}
	if runRefPattern.MatchString(sid) {
		return c.findSession(ctx, sid)
	}
	return c.findSessionBySID(ctx, sid)
}

// findSessionBySID scans the session pages for the run whose canonical session ID
// is sid; the API has no lookup by it.
func (c *agentClientConfig) findSessionBySID(ctx context.Context, sid string) (map[string]any, error) {
	cursor := ""
	for {
		query := url.Values{"pagination": {"cursor"}, "limit": {fmt.Sprint(sessionListLimit)}, "cursor": {cursor}}
		_, b, err := c.do(ctx, "GET", sessionRunsPath+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			Items   []map[string]any `json:"items"`
			Cursor  string           `json:"cursor"`
			HasMore bool             `json:"has_more"`
		}
		if err := json.Unmarshal(b, &page); err != nil {
			return nil, err
		}
		for _, run := range page.Items {
			if str(run, "canonical_sid") == sid {
				return run, nil
			}
		}
		if !page.HasMore {
			return nil, sentence(exitcode.NotFound, "The current session was not found on this engine.")
		}
		if page.Cursor == "" || page.Cursor == cursor {
			return nil, sentence(exitcode.Server, "The engine did not provide the next session page.")
		}
		cursor = page.Cursor
	}
}

// observedRow shapes a live row (GET /live) as a session row of the list: the name is
// the folder it works in, else its id, and its id is the live:<live_ref> address that
// pin and unpin take. Fields the live row lacks stay absent.
func observedRow(live map[string]any) map[string]any {
	name := str(live, "project")
	if name == "" {
		name = str(live, "session_ref")
	}
	row := map[string]any{
		"id": observedAddressPrefix + str(live, "live_ref"), "live_ref": str(live, "live_ref"),
		"name": name, "state": str(live, "cc_state"), "provider_driver": str(live, "engine"),
		"workspace_path": str(live, "project"), "created_at": str(live, "first_event_at"),
		"observed": true,
	}
	if pinned, ok := live["pinned"].(bool); ok {
		row["pinned"] = pinned
		row["pinned_at"] = str(live, "pinned_at")
	}
	return row
}

// getObserved reads one observed session by its live_ref, shaped as observedRow.
func (c *agentClientConfig) getObserved(ctx context.Context, liveRef string) (map[string]any, error) {
	_, b, err := c.do(ctx, "GET", sessionLivePath+"/by-id/"+url.PathEscape(liveRef), nil)
	if err != nil {
		return nil, err
	}
	live := map[string]any{}
	if err := json.Unmarshal(b, &live); err != nil {
		return nil, err
	}
	return observedRow(live), nil
}

// listObserved reads the sessions Olivares only observes (live rows that belong to no
// run): all of them, or only the ones the caller pinned. A caller who may not read live
// sessions (403) has none to show unless they asked for the list itself.
func (c *agentClientConfig) listObserved(ctx context.Context, onlyPinned bool) ([]map[string]any, error) {
	_, b, err := c.do(ctx, "GET", sessionLivePath+"?"+url.Values{"limit": {fmt.Sprint(sessionListLimit)}}.Encode(), nil)
	if err != nil {
		var refusal *apiRefusal
		if onlyPinned && errors.As(err, &refusal) && refusal.status == http.StatusForbidden {
			return nil, nil
		}
		return nil, err
	}
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(b, &page); err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(page.Items))
	for _, live := range page.Items {
		if str(live, "run_ref") != "" {
			continue // a run's own row: the run is listed
		}
		if row := observedRow(live); !onlyPinned || runIsPinned(row) {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

// listRuns reads the newest runs (the API sorts by creation, newest first). The
// engine applies filter (state, provider_profile_ref) before it pages.
func (c *agentClientConfig) listRuns(ctx context.Context, filter url.Values) ([]map[string]any, error) {
	query := url.Values{"limit": {fmt.Sprint(sessionListLimit)}}
	for k, v := range filter {
		query[k] = v
	}
	_, b, err := c.do(ctx, "GET", sessionRunsPath+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(b, &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// findSession resolves a session by id or by name. A name two sessions hold is
// refused, never resolved to the newer one; the engine keeps a name unique among one
// person's sessions that are not cleaned, so only somebody who lists several people's
// sessions meets one twice, and names the session by its id.
func (c *agentClientConfig) findSession(ctx context.Context, arg string) (map[string]any, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return nil, sentence(exitcode.Usage, "Name the session. List them: olivares session ls")
	}
	if runRefPattern.MatchString(arg) {
		_, b, err := c.do(ctx, "GET", sessionRunsPath+"/"+url.PathEscape(arg), nil)
		if err != nil {
			return nil, err
		}
		run := map[string]any{}
		return run, json.Unmarshal(b, &run)
	}
	runs, err := c.listRuns(ctx, nil)
	if err != nil {
		return nil, err
	}
	matches := make([]map[string]any, 0, 1)
	for _, r := range runs {
		if str(r, "name") == arg {
			matches = append(matches, r)
		}
	}
	if len(matches) == 0 {
		matches = sessionsMatching(runs, arg)
	}
	if len(matches) == 0 {
		return nil, sentence(exitcode.NotFound, "No session is named %q. List them: olivares session ls", arg)
	}
	for _, r := range matches[1:] {
		if str(r, "name") != str(matches[0], "name") {
			return nil, sentence(exitcode.Usage, "%d sessions match %q. Name one by its id: olivares session ls", len(matches), arg)
		}
	}
	// A name two sessions hold is refused, never resolved to the newer one: the
	// person named a session and the engine cannot say which. A cleaned session
	// holds nothing, so when one holder is left, the name picks it.
	live := make([]map[string]any, 0, len(matches))
	for _, r := range matches {
		if str(r, "state") != "cleaned" {
			live = append(live, r)
		}
	}
	if len(live) > 1 {
		return nil, sentence(exitcode.Usage, "%d sessions match %q. Name one by its id: olivares session ls", len(live), arg)
	}
	if len(live) == 1 {
		return live[0], nil
	}
	sort.SliceStable(matches, func(i, j int) bool { return str(matches[i], "created_at") > str(matches[j], "created_at") })
	return matches[0], nil
}

// sessionsMatching is what a person types for a session whose name is long:
// the start of its name, with the "…" a narrow `session ls` cell ends with ignored,
// or the id `session ls` shows (the end of its reference, 4 characters or more).
func sessionsMatching(runs []map[string]any, arg string) []map[string]any {
	prefix := strings.TrimSpace(strings.TrimSuffix(arg, "…"))
	tail := strings.ToLower(strings.TrimPrefix(prefix, "…"))
	var out []map[string]any
	for _, r := range runs {
		byName := prefix != "" && strings.HasPrefix(str(r, "name"), prefix)
		byID := len(tail) >= 4 && strings.HasSuffix(strings.ToLower(str(r, "run_ref")), tail)
		if byName || byID {
			out = append(out, r)
		}
	}
	return out
}

// sessionShortID is the id `session ls` shows: the short tail of the reference
// (refTail), which names the session wherever a name does.
func sessionShortID(run map[string]any) string {
	if observed, ok := run["observed"].(bool); ok && observed {
		return str(run, "id") // the address pin and unpin take, whole
	}
	return strings.TrimPrefix(refTail(str(run, "run_ref")), "…")
}

// sessionDisplay is how a list names a session: its name, else the title the engine cut
// from its first message, else its id. A title is shown only, never typed: it is not an
// address, so the sentences that tell a person what to type keep using sessionLabel.
func sessionDisplay(run map[string]any) string {
	if strings.TrimSpace(str(run, "name")) == "" {
		if title := strings.TrimSpace(str(run, "title")); title != "" {
			return termSafe(title)
		}
	}
	return sessionLabel(run)
}

// sessionLabel is how a session is named on screen: its name, else its id.
func sessionLabel(run map[string]any) string {
	if n := strings.TrimSpace(str(run, "name")); n != "" {
		return termSafe(n)
	}
	return termSafe(str(run, "run_ref"))
}

var (
	refTailPrefix = regexp.MustCompile(`(?i)^(ppf|osn|xenv|wsp|run|sess)[_-]`)
	refTailUUID   = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-([0-9a-f]{12})$`)
)

// refTail is the console's short form of a reference beside a name (refTail in
// web/src/features/shared/entity-names.ts): the type prefix goes, and a uuid keeps its
// last group, the random one (a uuid v7 starts with the time it was made, so two
// sessions started together share the head). A reference that is readable without its
// prefix stays whole.
func refTail(reference string) string {
	id := reference
	if i := strings.IndexByte(id, ':'); i >= 0 {
		id = id[i+1:]
	}
	id = refTailPrefix.ReplaceAllString(id, "")
	if m := refTailUUID.FindStringSubmatch(id); m != nil {
		return "…" + m[1]
	}
	return id
}

// engineSupplied reports whether the engine supplies the run's credential (a key from Providers,
// a workload identity or an adapter) rather than the tool's own sign-in. It reads only the run:
// the profile can be rebound after launch, and the run's readers may not read profiles.
func engineSupplied(run map[string]any) bool {
	return str(run, "provider_auth_source") == sessions.AuthSourceManagedInjection
}

func sessionDriver(run map[string]any) string {
	if d := str(run, "provider_driver"); d != "" {
		return termSafe(d)
	}
	return "claude"
}

// shellWord quotes a session name for a command line the user may copy.
func shellWord(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`*?[]{}()<>|&;#~!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// homeShort writes a path under this account's home as ~/…, as a shell does.
func homeShort(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || p == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// sinceText is a timestamp as "5m ago", "3h ago" or "12d ago": one form for every age.
func sinceText(stamp string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return stamp
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// sentence is a message a person reads: a full sentence with its next command, in the
// CLI's own copy. It is not an error value for code
// to wrap, which is why it does not follow Go's lower-case error-string convention.
func sentence(code int, format string, args ...any) error {
	return exitcode.New(code, fmt.Errorf(format, args...))
}

// outputIsJSON reports whether -o json was selected.
func outputIsJSON(cmd *cobra.Command) bool {
	format, err := selectedOutput(cmd)
	return err == nil && format == "json"
}

// startQueueSentence says where a session that waits for its turn to start stands among the
// waiting sessions of its own person: the engine starts one tool at a time in a tool home and
// only so many at once on the server (OLIVARES_SESSION_STARTS_AT_ONCE), and counts nobody
// else's. Empty for a session that is not waiting.
func startQueueSentence(run map[string]any) string {
	q, ok := run["start_queue"].(map[string]any)
	if !ok {
		return ""
	}
	pos, _ := q["position"].(float64)
	why := "the server is busy starting sessions"
	if str(q, "waiting_for") == "tool_home" {
		why = "another of them is starting in the same tool home"
	}
	return fmt.Sprintf("waiting to start, number %d among the waiting sessions of the same person: %s", int(pos), why)
}
