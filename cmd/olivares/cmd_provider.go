// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/envconfig"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

// cmd_provider.go is the CLI half of the provider plane: registering the credential a session
// launches with, testing it, binding it to a provider profile and withdrawing it.
//
// Every verb is a thin HTTP client against /v1/m/sessions/providers*. The CLI
// stores nothing, seals nothing and never prints a credential.
//
// ⛔ THE CREDENTIAL IS NEVER A FLAG VALUE, and that is the one design decision in
// this file. `--key sk-ant-...` would land the credential in the shell history, in
// the process table where every other user on the host can read it, and in any
// command log the operator keeps. No amount of documentation undoes those three.
// It is read from STDIN by default, or from a named environment variable.

const providersPath = "/v1/m/sessions/providers"

// providerKindChoices is the closed set, with what each one injects, so the
// completion and the help answer "which one do I pick" without a docs round trip.
var providerKindChoices = []string{
	"anthropic\tClaude Code; injects ANTHROPIC_API_KEY",
	"openai\tCodex; injects OPENAI_API_KEY",
	"xai\tOpenCode; injects XAI_API_KEY",
	"openai_compatible\tany OpenAI-shaped endpoint; injects OPENAI_API_KEY and OPENAI_BASE_URL (--base-url required)",
	"ollama\tOpenCode, Codex or Qwen Code on a local model; no key",
}

// ollamaBaseURL is where Ollama listens unless it is told otherwise; the console's form
// starts with the same address (web/src/features/providers/provider-create-dialog.tsx).
const ollamaBaseURL = "http://127.0.0.1:11434"

func newProviderCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "provider",
		Short:       "API-key accounts sessions can use instead of a tool's own sign-in",
		Long: "provider is where an API key becomes something the product owns: the engine seals it,\n" +
			"reports a four-character hint, can test the connection, and adds it to a session's\n" +
			"requests to that provider; the session holds a token of its own, never the key.\n" +
			"Nothing here needs a variable in the server's shell.\n\n" +
			"A provider is a CREDENTIAL (anthropic, openai, xai, gemini, or any OpenAI-shaped endpoint). A\n" +
			"provider PROFILE is which home directory an official CLI runs under. `provider bind`\n" +
			"joins the two, and a session launched under that profile uses that credential.\n\n" +
			"The key is never a flag value: it is read from stdin, or from the environment variable\n" +
			"named by --key-env. Nothing in this command prints a credential.",
		Example: "  olivares provider add --kind anthropic --name \"Anthropic (prod)\" < key.txt\n" +
			"  olivares provider ls\n" +
			"  olivares provider test prv_01J8...\n" +
			"  olivares provider bind prv_01J8... --profile ppf_01J8...\n" +
			"  olivares provider rm prv_01J8... --yes",
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(
		newProviderAddCmd(), newProviderListCmd(), newProviderGetCmd(),
		newProviderTestCmd(), newProviderSetCmd(), newProviderRotateCmd(), newProviderBindCmd(), newProviderRemoveCmd(),
		newProviderAccountCmd(), newProviderMineCmd(),
	)
	return cmd
}

// readProviderKey resolves the credential from stdin or from a named environment
// variable, and refuses every other source.
//
// A TERMINAL is refused rather than prompted: a prompt on a TTY is a fine feature
// and it is not this one, and printing "waiting for input" while a script hangs is
// the failure mode of guessing. The refusal names both accepted forms.
func readProviderKey(cmd *cobra.Command, keyEnv string) (string, error) {
	if name := strings.TrimSpace(keyEnv); name != "" {
		value := strings.TrimSpace(envconfig.Get(name))
		if value == "" {
			return "", exitcode.New(exitcode.Usage,
				fmt.Errorf("--key-env names %s, and that variable is empty or unset in this shell", name))
		}
		return value, nil
	}
	in := cmd.InOrStdin()
	// The TTY check is on the command's OWN input and not on the process's: this
	// command is driven through exactly this seam from a test and from a script, and
	// consulting os.Stdin here would refuse both while accepting neither.
	if f, ok := in.(*os.File); ok {
		if stat, serr := f.Stat(); serr == nil && stat.Mode()&os.ModeCharDevice != 0 {
			return "", exitcode.New(exitcode.Usage, fmt.Errorf(
				"the credential is read from stdin or from --key-env NAME, never from a flag "+
					"(a flag value lands in the shell history and in the process table): "+
					"pipe it in, redirect a file, or name an environment variable"))
		}
	}
	raw, err := readTextInput(in, 64<<10)
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return "", exitcode.New(exitcode.Usage, fmt.Errorf("no credential arrived on stdin"))
	}
	return value, nil
}

