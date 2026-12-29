// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
)

const ownVendorKeysPath = "/v1/m/sessions/providers/mine"

func formatOwnKeyHint(hint string) string {
	hint = strings.TrimSpace(hint)
	if hint != "" && !strings.HasPrefix(hint, "…") {
		return "…" + hint
	}
	return hint
}

// newProviderMineCmd mounts `olivares provider mine`, allowing any user with
// session-launch rights (including built-in role member inside or outside a
// department) to manage their own personal API keys for server-known vendors.
func newProviderMineCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "mine",
		Short:       "Manage your own personal API keys for known cloud vendors",
		Long: "mine manages personal API keys that belong strictly to your own account.\n" +
			"No other person or administrator can read, list, or launch sessions with your personal key,\n" +
			"and the engine never returns or prints a key value after saving it.\n\n" +
			"Members may add, replace, test, and remove personal keys for known vendors\n" +
			"(anthropic, openai, xai, gemini, and non-local presets listed by `olivares provider mine vendors`).\n" +
			"Custom or local endpoints require sessions:provider:write.",
		Example: "  olivares provider mine vendors\n" +
			"  olivares provider mine add --kind anthropic --name \"My Anthropic\" < key.txt\n" +
			"  olivares provider mine add --preset deepseek-anthropic < key.txt\n" +
			"  olivares provider mine ls\n" +
			"  olivares provider mine rotate prv_01J8... < new-key.txt\n" +
			"  olivares provider mine rm prv_01J8... --yes",
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(
		newProviderMineVendorsCmd(),
		newProviderMineListCmd(),
		newProviderMineAddCmd(),
		newProviderMineRotateCmd(),
		newProviderMineTestCmd(),
		newProviderMineRemoveCmd(),
	)
	return cmd
}

func newProviderMineVendorsCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "vendors",
		Aliases:     []string{"presets"},
		Short:       "List server-known cloud vendors eligible for personal API keys",
		Long: "vendors lists the cloud vendors and presets that the engine admits for personal API keys,\n" +
			"together with the --kind or --preset flag to pass to `olivares provider mine add`.",
		Example: "  olivares provider mine vendors",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodGet, ownVendorKeysPath+"/vendors", nil, http.StatusOK)
			if err != nil {
				return err
			}
			if outputIsJSON(cmd) {
				_, err = cmd.OutOrStdout().Write(append(b, '\n'))
				return err
			}
			var out struct {
				Items []struct {
					Ref    string `json:"ref"`
					Title  string `json:"title"`
					Kind   string `json:"kind"`
					Preset string `json:"preset"`
				} `json:"items"`
				Policy struct {
					Allowed bool   `json:"allowed"`
					Rule    string `json:"rule"`
				} `json:"policy"`
			}
			if err := json.Unmarshal(b, &out); err != nil {
				return err
			}
			if !out.Policy.Allowed {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Note: personal vendor API keys are currently disabled by organization rule %q.\n", out.Policy.Rule)
			}
			rows := make([][]string, 0, len(out.Items))
			for _, item := range out.Items {
				flagHint := "--kind " + item.Ref
				if item.Preset != "" {
					flagHint = "--preset " + item.Preset
				}
				rows = append(rows, []string{item.Ref, item.Title, item.Kind, flagHint})
			}
			r := renderTo(cmd.OutOrStdout())
			r.Table(termrender.Table{
				Header: []string{"VENDOR", "NAME", "KIND", "ADD WITH"},
				Rows:   rows,
				Empty:  "No known vendors available.",
			})
			return nil
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

