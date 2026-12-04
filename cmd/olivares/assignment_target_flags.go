// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/modules/skillset"
)

// The assignment target flags that `olivares skills` and `olivares mcp` share, moved unchanged
// from cmd_skills.go, which the Community export withholds with the skills command.

type skillsTargetFlags struct{ workspace, profile, folder, group, agent, template, session string }

func (f *skillsTargetFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.workspace, "workspace", "", "stored workspace (department) identifier")
	cmd.Flags().StringVar(&f.folder, "folder", "", "registered folder workspace reference")
	cmd.Flags().StringVar(&f.group, "group", "", "stored agent group identifier")
	cmd.Flags().StringVar(&f.agent, "agent", "", "stored agent identifier")
	cmd.Flags().StringVar(&f.template, "template", "", "stored template identifier")
	cmd.Flags().StringVar(&f.session, "session", "", "stored governed session identifier")
}

// addSkills adds the profile target to skills commands. MCP shares the existing
// target flags, but its roster does not support profile targets.
func (f *skillsTargetFlags) addSkills(cmd *cobra.Command) { //nolint:unused // used by cmd/olivares/cmd_skills.go (//go:build enterprise)
	f.add(cmd)
	cmd.Flags().StringVar(&f.profile, "profile", "", "provider profile reference")
}

// targets returns the targets named on the command line, in flag order.
func (f *skillsTargetFlags) targets() []skillset.Target {
	var out []skillset.Target
	for _, pair := range []struct{ kind, id string }{{"workspace", f.workspace}, {"profile", f.profile}, {"folder", f.folder}, {"agent_group", f.group}, {"agent", f.agent}, {"template", f.template}, {"session", f.session}} {
		if pair.id != "" {
			out = append(out, skillset.Target{Kind: pair.kind, ID: pair.id})
		}
	}
	return out
}

func (f *skillsTargetFlags) target() (skillset.Target, error) { //nolint:unused // used by cmd/olivares/cmd_skills.go (//go:build enterprise)
	targets := f.targets()
	if len(targets) != 1 {
		return skillset.Target{}, exitcode.New(exitcode.Usage, fmt.Errorf("choose exactly one target flag"))
	}
	return targets[0], nil
}