func addProviderKeyFlags(cmd *cobra.Command, keyEnv *string) {
	cmd.Flags().StringVar(keyEnv, "key-env", "",
		"read the credential from this environment variable instead of stdin (never pass the key as a flag value)")
}

func newProviderAddCmd() *cobra.Command {
	var (
		cfg                                       agentClientConfig
		kind, name, baseURL, defaultModel, preset string
		service, keyEnv, bindProfile              string
		noTest                                    bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "add",
		Short:       "Register a provider credential with the engine",
		Long: "add seals one provider credential in the engine and returns its reference and a\n" +
			"four-character hint. The value is never returned, logged or printed again.\n\n" +
			"With --preset <ref> the vendor's own row of the catalog sets the kind, the endpoint and the\n" +
			"name, and the key's prefix decides nothing (tab completion lists the refs; the engine serves\n" +
			"the same table at /v1/m/sessions/provider-presets).\n" +
			"Without --kind the kind comes from the key (sk-ant-… Anthropic, xai-… xAI, sk-… OpenAI;\n" +
			"with --base-url, OpenAI-compatible); without --name the name is the kind's, as in the\n" +
			"console. The new key is then tested like `olivares provider test` (one model-list call,\n" +
			"nothing spent) and the result shown; --no-test skips that.\n\n" +
			"A local Ollama has no key: --kind ollama reads none, and uses\n" +
			ollamaBaseURL + " unless --base-url names another address.\n\n" +
			"With --profile the new provider is bound to that provider profile in the same run, so\n" +
			"the next session launched under it uses this credential. Without it, bind later with\n" +
			"`olivares provider bind`.",
		Example: "  olivares provider add < key.txt\n" +
			"  olivares provider add --preset deepseek-anthropic < key.txt\n" +
			"  olivares provider add --kind anthropic --name \"Anthropic (prod)\" < key.txt\n" +
			"  OPENAI_KEY=sk-... olivares provider add --kind openai --name Codex --key-env OPENAI_KEY\n" +
			"  olivares provider add --kind openai_compatible --name Local --base-url https://llm.example.com < key.txt\n" +
			"  olivares provider add --kind ollama",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var row modelprovider.Preset
			// A preset that was asked for and came out empty (an unset shell variable) is
			// refused like an unknown one: falling back to the key's prefix would register
			// a DeepSeek key as OpenAI's and send it to OpenAI. --service is the published
			// older name and keeps its meaning: empty is no service, and its default name.
			asked := cmd.Flags().Changed("preset")
			viaService := service != ""
			if viaService {
				if asked {
					return exitcode.New(exitcode.Usage, fmt.Errorf("--service is the older name of --preset: pass one of them"))
				}
				preset, asked = service, true
			}
			if preset = strings.TrimSpace(preset); preset != "" || asked {
				var ok bool
				if row, ok = modelprovider.LookupPreset(preset); !ok {
					return exitcode.New(exitcode.Usage, fmt.Errorf("unknown preset %q; valid presets: %s", preset, strings.Join(modelprovider.PresetRefs(), ", ")))
				}
				if !modelprovider.NativeService(preset) && bindProfile != "" {
					return exitcode.New(exitcode.Usage, fmt.Errorf("service providers use governed inference; native tool binding is not qualified"))
				}
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			kind = strings.TrimSpace(kind)
			var key string
			if kind == "ollama" {
				if keyEnv != "" {
					return exitcode.New(exitcode.Usage, fmt.Errorf("an Ollama has no key: leave out --key-env"))
				}
				if strings.TrimSpace(baseURL) == "" {
					baseURL = ollamaBaseURL
				}
			} else {
				var err error
				if key, err = readProviderKey(cmd, keyEnv); err != nil {
					return err
				}
			}
			// The console needs neither; the kind is the key's, the name the kind's.
			// A preset's row says its kind, so it decides before the key's prefix.
			if kind == "" && preset != "" {
				kind = row.Kind
			} else if kind == "" {
				if kind = providerKindFromKey(key, baseURL); kind == "" {
					return exitcode.New(exitcode.Usage, fmt.Errorf(
						"the key does not say which provider it is for: pass --kind anthropic, openai, xai, gemini or openai_compatible"))
				}
			}
			if strings.TrimSpace(name) == "" && preset != "" && !viaService {
				name = row.Title
			} else if strings.TrimSpace(name) == "" {
				name = providerKindLabel(kind)
			}
			body := map[string]any{
				"kind": kind, "display_name": name, "base_url": baseURL, "api_key": key,
			}
			if cmd.Flags().Changed("default-model") {
				body["default_model"] = strings.TrimSpace(defaultModel)
			}
			if preset != "" {
				body["service"] = preset
			}
			rec, err := cfg.addProvider(cmd.Context(), body)
			if err != nil {
				return err
			}
			ref := str(rec, "provider_ref")
			if bindProfile != "" && ref != "" {
				if _, berr := bindProviderToProfile(cmd, &cfg, ref, bindProfile); berr != nil {
					return berr
				}
			}
			// Tested at once, as the console does after adding. The add stands
			// whatever the test says: the result and the next step are shown, and a test
			// that could not run leaves the record as added, untested.
			if !noTest && ref != "" {
				rec = cfg.testAddedProvider(cmd.Context(), ref, rec)
			}
			return renderOut(cmd, func(w io.Writer) error {
				return printProviderRecord(w, rec, bindProfile)
			}, rec)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&kind, "kind", "", "anthropic | openai | xai | gemini | openai_compatible | ollama (default: the preset's, else openai_compatible with --base-url, else from the key)")
	cmd.Flags().StringVar(&name, "name", "", "your own name for this credential; it is what a picker shows (default: the kind's name)")
	cmd.Flags().BoolVar(&noTest, "no-test", false, "add the key without testing it")
	cmd.Flags().StringVar(&defaultModel, "default-model", "", "model for new sessions (empty clears; omission lets the first successful test choose)")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "https endpoint override, or plain http at a loopback or private-network address for anthropic, xai and openai_compatible (required for openai_compatible)")
	cmd.Flags().StringVar(&preset, "preset", "", "vendor preset, a ref from the engine's catalog (tab completion lists them; sets kind, endpoint and name)")
	cmd.Flags().StringVar(&service, "service", "", "older name of --preset (an empty value means no service)")
	cmd.Flags().StringVar(&bindProfile, "profile", "", "provider profile reference to bind this credential to in the same run")
	addProviderKeyFlags(cmd, &keyEnv)
	_ = cmd.RegisterFlagCompletionFunc("preset", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		rows := modelprovider.Presets()
		choices := make([]string, 0, len(rows))
		for _, row := range rows {
			choices = append(choices, row.Ref+"\t"+row.Title)
		}
		return choices, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("kind", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return providerKindChoices, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

// addProvider seals one credential in the engine and returns the record it
// answered with. `olivares provider add` and the AI tools screen both call it.
func (c *agentClientConfig) addProvider(ctx context.Context, body map[string]any) (map[string]any, error) {
	status, b, err := c.do(ctx, "POST", providersPath, body, 201)
	if err != nil {
		return nil, err
	}
	if status != 201 {
		return nil, httpErr(status, b)
	}
	var rec map[string]any
	if uerr := json.Unmarshal(b, &rec); uerr != nil {
		return nil, fmt.Errorf("the engine did not return a provider record: %w", uerr)
	}
	return rec, nil
}

// testAddedProvider tests a provider just added, as the console does. The add
// stands whatever the test says: a test that could not run leaves rec as it
// was, untested.
func (c *agentClientConfig) testAddedProvider(ctx context.Context, ref string, rec map[string]any) map[string]any {
	status, b, err := c.do(ctx, "POST", providersPath+"/"+ref+"/test", nil, 200)
	if err != nil || status != 200 {
		return rec
	}
	var tested map[string]any
	if json.Unmarshal(b, &tested) == nil && str(tested, "provider_ref") == ref {
		return tested
	}
	return rec
}

// listItems reads one page of a list route: the items the engine answers with.
// The provider and account lists, and the AI tools screen, all read through it.
func (c *agentClientConfig) listItems(ctx context.Context, path string) ([]map[string]any, error) {
	status, b, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	if status != 200 {
		return nil, httpErr(status, b)
	}
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(b, &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// providerRefPrefix marks a provider reference (modules/sessions providerRecordRefPrefix).
const providerRefPrefix = "prv_"

// providerRefOf is the reference a verb acts on for what the person typed: a prv_
// reference as it is, else the name `provider ls` prints. A name must match one
// provider; when a revoked provider carries the name of an active one, the active
// one is meant.
func (c *agentClientConfig) providerRefOf(ctx context.Context, typed string) (string, error) {
	if strings.HasPrefix(typed, providerRefPrefix) {
		return typed, nil
	}
	var named, active []string
	cursor := ""
	for seen := map[string]bool{}; ; {
		q := url.Values{"limit": []string{"200"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		status, b, err := c.do(ctx, "GET", providersPath+"?"+q.Encode(), nil)
		if err != nil {
			return "", err
		}
		if status != 200 {
			return "", httpErr(status, b)
		}
		var page struct {
			Items   []map[string]any `json:"items"`
			HasMore bool             `json:"has_more"`
			Cursor  string           `json:"cursor"`
		}
		if err := json.Unmarshal(b, &page); err != nil {
			return "", err
		}
		for _, rec := range page.Items {
			if str(rec, "display_name") != typed {
				continue
			}
			named = append(named, str(rec, "provider_ref"))
			if str(rec, "state") == "active" {
				active = append(active, str(rec, "provider_ref"))
			}
		}
		if !page.HasMore {
			break
		}
		if page.Cursor == "" || seen[page.Cursor] {
			return "", sentence(exitcode.Server, "The provider list could not be read completely. Use the provider reference (prv_...) from olivares provider ls.")
		}
		cursor = page.Cursor
		seen[cursor] = true
	}
	if len(active) > 0 {
		named = active
	}
	switch len(named) {
	case 0:
		return "", sentence(exitcode.NotFound, "No provider is named %q. List them: olivares provider ls", termSafe(typed))
	case 1:
		return named[0], nil
	}
	return "", sentence(exitcode.Conflict, "More than one provider is named %q. Use its reference (prv_...) from olivares provider ls.", termSafe(typed))
}

// providerKindFromKey is the provider a key belongs to by its own prefix, or
// openai_compatible when an endpoint is named; "" when neither says.
func providerKindFromKey(key, baseURL string) string {
	switch {
	case strings.TrimSpace(baseURL) != "":
		return "openai_compatible"
	case strings.HasPrefix(key, "sk-ant-"):
		return "anthropic"
	case strings.HasPrefix(key, "xai-"):
		return "xai"
	case strings.HasPrefix(key, "sk-"):
		return "openai"
	}
	return ""
}

// providerKindLabel is a kind's own name, the console's default label
// (web/src/features/providers/i18n/en.json "kinds").
func providerKindLabel(kind string) string {
	switch kind {
	case "anthropic":
		return "Anthropic"
	case "openai":
		return "OpenAI"
	case "xai":
		return "xAI"
	case "openai_compatible":
		return "OpenAI-compatible"
	case "ollama":
		return "Ollama"
	}
	return kind
}

func newProviderListCmd() *cobra.Command {
	var (
		cfg         agentClientConfig
		state, kind string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List the registered provider credentials",
		Long: "ls shows each registered provider, its kind, the four-character hint, and what its\n" +
			"last connection test found. A provider nobody has tested says so; it never reads as\n" +
			"working because it was registered.",
		Example: "  olivares provider ls\n  olivares provider ls --kind anthropic -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			path := providersPath
			if q := providerListQuery(state, kind); q != "" {
				path += "?" + q
			}
			items, err := cfg.listItems(cmd.Context(), path)
			if err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				return printProviderTable(w, items)
			}, items)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&state, "state", "", "only providers in this state (active or revoked)")
	cmd.Flags().StringVar(&kind, "kind", "", "only providers of this kind")
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func providerListQuery(state, kind string) string {
	parts := make([]string, 0, 2)
	if s := strings.TrimSpace(state); s != "" {
		parts = append(parts, "state="+s)
	}
	if k := strings.TrimSpace(kind); k != "" {
		parts = append(parts, "kind="+k)
	}
	return strings.Join(parts, "&")
}

func newProviderGetCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "get <provider-ref>",
		Short:       "Show one registered provider",
		Long:        "get prints one provider's kind, name, endpoint, hint and last test result. Never its value.",
		Example:     "  olivares provider get prv_01J8ABCDEF -o json",
		Args:        exactRef("provider-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			ref, err := cfg.providerRefOf(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return providerPointCall(cmd, &cfg, "GET", "/"+ref, nil, 200)
		},
	}
	cfg.addFlags(cmd)
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func newProviderTestCmd() *cobra.Command {
	var cfg agentClientConfig
	var deep bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "test <provider-ref>",
		// The exit codes are in the SUMMARY and not only in the Long help, and that
		// is the whole point of the wording: the published CLI reference renders a
		// command's Short and never its Long, so a contract stated only below is
		// documented on none of the published pages — English plus the six locales
		// of docs-site/src/site-locales.mjs, seven in all. `recording sessions
		// verify` is the pattern.
		Short: "Ask the provider which models it serves, with the registered credential: " +
			"exit 7 when the provider REFUSES it or --deep finds a missing capability, 8 when the endpoint is unreachable",
		Long: "test performs one model-list call against the provider and records what came back.\n" +
			"By default it sends NO completion and spends nothing.\n" +
			"--deep qualifies a self-hosted OpenAI-compatible model with three requests capped at 64 output tokens each; it can incur usage.\n\n" +
			"Three outcomes, and they are not the same question: `ok` means the provider answered\n" +
			"and listed its models; `refused` means the provider answered and rejected this\n" +
			"credential; `unreachable` means no answer was obtained, which is not a verdict about\n" +
			"the credential at all.\n\n" +
			"THE EXIT CODE CARRIES THAT OUTCOME, so a first-hour script does not have to read\n" +
			"prose: 0 when the provider accepted the credential, 7 when it REFUSED it (the\n" +
			"command worked and the answer is bad), and 8 when the endpoint could not be\n" +
			"reached (no verdict about the credential — never read that as clean). The same\n" +
			"outcome is the `probe_state` field of `-o json`. With --deep, exit 7 also means\n" +
			"the provider answered but a required capability was not observed.",
		Example: "  olivares provider test prv_01J8ABCDEF",
		Args:    exactRef("provider-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			ref, err := cfg.providerRefOf(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			suffix := "/" + ref + "/test"
			if deep {
				suffix += "?deep=true"
			}
			return providerPointCall(cmd, &cfg, "POST", suffix, nil, 200)
		},
	}
	cmd.Flags().BoolVar(&deep, "deep", false, "generate up to 192 output tokens to check a self-hosted model (may incur usage)")
	cfg.addFlags(cmd)
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func newProviderSetCmd() *cobra.Command {
	var cfg agentClientConfig
	var defaultModel string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "set <provider-ref>",
		Short:       "Choose the default model for new sessions on this provider",
		Long:        "Set the default model for future sessions, or pass an empty --default-model to clear it; inspect providers with olivares provider ls.",
		Example:     "  olivares provider set <provider-ref> --default-model <model>",
		Args:        exactRef("provider-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("default-model") {
				return exitcode.New(exitcode.Usage, fmt.Errorf("pass --default-model MODEL (or --default-model '' to clear it)"))
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			ref, err := cfg.providerRefOf(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return providerPointCall(cmd, &cfg, "PATCH", "/"+ref, map[string]any{"default_model": strings.TrimSpace(defaultModel)}, 200)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&defaultModel, "default-model", "", "model for new sessions; empty clears the saved default")
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func newProviderRotateCmd() *cobra.Command {
	var (
		cfg    agentClientConfig
		keyEnv string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "rotate <provider-ref>",
		Short:       "Replace a provider's credential in place",
		Long: "rotate reseals a new value under the same provider reference, so every profile bound\n" +
			"to it keeps working and the NEXT session launched uses the new credential. A session\n" +
			"already running keeps the credential it started with.\n\n" +
			"The previous connection test is cleared: a verdict measured on a credential that no\n" +
			"longer exists is not evidence about the one that replaced it.",
		Example: "  olivares provider rotate prv_01J8ABCDEF < new-key.txt",
		Args:    exactRef("provider-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			key, err := readProviderKey(cmd, keyEnv)
			if err != nil {
				return err
			}
			ref, err := cfg.providerRefOf(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return providerPointCall(cmd, &cfg, "PATCH", "/"+ref, map[string]any{"api_key": key}, 200)
		},
	}
	cfg.addFlags(cmd)
	addProviderKeyFlags(cmd, &keyEnv)
	addDeprecatedJSONFlag(cmd)
	return cmd
}

func newProviderBindCmd() *cobra.Command {
	var (
		cfg     agentClientConfig
		profile string
		unbind  bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "bind <provider-ref>",
		Short:       "Make a provider profile launch with this credential",
		Long: "bind joins a registered provider to a provider profile. From then on a session\n" +
			"launched under that profile resolves its credential from this provider, and the host's\n" +
			"own credential variables are not consulted for it.\n\n" +
			"The engine refuses a credential the profile's driver cannot read — an OpenAI key on a\n" +
			"Claude profile is a 422 that names both, not a launch that fails later.\n\n" +
			"--unbind removes the binding: new sessions on the profile use the tool's own sign-in\n" +
			"(olivares tool login <tool>). Each prints one line that says what changed.",
		Example: "  olivares provider bind prv_01J8ABCDEF --profile ppf_01J8ZZZZZZ\n" +
			"  olivares provider bind --unbind --profile ppf_01J8ZZZZZZ",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			ref := ""
			if len(args) == 1 {
				ref = args[0]
			}
			switch {
			case unbind && ref != "":
				return sessionCLIUsage("--unbind takes no provider reference: it clears whatever the profile names")
			case !unbind && ref == "":
				return sessionCLIUsage("name the provider to bind, or pass --unbind to clear the profile's binding")
			}
			if ref != "" {
				var err error
				if ref, err = cfg.providerRefOf(cmd.Context(), ref); err != nil {
					return err
				}
			}
			saved, err := bindProviderToProfile(cmd, &cfg, ref, profile)
			if err != nil {
				return err
			}
			return renderOut(cmd, func(w io.Writer) error {
				var err error
				if ref == "" {
					_, err = fmt.Fprintf(w, "Unbound %s. New sessions on this profile use the tool's own sign-in.\n", termSafe(profile))
				} else {
					_, err = fmt.Fprintf(w, "Bound %s to %s. New sessions on this profile use its credential.\n", termSafe(ref), termSafe(profile))
				}
				return err
			}, saved)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&profile, "profile", "", "provider profile reference")
	cmd.Flags().BoolVar(&unbind, "unbind", false, "clear the profile's binding instead of setting one")
	_ = cmd.MarkFlagRequired("profile")
	addDeprecatedJSONFlag(cmd)
	return cmd
}

// bindProviderToProfile patches the profile's provider_record_ref. An empty ref
// unbinds, which is why the caller and not this function decides what empty means.
// The profile's auth_source moves with it (first-hour check): bound, the engine injects the
// key (managed_injection); unbound, the tool's own login applies again. Setting only
// the record left the profile on the own login, so the key was never opened.
func bindProviderToProfile(cmd *cobra.Command, cfg *agentClientConfig, providerRef, profileRef string) (map[string]any, error) {
	if strings.TrimSpace(profileRef) == "" {
		return nil, sessionCLIUsage("--profile is required to bind a provider")
	}
	authSource := "managed_injection"
	if providerRef == "" {
		authSource = "provider_account_home"
	}
	status, b, err := cfg.do(cmd.Context(), "PATCH",
		"/v1/m/sessions/provider-profiles/"+profileRef,
		map[string]any{"provider_record_ref": providerRef, "auth_source": authSource})
	if err != nil {
		return nil, err
	}
	if status != 200 {
		return nil, httpErr(status, b)
	}
	// The engine answers with the profile as saved; -o json prints it.
	saved := map[string]any{}
	if err := json.Unmarshal(b, &saved); err != nil {
		return nil, err
	}
	return saved, nil
}

func newProviderRemoveCmd() *cobra.Command {
	var (
		cfg agentClientConfig
		yes bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <provider-ref>",
		Aliases:     []string{"revoke"},
		Short:       "Withdraw a provider credential for good",
		Long: "rm destroys the sealed credential and marks the provider revoked. It is irreversible\n" +
			"for that reference.\n\n" +
			"The record itself is KEPT, and so is every profile binding that names it: a session\n" +
			"launched under such a profile is then refused by name, which an operator can act on.\n" +
			"A binding that silently vanished would present as a profile nobody had configured.\n\n" +
			"The credential is not revoked at the provider. Do that in the provider's own console.",
		Example: "  olivares provider rm prv_01J8ABCDEF --yes",
		Args:    exactRef("provider-ref"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return sessionCLIUsage("this destroys the sealed credential and cannot be undone: pass --yes")
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			ref, err := cfg.providerRefOf(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return providerPointCall(cmd, &cfg, "POST", "/"+ref+"/revoke", nil, 200)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the irreversible withdrawal")
	addDeprecatedJSONFlag(cmd)
	return cmd
}

// providerPointCall performs one request against a single provider and renders the
// record it answered with.
func providerPointCall(cmd *cobra.Command, cfg *agentClientConfig, method, suffix string, body any, want int) error {
	status, b, err := cfg.do(cmd.Context(), method, providersPath+suffix, body, want)
	if err != nil {
		return err
	}
	if status != want {
		return httpErr(status, b)
	}
	var rec map[string]any
	if uerr := json.Unmarshal(b, &rec); uerr != nil {
		return uerr
	}
	if rerr := renderOut(cmd, func(w io.Writer) error {
		return printProviderRecord(w, rec, "")
	}, rec); rerr != nil {
		return rerr
	}
	// The connection test's VERDICT leaves through the exit code as well as the
	// prose. Only the test verb: `get` and `ls` show the last recorded probe of a
	// provider they were asked to display, and reading a stored refusal is not the
	// same act as measuring one.
	if strings.HasSuffix(strings.SplitN(suffix, "?", 2)[0], "/test") {
		if strings.Contains(suffix, "?deep=true") {
			if str(rec, "probe_state") == "ok" {
				c, ok := rec["capabilities"].(map[string]any)
				if !ok {
					return exitcode.New(exitcode.Indeterminate, nil)
				}
				if c["tools"] != true || c["streaming"] != true || c["usage"] != true {
					return exitcode.New(exitcode.Degraded, nil)
				}
			}
		}
		return probeExit(rec)
	}
	return nil
}

// probeExit turns a connection test's outcome into the CLI's exit contract.
//
// ⛔ MEASURED 2026-09-18. A REFUSED credential exited 0, exactly
// as an accepted one did. The prose was right — *"the provider REFUSED this
// credential — replace it (the endpoint was reachable)"* — and a script cannot
// read prose: nothing but that sentence distinguished a good credential from a
// rejected one, so the next step in a first-hour script was to bind a credential
// the provider had already thrown out.
//
// ⚠ AND ONE HALF OF THAT DEFECT IS RETRACTED HERE, because it is worth being
// precise about what was missing: `-o json` DID carry a machine-readable outcome
// all along, as `probe_state`. The harness grepped for three other spellings
// (`outcome`, `connection`, `result`) and reported the field as absent. What was
// genuinely missing is this function — the exit code — and no field is renamed to
// pretend otherwise.
//
// The two non-zero codes are different answers on purpose (see exitcode's own
// documentation): 7 is a measured bad verdict about the subject — the command ran
// and the provider said no — and 8 is the absence of a verdict, which a fleet
// sweep must never read as clean.
func probeExit(rec map[string]any) error {
	switch str(rec, "probe_state") {
	case "ok":
		return nil
	case "refused":
		return exitcode.New(exitcode.Degraded, nil)
	case "unreachable":
		return exitcode.New(exitcode.Indeterminate, nil)
	default:
		// A test that recorded no state at all did not measure anything, and an
		// unmeasured credential is not a working one.
		return exitcode.New(exitcode.Indeterminate, nil)
	}
}

// probeSentence turns the stored probe columns into one line an operator can act
// on. "never tested" is its own answer and never reads as a failure.
func probeSentence(rec map[string]any) string {
	if str(rec, "kind") == "ollama" {
		// It holds no credential, so its test is never about one.
		switch {
		case ollamaHasNoModel(rec):
			return "tested: Ollama answered, but it has no model yet"
		case str(rec, "probe_state") == "ok":
			return "tested: Ollama answered and listed its models"
		case str(rec, "probe_state") == "refused":
			return "tested: the endpoint REFUSED the request — check its access settings"
		case str(rec, "probe_state") == "unreachable":
			return "tested: Ollama did not answer — check that it runs, and its address"
		}
	}
	switch str(rec, "probe_state") {
	case "ok":
		return "tested: the provider answered and accepted this credential"
	case "refused":
		return "tested: the provider REFUSED this credential — replace it (the endpoint was reachable)"
	case "unreachable":
		return "tested: the endpoint could not be reached — this says nothing about the credential"
	default:
		return "not tested yet: run `olivares provider test <provider-ref>`"
	}
}

// ollamaHasNoModel is an Ollama that answers with no model downloaded: no session can
// start on it yet.
func ollamaHasNoModel(rec map[string]any) bool {
	models, _ := rec["models"].([]any)
	return str(rec, "kind") == "ollama" && str(rec, "probe_state") == "ok" && len(models) == 0
}

// probeRole colors a provider's connection cell by what the probe measured.
//
// "never tested" is RoleNone and not RoleWarn on purpose: an operator who has just
// registered a provider has done nothing wrong, and a yellow cell on every fresh
// record teaches them that yellow means "new".
func probeRole(state string) termrender.Role {
	switch state {
	case "ok":
		return termrender.RoleOK
	case "refused":
		return termrender.RoleFail
	case "unreachable":
		return termrender.RoleWarn
	default:
		return termrender.RoleNone
	}
}

// providerRecordFields is the record's DATA, separate from the writing of it. The
// split is what lets one test compare the plain and the colored form of the same
// block: a renderer built for a buffer never colors, so a property about color
// cannot be asserted through a function that owns its own renderer.
func providerRecordFields(rec map[string]any, boundProfile string) []termrender.Field {
	fields := []termrender.Field{
		{Key: "provider", Value: str(rec, "provider_ref")},
		{Key: "name", Value: str(rec, "display_name")},
		{Key: "kind", Value: str(rec, "kind")},
	}
	if base := str(rec, "base_url"); base != "" {
		fields = append(fields, termrender.Field{Key: "endpoint", Value: base})
	}
	if service := str(rec, "service"); service != "" {
		fields = append(fields, termrender.Field{Key: "service", Value: service}, termrender.Field{Key: "version", Value: fmt.Sprint(rec["version"])})
	}
	fields = append(fields,
		termrender.Field{Key: "key", Value: str(rec, "key_hint")},
		termrender.Field{Key: "state", Value: str(rec, "state")},
		termrender.Field{Key: "connection", Value: probeSentence(rec), Role: probeRole(str(rec, "probe_state"))},
	)
	if _, exists := rec["default_model"]; exists {
		fields = append(fields, termrender.Field{Key: "default model", Value: str(rec, "default_model")})
	}
	if detail := str(rec, "probe_detail"); detail != "" {
		fields = append(fields, termrender.Field{Key: "detail", Value: detail})
	}
	if models, ok := rec["models"].([]any); ok && len(models) > 0 {
		names := make([]string, 0, len(models))
		for _, m := range models {
			if s, ok := m.(string); ok {
				names = append(names, s)
			}
		}
		fields = append(fields, termrender.Field{
			Key:   "models",
			Value: fmt.Sprintf("%d (%s)", len(names), strings.Join(firstN(names, 5), ", ")),
		})
	}
	if c, ok := rec["capabilities"].(map[string]any); ok {
		fields = append(fields, termrender.Field{Key: "tested model", Value: str(c, "model")})
		for _, key := range []string{"tools", "streaming", "usage"} {
			value := "no"
			if c[key] == true {
				value = "yes"
			}
			fields = append(fields, termrender.Field{Key: key, Value: value})
		}
		context := "unknown"
		if n, ok := c["max_context"].(float64); ok && n > 0 {
			context = fmt.Sprintf("%.0f (server-advertised)", n)
		}
		fields = append(fields, termrender.Field{Key: "max_context", Value: context})
		if detail := str(c, "detail"); detail != "" {
			fields = append(fields, termrender.Field{Key: "capability detail", Value: detail})
		}
	}
	if boundProfile != "" {
		fields = append(fields, termrender.Field{Key: "bound to", Value: boundProfile})
	}
	return fields
}

func printProviderRecord(w io.Writer, rec map[string]any, boundProfile string) error {
	r := renderTo(w)
	r.Fields(providerRecordFields(rec, boundProfile))
	// The next action, named. A screen that ends here is the screen the provider
	// verbs exist to remove — and the action has to be the one that FIXES what this
	// screen just reported.
	//
	// ⛔ MEASURED, the smaller half of the same defect: after naming a refusal, this
	// screen offered `provider bind`. It walked the operator into binding the
	// credential the provider had just rejected, which is the one step that cannot
	// help. The next command is now chosen by the probe's outcome.
	ref := str(rec, "provider_ref")
	if str(rec, "state") != "active" {
		return nil
	}
	if str(rec, "kind") == "ollama" && str(rec, "probe_state") != "" {
		r.Blank()
		switch {
		case ollamaHasNoModel(rec):
			r.Next("olivares provider test " + ref + "   (first download a model where Ollama runs: ollama pull <model>)")
		case str(rec, "probe_state") == "ok":
			r.Next("olivares agent deploy opencode --provider " + ref)
		default:
			r.Next("olivares provider test " + ref + "   (again, once Ollama answers)")
		}
		return nil
	}
	switch str(rec, "probe_state") {
	case "":
		r.Blank()
		r.Next("olivares provider test " + ref)
	case "refused":
		r.Blank()
		r.Next("olivares provider rotate " + ref + " < new-key.txt   (the provider rejected this credential; replace the value)")
	case "unreachable":
		r.Blank()
		r.Next("olivares provider test " + ref + "   (the endpoint was not reachable; nothing is known about the credential yet)")
	default:
		if boundProfile == "" {
			r.Blank()
			if !modelprovider.NativeService(str(rec, "service")) {
				r.Next("Use this service with a governed text execution profile.")
			} else {
				r.Next("olivares provider bind " + ref + " --profile <provider-profile-ref>")
			}
		}
	}
	return nil
}

func providerTable(items []map[string]any) termrender.Table {
	t := termrender.Table{
		Header: []string{"provider", "name", "kind", "key", "state", "connection"},
		Empty:  "No providers registered.",
	}
	for _, rec := range items {
		connection := str(rec, "probe_state")
		if connection == "" {
			connection = "not tested"
		}
		t.Marks = append(t.Marks, providerMark(str(rec, "display_name"), str(rec, "kind")))
		t.Rows = append(t.Rows, []string{
			str(rec, "provider_ref"), str(rec, "display_name"), str(rec, "kind"),
			str(rec, "key_hint"), str(rec, "state"), connection,
		})
		t.Roles = append(t.Roles, []termrender.Role{
			termrender.RoleNone, termrender.RoleNone, termrender.RoleNone,
			termrender.RoleNone, termrender.RoleNone, probeRole(str(rec, "probe_state")),
		})
	}
	return t
}

func printProviderTable(w io.Writer, items []map[string]any) error {
	r := renderTo(w)
	r.Table(providerTable(items))
	if len(items) == 0 {
		r.Next("olivares provider add --kind anthropic --name \"Anthropic\" < key.txt")
	}
	return nil
}

func firstN(in []string, n int) []string {
	if len(in) <= n {
		return in
	}
	return append(append([]string(nil), in[:n]...), "…")
}
