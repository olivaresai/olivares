// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"strings"
	"testing"
)

// TestAvailableIsolations reports what this node can confine a session in, from the
// runner the composition root wired: nothing without one, native with a native runner,
// and container too where a container runtime was found. It reads the wiring only.
func TestAvailableIsolations(t *testing.T) {
	if got := New().AvailableIsolations(); len(got) != 0 {
		t.Errorf("no runner wired = %v, want none", got)
	}
	native := &fakeRunner{}
	if got := New(WithRunner(native)).AvailableIsolations(); strings.Join(got, ",") != "native" {
		t.Errorf("native runner = %v, want [native]", got)
	}
	routed := NewRunnerWithContainers(native, ContainerRuntime{Path: "/usr/bin/podman"})
	if got := New(WithRunner(routed)).AvailableIsolations(); strings.Join(got, ",") != "native,container" {
		t.Errorf("container router = %v, want [native container]", got)
	}
}

// TestConfinementRequired reports whether every native child must be confined to its
// folder (WithConfinement): then a node without Landlock refuses native launches.
func TestConfinementRequired(t *testing.T) {
	if New().ConfinementRequired() {
		t.Error("no confinement option = required, want not required")
	}
	if !New(WithConfinement(nil, true)).ConfinementRequired() {
		t.Error("WithConfinement(required) = not required, want required")
	}
}
