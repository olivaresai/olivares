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
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// On Landlock ABI 1 and 2 (Debian 12's 6.1 kernel) Landlock cannot keep a file from truncation,
// so a session whose read-only paths need that protection (its skills: session_skills.go seals
// them and requires it) was refused and no session started. A read-only bind of those paths in
// the session's own mount namespace gives the same guarantee: the session starts, and its read-only
// files cannot be truncated or written. On a newer kernel a test build (-tags olivares_testabi, as CI's
// test scripts build every test) caps Landlock at ABI 2 for the engine and its helper, so CI runs the
// bind on every push. A build without the tag still runs it on Landlock's own truncation rule, and
// where CI requires confinement (OLIVARES_TEST_REQUIRE_CONFINEMENT=1) that build is a failure.
func TestASessionsReadOnlyPathsAreBoundReadOnlyWhereLandlockCannotBlockTruncation(t *testing.T) {
	confine.RequireLandlock(t, 1)
	t.Setenv("OLIVARES_TEST_LANDLOCK_ABI", "2")
	bound := confine.Probe().ABI < 3
	if !bound && os.Getenv(confine.RequireConfinementEnv) == "1" {
		t.Fatalf("%s=1 needs the bind path of Landlock ABI 2, and this test binary was built without -tags olivares_testabi to cap the kernel's ABI", confine.RequireConfinementEnv)
	}
	requireSessionMounts(t)
	sealed := t.TempDir()
	skill := filepath.Join(sealed, "SKILL.md")
	if err := os.WriteFile(skill, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	folder, data := t.TempDir(), t.TempDir()
	policy := layoutPolicy(t, folder, data, PresetAsk)
	policy.Sealed = append(policy.Sealed, sealed)
	proc, err := NewProcRunner().Launch(t.Context(), LaunchSpec{
		Program: "/bin/sh", Args: []string{"-c", `truncate -s 0 "$1" 2>&1; echo "truncate=$?"; echo extra >> "$1" 2>&1; echo "append=$?"; cat "$1"`, "sh", skill},
		Dir:         folder,
		Confinement: policy, ConfinementRequired: true, ConfinementRequireTruncateProtection: true, WaitDelay: time.Second,
	})
	if err != nil {
		t.Fatalf("a session with read-only paths (Landlock ABI %d) was not started: %v", confine.Probe().ABI, err)
	}
	var out strings.Builder
	for frame := range proc.Output() {
		out.Write(frame.Data)
		out.WriteByte('\n')
	}
	if code, err := proc.Wait(); code != 0 || err != nil {
		t.Fatalf("the session: exit=%d err=%v\n%s", code, err, out.String())
	}
	got := out.String()
	if strings.Contains(got, "truncate=0") || strings.Contains(got, "append=0") {
		t.Fatalf("the session changed a read-only file:\n%s", got)
	}
	// Below ABI 3 the bind is what stops it; above, Landlock's own truncation rule.
	if bound && !strings.Contains(got, "Read-only file system") {
		t.Fatalf("the session's writes did not meet the read-only bind:\n%s", got)
	}
	if raw, err := os.ReadFile(skill); err != nil || string(raw) != "keep me\n" {
		t.Fatalf("the read-only file is now %q (%v)", raw, err)
	}
}
