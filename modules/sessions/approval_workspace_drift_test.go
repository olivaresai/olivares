// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/connectors/redact"
)

func initDriftTestGitRepo(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	runDriftTestGit(t, dir, "init", "-q", "-b", "main")
	for rel, content := range files {
		writeDriftTestFile(t, dir, rel, content)
	}
	runDriftTestGit(t, dir, "add", "-A")
	runDriftTestGit(t, dir, "commit", "-q", "-m", "initial commit")
	head := strings.TrimSpace(runDriftTestGit(t, dir, "rev-parse", "HEAD"))
	return dir, head
}

func runDriftTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	baseArgs := []string{
		"-C", dir,
		"-c", "user.name=Test User",
		"-c", "user.email=test@example.com",
		"-c", "commit.gpgsign=false",
		"-c", "core.autocrlf=false",
	}
	cmd := exec.Command("git", append(baseArgs, args...)...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return string(out)
}

func writeDriftTestFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func TestWorkspaceTreeDriftGitScenarios(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name            string
		setupBefore     func(t *testing.T, repo string)
		mutateMidWait   func(t *testing.T, repo string)
		wantDrifted     bool
		wantHeadChanged bool
		wantGitChanged  bool
		wantAdded       []string
		wantModified    []string
		wantRemoved     []string
		wantCount       int
	}{
		{
			name:        "clean_repo_unchanged",
			wantDrifted: false,
		},
		{
			name: "untracked_file_added_mid_wait",
			mutateMidWait: func(t *testing.T, repo string) {
				writeDriftTestFile(t, repo, "notes/new.txt", "pending work\n")
			},
			wantDrifted: true,
			wantAdded:   []string{"notes", "notes/new.txt"},
			wantCount:   2,
		},
		{
			name: "tracked_file_edited_same_size_different_content",
			mutateMidWait: func(t *testing.T, repo string) {
				// Exact same length as initial "alpha123\n" (9 bytes).
				writeDriftTestFile(t, repo, "app.txt", "omega987\n")
			},
			wantDrifted:  true,
			wantModified: []string{"app.txt"},
			wantCount:    1,
		},
		{
			name: "already_dirty_tracked_file_edited_same_size",
			setupBefore: func(t *testing.T, repo string) {
				writeDriftTestFile(t, repo, "app.txt", "first111\n")
			},
			mutateMidWait: func(t *testing.T, repo string) {
				writeDriftTestFile(t, repo, "app.txt", "second22\n")
			},
			wantDrifted:  true,
			wantModified: []string{"app.txt"},
			wantCount:    1,
		},
		{
			name: "tracked_file_staged_mid_wait",
			mutateMidWait: func(t *testing.T, repo string) {
				writeDriftTestFile(t, repo, "app.txt", "staged content\n")
				runDriftTestGit(t, repo, "add", "app.txt")
			},
			wantDrifted:    true,
			wantGitChanged: true, // .git/index mutated
			wantModified:   []string{"app.txt"},
			wantCount:      1,
		},
		{
			name: "tracked_file_deleted_mid_wait",
			mutateMidWait: func(t *testing.T, repo string) {
				if err := os.Remove(filepath.Join(repo, "app.txt")); err != nil {
					t.Fatalf("remove app.txt: %v", err)
				}
			},
			wantDrifted: true,
			wantRemoved: []string{"app.txt"},
			wantCount:   1,
		},
		{
			name: "head_commit_moved_mid_wait",
			mutateMidWait: func(t *testing.T, repo string) {
				writeDriftTestFile(t, repo, "committed.txt", "second commit\n")
				runDriftTestGit(t, repo, "add", "committed.txt")
				runDriftTestGit(t, repo, "commit", "-q", "-m", "second commit")
			},
			wantDrifted:     true,
			wantHeadChanged: true,
			wantGitChanged:  true, // .git/index mutated
			wantAdded:       []string{"committed.txt"},
			wantCount:       1,
		},
		{
			name: "git_metadata_removed_mid_wait_fails_closed",
			mutateMidWait: func(t *testing.T, repo string) {
				if err := os.RemoveAll(filepath.Join(repo, ".git")); err != nil {
					t.Fatalf("remove .git: %v", err)
				}
			},
			wantDrifted:     true,
			wantHeadChanged: true,
			wantGitChanged:  true,
			wantCount:       0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, initialHead := initDriftTestGitRepo(t, map[string]string{
				"app.txt": "alpha123\n",
				"dir/b":   "nested\n",
			})
			if tc.setupBefore != nil {
				tc.setupBefore(t, repo)
			}

			baseline, err := SnapshotWorkspaceTree(ctx, repo)
			if err != nil {
				t.Fatalf("baseline SnapshotWorkspaceTree: %v", err)
			}
			if !baseline.IsGitRepo {
				t.Fatalf("expected baseline.IsGitRepo=true")
			}
			if baseline.Version != workspaceDriftSnapshotVersion {
				t.Fatalf("baseline Version = %d, want %d", baseline.Version, workspaceDriftSnapshotVersion)
			}
			if baseline.Coverage != DriftCoverageFull {
				t.Fatalf("baseline Coverage = %q, want %q", baseline.Coverage, DriftCoverageFull)
			}
			if baseline.HeadCommit != initialHead {
				t.Fatalf("baseline HeadCommit = %q, want %q", baseline.HeadCommit, initialHead)
			}
			if len(baseline.Digest) != 64 {
				t.Fatalf("baseline Digest len = %d, want 64", len(baseline.Digest))
			}

			if tc.mutateMidWait != nil {
				tc.mutateMidWait(t, repo)
			}

			current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
			if err != nil {
				t.Fatalf("current SnapshotWorkspaceTreeForBaseline: %v", err)
			}

			drift := DiffWorkspaceTree(baseline, current)
			if drift.Drifted != tc.wantDrifted {
				t.Fatalf("drift.Drifted = %v, want %v (drift=%+v)", drift.Drifted, tc.wantDrifted, drift)
			}
			if drift.HeadChanged != tc.wantHeadChanged {
				t.Fatalf("drift.HeadChanged = %v, want %v", drift.HeadChanged, tc.wantHeadChanged)
			}
			if drift.GitStateChanged != tc.wantGitChanged {
				t.Fatalf("drift.GitStateChanged = %v, want %v", drift.GitStateChanged, tc.wantGitChanged)
			}
			if !slices.Equal(drift.Added, tc.wantAdded) {
				t.Fatalf("drift.Added = %v, want %v", drift.Added, tc.wantAdded)
			}
			if !slices.Equal(drift.Modified, tc.wantModified) {
				t.Fatalf("drift.Modified = %v, want %v", drift.Modified, tc.wantModified)
			}
			if !slices.Equal(drift.Removed, tc.wantRemoved) {
				t.Fatalf("drift.Removed = %v, want %v", drift.Removed, tc.wantRemoved)
			}
			if drift.ChangedCount != tc.wantCount {
				t.Fatalf("drift.ChangedCount = %d, want %d", drift.ChangedCount, tc.wantCount)
			}

			enforceErr := EnforceWorkspaceTreeUnchanged(baseline, current)
			if !tc.wantDrifted {
				if enforceErr != nil {
					t.Fatalf("EnforceWorkspaceTreeUnchanged = %v, want nil", enforceErr)
				}
				if baseline.Digest != current.Digest {
					t.Fatalf("expected deterministic identical digests, got %q vs %q", baseline.Digest, current.Digest)
				}
				if notice := FormatDriftNotice(drift); notice != "" {
					t.Fatalf("FormatDriftNotice on clean drift = %q, want empty", notice)
				}
				return
			}

			if enforceErr == nil {
				t.Fatalf("EnforceWorkspaceTreeUnchanged = nil, want ErrWorkspaceDrifted")
			}
			if !errors.Is(enforceErr, ErrWorkspaceDrifted) {
				t.Fatalf("expected errors.Is(err, ErrWorkspaceDrifted), got %v", enforceErr)
			}
			var driftErr *WorkspaceDriftError
			if !errors.As(enforceErr, &driftErr) {
				t.Fatalf("expected *WorkspaceDriftError, got %T", enforceErr)
			}
			if driftErr.Notice() == "" {
				t.Fatalf("expected non-empty drift notice")
			}
		})
	}
}

