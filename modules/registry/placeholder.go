// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package registry

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/schema"
	"github.com/olivaresai/olivares/sdk"
)

// withheld answers, in a Community build, a row whose package the export withholds with
// its placeholder. The licensed build answers the same rows with the module itself
// (constructors_enterprise.gen.go).
func withheld(namespace string, _ map[string]api.Module) (api.Module, error) {
	if !slices.Contains(withheldNamespaces, namespace) {
		return nil, fmt.Errorf("module spec %q has no generated constructor; run scripts/generate-module-spec.py", namespace)
	}
	if build, ok := licensedSpec[namespace]; ok {
		return build()
	}
	for _, spec := range modulespec.All() {
		if spec.Namespace == namespace {
			return placeholderFor(spec), nil
		}
	}
	return nil, fmt.Errorf("withheld module %q has no module spec row", namespace)
}

// licensedSpec holds the withheld modules the licensed clients' documents publish (task
// openapi:dump builds them with -tags licensedspec, licensedspec_catalog.go): under that tag
// the registry constructs each of them instead of its placeholder, so the whole documents keep
// their operations. A Community build has none, and every other withheld namespace stays a
// placeholder under the tag too.
var licensedSpec = map[string]func() (api.Module, error){}

// placeholderFor is the placeholder of the row spec: one that also registers the module's
// tables when modules/schema declares them, and that also retires an account from them when
// modules/schema holds the module's retirement over its tables. None serves what the module
// stored: the Community build carries no module placed above Community, so its stored rows
// stay in the store for the same server with a license, and every route
// of the namespace answers the edition refusal.
func placeholderFor(spec modulespec.Spec) api.Module {
	register, ok := schema.For(spec.Namespace)
	if !ok {
		return &placeholder{spec: spec}
	}
	tables := &tablePlaceholder{placeholder: &placeholder{spec: spec}, register: register}
	if retirement, ok := schema.RetirementFor(spec.Namespace); ok {
		return &retiringPlaceholder{tablePlaceholder: tables, retirement: retirement}
	}
	return tables
}

// placeholder holds the namespace of a module this build does not carry, made from its
// module spec row alone: its name, so the profile and the module census still find it,
// and its namespace, so the route gate answers there. It mounts no route, declares no
// permission and runs nothing. It registers no schema, unless the module's tables are
// declared in modules/schema (tablePlaceholder). Below the row's edition a signed-in
// request under the namespace answers 403 edition_required naming that edition
// (core/api editionNamespace); at or above it the namespace answers 404. A row that keeps
// its module's own refusal (modules.json refusal, no title) answers that refusal instead
// (core/api NamespaceRefuser).
type placeholder struct{ spec modulespec.Spec }

var (
	_ api.Module               = (*placeholder)(nil)
	_ sdk.Module               = (*placeholder)(nil)
	_ api.NamespaceRefuser     = (*placeholder)(nil)
	_ api.FlatNamespaceRefuser = (*placeholder)(nil)
)

// placeholderTitles names withheld paid modules that omit a modules.json title
// because they carry their own refusal when enabled (matching core/api
// disabledModuleTitles), so placeholder.Descriptor never emits a blank title or
// a leading-space description.
var placeholderTitles = map[string]string{
	"agentroles":    "Agent roles",
	"aiterms":       "AI terms",
	"compliance":    "Compliance evidence",
	"deploy":        "Deployment management",
	"finops":        "FinOps spend analysis",
	"orchestration": "Orchestration",
	"posture":       "Posture export",
	"recording":     "Session recording",
	"redteam":       "Red team",
	"reporting":     "Reporting",
}

func (p *placeholder) Descriptor() sdk.Descriptor {
	title := strings.TrimSpace(p.spec.Title)
	if title == "" {
		title = placeholderTitles[p.spec.Namespace]
	}
	if title == "" {
		title = strings.TrimSpace(p.spec.Namespace)
	}
	if title == "" {
		title = strings.TrimSpace(p.spec.Name)
	}
	edition := strings.TrimSpace(p.spec.Edition)
	if len(edition) > 0 {
		edition = strings.ToUpper(edition[:1]) + edition[1:]
	}
	desc := title + " is part of Olivares AI. This build holds only its namespace."
	if edition != "" {
		desc = title + " is part of Olivares AI " + edition + ". This build holds only its namespace."
	}
	return sdk.Descriptor{
		Name: p.spec.Name, Version: "0.1.0", APIVersion: sdk.APIVersion, Type: sdk.TypeModule,
		Title:       title,
		Description: desc,
	}
}

func (*placeholder) Init(context.Context, sdk.Host) error { return nil }
func (*placeholder) Start(context.Context) error          { return nil }
func (*placeholder) Stop(context.Context) error           { return nil }
func (p *placeholder) APINamespace() string               { return p.spec.Namespace }
func (*placeholder) APIRoutes(api.RouteRegistrar)         {}
func (*placeholder) Permissions() []auth.Permission       { return nil }

// NamespaceRefusal is the refusal the row keeps (core/api NamespaceRefuser); a row without
// one has none (ok false), and the route gate answers for it.
func (p *placeholder) NamespaceRefusal() (status int, code, message string, ok bool) {
	if p.spec.Refusal == nil {
		return 0, "", "", false
	}
	return p.spec.Refusal.Status, p.spec.Refusal.Code, p.spec.Refusal.Message, true
}

// NamespaceRefusalFlat reports whether the row keeps its refusal in the module's flat
// shape (core/api FlatNamespaceRefuser).
func (p *placeholder) NamespaceRefusalFlat() bool {
	return p.spec.Refusal != nil && p.spec.Refusal.Flat
}

// tablePlaceholder is the placeholder of a withheld module that owns tables. It registers
// the same tables the module does (modules/schema), so a binary swap between editions
// finds them, and nothing else.
type tablePlaceholder struct {
	*placeholder
	register func(store.ExtensionRegistry) error
}

// RegisterSchema declares the withheld module's tables.
func (p *tablePlaceholder) RegisterSchema(reg store.ExtensionRegistry) error { return p.register(reg) }

// retiringPlaceholder is the placeholder of a withheld module whose rows an account's
// retirement must account for (modules.json retirement_order): the Community composition
// declares the module to the erasure census, and a declared module without a step leaves
// the census unready, so no account could be removed. It takes the data handle every
// module is given (api.DataConsumer) and carries the module's retirement step over its own
// tables (modules/schema), which reads them and writes none of them.
type retiringPlaceholder struct {
	*tablePlaceholder
	retirement schema.Retirement

	mu   sync.RWMutex
	data api.ModuleData
}

var _ api.DataConsumer = (*retiringPlaceholder)(nil)

// UseData keeps the data handle the retirement step reads the module's tables through.
func (p *retiringPlaceholder) UseData(d api.ModuleData) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.data = d
}

func (p *retiringPlaceholder) currentData() api.ModuleData {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.data
}

// RetirementStep is the module's retirement step over its own tables.
func (p *retiringPlaceholder) RetirementStep() auth.RetirementStep {
	return p.retirement.Step(p.currentData)
}

// RetirementCovers is the counted columns that step reads, as kind.column.
func (p *retiringPlaceholder) RetirementCovers() []string { return p.retirement.Covers() }
