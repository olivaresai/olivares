// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skillset

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// memberKinds are the kinds of member a pack holds, as a member's Kind names them: ""
// is a portable skill, the others are the native components.
var memberKinds = []string{"", "agent", "command", "rule"}

// componentTools are the tools with a documented native delivery of agents, commands and
// rules (modules/sessions session_skills.go writes them where each reads them).
var componentTools = []string{"claude", "opencode"}

// DeliveryRefusal is why a session cannot receive the assigned members of a selection,
// in the words its launch refuses with; Status is the launch's HTTP status.
type DeliveryRefusal struct {
	Status int
	Reason string
}

func (r *DeliveryRefusal) Error() string { return r.Reason }

// RefuseDelivery says why a session of tool (a driver key), on a remote node or on this
// engine, cannot receive assigned members of these kinds, or nil when it can. It is the
// one rule: a launch refuses with it, and the catalog refuses with it a pin whose target
// names its tool, so a pin is never accepted that every launch of that target refuses.
// Nothing assigned is always deliverable.
func RefuseDelivery(tool string, remote bool, kinds []string) *DeliveryRefusal {
	if len(kinds) == 0 {
		return nil
	}
	if remote {
		return &DeliveryRefusal{http.StatusConflict, "remote sessions do not support centrally assigned skill files"}
	}
	facts, known := driverfacts.Lookup(tool)
	if !known || facts.SkillsDir == "" {
		name := facts.Name
		if !known {
			name = tool
		}
		return &DeliveryRefusal{http.StatusServiceUnavailable, fmt.Sprintf("assigned skills cannot be delivered to %q: no documented native skills folder", name)}
	}
	if slices.Contains(componentTools, tool) {
		return nil
	}
	// The first component kind in name order, as the launch meets its files.
	components := slices.DeleteFunc(slices.Clone(kinds), func(kind string) bool { return kind == "" })
	if len(components) == 0 {
		return nil
	}
	return &DeliveryRefusal{http.StatusServiceUnavailable, fmt.Sprintf("assigned %s content cannot be delivered to %q: no documented native delivery", slices.Min(components), facts.Name)}
}

// DeliveredKinds are the kinds of member (skill, agent, command, rule) a session of tool on
// this engine receives when they are assigned to it, as RefuseDelivery decides them.
func DeliveredKinds(tool string) []string {
	out := []string{}
	for _, kind := range memberKinds {
		if RefuseDelivery(tool, false, []string{kind}) == nil {
			if kind == "" {
				kind = "skill"
			}
			out = append(out, kind)
		}
	}
	return out
}

// DeliverableMemberKind reports whether a local session of tool can materialize a pack member
// of kind ("" for portable SKILL.md, or "agent", "command", "rule").
func DeliverableMemberKind(tool, kind string) bool {
	return RefuseDelivery(tool, false, []string{kind}) == nil
}
