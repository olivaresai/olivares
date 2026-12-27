// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"maps"
	"slices"

	cedar "github.com/cedar-policy/cedar-go"

	"github.com/olivaresai/olivares/core/auth"
)

// restrictingGroups are the groups that bind req's principal without being its own: the
// groups of the person an API token speaks for (auth.Principal.RestrictingGroupsIn). They are
// not parents of the principal in the request's graph, where a permit would find them;
// authorizeRestricted asks about them apart. Somebody signed in has none, because their
// groups are their own.
func restrictingGroups(req auth.Request) []cedar.EntityUID {
	own := req.Principal.GroupsIn(req.Tenant)
	var groups []cedar.EntityUID
	for _, id := range req.Principal.RestrictingGroupsIn(req.Tenant) {
		if !slices.Contains(own, id) {
			groups = append(groups, cedar.NewEntityUID(cedarTypeGroup, cedar.String(id)))
		}
	}
	return groups
}

// boundGraph is em with the principal placed in the restricting groups too. em is not modified.
func boundGraph(em cedar.EntityMap, principal cedar.EntityUID, restricting []cedar.EntityUID) cedar.EntityMap {
	bound := maps.Clone(em)
	entity := bound[principal]
	entity.Parents = cedar.NewEntityUIDSet(append(entity.Parents.Slice(), restricting...)...)
	bound[principal] = entity
	return bound
}

// authorizeRestricted is authorizeCedar for a principal the restricting groups bind too; with
// none it is authorizeCedar itself. The policies are asked without the groups and with them,
// and the stricter answer of each policy stands:
//
//   - a forbid refuses when it matches either way: one on a group refuses the token of a person
//     in it, and `forbid ... unless { principal in Group::"x" }` still refuses the token of a
//     person in x, because that group is not the token's;
//   - a permit counts only when it matches both ways: a group gives the token nothing, and a
//     permit that leaves a group out does not reach the token of a person in it.
//
// A forbid that errs either way is reported, because it could have refused. A permit's error
// is reported only without the groups: with them the permit is not the token's to begin with.
func authorizeRestricted(policies *cedar.PolicySet, em cedar.EntityMap, req cedar.Request, restricting []cedar.EntityUID) (cedar.Decision, cedar.Diagnostic) {
	decision, diag := authorizeCedar(policies, em, req)
	if len(restricting) == 0 {
		return decision, diag
	}
	boundDecision, bound := authorizeCedar(policies, boundGraph(em, req.Principal, restricting), req)
	for _, e := range bound.Errors {
		known := slices.ContainsFunc(diag.Errors, func(k cedar.DiagnosticError) bool { return k.PolicyID == e.PolicyID })
		if !known && policies.Get(e.PolicyID).Effect() == cedar.Forbid {
			diag.Errors = append(diag.Errors, e)
		}
	}
	// The reasons of a Deny are the forbids that matched; those of an Allow, the permits.
	without, with := determining(diag), determining(bound)
	refused := decision == cedar.Deny && len(without) > 0
	boundRefused := boundDecision == cedar.Deny && len(with) > 0
	switch {
	case refused && boundRefused:
		for _, r := range bound.Reasons {
			if !without[r.PolicyID] {
				diag.Reasons = append(diag.Reasons, r)
			}
		}
	case boundRefused:
		diag.Reasons = bound.Reasons
	case !refused:
		diag.Reasons = slices.DeleteFunc(diag.Reasons, func(r cedar.DiagnosticReason) bool { return !with[r.PolicyID] })
		return cedar.Decision(len(diag.Reasons) > 0), diag
	}
	return cedar.Deny, diag
}

func determining(diag cedar.Diagnostic) map[cedar.PolicyID]bool {
	ids := make(map[cedar.PolicyID]bool, len(diag.Reasons))
	for _, r := range diag.Reasons {
		ids[r.PolicyID] = true
	}
	return ids
}
