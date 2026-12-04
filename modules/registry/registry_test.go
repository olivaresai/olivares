// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package registry

import (
	"os/exec"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/modules/agentroles"
	"github.com/olivaresai/olivares/modules/aiterms"
	"github.com/olivaresai/olivares/modules/consoleviews"
	"github.com/olivaresai/olivares/modules/sessioncockpit"
	"github.com/olivaresai/olivares/sdk"
)

// countingRegistrar counts the routes a module mounts.
type countingRegistrar struct{ routes int }

func (r *countingRegistrar) Handle(string, string, auth.Permission, api.ModuleHandler) { r.routes++ }
func (r *countingRegistrar) HandleEntity(string, string, auth.Permission, api.EntityRef, api.ModuleHandler) {
	r.routes++
}

func TestModuleSpecConstructorsAreCurrent(t *testing.T) {
	if output, err := exec.Command("python3", "../../scripts/generate-module-spec.py", "--check").CombinedOutput(); err != nil {
		t.Fatalf("module spec generation: %v\n%s", err, output)
	}
}

func TestModuleSpecBuildPreservesConfiguredInstances(t *testing.T) {
	cv := consoleviews.New()
	cockpit := sessioncockpit.NewPlaceholder()
	modules, err := Build([]api.Module{cv}, []api.Module{cockpit, aiterms.New(), agentroles.New()})
	if err != nil {
		t.Fatal(err)
	}
	specs := modulespec.All()
	if len(modules) != len(specs) {
		t.Fatalf("built %d modules for %d specs", len(modules), len(specs))
	}
	for i, m := range modules {
		if m.APINamespace() != specs[i].Namespace {
			t.Fatalf("registration order at %d: %s, want %s", i, m.APINamespace(), specs[i].Namespace)
		}
		if m.APINamespace() == "consoleviews" && m != cv {
			t.Fatal("configured consoleviews instance replaced")
		}
		if m.APINamespace() == "session-cockpit" && m != cockpit {
			t.Fatal("edition instance replaced")
		}
	}
}

func TestModuleSpecBuildRefusesAmbiguousComposition(t *testing.T) {
	cv := consoleviews.New()
	for _, configured := range [][]api.Module{{nil}, {cv, cv}} {
		if _, err := Build(configured, nil); err == nil {
			t.Fatalf("accepted invalid composition %v", configured)
		}
	}
}

type replacementModule struct {
	*sessioncockpit.Placeholder
	namespace string
}

func (m replacementModule) APINamespace() string       { return m.namespace }
func (m replacementModule) Descriptor() sdk.Descriptor { return sdk.Descriptor{Name: "replacement"} }

func TestModuleSpecBuildChecksConstructorInputsAndPreservesEditionNames(t *testing.T) {
	replacement := replacementModule{Placeholder: sessioncockpit.NewPlaceholder(), namespace: "eventing"}
	// A row's constructor input is type-checked by the generated constructor that reads it.
	// Every row that reads one is a module the Community export withholds (the SIEM
	// forwarder reads eventing): the licensed table builds it and refuses the wrong type,
	// while a Community build answers the row with its placeholder, which reads no input,
	// so there the replacement is accepted and nothing consumes it.
	var consumers []string
	for _, spec := range modulespec.All() {
		for _, input := range spec.ConstructorInputs {
			if input.Namespace == "eventing" {
				consumers = append(consumers, spec.Namespace)
			}
		}
	}
	if len(consumers) == 0 {
		t.Fatal("no module spec row reads the eventing constructor input: this check has nothing to hold")
	}
	shipped := slices.ContainsFunc(consumers, func(ns string) bool { return !slices.Contains(withheldNamespaces, ns) })
	_, err := Build([]api.Module{replacement}, nil)
	if (licensedTable || shipped) && err == nil {
		t.Fatal("accepted an incompatible eventing constructor input")
	}
	if !licensedTable && !shipped && err != nil {
		t.Fatalf("a Community build refused an eventing input that only withheld rows %v read: %v", consumers, err)
	}
	replacement.namespace = "session-cockpit"
	modules, err := Build(nil, []api.Module{replacement})
	if err != nil {
		t.Fatal(err)
	}
	if modules[len(modules)-1] != replacement {
		t.Fatal("edition replacement lost")
	}
	replacement.namespace = "edition-extra"
	modules, err = Build(nil, []api.Module{replacement})
	if err != nil {
		t.Fatal(err)
	}
	if modules[len(modules)-1] != replacement {
		t.Fatal("additional edition module lost")
	}
	if _, err := Build([]api.Module{replacement}, nil); err == nil {
		t.Fatal("accepted unlisted configured module")
	}
	modules, err = Build(nil, []api.Module{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range modules {
		if m.APINamespace() == "session-cockpit" {
			t.Fatal("empty edition registration acquired a placeholder")
		}
	}
}
