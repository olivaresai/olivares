// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// `olivares agent workspace remote {show|set|rm}` is the CLI door to a registered
// folder's own remote: where its sessions' Changes publish. The credential is
// read only from a file or standard input, never from argv, and is never printed.

func newWorkspaceRemoteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "remote",
		Short:       "Show, set or remove a folder's own remote (where its Changes publish)",
		Long: "remote is where the sessions of a registered folder publish their Changes: the push, and\n" +
			"the pull request on a forge (GitHub, GitLab, Gitea, Forgejo); a plain Git server takes the\n" +
			"push only. Its registrar sets it: the person of their own folder, an administrator of\n" +
			"folders for a shared one. The token is sealed in the server and never shown again.",
		Example: "  olivares agent workspace remote show ws-123\n" +
			"  olivares agent workspace remote set ws-123 --remote https://git.example.com/team/app.git --kind gitea --credential-file ./token\n" +
			"  olivares agent workspace remote rm ws-123",
	}
	cmd.AddCommand(newWorkspaceRemoteShowCmd(), newWorkspaceRemoteSetCmd(), newWorkspaceRemoteRmCmd())
	return cmd
}

func remotePath(ref string) string {
	return "/v1/m/sessions/workspaces/" + url.PathEscape(ref) + "/remote"
}

func printWorkspaceRemote(cmd *cobra.Command, b []byte) error {
	var r map[string]any
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		if str(r, "remote") == "" {
			_, err := fmt.Fprintf(out, "folder %s has no remote\n", str(r, "workspace_ref"))
			return err
		}
		_, err := fmt.Fprintf(out, "folder %s publishes to %s (%s), pull requests into %s\n",
			str(r, "workspace_ref"), str(r, "remote"), str(r, "kind"), str(r, "base"))
		return err
	}, json.RawMessage(b))
}

func newWorkspaceRemoteShowCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "show <ref>",
		Short:       "Show a folder's remote (never its credential)",
		Long: "show prints where the folder's sessions publish their Changes: the remote, its kind and the\n" +
			"branch a pull request goes into, or that the folder has none. It never prints the token. Whoever\n" +
			"may read the folder reads its remote, and an administrator of folders reads any folder's; with\n" +
			"-o json the answer also says whether you may set it (can_set).",
		Example: "  olivares agent workspace remote show ws-123\n" +
			"  olivares agent workspace remote show ws-123 -o json",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeWorkspaces,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodGet, remotePath(args[0]), nil, http.StatusOK)
			if err != nil {
				return err
			}
			return printWorkspaceRemote(cmd, b)
		},
	}
	cfg.addFlags(cmd)
	return cmd
}

func newWorkspaceRemoteSetCmd() *cobra.Command {
	var (
		cfg                agentClientConfig
		remote, kind, base string
		credentialFile     string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "set <ref>",
		Short:       "Set a folder's remote and the token the server publishes with",
		Long: "set records the folder's remote: where its sessions' Changes are pushed and, on a forge (--kind\n" +
			"github, gitlab, gitea or forgejo), where the pull request into --base is opened; --kind git is a\n" +
			"plain Git server that takes the push only. The token is read from --credential-file (- reads\n" +
			"standard input), never from an argument, and must belong to an account that may push to the\n" +
			"repository; for --kind git it is <user>:<token or password>. The server seals it and never shows\n" +
			"it again. Only the folder's registrar sets it: the person of their own folder, an administrator\n" +
			"of folders for a folder with no person.",
		Example: "  olivares agent workspace remote set ws-123 --remote https://github.com/team/app.git --kind github --credential-file ./token\n" +
			"  printf '%s' \"$GIT_TOKEN\" | olivares agent workspace remote set ws-123 --remote https://git.example.com/team/app.git --kind gitea --base develop --credential-file -",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeWorkspaces,
		RunE: func(cmd *cobra.Command, args []string) error {
			if credentialFile == "" {
				return sentence(exitcode.Usage, "--credential-file is required: the token of an account that may push to the repository (- reads standard input).")
			}
			raw, err := readSecretValue(cmd, "", credentialFile)
			if err != nil {
				return exitcode.New(exitcode.Usage, fmt.Errorf("read --credential-file %s: %w", credentialFile, err))
			}
			credential := strings.TrimSpace(raw)
			if credential == "" {
				return sentence(exitcode.Usage, "--credential-file %s holds no token.", credentialFile)
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodPut, remotePath(args[0]),
				map[string]any{"remote": remote, "kind": kind, "base": base, "credential": credential}, http.StatusOK)
			if err != nil {
				return redactCoded(err, credential)
			}
			return printWorkspaceRemote(cmd, b)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&remote, "remote", "", "the repository's https address, such as https://git.example.com/team/app.git")
	cmd.Flags().StringVar(&kind, "kind", "git", "the remote's server: github, gitlab, gitea, forgejo or git (push only)")
	cmd.Flags().StringVar(&base, "base", "main", "the branch a pull request goes into")
	cmd.Flags().StringVar(&credentialFile, "credential-file", "", "read the token from a file, or - for stdin (for --kind git: <user>:<token or password>)")
	_ = cmd.RegisterFlagCompletionFunc("kind", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return []string{"github", "gitlab", "gitea", "forgejo", "git"}, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func newWorkspaceRemoteRmCmd() *cobra.Command {
	var cfg agentClientConfig
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <ref>",
		Short:       "Remove a folder's remote and destroy its sealed token",
		Long: "rm removes the folder's remote and destroys the sealed token it was set with. The folder's\n" +
			"registrar removes it, and an administrator of folders removes any folder's.",
		Example:           "  olivares agent workspace remote rm ws-123",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeWorkspaces,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodDelete, remotePath(args[0]), nil, http.StatusOK)
			if err != nil {
				return err
			}
			return printWorkspaceRemote(cmd, b)
		},
	}
	cfg.addFlags(cmd)
	return cmd
}
