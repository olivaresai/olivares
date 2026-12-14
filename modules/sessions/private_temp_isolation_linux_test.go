// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// TestUnsetChildTempRootIsolatesSessionsAndServerTempFromSiblingFixtures proves the
// confinement contract of private_temp.go:23-24 when childTempRoot is unset and os.TempDir()
// is a custom directory outside /tmp (as on CI runners where $TMPDIR also holds t.TempDir()
// fixtures):
//   - a confined session still cannot see another session's temp directory or files,
//   - a confined session still cannot see a server temp file placed in /tmp, and
//   - privateTemp covers the dedicated child temp subdirectory (not $TMPDIR itself), so a
//     sibling fixture in $TMPDIR granted to the launch remains reachable.
func TestUnsetChildTempRootIsolatesSessionsAndServerTempFromSiblingFixtures(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)

	confine.UseChildTempRoot("")
	t.Cleanup(func() { confine.UseChildTempRoot("") })

	customTmp := outsideTmp(t)
	t.Setenv("TMPDIR", customTmp)

	// Sibling fixture directly under customTmp (simulating a t.TempDir() test fixture).
	siblingDir := filepath.Join(customTmp, "sibling-fixture")
	if err := os.MkdirAll(siblingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	siblingFile := filepath.Join(siblingDir, "fixture.txt")
	if err := os.WriteFile(siblingFile, []byte("sibling-ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Another session's private temp directory under the unset-root dedicated subdir.
	otherTmp, err := confine.ChildTempDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { confine.RemoveChildTemp(otherTmp) })
	otherCanary := filepath.Join(otherTmp, "other-session.secret")
	if err := os.WriteFile(otherCanary, []byte("other-session-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	// A server/host canary file in /tmp.
	serverCanaryFile, err := os.CreateTemp(sharedTemp, "olv-server-canary-")
	if err != nil {
		t.Fatal(err)
	}
	serverCanary := serverCanaryFile.Name()
	_, _ = serverCanaryFile.WriteString("server-tmp-secret")
	_ = serverCanaryFile.Close()
	t.Cleanup(func() { _ = os.Remove(serverCanary) })

	// Direct check on privateTemp plan: covers /tmp and the dedicated child subdir, never customTmp itself.
	dedicatedParent := resolvedPath(filepath.Dir(otherTmp))
	resolvedCustomTmp := resolvedPath(customTmp)
	if dedicatedParent == resolvedCustomTmp {
		t.Fatalf("ChildTempDir parent %s equals custom TMPDIR %s", dedicatedParent, resolvedCustomTmp)
	}
	workDir := filepath.Join(customTmp, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := LaunchSpec{
		Program: "/bin/sh",
		Dir:     workDir,
		Confinement: &confine.Policy{
			ReadWrite: []string{workDir},
			ReadOnly:  []string{siblingDir},
		},
	}
	probeTmp, err := confine.ChildTempDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { confine.RemoveChildTemp(probeTmp) })
	plan, shared, _ := privateTemp(spec, []EnvVar{{Name: "TMPDIR", Value: probeTmp}}, limitSize, limitSize/4096)
	if len(shared) != 0 {
		t.Fatalf("privateTemp shared = %v, want empty", shared)
	}
	if plan == nil {
		t.Fatal("privateTemp returned nil plan")
	}
	if slices.Contains(plan.Cover, resolvedCustomTmp) {
		t.Fatalf("privateTemp covered custom TMPDIR %s (Cover=%v); must cover only %s and %s", resolvedCustomTmp, plan.Cover, sharedTemp, dedicatedParent)
	}
	// The dedicated parent is covered itself, or with /var/tmp when it lies there (outsideTmp).
	if !slices.ContainsFunc(plan.Cover, func(dir string) bool { return dir == dedicatedParent || liesIn(dedicatedParent, dir) }) || !slices.Contains(plan.Cover, resolvedPath(sharedTemp)) {
		t.Fatalf("privateTemp Cover = %v, want both %s and %s (or a directory that holds it)", plan.Cover, resolvedPath(sharedTemp), dedicatedParent)
	}

	// Real confined child probe through ProcRunner.
	script := `set -eu
cat "$1"
if [ -e "$2" ]; then echo "LEAK_OTHER_SESSION"; exit 11; fi
if [ -e "$3" ]; then echo "LEAK_SERVER_TMP"; exit 12; fi
echo "ISOLATION_OK"
`
	spec.Args = []string{"-c", script, "probe", siblingFile, otherCanary, serverCanary}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("Launch confined probe: %v", err)
	}
	var out strings.Builder
	for frame := range proc.Output() {
		out.Write(frame.Data)
		out.WriteByte('\n')
	}
	exitCode, waitErr := proc.Wait()
	got := out.String()
	if waitErr != nil || exitCode != 0 {
		t.Fatalf("confined probe failed (exit=%d err=%v):\n%s", exitCode, waitErr, got)
	}
	if !strings.Contains(got, "sibling-ok") || !strings.Contains(got, "ISOLATION_OK") {
		t.Fatalf("unexpected probe output:\n%s", got)
	}
}
