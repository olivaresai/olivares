// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// gitStart is one git the engine started: the domain it named for the exec, its folder and its arguments.
type gitStart struct {
	domain string
	dir    string
	args   []string
}

// recordGitStarts records every git the engine starts until the test ends, and still starts each one.
func recordGitStarts(t *testing.T) func() []gitStart {
	t.Helper()
	var mu sync.Mutex
	var seen []gitStart
	was := startGit
	startGit = func(ctx context.Context, cmd *exec.Cmd) error {
		domain, _ := ctx.Value(gitDomainKey{}).(string)
		mu.Lock()
		args := cmd.Args
		if at := slices.Index(args, "--"); at >= 0 && len(args) > 1 && args[1] == confine.HelperArg {
			args = args[at+1:] // the git the confinement helper starts
		}
		seen = append(seen, gitStart{domain: domain, dir: cmd.Dir, args: append([]string(nil), args...)})
		mu.Unlock()
		return was(ctx, cmd)
	}
	t.Cleanup(func() { startGit = was })
	return func() []gitStart {
		mu.Lock()
		defer mu.Unlock()
		return append([]gitStart(nil), seen...)
	}
}

// under reports whether the git works on something below root: its folder, or a path one of its arguments names.
func (g gitStart) under(root string) bool {
	if g.dir == root || strings.HasPrefix(g.dir, root+string(filepath.Separator)) {
		return true
	}
	for _, a := range g.args {
		if strings.Contains(a, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// A session's checkpoint git runs in a SELinux domain of its own on the Olivares Server: every git the engine starts on
// a checkpoint repository (git init, each turn's snapshot, the turns' list and diff, a rewind and its undo) names
// confine.CheckpointGitDomain for its exec, and no other git does. In the engine's command domain, where every generic
// program the engine runs goes (MCP stdio servers included), any of them could rewrite a session's rewind history.
func TestEveryCheckpointGitStartsInTheCheckpointGitDomain(t *testing.T) {
	checkpointEveryTurn(t)
	seen := recordGitStarts(t)
	root := t.TempDir()
	h, fr, admin, tenant := attachHTTPHarness(t, WithCheckpointRoot(root))
	fr.initSID = "checkpoint-domain"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "name": "checkpoint domain"})
	proc := fr.lastProc()
	base := "/v1/m/sessions/runs/" + ref
	run := h.do("GET", base, admin, tenantHdr(tenant))
	folder, _ := run.body["workspace_path"].(string)
	if folder == "" {
		t.Fatalf("run has no folder: %s", run.raw)
	}
	if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
		t.Fatalf("message = %d %s", r.code, r.raw)
	}
	waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == 1 })
	if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	waitFor(t, "the turn ended", func() bool {
		q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
		return q.code == http.StatusOK && q.body["hold"] == nil
	})
	if list := h.do("GET", base+"/checkpoints", admin, tenantHdr(tenant)); list.code != http.StatusOK || list.body["available"] != true {
		t.Fatalf("checkpoints = %d %s", list.code, list.raw)
	}
	for _, to := range []string{"start", "end"} {
		if r := h.doJSON("POST", base+"/checkpoints/1/rewind", admin, map[string]any{"to": to}, tenantHdr(tenant)); r.code != http.StatusOK {
			t.Fatalf("rewind to %s = %d %s", to, r.code, r.raw)
		}
	}

	checkpoint := map[string]bool{}
	for _, g := range seen() {
		sub := ""
		for _, a := range g.args[1:] {
			if !strings.HasPrefix(a, "-") && !strings.Contains(a, "=") && !strings.Contains(a, "/") {
				sub = a
				break
			}
		}
		switch {
		case g.under(root) && g.domain != confine.CheckpointGitDomain:
			t.Errorf("git %s on a checkpoint repository started in domain %q, want %s: %q", sub, g.domain, confine.CheckpointGitDomain, g.args)
		case !g.under(root) && g.domain != "":
			t.Errorf("git %s outside the checkpoints named domain %q: %q", sub, g.domain, g.args)
		case g.under(root):
			checkpoint[sub] = true
		}
	}
	// The flow ran each kind of checkpoint git: its repository made, a snapshot written, a diff read and a rewind.
	for _, sub := range []string{"init", "fast-import", "diff-tree", "read-tree"} {
		if !checkpoint[sub] {
			t.Errorf("no checkpoint git %s was started (seen %v): the flow did not reach it", sub, checkpoint)
		}
	}
}
