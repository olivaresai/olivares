// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// drTargetSchedule is what `dr target` reads and sends back. The engine reads enabled,
// cron and retain_days on every PUT, so they are sent as read; every other setting is
// omitted, which the engine keeps. local_target has no omitempty: empty is the
// engine's own backup directory.
type drTargetSchedule struct {
	Enabled     bool   `json:"enabled"`
	Cron        string `json:"cron"`
	RetainDays  int    `json:"retain_days"`
	LocalTarget string `json:"local_target"`
}

// drTargetCmd is the CLI of the console's backup-disk setting (Backups › Schedule):
// it registers the disk Cockpit prepared and mounted as the schedule's local target.
// The engine decides who may and checks the disk; this carries the caller's session.
func drTargetCmd() *cobra.Command {
	flags := &authClientFlags{}
	var toDefault bool
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "target (<mountpoint> | --default)",
		Short:       "Register the backup disk the scheduled backups write to",
		Long: "Name the backup disk the engine's scheduled backups write to: an ext4 filesystem prepared and\n" +
			"mounted in Cockpit's Storage page at /mnt/olivares-backups/<filesystem UUID>, writable by the\n" +
			"engine's account. --default goes back to the engine's own backup directory. Bundles already\n" +
			"written stay where they are, and the schedule, retention and restore settings are kept.\n" +
			"Requires system administration and the administrative step-up, which an API token never\n" +
			"meets, whether retention is on or off; the change is recorded in the system ledger with\n" +
			"the old and new disk. The console's Backups page does the same.",
		Example: "  olivares dr target /mnt/olivares-backups/617359a8-818f-4d2d-a901-cc4b7b2911a1\n" +
			"  olivares dr target --default",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 1) == toDefault {
				return exitcode.New(exitcode.Usage, errors.New("name the mounted backup disk, or pass --default for the engine's own backup directory"))
			}
			target := ""
			if len(args) == 1 {
				target = args[0]
			}
			client := bootstrapClient{flags: flags, surface: "dr target"}
			raw, err := client.expect(cmd, http.MethodGet, "/v1/console/dr/schedule", nil, http.StatusOK)
			if err != nil {
				return err
			}
			var sched drTargetSchedule
			if err := decodeBootstrapJSON(client.surface, raw, &sched); err != nil {
				return err
			}
			if sched.LocalTarget != target {
				sched.LocalTarget = target
				raw, err = client.expect(cmd, http.MethodPut, "/v1/console/dr/schedule", sched, http.StatusOK)
				if err != nil {
					return err
				}
				if err := decodeBootstrapJSON(client.surface, raw, &sched); err != nil {
					return err
				}
			}
			return renderOut(cmd, func(out io.Writer) error {
				where := "the engine's own backup directory"
				if sched.LocalTarget != "" {
					where = termSafe(sched.LocalTarget)
				}
				_, err := fmt.Fprintf(out, "Scheduled backups write to %s.\n", where)
				return err
			}, sched)
		},
	}
	cmd.Flags().BoolVar(&toDefault, "default", false, "write the scheduled backups to the engine's own backup directory again")
	flags.addPersistent(cmd)
	return cmd
}
