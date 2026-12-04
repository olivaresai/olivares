// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Journey 1 on a clean machine: a person's OpenCode session had a turn, its checkpoint held the turn and the folder it
// started from, and the backup said «left out: 0» yet carried no checkpoint, so the restored session showed no turn. A
// backup carries the session checkpoints, and names every other folder of the data directory it does not carry.
func TestABackupCarriesTheSessionCheckpointsAndNamesWhatItLeavesOut(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	turns := filepath.Join(src, "session-checkpoints", "t1", "run-1", "turns.json")
	const turn = `[{"user":"RUN: echo \"Q1 rate engine migration plan, reviewed by Noah\"","tool_result":"Q1 rate engine migration plan, reviewed by Noah"}]`
	for path, body := range map[string]string{
		turns: turn,
		filepath.Join(src, "session-checkpoints", "t1", "run-1", "snapshot.json"): `{"turn":1}`,
		filepath.Join(src, "terminal-history", "t1", "term-1.log"):                "$ ls\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	out, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	if !strings.Contains(out, "data-session-checkpoints") {
		t.Fatalf("the bundle does not carry the session checkpoints:\n%s", out)
	}
	if !strings.Contains(out, "terminal-history") || !strings.Contains(out, "a backup does not carry it") {
		t.Fatalf("the bundle does not name terminal-history among what it leaves out:\n%s", out)
	}

	dst := t.TempDir()
	if out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "session-checkpoints", "t1", "run-1", "turns.json")); err != nil || string(got) != turn {
		t.Fatalf("the restored session's turns: %q, %v", got, err)
	}
}

// A checkpoint repository someone packed (git gc run by hand) holds its objects in a pack, which a backup cannot look
// inside to mask: with a value the store holds to mask, the bundle leaves the pack out, names it, and says that
// checkpoint cannot be reverted to after a restore. (With nothing to mask a backup carries every file as it is.)
func TestABackupNamesAPackedCheckpointItCannotCarry(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git here")
	}
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	ctx := context.Background()
	src := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: src, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		o, e := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		tenant = o.TenantID
		return e
	}); err != nil {
		t.Fatal(err)
	}
	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true}
	if _, err := eng.secretStore.Put(ctx, admin, tenant, "env/github", "ghpCHECKPOINTpackedVALUE0123456789abc", ""); err != nil {
		t.Fatal(err)
	}
	if err := eng.signer.CheckpointAll(ctx, eng.store); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(src, "session-checkpoints", "t1", "run-1", "repo.git")
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "plan.md"), []byte("Q1 rate engine migration plan"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "--bare", repo},
		{"--git-dir=" + repo, "--work-tree=" + work, "-c", "core.bare=false", "add", "-A"},
		{"--git-dir=" + repo, "--work-tree=" + work, "-c", "core.bare=false", "-c", "user.name=Noah", "-c", "user.email=noah@larkspur.example", "commit", "-q", "-m", "turn 1"},
		{"--git-dir=" + repo, "gc", "-q"},
	} {
		if out, err := exec.Command(git, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	packs, _ := filepath.Glob(filepath.Join(repo, "objects", "pack", "*.pack"))
	if len(packs) == 0 {
		t.Fatal("git gc made no pack: the case is not made")
	}
	pf := l3Passphrase(t)
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	out, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	if !strings.Contains(out, filepath.Base(packs[0])) || !strings.Contains(out, "cannot be reverted to after a restore") {
		t.Fatalf("the bundle does not name the checkpoint's pack it leaves out, and what that means:\n%s", out)
	}
}
