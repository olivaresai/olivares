// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"testing"
)

// `systemctl reload` works on a system that has no /bin/kill: a minimal Debian or Ubuntu does not have it, and no
// package of Olivares AI asks for the one that brings it. The line is run as systemd runs it, with MAINPID in its
// environment, and with a PATH that has a shell and nothing else.
func TestTheReloadOfTheServiceNeedsNoKillProgram(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	onlyShell := t.TempDir()
	if err := os.Symlink(shell, filepath.Join(onlyShell, "sh")); err != nil {
		t.Fatal(err)
	}
	for _, unit := range []string{"packaging/service/systemd.service", "packaging/systemd/olivares.service"} {
		t.Run(unit, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(unit)))
			if err != nil {
				t.Fatal(err)
			}
			// The start of the service already needs /usr/bin/env (ExecStartPre).
			line := regexp.MustCompile(`(?m)^ExecReload=(/usr/bin/env .*)$`).FindSubmatch(raw)
			if line == nil {
				t.Fatalf("the reload runs a program that the system may not have: %s",
					regexp.MustCompile(`(?m)^ExecReload=.*$`).Find(raw))
			}
			engine := exec.Command("sleep", "60")
			if err := engine.Start(); err != nil {
				t.Fatal(err)
			}
			// systemd and a shell split this line into the same words.
			reload := exec.Command(shell, "-c", string(line[1]))
			reload.Env = []string{"PATH=" + onlyShell, "MAINPID=" + strconv.Itoa(engine.Process.Pid)}
			if out, err := reload.CombinedOutput(); err != nil {
				_ = engine.Process.Kill()
				_ = engine.Wait()
				t.Fatalf("%s: %v\n%s", line[1], err, out)
			}
			var ended *exec.ExitError
			if err := engine.Wait(); !errors.As(err, &ended) || ended.Sys().(syscall.WaitStatus).Signal() != syscall.SIGHUP {
				t.Fatalf("the service got %v, want SIGHUP", err)
			}
		})
	}
}
