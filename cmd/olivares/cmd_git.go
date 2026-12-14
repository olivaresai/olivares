// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// newGitCmd is "git": Git as a person's terminal on the server runs it.
func newGitCmd() *cobra.Command {
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "git",
		Short:       "Git repositories in your folders: accept one whose configuration can run programs",
		Long: "In a terminal on the server, git runs in a repository only when its configuration and hooks\n" +
			"can run no program and send no credential elsewhere, or when you accepted them exactly as they\n" +
			"are now. An agent or another person can write a repository in a folder you share; accepting it\n" +
			"is yours alone. `trust` shows a repository and accepts it.",
		Example: "  olivares git trust /srv/projects/app\n" +
			"  olivares git trust --undo /srv/projects/app",
	}
	root.AddCommand(newGitTrustCmd())
	return root
}

type cliGitTrust struct {
	Repository string   `json:"repository"`
	Digest     string   `json:"digest"`
	Reasons    []string `json:"reasons"`
	Blocked    bool     `json:"blocked"`
	Accepted   bool     `json:"accepted"`
}

func newGitTrustCmd() *cobra.Command {
	var cfg agentClientConfig
	var folder, session string
	var undo, yes bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "trust <path>",
		Short:       "Show a Git repository on the server and accept its configuration as it is now",
		Long: "trust shows the Git repository at <path>, a path on the server inside one of your folders, as a\n" +
			"terminal's git sees it: each key of its configuration that can run a program or send credentials\n" +
			"elsewhere, and each hook. Accept it, and git runs there in your terminals, its hooks from a copy\n" +
			"the server checked; any later change to its configuration or hooks ends the acceptance. It is\n" +
			"yours alone: another person's terminal still refuses it. A configuration that includes another\n" +
			"file cannot be accepted.\n\n" +
			"It finds the folder that holds <path>; --folder or --session names it instead (a session's own\n" +
			"folder). It asks before it accepts, on a terminal; --yes accepts without asking. --undo ends your\n" +
			"acceptance. Only a person signed in accepts: an API token, a session and an agent are refused,\n" +
			"and the step-up your deployment requires for a terminal applies.",
		Example: "  olivares git trust /srv/projects/app/.git\n" +
			"  olivares git trust lib --folder ws-123 --yes\n" +
			"  olivares git trust /srv/projects/app --undo",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			if folder != "" && session != "" {
				return sentence(exitcode.Usage, "Give --folder or --session, not both.")
			}
			place := ""
			switch {
			case folder != "":
				place = "/v1/m/sessions/workspaces/" + url.PathEscape(folder)
			case session != "":
				place = "/v1/m/sessions/runs/" + url.PathEscape(session)
			default:
				ref, err := gitTrustFolderOf(cmd, &cfg, args[0])
				if err != nil {
					return err
				}
				place = "/v1/m/sessions/workspaces/" + url.PathEscape(ref)
			}
			query := "?path=" + url.QueryEscape(args[0])
			if undo {
				_, b, err := cfg.do(cmd.Context(), http.MethodDelete, place+"/git-trust"+query, nil, http.StatusOK)
				if err != nil {
					return err
				}
				return printGitTrust(cmd, b, "Your acceptance of %s has ended.\n")
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodGet, place+"/git-trust"+query, nil, http.StatusOK)
			if err != nil {
				return err
			}
			var shown cliGitTrust
			if err := json.Unmarshal(b, &shown); err != nil {
				return err
			}
			switch {
			case len(shown.Reasons) == 0:
				return printGitTrust(cmd, b, "%s runs untouched: there is nothing to accept.\n")
			case shown.Blocked:
				_ = printGitTrust(cmd, b, "")
				return sentence(exitcode.Conflict, "This repository's configuration includes another file, which cannot be accepted: copy what it holds into the repository's own configuration.")
			case shown.Accepted:
				return printGitTrust(cmd, b, "You accepted %s as it is now.\n")
			}
			if !yes {
				if err := printGitTrust(cmd, b, ""); err != nil {
					return err
				}
				if !term.IsTerminal(int(os.Stdin.Fd())) {
					return sentence(exitcode.Usage, "Read the above, then accept it with --yes.")
				}
				fmt.Fprint(cmd.ErrOrStderr(), "Accept this repository as it is now? [y/N] ")
				answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
					return sentence(exitcode.Refused, "Not accepted.")
				}
			}
			_, b, err = cfg.do(cmd.Context(), http.MethodPost, place+"/git-trust", map[string]string{"path": args[0], "digest": shown.Digest}, http.StatusOK)
			if err != nil {
				return err
			}
			return printGitTrust(cmd, b, "Accepted %s as it is now: git runs there in your terminals until it changes.\n")
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&folder, "folder", "", "the folder that holds the repository (its ref)")
	cmd.Flags().StringVar(&session, "session", "", "the session whose own folder holds the repository (its ref)")
	cmd.Flags().BoolVar(&undo, "undo", false, "end your acceptance of the repository")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "accept without asking")
	return cmd
}

// gitTrustFolderOf is the ref of the folder of yours whose root holds p, the deepest one.
func gitTrustFolderOf(cmd *cobra.Command, cfg *agentClientConfig, p string) (string, error) {
	if !path.IsAbs(p) {
		return "", sentence(exitcode.Usage, "Give the repository's path on the server from its root (/...), or name its folder with --folder.")
	}
	_, b, err := cfg.do(cmd.Context(), http.MethodGet, "/v1/m/sessions/workspaces", nil, http.StatusOK)
	if err != nil {
		return "", err
	}
	var list struct {
		Items []struct {
			Ref  string `json:"workspace_ref"`
			Root string `json:"root_path"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return "", err
	}
	best, bestLen := "", -1
	clean := path.Clean(p)
	for _, w := range list.Items {
		root := path.Clean(w.Root)
		if (clean == root || strings.HasPrefix(clean, strings.TrimSuffix(root, "/")+"/")) && len(root) > bestLen {
			best, bestLen = w.Ref, len(root)
		}
	}
	if best == "" {
		return "", sentence(exitcode.NotFound, "No folder of yours holds %s. A repository in a session's own folder is named with --session <ref>.", p)
	}
	return best, nil
}

func printGitTrust(cmd *cobra.Command, raw []byte, done string) error {
	var t cliGitTrust
	if err := json.Unmarshal(raw, &t); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		if done != "" {
			_, err := fmt.Fprintf(out, done, termSafe(t.Repository))
			return err
		}
		fmt.Fprintf(out, "%s\n", termSafe(t.Repository))
		for _, r := range t.Reasons {
			fmt.Fprintf(out, "  %s\n", termSafe(r))
		}
		_, err := fmt.Fprintf(out, "Digest: %s\n", termSafe(t.Digest))
		return err
	}, json.RawMessage(raw))
}
