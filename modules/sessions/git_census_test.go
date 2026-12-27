// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// gitSpawn finds where the product's Go code finds or names the git it runs.
var gitSpawn = regexp.MustCompile(`LookPath\(\s*"git"\s*\)|Binary\s*=\s*"git"|Command(Context)?\([^)]*"git"[,)]`)

// gitSpawnClasses names every place the product starts git, and why a repository's own
// configuration cannot make that git run a program or send a credential elsewhere. A new
// place fails TestEveryGitTheProductStartsIsClassified until it is named here.
var gitSpawnClasses = map[string]string{
	// The guard (gitguard): the engine's binary stands for git.
	"modules/sessions/runtime_worktree.go": "guard: gitCommand starts the engine's binary as the guard (gitguard.EnvGuard), " +
		"which runs the real git only in a repository whose configuration runs nothing; a checkpoint's git works on the " +
		"engine's own Git directory, in its own domain",
	"modules/sessions/git_guard.go": "guard: finds the real git and its exec path, which the guard is bound over; runs git --exec-path only",
	"modules/sessions/git_trust.go": "guard primitive: gitguard.Locate and Inspect (rev-parse and config --file - --no-includes), which run nothing a repository names",
	"modules/sessions/approval_workspace_drift_state.go": "guard primitive: driftGitTo reads what Git would run in a folder (config --includes --list, " +
		"rev-parse, ls-files), which runs nothing a repository names: fsmonitor, hooks and every transport off, no lazy fetch, no system or global configuration",
	// Confined, offline: a session's own git.
	"modules/sessions/run_git.go": "confined: a session's git runs in the session's own confinement with the network closed " +
		"(egress.Policy{Offline: true}), hooks and fsmonitor off, no global configuration",
	"modules/sessions/run_checkpoints.go": "no spawn: asks whether git is installed",
	// Repositories only the engine writes.
	"modules/skills/git.go":             "engine-owned: clones a public HTTPS source into a fresh bare directory under the engine's scratch root, bounded",
	"cmd/olivares/gitpublishcustody.go": "engine-owned: the publication's repositories under the data directory, with an empty engine-owned home",
	"core/runtime/executor/gitops.go":   "engine-owned: the GitOps backend's clone under its own work directory",
}

func TestEveryGitTheProductStartsIsClassified(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "testdata", ".git", "dist", "web":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(data), "\n") {
			if l := strings.TrimSpace(line); strings.HasPrefix(l, "//") || !gitSpawn.MatchString(l) {
				continue
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			seen[rel] = true
			if _, ok := gitSpawnClasses[rel]; !ok {
				t.Errorf("%s starts git and is not classified: name it in gitSpawnClasses with why a repository's configuration cannot make it run a program (the guard, a confinement with the network closed, or a repository only the engine writes)\n\t%s", rel, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, devTreeErr := os.Stat(filepath.Join(root, ".github", "ci", "edition-paths.tsv"))
	exportedCommunityTree := os.IsNotExist(devTreeErr)
	for file := range gitSpawnClasses {
		if !seen[file] {
			if exportedCommunityTree {
				if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(file))); os.IsNotExist(statErr) {
					continue
				}
			}
			t.Errorf("%s is classified but starts no git any more: remove it from gitSpawnClasses", file)
		}
	}
}
