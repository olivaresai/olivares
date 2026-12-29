// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// cmd_agent_quick_command.go is the CLI of the prompts people save under a name: their own,
// or with --workspace those of a registered folder. The engine decides who may.

// quickCommandFlags are what every verb takes: the connection, and whose commands.
type quickCommandFlags struct {
	agentClientConfig
	workspace string
}

func (f *quickCommandFlags) add(cmd *cobra.Command) {
	f.addFlags(cmd)
	cmd.Flags().StringVar(&f.workspace, "workspace", "", "the commands shared in this registered folder (its reference, from agent workspace ls), not your own")
}

func (f *quickCommandFlags) path() string {
	if f.workspace == "" {
		return "/v1/m/sessions/quick-commands"
	}
	return "/v1/m/sessions/workspaces/" + url.PathEscape(f.workspace) + "/quick-commands"
}

// find reads the library and picks the command typed names: its id, else its name.
func (f *quickCommandFlags) find(ctx context.Context, typed string) (map[string]any, error) {
	items, err := f.listItems(ctx, f.path())
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if str(it, "id") == typed {
			return it, nil
		}
	}
	for _, it := range items {
		if strings.EqualFold(str(it, "name"), strings.TrimSpace(typed)) {
			return it, nil
		}
	}
	return nil, sentence(exitcode.NotFound, "no saved command is called %q here: olivares agent quick-command ls lists them", typed)
}

func newAgentQuickCommandCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "quick-command",
		Short:       "Save prompts under a name, for yourself or for a folder's people",
		Long: "quick-command keeps the prompts you use again. Without --workspace they are your own and\n" +
			"nobody else reads them. With --workspace <ref> they are shared in that registered folder:\n" +
			"everyone who reads the folder uses them, and who may write in it changes them.\n\n" +
			"A saved command starts nothing: show prints its prompt, and session send sends it.\n" +
			"Every change is recorded in the audit log, without the text of the prompt.",
		Example: "  olivares agent quick-command add \"Review\" \"Review the changes on this branch.\"\n" +
			"  olivares agent quick-command ls --workspace ws-123\n" +
			"  olivares agent quick-command show Review | olivares session send my-app",
	}
	cmd.AddCommand(newQuickCommandListCmd(), newQuickCommandShowCmd(), newQuickCommandAddCmd(),
		newQuickCommandUpdateCmd(), newQuickCommandRemoveCmd())
	return cmd
}

func newQuickCommandListCmd() *cobra.Command {
	var f quickCommandFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls",
		Aliases:     []string{"list"},
		Short:       "List the saved commands",
		Long:        "ls lists your own saved commands, or a folder's with --workspace: the id, the name and the first line of the prompt.",
		Example:     "  olivares agent quick-command ls\n  olivares agent quick-command ls --workspace ws-123 -o json",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := f.resolve(); err != nil {
				return err
			}
			_, b, err := f.do(cmd.Context(), http.MethodGet, f.path(), nil, http.StatusOK)
			if err != nil {
				return err
			}
			var page struct {
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(b, &page); err != nil {
				return err
			}
			return renderListOut(cmd, page.Items, "no saved commands", func(out io.Writer, it map[string]any) error {
				_, err := fmt.Fprintf(out, "%s\t%s\t%s\n", str(it, "id"), termSafe(str(it, "name")), promptSummary(str(it, "prompt")))
				return err
			}, json.RawMessage(b))
		},
	}
	f.add(cmd)
	return cmd
}

// promptSummary is the first line of a prompt, cut to what a list shows.
func promptSummary(prompt string) string {
	const most = 60
	line, rest, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	runes := []rune(strings.TrimSpace(line))
	if len(runes) > most {
		return termSafe(string(runes[:most])) + "…"
	}
	if strings.TrimSpace(rest) != "" {
		return termSafe(string(runes)) + " …"
	}
	return termSafe(string(runes))
}

func newQuickCommandShowCmd() *cobra.Command {
	var f quickCommandFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "show <id|name>",
		Short:       "Print the prompt of a saved command",
		Long: "show prints the prompt alone, so it can be sent to a session through a pipe. Characters a\n" +
			"terminal would act on are left out; -o json gives the prompt exactly as it was saved.",
		Example: "  olivares agent quick-command show Review | olivares session send my-app",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := f.resolve(); err != nil {
				return err
			}
			found, err := f.find(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, err := fmt.Fprintln(out, termSafe(str(found, "prompt")))
				return err
			}, found)
		},
	}
	f.add(cmd)
	return cmd
}

