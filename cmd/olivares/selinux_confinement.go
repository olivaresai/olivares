// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

// THE ENGINE'S OWN SELINUX DOMAIN, SAID WHERE AN ADMINISTRATOR LOOKS.
//
// On a host whose SELinux enforces, the package's policy (olivares-selinux) puts the engine in olivares_t. When SELinux
// refuses the package's module (Fedora 43's libsepol could not read the module 1.0.0 shipped), systemd starts the same
// engine in unconfined_service_t and nothing else says so: the service is active and the console answers. The engine
// reads its own context at every start, prints a block when it is not in olivares_t, and records the context in
// console.json, where `olivares first-boot` and `olivares doctor` read it.

// selinuxPolicyPackages are the files olivares-selinux installs its module from: the CIL from 1.0.1 on, the compiled
// module before. Either one means this host was meant to confine the engine.
var selinuxPolicyPackages = []string{
	"/usr/share/selinux/packages/targeted/olivares.cil.bz2",
	"/usr/share/selinux/packages/targeted/olivares.pp.bz2",
}

// selinuxEngineType is the domain the package's policy gives the engine. Where SELinux enforces is read from
// selinuxEnforcePath (dr_restore_selinux.go).
const selinuxEngineType = "olivares_t"

// selinuxSelf is the engine's own context and whether SELinux confines it as the package meant. Context is empty where
// SELinux is off. Unconfined is true only where SELinux enforces, the policy package is installed and the engine is not
// in olivares_t.
type selinuxSelf struct {
	Context    string
	Unconfined bool
}

// probeSELinuxSelf reads the calling process's context. readFile and stat are os.ReadFile and os.Stat outside tests.
func probeSELinuxSelf(readFile func(string) ([]byte, error), stat func(string) (fs.FileInfo, error)) selinuxSelf {
	enforce, err := readFile(selinuxEnforcePath)
	if err != nil {
		return selinuxSelf{} // SELinux is off, or this is not Linux
	}
	raw, err := readFile("/proc/self/attr/current")
	if err != nil {
		return selinuxSelf{}
	}
	self := selinuxSelf{Context: strings.TrimRight(string(raw), "\x00\n")}
	if strings.TrimSpace(string(enforce)) != "1" || !selinuxPolicyPackageInstalled(stat) {
		return self
	}
	self.Unconfined = selinuxContextType(self.Context) != selinuxEngineType
	return self
}

func selinuxPolicyPackageInstalled(stat func(string) (fs.FileInfo, error)) bool {
	for _, path := range selinuxPolicyPackages {
		if _, err := stat(path); err == nil {
			return true
		}
	}
	return false
}

// selinuxContextType is the type field of user:role:type:level, or "" for anything else.
func selinuxContextType(context string) string {
	fields := strings.SplitN(context, ":", 4)
	if len(fields) < 3 {
		return ""
	}
	return fields[2]
}

// selinuxUnconfinedAdvice is the paragraph the engine, first-boot and doctor print for an engine outside olivares_t
// on a host that enforces: what is missing, what still holds, and how to get the confinement.
func selinuxUnconfinedAdvice(context string) string {
	return fmt.Sprintf("SELinux enforces on this host, but the engine runs as %s, not in %s: SELinux does not confine the "+
		"engine or its sessions (each session keeps its Landlock confinement). The policy module olivares is missing "+
		"(semodule -l lists no olivares), or the engine's program lost its label (ls -Z /usr/bin/olivares). To confine "+
		"them, reinstall the policy package (sudo dnf reinstall olivares-selinux; on SUSE, sudo zypper install -f "+
		"olivares-selinux), whose output names why SELinux refused the module if it still does, then restart the "+
		"engine (sudo systemctl restart olivares).", context, selinuxEngineType)
}

// writeSELinuxUnconfined prints the block when context is an engine outside olivares_t on an enforcing host.
func writeSELinuxUnconfined(out io.Writer, context string) {
	fmt.Fprintf(out, "\n=== SELINUX CONFINEMENT ABSENT ===\n%s\n==================================\n\n", selinuxUnconfinedAdvice(context))
}

// probeEngineSELinux is probeSELinuxSelf on the real files.
func probeEngineSELinux() selinuxSelf {
	return probeSELinuxSelf(os.ReadFile, os.Stat)
}
