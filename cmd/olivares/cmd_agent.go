// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
	"github.com/olivaresai/olivares/modules/sessions"
)

// cmd_agent.go is the operator CLI for the governed session runtime:
// `olivares agent session {create|ls|get|events|attach|input|interrupt|stop|
// resume|cleanup|delete}`. Every subcommand is a THIN HTTP client (Bearer token +
// tenant header) against /v1/m/sessions/runs* — ALL lifecycle/runtime logic lives
// server-side in modules/sessions; the CLI never spawns a process itself.

// agentClientConfig is the shared server/credential flag set.
//
// It resolves and connects through the SAME two functions as the rest of the CLI
// — resolveCLIConfig and cliTransport — so `olivares auth login` applies to every
// agent command, --ca-cert and --pin-sha256 exist here, and --insecure prints the
// warning clitransport.go emits. Every session and workspace verb goes through it.
type agentClientConfig struct {
	command         *cobra.Command
	credentialFlags authClientFlags
	server          string
	token           string
	tenant          string
	caCert          string
	pins            []string
	insecure        bool
	timeout         time.Duration
	// flags is captured at declaration time so resolve() can tell an explicitly
	// passed empty value from an omitted one, which is what gives the active
	// client context its correct precedence.
	flags *pflag.FlagSet
	// resolved is the outcome of resolve(), reused by every request.
	resolved cliResolvedConfig
}

func (c *agentClientConfig) addFlags(cmd *cobra.Command) {
	c.command = cmd
	cmd.Flags().StringVar(&c.credentialFlags.tokenFile, "token-file", "", "read the API bearer token from a file, or - for stdin")
	cmd.Flags().StringVar(&c.server, "server", "", "the engine's address, https://<host>:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in)")
	cmd.Flags().StringVar(&c.token, "token", "", "API bearer token (default $OLIVARES_TOKEN or the active client context)")
	cmd.Flags().StringVar(&c.tenant, "tenant", "", "tenant id (default $OLIVARES_TENANT or the active client context)")
	cmd.Flags().StringVar(&c.caCert, "ca-cert", "", "PEM CA bundle used to verify the engine (default: the active client context)")
	cmd.Flags().StringArrayVar(&c.pins, "pin-sha256", nil, "pinned leaf SPKI SHA-256, base64 or hex (repeatable); the engine prints it as pin_sha256 on the line reporting its certificate; default: the active client context")
	cmd.Flags().BoolVar(&c.insecure, "insecure", false, "skip TLS certificate verification (self-signed development engines only)")
	cmd.Flags().DurationVar(&c.timeout, "timeout", 30*time.Second, "request timeout")
	hideConnectionFlags(cmd.Flags())
	c.flags = cmd.Flags()
}

func (c *agentClientConfig) changed(name string) bool {
	return c.flags != nil && c.flags.Changed(name)
}

func (c *agentClientConfig) resolve() error {
	if err := c.load(); err != nil {
		return err
	}
	switch {
	case c.server == "":
		return missingCLIValueError("server", "--server", "OLIVARES_SERVER_URL", c.resolved)
	case c.token == "":
		return missingCLIValueError("token", "--token", "OLIVARES_TOKEN", c.resolved)
	case c.tenant == "":
		return missingCLIValueError("tenant", "--tenant", "OLIVARES_TENANT", c.resolved)
	}
	return nil
}

// load resolves the flags, the environment and the active client context
// without requiring any value; resolve is load plus that requirement.
func (c *agentClientConfig) load() error {
	token, tokenExplicit := c.token, c.changed("token") || c.token != ""
	if c.command != nil {
		c.credentialFlags.token = c.token
		value, explicit, err := c.credentialFlags.resolveToken(c.command)
		if err != nil {
			return err
		}
		token, tokenExplicit = value, explicit || tokenExplicit
	}
	resolved, err := resolveCLIConfig(cliResolutionOptions{
		Server: c.server, Token: token, Tenant: c.tenant,
		CACert: c.caCert, PinSHA256: append([]string(nil), c.pins...),
		ServerExplicit: c.changed("server") || c.server != "",
		TokenExplicit:  tokenExplicit,
		TenantExplicit: c.changed("tenant") || c.tenant != "",
		CACertExplicit: c.changed("ca-cert") || c.caCert != "",
		PinsExplicit:   c.changed("pin-sha256") || len(c.pins) > 0,
	})
	if err != nil {
		return err
	}
	// Keep the plain fields in step for the code that reads them directly.
	c.resolved, c.server, c.token, c.tenant = resolved, resolved.Server, resolved.Token, resolved.Tenant
	return nil
}