func newProviderMineListCmd() *cobra.Command {
	var (
		cfg         agentClientConfig
		state, kind string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List your own personal vendor API keys",
		Long: "ls lists the personal vendor API keys owned by your account, including each key's\n" +
			"reference, vendor, display label, masked hint, state, and latest probe result.",
		Example: "  olivares provider mine ls\n" +
			"  olivares provider mine ls --kind anthropic --state active",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			q := url.Values{}
			if strings.TrimSpace(state) != "" {
				q.Set("state", strings.TrimSpace(state))
			}
			if strings.TrimSpace(kind) != "" {
				q.Set("kind", strings.TrimSpace(kind))
			}
			path := ownVendorKeysPath
			if enc := q.Encode(); enc != "" {
				path += "?" + enc
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodGet, path, nil, http.StatusOK)
			if err != nil {
				return err
			}
			if outputIsJSON(cmd) {
				_, err = cmd.OutOrStdout().Write(append(b, '\n'))
				return err
			}
			var out struct {
				Items []struct {
					ProviderRef string `json:"provider_ref"`
					Kind        string `json:"kind"`
					Service     string `json:"service"`
					DisplayName string `json:"display_name"`
					KeyHint     string `json:"key_hint"`
					State       string `json:"state"`
					ProbeState  string `json:"probe_state"`
				} `json:"items"`
			}
			if err := json.Unmarshal(b, &out); err != nil {
				return err
			}
			rows := make([][]string, 0, len(out.Items))
			for _, item := range out.Items {
				vendor := item.Kind
				if item.Service != "" {
					vendor = item.Service
				}
				hint := formatOwnKeyHint(item.KeyHint)
				rows = append(rows, []string{item.ProviderRef, vendor, item.DisplayName, hint, item.State, item.ProbeState})
			}
			r := renderTo(cmd.OutOrStdout())
			r.Table(termrender.Table{
				Header: []string{"REF", "VENDOR", "NAME", "HINT", "STATE", "PROBE"},
				Rows:   rows,
				Empty:  "No personal vendor API keys registered.",
			})
			return nil
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&state, "state", "", "filter by state (active, disabled, revoked)")
	cmd.Flags().StringVar(&kind, "kind", "", "filter by provider kind")
	return cmd
}

func newProviderMineAddCmd() *cobra.Command {
	var (
		cfg          agentClientConfig
		kind         string
		preset       string
		name         string
		baseURL      string
		defaultModel string
		keyEnv       string
		noTest       bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "add",
		Short:       "Add a personal API key for a known vendor (reads key from stdin or --key-env)",
		Long: "add registers a personal vendor API key on your account, reading the secret from stdin\n" +
			"or from the environment variable named by --key-env. Unless --no-test is set, the engine\n" +
			"probes the vendor after saving the key and never returns the secret again.",
		Example: "  olivares provider mine add --kind anthropic --name \"My Anthropic\" < key.txt\n" +
			"  olivares provider mine add --preset deepseek-anthropic --key-env DEEPSEEK_API_KEY",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			key, err := readProviderKey(cmd, keyEnv)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"api_key": key,
			}
			if strings.TrimSpace(kind) != "" {
				payload["kind"] = strings.TrimSpace(kind)
			}
			if strings.TrimSpace(preset) != "" {
				payload["preset"] = strings.TrimSpace(preset)
			}
			if strings.TrimSpace(name) != "" {
				payload["display_name"] = strings.TrimSpace(name)
			}
			if strings.TrimSpace(baseURL) != "" {
				payload["base_url"] = strings.TrimSpace(baseURL)
			}
			if cmd.Flags().Changed("default-model") {
				payload["default_model"] = strings.TrimSpace(defaultModel)
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodPost, ownVendorKeysPath, payload, http.StatusCreated)
			if err != nil {
				return err
			}
			var created map[string]any
			if err := json.Unmarshal(b, &created); err != nil {
				return err
			}
			ref, _ := created["provider_ref"].(string)
			if !noTest && ref != "" {
				if _, tb, terr := cfg.do(cmd.Context(), http.MethodPost, ownVendorKeysPath+"/"+url.PathEscape(ref)+"/test", nil, http.StatusOK); terr == nil {
					b = tb
					_ = json.Unmarshal(tb, &created)
				}
			}
			if outputIsJSON(cmd) {
				_, err = cmd.OutOrStdout().Write(append(b, '\n'))
				return err
			}
			hint, _ := created["key_hint"].(string)
			disp, _ := created["display_name"].(string)
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Added personal key %s (%s, %s)\n", ref, disp, formatOwnKeyHint(hint))
			return err
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&kind, "kind", "", "known vendor kind (anthropic, openai, xai, gemini)")
	cmd.Flags().StringVar(&preset, "preset", "", "known vendor preset ref (see 'olivares provider mine vendors')")
	cmd.Flags().StringVar(&name, "name", "", "display label for your personal key")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "custom endpoint URL (requires sessions:provider:write)")
	cmd.Flags().StringVar(&defaultModel, "default-model", "", "optional preferred default model")
	cmd.Flags().StringVar(&keyEnv, "key-env", "", "environment variable holding the API key (otherwise read from stdin)")
	cmd.Flags().BoolVar(&noTest, "no-test", false, "skip probing the vendor after saving the key")
	return cmd
}