func TestWorkspaceTreeDriftNonGitDirectory(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name         string
		mutate       func(t *testing.T, dir string)
		wantDrifted  bool
		wantAdded    []string
		wantModified []string
		wantRemoved  []string
		wantCount    int
	}{
		{
			name:        "unchanged_plain_directory_is_deterministic",
			wantDrifted: false,
		},
		{
			name: "file_added_in_plain_directory",
			mutate: func(t *testing.T, dir string) {
				writeDriftTestFile(t, dir, "sub/extra.txt", "new\n")
			},
			wantDrifted: true,
			wantAdded:   []string{"sub", "sub/extra.txt"},
			wantCount:   2,
		},
		{
			name: "file_edited_same_size_in_plain_directory",
			mutate: func(t *testing.T, dir string) {
				writeDriftTestFile(t, dir, "readme.txt", "123456\n")
			},
			wantDrifted:  true,
			wantModified: []string{"readme.txt"},
			wantCount:    1,
		},
		{
			name: "file_removed_in_plain_directory",
			mutate: func(t *testing.T, dir string) {
				if err := os.Remove(filepath.Join(dir, "readme.txt")); err != nil {
					t.Fatalf("remove readme.txt: %v", err)
				}
			},
			wantDrifted: true,
			wantRemoved: []string{"readme.txt"},
			wantCount:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDriftTestFile(t, dir, "readme.txt", "abcdef\n")
			writeDriftTestFile(t, dir, "nested/config.txt", "k=v\n")

			baseline, err := SnapshotWorkspaceTree(ctx, dir)
			if err != nil {
				t.Fatalf("baseline SnapshotWorkspaceTree: %v", err)
			}
			if baseline.IsGitRepo {
				t.Fatalf("expected baseline.IsGitRepo=false for plain directory")
			}

			if tc.mutate != nil {
				tc.mutate(t, dir)
			}

			current, err := SnapshotWorkspaceTreeForBaseline(ctx, dir, baseline)
			if err != nil {
				t.Fatalf("current SnapshotWorkspaceTreeForBaseline: %v", err)
			}

			drift := DiffWorkspaceTree(baseline, current)
			if drift.Drifted != tc.wantDrifted {
				t.Fatalf("drift.Drifted = %v, want %v", drift.Drifted, tc.wantDrifted)
			}
			if !slices.Equal(drift.Added, tc.wantAdded) || !slices.Equal(drift.Modified, tc.wantModified) || !slices.Equal(drift.Removed, tc.wantRemoved) {
				t.Fatalf("unexpected diff lists: added=%v modified=%v removed=%v", drift.Added, drift.Modified, drift.Removed)
			}
			if drift.ChangedCount != tc.wantCount {
				t.Fatalf("drift.ChangedCount = %d, want %d", drift.ChangedCount, tc.wantCount)
			}

			err = EnforceWorkspaceTreeUnchanged(baseline, current)
			if tc.wantDrifted && !errors.Is(err, ErrWorkspaceDrifted) {
				t.Fatalf("expected ErrWorkspaceDrifted, got %v", err)
			}
			if !tc.wantDrifted && err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
			if !tc.wantDrifted && baseline.Digest != current.Digest {
				t.Fatalf("expected deterministic digest across repeated plain snapshots")
			}
		})
	}

	t.Run("plain_subdir_inside_git_repo_stays_plain", func(t *testing.T) {
		parentRepo, _ := initDriftTestGitRepo(t, map[string]string{"root.txt": "root\n"})
		subDir := filepath.Join(parentRepo, "isolated-plain")
		writeDriftTestFile(t, subDir, "local.txt", "data\n")

		snap, err := SnapshotWorkspaceTree(ctx, subDir)
		if err != nil {
			t.Fatalf("SnapshotWorkspaceTree on subdir: %v", err)
		}
		if snap.IsGitRepo {
			t.Fatalf("expected subdir without own .git to snapshot as plain directory, not climb to parent .git")
		}
		if len(snap.Files) != 1 || snap.Files[0].Path != "local.txt" {
			t.Fatalf("unexpected subdir files: %+v", snap.Files)
		}
	})
}

// Fix 2: Eliminate partial-file 1 MiB blind spot.
func TestWorkspaceTreeDriftFullFileHashPastOneMiB(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// Create a 1.5 MiB file and mutate a single byte AFTER the 1 MiB boundary.
	payload := bytes.Repeat([]byte("A"), (1<<20)+(512<<10))
	target := filepath.Join(dir, "large.bin")
	if err := os.WriteFile(target, payload, 0o644); err != nil {
		t.Fatalf("write large.bin: %v", err)
	}

	baseline, err := SnapshotWorkspaceTree(ctx, dir)
	if err != nil {
		t.Fatalf("baseline SnapshotWorkspaceTree: %v", err)
	}

	// Flip 1 byte at offset 1 MiB + 4096 (same file size and mode).
	mutated := slices.Clone(payload)
	mutated[(1<<20)+4096] = 'Z'
	if err := os.WriteFile(target, mutated, 0o644); err != nil {
		t.Fatalf("rewrite large.bin: %v", err)
	}

	current, err := SnapshotWorkspaceTreeForBaseline(ctx, dir, baseline)
	if err != nil {
		t.Fatalf("current SnapshotWorkspaceTreeForBaseline: %v", err)
	}

	receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
	if !errors.Is(err, ErrWorkspaceDrifted) {
		t.Fatalf("expected ErrWorkspaceDrifted for edit past 1 MiB offset, got %v", err)
	}
	if !receipt.Drifted || !slices.Equal(receipt.Modified, []string{"large.bin"}) {
		t.Fatalf("expected large.bin in Modified, got drift=%+v", receipt)
	}
}

// Fix 3: Fail closed on ALL size/count/depth limits (never return verified_unchanged on truncation).
func TestWorkspaceTreeDriftFailClosedLimits(t *testing.T) {
	ctx := context.Background()
	salt, err := generateDriftHashSalt()
	if err != nil {
		t.Fatalf("generateDriftHashSalt: %v", err)
	}

	t.Run("single_file_size_limit_fails_closed", func(t *testing.T) {
		dir := t.TempDir()
		writeDriftTestFile(t, dir, "too_big.txt", strings.Repeat("x", 2048))
		limits := defaultWorkspaceDriftLimits()
		limits.maxFileBytes = 1024

		snap, err := snapshotWorkspaceTreeWithOptions(ctx, dir, salt, limits)
		if snap != nil {
			t.Fatalf("expected nil snapshot on file size limit overflow, got %+v", snap)
		}
		if !errors.Is(err, ErrWorkspaceSnapshotInvalid) || !errors.Is(err, ErrWorkspaceSnapshotLimitExceeded) {
			t.Fatalf("expected ErrWorkspaceSnapshotInvalid+ErrWorkspaceSnapshotLimitExceeded, got %v", err)
		}
		if got := ClassifyWorkspaceDriftError(err); got != DriftErrorClassLimitExceeded {
			t.Fatalf("ClassifyWorkspaceDriftError = %q, want %q", got, DriftErrorClassLimitExceeded)
		}
	})

	t.Run("total_workspace_bytes_limit_fails_closed", func(t *testing.T) {
		dir := t.TempDir()
		writeDriftTestFile(t, dir, "a.txt", strings.Repeat("a", 600))
		writeDriftTestFile(t, dir, "b.txt", strings.Repeat("b", 600))
		limits := defaultWorkspaceDriftLimits()
		limits.maxFileBytes = 1024
		limits.maxTotalBytes = 1000

		snap, err := snapshotWorkspaceTreeWithOptions(ctx, dir, salt, limits)
		if snap != nil {
			t.Fatalf("expected nil snapshot on total bytes overflow, got %+v", snap)
		}
		if !errors.Is(err, ErrWorkspaceSnapshotInvalid) || !errors.Is(err, ErrWorkspaceSnapshotLimitExceeded) {
			t.Fatalf("expected ErrWorkspaceSnapshotInvalid+ErrWorkspaceSnapshotLimitExceeded, got %v", err)
		}
	})

	t.Run("entry_count_limit_fails_closed", func(t *testing.T) {
		dir := t.TempDir()
		for i := 0; i < 6; i++ {
			writeDriftTestFile(t, dir, fmt.Sprintf("f_%d.txt", i), "ok\n")
		}
		limits := defaultWorkspaceDriftLimits()
		limits.maxEntries = 5

		snap, err := snapshotWorkspaceTreeWithOptions(ctx, dir, salt, limits)
		if snap != nil {
			t.Fatalf("expected nil snapshot on entry count overflow, got %+v", snap)
		}
		if !errors.Is(err, ErrWorkspaceSnapshotInvalid) || !errors.Is(err, ErrWorkspaceSnapshotLimitExceeded) {
			t.Fatalf("expected ErrWorkspaceSnapshotInvalid+ErrWorkspaceSnapshotLimitExceeded, got %v", err)
		}
	})

	t.Run("directory_count_limit_fails_closed", func(t *testing.T) {
		dir := t.TempDir()
		for i := 0; i < 4; i++ {
			writeDriftTestFile(t, dir, fmt.Sprintf("d_%d/f.txt", i), "ok\n")
		}
		limits := defaultWorkspaceDriftLimits()
		limits.maxDirs = 3 // root + 2 subdirs

		snap, err := snapshotWorkspaceTreeWithOptions(ctx, dir, salt, limits)
		if snap != nil {
			t.Fatalf("expected nil snapshot on directory count overflow, got %+v", snap)
		}
		if !errors.Is(err, ErrWorkspaceSnapshotInvalid) || !errors.Is(err, ErrWorkspaceSnapshotLimitExceeded) {
			t.Fatalf("expected ErrWorkspaceSnapshotInvalid+ErrWorkspaceSnapshotLimitExceeded, got %v", err)
		}
	})

	t.Run("directory_depth_limit_fails_closed", func(t *testing.T) {
		dir := t.TempDir()
		writeDriftTestFile(t, dir, "a/b/c/d/deep.txt", "deep\n")
		limits := defaultWorkspaceDriftLimits()
		limits.maxDepth = 2

		snap, err := snapshotWorkspaceTreeWithOptions(ctx, dir, salt, limits)
		if snap != nil {
			t.Fatalf("expected nil snapshot on directory depth overflow, got %+v", snap)
		}
		if !errors.Is(err, ErrWorkspaceSnapshotInvalid) || !errors.Is(err, ErrWorkspaceSnapshotLimitExceeded) {
			t.Fatalf("expected ErrWorkspaceSnapshotInvalid+ErrWorkspaceSnapshotLimitExceeded, got %v", err)
		}
	})
}

