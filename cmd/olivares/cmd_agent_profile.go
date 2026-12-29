// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

// cmd_agent_profile.go is the CLI of the provider-profile plane, beside its HTTP
// surface and console screen: `agent session create` takes a profile reference,
// and the CLI is where a script obtains one.
//
// These are thin HTTP clients against /v1/m/sessions/provider-profiles*. Nothing
// here validates a home: the SERVER canonicalises and validates the paths, on the
// node that owns them, and refuses one that does not already exist. A CLI that
// pre-checked would be checking the wrong machine.

const profilesPath = "/v1/m/sessions/provider-profiles"

func newAgentProfileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "profile",
		Short:       "Register and inspect provider profiles (which home an official CLI runs under)",
		Long: "profile is the identity a session launches under: a driver, this node's execution\n" +
			"environment, and the two home directories the official CLI reads — its configuration\n" +
			"home and the child's user home.\n\n" +
			"A profile is NOT a credential. `olivares provider` registers the credential and\n" +
			"`olivares provider bind` joins the two.\n\n" +
			"Without --config-home and --user-home the engine makes and keeps the profile's homes.\n" +
			"An administrator of the organization may name both instead: they must already exist\n" +
			"on the machine that runs the engine, and the server validates them there and never\n" +
			"creates a missing one.",
		Example: "  olivares agent profile ls\n" +
			"  olivares agent profile create --driver claude --auth-source provider_account_home --name \"Claude (work)\"\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --tools Read,Grep,Edit\n" +
			"  olivares agent profile get ppf_01J8ABCDEF -o json\n" +
			"  olivares agent profile rm ppf_01J8ABCDEF --yes",
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(
		newAgentProfileListCmd(), newAgentProfileGetCmd(), newAgentProfileCreateCmd(),
		newAgentProfileUpdateCmd(), newAgentProfileRemoveCmd(),
	)
	return cmd
}

