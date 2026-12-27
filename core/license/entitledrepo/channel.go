// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"errors"
	"fmt"
	"strings"
)

// channel.go writes the private package channel that `olivares activate` opens: the license service's
// `/connect/v2/apt` and `/connect/v2/dnf` doors, behind HTTP Basic authentication with the package credential of
// the activation. The doors serve the entitled publication as the license service's readers accept it, with the
// suites of the 1.0.0 channel: apt `dists/<suite>/…` with component `main`, and one rpm-md repository per suite at
// `<suite>/repodata/…` (no architecture in the path).
//
// Every file is written by this binary, the repository's OpenPGP public key included: the key comes from the
// build (PackageRepositoryKey), never from the network and never from the person, so a host installed exactly as
// the install guide says (the public key inline in olivares.sources) needs nothing placed by hand. The credential
// is only ever in a root-owned file of mode 0600, never in a URL.

// The zypper side (openSUSE, SLES): a repository file and its credentials file, which zypper reads from
// /etc/zypp/credentials.d by the name the URL's `credentials` parameter gives (a file name, not a secret).
const (
	ZypperRepo        = "/etc/zypp/repos.d/olivares-entitled.repo"
	ZypperCredentials = "/etc/zypp/credentials.d/olivares-entitled"
)

// Suites are the entitled suites the doors serve: security fixes and the feature releases.
var Suites = []string{"entitled-security", "entitled-stable"}

// RepositoryIDs are the dnf and zypper repository ids ChannelFiles writes, one per suite (the 1.0.0 channel's ids).
func RepositoryIDs() []string {
	ids := make([]string, len(Suites))
	for i, s := range Suites {
		ids[i] = "olivares-" + s
	}
	return ids
}

// Package managers the channel is written for.
const (
	ManagerAPT    = "apt"
	ManagerDNF    = "dnf"
	ManagerZypper = "zypper"
)

// ChannelFiles are the files of the private channel for one package manager: the source with the credential in a
// root-only file and the repository key from this build. base is the license service origin (https, no path).
func ChannelFiles(manager, base, username, password string) ([]File, error) {
	return ChannelFilesForOrigin(manager, base, username, password, false)
}

// ChannelFilesForOrigin renders the private channel files like ChannelFiles; when allowLoopbackHTTP is true,
// a loopback http origin (127.0.0.0/8 or ::1, never a name) is permitted for local root-trusted test harnesses.
func ChannelFilesForOrigin(manager, base, username, password string, allowLoopbackHTTP bool) ([]File, error) {
	origin, err := originFor(base, allowLoopbackHTTP)
	if err != nil {
		return nil, err
	}
	if !basicPart(username) || !basicPart(password) {
		return nil, errors.New("entitledrepo: the package credential is not a user name and a password apt, dnf and zypper can carry")
	}
	key := PackageRepositoryKey()
	switch manager {
	case ManagerAPT:
		root := origin + "/connect/v2/apt"
		// apt's auth.conf matches a machine without a scheme only over https; it refuses to send a credential over
		// plain http unless the machine names http:// itself ("the protocol is not encrypted. Annotate with http://").
		machine := strings.TrimPrefix(origin, "https://")
		auth := fmt.Sprintf("machine %s/connect/v2/apt/ login %s password %s\n", machine, username, password)
		sources := fmt.Sprintf("# Written by `olivares activate`; `olivares deactivate` removes it.\n"+
			"Types: deb\nURIs: %s\nSuites: %s\nComponents: main\nSigned-By: %s\n", root, strings.Join(Suites, " "), APTKey)
		return []File{{APTKey, 0o644, key}, {APTAuth, 0o600, []byte(auth)}, {APTSources, 0o644, []byte(sources)}}, nil
	case ManagerDNF:
		var b strings.Builder
		b.WriteString("# Written by `olivares activate`; `olivares deactivate` removes it.\n")
		for _, suite := range Suites {
			fmt.Fprintf(&b, "\n[olivares-%s]\nname=Olivares AI %s\n", suite, strings.ReplaceAll(suite, "-", " "))
			fmt.Fprintf(&b, "baseurl=%s/connect/v2/dnf/%s\n", origin, suite)
			fmt.Fprintf(&b, "username=%s\npassword=%s\n", username, password)
			// gpgcheck is the package check in DNF 4 and DNF 5 alike (pkg_gpgcheck is DNF 5's name for it).
			// A credential that lapsed, or a license service out of reach, must not stop the host's other repositories:
			// dnf skips a section it cannot read. The edition switch requires these sections on its own command line.
			b.WriteString("enabled=1\nskip_if_unavailable=1\ngpgcheck=1\npkg_gpgcheck=1\nrepo_gpgcheck=1\n")
			b.WriteString(dnfCost)
			fmt.Fprintf(&b, "gpgkey=file://%s\n", DNFKey)
			b.WriteString("metadata_expire=6h\ntype=rpm-md\n")
		}
		return []File{{DNFKey, 0o644, key}, {DNFRepo, 0o600, []byte(b.String())}}, nil
	case ManagerZypper:
		var b strings.Builder
		b.WriteString("# Written by `olivares activate`; `olivares deactivate` removes it.\n")
		for _, suite := range Suites {
			fmt.Fprintf(&b, "\n[olivares-%s]\nname=Olivares AI %s\n", suite, strings.ReplaceAll(suite, "-", " "))
			fmt.Fprintf(&b, "baseurl=%s/connect/v2/dnf/%s?credentials=%s\n", origin, suite, "olivares-entitled")
			fmt.Fprintf(&b, "enabled=1\nautorefresh=1\ntype=rpm-md\ngpgcheck=1\nrepo_gpgcheck=1\npkg_gpgcheck=1\ngpgkey=file://%s\n", DNFKey)
		}
		creds := fmt.Sprintf("username=%s\npassword=%s\n", username, password)
		return []File{{DNFKey, 0o644, key}, {ZypperCredentials, 0o600, []byte(creds)}, {ZypperRepo, 0o644, []byte(b.String())}}, nil
	}
	return nil, fmt.Errorf("entitledrepo: no private channel for the package manager %q", manager)
}

// ChannelPaths are the files ChannelFiles writes that hold or name the credential, for removal. The repository key
// stays: it is a public key, and the public channel of a host may name the same path.
func ChannelPaths(manager string) []string {
	switch manager {
	case ManagerAPT:
		return []string{APTSources, APTAuth}
	case ManagerDNF:
		return []string{DNFRepo}
	case ManagerZypper:
		return []string{ZypperRepo, ZypperCredentials}
	}
	return nil
}

func basicPart(s string) bool {
	if s == "" || len(s) > 8192 {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f || r == '#' {
			return false
		}
	}
	return true
}
