// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"io/fs"
	"strings"

	"github.com/olivaresai/olivares/core/runtime/documents"
)

const (
	// apparmorPolicyDir is there only where this run sees AppArmor's own policy: not in a container, whose /sys has
	// no securityfs, and not where AppArmor is off. Its profiles file lists each loaded profile with its mode, and
	// only root may read it.
	apparmorPolicyDir = "/sys/kernel/security/apparmor"
	// documentsProfile is the profile the .deb of olivares-documents loads (packaging/apparmor/olivares-documents.conf),
	// and documentsProfileShipped the copy it carries.
	documentsProfile        = "olivares-documents"
	documentsProfileShipped = "/usr/share/olivares/apparmor/olivares-documents"
	// selinuxDocumentsType is the domain of the converter in the package's policy, and selinuxDocumentsExecType the
	// type of its Python, by which the policy moves it there.
	selinuxDocumentsType     = "olivares_documents_t"
	selinuxDocumentsExecType = "olivares_documents_exec_t"
)

// doctorDocumentsConfinement reports whether the document converter has a profile (AppArmor) or a domain (SELinux) of
// its own on this host. It never fails: without one the converter works and keeps its other limits (no network, no
// file outside its libraries, bounded memory and time), so the missing one is a warning. engine is the
// selinux-confinement check: the policy moves the converter into its domain only from the engine's.
func doctorDocumentsConfinement(deps doctorDeps, engine doctorCheck) doctorCheck {
	const (
		without = "; it keeps its other limits"
		relabel = "label it: sudo restorecon -RFv /usr/lib/olivares/markitdown"
	)
	c := doctorCheck{Name: "document-converter-confinement", Status: "not_applicable"}
	if deps.readFile == nil || deps.stat == nil {
		c.Status, c.Detail = "unknown", "this run cannot read the host's AppArmor and SELinux state"
		c.Remediation = "run olivares doctor on the engine host"
		return c
	}
	if _, err := deps.stat(documents.Python); err != nil {
		c.Detail = "the document converter (olivares-documents) is not installed on this host"
		return c
	}
	if _, err := deps.readFile(selinuxEnforcePath); err == nil {
		if engine.Status != "pass" {
			c.Status, c.Detail = engine.Status, "the document converter has its SELinux domain only where the engine has its own (selinux-confinement)"
			if c.Status == "fail" {
				c.Status = "warn"
			}
			c.Remediation = engine.Remediation
			return c
		}
		label, err := "", errors.New("this run does not read file labels")
		if deps.selinuxLabel != nil {
			label, err = deps.selinuxLabel(documents.Python)
		}
		switch {
		case err != nil:
			c.Status, c.Detail = "unknown", "the SELinux label of "+documents.Python+" could not be read: "+err.Error()
			c.Remediation = relabel
		case selinuxContextType(label) != selinuxDocumentsExecType:
			c.Status, c.Detail = "warn", documents.Python+" is labeled "+label+", not "+selinuxDocumentsExecType+", so SELinux gives the document converter no domain of its own"+without
			c.Remediation = relabel
		default:
			c.Status, c.Detail = "pass", "SELinux confines the document converter in "+selinuxDocumentsType
		}
		return c
	}
	if _, err := deps.stat(apparmorPolicyDir); err != nil {
		c.Detail = "neither AppArmor nor SELinux confines programs in this system, so the document converter has no profile of its own" + without
		return c
	}
	raw, err := deps.readFile(apparmorPolicyDir + "/profiles")
	if err != nil {
		c.Status, c.Detail = "unknown", "the loaded AppArmor profiles could not be read: "+err.Error()
		if errors.Is(err, fs.ErrPermission) {
			c.Remediation = "run olivares doctor as root on the engine host"
		}
		return c
	}
	mode := ""
	for line := range strings.Lines(string(raw)) {
		if rest, ok := strings.CutPrefix(line, documentsProfile+" ("); ok {
			mode, _, _ = strings.Cut(rest, ")")
		}
	}
	switch mode {
	case "enforce":
		c.Status, c.Detail = "pass", "AppArmor confines the document converter with the profile "+documentsProfile
		return c
	case "":
		c.Status, c.Detail = "warn", "the AppArmor profile of the document converter ("+documentsProfile+") is not loaded"+without
	default:
		c.Status, c.Detail = "warn", "the AppArmor profile of the document converter ("+documentsProfile+") is loaded in "+mode+" mode, which refuses nothing"+without
	}
	if _, err := deps.stat(documentsProfileShipped); err != nil {
		c.Remediation = "on Debian and Ubuntu, install the olivares-documents of the engine's release, which brings the profile (sudo apt install olivares-documents)"
	} else {
		c.Remediation = "load it: sudo dpkg-reconfigure olivares-documents, which says why if AppArmor refuses it; a profile that aa-disable or aa-complain set aside comes back with sudo aa-enforce " + documentsProfile
	}
	return c
}
