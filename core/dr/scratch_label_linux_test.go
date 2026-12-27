// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/hostcmd"
)

// scratchSELinux stands for the host's SELinux: the engine's own context, the enforcing mode
// and the label a new folder gets.
func scratchSELinux(t *testing.T, self, enforce, label string) {
	t.Helper()
	dir := t.TempDir()
	selfPath, enforcePath := filepath.Join(dir, "current"), filepath.Join(dir, "enforce")
	if err := os.WriteFile(selfPath, []byte(self+"\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(enforcePath, []byte(enforce), 0o600); err != nil {
		t.Fatal(err)
	}
	prevSelf, prevEnforce, prevLabel := scratchSelfContext, scratchEnforce, scratchLabelOf
	t.Cleanup(func() { scratchSelfContext, scratchEnforce, scratchLabelOf = prevSelf, prevEnforce, prevLabel })
	scratchSelfContext, scratchEnforce = selfPath, enforcePath
	scratchLabelOf = func(string) (string, error) { return label, nil }
}

// Under the enforcing Olivares policy the restore's child reads the sealed member only in a
// folder of the backups' type or the engine's /tmp scratch type. A backup directory of any other
// type is refused before the restore writes anything, saying how to label it; without SELinux,
// permissive, or outside the engine's domain, nothing is checked.
func TestMakeEngineScratchRefusesAFolderTheRestoreChildCannotRead(t *testing.T) {
	t.Setenv("TMPDIR", "")
	backups := filepath.Join(t.TempDir(), "srv-backups")
	if err := os.Mkdir(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	scratchHost(t, t.TempDir(), nil)
	const engine = "system_u:system_r:olivares_t:s0"

	for _, typ := range []string{"olivares_backups_t", "olivares_engine_tmp_t"} {
		scratchSELinux(t, engine, "1", "system_u:object_r:"+typ+":s0")
		s, err := MakeEngineScratch("dr-restore-", 1, backups)
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		s.Remove()
	}

	scratchSELinux(t, engine, "1", "system_u:object_r:var_t:s0")
	_, err := MakeEngineScratch("dr-restore-", 1, backups)
	var refused *NoScratchError
	if !errors.As(err, &refused) || refused.Fix == "" {
		t.Fatalf("a var_t backup directory = %v, want a refusal that says how to label it", err)
	}
	for _, want := range []string{"nothing was written", "var_t", "olivares_backups_t", "semanage fcontext -a -t olivares_backups_t " + hostcmd.Word(hostcmd.FileContextRule(backups)), "restorecon -R " + hostcmd.Word(backups)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "bytes free on the filesystem") || strings.Contains(err.Error(), "run the command again") {
		t.Errorf("the refusal %q speaks of room or of running a command again", err)
	}
	if entries, _ := os.ReadDir(backups); len(entries) != 0 {
		t.Fatalf("the refused folder is still there: %v", entries)
	}

	// A folder of another service keeps its label: the refusal gives no command that takes the folder from it.
	scratchSELinux(t, engine, "1", "system_u:object_r:httpd_sys_content_t:s0")
	_, err = MakeEngineScratch("dr-restore-", 1, backups)
	if !errors.As(err, &refused) {
		t.Fatalf("a web server's folder = %v, want a refusal", err)
	}
	for _, want := range []string{"nothing was written", "httpd_sys_content_t", "do not change the label", "a folder of their own", "TMPDIR"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "semanage") || strings.Contains(err.Error(), "restorecon") {
		t.Errorf("the refusal %q gives a command that takes the folder from its service", err)
	}

	// /srv has a free type, and the command would label everything in it.
	scratchSELinux(t, engine, "1", "system_u:object_r:var_t:s0")
	if why, fix := engineScratchLabelRefusal(backups, "/srv"); why == "" || strings.Contains(fix, "semanage") || !strings.Contains(fix, "a folder of their own") {
		t.Errorf("a backup directory that is /srv itself = %q, %q, want no command", why, fix)
	}

	for name, self := range map[string][2]string{
		"permissive":         {engine, "0"},
		"another domain":     {"unconfined_u:unconfined_r:unconfined_t:s0", "1"},
		"no Olivares policy": {"system_u:system_r:init_t:s0", "1"},
	} {
		scratchSELinux(t, self[0], self[1], "system_u:object_r:var_t:s0")
		s, err := MakeEngineScratch("dr-restore-", 1, backups)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s.Remove()
	}
}
