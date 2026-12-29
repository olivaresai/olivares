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
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/driverfacts"
)

func toolDriver(raw string) string {
	driver := strings.ToLower(strings.TrimSpace(raw))
	if driver == "gemini" {
		return "gemini-cli"
	}
	return driver
}

func newToolRemoveCmd() *cobra.Command {
	var cfg agentClientConfig
	var version string
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "rm <tool> --version <version>", Aliases: []string{"remove"},
		Short:   "Remove an installed tool version when no session uses it",
		Long:    "Remove an installed tool version from the engine.\nRemoval is refused while a session uses that version.",
		Example: "  olivares tool rm codex --version 0.134.0",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			driver := toolDriver(args[0])
			status, b, err := cfg.do(cmd.Context(), "DELETE", agentToolsPath+"/releases", map[string]any{"driver": driver, "version": version}, http.StatusOK)
			if err != nil {
				return err
			}
			if status != http.StatusOK {
				return toolHTTPErr(status, b)
			}
			var result map[string]any
			if err := json.Unmarshal(b, &result); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, err := fmt.Fprintf(out, "Removed %s %s.\n", toolName(driver), version)
				return err
			}, result)
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&version, "version", "", "exact installed version to remove")
	_ = cmd.MarkFlagRequired("version")
	return cmd
}

func newToolPinCmd() *cobra.Command {
	var cfg agentClientConfig
	var version, workspace, agent string
	var organization, clearAll bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "pin <tool> --workspace <ref> --version <version>",
		Short:       "Select a session tool version for a workspace, an agent or the organization",
		Long: "Select an installed version for a workspace or an agent of this organization, or for\n" +
			"the whole organization: the sessions that no other selection covers, also those with no\n" +
			"workspace. An agent selection takes precedence over a workspace's, and both over the\n" +
			"organization's. Use --clear to return to the default.",
		Example: "  olivares tool pin codex --workspace <workspace-ref> --version 0.134.0\n  olivares tool pin codex --agent <agent-id> --version 0.134.0\n  olivares tool pin codex --organization --version 0.134.0\n  olivares tool pin codex --workspace <workspace-ref> --clear",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if workspace == "" && agent == "" && !organization {
				return fmt.Errorf("choose --workspace, --agent or --organization")
			}
			if organization && (workspace != "" || agent != "") {
				return fmt.Errorf("choose --organization alone, or a workspace or agent")
			}
			if (!clearAll && version == "") || (clearAll && version != "") {
				return fmt.Errorf("choose --version or --clear")
			}
			if err := cfg.resolve(); err != nil {
				return err
			}
			body := map[string]any{"tenant_id": cfg.tenant, "driver": toolDriver(args[0]), "version": version}
			if workspace != "" {
				body["workspace_ref"] = workspace
			}
			if agent != "" {
				body["agent_ref"] = agent
			}
			if organization {
				body["organization"] = true
			}
			status, b, err := cfg.do(cmd.Context(), "PUT", agentToolsPath+"/pins", body, http.StatusOK)
			if err != nil {
				return err
			}
			if status != http.StatusOK {
				return toolHTTPErr(status, b)
			}
			return renderOut(cmd, func(out io.Writer) error { _, err := fmt.Fprintln(out, "Session tool version saved."); return err }, map[string]any{"ok": true})
		},
	}
	cfg.addFlags(cmd)
	cmd.Flags().StringVar(&workspace, "workspace", "", "registered session workspace reference")
	cmd.Flags().StringVar(&agent, "agent", "", "agent ID in this organization")
	cmd.Flags().BoolVar(&organization, "organization", false, "every session of this organization that no workspace or agent selection covers")
	cmd.Flags().StringVar(&version, "version", "", "exact installed version for new and resumed sessions")
	cmd.Flags().BoolVar(&clearAll, "clear", false, "clear this version selection")
	return cmd
}

func doctorToolVersionOverrides(getenv func(string) string) []doctorCheck {
	var checks []doctorCheck
	for _, facts := range driverfacts.All() {
		if facts.RuntimeBinEnv == "" || strings.TrimSpace(getenv(facts.RuntimeBinEnv)) == "" {
			continue
		}
		checks = append(checks, doctorCheck{Name: "tool-version-override-" + facts.Key, Status: "warn", Detail: facts.RuntimeBinEnv + " overrides the tool versions stored for workspaces, agents and the organization.", Remediation: "Unset " + facts.RuntimeBinEnv + " to use the version selected in AI tools."})
	}
	return checks
}

// toolCompatibility is the compatibility state and sentence of the release a new, unpinned
// session of driver runs, with that release's version, in the launch resolver's order
// (installedSessionProgram): the newest verified install under root, as the installer
// inventory records it, else the tool its own installer left on the PATH, where that
// installation names its release (ReleaseOnDisk). Neither runs the tool. With nothing
// installed, or a release nothing names, there is none. It only informs.
func toolCompatibility(ctx context.Context, root, driver string, lookPath func(string) (string, error)) (state, note, version string) {
	in, ok, err := toolInstallEngine(ctx).LatestInstalled(ctx, root, driver)
	if err != nil {
		return "", "", ""
	}
	if ok {
		return in.Compatibility, in.CompatibilityNote, in.Version
	}
	facts, known := driverfacts.Lookup(driver)
	if !known || !facts.Session || facts.NoPATHFallback {
		return "", "", ""
	}
	program, err := lookPath(facts.Program)
	if err != nil {
		return "", "", ""
	}
	version = toolinstall.ReleaseOnDisk(driver, program)
	if state, note = facts.Compatibility(version); state == "" {
		return "", "", ""
	}
	return state, note, version
}

// doctorToolCompatibility gives one warning per session tool whose installed release is
// outside the range this release supports, carrying the sentence that names the range; a
// supported or absent tool gets no line. A session still starts on it.
func doctorToolCompatibility(ctx context.Context, dataDir string, getenv func(string) string, lookPath func(string) (string, error)) []doctorCheck {
	obs := newHostToolObserverForDataDir(dataDir, getenv)
	if obs.rootErr != nil {
		return nil
	}
	var checks []doctorCheck
	for _, facts := range driverfacts.All() {
		if !facts.Session {
			continue
		}
		if state, note, _ := toolCompatibility(ctx, obs.root, facts.Key, lookPath); state == driverfacts.CompatUnsupported {
			checks = append(checks, doctorCheck{Name: "tool-compatibility-" + facts.Key, Status: "warn", Detail: note})
		}
	}
	return checks
}