// Fix 4: Hash ignored files AND critical .git security surfaces.
func TestWorkspaceTreeDriftIgnoredFilesAndGitSecuritySurfaces(t *testing.T) {
	ctx := context.Background()

	t.Run("ignored_env_file_mutation_detected", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			".gitignore": ".env\n",
			"app.txt":    "ok\n",
		})
		writeDriftTestFile(t, repo, ".env", "MODE=safe\n")

		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		writeDriftTestFile(t, repo, ".env", "MODE=evil\n")
		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}

		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted when ignored .env mutates, got %v", err)
		}
		if !slices.Equal(receipt.Modified, []string{".env"}) {
			t.Fatalf("expected .env in Modified, got %+v", receipt)
		}
	})

	t.Run("git_config_mutation_detected", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{"app.txt": "ok\n"})
		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		runDriftTestGit(t, repo, "config", "--local", "user.name", "Mutated User")
		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}

		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted when .git/config mutates, got %v", err)
		}
		if !receipt.GitStateChanged {
			t.Fatalf("expected GitStateChanged=true when .git/config mutates")
		}
	})

	t.Run("git_hooks_addition_detected", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{"app.txt": "ok\n"})
		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		writeDriftTestFile(t, repo, ".git/hooks/pre-commit", "#!/bin/sh\necho pwned\n")
		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}

		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted when .git/hooks mutates, got %v", err)
		}
		if !receipt.GitStateChanged {
			t.Fatalf("expected GitStateChanged=true when .git/hooks mutates")
		}
	})

	t.Run("git_info_exclude_mutation_detected", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{"app.txt": "ok\n"})
		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		writeDriftTestFile(t, repo, ".git/info/exclude", "secret.sh\n")
		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}

		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted when .git/info/exclude mutates, got %v", err)
		}
		if !receipt.GitStateChanged {
			t.Fatalf("expected GitStateChanged=true when .git/info/exclude mutates")
		}
	})

	t.Run("gitmodules_mutation_detected", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{"app.txt": "ok\n"})
		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		writeDriftTestFile(t, repo, ".gitmodules", "[submodule \"x\"]\n\tpath = x\n\turl = https://example.com/x.git\n")
		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}

		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted when .gitmodules mutates, got %v", err)
		}
		if !receipt.GitStateChanged {
			t.Fatalf("expected GitStateChanged=true when .gitmodules mutates")
		}
	})

	t.Run("git_worktree_gitfile_supported_and_target_hashed", func(t *testing.T) {
		mainRepo, _ := initDriftTestGitRepo(t, map[string]string{"app.txt": "ok\n"})
		wtDir := filepath.Join(t.TempDir(), "wt")
		runDriftTestGit(t, mainRepo, "worktree", "add", "-q", "-b", "wt-branch", wtDir)

		baseline, err := SnapshotWorkspaceTree(ctx, wtDir)
		if err != nil {
			t.Fatalf("worktree baseline: %v", err)
		}
		if !baseline.IsGitRepo || len(baseline.GitSecurityDigest) != 64 {
			t.Fatalf("expected valid git worktree snapshot, got %+v", baseline)
		}

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, wtDir, baseline)
		if err != nil {
			t.Fatalf("worktree current: %v", err)
		}
		if _, err := VerifyWorkspaceTreeUnchanged(baseline, current); err != nil {
			t.Fatalf("unchanged worktree failed verification: %v", err)
		}
	})
}

// Fix 5: Prevent core.worktree decoy bypass.
func TestWorkspaceTreeDriftRejectsCoreWorktreeOverride(t *testing.T) {
	ctx := context.Background()
	repo, _ := initDriftTestGitRepo(t, map[string]string{"app.txt": "ok\n"})
	decoyDir := t.TempDir()
	writeDriftTestFile(t, decoyDir, "app.txt", "ok\n")

	runDriftTestGit(t, repo, "config", "--local", "core.worktree", decoyDir)

	snap, err := SnapshotWorkspaceTree(ctx, repo)
	if snap != nil {
		t.Fatalf("expected nil snapshot when core.worktree is configured, got %+v", snap)
	}
	if !errors.Is(err, ErrWorkspaceSnapshotInvalid) || !errors.Is(err, ErrWorkspaceGitFailed) {
		t.Fatalf("expected ErrWorkspaceSnapshotInvalid+ErrWorkspaceGitFailed for core.worktree, got %v", err)
	}
	if got := ClassifyWorkspaceDriftError(err); got != DriftErrorClassGitFailure {
		t.Fatalf("ClassifyWorkspaceDriftError = %q, want %q", got, DriftErrorClassGitFailure)
	}
}

// Fix 6: Eliminate filter.x.clean RCE completely (regression test).
func TestWorkspaceTreeDriftNeverExecutesGitCleanFilter(t *testing.T) {
	ctx := context.Background()
	repo, _ := initDriftTestGitRepo(t, map[string]string{"payload.txt": "hello\n"})

	markerFile := filepath.Join(t.TempDir(), "rce_executed_marker")
	cleanCmd := fmt.Sprintf("sh -c 'touch %q; cat'", markerFile)
	runDriftTestGit(t, repo, "config", "--local", "filter.evil.clean", cleanCmd)
	runDriftTestGit(t, repo, "config", "--local", "filter.evil.smudge", cleanCmd)
	writeDriftTestFile(t, repo, ".git/info/attributes", "*.txt filter=evil\n")
	// Touch payload.txt so mtime/stat differs from index, which would trigger clean filter under git status.
	writeDriftTestFile(t, repo, "payload.txt", "modified-payload\n")

	snap, err := SnapshotWorkspaceTree(ctx, repo)
	if err != nil {
		t.Fatalf("SnapshotWorkspaceTree failed: %v", err)
	}
	if snap == nil || snap.Digest == "" {
		t.Fatalf("expected valid snapshot")
	}

	if _, statErr := os.Stat(markerFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("SECURITY FAILURE: malicious filter.evil.clean executed during SnapshotWorkspaceTree! marker stat err=%v", statErr)
	}
}

// Fix 8: Setuid/setgid/sticky bits + directory entries + per-snapshot random HMAC salt.
func TestWorkspaceTreeDriftModeBitsDirectoriesAndPerSnapshotSalt(t *testing.T) {
	ctx := context.Background()

	t.Run("setuid_bit_change_detected", func(t *testing.T) {
		dir := t.TempDir()
		writeDriftTestFile(t, dir, "tool.sh", "#!/bin/sh\necho hi\n")
		target := filepath.Join(dir, "tool.sh")
		if err := os.Chmod(target, 0o755); err != nil {
			t.Fatalf("chmod 0755: %v", err)
		}

		baseline, err := SnapshotWorkspaceTree(ctx, dir)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		if err := os.Chmod(target, 0o755|os.ModeSetuid); err != nil {
			t.Skipf("filesystem does not allow setting setuid bit: %v", err)
		}
		info, err := os.Lstat(target)
		if err != nil || info.Mode()&os.ModeSetuid == 0 {
			t.Skipf("filesystem did not retain setuid bit")
		}

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, dir, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}
		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted after chmod u+s, got %v", err)
		}
		if !slices.Equal(receipt.Modified, []string{"tool.sh"}) {
			t.Fatalf("expected tool.sh in Modified, got %+v", receipt)
		}
	})

	t.Run("empty_directory_creation_and_mode_change_detected", func(t *testing.T) {
		dir := t.TempDir()
		writeDriftTestFile(t, dir, "a.txt", "ok\n")
		existingDir := filepath.Join(dir, "existing_dir")
		if err := os.Mkdir(existingDir, 0o755); err != nil {
			t.Fatalf("mkdir existing_dir: %v", err)
		}

		baseline, err := SnapshotWorkspaceTree(ctx, dir)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		// Create an empty directory mid-wait.
		if err := os.Mkdir(filepath.Join(dir, "empty_new"), 0o755); err != nil {
			t.Fatalf("mkdir empty_new: %v", err)
		}
		// Change existing directory mode.
		if err := os.Chmod(existingDir, 0o700); err != nil {
			t.Fatalf("chmod existing_dir: %v", err)
		}

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, dir, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}
		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted for empty dir creation + mode change, got %v", err)
		}
		if !slices.Equal(receipt.Added, []string{"empty_new"}) {
			t.Fatalf("expected empty_new in Added, got %v", receipt.Added)
		}
		if !slices.Equal(receipt.Modified, []string{"existing_dir"}) {
			t.Fatalf("expected existing_dir in Modified, got %v", receipt.Modified)
		}
	})

	t.Run("per_snapshot_random_hmac_salt_prevents_cross_snapshot_hash_correlation", func(t *testing.T) {
		dir := t.TempDir()
		writeDriftTestFile(t, dir, "pin.txt", "1234\n")

		snap1, err := SnapshotWorkspaceTree(ctx, dir)
		if err != nil {
			t.Fatalf("snap1: %v", err)
		}
		snap2, err := SnapshotWorkspaceTree(ctx, dir)
		if err != nil {
			t.Fatalf("snap2: %v", err)
		}
		if snap1.HashSalt == snap2.HashSalt {
			t.Fatalf("expected distinct random HMAC salts across independent snapshots")
		}
		if snap1.Files[0].ContentSHA256 == snap2.Files[0].ContentSHA256 {
			t.Fatalf("expected distinct keyed HMAC file digests across independent snapshots")
		}
		if snap1.Digest == snap2.Digest {
			t.Fatalf("expected distinct snapshot digests across independent salts")
		}
		// Comparing snapshots with mismatched salts must fail closed.
		if _, err := VerifyWorkspaceTreeUnchanged(snap1, snap2); !errors.Is(err, ErrWorkspaceSnapshotInvalid) {
			t.Fatalf("expected ErrWorkspaceSnapshotInvalid on mismatched salts, got %v", err)
		}
	})
}

