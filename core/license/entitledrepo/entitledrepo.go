// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package entitledrepo is the one place that says what the entitled package channel looks like on a host: the
// files APT and DNF read, their paths and modes, the key path they name and the login the licensing service's
// adapters take with the download credential. `olivares license connect apt-refresh|dnf-refresh` run as root on a
// plain Debian or Fedora host, and the Fedora appliance's olivares-entitled-repo, write exactly these files from the
// handoff the product publishes.
//
// The credential is written only to a file of mode 0600 owned by root, and never returned in an error.
package entitledrepo

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/aptrefresh"
	"github.com/olivaresai/olivares/core/license/dnfrefresh"
)

// The APT side: a deb822 source, its credential in apt's own auth.conf.d (apt reads only a root-owned, private
// file there), and the package repository's OpenPGP public key the source names. The key is the purchaser's to
// install: it is never fetched from the network here.
const (
	APTSources = "/etc/apt/sources.list.d/olivares-entitled.sources"
	APTAuth    = "/etc/apt/auth.conf.d/olivares-entitled.conf"
	APTKey     = "/etc/apt/keyrings/olivares-package-repository.asc"
	APTLogin   = "olivares-apt"
)

// The DNF side: one repository file that holds the credential, and the key it names. On the appliance the key is
// in the image; on a plain host the purchaser installs it.
const (
	DNFRepoDir  = "/etc/yum.repos.d"
	DNFRepoFile = "olivares-entitled.repo"
	DNFRepo     = DNFRepoDir + "/" + DNFRepoFile
	DNFKey      = "/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository"
	DNFLogin    = "olivares-dnf"
)

// dnfCost puts the entitled channel before the public repository for a package both offer under one name, version and
// release (the SELinux policies are in both): dnf then takes this channel's copy, always the same one, instead of either.
// It is a cost (dnf's default is 1000) and not a priority: a priority would hide a newer version the other repository
// offers, and a cost only decides between equals.
const dnfCost = "cost=500\n"

// File is one file to install: an absolute path, its mode and its bytes.
type File struct {
	Path    string
	Mode    uint32
	Content []byte
}

// hostPort is the authority a repository file may carry: a DNS name or IPv4 address and an optional port. DNF splits
// baseurl on commas and expands $variables, and Go decodes %xx escapes and accepts other bytes in a URL host, so
// anything outside this grammar is refused rather than passed through.
var hostPort = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$`)

// loopbackV6HostPort is the bracketed form an IPv6 loopback origin takes; originFor accepts it only once the address
// is known to be loopback.
var loopbackV6HostPort = regexp.MustCompile(`^\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)

// Origin returns the scheme and authority of the licensing service the product reports, or an error.
// Only https is accepted: the credential travels as a Basic password, so a plain http origin is refused.
func Origin(raw string) (string, error) {
	return originFor(raw, false)
}

// originFor validates raw as a licensing service origin. When allowLoopbackHTTP is true (used only
// when root-owned /etc/olivares/license-trust.json opts into local loopback testing), plain http
// is permitted only for a literal loopback address (127.0.0.0/8 or ::1), never a name: the credential is refused
// before any file holding it is rendered.
func originFor(raw string, allowLoopbackHTTP bool) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("entitledrepo: the licensing service origin is not a URL")
	}
	loopbackHTTP := allowLoopbackHTTP && u.Scheme == "http" && license.LoopbackHTTPHost(u.Hostname())
	switch {
	case u.Scheme == "http" && !loopbackHTTP:
		return "", errors.New("entitledrepo: the licensing service origin is plain http; the package credential travels " +
			"only over https, or over http to a loopback address (127.0.0.0/8 or ::1, never a name) on a host whose root opted into local testing")
	case u.Scheme != "https" && !loopbackHTTP:
		return "", errors.New("entitledrepo: the licensing service origin must be https")
	case !hostPort.MatchString(u.Host) && (!loopbackHTTP || !loopbackV6HostPort.MatchString(u.Host)):
		return "", errors.New("entitledrepo: the licensing service origin is not a host name and a port")
	case u.User != nil, u.Opaque != "", u.RawQuery != "", u.ForceQuery, u.Fragment != "":
		return "", errors.New("entitledrepo: the licensing service origin carries more than a scheme and a host")
	case u.Path != "" && u.Path != "/":
		return "", errors.New("entitledrepo: the licensing service origin carries a path")
	}
	return u.Scheme + "://" + u.Host, nil
}