func newAgentProfileUpdateCmd() *cobra.Command {
	var (
		cfg                         agentClientConfig
		name, state, authSource     string
		providerRef, permissionMode string
		tools, programs, registries []string
		egressHosts, devices        []string
		unbind                      bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "update <profile-ref>",
		Short:       "Change a profile's label, state, authorization or session policy",
		Long: "update changes what a profile AUTHORIZES, never what it IS. The driver, the\n" +
			"execution environment and the two homes are the profile's identity and are\n" +
			"immutable: changing one of those is creating another profile.\n\n" +
			"Everything else is repairable in place — the label, active/disabled, the\n" +
			"authorized authentication source, the bound provider, and the session policy\n" +
			"(--tools and --permission-mode), and the installed programs and npm registries\n" +
			"its sessions get (--program and --npm-registry), and the hosts the session\n" +
			"proxy handles as declared endpoints (--egress-host). A running child keeps what\n" +
			"its own launch resolved; the change governs the next launch and the next resume.\n\n" +
			"--device gives those sessions a GPU or accelerator of this server by the name you choose:\n" +
			"its device nodes for a native session, its container device names for a container one.\n" +
			"None is given by default, and olivares doctor lists what the server has.\n\n" +
			"Declared hosts do not limit where a session can go. Your router, firewall and\n" +
			"DNS do.\n\n" +
			"Use `agent profile rm` to retire a profile for good.",
		Example: "  olivares agent profile update ppf_01J8ABCDEF --name \"Claude (prod)\"\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --tools Read,Grep,Edit\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --tools \"\"   # declare NO tools\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --program rea --program jq\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --npm-registry url=https://npm.acme.dev/,scope=@acme,secret=env/npm-acme\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --npm-registry \"\"   # withdraw the registries\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --egress-host github.com --egress-host api.github.com\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --egress-host \"\"   # withdraw the hosts\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --device name=gpu0,node=/dev/nvidia0,node=/dev/nvidiactl,node=/dev/nvidia-uvm,cdi=nvidia.com/gpu=0\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --device \"\"   # withdraw the devices\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --state disabled\n" +
			"  olivares agent profile update ppf_01J8ABCDEF --unbind-provider",
		Args: exactRef("profile-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			body := map[string]any{}
			// Each field travels only when the operator named it: a PATCH that sent
			// every flag would withdraw an authorization nobody asked to withdraw.
			if cmd.Flags().Changed("name") {
				body["display_name"] = name
			}
			if cmd.Flags().Changed("state") {
				switch state {
				case "active", "disabled":
				case "retired":
					return sessionCLIUsage("retiring is irreversible and has its own verb: olivares agent profile rm")
				default:
					return sessionCLIUsage("--state must be active or disabled")
				}
				body["state"] = state
			}
			if cmd.Flags().Changed("auth-source") {
				body["auth_source"] = authSource
			}
			switch {
			case unbind && cmd.Flags().Changed("provider"):
				return sessionCLIUsage("--unbind-provider and --provider ask for opposite things")
			case unbind:
				body["provider_record_ref"] = ""
			case cmd.Flags().Changed("provider"):
				body["provider_record_ref"] = providerRef
			}
			if cmd.Flags().Changed("tools") {
				body["session_tools"] = tools
			}
			if cmd.Flags().Changed("permission-mode") {
				body["session_permission_mode"] = permissionMode
			}
			if cmd.Flags().Changed("program") {
				body["session_programs"] = nonEmpty(programs)
			}
			if cmd.Flags().Changed("npm-registry") {
				parsed, perr := parseNPMRegistryFlags(registries)
				if perr != nil {
					return perr
				}
				body["session_registries"] = parsed
			}
			if cmd.Flags().Changed("egress-host") {
				body["session_egress_hosts"] = nonEmpty(egressHosts)
			}
			if cmd.Flags().Changed("device") {
				parsed, perr := parseSessionDeviceFlags(devices)
				if perr != nil {
					return perr
				}
				body["session_devices"] = parsed
			}
			if len(body) == 0 {
				return sessionCLIUsage("name what to change: --name, --state, --auth-source, --provider, --unbind-provider, --tools, --permission-mode, --program, --npm-registry, --egress-host or --device")
			}
			status, b, err := cfg.do(cmd.Context(), "PATCH", profilesPath+"/"+args[0], body, 200)
			if err != nil {
				return err
			}
			if status != 200 {
				return httpErr(status, b)
			}
			var rec map[string]any
			if uerr := json.Unmarshal(b, &rec); uerr != nil {
				return uerr
			}
			return renderOut(cmd, func(w io.Writer) error {
				return printProfileRecord(w, rec)
			}, rec)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&name, "name", "", "your own label for this profile")
	cmd.Flags().StringVar(&state, "state", "", "active or disabled (a disabled profile refuses new launches; running children keep theirs)")
	cmd.Flags().StringVar(&authSource, "auth-source", "",
		"provider_account_home, managed_injection, or \"\" to withdraw the authorization")
	cmd.Flags().StringVar(&providerRef, "provider", "", "registered provider reference this profile's managed launches use")
	cmd.Flags().BoolVar(&unbind, "unbind-provider", false, "clear the bound provider record only (the auth source stays; provider bind --unbind also returns the profile to the tool's own sign-in)")
	cmd.Flags().StringSliceVar(&tools, "tools", nil,
		"the built-in tools sessions under this profile may use (repeatable or comma-separated; --tools \"\" declares NONE)")
	cmd.Flags().StringVar(&permissionMode, "permission-mode", "",
		"permission mode those sessions run under, or \"\" to withdraw the declaration")
	cmd.Flags().StringSliceVar(&programs, "program", nil,
		"an installed program put first on those sessions' PATH (repeatable; --program \"\" withdraws them all)")
	cmd.Flags().StringArrayVar(&registries, "npm-registry", nil,
		"an npm registry those sessions install from: url=<https URL>[,scope=@name][,secret=env/<vault secret>] (repeatable; --npm-registry \"\" withdraws them all)")
	cmd.Flags().StringSliceVar(&egressHosts, "egress-host", nil,
		"a host to declare to the session proxy, such as github.com; it does not limit where those sessions can go (repeatable or comma-separated; --egress-host \"\" withdraws them all; needs tenant administration)")
	cmd.Flags().StringArrayVar(&devices, "device", nil,
		"a device allowance those sessions get: name=<name>[,node=/dev/...][,cdi=<vendor/class=device>], node= and cdi= repeatable (repeatable; --device \"\" withdraws them all; needs tenant administration)")
	_ = cmd.RegisterFlagCompletionFunc("state", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"active\taccepts launches, resumes and bindings",
			"disabled\trefuses NEW launches; reversible",
		}, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("permission-mode", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return permissionModeChoices, cobra.ShellCompDirectiveNoFileComp
	})
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func newAgentProfileRemoveCmd() *cobra.Command {
	var (
		cfg agentClientConfig
		yes bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <profile-ref>",
		Aliases:     []string{"retire"},
		Short:       "Retire a provider profile for good",
		Long: "rm retires a profile. It is irreversible for that reference: the id keeps its\n" +
			"history and its sessions, and the HOME becomes free for a new profile id.\n\n" +
			"Nothing else is rewritten — the runs, aliases and ledger entries that name this\n" +
			"profile keep naming it, which is what makes them still readable. To stop new\n" +
			"launches without losing the id, use `agent profile update --state disabled`.",
		Example: "  olivares agent profile rm ppf_01J8ABCDEF --yes",
		Args:    exactRef("profile-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return sessionCLIUsage("retiring a profile cannot be undone for that reference: pass --yes (or disable it instead with `agent profile update --state disabled`)")
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			status, b, err := cfg.do(cmd.Context(), "POST", profilesPath+"/"+args[0]+"/retire", nil, 200)
			if err != nil {
				return err
			}
			if status != 200 {
				return httpErr(status, b)
			}
			var rec map[string]any
			if uerr := json.Unmarshal(b, &rec); uerr != nil {
				return uerr
			}
			return renderOut(cmd, func(w io.Writer) error {
				return printProfileRecord(w, rec)
			}, rec)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the irreversible retirement")
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func newAgentProfileListCmd() *cobra.Command {
	var (
		cfg   agentClientConfig
		state string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List the provider profiles this tenant has registered",
		Long: "ls shows each profile's reference, driver, state and bound provider. It shows no\n" +
			"path: the homes are an authorized read of their own, so a list an operator leaves on\n" +
			"screen does not publish the filesystem layout of the engine host.",
		Example: "  olivares agent profile ls\n  olivares agent profile ls --state active -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			path := profilesPath
			if s := strings.TrimSpace(state); s != "" {
				path += "?state=" + s
			}
			status, b, err := cfg.do(cmd.Context(), "GET", path, nil, 200)
			if err != nil {
				return err
			}
			if status != 200 {
				return httpErr(status, b)
			}
			var page struct {
				Items []map[string]any `json:"items"`
			}
			if uerr := json.Unmarshal(b, &page); uerr != nil {
				return uerr
			}
			return renderOut(cmd, func(w io.Writer) error {
				return printProfileTable(w, page.Items)
			}, page.Items)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&state, "state", "", "only profiles in this state (active, disabled or retired)")
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func newAgentProfileGetCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "get <profile-ref>",
		Short:       "Show one provider profile",
		Long:        "get prints one profile's driver, environment, state, authorized source and bound provider.",
		Example:     "  olivares agent profile get ppf_01J8ABCDEF -o json",
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			status, b, err := cfg.do(cmd.Context(), "GET", profilesPath+"/"+args[0], nil, 200)
			if err != nil {
				return err
			}
			if status != 200 {
				return httpErr(status, b)
			}
			var rec map[string]any
			if uerr := json.Unmarshal(b, &rec); uerr != nil {
				return uerr
			}
			return renderOut(cmd, func(w io.Writer) error {
				return printProfileRecord(w, rec)
			}, rec)
		},
	}
	cfg.addFlags(cmd)
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func newAgentProfileCreateCmd() *cobra.Command {
	var (
		cfg                                            agentClientConfig
		driver, configHome, userHome, name, authSource string
		providerRef                                    string
		tools                                          []string
		permissionMode                                 string
		errNoProfile                                   = "the engine did not return a provider profile"
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "create",
		Short:       "Register a provider profile on this node",
		Long: "create registers one profile. Without --config-home and --user-home the engine makes\n" +
			"and keeps its homes. An administrator of the organization may name both: the server\n" +
			"canonicalises the paths on the node that owns them — absolute, symlinks resolved,\n" +
			"existing, a directory — and refuses anything else. It installs nothing and logs in to\n" +
			"nothing.\n\n" +
			"--auth-source decides where the child's provider identity comes from:\n" +
			"  provider_account_home   the login already saved inside the profile's own homes;\n" +
			"                          Olivares injects nothing and never reads that file\n" +
			"  managed_injection       a credential the engine supplies — with --provider, the\n" +
			"                          registered provider named there\n\n" +
			"With --provider the profile is bound in the same call, so deploying an agent is one\n" +
			"step. The engine refuses a credential this driver cannot read.\n\n" +
			"--tools narrows what the agent may USE. A profile that declares no tools launches\n" +
			"its sessions with the tool's default set, governed by the session's permission level,\n" +
			"Olivares' tool-call hooks and its folder. Declare the surface you want\n" +
			"(--tools Read,Grep,Edit) or declare none out loud (--tools \"\").\n" +
			"A driver that negotiates its tools in its own protocol (codex, grok, opencode)\n" +
			"refuses the flag rather than storing a policy nobody would apply.",
		Example: "  olivares agent profile create --driver claude --name \"Claude (prod)\" \\\n" +
			"      --auth-source managed_injection --provider prv_01J8ABCDEF\n" +
			"  olivares agent profile create --driver claude --config-home /home/ops/.claude --user-home /home/ops \\\n" +
			"      --name \"Claude (work)\" --auth-source provider_account_home",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			if providerRef != "" && authSource == "" {
				// Naming a provider and not authorizing managed injection would register a
				// profile that carries a credential it is not allowed to use. Refusing is
				// better than choosing for the operator: the flag is one word away.
				return sessionCLIUsage("--provider needs --auth-source managed_injection: a bound credential is only used by a profile authorized to receive one")
			}
			if strings.TrimSpace(configHome) == "" && strings.TrimSpace(userHome) == "" && authSource == "" {
				return sessionCLIUsage("without --config-home and --user-home, name how the tool signs in: --auth-source provider_account_home, or --auth-source managed_injection with --provider")
			}
			body := map[string]any{
				"driver": driver, "config_home": configHome, "user_home": userHome,
				"display_name": name, "auth_source": authSource,
			}
			if providerRef != "" {
				body["provider_record_ref"] = providerRef
			}
			// The DECLARATION travels only when the operator made one: a null field
			// means "nothing declared", which the engine reads as deny-closed, and an
			// empty array means "no tools" out loud. Sending [] for an unset flag would
			// erase that difference at the only place it can still be told.
			if cmd.Flags().Changed("tools") {
				body["session_tools"] = tools
			}
			if permissionMode != "" {
				body["session_permission_mode"] = permissionMode
			}
			status, b, err := cfg.do(cmd.Context(), "POST", profilesPath, body, 201)
			if err != nil {
				return err
			}
			if status != 201 {
				return httpErr(status, b)
			}
			var rec map[string]any
			if uerr := json.Unmarshal(b, &rec); uerr != nil {
				return fmt.Errorf("%s: %w", errNoProfile, uerr)
			}
			return renderOut(cmd, func(w io.Writer) error {
				return printProfileRecord(w, rec)
			}, rec)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&driver, "driver", "", "official CLI this profile launches: claude, codex, grok or opencode")
	cmd.Flags().StringVar(&configHome, "config-home", "", "the CLI's configuration home, an absolute path on the engine host; only an administrator of the organization names it (default: the engine makes and keeps it)")
	cmd.Flags().StringVar(&userHome, "user-home", "", "the child's user home, an absolute path on the engine host, named with --config-home (default: the engine makes and keeps it)")
	cmd.Flags().StringVar(&name, "name", "", "your own label for this profile")
	cmd.Flags().StringVar(&authSource, "auth-source", "",
		"provider_account_home (the login saved in the homes) or managed_injection (a credential the engine supplies)")
	cmd.Flags().StringVar(&providerRef, "provider", "", "registered provider reference to bind in the same call (needs --auth-source managed_injection)")
	cmd.Flags().StringSliceVar(&tools, "tools", nil,
		"the built-in tools sessions under this profile may use (repeatable or comma-separated; --tools \"\" declares NONE). "+
			"Undeclared launches the tool's default set")
	cmd.Flags().StringVar(&permissionMode, "permission-mode", "",
		"permission mode those sessions run under: default | acceptEdits | plan | auto | dontAsk | bypassPermissions")
	_ = cmd.MarkFlagRequired("driver")
	_ = cmd.RegisterFlagCompletionFunc("driver", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"claude\tClaude Code",
			"codex\tOpenAI Codex CLI",
			"grok\tGrok CLI",
			"opencode\tOpenCode (ACP)",
		}, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("permission-mode", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return permissionModeChoices, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("auth-source", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"provider_account_home\tthe login already saved in this profile's homes; nothing is injected",
			"managed_injection\ta credential the engine supplies (bind one with --provider)",
		}, cobra.ShellCompDirectiveNoFileComp
	})
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func profileTable(items []map[string]any) termrender.Table {
	t := termrender.Table{
		Header: []string{"profile", "name", "driver", "state", "auth source", "provider", "account"},
		Empty:  "No provider profiles registered.",
	}
	for _, rec := range items {
		provider := str(rec, "provider_record_ref")
		if provider == "" {
			provider = "-"
		}
		source := str(rec, "auth_source")
		if source == "" {
			source = "none authorized"
		}
		account := accountOrNone(str(rec, "account_name"))
		t.Rows = append(t.Rows, []string{
			str(rec, "profile_ref"), str(rec, "display_name"), str(rec, "driver"),
			str(rec, "state"), source, provider, account,
		})
	}
	return t
}

// accountOrNone is the account name a profile carries, or "-" for a profile
// nobody has named.
func accountOrNone(name string) string {
	if name == "" {
		return "-"
	}
	return name
}

func printProfileTable(w io.Writer, items []map[string]any) error {
	r := renderTo(w)
	r.Table(profileTable(items))
	if len(items) == 0 {
		r.Next("olivares agent profile create --driver claude --auth-source provider_account_home --name \"Claude\"")
	}
	return nil
}

func profileRecordFields(rec map[string]any) []termrender.Field {
	source := str(rec, "auth_source")
	if source == "" {
		source = "none authorized (a driver that needs one refuses the launch)"
	}
	provider := str(rec, "provider_record_ref")
	if provider == "" {
		provider = "none (the host's own credential variables decide)"
	}
	mode := str(rec, "session_permission_mode")
	if mode == "" {
		mode = "not declared (each launch keeps its own)"
	}
	fields := []termrender.Field{
		{Key: "profile", Value: str(rec, "profile_ref")},
		{Key: "name", Value: str(rec, "display_name")},
		{Key: "driver", Value: str(rec, "driver")},
		{Key: "environment", Value: str(rec, "environment_ref")},
		{Key: "state", Value: str(rec, "state")},
		{Key: "auth source", Value: source},
		{Key: "provider", Value: provider},
		{Key: "tools", Value: profileToolsSentence(rec)},
		{Key: "permission mode", Value: mode},
	}
	fields = append(fields, profilePackagesFields(rec)...)
	// Only a named profile shows the line, so the form of an unnamed one is as it was.
	if account := str(rec, "account_name"); account != "" {
		fields = append(fields[:2], append([]termrender.Field{{Key: "account", Value: account}}, fields[2:]...)...)
	}
	return fields
}

func printProfileRecord(w io.Writer, rec map[string]any) error {
	r := renderTo(w)
	r.Fields(profileRecordFields(rec))
	ref := str(rec, "profile_ref")
	switch {
	case str(rec, "state") != "active":
		// Nothing to suggest: the next action is a lifecycle decision, not a step.
	case str(rec, "provider_record_ref") == "" && str(rec, "auth_source") == "managed_injection":
		r.Blank()
		r.Next("olivares provider bind <provider-ref> --profile " + ref)
	default:
		r.Blank()
		r.Next("olivares agent session create --provider-profile " + ref + " --workspace <workspace-ref>")
	}
	return nil
}

// nonEmpty drops the empty names a flag like `--program ""` produces, so that
// form sends an empty list (withdraw) rather than an invalid name.
func nonEmpty(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// parseNPMRegistryFlags reads each --npm-registry value,
// url=<URL>[,scope=@name][,secret=env/name]; an empty value contributes none.
// The engine validates the values themselves.
func parseNPMRegistryFlags(values []string) ([]map[string]string, error) {
	out := []map[string]string{}
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		reg := map[string]string{"kind": "npm"}
		for _, part := range strings.Split(value, ",") {
			key, val, ok := strings.Cut(strings.TrimSpace(part), "=")
			_, seen := reg[key]
			switch {
			case !ok || (key != "url" && key != "scope" && key != "secret"):
				return nil, sessionCLIUsage("--npm-registry takes url=<URL>[,scope=@name][,secret=env/name], not " + strconv.Quote(part))
			case seen:
				return nil, sessionCLIUsage("--npm-registry names " + key + " twice")
			case val == "":
				// An empty value from an unset shell variable would silently drop the
				// scope or the token; leave the key out instead.
				return nil, sessionCLIUsage("--npm-registry has an empty " + key + "=; leave it out instead")
			}
			reg[key] = val
		}
		if reg["url"] == "" {
			return nil, sessionCLIUsage("--npm-registry needs url=<URL>")
		}
		out = append(out, reg)
	}
	return out, nil
}

// egressHostsLine lists the declared egress hosts, "" when none.
func egressHostsLine(rec map[string]any) string {
	raw, _ := rec["session_egress_hosts"].([]any)
	hosts := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			hosts = append(hosts, s)
		}
	}
	return strings.Join(hosts, ", ")
}

// profilePackagesFields shows the declared programs and registries, only when
// declared, so the form of every other profile is as it was.
func profilePackagesFields(rec map[string]any) []termrender.Field {
	var fields []termrender.Field
	if raw, _ := rec["session_programs"].([]any); len(raw) > 0 {
		names := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok {
				names = append(names, s)
			}
		}
		fields = append(fields, termrender.Field{Key: "programs", Value: strings.Join(names, ", ")})
	}
	raw, _ := rec["session_registries"].([]any)
	for _, item := range raw {
		reg, _ := item.(map[string]any)
		line := strings.TrimSpace(str(reg, "scope") + " " + str(reg, "url"))
		if secret := str(reg, "secret"); secret != "" {
			line += " (token from " + secret + ")"
		}
		fields = append(fields, termrender.Field{Key: "npm registry", Value: line})
	}
	if hosts := egressHostsLine(rec); hosts != "" {
		fields = append(fields, termrender.Field{Key: "egress hosts", Value: hosts})
	}
	fields = append(fields, sessionDeviceFields(rec)...)
	return fields
}

// permissionModeChoices is the completion for the declared session mode, with
// what each one means, so the choice does not need a docs round trip.
var permissionModeChoices = []string{
	"default\task before anything that is not already allowed",
	"acceptEdits\tauto-approve file edits, ask for the rest",
	"plan\tplan only: no edits, no commands",
	"auto\tthe CLI's own automatic classifier decides",
	"dontAsk\tnever ask; only what is explicitly allowed runs",
	"bypassPermissions\tapprove everything (the container is the only frontier)",
}

// profileToolsSentence says which of the three states this profile's tool
// declaration is in. The difference between "declared none" and "declared
// nothing" is invisible in the argv and decisive for the operator: one is a
// policy, the other is a gap the engine closes deny-closed.
func profileToolsSentence(rec map[string]any) string {
	declared, _ := rec["session_tools_declared"].(bool)
	if !declared {
		return "not declared — sessions launch with the tool's default set; narrow it with `agent profile update --tools`"
	}
	raw, _ := rec["session_tools"].([]any)
	names := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			names = append(names, s)
		}
	}
	if len(names) == 0 {
		return "declared NONE — sessions launch with no built-in tools"
	}
	return strings.Join(names, ", ")
}