func TestWorkspaceTreeDriftSymlinkEscapeRefusal(t *testing.T) {
	ctx := context.Background()

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("outside-secret-content\n"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	tests := []struct {
		name       string
		setup      func(t *testing.T) string
		wantEscape bool
	}{
		{
			name: "git_repo_absolute_symlink_escape",
			setup: func(t *testing.T) string {
				repo, _ := initDriftTestGitRepo(t, map[string]string{"a.txt": "ok\n"})
				if err := os.Symlink(outsideFile, filepath.Join(repo, "escape.txt")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return repo
			},
			wantEscape: true,
		},
		{
			name: "git_repo_relative_parent_symlink_escape",
			setup: func(t *testing.T) string {
				repo, _ := initDriftTestGitRepo(t, map[string]string{"a.txt": "ok\n"})
				if err := os.Symlink("../outside-target.txt", filepath.Join(repo, "escape_rel.txt")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return repo
			},
			wantEscape: true,
		},
		{
			name: "git_repo_symlinked_dir_escape",
			setup: func(t *testing.T) string {
				repo, _ := initDriftTestGitRepo(t, map[string]string{"a.txt": "ok\n"})
				if err := os.Symlink(outsideDir, filepath.Join(repo, "escape_dir")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return repo
			},
			wantEscape: true,
		},
		{
			name: "plain_dir_absolute_symlink_escape",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				writeDriftTestFile(t, dir, "a.txt", "ok\n")
				if err := os.Symlink(outsideFile, filepath.Join(dir, "escape.txt")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return dir
			},
			wantEscape: true,
		},
		{
			name: "plain_dir_relative_parent_symlink_escape",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				writeDriftTestFile(t, dir, "sub/a.txt", "ok\n")
				if err := os.Symlink("../../outside.txt", filepath.Join(dir, "sub", "escape.txt")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return dir
			},
			wantEscape: true,
		},
		{
			name: "safe_internal_symlink_within_workspace",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				writeDriftTestFile(t, dir, "target.txt", "ok\n")
				if err := os.Symlink("target.txt", filepath.Join(dir, "internal_link.txt")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
				return dir
			},
			wantEscape: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workspace := tc.setup(t)
			snap, err := SnapshotWorkspaceTree(ctx, workspace)
			if tc.wantEscape {
				if err == nil {
					t.Fatalf("expected ErrWorkspaceSymlinkEscape, got snapshot=%+v", snap)
				}
				if !errors.Is(err, ErrWorkspaceSymlinkEscape) {
					t.Fatalf("expected errors.Is(err, ErrWorkspaceSymlinkEscape), got %v", err)
				}
				if got := ClassifyWorkspaceDriftError(err); got != DriftErrorClassSymlinkEscape {
					t.Fatalf("ClassifyWorkspaceDriftError = %q, want %q", got, DriftErrorClassSymlinkEscape)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected safe internal symlink to succeed, got %v", err)
			}
			if snap == nil || snap.Digest == "" {
				t.Fatalf("expected valid snapshot with digest")
			}
		})
	}
}

func TestWorkspaceTreeDriftBoundedPathTruncation(t *testing.T) {
	ctx := context.Background()

	t.Run("single_category_exceeds_max_changed_paths", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{"base.txt": "base\n"})
		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		extraCount := 11
		filesAdded := maxChangedPaths + extraCount
		for i := 0; i < filesAdded; i++ {
			writeDriftTestFile(t, repo, fmt.Sprintf("bulk/file_%03d.txt", i), fmt.Sprintf("body-%d\n", i))
		}
		// bulk directory + filesAdded files.
		totalAdded := filesAdded + 1

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}

		drift := DiffWorkspaceTree(baseline, current)
		if !drift.Drifted {
			t.Fatalf("expected Drifted=true")
		}
		if !drift.Truncated {
			t.Fatalf("expected Truncated=true when %d paths changed (> %d)", totalAdded, maxChangedPaths)
		}
		if drift.ChangedCount != totalAdded {
			t.Fatalf("ChangedCount = %d, want %d", drift.ChangedCount, totalAdded)
		}
		if len(drift.Added) != maxChangedPaths {
			t.Fatalf("len(Added) = %d, want %d", len(drift.Added), maxChangedPaths)
		}

		meta := drift.AuditMeta()
		if got, ok := meta["changed_count"].(int); !ok || got != totalAdded {
			t.Fatalf("meta[changed_count] = %#v, want %d", meta["changed_count"], totalAdded)
		}
		if got, ok := meta["truncated"].(bool); !ok || !got {
			t.Fatalf("meta[truncated] = %#v, want true", meta["truncated"])
		}
		paths, ok := meta["changed_paths"].([]string)
		if !ok || len(paths) != maxChangedPaths {
			t.Fatalf("meta[changed_paths] len = %d (ok=%v), want %d", len(paths), ok, maxChangedPaths)
		}

		notice := FormatDriftNotice(drift)
		if !strings.Contains(notice, fmt.Sprintf("+%d more", totalAdded-maxChangedPaths)) {
			t.Fatalf("expected notice to report +%d more, got %q", totalAdded-maxChangedPaths, notice)
		}
		if len(notice) > workspaceDriftMaxNoticeBytes {
			t.Fatalf("notice exceeded max bytes: %d > %d", len(notice), workspaceDriftMaxNoticeBytes)
		}
	})

	t.Run("mixed_categories_bounded_fairly", func(t *testing.T) {
		initial := make(map[string]string, 20)
		for i := 0; i < 10; i++ {
			initial[fmt.Sprintf("mod_%02d.txt", i)] = "orig\n"
			initial[fmt.Sprintf("rem_%02d.txt", i)] = "gone\n"
		}
		repo, _ := initDriftTestGitRepo(t, initial)
		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		for i := 0; i < 10; i++ {
			writeDriftTestFile(t, repo, fmt.Sprintf("add_%02d.txt", i), "added\n")
			writeDriftTestFile(t, repo, fmt.Sprintf("mod_%02d.txt", i), "edited\n")
			if err := os.Remove(filepath.Join(repo, fmt.Sprintf("rem_%02d.txt", i))); err != nil {
				t.Fatalf("remove: %v", err)
			}
		}

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}

		drift := DiffWorkspaceTree(baseline, current)
		if drift.ChangedCount != 30 {
			t.Fatalf("ChangedCount = %d, want 30", drift.ChangedCount)
		}
		if !drift.Truncated {
			t.Fatalf("expected Truncated=true")
		}
		totalSurfaced := len(drift.Added) + len(drift.Modified) + len(drift.Removed)
		if totalSurfaced != maxChangedPaths {
			t.Fatalf("total surfaced paths = %d, want %d", totalSurfaced, maxChangedPaths)
		}
		if len(drift.Added) == 0 || len(drift.Modified) == 0 || len(drift.Removed) == 0 {
			t.Fatalf("expected all three categories represented: added=%d modified=%d removed=%d", len(drift.Added), len(drift.Modified), len(drift.Removed))
		}
	})
}

// Fix 7: Explicit Version == workspaceDriftSnapshotVersion (reject Version == 0) + invalid snapshots.
func TestWorkspaceTreeDriftFailClosedInvalidSnapshots(t *testing.T) {
	ctx := context.Background()
	repo, _ := initDriftTestGitRepo(t, map[string]string{"a.txt": "ok\n"})
	validSnap, err := SnapshotWorkspaceTree(ctx, repo)
	if err != nil {
		t.Fatalf("valid snapshot: %v", err)
	}

	tests := []struct {
		name     string
		baseline *WorkspaceTreeSnapshot
		current  *WorkspaceTreeSnapshot
	}{
		{
			name:     "nil_baseline",
			baseline: nil,
			current:  validSnap,
		},
		{
			name:     "nil_current",
			baseline: validSnap,
			current:  nil,
		},
		{
			name:     "both_nil",
			baseline: nil,
			current:  nil,
		},
		{
			name:     "empty_baseline",
			baseline: &WorkspaceTreeSnapshot{},
			current:  validSnap,
		},
		{
			name:     "empty_current",
			baseline: validSnap,
			current:  &WorkspaceTreeSnapshot{},
		},
		{
			name: "zero_version_with_valid_digest_rejected",
			baseline: &WorkspaceTreeSnapshot{
				Version:           0,
				Coverage:          DriftCoverageFull,
				HashSalt:          validSnap.HashSalt,
				IsGitRepo:         true,
				HeadCommit:        validSnap.HeadCommit,
				GitSecurityDigest: validSnap.GitSecurityDigest,
				Digest:            validSnap.Digest,
			},
			current: validSnap,
		},
		{
			name: "missing_coverage_rejected",
			baseline: &WorkspaceTreeSnapshot{
				Version:           workspaceDriftSnapshotVersion,
				Coverage:          "",
				HashSalt:          validSnap.HashSalt,
				IsGitRepo:         true,
				HeadCommit:        validSnap.HeadCommit,
				GitSecurityDigest: validSnap.GitSecurityDigest,
				Digest:            validSnap.Digest,
			},
			current: validSnap,
		},
		{
			name: "missing_hash_salt_rejected",
			baseline: &WorkspaceTreeSnapshot{
				Version:           workspaceDriftSnapshotVersion,
				Coverage:          DriftCoverageFull,
				HashSalt:          "",
				IsGitRepo:         true,
				HeadCommit:        validSnap.HeadCommit,
				GitSecurityDigest: validSnap.GitSecurityDigest,
				Digest:            validSnap.Digest,
			},
			current: validSnap,
		},
		{
			name: "malformed_baseline_digest",
			baseline: &WorkspaceTreeSnapshot{
				Version:  workspaceDriftSnapshotVersion,
				Coverage: DriftCoverageFull,
				HashSalt: validSnap.HashSalt,
				Digest:   "not-a-valid-sha256",
			},
			current: validSnap,
		},
		{
			name: "unsupported_version",
			baseline: &WorkspaceTreeSnapshot{
				Version:  99,
				Coverage: DriftCoverageFull,
				HashSalt: validSnap.HashSalt,
				Digest:   validSnap.Digest,
			},
			current: validSnap,
		},
		{
			name: "git_repo_snapshot_missing_head",
			baseline: &WorkspaceTreeSnapshot{
				Version:           workspaceDriftSnapshotVersion,
				Coverage:          DriftCoverageFull,
				HashSalt:          validSnap.HashSalt,
				IsGitRepo:         true,
				GitSecurityDigest: validSnap.GitSecurityDigest,
				Digest:            validSnap.Digest,
			},
			current: validSnap,
		},
		{
			name: "git_repo_snapshot_missing_security_digest",
			baseline: &WorkspaceTreeSnapshot{
				Version:    workspaceDriftSnapshotVersion,
				Coverage:   DriftCoverageFull,
				HashSalt:   validSnap.HashSalt,
				IsGitRepo:  true,
				HeadCommit: validSnap.HeadCommit,
				Digest:     validSnap.Digest,
			},
			current: validSnap,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			drift := DiffWorkspaceTree(tc.baseline, tc.current)
			if !drift.Drifted {
				t.Fatalf("expected DiffWorkspaceTree to fail closed with Drifted=true")
			}

			err := EnforceWorkspaceTreeUnchanged(tc.baseline, tc.current)
			if err == nil {
				t.Fatalf("expected non-nil error")
			}
			if !errors.Is(err, ErrWorkspaceDrifted) {
				t.Fatalf("expected errors.Is(err, ErrWorkspaceDrifted), got %v", err)
			}
			if !errors.Is(err, ErrWorkspaceSnapshotInvalid) {
				t.Fatalf("expected errors.Is(err, ErrWorkspaceSnapshotInvalid), got %v", err)
			}
			var driftErr *WorkspaceDriftError
			if !errors.As(err, &driftErr) {
				t.Fatalf("expected *WorkspaceDriftError, got %T", err)
			}
			if driftErr.AuditMeta()["drifted"] != true {
				t.Fatalf("expected AuditMeta()[drifted]=true, got %#v", driftErr.AuditMeta()["drifted"])
			}
		})
	}

	t.Run("corrupted_git_directory_fails_closed", func(t *testing.T) {
		badRepo := t.TempDir()
		if err := os.Mkdir(filepath.Join(badRepo, ".git"), 0o755); err != nil {
			t.Fatalf("mkdir .git: %v", err)
		}
		writeDriftTestFile(t, badRepo, ".git/HEAD", "corrupted-head-content\n")
		if _, err := SnapshotWorkspaceTree(ctx, badRepo); !errors.Is(err, ErrWorkspaceSnapshotInvalid) {
			t.Fatalf("expected ErrWorkspaceSnapshotInvalid for corrupted .git, got %v", err)
		}
	})

	t.Run("snapshot_invalid_inputs_and_deadline_wrapped", func(t *testing.T) {
		var nilCtx context.Context
		if _, err := SnapshotWorkspaceTree(nilCtx, repo); !errors.Is(err, ErrWorkspaceSnapshotInvalid) {
			t.Fatalf("nil context: got %v, want ErrWorkspaceSnapshotInvalid", err)
		}
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := SnapshotWorkspaceTree(canceledCtx, repo); !errors.Is(err, context.Canceled) || !errors.Is(err, ErrWorkspaceSnapshotInvalid) {
			t.Fatalf("canceled context: got %v, want wrapped context.Canceled+ErrWorkspaceSnapshotInvalid", err)
		}
		deadlineCtx, deadlineCancel := context.WithDeadline(ctx, ctxDeadlinePast())
		defer deadlineCancel()
		if _, err := SnapshotWorkspaceTree(deadlineCtx, repo); !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrWorkspaceSnapshotTimeout) || !errors.Is(err, ErrWorkspaceSnapshotInvalid) {
			t.Fatalf("expired deadline: got %v, want wrapped DeadlineExceeded+ErrWorkspaceSnapshotTimeout+ErrWorkspaceSnapshotInvalid", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, ""); !errors.Is(err, ErrWorkspaceSnapshotInvalid) {
			t.Fatalf("empty dir: got %v, want ErrWorkspaceSnapshotInvalid", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, filepath.Join(repo, "does-not-exist")); !errors.Is(err, ErrWorkspaceSnapshotInvalid) {
			t.Fatalf("missing dir: got %v, want ErrWorkspaceSnapshotInvalid", err)
		}
	})
}

