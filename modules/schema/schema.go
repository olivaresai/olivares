// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package schema holds the table declarations of paid modules that the Community export
// withholds. Both builds register the same tables: the licensed build through the module
// itself, which delegates here, and a Community build through the module's registry
// placeholder. A binary swap between editions therefore finds every table it expects.
package schema

import (
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/schema/capabilities"
	"github.com/olivaresai/olivares/modules/schema/catalog"
	"github.com/olivaresai/olivares/modules/schema/claudeadoption"
	"github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/deploy"
	"github.com/olivaresai/olivares/modules/schema/evals"
	"github.com/olivaresai/olivares/modules/schema/eventing"
	"github.com/olivaresai/olivares/modules/schema/finops"
	"github.com/olivaresai/olivares/modules/schema/health"
	"github.com/olivaresai/olivares/modules/schema/inferenceproxy"
	"github.com/olivaresai/olivares/modules/schema/inventory"
	"github.com/olivaresai/olivares/modules/schema/knowledge"
	"github.com/olivaresai/olivares/modules/schema/models"
	"github.com/olivaresai/olivares/modules/schema/notify"
	"github.com/olivaresai/olivares/modules/schema/orchestration"
	"github.com/olivaresai/olivares/modules/schema/recording"
	"github.com/olivaresai/olivares/modules/schema/redteam"
	"github.com/olivaresai/olivares/modules/schema/reporting"
	"github.com/olivaresai/olivares/modules/schema/sandbox"
	"github.com/olivaresai/olivares/modules/schema/security"
	"github.com/olivaresai/olivares/modules/schema/siemforward"
	"github.com/olivaresai/olivares/modules/schema/skills"
	"github.com/olivaresai/olivares/modules/schema/sourcescope"
	"github.com/olivaresai/olivares/modules/schema/voice"
)

var byNamespace = map[string]func(store.ExtensionRegistry) error{
	"adoption":       claudeadoption.Register,
	"capabilities":   capabilities.Register,
	"catalog":        catalog.Register,
	"compliance":     compliance.Register,
	"deploy":         deploy.Register,
	"evals":          evals.Register,
	"eventing":       eventing.Register,
	"finops":         finops.Register,
	"health":         health.Register,
	"inferenceproxy": inferenceproxy.Register,
	"inventory":      inventory.Register,
	"knowledge":      knowledge.Register,
	"models":         models.Register,
	"notify":         notify.Register,
	"orchestration":  orchestration.Register,
	"recording":      recording.Register,
	"redteam":        redteam.Register,
	"reporting":      reporting.Register,
	"sandbox":        sandbox.Register,
	"security":       security.Register,
	"siemforward":    siemforward.Register,
	"skills":         skills.Register,
	"sourcescope":    sourcescope.Register,
	"voice":          voice.Register,
}

// Retirement is the account retirement of a module over its own tables: the step that
// retires an account from a tenant there, made from the data handle it is asked for at
// each retirement, and the counted columns it reads, as kind.column. A build that withholds
// the module runs it through the module's registry placeholder, so the removal of an
// account still accounts for every row these tables hold (cmd/olivares erasurecensus.go).
type Retirement struct {
	Step   func(data func() api.ModuleData) auth.RetirementStep
	Covers func() []string
}

var retirementByNamespace = map[string]Retirement{
	"compliance":    {Step: compliance.RetirementStep, Covers: compliance.RetirementCovers},
	"eventing":      {Step: eventing.RetirementStep, Covers: eventing.RetirementCovers},
	"finops":        {Step: finops.RetirementStep, Covers: finops.RetirementCovers},
	"models":        {Step: models.RetirementStep, Covers: models.RetirementCovers},
	"orchestration": {Step: orchestration.RetirementStep, Covers: orchestration.RetirementCovers},
	"skills":        {Step: skills.RetirementStep, Covers: skills.RetirementCovers},
	"sourcescope":   {Step: sourcescope.RetirementStep, Covers: sourcescope.RetirementCovers},
}

// RetirementFor returns the retirement of the module at namespace over its own tables, if
// this package holds one.
func RetirementFor(namespace string) (Retirement, bool) {
	r, ok := retirementByNamespace[namespace]
	return r, ok
}

// For returns the table declarations of the module at namespace, if this package holds them.
func For(namespace string) (func(store.ExtensionRegistry) error, bool) {
	register, ok := byNamespace[namespace]
	return register, ok
}
