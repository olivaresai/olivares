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

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/agenttoolsapi"
)

func newToolUpdateCmd() *cobra.Command {
	cmd := toolInstallCmd(updateOwnedTool)
	cmd.Use = "update <" + strings.Join(installToolWords(), "|") + ">"
	cmd.Short = "Update an agent tool with the installer that owns it"
	cmd.Long = "Update asks the engine which installer put the tool on its host. A release Olivares AI\n" +
		"installed is updated by the verified installer; existing versions and workspace pins are\n" +
		"retained. A tool that npm, Homebrew or its vendor installed is updated in place by that\n" +
		"installer, never by a second copy beside it, and only while no session uses it.\n\n" +
		"The update succeeds only when the tool reports another version afterwards. A tool the\n" +
		"server's configuration pins, or whose installer cannot be proven, is not updated: the\n" +
		"command says why and what to run on the server (exit 5)."
	cmd.Example = "  olivares tool update codex\n  olivares tool update claude --version 2.1.261"
	return cmd
}

// updateOwnedTool updates a tool that another installer owns. It returns done=false for a
// tool the verified installer updates or installs, and for an engine older than this read.
func updateOwnedTool(cmd *cobra.Command, cfg *agentClientConfig, driver string) (string, bool, error) {
	ctx, name := cmd.Context(), toolName(driver)
	status, b, err := cfg.do(ctx, "GET", agentToolsPath+"/updates?driver="+url.QueryEscape(driver), nil,
		http.StatusOK, http.StatusBadRequest, http.StatusNotFound)
	if err != nil {
		return "", false, err
	}
	if status == http.StatusNotFound || status == http.StatusBadRequest {
		return "", false, nil // an older engine, or a name the plan refuses in its own words
	}
	if status != http.StatusOK {
		return "", false, toolHTTPErr(status, b)
	}
	var state agenttoolsapi.ToolUpdate
	if err := json.Unmarshal(b, &state); err != nil {
		return "", false, err
	}
	switch state.UpdateWith {
	case "install":
		return state.Version, false, nil
	case "owner":
	default:
		return "", true, sentence(exitcode.Conflict, "%s was not updated. %s%s", name, termSafe(state.Reason), runOnServer(state.Command))
	}
	if version := cmd.Flags().Lookup("version"); version.Changed && version.Value.String() != "latest" {
		return "", true, sentence(exitcode.Usage, "%s updates to its newest release only: %s owns this installation. Leave out --version.", name, toolOwnerName(state.Owner))
	}
	id, err := uuid.NewV7()
	if err != nil {
		return "", true, err
	}
	w := cmd.ErrOrStderr()
	fmt.Fprintf(w, "Updating %s %s with %s: %s\n", name, termSafe(state.Version), toolOwnerName(state.Owner), termSafe(state.Command))
	status, b, err = cfg.do(ctx, "POST", agentToolsPath+"/updates", map[string]any{"driver": driver, "request_id": id.String()}, http.StatusAccepted)
	if err != nil {
		return "", true, err
	}
	if status != http.StatusAccepted {
		return "", true, toolHTTPErr(status, b)
	}
	job, err := cfg.waitToolJob(ctx, b)
	if err != nil {
		return "", true, err
	}
	if job.State != "succeeded" {
		for _, line := range strings.Split(strings.TrimSpace(job.Progress), "\n") {
			fmt.Fprintln(w, "  "+termSafe(line))
		}
		return "", true, sentence(exitcode.Err, "%s", termSafe(job.failure()))
	}
	return "", true, renderOut(cmd, func(out io.Writer) error {
		_, err := fmt.Fprintf(out, "Updated %s from %s to %s.\n", name, termSafe(job.FromVersion), termSafe(job.Version))
		return err
	}, job)
}

// runOnServer is the end of a refusal that has a command for a person.
func runOnServer(command string) string {
	if command == "" {
		return ""
	}
	return " Command: " + termSafe(command)
}

func toolOwnerName(owner string) string {
	switch owner {
	case "npm":
		return "npm"
	case "homebrew":
		return "Homebrew"
	default:
		return "its vendor's updater"
	}
}
