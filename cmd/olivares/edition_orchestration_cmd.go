// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise || !addon_ids

package main

import "github.com/spf13/cobra"

// newOrchestrationCmd is the orchestration command of a build without the orchestration
// add-on: hidden, it answers every verb with the edition sentence and help with its help.
func newOrchestrationCmd() *cobra.Command {
	return &cobra.Command{
		Annotations:        map[string]string{"changes_data": "read"},
		Use:                "orchestration",
		Short:              "Orchestration requires Olivares AI Business",
		Long:               "Orchestration is an Olivares AI Business Identity & Scale feature.",
		Example:            "  olivares help orchestration",
		Hidden:             true,
		DisableFlagParsing: true,
		// DisableFlagParsing hands --help to RunE as an argument, so cobra never
		// answers it; help is answered here, and every other argument is refused.
		RunE: func(cmd *cobra.Command, args []string) error {
			if completionWantsHelp(args) {
				return cmd.Help()
			}
			return notInEdition()
		},
	}
}