// transport returns the hardened client for this config. Stderr is left nil so
// cliTransport writes its --insecure warning to os.Stderr — the warning is the
// point, and it was missing entirely from this path.
func (c *agentClientConfig) transport(timeout time.Duration) (*http.Client, error) {
	client, _, err := cliTransport(cliTransportOptions{
		Resolved: c.resolved, Insecure: c.insecure, Timeout: timeout,
	})
	return client, err
}

// streamTransport is transport for a long-lived stream: no overall deadline, so
// the caller's context (Ctrl-C) is what ends it. Asking for Timeout: 0 would NOT
// do that — cliTransport reads zero as "unspecified" and substitutes its default.
func (c *agentClientConfig) streamTransport() (*http.Client, error) {
	client, _, err := cliTransport(cliTransportOptions{
		Resolved: c.resolved, Insecure: c.insecure, Unbounded: true,
	})
	return client, err
}

func (c *agentClientConfig) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.server+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Olivares-Tenant", c.tenant)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// do performs one buffered JSON request. Every call names the accepted statuses;
// without an explicit list, only HTTP 200 is accepted.
func (c *agentClientConfig) do(ctx context.Context, method, path string, body any, accepted ...int) (int, []byte, error) {
	return c.doWithHeader(ctx, method, path, body, nil, accepted...)
}

// doWithHeader is do with extra request headers, such as a write's If-Match.
func (c *agentClientConfig) doWithHeader(ctx context.Context, method, path string, body any, header http.Header, accepted ...int) (int, []byte, error) {
	req, err := c.newRequest(ctx, method, path, body)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	client, err := c.transport(c.timeout)
	if err != nil {
		return 0, nil, err
	}
	resp, err := cliDo(client, req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := readCLIHTTPResponse(resp, req, 8<<20, cliStatusAccepted(resp.StatusCode, accepted...), httpErr)
	return resp.StatusCode, b, err
}

func newAgentCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "agent",
		Short:       "Expert settings behind sessions: profiles, registered folders, managed settings",
		Long: "agent is the operator surface for official provider sessions under governance: the\n" +
			"sessions themselves, the workspaces a session may read and write, and the\n" +
			"managed-settings.json that binds a launched Claude Code session to the PEP hook.\n\n" +
			"session and workspace act on a running engine and need --server (or\n" +
			"OLIVARES_SERVER_URL) plus a token; managed-settings renders a file locally, and tool\n" +
			"installs and inventories official provider CLIs from signed releases on this host\n" +
			"without any server. Available session verbs depend on the driver and engine;\n" +
			"this CLI does not claim that every provider supports every operation.",
		Example: "  olivares agent workspace ls -o json\n" +
			"  sudo olivares agent managed-settings --out /etc/claude-code/managed-settings.json\n" +
			"  olivares agent tool install --driver claude --version latest --yes",
	}
	cmd.AddCommand(newAgentSessionCmd())
	cmd.AddCommand(newAgentProfileCmd())
	cmd.AddCommand(newAgentDeployCmd())
	cmd.AddCommand(newAgentWorkspaceCmd())
	cmd.AddCommand(newAgentManagedSettingsCmd())
	cmd.AddCommand(newAgentToolCmd())
	return cmd
}

func newAgentSessionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "session",
		// `olivares session` is the path a person takes (cmd_session.go). This spelling
		// keeps working for scripts and is out of the help.
		Hidden: true,
		Short:  "Manage the lifecycle of governed provider sessions",
		Long: "session covers a governed official-provider run end to end: create and stop it,\n" +
			"attach to its live output, send input, interrupt an active turn, read its lifecycle\n" +
			"ledger, and release its record once the work is done.\n\n" +
			"interrupt cancels the active provider turn and leaves the owned process running.\n" +
			"stop ends the session. interrupt does not stop, resume, or clean up a session.\n\n" +
			"Every verb here is an engine call, so a session outlives the terminal that\n" +
			"launched it and stays inspectable from any authenticated CLI. Which input form and\n" +
			"which interrupt a run accepts is decided by its driver; this CLI does not convert\n" +
			"payloads or claim that every provider supports every verb.",
		Example: "  olivares agent session ls\n" +
			"  olivares agent session create --name \"feature-work\" --workspace ws-123 --provider-profile prof-123\n" +
			"  olivares agent session attach run-123 --from 42\n" +
			"  olivares agent session interrupt run-123",
	}
	cmd.AddCommand(
		newAgentSessionCreateCmd(),
		newAgentSessionListCmd(),
		newAgentSessionGetCmd(),
		newAgentSessionEventsCmd(),
		newAgentSessionAttachCmd(),
		newAgentSessionInputCmd(),
		newAgentSessionInterruptCmd(),
		newAgentSessionStopCmd(),
		newAgentSessionResumeCmd(),
		newAgentSessionCleanupCmd(),
		newAgentSessionDeleteCmd(),
	)
	return cmd
}

