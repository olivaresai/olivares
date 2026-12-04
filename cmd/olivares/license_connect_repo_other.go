// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package main

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

type repoHost struct{}

type repoFormat struct{ verb string }

var liveRepoHost = func() repoHost { return repoHost{} }

func aptRepoFormat() repoFormat { return repoFormat{verb: "apt-refresh"} }

func dnfRepoFormat() repoFormat { return repoFormat{verb: "dnf-refresh"} }

// installEntitledRepository refuses where APT and DNF do not run.
func installEntitledRepository(_ *cobra.Command, f repoFormat, _ string, _ repoHost) error {
	return exitcode.New(exitcode.Usage, errors.New(f.verb+" without --cycle writes APT or DNF repository files: it runs on Linux only"))
}
