// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "github.com/spf13/cobra"

// Each optional client registers its constructor only in builds that carry it.
var optionalRootCommands []func() *cobra.Command

// communityRootCommands are the root commands only an Olivares AI Community build registers: a
// paid build registers its own of the same name (thisEdition.rootCommands).
var communityRootCommands []func() *cobra.Command
