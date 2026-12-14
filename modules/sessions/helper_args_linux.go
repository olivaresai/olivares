// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"fmt"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// checkConfinementHelperArgs reads a helper's arguments (those after confine.HelperArg) as the
// stage they select reads them, and acts on none; a stage that starts the next one from its own
// arguments (the guard, the scope's environment stage) has that one's arguments read too. It
// names the stage. It is the argument contract with the engines that run this binary as their
// helper: one still running while an update replaced the binary at its path sends what its own
// release sent, and the published releases' forms are the contract test's fixtures. What comes
// on a descriptor (the process init's and the network supervisor's specifications) is read by
// decodeProcessInitSpec and egress.CheckHelperSpec.
func checkConfinementHelperArgs(args []string) (string, error) {
	stage := confinementStage(args).name
	var next []string
	var err error
	switch stage {
	case "process-init":
		_, _, err = parseProcessInitArgs(args)
	case "session-guard":
		var g guardArgs
		if g, err = parseGuardArgs(args); err == nil {
			next = g.argv
		}
	case "scope-env":
		_, next, err = parseScopeEnvArgs(args)
	case "network":
		err = egress.CheckHelperArgs(args, confine.CheckHelperArgs)
	case "container-folders":
		_, err = parseContainerFoldersArgs(args, true)
	default:
		err = confine.CheckHelperArgs(args)
	}
	if err != nil {
		return stage, err
	}
	if len(next) > 1 && next[1] == confine.HelperArg {
		if inner, err := checkConfinementHelperArgs(next[2:]); err != nil {
			return stage, fmt.Errorf("the next stage (%s): %w", inner, err)
		}
	}
	return stage, nil
}
