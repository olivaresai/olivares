// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWSLKernelOnlyForAMicrosoftKernel: the look for WSLInterop under /proc/sys/fs, which SELinux refuses the
// confined engine, is made only on a WSL kernel.
func TestWSLKernelOnlyForAMicrosoftKernel(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"Linux version 6.6.87.2-microsoft-standard-WSL2 (root@builder) (gcc 11.2.0) #1 SMP", true},
		{"Linux version 6.12.0-211.74.1.el10_2.x86_64 (mockbuild@x64-builder02.almalinux.org) #1 SMP", false},
		{"Linux version 6.12.48+deb13-amd64 (debian-kernel@lists.debian.org) #1 SMP", false},
	} {
		file := filepath.Join(dir, "version")
		if err := os.WriteFile(file, []byte(tc.version), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := wslKernel(file); got != tc.want {
			t.Errorf("wslKernel(%q) = %v, want %v", tc.version, got, tc.want)
		}
	}
	if wslKernel(filepath.Join(dir, "missing")) {
		t.Error("wslKernel of an unreadable file = true, want false")
	}
}

// TestWSLInstallLooksForInteropOnlyOnAWSLKernel: isWSLInstall makes the look under /proc/sys/fs only when
// /proc/version names a Microsoft kernel, so an engine SELinux confines is not refused it at every start.
func TestWSLInstallLooksForInteropOnlyOnAWSLKernel(t *testing.T) {
	if _, err := os.Stat("/etc/olivares/wsl-distribution"); err == nil {
		t.Skip("this host is the Olivares AI WSL distribution: the marker answers before any look")
	}
	dir := t.TempDir()
	prevVersion, prevInterop := procVersionFile, wslInterop
	t.Cleanup(func() { procVersionFile, wslInterop = prevVersion, prevInterop })
	looked := 0
	wslInterop = func() bool { looked++; return false }
	for _, tc := range []struct {
		version string
		looks   int
	}{
		{"Linux version 6.12.0-211.74.1.el10_2.x86_64 (mockbuild@x64-builder02.almalinux.org) #1 SMP", 0},
		{"Linux version 6.6.87.2-microsoft-standard-WSL2 (root@builder) (gcc 11.2.0) #1 SMP", 1},
	} {
		procVersionFile = filepath.Join(dir, "version")
		if err := os.WriteFile(procVersionFile, []byte(tc.version), 0o600); err != nil {
			t.Fatal(err)
		}
		looked = 0
		if wslInstall() {
			t.Errorf("wslInstall() on %q = true, want false (no interop)", tc.version)
		}
		if looked != tc.looks {
			t.Errorf("on %q WSLInterop was looked up %d times, want %d", tc.version, looked, tc.looks)
		}
	}
}
