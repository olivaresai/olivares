//go:build linux

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/skillset"
)

// TestDetectedSkillsUnderAFolderTheEngineMayOnlyPassThrough: the packaged engine's homes are under
// /var/lib, and SELinux lets it search /var and not list it. A folder above a home with search and no
// read permission does not hide the skills of that home.
func TestDetectedSkillsUnderAFolderTheEngineMayOnlyPassThrough(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory whatever its mode")
	}
	m, _, tenant, _ := newRuntimeHarness(t)
	m.ServerLoginOpen = func(context.Context, model.TenantID) bool { return true }
	m.UseExecutionEnvironmentRef(testEnvRef)
	above := filepath.Join(t.TempDir(), "var")
	home := filepath.Join(above, "home")
	dir := filepath.Join(home, ".claude", "skills", "research")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: research\ndescription: Review sources.\n---\nRead only.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if err := os.Chmod(above, 0o100); err != nil { // search only
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(above, 0o700) })

	got, err := m.DetectSkills(t.Context(), skillsReader(m, tenant), skillset.ParseDetectedSkill)
	if err != nil || len(got) != 1 || got[0].Name != "research" {
		t.Fatalf("detected %+v, %v; want the skill of the home under a search-only folder", got, err)
	}
}

// TestOpenSkillDirFollowsNoLink: passing through a folder still follows no link, in the middle of the
// path or at its end, and a folder that is not there says so.
func TestOpenSkillDirFollowsNoLink(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "real", "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]error{
		"real/skills": nil,
		"link/skills": errClaudeStateSpecial,
		"link":        errClaudeStateSpecial,
		"file":        errClaudeStateSpecial,
		"none/skills": os.ErrNotExist,
	} {
		root, err := openSkillDir(filepath.Join(base, path))
		if root != nil {
			root.Close()
		}
		if !errors.Is(err, want) || (want == nil) != (root != nil) {
			t.Errorf("openSkillDir(%s) = %v, %v; want error %v", path, root, err, want)
		}
	}
}
