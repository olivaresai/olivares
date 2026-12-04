// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

// AvailableIsolations reports what this node can confine a session in, from the runner
// the composition root wired: none while no runner is wired (every launch is refused),
// native with a runner, and container too where a container runtime was found
// (NewRunnerWithContainers). The sandbox isolation is not wired this release. It reads
// the wiring only: it starts nothing and asks no runtime.
func (m *Module) AvailableIsolations() []string {
	switch m.rt.Runner.(type) {
	case nil, unwiredRunner, *unwiredRunner:
		return nil
	case *containerRouter:
		return []string{string(IsolationNative), string(IsolationContainer)}
	default:
		return []string{string(IsolationNative)}
	}
}

// ConfinementRequired reports whether every native child must be confined to its folder
// (WithConfinement): where the host has no Landlock, such a launch is refused rather than
// run unconfined. It reads the option only.
func (m *Module) ConfinementRequired() bool { return m.rt.confineRequired }
