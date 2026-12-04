//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"github.com/olivaresai/olivares/core/api"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A Community build does not carry the skills catalog (EDITIONS R8): the Community
// export withholds modules/skills and its composition-root glue. Its registry
// placeholder registers the skills tables in modules/schema/skills and answers
// requests under /v1/m/skills with 403 edition_required naming Engineer. The
// licensed build constructs and wires the module (skills_wire_enterprise.go).

// skillsWiring holds no module in a Community build.
type skillsWiring struct{}

// newSkillsWiring constructs nothing in a Community build: the registry placeholder
// answers the namespace.
func newSkillsWiring(string, *sessions.Module, *obstrace.Provider) (skillsWiring, []api.Module) {
	return skillsWiring{}, nil
}

func (w skillsWiring) forProfile(moduleProfile) skillsWiring { return w }

func (*bootState) bindSkills() error { return nil }