func newAgentSessionCreateCmd() *cobra.Command {
	var (
		cfg                                                 agentClientConfig
		name, transport, permMode, effort, model, workspace string
		isolation                                           string
		providerProfile                                     string
		envAllow                                            []string
		credentials                                         []string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "create",
		Short:       "Launch a governed Claude Code session",
		Long: "create launches a Claude Code session through the Olivares sessions API, applying the\n" +
			"selected transport, permission mode, workspace, isolation, model, effort, environment\n" +
			"allowlist and, when given, provider profile. Without --provider-profile the engine\n" +
			"launches under the profile it resolves for Claude Code (its own login, or a key or\n" +
			"local model from Providers), when the caller may write provider profiles; otherwise\n" +
			"the launch is refused and asks for a profile.",
		Example: `  # Create a governed session with stream-json transport under a selected profile
  olivares agent session create --name "feature-work" --workspace ws-123 --provider-profile prof-123

  # Create with full bypass for trusted automation
  olivares agent session create --name "ci-run" --permission-mode bypassPermissions --effort max --provider-profile prof-123`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The same bound `session start` states, for the same reason: a start it
			// would refuse makes no call at all.
			if len(credentials) > sessions.CredentialMaxNames {
				return sentence(exitcode.Usage, "A session may use at most %d managed credentials. Name fewer: --credential <name>.",
					sessions.CredentialMaxNames)
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			body := map[string]any{
				"name": name, "transport": transport, "permission_mode": permMode,
				"effort": effort, "model": model, "workspace_ref": workspace, "isolation": isolation,
				"env_allow": envAllow,
			}
			// Sent only when named, as the session CLI sends it.
			if len(credentials) > 0 {
				body["credentials"] = credentials
			}
			// Only an explicit flag becomes provider_profile_ref. Without it the engine
			// resolves the profile, or refuses a caller who may not write profiles.
			if cmd.Flags().Changed("provider-profile") {
				body["provider_profile_ref"] = providerProfile
			}
			status, b, err := cfg.do(cmd.Context(), "POST", "/v1/m/sessions/runs", body, http.StatusCreated, http.StatusAccepted)
			if err != nil {
				return err
			}
			if status == http.StatusAccepted {
				var run map[string]any
				if json.Unmarshal(b, &run) != nil || str(run, "state") != sessionWaitingApproval || str(run, "approval_ref") == "" {
					return guardCLIRefusalError(httpErr(status, b), status, []string{cfg.token})
				}
				return renderOut(cmd, func(out io.Writer) error {
					renderTo(out).Fields([]termrender.Field{{Key: "approval", Value: termSafe(str(run, "approval_ref"))}})
					return printSessionWaitsForApproval(out, run, cfg.approvalsPage(), false)
				}, json.RawMessage(b))
			}
			return printRun(cmd, status, b, http.StatusCreated)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&name, "name", "", "display name for the session")
	cmd.Flags().StringVar(&transport, "transport", "stream-json", "transport: stream-json (governed) | remote-control (lifecycle-only)")
	cmd.Flags().StringVar(&permMode, "permission-mode", "default", "default|acceptEdits|plan|auto|dontAsk|bypassPermissions")
	cmd.Flags().StringVar(&effort, "effort", "", "low|medium|high|xhigh|max")
	cmd.Flags().StringVar(&model, "model", "", "model alias (opus) or id (claude-opus-4-8)")
	cmd.Flags().StringVar(&workspace, "workspace", "", "workspace reference (the session's working directory)")
	cmd.Flags().StringVar(&providerProfile, "provider-profile", "",
		"provider profile reference to launch under (default: the profile the engine resolves for Claude Code, for a caller who may write profiles)")
	// The accepted values and the WIRED values are not the same set. A node runs
	// container only when it has podman or Docker, and sandbox never; the engine
	// refuses what it cannot run deny-closed rather than run unisolated while the row
	// claims otherwise (modules/sessions). The flag still accepts them, because the API
	// and the row model do; the help says which one launches.
	cmd.Flags().StringVar(&isolation, "isolation", "native",
		"native (a governed host process) | container (podman or Docker on this server) | sandbox: "+
			"a value the node cannot run is refused before launch with HTTP 422")
	cmd.Flags().StringSliceVar(&envAllow, "env-allow", nil, "host env var NAMES to forward to the session (allowlist; nothing else is inherited)")
	cmd.Flags().StringArrayVar(&credentials, "credential", nil, fmt.Sprintf("managed credential the session may use, by name, sealed for the tenant (Olivares AI Business; repeatable, at most %d)", sessions.CredentialMaxNames))
	addDeprecatedJSONFlag(cmd)
	_ = cmd.RegisterFlagCompletionFunc("transport", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{"stream-json", "remote-control"}, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("permission-mode", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{"default", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"}, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("effort", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{"low", "medium", "high", "xhigh", "max"}, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("isolation", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		// Descriptions, not a bare list: the shell shows them, so the completion
		// does not present three equally-valid-looking choices when one is never available.
		return []string{
			"native\truns as a governed host child",
			"container\truns in podman or Docker on this server; refused where there is none",
			"sandbox\tnot available: the launcher refuses it",
		}, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func newAgentSessionListCmd() *cobra.Command {
	var (
		cfg   agentClientConfig
		state string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List operated sessions",
		Long:        "ls lists the governed Claude Code sessions visible to the configured tenant, optionally filtered by lifecycle state.",
		Example: `  # List all sessions
  olivares agent session ls

  # List only running sessions as JSON
  olivares agent session ls --state running -o json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			path := "/v1/m/sessions/runs"
			if state != "" {
				path += "?state=" + state
			}
			_, b, err := cfg.do(cmd.Context(), "GET", path, nil, http.StatusOK)
			if err != nil {
				return err
			}
			var resp struct {
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(b, &resp); err != nil {
				return err
			}
			table := termrender.Table{
				Header: []string{"run-ref", "state", "transport", "name"},
				Empty:  "no sessions",
			}
			for _, it := range resp.Items {
				state := str(it, "state")
				table.Rows = append(table.Rows, []string{str(it, "run_ref"), state, str(it, "transport"), str(it, "name")})
				table.Roles = append(table.Roles, []termrender.Role{termrender.RoleNone, sessionStateRole(state)})
			}
			return renderTableOut(cmd, table, json.RawMessage(b))
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&state, "state", "", "filter by state (pending|running|idle|stopped|failed|cleaned)")
	addDeprecatedJSONFlag(cmd)
	_ = cmd.RegisterFlagCompletionFunc("state", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{"pending", "running", "idle", "stopped", "failed", "cleaned"}, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func newAgentSessionGetCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations:       map[string]string{"changes_data": "read"},
		Use:               "get <run-ref>",
		Short:             "Show one session",
		Long:              "get retrieves the complete governed-session record for one run reference and prints it as JSON.",
		Example:           "  olivares agent session get run-123",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), "GET", "/v1/m/sessions/runs/"+args[0], nil, http.StatusOK)
			if err != nil {
				return err
			}
			return printRaw(cmd, b)
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

func newAgentSessionEventsCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations:       map[string]string{"changes_data": "read"},
		Use:               "events <run-ref>",
		Short:             "Show a session's lifecycle ledger",
		Long:              "events retrieves the ordered lifecycle ledger for one governed session and prints the JSON response.",
		Example:           "  olivares agent session events run-123",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), "GET", "/v1/m/sessions/runs/"+args[0]+"/events", nil, http.StatusOK)
			if err != nil {
				return err
			}
			return printRaw(cmd, b)
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

func newAgentSessionAttachCmd() *cobra.Command {
	var (
		cfg  agentClientConfig
		from int64
	)
	cmd := &cobra.Command{
		Annotations:       map[string]string{"changes_data": "read"},
		Use:               "attach <run-ref>",
		Short:             "Stream a live session's I/O (server-sent events) to stdout",
		Long:              "attach opens the server-sent-events stream for a live governed session and writes session output to stdout until the stream ends or is canceled.",
		Example:           "  olivares agent session attach run-123 --from 42",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			return cfg.streamAttach(cmd, args[0], from)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().Int64Var(&from, "from", 0, "replay from this output sequence number")
	return cmd
}

// streamAttach prints each output line of the attach stream. It uses no client
// timeout (a live attach is long-lived); Ctrl-C (context cancel) ends it.
func (c *agentClientConfig) streamAttach(cmd *cobra.Command, ref string, from int64) error {
	return c.readAttach(cmd.Context(), ref, from, func(event, data string) bool {
		switch event {
		case "output":
			var f struct {
				Line string `json:"line"`
			}
			if json.Unmarshal([]byte(data), &f) == nil {
				fmt.Fprintln(cmd.OutOrStdout(), f.Line)
			}
		case "lag", "notice":
			fmt.Fprintln(cmd.ErrOrStderr(), "[attach] "+event+": "+data)
		case "end":
			return false
		}
		return true
	})
}

func newAgentSessionInputCmd() *cobra.Command {
	var (
		cfg            agentClientConfig
		line           string
		text           string
		workLeaseFence int64
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "input <run-ref>",
		Short:       "Send one line or driver text to a live session",
		Long: "input sends exactly one payload to a live governed session.\n\n" +
			"With neither --text nor --line, one NDJSON line is read from stdin (legacy).\n" +
			"--line sends a raw NDJSON line for stream-json stdin; an explicit empty value or\n" +
			"'-' still reads stdin, and trailing newlines are trimmed.\n" +
			"--text sends driver text as the session's turn input. '-' reads stdin; any other\n" +
			"value is included unchanged in the HTTP request, including multiline UTF-8 and a\n" +
			"trailing newline. Empty or whitespace-only text is refused locally. --text and\n" +
			"--line cannot be combined, including when either flag is explicitly empty.\n\n" +
			"--work-lease-fence, when set, must be a positive integer and is sent as\n" +
			"work_lease_fence. The engine decides whether the session accepts line or\n" +
			"text; this command does not infer the provider, convert one form into the other,\n" +
			"or retry after refusal.",
		Example: `  printf '%s\n' '{"type":"user","message":{"role":"user","content":"continue"}}' | olivares agent session input run-123
  olivares agent session input run-123 --line '{"type":"user","message":{"role":"user","content":"continue"}}'
  olivares agent session input run-123 --text 'review the remaining tests'
  cat prompt.txt | olivares agent session input run-123 --text -
  olivares agent session input run-123 --text 'continue' --work-lease-fence 7`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			textSet := cmd.Flags().Changed("text")
			lineSet := cmd.Flags().Changed("line")
			if textSet && lineSet {
				return sessionCLIUsage("--text and --line are mutually exclusive")
			}
			fence, err := optionalPositiveWorkLeaseFence(cmd, workLeaseFence)
			if err != nil {
				return err
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			body := make(map[string]any, 2)
			if textSet {
				payload, err := sessionTextPayload(cmd, text)
				if err != nil {
					return err
				}
				body["text"] = payload
			} else {
				payload, err := sessionLinePayload(cmd, line)
				if err != nil {
					return err
				}
				body["line"] = payload
			}
			if fence != nil {
				// int64 in the map so encoding/json writes a JSON integer, including
				// values above 2^53; a float64 would silently change the fence.
				body["work_lease_fence"] = *fence
			}
			status, b, err := cfg.do(cmd.Context(), "POST",
				"/v1/m/sessions/runs/"+agentExecPathID(args[0])+"/input", body, http.StatusAccepted)
			if err != nil {
				return err
			}
			if status != http.StatusAccepted {
				return httpErr(status, b)
			}
			return nil
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&line, "line", "", "raw NDJSON line (empty or '-' reads stdin; mutually exclusive with --text)")
	cmd.Flags().StringVar(&text, "text", "", "driver text (use '-' to read stdin; mutually exclusive with --line)")
	cmd.Flags().Int64Var(&workLeaseFence, "work-lease-fence", 0, "positive work-lease fence; omitted from the request when unset")
	return cmd
}

func newAgentSessionInterruptCmd() *cobra.Command {
	var (
		cfg            agentClientConfig
		workLeaseFence int64
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "interrupt <run-ref>",
		Short:       "Cancel the active provider turn without stopping the session",
		Long: "interrupt cancels the active provider turn of a live governed session and keeps\n" +
			"the owned process running. It is not stop: stop ends the session. interrupt does\n" +
			"not stop, resume, or clean up a session, and it does not retry another lifecycle\n" +
			"endpoint if the engine refuses, reports the operation unsupported, or\n" +
			"conflicts.\n\n" +
			"An omitted --work-lease-fence sends no request body. A supplied fence must be a\n" +
			"positive integer and is sent as work_lease_fence. Support depends on the session's\n" +
			"driver; this command does not claim that every provider implements interrupt.",
		Example: `  olivares agent session interrupt run-123
  olivares agent session interrupt run-123 --work-lease-fence 7`,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			fence, err := optionalPositiveWorkLeaseFence(cmd, workLeaseFence)
			if err != nil {
				return err
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			var body any
			if fence != nil {
				body = map[string]any{"work_lease_fence": *fence}
			}
			status, b, err := cfg.do(cmd.Context(), "POST",
				"/v1/m/sessions/runs/"+agentExecPathID(args[0])+"/interrupt", body, http.StatusOK)
			if err != nil {
				return err
			}
			if status != http.StatusOK {
				return httpErr(status, b)
			}
			return printRaw(cmd, b)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().Int64Var(&workLeaseFence, "work-lease-fence", 0, "positive work-lease fence; omitted from the request when unset")
	return cmd
}

// sessionInputMaxBytes is the local raw intake bound for session input. The
// reader takes at most one extra byte so overflow is refused before any HTTP
// call. Server work-text and JSON-expansion limits remain authoritative.
const sessionInputMaxBytes = 1 << 20

func sessionCLIUsage(msg string) error {
	return exitcode.New(exitcode.Usage, fmt.Errorf("%s", msg))
}

func optionalPositiveWorkLeaseFence(cmd *cobra.Command, value int64) (*int64, error) {
	if !cmd.Flags().Changed("work-lease-fence") {
		return nil, nil
	}
	if value <= 0 {
		return nil, sessionCLIUsage("--work-lease-fence must be a positive integer")
	}
	return &value, nil
}

func checkSessionInputBytes(b []byte) error {
	if len(b) > sessionInputMaxBytes {
		return sessionCLIUsage(fmt.Sprintf("input exceeds %d bytes", sessionInputMaxBytes))
	}
	if !utf8.Valid(b) {
		return sessionCLIUsage("input is not valid UTF-8")
	}
	return nil
}

func readSessionInputBytes(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(sessionInputMaxBytes)+1))
	if err != nil {
		return nil, err
	}
	if err := checkSessionInputBytes(b); err != nil {
		return nil, err
	}
	return b, nil
}

func sessionLinePayload(cmd *cobra.Command, line string) (string, error) {
	if line == "" || line == "-" {
		b, err := readSessionInputBytes(cmd.InOrStdin())
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(b), "\n"), nil
	}
	if err := checkSessionInputBytes([]byte(line)); err != nil {
		return "", err
	}
	return line, nil
}

func sessionTextPayload(cmd *cobra.Command, text string) (string, error) {
	if text == "-" {
		b, err := readSessionInputBytes(cmd.InOrStdin())
		if err != nil {
			return "", err
		}
		text = string(b)
	} else if err := checkSessionInputBytes([]byte(text)); err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" {
		return "", sessionCLIUsage("text input is empty")
	}
	return text, nil
}

func newAgentSessionStopCmd() *cobra.Command {
	return newAgentSessionActionCmd("stop", "Stop a running session", "POST", "/stop", "write")
}
func newAgentSessionResumeCmd() *cobra.Command {
	return newAgentSessionActionCmd("resume", "Resume a stopped session", "POST", "/resume", "write")
}
func newAgentSessionCleanupCmd() *cobra.Command {
	return newAgentSessionActionCmd("cleanup", "Release a stopped session (mark cleaned)", "POST", "/cleanup", "delete")
}

// newAgentSessionActionCmd builds a simple ref-only lifecycle action command.
func newAgentSessionActionCmd(use, short, method, suffix, changesData string) *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations:       map[string]string{"changes_data": changesData},
		Use:               use + " <run-ref>",
		Short:             short,
		Long:              short + " through the governed sessions API and print the updated session record.",
		Example:           "  olivares agent session " + use + " run-123",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), method, "/v1/m/sessions/runs/"+args[0]+suffix, nil, http.StatusOK)
			if err != nil {
				return err
			}
			return printRaw(cmd, b)
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

func newAgentSessionDeleteCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		// Canonical short verb first (`ls`/`rm` across the CLI); the old
		// names stay as aliases so nothing breaks.
		Use:               "rm <run-ref>",
		Aliases:           []string{"delete", "remove"},
		Short:             "Delete a cleaned session's record",
		Long:              "delete removes the persisted record for a governed session that has already reached the cleaned state.",
		Example:           "  olivares agent session delete run-123",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSessions,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			if _, _, err := cfg.do(cmd.Context(), "DELETE", "/v1/m/sessions/runs/"+args[0], nil, http.StatusOK); err != nil {
				return err
			}
			return nil
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

// printRun prints a run DTO response (human summary or raw JSON), mapping a
// non-success status to an error.
//
// The summary names the DIRECTORY the session works in and what it has COST: the
// two questions an operator asks first about a running session.
func printRun(cmd *cobra.Command, status int, b []byte, want int) error {
	if status != want {
		return httpErr(status, b)
	}
	var run map[string]any
	if err := json.Unmarshal(b, &run); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		if _, err := fmt.Fprintf(out, "run %s state=%s transport=%s isolation=%s\n",
			str(run, "run_ref"), str(run, "state"), str(run, "transport"), str(run, "isolation")); err != nil {
			return err
		}
		if dir := str(run, "workspace_path"); dir != "" {
			if ref := str(run, "workspace_ref"); ref != "" {
				if _, err := fmt.Fprintf(out, "workspace %s (%s)\n", dir, ref); err != nil {
					return err
				}
			} else if _, err := fmt.Fprintf(out, "workspace %s (this session's own directory)\n", dir); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintln(out, runCostLine(run))
		return err
	}, json.RawMessage(b))
}

// runCostLine is what a session has cost so far, or the honest absence of it.
//
// ⛔ UNKNOWN IS NOT ZERO, and the sentence says which one it is. A driver that
// reports no usage leaves the fields absent, and printing "cost 0.0000 USD" for
// that case would claim a turn was free. A session that has not taken a turn yet
// is a third thing and reads as such.
func runCostLine(run map[string]any) string {
	in, hasIn := intField(run, "input_tokens")
	out, hasOut := intField(run, "output_tokens")
	cost, hasCost := intField(run, "cost_micro_usd")
	if !hasIn && !hasOut && !hasCost {
		return "cost unknown (this session's driver has reported no usage)"
	}
	line := fmt.Sprintf("cost not reported (tokens in %d, out %d)", in, out)
	if hasCost {
		line = fmt.Sprintf("cost %.4f USD (tokens in %d, out %d)", float64(cost)/1_000_000, in, out)
	}
	if model := termSafe(str(run, "usage_model_ref")); model != "" {
		line += " on " + model
	}
	if !hasCost {
		return line
	}
	// The tool's own figure, or the list price of a turn it did not price (Codex).
	return line + " — an estimate, not an invoice"
}

// intField reads a JSON number the engine may legitimately omit. The second
// return is PRESENCE: absent and zero are different answers here.
func intField(run map[string]any, key string) (int64, bool) {
	raw, ok := run[key]
	if !ok || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	default:
		return 0, false
	}
}

// printRaw writes an API response the command did not model as a DTO.
//
// It INDENTS a JSON body, which every caller of this function has: a ledger
// printed as one long line is the record an operator reads to find out why a
// session failed, and nothing in it would be findable by eye. Every other report
// command in this binary indents (renderOut marshals with the same two spaces).
//
// A body that is not JSON is written through untouched rather than refused: this
// function's job is to show the operator what the engine said, and an engine that
// answered 200 with something unparseable is exactly when that matters most.
func printRaw(cmd *cobra.Command, b []byte) error {
	body := bytes.TrimRight(b, "\n")
	var indented bytes.Buffer
	if json.Indent(&indented, body, "", "  ") == nil {
		body = indented.Bytes()
	}
	_, err := cmd.OutOrStdout().Write(append(body, '\n'))
	return err
}

// httpErr turns an API refusal into the sentence an operator reads.
//
// The engine writes a usable sentence; printing its envelope would put "request
// failed" first and the part that says what to do inside two levels of JSON:
//
//	request failed: HTTP 422: {"error":{"code":"invalid_argument","message":
//	"set auth_source to provider_account_home or managed_injection"}}
//
// So the message leads with what happened, in the operator's terms, and carries
// the status and the code as a parenthetical — nothing is dropped, because the
// code is what a support conversation quotes and the status is what a script
// logged. A body that is not the envelope is kept verbatim: an engine that
// answered with something else is exactly when the raw bytes matter.
func httpErr(status int, b []byte) error {
	refusal := &apiRefusal{status: status, text: describeAPIRefusal(status, b), raw: append([]byte(nil), b...)}
	var env apiErrorEnvelope
	if json.Unmarshal(b, &env) == nil {
		refusal.code = strings.TrimSpace(env.Error.Code)
		refusal.remedy = termSafe(strings.TrimSpace(env.Error.Remedy))
		refusal.message = termSafe(strings.TrimSpace(env.Error.Message))
		refusal.reason = strings.TrimSpace(env.Reason)
	}
	var err error = refusal
	switch {
	case refusal.code == "edition_required" || refusal.code == "license_not_activated" || refusal.code == "license_not_renewed" || refusal.code == "license_renewal_refused":
		return exitcode.New(exitcode.Edition, err)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return exitcode.New(exitcode.Auth, err)
	case status == http.StatusNotFound:
		return exitcode.New(exitcode.NotFound, err)
	case status == http.StatusConflict:
		return exitcode.New(exitcode.Conflict, err)
	case status >= http.StatusInternalServerError:
		return exitcode.New(exitcode.Server, err)
	default:
		return err
	}
}

// sessionStateRole colors a session's state in the ls table.
//
// The set is the one `--state` accepts, so a state that stops being rendered here
// is a state the flag stopped accepting. `failed` is the only failure: `stopped`
// and `cleaned` are ordinary ends of a session's life and coloring them red
// would teach the operator to ignore red.
func sessionStateRole(state string) termrender.Role {
	switch state {
	case "running", "idle":
		return termrender.RoleOK
	case "failed":
		return termrender.RoleFail
	case "stopped", "cleaned":
		return termrender.RoleMuted
	case "needs approval":
		return termrender.RoleWarn
	default: // pending, and anything a newer engine reports
		return termrender.RoleNone
	}
}

func str(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// apiErrorEnvelope is the shape the engine answers refusals with.
type apiErrorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Module  string `json:"module"`
		Remedy  string `json:"remedy"`
	} `json:"error"`
	// Reason is the one cause a refusal names beside its code, where its route gives one
	// (a ship's commit_refused).
	Reason string `json:"reason"`
}

// apiRefusal is an engine refusal: the sentence a person reads, and the status and
// code a script or a support conversation quotes (printed with -o json, never in the
// sentence when the engine already wrote one).
type apiRefusal struct {
	status int
	code   string
	text   string
	remedy string
	// message is the engine's own message and reason the cause it names beside the code,
	// when it names one. raw holds the engine's JSON body for structured refusal fields.
	message, reason string
	raw             []byte
}

func (e *apiRefusal) Error() string { return e.text }

// isSentence reports whether an engine message was written for a person: it starts
// with a capital letter and has at least three words. A code or a short lowercase
// phrase ("forbidden", "no such run") keeps the lead and the status around it.
func isSentence(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(r) && len(strings.Fields(s)) >= 3
}

// moduleOffRemedy is the sentence that names the switch for a module this node
// does not run, or "" when the engine did not name the module in a shape that
// is one shell word (letters, digits, dot, underscore, dash). error.module is
// engine-controlled input printed into a command the operator may paste, so a
// name that is not that shape is never named at all — `modules ls` applies
// termSafe to the same field for the same reason.
func moduleOffRemedy(module string) string {
	if module == "" {
		return ""
	}
	for _, r := range module {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-':
		default:
			return ""
		}
	}
	return " Enable it from the CLI with olivares modules on " + module + "."
}

// describeAPIRefusal builds the sentence. It is separate from httpErr so it can
// be tested against real captured bodies without a server.
func describeAPIRefusal(status int, b []byte) string {
	lead := "the engine refused this request"
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		lead = "the engine refused this request"
	case status == http.StatusNotFound:
		lead = "the engine has no such record"
	case status == http.StatusConflict:
		lead = "the engine refused this request because it conflicts with what is already there"
	case status == http.StatusUnprocessableEntity || status == http.StatusBadRequest:
		lead = "the engine rejected this request"
	case status >= http.StatusInternalServerError:
		lead = "the engine failed to handle this request"
	}

	raw := strings.TrimSpace(string(b))
	var env apiErrorEnvelope
	// A 401 "unauthenticated" means this sign-in or token is no longer
	// accepted (a password change or a sign-out ends a sign-in); say what to do.
	if status == http.StatusUnauthorized && json.Unmarshal(b, &env) == nil && env.Error.Code == "unauthenticated" {
		return "this sign-in has ended (a password change or a sign-out ends it): sign in again with olivares login, or pass a valid --token-file"
	}
	if json.Unmarshal(b, &env) == nil && strings.TrimSpace(env.Error.Message) != "" {
		// The engine's remedy, when it names one, is the second line.
		next := ""
		if r := termSafe(strings.TrimSpace(env.Error.Remedy)); r != "" {
			next = "\n" + r
		}
		detail := strings.TrimSpace(env.Error.Message)
		// A module this node does not run has a command the operator can run:
		// the engine names the module (error.module), the CLI names the switch.
		// The engine's sentence stays as it is.
		if strings.TrimSpace(env.Error.Code) == "module_not_enabled" {
			if remedy := moduleOffRemedy(strings.TrimSpace(env.Error.Module)); remedy != "" {
				return detail + remedy
			}
		}
		// EU-08: a message the engine wrote for a person is printed as it is; the status
		// and code stay on the error (-o json), not in the sentence.
		if isSentence(detail) {
			return detail + next
		}
		// A code that only repeats the message adds nothing: the engine answers
		// {"code":"forbidden","message":"forbidden"} on a plain refusal, and
		// "forbidden (HTTP 403 forbidden)" is three sayings of one fact.
		if code := strings.TrimSpace(env.Error.Code); code != "" && !strings.EqualFold(code, detail) {
			return fmt.Sprintf("%s: %s (HTTP %d %s)", lead, detail, status, code) + next
		}
		return fmt.Sprintf("%s: %s (HTTP %d)", lead, detail, status) + next
	}
	if raw == "" {
		return fmt.Sprintf("%s, and said nothing about why (HTTP %d)", lead, status)
	}
	return fmt.Sprintf("%s (HTTP %d): %s", lead, status, raw)
}

// mcpClient resolves the `mcp` group's persistent server/credential flags into the
// session client. The vault, secret-grant and policy commands resolve theirs with it too.
func mcpClient(cmd *cobra.Command, flags *authClientFlags) (agentClientConfig, error) {
	resolved, err := flags.resolve(cmd)
	if err != nil {
		return agentClientConfig{}, err
	}
	switch {
	case resolved.Server == "":
		return agentClientConfig{}, missingCLIValueError("server", "--server", "OLIVARES_SERVER_URL", resolved)
	case resolved.Token == "":
		return agentClientConfig{}, missingCLIValueError("token", "--token", "OLIVARES_TOKEN", resolved)
	case resolved.Tenant == "":
		return agentClientConfig{}, missingCLIValueError("tenant", "--tenant", "OLIVARES_TENANT", resolved)
	}
	return agentClientConfig{resolved: resolved, server: resolved.Server, token: resolved.Token, tenant: resolved.Tenant,
		insecure: flags.insecure, timeout: flags.timeout}, nil
}
