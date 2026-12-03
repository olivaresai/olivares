//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "github.com/spf13/cobra"

// Preserve published command names and flags as a hidden Business seam.
func governanceBreakGlassCmd(_ *authClientFlags) *cobra.Command {
	const availability = "Break-glass requires the Olivares AI Business edition. Community returns exit code 9 without contacting the engine."
	requiresBusiness := func(*cobra.Command, []string) error { return notInEdition() }
	root := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "breakglass", Short: "Break-glass grants (requires Olivares AI Business)",
		Long: availability, Example: "  olivares governance breakglass ls",
		Hidden: true, Args: cobra.NoArgs, RunE: requiresBusiness,
	}
	list := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "ls", Short: "List break-glass grants (requires Olivares AI Business)",
		Long: availability, Example: "  olivares governance breakglass ls",
		Aliases: []string{"list"}, Args: cobra.NoArgs, RunE: requiresBusiness,
	}
	list.Flags().String("status", "", "filter by status")
	addObservePageFlags(list, &observePageFlags{})
	root.AddCommand(list,
		&cobra.Command{
			Annotations: map[string]string{"changes_data": "read"},
			Use:         "get <grant-id>", Short: "Show a break-glass grant (requires Olivares AI Business)",
			Long: availability, Example: "  olivares governance breakglass get <grant-id>",
			Args: cobra.ExactArgs(1), RunE: requiresBusiness,
		},
		&cobra.Command{
			Annotations: map[string]string{"changes_data": "read"},
			Use:         "uses <grant-id>", Short: "Show actions under a break-glass grant (requires Olivares AI Business)",
			Long: availability, Example: "  olivares governance breakglass uses <grant-id>",
			Args: cobra.ExactArgs(1), RunE: requiresBusiness,
		})
	return root
}
