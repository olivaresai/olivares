// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The printed apt step reads apt-cache's "Candidate:" line, a label apt translates ("Installationskandidat:" in German).
// Run as printed, with the tools stubbed and a German locale, it must still install the channel's candidate: it reads
// apt-cache in the C locale. The WSL 2 line runs the same script through sh -c and holds the same rule.
func TestPrintedAptStepReadsTheCandidateInAnyLocale(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on this host")
	}
	prev := detectPackageManager
	t.Cleanup(func() { detectPackageManager = prev })
	detectPackageManager = func() string { return pkgManagerApt }
	apt := editionSwitchBase(installPackage).Command
	wsl := editionSwitchBase(installWSL).Command
	_, script, ok := strings.Cut(wsl, "sh -c '")
	if !ok || !strings.HasSuffix(script, "'") {
		t.Fatalf("the WSL step is not one sh -c script: %s", wsl)
	}
	script = strings.TrimSuffix(script, "'")

	bin := t.TempDir()
	log := filepath.Join(bin, "installed")
	tools := map[string]string{
		"sudo":       `exec "$@"`,
		"olivares":   `exit 0`,
		"dpkg-query": `printf 1.0.2`,
		// apt-cache answers in the locale it runs in, as apt does.
		"apt-cache": `if [ "${LC_ALL:-}" = C ]; then label=Candidate; else label=Installationskandidat; fi
printf 'olivares-business:\n  Installiert:           (keine)\n  %s: 1.0.2\n  Versionstabelle:\n' "$label"`,
		// dpkg --compare-versions A ge B, for the plain versions of this test.
		"dpkg": `[ "$1" = --compare-versions ] && [ "$3" = ge ] || exit 2
[ -n "$2" ] && [ "$(printf '%s\n%s\n' "$2" "$4" | sort -V | head -n 1)" = "$4" ]`,
		"apt-get": `case "$1" in update) exit 0 ;; esac; printf '%s\n' "$*" >> ` + log,
	}
	for name, body := range tools {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, script string }{{"package", apt}, {"wsl", script}} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(log)
			cmd := exec.Command(sh, "-c", tc.script)
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "LANG=de_DE.UTF-8", "LANGUAGE=de"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("the step failed in a German locale: %v\n%s", err, out)
			}
			got, err := os.ReadFile(log)
			if err != nil || !strings.Contains(string(got), "olivares-business=1.0.2") {
				t.Fatalf("the step did not install the candidate (%v): %q\n%s", err, got, out)
			}
		})
	}
}
