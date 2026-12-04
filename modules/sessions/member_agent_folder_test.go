// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A member's agent cannot leave its folder (J6's refusal row). The confinement a
// session's process tree runs under is computed from the folder it was started in, never
// from the launcher's role, so it is the same for a member as for anyone: the folder is
// granted, a second folder registered on the same server and the directory both sit in
// are not, and the launch refuses to start unconfined where the node requires it. The
// operating system enforces that grant list (Landlock, the confine package's own tests);
// the journey's verifier line on the release binary is RC-only.
func TestAMembersAgentCannotLeaveItsFolder(t *testing.T) {
	parent := t.TempDir()
	contabilidad, legal := filepath.Join(parent, "contabilidad"), filepath.Join(parent, "legal")
	for _, dir := range []string{contabilidad, legal} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{t.TempDir()}, true))
	mine := openWorkspace(t, m, tenant, CreateWorkspaceParams{Name: "contabilidad", RootPath: contabilidad, MountMode: mountRW})
	other := openWorkspace(t, m, tenant, CreateWorkspaceParams{Name: "legal", RootPath: legal, MountMode: mountRW})

	spec := m.childSpec(CreateRunParams{Isolation: IsolationNative, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverClaude}}, childDecision{ws: mine})
	if spec.Confinement == nil || !spec.ConfinementRequired {
		t.Fatalf("the agent's launch is not required to be confined: policy=%+v required=%v", spec.Confinement, spec.ConfinementRequired)
	}
	under := func(path, dir string) bool {
		rel, err := filepath.Rel(dir, path)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	granted := false
	for kind, paths := range map[string][]string{"read-write": spec.Confinement.ReadWrite, "read-only": spec.Confinement.ReadOnly} {
		for _, p := range paths {
			if kind == "read-write" && p == mine.rootReal {
				granted = true
			}
			// A grant at or above the other folder, or inside it, lets the agent reach it.
			if under(other.rootReal, p) || under(p, other.rootReal) {
				t.Errorf("the agent's %s grant %q reaches the other folder %q", kind, p, other.rootReal)
			}
			if real, err := filepath.EvalSymlinks(parent); err == nil && p == real {
				t.Errorf("the agent's %s grant %q is the directory above its folder", kind, p)
			}
		}
	}
	if !granted {
		t.Errorf("the agent's own folder %q is not granted read-write: %+v", mine.rootReal, spec.Confinement)
	}
}
