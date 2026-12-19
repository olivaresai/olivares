// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package modulespec

import (
	"fmt"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// Skills belongs to Olivares AI Engineer: independently optional,
// absent from the Community fresh-install default and from the old published profile.
func TestSkillsIsOptionalEngineerModuleOutsideDefaultAndPublishedProfiles(t *testing.T) {
	for _, spec := range All() {
		if spec.Namespace == "skills" {
			if spec.Standard || !spec.Selectable || spec.Kind == "kernel" || spec.Edition != "engineer" || !spec.ReadsBelow || spec.Published26100 || len(spec.Requires) != 0 {
				t.Fatalf("skills must be an Olivares AI Engineer optional module absent from the fresh-install default and old published profile: %+v", spec)
			}
			return
		}
	}
	t.Fatal("skills absent from module catalog")
}

// Journey 7 (a developer works, every edition) ends in a pull request: Git publication is
// a Community capability a fresh installation runs, still optional, with nothing it needs
// that the kernel does not run. Its own target and approval policy still gate every push.
func TestGitPublicationIsAFreshInstallDefault(t *testing.T) {
	for _, spec := range All() {
		if spec.Namespace == "gitpublish" {
			if !spec.Standard || !spec.Selectable || spec.Kind == "kernel" || spec.Edition != "community" || len(spec.Requires) != 0 {
				t.Fatalf("gitpublish must be a Community fresh-install default, independently optional: %+v", spec)
			}
			return
		}
	}
	t.Fatal("gitpublish absent from module catalog")
}

func TestModuleSpecIsUnambiguous(t *testing.T) {
	specs := All()
	if len(specs) == 0 {
		t.Fatal("empty module spec")
	}
	names, namespaces, retirement := map[string]bool{}, map[string]bool{}, map[int]bool{}
	views := map[string]string{}
	for _, spec := range specs {
		for _, view := range spec.ConsoleEntries {
			if view == "" || views[view] != "" {
				t.Errorf("%s names console view %q, already named by %q", spec.Namespace, view, views[view])
			}
			views[view] = spec.Namespace
		}
		if spec.Namespace == "" || spec.Name == "" || spec.Constructor == "" || spec.Package == "" || spec.Edition == "" {
			t.Fatalf("incomplete spec: %+v", spec)
		}
		if names[spec.Name] || namespaces[spec.Namespace] {
			t.Fatalf("duplicate module: %+v", spec)
		}
		names[spec.Name], namespaces[spec.Namespace] = true, true
		if spec.Kind != "kernel" && spec.Kind != "catalog" {
			t.Errorf("%s has invalid kind %q", spec.Namespace, spec.Kind)
		}
		if spec.RetirementOrder > 0 {
			if retirement[spec.RetirementOrder] {
				t.Errorf("duplicate retirement order %d", spec.RetirementOrder)
			}
			retirement[spec.RetirementOrder] = true
		}
		switch spec.DeliveryClass {
		case "":
			if spec.DeliveryName != "" {
				t.Errorf("%s has a delivery name without a class", spec.Namespace)
			}
		case "state", "telemetry":
			if spec.DeliveryName == "" {
				t.Errorf("%s has no delivery name", spec.Namespace)
			}
		default:
			t.Errorf("%s has unknown delivery class %q", spec.Namespace, spec.DeliveryClass)
		}
	}
	for _, spec := range specs {
		for _, required := range spec.Requires {
			if !namespaces[required] {
				t.Errorf("%s requires unknown module %q", spec.Namespace, required)
			}
		}
	}
}

// Kernel classification is independent of the selectable catalog: the edition
// cockpit stays outside the profile, while governance and sessions remain listed.
func TestModuleSpecKernel(t *testing.T) {
	var kernel []string
	for _, spec := range All() {
		if spec.Kind == "kernel" {
			kernel = append(kernel, spec.Namespace)
			if spec.Selectable != (spec.Namespace != "session-cockpit" && spec.Namespace != "aiterms" && spec.Namespace != "agentroles") {
				t.Errorf("%s: selectable = %v", spec.Namespace, spec.Selectable)
			}
		}
	}
	slices.Sort(kernel)
	if want := []string{"agentroles", "aiterms", "governance", "session-cockpit", "sessions"}; !slices.Equal(kernel, want) {
		t.Fatalf("kernel = %v, want %v", kernel, want)
	}
}

func TestModuleSpecRequiresDataAndEventOwners(t *testing.T) {
	for _, tc := range []struct{ consumer, owner string }{
		{"compliance", "accessmap"}, // ReconciledDrift reads the live access graph.
		{"posture", "accessmap"},    // The posture export reads the same graph.
		{"posture", "inventory"},    // Preserve the existing inventory dependency.
	} {
		t.Run(tc.consumer+"/"+tc.owner, func(t *testing.T) {
			for _, spec := range All() {
				if spec.Namespace == tc.consumer {
					if !slices.Contains(spec.Requires, tc.owner) {
						t.Errorf("%s requires %v, missing %s", tc.consumer, spec.Requires, tc.owner)
					}
					return
				}
			}
			t.Fatalf("missing consumer %s", tc.consumer)
		})
	}
}

// liveingest has no production voice producer, so it must not pull voice (and
// through it finops) into an installation that did not select them.
func TestModuleSpecLiveIngestDoesNotRequireVoice(t *testing.T) {
	for _, spec := range All() {
		if spec.Namespace == "liveingest" {
			if slices.Contains(spec.Requires, "voice") {
				t.Errorf("liveingest requires %v", spec.Requires)
			}
			return
		}
	}
	t.Fatal("missing liveingest")
}

// TestNoModuleRequiresAModuleOfAHigherEdition: turning a module on runs what it requires,
// directly or through another module, so a module that required one its own edition does not
// hold would run that module's code on a server licensed below it, and its page would say that
// turning it on «also turns on» what the edition does not have.
// Each requirement is a module of the same edition or below. A planted edge proves the check
// is not vacuous.
func TestNoModuleRequiresAModuleOfAHigherEdition(t *testing.T) {
	specs := All()
	for _, finding := range higherEditionRequirements(specs) {
		t.Error(finding)
	}
	planted := slices.Clone(specs)
	for i := range planted {
		if planted[i].Namespace == "models" {
			planted[i].Requires = append(slices.Clone(planted[i].Requires), "finops")
		}
	}
	if got := higherEditionRequirements(planted); !slices.ContainsFunc(got, func(f string) bool { return f == "models (engineer) runs finops (business), through [finops]" }) {
		t.Errorf("a planted models -> finops edge is not reported: %v", got)
	}
}

// higherEditionRequirements names each module that a module's requirements run, directly or
// through another module, whose edition the requiring module's edition does not hold.
func higherEditionRequirements(specs []Spec) []string {
	byName := make(map[string]Spec, len(specs))
	for _, spec := range specs {
		byName[spec.Namespace] = spec
	}
	var findings []string
	for _, spec := range specs {
		type step struct {
			name string
			path []string
		}
		seen := map[string]bool{}
		queue := make([]step, 0, len(spec.Requires))
		for _, name := range spec.Requires {
			queue = append(queue, step{name, []string{name}})
		}
		for len(queue) > 0 {
			next := queue[0]
			queue = queue[1:]
			if seen[next.name] {
				continue
			}
			seen[next.name] = true
			required, ok := byName[next.name]
			if !ok {
				findings = append(findings, fmt.Sprintf("%s requires %s, which is not a module", spec.Namespace, next.name))
				continue
			}
			if !license.EditionCovers(spec.Edition, required.Edition) {
				findings = append(findings, fmt.Sprintf("%s (%s) runs %s (%s), through %v", spec.Namespace, spec.Edition, required.Namespace, required.Edition, next.path))
			}
			for _, name := range required.Requires {
				queue = append(queue, step{name, append(slices.Clone(next.path), name)})
			}
		}
	}
	return findings
}