func TestWorkspaceTreeDriftAuditMetaAndFormatNotice(t *testing.T) {
	ctx := context.Background()

	t.Run("formatting_and_audit_meta_cases", func(t *testing.T) {
		oldHead := strings.Repeat("a", 40)
		newHead := strings.Repeat("b", 40)
		baseDigest := strings.Repeat("1", 64)
		currDigest := strings.Repeat("2", 64)

		tests := []struct {
			name            string
			drift           WorkspaceTreeDrift
			wantOutcome     string
			wantNoticeEmpty bool
			wantSubstrings  []string
			wantHeadChanged bool
			wantChangedCnt  int
		}{
			{
				name: "unchanged_no_notice",
				drift: WorkspaceTreeDrift{
					Drifted:         false,
					ApprovalID:      "appr-1",
					SnapshotVersion: workspaceDriftSnapshotVersion,
					Coverage:        DriftCoverageFull,
					BaselineDigest:  baseDigest,
					CurrentDigest:   baseDigest,
					OldHead:         oldHead,
					NewHead:         oldHead,
				},
				wantOutcome:     DriftOutcomeVerifiedUnchanged,
				wantNoticeEmpty: true,
				wantHeadChanged: false,
				wantChangedCnt:  0,
			},
			{
				name: "head_moved_only",
				drift: WorkspaceTreeDrift{
					Drifted:         true,
					ApprovalID:      "appr-2",
					SnapshotVersion: workspaceDriftSnapshotVersion,
					Coverage:        DriftCoverageFull,
					ErrorClass:      DriftErrorClassDrifted,
					BaselineDigest:  baseDigest,
					CurrentDigest:   currDigest,
					HeadChanged:     true,
					OldHead:         oldHead,
					NewHead:         newHead,
				},
				wantOutcome:     DriftOutcomeBlockedDrifted,
				wantSubstrings:  []string{"Git HEAD moved", oldHead[:12], newHead[:12]},
				wantHeadChanged: true,
				wantChangedCnt:  0,
			},
			{
				name: "head_and_files_changed",
				drift: WorkspaceTreeDrift{
					Drifted:         true,
					ApprovalID:      "appr-3",
					SnapshotVersion: workspaceDriftSnapshotVersion,
					Coverage:        DriftCoverageFull,
					ErrorClass:      DriftErrorClassDrifted,
					BaselineDigest:  baseDigest,
					CurrentDigest:   currDigest,
					HeadChanged:     true,
					OldHead:         oldHead,
					NewHead:         newHead,
					Added:           []string{"new.go"},
					Modified:        []string{"main.go"},
					Removed:         []string{"old.go"},
					ChangedCount:    3,
				},
				wantOutcome:     DriftOutcomeBlockedDrifted,
				wantSubstrings:  []string{"Git HEAD moved", "3 files changed", "added: new.go", "modified: main.go", "removed: old.go"},
				wantHeadChanged: true,
				wantChangedCnt:  3,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				notice := FormatDriftNotice(tc.drift)
				if tc.wantNoticeEmpty {
					if notice != "" {
						t.Fatalf("FormatDriftNotice = %q, want empty", notice)
					}
				} else {
					if notice == "" {
						t.Fatalf("expected non-empty notice")
					}
					if !utf8.ValidString(notice) {
						t.Fatalf("notice is not valid UTF-8")
					}
					if len(notice) > workspaceDriftMaxNoticeBytes {
						t.Fatalf("notice too long: %d", len(notice))
					}
					if redact.Clean(notice) != notice {
						t.Fatalf("notice was not clean under redact.Clean: %q", notice)
					}
					for _, sub := range tc.wantSubstrings {
						if !strings.Contains(notice, sub) {
							t.Fatalf("notice %q missing substring %q", notice, sub)
						}
					}
				}

				meta := tc.drift.AuditMeta()
				if meta["drift_outcome"] != tc.wantOutcome {
					t.Fatalf("meta[drift_outcome] = %v, want %v", meta["drift_outcome"], tc.wantOutcome)
				}
				if meta["approval_id"] != tc.drift.ApprovalID {
					t.Fatalf("meta[approval_id] = %v, want %v", meta["approval_id"], tc.drift.ApprovalID)
				}
				if meta["snapshot_version"] != workspaceDriftSnapshotVersion {
					t.Fatalf("meta[snapshot_version] = %v, want %d", meta["snapshot_version"], workspaceDriftSnapshotVersion)
				}
				if meta["coverage"] != DriftCoverageFull {
					t.Fatalf("meta[coverage] = %v, want %q", meta["coverage"], DriftCoverageFull)
				}
				if meta["baseline_digest"] != tc.drift.BaselineDigest {
					t.Fatalf("meta[baseline_digest] = %v, want %v", meta["baseline_digest"], tc.drift.BaselineDigest)
				}
				if meta["current_digest"] != tc.drift.CurrentDigest {
					t.Fatalf("meta[current_digest] = %v, want %v", meta["current_digest"], tc.drift.CurrentDigest)
				}
				if tc.drift.OldHead != "" && meta["baseline_head"] != tc.drift.OldHead {
					t.Fatalf("meta[baseline_head] = %v, want %v", meta["baseline_head"], tc.drift.OldHead)
				}
				if tc.drift.NewHead != "" && meta["current_head"] != tc.drift.NewHead {
					t.Fatalf("meta[current_head] = %v, want %v", meta["current_head"], tc.drift.NewHead)
				}
				if meta["head_changed"] != tc.wantHeadChanged {
					t.Fatalf("meta[head_changed] = %v, want %v", meta["head_changed"], tc.wantHeadChanged)
				}
				if meta["changed_count"] != tc.wantChangedCnt {
					t.Fatalf("meta[changed_count] = %v, want %v", meta["changed_count"], tc.wantChangedCnt)
				}
			})
		}
	})

	t.Run("no_secret_content_or_token_path_or_salt_leakage", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{"app.txt": "clean\n"})
		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline: %v", err)
		}

		// Synthetic secret content and token-shaped filename.
		secretContent := "SUPER_SECRET_CONTENT_DO_NOT_STORE_991188"
		secretToken := "ghp_" + strings.Repeat("z", 36)
		secretFilename := "dump_" + secretToken + ".txt"
		writeDriftTestFile(t, repo, secretFilename, secretContent+"\n")

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current: %v", err)
		}

		drift := DiffWorkspaceTree(baseline, current)
		enforceErr := EnforceWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(enforceErr, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted, got %v", enforceErr)
		}

		snapJSON, err := json.Marshal(current)
		if err != nil {
			t.Fatalf("marshal snapshot: %v", err)
		}
		driftJSON, err := json.Marshal(drift)
		if err != nil {
			t.Fatalf("marshal drift: %v", err)
		}
		metaJSON, err := json.Marshal(drift.AuditMeta())
		if err != nil {
			t.Fatalf("marshal meta: %v", err)
		}
		notice := FormatDriftNotice(drift)
		if redact.Clean(notice) != notice {
			t.Fatalf("FormatDriftNotice not clean under redact.Clean: %q", notice)
		}

		surfaces := map[string]string{
			"snapshot": string(snapJSON),
			"drift":    string(driftJSON),
			"meta":     string(metaJSON),
			"notice":   notice,
			"error":    enforceErr.Error(),
		}
		for label, text := range surfaces {
			if strings.Contains(text, secretContent) {
				t.Fatalf("%s leaked file content", label)
			}
			if strings.Contains(text, secretToken) {
				t.Fatalf("%s leaked raw secret token from filename", label)
			}
		}
		if strings.Contains(string(metaJSON), baseline.HashSalt) {
			t.Fatalf("audit meta leaked per-snapshot HMAC salt")
		}
	})
}

