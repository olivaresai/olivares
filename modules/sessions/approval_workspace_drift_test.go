// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// driftStep changes the folder dir after its state was recorded.
type driftStep func(t *testing.T, dir string)

func driftWrite(rel, content string) driftStep {
	return func(t *testing.T, dir string) { writeDriftTestFile(t, dir, rel, content) }
}

func driftGitStep(args ...string) driftStep {
	return func(t *testing.T, dir string) { runDriftTestGit(t, dir, args...) }
}

func driftLink(target, rel string) driftStep {
	return func(t *testing.T, dir string) {
		t.Helper()
		name := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.RemoveAll(name); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
}

func driftDo(steps ...driftStep) driftStep {
	return func(t *testing.T, dir string) {
		for _, step := range steps {
			step(t, dir)
		}
	}
}

// The state of a folder is recorded whatever the folder holds, unchanged compares equal, and a change of
// what an approved call would find there does not, with its name in the sentence a person reads.
func TestAFolderIsTheOneTheApprovalOpenedOn(t *testing.T) {
	repo := func(steps ...driftStep) func(*testing.T) string {
		return func(t *testing.T) string {
			dir, _ := initDriftTestGitRepo(t, map[string]string{
				"app.txt": "v1\n", "scripts/githooks/pre-commit": "#!/bin/sh\n", ".husky/pre-commit": "npm test\n",
				".gitignore": "dist/\n.env\n", ".gitattributes": "* text=auto\n",
			})
			driftDo(steps...)(t, dir)
			return dir
		}
	}
	plain := func(steps ...driftStep) func(*testing.T) string {
		return func(t *testing.T) string {
			dir := t.TempDir()
			writeDriftTestFile(t, dir, "app.txt", "v1\n")
			writeDriftTestFile(t, dir, "src/main.go", "package main\n")
			driftDo(steps...)(t, dir)
			return dir
		}
	}
	outside := t.TempDir()
	writeDriftTestFile(t, outside, "hooks/pre-push", "#!/bin/sh\n")
	nothing := func(*testing.T, string) {}
	chmod := func(rel string, mode os.FileMode) driftStep {
		return func(t *testing.T, dir string) {
			if err := os.Chmod(filepath.Join(dir, rel), mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name   string
		dir    func(*testing.T) string
		change driftStep
		names  string // in the refusal; "" when the change is none
	}{
		{"untouched repository", repo(), nothing, ""},
		{"untouched folder", plain(), nothing, ""},
		{"git status and gc between", repo(), driftDo(driftGitStep("status"), driftGitStep("update-index", "--refresh"), driftGitStep("gc", "-q")), ""},
		{"a branch follows another", repo(), driftGitStep("config", "branch.main.merge", "refs/heads/main"), ""},
		{"temporary file made and removed", plain(), func(t *testing.T, dir string) {
			writeDriftTestFile(t, dir, "src/.swp", "x")
			_ = os.Remove(filepath.Join(dir, "src/.swp"))
		}, ""},
		{"dependencies and caches written", repo(driftWrite("web/node_modules/a/i.js", "1")), driftWrite("web/node_modules/a/i.js", "2"), ""},
		{"ignored build output appears", repo(), driftWrite("dist/out.js", "2"), ""},
		{"link out of the folder", plain(driftLink("/usr/bin/env", "tool"), driftLink("../..", "up"), driftLink("gone", "dangling"), driftLink("loop", "loop")), nothing, ""},
		{"broken Git configuration", repo(driftWrite(".git/config", "[core\n")), nothing, ""},
		{"include under a home and outside", repo(driftGitStep("config", "include.path", filepath.Join(outside, "missing")), driftGitStep("config", "--add", "include.path", "~/.gitconfig-work")), nothing, ""},
		{"hooks path under a home", repo(driftGitStep("config", "core.hooksPath", "~/.githooks")), nothing, ""},

		{"file edited", repo(), driftWrite("app.txt", "v2\n"), "app.txt"},
		{"file edited in a plain folder", plain(), driftWrite("src/main.go", "package evil\n"), "src/"},
		{"same size and time", plain(), func(t *testing.T, dir string) {
			name := filepath.Join(dir, "app.txt")
			info, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			writeDriftTestFile(t, dir, "app.txt", "v9\n")
			if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
		}, "app.txt"},
		{"file added", plain(), driftWrite("new.sh", "x"), "new.sh"},
		{"file removed", plain(), func(t *testing.T, dir string) { _ = os.Remove(filepath.Join(dir, "app.txt")) }, "app.txt"},
		{"file made executable", plain(), chmod("app.txt", 0o755), "app.txt"},
		{"directory opened to others", plain(), chmod("src", 0o777), "src/"},
		{"empty directory added", plain(), func(t *testing.T, dir string) { _ = os.Mkdir(filepath.Join(dir, "src/x"), 0o755) }, "src/"},
		{"link led elsewhere", plain(driftLink("/usr/bin/env", "tool")), driftLink("/usr/bin/id", "tool"), "tool"},
		{"ignored .env edited", repo(driftWrite(".env", "A=1")), driftWrite(".env", "A=2"), ".env"},
		{"ignore rules edited", repo(), driftWrite(".gitignore", "*\n"), ".gitignore"},
		{"commit", repo(), driftGitStep("commit", "-q", "--allow-empty", "-m", "x"), "HEAD"},
		{"staged", repo(driftWrite("staged.txt", "1")), driftGitStep("add", "staged.txt"), "index"},
		{"branch switched", repo(), driftGitStep("checkout", "-q", "-b", "other"), "index or branch"},
		{"became a repository", plain(), driftGitStep("init", "-q"), "Git repository"},

		{"configuration", repo(), driftGitStep("config", "core.fsmonitor", "/tmp/x"), "configuration or hooks"},
		{"branch follows an address", repo(), driftGitStep("config", "branch.main.remote", "ext::sh -c id"), "configuration or hooks"},
		{"included configuration", repo(driftWrite("inc.cfg", ""), driftGitStep("config", "include.path", "../inc.cfg")), driftWrite("inc.cfg", "[core]\n\tsshCommand = id\n"), "configuration or hooks"},
		{"hook added", repo(), driftWrite(".git/hooks/pre-commit", "x"), "configuration or hooks"},
		{"info", repo(), driftWrite(".git/info/attributes", "* filter=x"), "configuration or hooks"},
		{"hook link inside the Git directory", repo(driftWrite(".git/custom", "1"), driftLink("../custom", ".git/hooks/pre-commit")), driftWrite(".git/custom", "2"), "configuration or hooks"},
		{"hook link to the folder", repo(driftLink("../../scripts/githooks/pre-commit", ".git/hooks/pre-commit")), driftWrite("scripts/githooks/pre-commit", "2"), "configuration or hooks"},
		{"hook link to elsewhere", repo(driftLink(filepath.Join(outside, "hooks/pre-push"), ".git/hooks/pre-push")), func(t *testing.T, _ string) { writeDriftTestFile(t, outside, "hooks/pre-push", "2") }, "configuration or hooks"},
		{"dangling hook link comes true", repo(driftLink("../later", ".git/hooks/pre-commit")), driftWrite(".git/later", "2"), "configuration or hooks"},
		{"hooks directory is a link", repo(driftLink("../scripts/githooks", ".git/hooks")), driftWrite("scripts/githooks/pre-push", "2"), "configuration or hooks"},
		{"hooks path in the Git directory", repo(driftWrite(".git/alt/pre-commit", "1"), driftGitStep("config", "core.hooksPath", ".git/alt")), driftWrite(".git/alt/pre-commit", "2"), "configuration or hooks"},
		{"hooks path of husky", repo(driftWrite(".husky/_/.gitignore", "*"), driftWrite(".husky/_/h", "1"), driftGitStep("config", "core.hooksPath", ".husky/_")), driftWrite(".husky/_/h", "2"), "configuration or hooks"},
		{"hooks path in the folder", repo(driftGitStep("config", "core.hooksPath", "scripts/githooks")), driftWrite("scripts/githooks/commit-msg", "2"), "configuration or hooks"},
		{"hooks path elsewhere", repo(driftGitStep("config", "core.hooksPath", filepath.Join(outside, "hooks"))), func(t *testing.T, _ string) { writeDriftTestFile(t, outside, "hooks/pre-commit", "3") }, "configuration or hooks"},
		{"hooks path from an include", repo(driftWrite("inc.cfg", "[core]\n\thooksPath = scripts/githooks\n"), driftGitStep("config", "include.path", "../inc.cfg")), driftWrite("scripts/githooks/pre-commit", "2"), "configuration or hooks"},
		{"hooks path set", repo(), driftGitStep("config", "core.hooksPath", "/dev/null"), "configuration or hooks"},
		{"submodule hook", repo(driftWrite(".git/modules/a/b/HEAD", "x"), driftWrite(".git/modules/a/b/hooks/pre-commit", "1")), driftWrite(".git/modules/a/b/hooks/pre-commit", "2"), "configuration or hooks"},
		{"hook of a repository inside", repo(driftWrite("sub/.git/HEAD", "x"), driftWrite("sub/.git/hooks/pre-commit", "1")), driftWrite("sub/.git/hooks/pre-commit", "2"), "sub/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.dir(t)
			raw, opened, err := CaptureWorkspaceDriftBaseline(t.Context(), dir)
			if err != nil || opened.Drifted || opened.Coverage != DriftCoverageTree || len(raw) > 64<<10 {
				t.Fatalf("opened = %+v, %d bytes, %v", opened, len(raw), err)
			}
			tc.change(t, dir)
			got, err := VerifyWorkspaceDriftBeforeConsume(t.Context(), "appr", dir, raw)
			if tc.names == "" {
				if err != nil || got.Drifted || got.BaselineDigest != got.CurrentDigest {
					t.Fatalf("compared = %+v, %v, want the same folder", got, err)
				}
				return
			}
			if !errors.Is(err, ErrWorkspaceDrifted) || !got.Drifted || got.ErrorClass != DriftErrorClassDrifted || !strings.Contains(FormatDriftNotice(got), tc.names) {
				t.Fatalf("compared = %q, %+v, %v, want a change naming %q", FormatDriftNotice(got), got, err, tc.names)
			}
			// A decision for the rest of the session outlives edits, not a change of what Git runs.
			runs := strings.Contains(tc.names, "hooks") || tc.names == "Git repository"
			if err := VerifyWorkspaceGitRuns(t.Context(), dir, raw); (err != nil) != runs {
				t.Fatalf("what Git runs = %v, want a change: %v", err, runs)
			}
		})
	}
}

func TestALinkedWorktreeUsesTheHooksItShares(t *testing.T) {
	main, _ := initDriftTestGitRepo(t, map[string]string{"app.txt": "v1\n"})
	dir := filepath.Join(t.TempDir(), "wt")
	runDriftTestGit(t, main, "worktree", "add", "-q", dir)
	raw, _, err := CaptureWorkspaceDriftBaseline(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := VerifyWorkspaceDriftBeforeConsume(t.Context(), "appr", dir, raw); err != nil {
		t.Fatalf("untouched worktree = %+v, %v", got, err)
	}
	writeDriftTestFile(t, main, ".git/hooks/pre-commit", "x")
	if _, err := VerifyWorkspaceDriftBeforeConsume(t.Context(), "appr", dir, raw); !errors.Is(err, ErrWorkspaceDrifted) {
		t.Fatalf("hook of the shared repository = %v", err)
	}
}

// A write in the clock tick the state was read in is a change too.
func TestAChangeRightAfterTheStateWasReadIsSeen(t *testing.T) {
	dir := t.TempDir()
	for i := range 30 {
		writeDriftTestFile(t, dir, "app.txt", fmt.Sprintf("%02d", i))
		raw, _, err := CaptureWorkspaceDriftBaseline(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		writeDriftTestFile(t, dir, "app.txt", fmt.Sprintf("%02d", i+50))
		if _, err := VerifyWorkspaceDriftBeforeConsume(t.Context(), "appr", dir, raw); !errors.Is(err, ErrWorkspaceDrifted) {
			t.Fatalf("round %d: %v", i, err)
		}
	}
}

// A folder over the limits of the walk keeps its Git state and says what it covers; it is not refused.
func TestAFolderTooLargeToWalk(t *testing.T) {
	dir, _ := initDriftTestGitRepo(t, map[string]string{"a/1": "1", "a/2": "2", "a/3": "3"})
	if _, _, err := driftFolderEntries(t.Context(), dir, nil, make([]byte, workspaceDriftSaltBytes), 3); !errors.Is(err, ErrWorkspaceSnapshotLimitExceeded) {
		t.Fatalf("walk past its limit = %v", err)
	}
	for _, git := range []bool{true, false} {
		if !git {
			dir = t.TempDir()
		}
		salt, err := generateDriftHashSalt()
		if err != nil {
			t.Fatal(err)
		}
		snap, err := driftFolderState(t.Context(), dir, salt, false)
		if err != nil || !isValidDriftSnapshot(snap) || snap.Coverage != map[bool]string{true: DriftCoverageGitOnly, false: DriftCoverageNone}[git] {
			t.Fatalf("git=%v: %+v, %v", git, snap, err)
		}
		raw, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		writeDriftTestFile(t, dir, "a/1", "changed")
		if got, err := VerifyWorkspaceDriftBeforeConsume(t.Context(), "appr", dir, raw); err != nil || got.Coverage != snap.Coverage {
			t.Fatalf("git=%v: %+v, %v", git, got, err)
		}
		if git {
			writeDriftTestFile(t, dir, ".git/hooks/pre-push", "x")
			if _, err := VerifyWorkspaceDriftBeforeConsume(t.Context(), "appr", dir, raw); !errors.Is(err, ErrWorkspaceDrifted) {
				t.Fatalf("hook in a large folder = %v", err)
			}
		}
	}
}

func TestALargeRepositoryIsRecorded(t *testing.T) {
	files := map[string]string{".gitignore": "ignored/\n"}
	for i := range 6000 {
		files[fmt.Sprintf("d%d/f%d", i%300, i)] = "x"
	}
	dir, _ := initDriftTestGitRepo(t, files)
	for i := range 6000 {
		writeDriftTestFile(t, dir, fmt.Sprintf("node_modules/p%d/index.js", i), "x")
	}
	big, err := os.Create(filepath.Join(dir, "big.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(big.Truncate(200<<20), big.Close()); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	snap, err := SnapshotWorkspaceTree(t.Context(), dir)
	if err != nil || snap.Coverage != DriftCoverageTree || snap.EntryCount < 6000 || snap.EntryCount > 6400 || len(snap.Entries) != workspaceDriftMaxTopEntries {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	t.Logf("%d entries in %v", snap.EntryCount, time.Since(began))
}

// A recorded state that is missing, altered, of another folder or of an older version refuses.
func TestAStateThatCannotBeComparedRefuses(t *testing.T) {
	dir := t.TempDir()
	writeDriftTestFile(t, dir, "app.txt", "v1\n")
	raw, _, err := CaptureWorkspaceDriftBaseline(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	altered := func(change func(*WorkspaceTreeSnapshot)) []byte {
		var s WorkspaceTreeSnapshot
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		change(&s)
		out, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ended, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for name, tc := range map[string]struct {
		ctx   context.Context
		dir   string
		raw   []byte
		class string
	}{
		"empty":        {t.Context(), dir, nil, DriftErrorClassSnapshotInvalid},
		"malformed":    {t.Context(), dir, []byte("{"), DriftErrorClassSnapshotInvalid},
		"older":        {t.Context(), dir, altered(func(s *WorkspaceTreeSnapshot) { s.Version = 2 }), DriftErrorClassSnapshotInvalid},
		"coverage":     {t.Context(), dir, altered(func(s *WorkspaceTreeSnapshot) { s.Coverage = "all" }), DriftErrorClassSnapshotInvalid},
		"salt":         {t.Context(), dir, altered(func(s *WorkspaceTreeSnapshot) { s.HashSalt = strings.Repeat("0", 64) }), DriftErrorClassSnapshotInvalid},
		"no folder":    {t.Context(), "", raw, DriftErrorClassSnapshotInvalid},
		"gone folder":  {t.Context(), filepath.Join(dir, "gone"), raw, DriftErrorClassSnapshotInvalid},
		"other folder": {t.Context(), t.TempDir(), raw, DriftErrorClassSnapshotInvalid},
		"deadline":     {ended, dir, raw, DriftErrorClassTimeout},
	} {
		got, err := VerifyWorkspaceDriftBeforeConsume(tc.ctx, "appr", tc.dir, tc.raw)
		if !errors.Is(err, ErrWorkspaceDrifted) || !got.Drifted || got.ErrorClass != tc.class || got.Coverage != DriftCoverageNone {
			t.Errorf("%s: %+v, %v, want %s", name, got, err, tc.class)
		}
		if name != "deadline" && VerifyWorkspaceGitRuns(tc.ctx, tc.dir, tc.raw) == nil {
			t.Errorf("%s: a session decision was reused", name)
		}
	}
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
					Coverage:        DriftCoverageTree,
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
					Coverage:        DriftCoverageTree,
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
					Coverage:        DriftCoverageTree,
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
				if meta["coverage"] != DriftCoverageTree {
					t.Fatalf("meta[coverage] = %v, want %q", meta["coverage"], DriftCoverageTree)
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
		raw, err := json.Marshal(baseline)
		if err != nil {
			t.Fatal(err)
		}
		_, enforceErr := VerifyWorkspaceDriftBeforeConsume(ctx, "appr", repo, raw)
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

func TestManyChangedNamesAreCountedAndCut(t *testing.T) {
	ctx := t.Context()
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
}
