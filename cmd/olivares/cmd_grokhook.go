// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/envconfig"

	"github.com/olivaresai/olivares/connectors/grok/session"
)

// newGrokHookCmd is the HOOK COMMAND that Grok Build invokes. Grok writes the hook's JSON to
// stdin and reads the decision from stdout; this command forwards it to the governed PEP and relays the
// verdict, DENY-CLOSED on every failure.
//
// It is a sibling of `codex-hook` and deliberately NOT the same command with a flag, because the two
// engines differ in exactly what is most expensive to assume. Verified on 2026-08-19 against xAI's
// PUBLIC repository (commit pinned in `connectors/grok/session/hook.go`):
//
//   - **The event name travels in snake_case.** `event.rs` derives `Serialize` with
//     `rename_all = "snake_case"` while the envelope's KEYS are camelCase. A command that
//     compared against the names on the public page would not recognize a single one.
//   - **There is a second route for the event: the environment.** Grok sets `GROK_HOOK_EVENT` in addition to the
//     body, and that is why this command passes `envconfig.Get` to the client. Without it, a cut-off stdin
//     —the most likely malformation of all— would leave the refusal not knowing what shape to be emitted in.
//   - **The veto exists only on `pre_tool_use`.** On the rest, a deny is RECORDED and does not prevent; the
//     client prints it to stderr saying so, because staying silent would turn «I could not prevent it» into
//     «nothing happened».
//
// INSTALLATION. Grok discovers hooks from two kinds of source (`xai-grok-hooks/src/discovery.rs`):
// a JSON settings file of which it only uses its `hooks` key, and a DIRECTORY of `*.json`
// (e.g. `~/.grok/hooks/`), loaded in name order.
//
// ⛔⛔ ANTI-TAMPERING, AND HERE GROK DOES NOT GIVE WHAT CODEX GIVES. A hook can be DISABLED BY
//
//	NAME by writing a line in `~/.grok/disabled-hooks` —plain text, in the user's HOME—
//	and `dispatcher.rs:27` honors that file AT DISPATCH, without looking at which layer
//	the hook came from. **Neither `/etc/grok/requirements.toml` nor macOS MDM bounds it**: those layers
//	bound CONFIGURATION, and this is another file read directly.
//
//	⇒ The sandbox profile CAN be enforced; the execution of this hook CANNOT. A plane that only
//	looked at the sandbox would say «enforced» of a session whose hook is switched off. `connectors/grok`
//	watches for it and reports it with the LIST of disabled names, which is what lets you see whether the
//	switch-off is ours.
func newGrokHookCmd() *cobra.Command {
	var (
		endpoint string
		token    string
		tenant   string
		agent    string
		org      string
		account  string
		timeout  time.Duration
	)
	var resolveServer func() string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "grok-hook",
		Short:       "Governed PEP hook client for Grok Build: forward a Grok hook to the engine and relay the decision (deny-closed)",
		Long: "grok-hook is the managed Grok Build hook command.\n" +
			"It reads the hook payload from stdin, forwards it to the governed PEP and writes the\n" +
			"decision in the shape THAT EVENT honors: a pre_tool_use deny is a decision body with\n" +
			"exit 2, and on any other event a deny is RECORDED but cannot block — the reason then\n" +
			"goes to stderr saying so, because a 2 the agent ignores prevents nothing and would\n" +
			"leave the illusion in the log that it did.\n\n" +
			"It is DENY-CLOSED: endpoint unset, unreachable, a non-2xx status, a body that is not a\n" +
			"verdict, or a verdict it does not recognize all produce a deny of its own.\n\n" +
			"Configuration is read from the environment (overridable by flags):\n" +
			"  OLIVARES_GROK_HOOK_URL      governed PEP endpoint (e.g. http://127.0.0.1:8449/)\n" +
			"  OLIVARES_GROK_HOOK_TOKEN    the agent's PEP bearer credential\n" +
			"  OLIVARES_GROK_HOOK_TENANT   the tenant the agent acts in\n" +
			"  OLIVARES_GROK_HOOK_AGENT    the agent identity hint\n" +
			"  OLIVARES_GROK_HOOK_ORG      the org identity hint\n" +
			"  OLIVARES_GROK_HOOK_ACCOUNT  the account identity hint\n\n" +
			"GROK_HOOK_EVENT is read too, but it is not ours: Grok sets it alongside the stdin\n" +
			"payload, and it is what lets a truncated body still be denied in the right shape.",
		Example: "  # Forward one Grok Build hook payload using the managed environment\n" +
			"  printf '%s' '{\"hookEventName\":\"pre_tool_use\",\"sessionId\":\"s-1\",\"toolName\":\"Bash\"}' | olivares grok-hook",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := session.ClientConfig{
				Endpoint: resolveServer(),
				Token:    firstNonEmptyEnv(token, "OLIVARES_GROK_HOOK_TOKEN"),
				Tenant:   firstNonEmptyEnv(tenant, "OLIVARES_GROK_HOOK_TENANT"),
				Agent:    firstNonEmptyEnv(agent, "OLIVARES_GROK_HOOK_AGENT"),
				Org:      firstNonEmptyEnv(org, "OLIVARES_GROK_HOOK_ORG"),
				Account:  firstNonEmptyEnv(account, "OLIVARES_GROK_HOOK_ACCOUNT"),
				Timeout:  timeout,
				// The second route for the event. It is injected here and not inside the package so that the
				// connector stays testable without polluting the process.
				Env: envconfig.Get,
			}
			res := session.RunClient(cmd.Context(), cmd.InOrStdin(), cfg)
			// stdout carries the verdict and is ALWAYS written, and first: a hook that writes
			// nothing is read by the agent as «no objection», so there is no error path in which
			// staying silent is the right answer.
			if _, err := cmd.OutOrStdout().Write(res.Stdout); err != nil {
				return err
			}
			if res.Stderr != "" {
				_, _ = cmd.ErrOrStderr().Write([]byte(res.Stderr + "\n"))
			}
			if res.ExitCode != 0 {
				// Cobra would print and wrap an error; here the exit code IS the signal, and
				// the reason is already on stderr.
				os.Exit(res.ExitCode)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&endpoint, "endpoint", "", "governed PEP URL (default $OLIVARES_GROK_HOOK_URL); --server is the canonical alias")
	resolveServer = addServerAliasFlag(cmd, &endpoint, "endpoint", "OLIVARES_GROK_HOOK_URL", false)
	cmd.Flags().StringVar(&token, "token", "", "the agent's PEP bearer credential (default $OLIVARES_GROK_HOOK_TOKEN)")
	cmd.Flags().StringVar(&tenant, "tenant", "", "the tenant the agent acts in (default $OLIVARES_GROK_HOOK_TENANT)")
	cmd.Flags().StringVar(&agent, "agent", "", "agent identity hint (default $OLIVARES_GROK_HOOK_AGENT)")
	cmd.Flags().StringVar(&org, "org", "", "org identity hint (default $OLIVARES_GROK_HOOK_ORG)")
	cmd.Flags().StringVar(&account, "account", "", "account identity hint (default $OLIVARES_GROK_HOOK_ACCOUNT)")
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Second, "PEP request timeout")
	return cmd
}
