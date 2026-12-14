// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// sessionForwardedMaskPath masks the values of variables forwarded to sessions by hand
// (modules/sessions tool_files_forwarded.go).
const sessionForwardedMaskPath = "/v1/m/sessions/forwarded-variables/mask"

// forwardedMaskReport is the engine's answer: places masked, files, the files a dry run would
// touch, and the paths it could not mask.
type forwardedMaskReport struct {
	Masked   int      `json:"masked"`
	Files    int      `json:"files"`
	Touched  []string `json:"touched,omitempty"`
	Unproven []string `json:"unproven,omitempty"`
}

// newSessionMaskForwardedCmd is mask-forwarded: one POST, for an administrator.
func newSessionMaskForwardedCmd() *cobra.Command {
	var cfg agentClientConfig
	var dryRun bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "mask-forwarded <variable>...",
		Short:       "Mask the values of variables forwarded to sessions by hand in shared homes",
		Long: "mask-forwarded masks, in the files the tools keep, the present values of the named\n" +
			"variables of the engine's environment, in the homes where another person's session can run\n" +
			"after the one the value was forwarded to: profiles on the tool's own login and profiles with no\n" +
			"authorized source. A person's own profile is left as it is. Use it for variables an\n" +
			"administrator forwarded to sessions (env_allow) before this version: the engine masks at the\n" +
			"first start only what its records name. It needs tenant administration, and refuses a name\n" +
			"not in the engine's environment, a value shorter than 8 characters and a value that is an\n" +
			"absolute path. It prints how many places it masked in how many files, and every file it\n" +
			"could not mask (exit 7). --dry-run lists the files it would touch and changes nothing.\n" +
			"A secret forwarded that way should also be changed.",
		Example: "  olivares session mask-forwarded --dry-run DEPLOY_TOKEN\n" +
			"  olivares session mask-forwarded DEPLOY_TOKEN REGISTRY_PASSWORD",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodPost, sessionForwardedMaskPath,
				map[string]any{"names": args, "dry_run": dryRun}, http.StatusOK)
			if err != nil {
				return err
			}
			var report forwardedMaskReport
			if err := json.Unmarshal(b, &report); err != nil {
				return err
			}
			if err := renderOut(cmd, func(w io.Writer) error { return printForwardedMask(w, report, dryRun) }, report); err != nil {
				return err
			}
			if len(report.Unproven) > 0 {
				return sentence(exitcode.Degraded, "%d file(s) or folder(s) could not be masked; they are listed above and stay listed until a later mask proves them, and a backup names them", len(report.Unproven))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "list the files the mask would touch and change nothing")
	cfg.addFlags(cmd)
	return cmd
}

// printForwardedMask writes the report as sentences.
func printForwardedMask(w io.Writer, report forwardedMaskReport, dryRun bool) error {
	var err error
	if dryRun {
		_, err = fmt.Fprintf(w, "Would mask in %d file(s); nothing was changed.\n", report.Files)
		for _, path := range report.Touched {
			if err == nil {
				_, err = fmt.Fprintf(w, "  %s\n", path)
			}
		}
	} else {
		_, err = fmt.Fprintf(w, "Masked %d place(s) in %d file(s).\n", report.Masked, report.Files)
	}
	if err == nil && len(report.Unproven) > 0 {
		_, err = fmt.Fprintln(w, "Could not mask:")
		for _, path := range report.Unproven {
			if err == nil {
				_, err = fmt.Fprintf(w, "  %s\n", path)
			}
		}
	}
	return err
}

// sessionGiveUpMaskPath gives up the mask of a session's tool files (modules/sessions
// tool_files_giveup.go).
const sessionGiveUpMaskPath = "/v1/m/sessions/tool-file-masks/give-up"

// giveUpMaskReport is the engine's answer: what the session's account names, what stays listed,
// whether the last mask proved everything and whether the account went.
type giveUpMaskReport struct {
	Run      string   `json:"run"`
	DryRun   bool     `json:"dry_run,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Listed   []string `json:"listed,omitempty"`
	Complete bool     `json:"complete"`
	Removed  bool     `json:"removed"`
}

// newSessionGiveUpMaskCmd is give-up-mask: one POST, for an administrator.
func newSessionGiveUpMaskCmd() *cobra.Command {
	var cfg agentClientConfig
	var dryRun bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "give-up-mask <session>",
		Short:       "Give up the mask of a session's tool files that cannot complete",
		Long: "give-up-mask ends the mask of the files a session's tool kept, when it cannot complete:\n" +
			"a value the session was handed that cannot be known again, or a file the mask cannot\n" +
			"rewrite. It masks once more what can be masked with the values the session was handed,\n" +
			"keeps every file it cannot prove listed for good (a backup names it while it is there),\n" +
			"and removes the session's account with the values it kept sealed, so no later start or\n" +
			"session end tries again. Name the session's reference, or variables-forwarded-by-hand or\n" +
			"sessions-before-this-version for the masks of mask-forwarded and of the update. It needs\n" +
			"tenant administration and refuses a session that still runs. It prints the files that stay\n" +
			"listed (exit 7 when there are any). --dry-run says what it would mask and what is listed\n" +
			"now, and changes nothing. A secret such a file may hold should be changed.",
		Example: "  olivares session give-up-mask --dry-run 01JD7Q8W2N4M6P8R0T2V4X6Z8B\n" +
			"  olivares session give-up-mask variables-forwarded-by-hand",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cfg.resolve(); err != nil {
				return err
			}
			_, b, err := cfg.do(cmd.Context(), http.MethodPost, sessionGiveUpMaskPath,
				map[string]any{"run": args[0], "dry_run": dryRun}, http.StatusOK)
			if err != nil {
				return err
			}
			var report giveUpMaskReport
			if err := json.Unmarshal(b, &report); err != nil {
				return err
			}
			if err := renderOut(cmd, func(w io.Writer) error { return printGiveUpMask(w, report) }, report); err != nil {
				return err
			}
			if len(report.Listed) > 0 {
				return sentence(exitcode.Degraded, "%d file(s) or folder(s) stay listed; a backup names them while they are there", len(report.Listed))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "say what it would mask and what is listed now, and change nothing")
	cfg.addFlags(cmd)
	return cmd
}

// printGiveUpMask writes the report as sentences.
func printGiveUpMask(w io.Writer, report giveUpMaskReport) error {
	var b strings.Builder
	list := func(head string, paths []string) {
		if len(paths) == 0 {
			return
		}
		b.WriteString(head)
		for _, path := range paths {
			fmt.Fprintf(&b, "  %s\n", path)
		}
	}
	switch {
	case report.DryRun:
		fmt.Fprintf(&b, "Would mask once more %d folder(s) and file(s) of session %s, keep what it cannot prove listed for good, and remove its account; nothing was changed.\n", len(report.Paths), report.Run)
		list("", report.Paths)
		list("Listed now:\n", report.Listed)
	case report.Complete:
		fmt.Fprintf(&b, "The mask of session %s is complete; nothing stays listed.\n", report.Run)
	default:
		fmt.Fprintf(&b, "The mask of session %s was given up.\n", report.Run)
		list("These stay listed for good:\n", report.Listed)
	}
	if !report.DryRun && report.Removed {
		b.WriteString("Its account was removed, with the values it kept sealed.\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
