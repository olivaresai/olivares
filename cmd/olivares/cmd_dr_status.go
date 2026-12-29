// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/dr"
)

// drStatus is the part of the engine's backup schedule this command reads, plus
// whether every copy sits on the engine's own data disk.
type drStatus struct {
	Enabled              bool   `json:"enabled"`
	Cron                 string `json:"cron"`
	RetainDays           int    `json:"retain_days"`
	NextRun              string `json:"next_run,omitempty"`
	LastRun              string `json:"last_run,omitempty"`
	LastRunStatus        string `json:"last_run_status,omitempty"`
	LastRunError         string `json:"last_run_error,omitempty"`
	LastRunFailureReason string `json:"last_run_failure_reason,omitempty"`
	// LastRunUnknownContent and LastVerifyUnknownContent are what a backup that failed with
	// failure_reason="unknown_content" does not carry, matching `olivares dr backup` exit 7.
	LastRunUnknownContent    []string        `json:"last_run_unknown_content,omitempty"`
	VerifyCron               string          `json:"verify_cron,omitempty"`
	LastVerify               string          `json:"last_verify,omitempty"`
	LastVerifyStatus         string          `json:"last_verify_status,omitempty"`
	LastVerifyError          string          `json:"last_verify_error,omitempty"`
	LastVerifyFailureReason  string          `json:"last_verify_failure_reason,omitempty"`
	LastVerifyUnknownContent []string        `json:"last_verify_unknown_content,omitempty"`
	LocalTarget              string          `json:"local_target,omitempty"`
	Offsite                  json.RawMessage `json:"offsite,omitempty"`
	SameDisk                 bool            `json:"same_disk"`
}

func drStatusCmd() *cobra.Command {
	flags := &authClientFlags{}
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "status",
		Short:       "Show the engine's backup schedule, last backup, last restore test and where the copies are",
		Long: "Read the running engine's scheduled backups and restore tests. Every install backs\n" +
			"itself up daily and tests a restore weekly from its first start, into its own data\n" +
			"directory; this command says so when that disk holds every copy, and names the step\n" +
			"that adds an offsite one. Requires system administration.",
		Example: "  olivares dr status\n  olivares dr status -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client := bootstrapClient{flags: flags, surface: "dr status"}
			raw, err := client.expect(cmd, http.MethodGet, "/v1/console/dr/schedule", nil, http.StatusOK)
			if err != nil {
				return err
			}
			var st drStatus
			if err := decodeBootstrapJSON(client.surface, raw, &st); err != nil {
				return err
			}
			st.SameDisk = st.LocalTarget == "" && (len(st.Offsite) == 0 || string(st.Offsite) == "null")
			return renderOut(cmd, func(out io.Writer) error { return writeDRStatus(out, st) }, st)
		},
	}
	flags.addPersistent(cmd)
	return cmd
}

func writeDRStatus(out io.Writer, st drStatus) error {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
	if st.Enabled && st.Cron != "" {
		kept := "every bundle kept"
		if st.RetainDays > 0 {
			kept = fmt.Sprintf("kept %d days", st.RetainDays)
		}
		p("Backups: %s (UTC), %s; next %s\n", termSafe(st.Cron), kept, orDash(termSafe(st.NextRun)))
	} else {
		p("Backups: off\n")
	}
	p("Last backup: %s\n", drOutcome(st.LastRun, st.LastRunStatus, st.LastRunError))
	if line := drUnknownContentLine(st.LastRunUnknownContent); line != "" {
		p("  %s\n", line)
	}
	if st.VerifyCron != "" {
		last := drOutcome(st.LastVerify, st.LastVerifyStatus, st.LastVerifyError)
		if st.Enabled && st.LastRun == "" && st.LastVerify == "" {
			last += ": there is nothing to test until the first scheduled backup has run"
		}
		p("Restore test: %s (UTC); last %s\n", termSafe(st.VerifyCron), last)
		if line := drUnknownContentLine(st.LastVerifyUnknownContent); line != "" {
			p("  %s\n", line)
		}
	} else {
		p("Restore test: off\n")
	}
	if st.SameDisk {
		p("Same disk: the backups are on the engine's data disk, so losing that disk loses them.\n")
		p("Add an offsite copy: set an offsite target on the console's Backups page, or copy one bundle with `olivares dr push --in <bundle> --offsite-bucket <bucket>`; keep the recovery key off this host.\n")
	}
	return nil
}

// drUnknownContentLine names each path a bundle does not carry and what to do, in the words
// `olivares dr backup` uses with exit 7; "" when none.
func drUnknownContentLine(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	unknown := make([]dr.NotIncluded, len(paths))
	for i, p := range paths {
		unknown[i] = dr.NotIncluded{Name: filepath.Base(p), Path: p}
	}
	return termSafe(fmt.Sprintf("The bundle does not carry %s of the data directory, which no version of the server declares. %s.",
		drUnknownList(unknown), drUnknownRemedy(unknown)))
}

func drOutcome(at, status, errMsg string) string {
	switch {
	case at == "":
		return "none yet"
	case errMsg != "":
		return termSafe(fmt.Sprintf("%s %s: %s", at, status, errMsg))
	default:
		return termSafe(at + " " + status)
	}
}