func newProviderMineRotateCmd() *cobra.Command {
	var (
		cfg    agentClientConfig
		name   string
		keyEnv string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "rotate <provider-ref>",
		Aliases:     []string{"replace"},
		Short:       "Replace the secret of one of your personal vendor API keys",
		Long: "rotate replaces the stored API key secret for one of your personal vendor keys,\n" +
			"reading the new key from stdin or from --key-env, and optionally updates its display name.",
		Example: "  olivares provider mine rotate prv_01J8... < new-key.txt\n" +
			"  olivares provider mine rotate prv_01J8... --key-env ANTHROPIC_API_KEY",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			key, err := readProviderKey(cmd, keyEnv)
			if err != nil {
				return err
			}
			payload := map[string]any{"api_key": key}
			if cmd.Flags().Changed("name") {
				payload["display_name"] = strings.TrimSpace(name)
			}
			ref := strings.TrimSpace(args[0])
			_, b, err := cfg.do(cmd.Context(), http.MethodPatch, ownVendorKeysPath+"/"+url.PathEscape(ref), payload, http.StatusOK)
			if err != nil {
				return err
			}
			if outputIsJSON(cmd) {
				_, err = cmd.OutOrStdout().Write(append(b, '\n'))
				return err
			}
			var updated map[string]any
			_ = json.Unmarshal(b, &updated)
			hint, _ := updated["key_hint"].(string)
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Replaced personal key %s (%s)\n", ref, formatOwnKeyHint(hint))
			return err
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&name, "name", "", "optional updated display name")
	cmd.Flags().StringVar(&keyEnv, "key-env", "", "environment variable holding the replacement API key (otherwise read from stdin)")
	return cmd
}

func newProviderMineTestCmd() *cobra.Command {
	var (
		cfg  agentClientConfig
		deep bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "test <provider-ref>",
		Short:       "Test one of your personal vendor API keys",
		Long: "test asks the engine to probe one of your personal vendor API keys against its vendor\n" +
			"endpoint and report the resulting probe state.\n" +
			"--deep also qualifies the default model of a self-hosted OpenAI-compatible endpoint; it is\n" +
			"refused for known cloud vendors and can incur usage.",
		Example: "  olivares provider mine test prv_01J8...",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			ref := strings.TrimSpace(args[0])
			path := ownVendorKeysPath + "/" + url.PathEscape(ref) + "/test"
			if deep {
				path += "?deep=true"
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodPost, path, nil, http.StatusOK)
			if err != nil {
				return err
			}
			if outputIsJSON(cmd) {
				_, err = cmd.OutOrStdout().Write(append(b, '\n'))
				return err
			}
			var res map[string]any
			_ = json.Unmarshal(b, &res)
			probe, _ := res["probe_state"].(string)
			detail, _ := res["probe_detail"].(string)
			if detail != "" {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s (%s)\n", ref, probe, detail)
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", ref, probe)
			return err
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&deep, "deep", false, "also qualify the default model of a self-hosted OpenAI-compatible endpoint; it can incur usage")
	return cmd
}

func newProviderMineRemoveCmd() *cobra.Command {
	var (
		cfg agentClientConfig
		yes bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <provider-ref>",
		Aliases:     []string{"remove", "revoke"},
		Short:       "Permanently remove one of your personal vendor API keys",
		Long: "rm destroys the engine's sealed copy of one of your personal vendor API keys and marks its\n" +
			"record revoked. It cannot be undone; the record stays in `olivares provider mine ls`.\n" +
			"The key is not revoked at the vendor, where it works until you revoke it: do that in the\n" +
			"vendor's own console.\n" +
			"Pass --yes to confirm.",
		Example: "  olivares provider mine rm prv_01J8... --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return exitcode.New(exitcode.Usage, errors.New("removing a personal vendor API key is permanent; pass --yes to confirm"))
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			ref := strings.TrimSpace(args[0])
			_, b, err := cfg.do(cmd.Context(), http.MethodDelete, ownVendorKeysPath+"/"+url.PathEscape(ref), nil, http.StatusOK)
			if err != nil {
				return err
			}
			if outputIsJSON(cmd) {
				_, err = cmd.OutOrStdout().Write(append(b, '\n'))
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed personal key %s\n", ref)
			return err
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm that the sealed copy of this key is destroyed for good")
	return cmd
}
