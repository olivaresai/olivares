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

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// THE ENGINE'S OWN SELINUX DOMAIN, SAID WHERE AN ADMINISTRATOR LOOKS.
//
// On a host whose SELinux enforces, the package's policy (olivares-selinux) puts the engine in olivares_t. When SELinux
// refuses the package's module (Fedora 43's libsepol could not read the module 1.0.0 shipped), systemd starts the same
// engine in unconfined_service_t and nothing else says so: the service is active and the console answers. The engine
// reads its own context at every start, prints a block when it is not in olivares_t, and records the context in
// console.json, where `olivares first-boot` and `olivares doctor` read it.

// selinuxPolicyPackages are the files olivares-selinux installs its module from (coreconfine.SELinuxPolicyPackages).
// Either one means this host was meant to confine the engine.
var selinuxPolicyPackages = coreconfine.SELinuxPolicyPackages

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
// on a host that enforces: what is missing, what the engine does meanwhile, and how to get the confinement.
func selinuxUnconfinedAdvice(context string) string {
	return fmt.Sprintf("SELinux enforces on this host, but the engine runs as %s, not in %s: SELinux does not confine the "+
		"engine, and the engine starts no session until it runs in %s. The policy module olivares is missing "+
		"(semodule -l lists no olivares), or the engine's program lost its label (ls -Z /usr/bin/olivares). To confine "+
		"them, reinstall the policy package (sudo dnf reinstall olivares-selinux; on openSUSE, from the directory "+
		"holding the verified package, sudo zypper install -f --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm), "+
		"whose output names why SELinux refused the module if it still does, then restart the engine "+
		"(sudo systemctl restart olivares).", context, selinuxEngineType, selinuxEngineType)
}

// writeSELinuxUnconfined prints the block when context is an engine outside olivares_t on an enforcing host.
func writeSELinuxUnconfined(out io.Writer, context string) {
	fmt.Fprintf(out, "\n=== SELINUX CONFINEMENT ABSENT ===\n%s\n==================================\n\n", selinuxUnconfinedAdvice(context))
}

// probeEngineSELinux is probeSELinuxSelf on the real files.
func probeEngineSELinux() selinuxSelf {
	return probeSELinuxSelf(os.ReadFile, os.Stat)
}

// selinuxPolicyBehindSelf reports, for an engine SELinux enforces on and confines in olivares_t, a policy package older
// than this engine needs (coreconfine.SELinuxPolicyBehind), and the release it records.
func selinuxPolicyBehindSelf(self selinuxSelf) (string, bool) {
	if self.Unconfined || selinuxContextType(self.Context) != selinuxEngineType {
		return "", false
	}
	if enforce, err := os.ReadFile(selinuxEnforcePath); err != nil || strings.TrimSpace(string(enforce)) != "1" {
		return "", false
	}
	return coreconfine.SELinuxPolicyBehind(selinuxPolicyPackageInstalled(os.Stat), func() ([]byte, error) {
		return os.ReadFile(coreconfine.SELinuxPolicyReleaseFile)
	})
}