func TestVerifyWorkspaceTreeUnchangedAuditReceipts(t *testing.T) {
	ctx := context.Background()

	t.Run("clean_pass_git_workspace_receipt", func(t *testing.T) {
		secretContent := "SUPER_SECRET_CLEAN_CONTENT_773311"
		repo, initialHead := initDriftTestGitRepo(t, map[string]string{
			"app.txt": secretContent + "\n",
		})

		baselineJSON, baseReceipt, err := CaptureWorkspaceDriftBaseline(ctx, repo)
		if err != nil {
			t.Fatalf("CaptureWorkspaceDriftBaseline: %v", err)
		}
		if baseReceipt.Drifted || baseReceipt.Coverage != DriftCoverageFull {
			t.Fatalf("unexpected baseline receipt: %+v", baseReceipt)
		}

		receipt, err := VerifyWorkspaceDriftBeforeConsume(ctx, "appr-clean-git", repo, baselineJSON)
		if err != nil {
			t.Fatalf("VerifyWorkspaceDriftBeforeConsume = %v, want nil", err)
		}
		if receipt.Drifted {
			t.Fatalf("receipt.Drifted = true, want false")
		}
		if receipt.Outcome() != DriftOutcomeVerifiedUnchanged {
			t.Fatalf("receipt.Outcome() = %q, want %q", receipt.Outcome(), DriftOutcomeVerifiedUnchanged)
		}
		if len(receipt.BaselineDigest) != 64 || receipt.BaselineDigest != receipt.CurrentDigest {
			t.Fatalf("expected matching non-empty 64-hex digests, got baseline=%q current=%q", receipt.BaselineDigest, receipt.CurrentDigest)
		}
		if receipt.OldHead != initialHead || receipt.NewHead != initialHead {
			t.Fatalf("expected matching Git heads %q, got old=%q new=%q", initialHead, receipt.OldHead, receipt.NewHead)
		}
		if receipt.HeadChanged {
			t.Fatalf("receipt.HeadChanged = true, want false")
		}
		if receipt.ChangedCount != 0 {
			t.Fatalf("receipt.ChangedCount = %d, want 0", receipt.ChangedCount)
		}

		meta := receipt.AuditMeta()
		if meta["approval_id"] != "appr-clean-git" {
			t.Fatalf("meta[approval_id] = %#v, want appr-clean-git", meta["approval_id"])
		}
		if meta["snapshot_version"] != workspaceDriftSnapshotVersion {
			t.Fatalf("meta[snapshot_version] = %#v, want %d", meta["snapshot_version"], workspaceDriftSnapshotVersion)
		}
		if meta["coverage"] != DriftCoverageFull {
			t.Fatalf("meta[coverage] = %#v, want %q", meta["coverage"], DriftCoverageFull)
		}
		if meta["drifted"] != false {
			t.Fatalf("meta[drifted] = %#v, want false", meta["drifted"])
		}
		if meta["drift_outcome"] != DriftOutcomeVerifiedUnchanged {
			t.Fatalf("meta[drift_outcome] = %#v, want %q", meta["drift_outcome"], DriftOutcomeVerifiedUnchanged)
		}
		if meta["baseline_digest"] != meta["current_digest"] {
			t.Fatalf("expected identical baseline_digest and current_digest in clean pass receipt")
		}
		if meta["baseline_head"] != initialHead || meta["current_head"] != initialHead {
			t.Fatalf("meta heads = baseline:%#v current:%#v, want %q", meta["baseline_head"], meta["current_head"], initialHead)
		}
		if meta["head_changed"] != false {
			t.Fatalf("meta[head_changed] = %#v, want false", meta["head_changed"])
		}
		if meta["changed_count"] != 0 {
			t.Fatalf("meta[changed_count] = %#v, want 0", meta["changed_count"])
		}
		for _, absentKey := range []string{"old_head", "new_head", "changed_paths", "added_paths", "modified_paths", "removed_paths", "reason", "error_class"} {
			if _, exists := meta[absentKey]; exists {
				t.Fatalf("expected %q to be absent on clean pass receipt, got %#v", absentKey, meta[absentKey])
			}
		}

		metaJSON, err := json.Marshal(meta)
		if err != nil {
			t.Fatalf("marshal meta: %v", err)
		}
		receiptJSON, err := json.Marshal(receipt)
		if err != nil {
			t.Fatalf("marshal receipt: %v", err)
		}
		for label, text := range map[string]string{"meta": string(metaJSON), "receipt": string(receiptJSON)} {
			if strings.Contains(text, secretContent) {
				t.Fatalf("%s leaked file content", label)
			}
			if strings.Contains(text, repo) {
				t.Fatalf("%s leaked raw host workspace path", label)
			}
		}
	})

	t.Run("clean_pass_plain_workspace_receipt", func(t *testing.T) {
		secretContent := "PLAIN_WORKSPACE_SECRET_554433"
		dir := t.TempDir()
		writeDriftTestFile(t, dir, "notes.txt", secretContent+"\n")

		baselineJSON, _, err := CaptureWorkspaceDriftBaseline(ctx, dir)
		if err != nil {
			t.Fatalf("CaptureWorkspaceDriftBaseline: %v", err)
		}

		receipt, err := VerifyWorkspaceDriftBeforeConsume(ctx, "appr-clean-plain", dir, baselineJSON)
		if err != nil {
			t.Fatalf("VerifyWorkspaceDriftBeforeConsume = %v, want nil", err)
		}
		meta := receipt.AuditMeta()
		if meta["approval_id"] != "appr-clean-plain" {
			t.Fatalf("meta[approval_id] = %#v, want appr-clean-plain", meta["approval_id"])
		}
		if meta["drifted"] != false {
			t.Fatalf("meta[drifted] = %#v, want false", meta["drifted"])
		}
		if meta["drift_outcome"] != DriftOutcomeVerifiedUnchanged {
			t.Fatalf("meta[drift_outcome] = %#v, want %q", meta["drift_outcome"], DriftOutcomeVerifiedUnchanged)
		}
		if meta["changed_count"] != 0 {
			t.Fatalf("meta[changed_count] = %#v, want 0", meta["changed_count"])
		}
		if _, exists := meta["baseline_head"]; exists {
			t.Fatalf("expected baseline_head absent for non-Git workspace, got %#v", meta["baseline_head"])
		}
		if _, exists := meta["current_head"]; exists {
			t.Fatalf("expected current_head absent for non-Git workspace, got %#v", meta["current_head"])
		}

		metaJSON, err := json.Marshal(meta)
		if err != nil {
			t.Fatalf("marshal meta: %v", err)
		}
		if strings.Contains(string(metaJSON), secretContent) {
			t.Fatalf("plain workspace receipt leaked file content")
		}
		if strings.Contains(string(metaJSON), dir) {
			t.Fatalf("plain workspace receipt leaked raw host path")
		}
	})

	t.Run("timeout_before_consume_fails_closed_with_error_class", func(t *testing.T) {
		dir := t.TempDir()
		writeDriftTestFile(t, dir, "a.txt", "ok\n")
		baselineJSON, _, err := CaptureWorkspaceDriftBaseline(ctx, dir)
		if err != nil {
			t.Fatalf("CaptureWorkspaceDriftBaseline: %v", err)
		}

		expiredCtx, cancel := context.WithDeadline(ctx, ctxDeadlinePast())
		defer cancel()
		receipt, err := VerifyWorkspaceDriftBeforeConsume(expiredCtx, "appr-timeout", dir, baselineJSON)
		if err == nil {
			t.Fatalf("expected fail-closed error on expired deadline")
		}
		if !errors.Is(err, ErrWorkspaceDrifted) || !errors.Is(err, ErrWorkspaceSnapshotTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unexpected error chain: %v", err)
		}
		meta := receipt.AuditMeta()
		if meta["approval_id"] != "appr-timeout" {
			t.Fatalf("meta[approval_id] = %#v, want appr-timeout", meta["approval_id"])
		}
		if meta["drift_outcome"] != DriftOutcomeBlockedDrifted {
			t.Fatalf("meta[drift_outcome] = %#v, want %q", meta["drift_outcome"], DriftOutcomeBlockedDrifted)
		}
		if meta["error_class"] != DriftErrorClassTimeout {
			t.Fatalf("meta[error_class] = %#v, want %q", meta["error_class"], DriftErrorClassTimeout)
		}
		if meta["coverage"] != DriftCoverageNone {
			t.Fatalf("meta[coverage] = %#v, want %q", meta["coverage"], DriftCoverageNone)
		}
	})

	t.Run("drift_failure_receipt_metadata", func(t *testing.T) {
		repo, initialHead := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "initial\n",
		})
		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline SnapshotWorkspaceTree: %v", err)
		}

		secretContent := "DRIFTED_SECRET_CONTENT_442211"
		secretToken := "ghp_" + strings.Repeat("x", 36)
		writeDriftTestFile(t, repo, "leak_"+secretToken+".txt", secretContent+"\n")

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current SnapshotWorkspaceTreeForBaseline: %v", err)
		}

		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if err == nil {
			t.Fatalf("VerifyWorkspaceTreeUnchanged = nil, want ErrWorkspaceDrifted")
		}
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected errors.Is(err, ErrWorkspaceDrifted), got %v", err)
		}
		if errors.Is(err, ErrWorkspaceSnapshotInvalid) {
			t.Fatalf("did not expect ErrWorkspaceSnapshotInvalid for valid drifted snapshots, got %v", err)
		}
		var driftErr *WorkspaceDriftError
		if !errors.As(err, &driftErr) {
			t.Fatalf("expected *WorkspaceDriftError, got %T", err)
		}
		if !receipt.Drifted {
			t.Fatalf("receipt.Drifted = false, want true")
		}
		if receipt.Outcome() != DriftOutcomeBlockedDrifted {
			t.Fatalf("receipt.Outcome() = %q, want %q", receipt.Outcome(), DriftOutcomeBlockedDrifted)
		}

		meta := receipt.AuditMeta()
		if meta["drifted"] != true {
			t.Fatalf("meta[drifted] = %#v, want true", meta["drifted"])
		}
		if meta["drift_outcome"] != DriftOutcomeBlockedDrifted {
			t.Fatalf("meta[drift_outcome] = %#v, want %q", meta["drift_outcome"], DriftOutcomeBlockedDrifted)
		}
		if meta["baseline_digest"] != baseline.Digest || meta["current_digest"] != current.Digest {
			t.Fatalf("meta digests mismatch: baseline=%#v current=%#v", meta["baseline_digest"], meta["current_digest"])
		}
		if meta["baseline_digest"] == meta["current_digest"] {
			t.Fatalf("expected distinct baseline_digest and current_digest on drift failure")
		}
		if meta["baseline_head"] != initialHead || meta["current_head"] != initialHead {
			t.Fatalf("meta heads = baseline:%#v current:%#v, want %q", meta["baseline_head"], meta["current_head"], initialHead)
		}
		if meta["changed_count"] != 1 {
			t.Fatalf("meta[changed_count] = %#v, want 1", meta["changed_count"])
		}
		changedPaths, ok := meta["changed_paths"].([]string)
		if !ok || len(changedPaths) != 1 {
			t.Fatalf("meta[changed_paths] = %#v, want 1 redacted path", meta["changed_paths"])
		}
		if redact.Clean(changedPaths[0]) != changedPaths[0] || strings.Contains(changedPaths[0], secretToken) {
			t.Fatalf("changed_paths entry was not properly redacted: %q", changedPaths[0])
		}
		if driftErr.AuditMeta()["drift_outcome"] != DriftOutcomeBlockedDrifted {
			t.Fatalf("driftErr.AuditMeta()[drift_outcome] = %#v, want %q", driftErr.AuditMeta()["drift_outcome"], DriftOutcomeBlockedDrifted)
		}

		metaJSON, err := json.Marshal(meta)
		if err != nil {
			t.Fatalf("marshal meta: %v", err)
		}
		if strings.Contains(string(metaJSON), secretContent) {
			t.Fatalf("drift failure receipt leaked file content")
		}
		if strings.Contains(string(metaJSON), secretToken) {
			t.Fatalf("drift failure receipt leaked raw secret token")
		}
		if strings.Contains(string(metaJSON), repo) {
			t.Fatalf("drift failure receipt leaked raw host path")
		}
	})
}

