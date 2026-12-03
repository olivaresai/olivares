// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/cpufloor"
)

// cpuFloorWantsHelp reports whether the caller asked `__cpu-floor` itself for help.
// DisableFlagParsing keeps flags inside `[ARG...]` intact for PROGRAM, so a leading `--help` or `-h`
// must be recognized here without intercepting `--help` passed to PROGRAM after `LEVEL PROGRAM`.
func cpuFloorWantsHelp(args []string) bool {
	return len(args) > 0 && (args[0] == "--help" || args[0] == "-h")
}

// newCPUFloorCmd builds the hidden `__cpu-floor` subcommand, the container image's first program
// (Dockerfile.release's ENTRYPOINT). It is not a user command. The image's userland needs an
// x86-64-v2 processor, and the engine, built for the x86-64 baseline, runs on any: on a processor
// without the level it says so in one line and the container stops, rather than glibc stopping
// the image's init; on one with it, it replaces itself with the image's init, which stays PID 1.
//
// Exit codes: the program's own when it runs; 15 (refused) on a processor below the level, which
// a restart does not change; 2 wrong arguments.
func newCPUFloorCmd() *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "__cpu-floor LEVEL PROGRAM [ARG...]",
		Hidden:      true,
		Args: func(cmd *cobra.Command, args []string) error {
			if cpuFloorWantsHelp(args) {
				return nil
			}
			return cobra.MinimumNArgs(2)(cmd, args)
		},
		DisableFlagParsing: true,
		Short:              "internal: start the container image's init on a processor of its level",
		Long: "__cpu-floor is an internal, hidden command, the container image's first program, NOT a user command.\n" +
			"It runs PROGRAM in its place when this processor has the x86-64 level LEVEL (x86-64-v2, the\n" +
			"image's), and otherwise prints what the processor lacks and exits 15.",
		Example: "  # internal use only — the container image's ENTRYPOINT\n" +
			"  olivares __cpu-floor x86-64-v2 /usr/libexec/catatonit/catatonit -- /usr/local/bin/olivares serve",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cpuFloorWantsHelp(args) {
				return cmd.Help()
			}
			missing, err := cpufloor.Check(args[0])
			if err != nil {
				return exitcode.New(exitcode.Usage, err)
			}
			if len(missing) > 0 {
				return exitcode.New(exitcode.Refused, fmt.Errorf("this container image needs a processor with %s and this one lacks %s. "+
					"In a virtual machine, give the guest the host's CPU model or %s (the qemu64 and kvm64 models are below it); "+
					"on this machine, install the .deb package instead", args[0], strings.Join(missing, ", "), args[0]))
			}
			if err := cpufloor.Exec(args[1:]); err != nil {
				return exitcode.New(exitcode.Err, errors.Join(fmt.Errorf("start %s", args[1]), err))
			}
			return nil
		},
	}
}
