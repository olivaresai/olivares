// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"slices"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/store"
)

// grantRules is what an edition's grant route may author. One engine,
// one set of rules per edition: Community authors no
// grant, Engineer grants a person read (viewer) or work (editor) on a folder, Business adds
// the rest. A nil list allows every value.
type grantRules struct {
	subjects    []string // subject kinds: user, group, role
	roles       []string // built-in roles a grant may confer
	customRoles bool     // a custom role (role_custom)
	scopeTrees  []string // tenant, workspace, agent_group, folder
	expiry      bool     // an end date the caller chooses
	class       bool     // a scope_class filter
	// readyRoles are the ready-made roles the edition grants to a person over the whole
	// organization though it grants no custom role (customRoles false).
	readyRoles []string //nolint:unused // used by modules/governance/scopedgrant_create.go (//go:build enterprise)
	// checkScope is an edition's own check of the target inside the transaction (Business:
	// a vault's folder is granted only through the vault).
	checkScope func(context.Context, store.Scope, scopeSpec) error //nolint:unused // used by modules/governance/scopedgrant_create.go (//go:build enterprise)
	// checkRole is an edition's own check of the stored custom role a grant names.
	checkRole func(customRole) error //nolint:unused // used by modules/governance/scopedgrant_create.go (//go:build enterprise)
}

// engineerGrantRules: a person, read or work, on one folder, no end date of their choosing.
var engineerGrantRules = grantRules{
	subjects:   []string{subjectUser},
	roles:      []string{auth.RoleViewer, auth.RoleEditor},
	scopeTrees: []string{scopeFolder},
}

// businessGrantRules: every grant shape the route takes.
var businessGrantRules = grantRules{customRoles: true, expiry: true, class: true}

// grantRulesAt is what the grant route authors at edition: none below Engineer (the
// minimum edition of folder grants), Engineer's rules, or Business's from Business up.
func grantRulesAt(edition string) (grantRules, bool) {
	switch {
	case license.EditionCovers(edition, license.EditionBusiness):
		return businessGrantRules, true
	case license.EditionCovers(edition, license.EditionEngineer):
		return engineerGrantRules, true
	}
	return grantRules{}, false
}

// GrantSubjectEdition is the least edition whose grant rules name a subject of kind
// ("user" or "group"), read from the rules the grant route authors with
// (grantRulesAt): a person from Olivares AI Engineer, a group from Olivares AI
// Business. It is the one value for every grant that names people, so another
// grant (an MCP server's user and group targets) asks it instead of naming an
// edition. ok is false for a kind no edition's rules name.
func GrantSubjectEdition(kind string) (edition string, ok bool) {
	for _, edition := range []string{license.EditionEngineer, license.EditionBusiness} {
		if GrantSubjectAt(edition, kind) {
			return edition, true
		}
	}
	return "", false
}

// GrantSubjectAt reports whether the grant rules of edition name a subject of kind.
func GrantSubjectAt(edition, kind string) bool {
	rules, offered := grantRulesAt(edition)
	return offered && (kind == subjectUser || kind == subjectGroup || kind == subjectDepartment) && (rules.subjects == nil || slices.Contains(rules.subjects, kind))
}
