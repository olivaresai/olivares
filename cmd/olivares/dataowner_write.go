// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

// writeIntoDataDir runs write, the part of cmd that writes into dataDir, so that
// what it creates there belongs to the account that owns dataDir, as the engine's own
// files do. A run by root gives it to that account; a run by another account that
// does not own dataDir is refused before write runs, naming the command that works
// (package dataowner). Every command that writes the engine's data directory directly,
// rather than through a running engine, goes through here or through dataowner itself.
func writeIntoDataDir(cmd *cobra.Command, dataDir string, write func() error, extra ...dataowner.Place) error {
	h, err := dataowner.Begin(dataDir, cmd.CommandPath()+" …", extra...)
	if err != nil {
		return err
	}
	return h.Finish(func(line string) { fmt.Fprintln(cmd.ErrOrStderr(), line) }, write())
}

// refuseDataDirWriter refuses, before cmd reads dataDir, a run that writeIntoDataDir would
// refuse later: an account other than root that does not own dataDir. Without it, a command
// that reads the data directory first (a license's trust, the installed license) stops on a
// permission error instead of naming the commands that work.
func refuseDataDirWriter(cmd *cobra.Command, dataDir string) error {
	return dataowner.Refuse(dataDir, cmd.CommandPath()+" …")
}