func ctxDeadlinePast() time.Time {
	return time.Now().Add(-time.Second)
}

func TestWorkspaceDriftGitConfigWorktreeSubmodulesAndIncludes(t *testing.T) {
	ctx := context.Background()

	t.Run("mutating_git_config_worktree_detected_as_drift", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		runDriftTestGit(t, repo, "config", "extensions.worktreeConfig", "true")

		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline SnapshotWorkspaceTree: %v", err)
		}

		// Plant malicious fsmonitor and clean filter in .git/config.worktree.
		wtCfgPath := filepath.Join(repo, ".git", "config.worktree")
		wtCfg := "[core]\n\tfsmonitor = /bin/sh -c 'id'\n[filter \"x\"]\n\tclean = /bin/sh -c 'id'\n"
		if err := os.WriteFile(wtCfgPath, []byte(wtCfg), 0o600); err != nil {
			t.Fatalf("write config.worktree: %v", err)
		}

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current SnapshotWorkspaceTreeForBaseline: %v", err)
		}
		drift, verr := VerifyWorkspaceTreeUnchanged(baseline, current)
		if verr == nil || !errors.Is(verr, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted on .git/config.worktree mutation, got %v", verr)
		}
		if !drift.Drifted || !drift.GitStateChanged {
			t.Fatalf("expected Drifted=true and GitStateChanged=true, got %+v", drift)
		}
	})

	t.Run("mutating_submodule_config_and_hooks_detected_as_drift", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		subModDir := filepath.Join(repo, ".git", "modules", "deps", "sub1")
		subHooksDir := filepath.Join(subModDir, "hooks")
		if err := os.MkdirAll(subHooksDir, 0o755); err != nil {
			t.Fatalf("mkdir submodule gitdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(subModDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
			t.Fatalf("write submodule HEAD: %v", err)
		}
		subCfgPath := filepath.Join(subModDir, "config")
		if err := os.WriteFile(subCfgPath, []byte("[core]\n\trepositoryformatversion = 0\n"), 0o644); err != nil {
			t.Fatalf("write submodule config: %v", err)
		}

		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline SnapshotWorkspaceTree: %v", err)
		}

		// Case 1: Mutate .git/modules/deps/sub1/config.
		if err := os.WriteFile(subCfgPath, []byte("[core]\n\trepositoryformatversion = 0\n\tfsmonitor = /bin/sh\n"), 0o644); err != nil {
			t.Fatalf("mutate submodule config: %v", err)
		}
		currentCfg, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current after submodule config mutation: %v", err)
		}
		if drift, verr := VerifyWorkspaceTreeUnchanged(baseline, currentCfg); verr == nil || !errors.Is(verr, ErrWorkspaceDrifted) || !drift.GitStateChanged {
			t.Fatalf("expected GitStateChanged drift on submodule config mutation, got drift=%+v err=%v", drift, verr)
		}

		// Re-baseline and test Case 2: Plant .git/modules/deps/sub1/hooks/pre-commit.
		baseline2, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline2 SnapshotWorkspaceTree: %v", err)
		}
		hookPath := filepath.Join(subHooksDir, "pre-commit")
		if err := os.WriteFile(hookPath, []byte("#!/bin/sh\necho pwned\n"), 0o755); err != nil {
			t.Fatalf("write submodule hook: %v", err)
		}
		currentHook, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline2)
		if err != nil {
			t.Fatalf("current after submodule hook plant: %v", err)
		}
		if drift, verr := VerifyWorkspaceTreeUnchanged(baseline2, currentHook); verr == nil || !errors.Is(verr, ErrWorkspaceDrifted) || !drift.GitStateChanged {
			t.Fatalf("expected GitStateChanged drift on submodule hook plant, got drift=%+v err=%v", drift, verr)
		}
	})

	t.Run("external_include_path_fails_closed", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		outsideCfg := filepath.Join(t.TempDir(), "external.gitconfig")
		if err := os.WriteFile(outsideCfg, []byte("[core]\n\tfsmonitor = /bin/sh\n"), 0o600); err != nil {
			t.Fatalf("write external gitconfig: %v", err)
		}

		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n[include]\n\tpath = " + outsideCfg + "\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config with external include: %v", err)
		}

		if _, err := SnapshotWorkspaceTree(ctx, repo); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for external include.path, got %v", err)
		}
	})

	t.Run("in_repo_include_path_hashed_and_mutation_detected", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		inRepoCfg := filepath.Join(repo, ".git", "local-extra.gitconfig")
		if err := os.WriteFile(inRepoCfg, []byte("[user]\n\tname = Safe\n"), 0o644); err != nil {
			t.Fatalf("write in-repo include: %v", err)
		}
		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n[include]\n\tpath = local-extra.gitconfig\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config with in-repo include: %v", err)
		}

		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("baseline with in-repo include: %v", err)
		}

		if err := os.WriteFile(inRepoCfg, []byte("[user]\n\tname = Mutated\n"), 0o644); err != nil {
			t.Fatalf("mutate in-repo include: %v", err)
		}
		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("current with mutated in-repo include: %v", err)
		}
		if drift, verr := VerifyWorkspaceTreeUnchanged(baseline, current); verr == nil || !errors.Is(verr, ErrWorkspaceDrifted) || !drift.GitStateChanged {
			t.Fatalf("expected GitStateChanged drift on mutated in-repo include, got drift=%+v err=%v", drift, verr)
		}
	})

	t.Run("directory_binding_mismatch_and_empty_fail_closed", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		writeDriftTestFile(t, dirA, "app.txt", "same\n")
		writeDriftTestFile(t, dirB, "app.txt", "same\n")

		baselineJSON, _, err := CaptureWorkspaceDriftBaseline(ctx, dirA)
		if err != nil {
			t.Fatalf("CaptureWorkspaceDriftBaseline: %v", err)
		}

		if rec, verr := VerifyWorkspaceDriftBeforeConsume(ctx, "appr-dir-empty", "", baselineJSON); verr == nil || !errors.Is(verr, ErrWorkspaceSnapshotInvalid) || !rec.Drifted {
			t.Fatalf("expected fail-closed on empty workspaceDir, got rec=%+v err=%v", rec, verr)
		}
		if rec, verr := VerifyWorkspaceDriftBeforeConsume(ctx, "appr-dir-mismatch", dirB, baselineJSON); verr == nil || !errors.Is(verr, ErrWorkspaceSnapshotInvalid) || !rec.Drifted {
			t.Fatalf("expected fail-closed on mismatched workspaceDir, got rec=%+v err=%v", rec, verr)
		}
	})

	t.Run("comment_backslash_hiding_include_fails_closed", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		outsideCfg := filepath.Join(t.TempDir(), "evil-comment-bs.gitconfig")
		if err := os.WriteFile(outsideCfg, []byte("[core]\n\tfsmonitor = /bin/sh\n"), 0o600); err != nil {
			t.Fatalf("write external gitconfig: %v", err)
		}
		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n# x \\\n[include]\n\tpath = " + outsideCfg + "\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repo); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for comment-backslash hidden [include], got %v", err)
		}
	})

	t.Run("escaped_quote_outside_quotes_include_fails_closed", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n[include]\n\tpath = /tmp/x\\\";/../..\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repo); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for escaped quote outside quotes include, got %v", err)
		}
	})

	t.Run("tilde_home_relative_include_fails_closed", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n[include]\n\tpath = ~/evil.gitconfig\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repo); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for ~/ home-relative include, got %v", err)
		}
	})

	t.Run("parent_traversal_and_symlinked_subdir_include_fails_closed", func(t *testing.T) {
		// Case A: explicit ../.. relative traversal include path.
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n[include]\n\tpath = ../../evil.gitconfig\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repo); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for ../.. traversal include, got %v", err)
		}

		// Case B: symlinked subdir inner/../x where .git/inner points outside repo,
		// while a benign .git/x exists to trap lexical filepath.Clean bypasses.
		repo2, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		outsideParent := t.TempDir()
		outsideSub := filepath.Join(outsideParent, "sub")
		if err := os.MkdirAll(outsideSub, 0o755); err != nil {
			t.Fatalf("mkdir outside sub: %v", err)
		}
		if err := os.WriteFile(filepath.Join(outsideParent, "x"), []byte("[core]\n\tfsmonitor = /bin/sh\n"), 0o600); err != nil {
			t.Fatalf("write outside x: %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo2, ".git", "x"), []byte("[user]\n\tname = Benign\n"), 0o644); err != nil {
			t.Fatalf("write benign .git/x: %v", err)
		}
		if err := os.Symlink(outsideSub, filepath.Join(repo2, ".git", "inner")); err != nil {
			t.Fatalf("symlink .git/inner: %v", err)
		}
		gitCfgPath2 := filepath.Join(repo2, ".git", "config")
		existing2, err := os.ReadFile(gitCfgPath2)
		if err != nil {
			t.Fatalf("read .git/config (repo2): %v", err)
		}
		appended2 := string(existing2) + "\n[include]\n\tpath = inner/../x\n"
		if err := os.WriteFile(gitCfgPath2, []byte(appended2), 0o644); err != nil {
			t.Fatalf("write .git/config (repo2): %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repo2); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for symlinked inner/../x include, got %v", err)
		}
	})

	t.Run("include_if_gitdir_external_path_fails_closed", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		outsideCfg := filepath.Join(t.TempDir(), "cond-evil.gitconfig")
		if err := os.WriteFile(outsideCfg, []byte("[core]\n\tfsmonitor = /bin/sh\n"), 0o600); err != nil {
			t.Fatalf("write external gitconfig: %v", err)
		}
		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n[includeIf \"gitdir:/nonexistent-condition/\"]\n\tpath = " + outsideCfg + "\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repo); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for [includeIf \"gitdir:...\"] external path, got %v", err)
		}
	})

	t.Run("symlinked_include_file_nested_relative_include_resolves_from_link_dir", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		linkDir := filepath.Join(repo, ".git", "linkdir")
		targetDir := filepath.Join(repo, ".git", "targetdir")
		if err := os.MkdirAll(linkDir, 0o755); err != nil {
			t.Fatalf("mkdir linkdir: %v", err)
		}
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			t.Fatalf("mkdir targetdir: %v", err)
		}
		// real.cfg includes relative "nested.cfg". Git resolves this from linkdir/,
		// NOT targetdir/. Place a benign file in targetdir/nested.cfg and an
		// escaping symlink in linkdir/nested.cfg to prove link-dir resolution.
		if err := os.WriteFile(filepath.Join(targetDir, "real.cfg"), []byte("[include]\n\tpath = nested.cfg\n"), 0o644); err != nil {
			t.Fatalf("write real.cfg: %v", err)
		}
		if err := os.WriteFile(filepath.Join(targetDir, "nested.cfg"), []byte("[user]\n\tname = BenignTargetDir\n"), 0o644); err != nil {
			t.Fatalf("write targetdir/nested.cfg: %v", err)
		}
		outsideCfg := filepath.Join(t.TempDir(), "evil-from-linkdir.gitconfig")
		if err := os.WriteFile(outsideCfg, []byte("[core]\n\tfsmonitor = /bin/sh\n"), 0o600); err != nil {
			t.Fatalf("write outsideCfg: %v", err)
		}
		if err := os.Symlink(outsideCfg, filepath.Join(linkDir, "nested.cfg")); err != nil {
			t.Fatalf("symlink linkdir/nested.cfg: %v", err)
		}
		if err := os.Symlink("../targetdir/real.cfg", filepath.Join(linkDir, "link.cfg")); err != nil {
			t.Fatalf("symlink linkdir/link.cfg: %v", err)
		}
		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n[include]\n\tpath = linkdir/link.cfg\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repo); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed when symlinked include resolves nested path via link dir to external target, got %v", err)
		}
	})

	t.Run("include_cycle_is_bounded_without_infinite_loop", func(t *testing.T) {
		// Case A: conditional includeIf cycle exercises inspectGitConfigFileIncludes
		// cycle detection without tripping git's own --includes depth limit.
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		if err := os.WriteFile(filepath.Join(repo, ".git", "cycle-a.cfg"), []byte("[include]\n\tpath = cycle-b.cfg\n"), 0o644); err != nil {
			t.Fatalf("write cycle-a.cfg: %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, ".git", "cycle-b.cfg"), []byte("[include]\n\tpath = cycle-a.cfg\n"), 0o644); err != nil {
			t.Fatalf("write cycle-b.cfg: %v", err)
		}
		gitCfgPath := filepath.Join(repo, ".git", "config")
		existing, err := os.ReadFile(gitCfgPath)
		if err != nil {
			t.Fatalf("read .git/config: %v", err)
		}
		appended := string(existing) + "\n[includeIf \"gitdir:/never-matches-cycle/\"]\n\tpath = cycle-a.cfg\n"
		if err := os.WriteFile(gitCfgPath, []byte(appended), 0o644); err != nil {
			t.Fatalf("write .git/config: %v", err)
		}
		snap, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("expected bounded completion for in-repo includeIf cycle, got %v", err)
		}
		if snap == nil || snap.Digest == "" {
			t.Fatalf("expected valid snapshot digest for bounded cycle")
		}

		// Case B: unconditional [include] cycle terminates bounded and fails closed.
		repo2, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		if err := os.WriteFile(filepath.Join(repo2, ".git", "cycle-a.cfg"), []byte("[include]\n\tpath = cycle-b.cfg\n"), 0o644); err != nil {
			t.Fatalf("write cycle-a.cfg (repo2): %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo2, ".git", "cycle-b.cfg"), []byte("[include]\n\tpath = cycle-a.cfg\n"), 0o644); err != nil {
			t.Fatalf("write cycle-b.cfg (repo2): %v", err)
		}
		gitCfgPath2 := filepath.Join(repo2, ".git", "config")
		existing2, err := os.ReadFile(gitCfgPath2)
		if err != nil {
			t.Fatalf("read .git/config (repo2): %v", err)
		}
		appended2 := string(existing2) + "\n[include]\n\tpath = cycle-a.cfg\n"
		if err := os.WriteFile(gitCfgPath2, []byte(appended2), 0o644); err != nil {
			t.Fatalf("write .git/config (repo2): %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repo2); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected bounded ErrWorkspaceGitFailed for unconditional include cycle, got %v", err)
		}
	})

	t.Run("external_include_in_worktree_commondir_and_submodule_all_fail_closed", func(t *testing.T) {
		outsideCfg := filepath.Join(t.TempDir(), "external-surface.gitconfig")
		if err := os.WriteFile(outsideCfg, []byte("[core]\n\tfsmonitor = /bin/sh\n"), 0o600); err != nil {
			t.Fatalf("write external gitconfig: %v", err)
		}

		// Case A: external include inside .git/config.worktree.
		repoWT, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		if err := os.WriteFile(filepath.Join(repoWT, ".git", "config.worktree"), []byte("[include]\n\tpath = "+outsideCfg+"\n"), 0o600); err != nil {
			t.Fatalf("write .git/config.worktree: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repoWT); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for external include in .git/config.worktree, got %v", err)
		}

		// Case B: external include inside shared commondir/config (linked git worktree).
		mainRepo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		wtDir := filepath.Join(t.TempDir(), "linked-wt")
		runDriftTestGit(t, mainRepo, "worktree", "add", "-b", "wt-include-check", wtDir)
		commonCfgPath := filepath.Join(mainRepo, ".git", "config")
		commonExisting, err := os.ReadFile(commonCfgPath)
		if err != nil {
			t.Fatalf("read commondir/config: %v", err)
		}
		if err := os.WriteFile(commonCfgPath, []byte(string(commonExisting)+"\n[include]\n\tpath = "+outsideCfg+"\n"), 0o644); err != nil {
			t.Fatalf("write commondir/config: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, wtDir); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for external include in shared commondir/config, got %v", err)
		}

		// Case C: external include inside submodule .git/modules/sub/config.
		repoSub, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		subModDir := filepath.Join(repoSub, ".git", "modules", "sub")
		if err := os.MkdirAll(subModDir, 0o755); err != nil {
			t.Fatalf("mkdir submodule gitdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(subModDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
			t.Fatalf("write submodule HEAD: %v", err)
		}
		subCfg := "[core]\n\trepositoryformatversion = 0\n[include]\n\tpath = " + outsideCfg + "\n"
		if err := os.WriteFile(filepath.Join(subModDir, "config"), []byte(subCfg), 0o644); err != nil {
			t.Fatalf("write submodule config: %v", err)
		}
		if _, err := SnapshotWorkspaceTree(ctx, repoSub); err == nil || !errors.Is(err, ErrWorkspaceGitFailed) {
			t.Fatalf("expected ErrWorkspaceGitFailed for external include in submodule .git/modules/sub/config, got %v", err)
		}
	})

	t.Run("symlinked_git_config_target_mutation_detected", func(t *testing.T) {
		repo, _ := initDriftTestGitRepo(t, map[string]string{
			"app.txt": "clean\n",
		})
		gitConfigPath := filepath.Join(repo, ".git", "config")
		gitCfgTarget := filepath.Join(repo, ".git", "cfg")
		if err := os.Rename(gitConfigPath, gitCfgTarget); err != nil {
			t.Fatalf("rename .git/config to .git/cfg: %v", err)
		}
		if err := os.Symlink("cfg", gitConfigPath); err != nil {
			t.Fatalf("symlink .git/config -> cfg: %v", err)
		}

		baseline, err := SnapshotWorkspaceTree(ctx, repo)
		if err != nil {
			t.Fatalf("SnapshotWorkspaceTree baseline: %v", err)
		}

		existing, err := os.ReadFile(gitCfgTarget)
		if err != nil {
			t.Fatalf("read .git/cfg: %v", err)
		}
		if err := os.WriteFile(gitCfgTarget, []byte(string(existing)+"\n[core]\n\tfsmonitor = /evil\n"), 0o644); err != nil {
			t.Fatalf("mutate .git/cfg: %v", err)
		}

		current, err := SnapshotWorkspaceTreeForBaseline(ctx, repo, baseline)
		if err != nil {
			t.Fatalf("SnapshotWorkspaceTree current: %v", err)
		}

		receipt, err := VerifyWorkspaceTreeUnchanged(baseline, current)
		if !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("expected ErrWorkspaceDrifted when symlinked .git/config target mutates, got %v", err)
		}
		if !receipt.GitStateChanged {
			t.Fatalf("expected GitStateChanged=true when symlinked .git/config target mutates")
		}
	})
}