func newQuickCommandAddCmd() *cobra.Command {
	var f quickCommandFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "add <name> [prompt]",
		Short:       "Save a prompt under a name",
		Long:        "add saves a prompt. Without the prompt, or with -, it reads it from standard input.",
		Example: "  olivares agent quick-command add \"Review\" \"Review the changes on this branch.\"\n" +
			"  olivares agent quick-command add \"Release notes\" --workspace ws-123 < release-notes.md",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			prompt, err := sessionLinePayload(cmd, strings.Join(args[1:], ""))
			if err != nil {
				return err
			}
			if err := f.resolve(); err != nil {
				return err
			}
			_, b, err := f.do(cmd.Context(), http.MethodPost, f.path(), map[string]any{"name": args[0], "prompt": prompt}, http.StatusCreated)
			if err != nil {
				return err
			}
			return printQuickCommand(cmd, "Saved", b)
		},
	}
	f.add(cmd)
	return cmd
}

func newQuickCommandUpdateCmd() *cobra.Command {
	var (
		f            quickCommandFlags
		name, prompt string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "update <id|name>",
		Short:       "Change the name or the prompt of a saved command",
		Long: "update changes what is given and keeps the rest. It is refused (exit 5) when someone\n" +
			"changed the command in the meantime.",
		Example: "  olivares agent quick-command update Review --name \"Review the branch\"\n" +
			"  olivares agent quick-command update Review --prompt - < review.md",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if cmd.Flags().Changed("name") {
				body["name"] = name
			}
			if cmd.Flags().Changed("prompt") {
				body["prompt"] = prompt
				if prompt == "-" {
					text, err := sessionLinePayload(cmd, prompt)
					if err != nil {
						return err
					}
					body["prompt"] = text
				}
			}
			if len(body) == 0 {
				return sentence(exitcode.Usage, "say what to change: --name or --prompt")
			}
			if err := f.resolve(); err != nil {
				return err
			}
			found, err := f.find(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			body["version"] = found["version"]
			_, b, err := f.do(cmd.Context(), http.MethodPatch, f.path()+"/"+url.PathEscape(str(found, "id")), body, http.StatusOK)
			if err != nil {
				return err
			}
			return printQuickCommand(cmd, "Changed", b)
		},
	}
	f.add(cmd)
	cmd.Flags().StringVar(&name, "name", "", "the new name")
	cmd.Flags().StringVar(&prompt, "prompt", "", "the new prompt; - reads it from standard input")
	return cmd
}

func newQuickCommandRemoveCmd() *cobra.Command {
	var (
		f   quickCommandFlags
		yes bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <id|name>",
		Short:       "Delete a saved command",
		Long:        "rm deletes one of your saved commands, or with --workspace one of a folder's, for everyone.",
		Example:     "  olivares agent quick-command rm Review --yes",
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := f.resolve(); err != nil {
				return err
			}
			found, err := f.find(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirmDestructive(cmd, yes, fmt.Sprintf("delete the saved command %q", termSafe(str(found, "name")))); err != nil {
				return err
			}
			if _, _, err := f.do(cmd.Context(), http.MethodDelete, f.path()+"/"+url.PathEscape(str(found, "id")), nil, http.StatusNoContent); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, err := fmt.Fprintf(out, "Deleted %s.\n", termSafe(str(found, "name")))
				return err
			}, map[string]any{"id": str(found, "id"), "deleted": true})
		},
	}
	f.add(cmd)
	addYesFlag(cmd, &yes)
	return cmd
}

func printQuickCommand(cmd *cobra.Command, done string, b []byte) error {
	var saved map[string]any
	if err := json.Unmarshal(b, &saved); err != nil {
		return err
	}
	return renderOut(cmd, func(out io.Writer) error {
		_, err := fmt.Fprintf(out, "%s %s (%s).\n", done, termSafe(str(saved, "name")), str(saved, "id"))
		return err
	}, json.RawMessage(b))
}