// checkIssued refuses a handoff that fails its schema, is not issued or has expired.
func checkIssued(valid error, outcome string, exp *int64, now time.Time) error {
	switch {
	case valid != nil:
		return errors.New("entitledrepo: the handoff is not a valid document")
	case outcome != "issued":
		return fmt.Errorf("entitledrepo: the handoff outcome is %s, not issued", outcome)
	case *exp <= now.Unix():
		return errors.New("entitledrepo: the credential in the handoff has expired")
	}
	return nil
}

// APT returns the files for an issued APT handoff: the credential first, so apt never reads a source it has no
// credential for. The values come from grammars the product already enforced, so none can add a line.
func APT(origin string, d aptrefresh.Document, now time.Time) ([]File, error) {
	base, err := Origin(origin)
	if err != nil {
		return nil, err
	}
	_, verr := d.Marshal()
	if err := checkIssued(verr, string(d.Outcome), d.Exp, now); err != nil {
		return nil, err
	}
	root := "/apt/v1/ctx/" + *d.Context + "/"
	auth := fmt.Sprintf("machine %s%s login %s password %s\n", strings.TrimPrefix(base, "https://"), root, APTLogin, *d.Credential)
	sources := fmt.Sprintf("Types: deb\nURIs: %s%s\nSuites: %s\nComponents: main\nSigned-By: %s\n",
		base, root, strings.Join(d.Suites, " "), APTKey)
	return []File{{APTAuth, 0o600, []byte(auth)}, {APTSources, 0o644, []byte(sources)}}, nil
}

// DNF returns the repository file for an issued DNF handoff: one section per suite the service granted, each with
// both signature checks on. The suites listed are the ones the license earns now: an expired license keeps only the
// security suite.
func DNF(origin string, d dnfrefresh.Document, now time.Time) ([]File, error) {
	base, err := Origin(origin)
	if err != nil {
		return nil, err
	}
	_, verr := d.Marshal()
	if err := checkIssued(verr, string(d.Outcome), d.Exp, now); err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("# Written by Olivares from the licensing service's answer; replaced on every refresh.\n")
	b.WriteString("# The suites listed are the ones the license earns now: an expired license keeps only the security suite.\n")
	for _, suite := range d.Suites {
		fmt.Fprintf(&b, "\n[olivares-%s]\n", suite)
		fmt.Fprintf(&b, "name=Olivares %s\n", strings.ReplaceAll(suite, "-", " "))
		fmt.Fprintf(&b, "baseurl=%s/dnf/v1/ctx/%s/%s\n", base, *d.Context, suite)
		fmt.Fprintf(&b, "username=%s\n", DNFLogin)
		fmt.Fprintf(&b, "password=%s\n", *d.Credential)
		b.WriteString("enabled=1\n")
		// A credential that lapsed (the licensing service not reached for a day) must not stop the host's other
		// repositories: dnf skips a section it cannot read, as it does for the public repository. Olivares's own
		// update and edition steps require these sections on their command lines.
		b.WriteString("skip_if_unavailable=1\n")
		b.WriteString(dnfCost)
		// Each check on its own: in DNF 4 gpgcheck checks the packages and repo_gpgcheck the metadata. DNF 4 has no
		// pkg_gpgcheck (it ignores an option it does not know), so naming it would leave the packages unchecked.
		b.WriteString("gpgcheck=1\nrepo_gpgcheck=1\n")
		fmt.Fprintf(&b, "gpgkey=file://%s\n", DNFKey)
		b.WriteString("metadata_expire=0\ntype=rpm-md\n")
	}
	return []File{{DNFRepo, 0o600, []byte(b.String())}}, nil
}
