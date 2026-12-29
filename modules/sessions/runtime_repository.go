// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/egress"
)

// Repository sources use HTTPS without ambient credentials, redirects, hooks,
// filters, submodules or local transports. The agent receives only the checkout.
func validateRepositorySource(source, ref string) error {
	u, err := url.Parse(source)
	if err != nil || len(source) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path == "" || u.Opaque != "" {
		return badRequest("repository_url must be an HTTPS repository URL without credentials, query or fragment")
	}
	if len(ref) > 512 || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\x00\r\n:") {
		return badRequest("invalid repository_ref")
	}
	return nil
}

// repositoryResolver looks up a repository's host. A variable so that a test can name the addresses of a host.
var repositoryResolver egress.Resolver = egress.NetResolver{}

// repositoryPeer refuses a repository whose host leads to a link-local address, a cloud's metadata service,
// multicast or no address (egress.NeverLiftable). Loopback and a private network stay allowed: people keep a Git
// server of their own there. git looks the host up again by itself, so it is given the repository's address with
// the host as it was judged, and the setting that holds that host to the judged addresses. A git older than 2.37
// ignores the setting: there the check before the fetch stands alone.
func repositoryPeer(ctx context.Context, source string) (fetch string, settings []string, err error) {
	unreachable := badRequest("could not fetch the requested repository and ref")
	u, err := url.Parse(source)
	if err != nil {
		return "", nil, unreachable
	}
	host, err := egress.CanonicalHost(u.Hostname())
	if err != nil {
		// The strict form has no underscore, and a host of a private network may have one.
		host = strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	}
	ip := net.ParseIP(host)
	if _, err := strconv.ParseUint(host[strings.LastIndexByte(host, '.')+1:], 0, 64); err == nil && ip == nil {
		// git's client reads such a name as an IPv4 address (0xa9fea9fe), whatever a look-up of it answers.
		return "", nil, unreachable
	}
	lookup, cancel := context.WithTimeout(ctx, worktreeGitTimeout)
	defer cancel()
	ips, err := egress.Resolve(lookup, repositoryResolver, egress.Destination{Host: host, IP: ip})
	if err != nil || len(ips) == 0 {
		// The engine reads the hosts file and the DNS. This machine's own name and an mDNS one may be known only
		// to the system's resolver, which git asks; no DNS server answers for them.
		if own, _ := os.Hostname(); strings.HasSuffix(host, ".local") || strings.EqualFold(host, own) {
			return source, nil, nil
		}
		return "", nil, unreachable
	}
	peers := make([]string, 0, len(ips))
	for _, peer := range ips {
		if egress.NeverLiftable(peer) && !peer.IsLoopback() {
			return "", nil, badRequest("the host of repository_url leads to a link-local address or a cloud's metadata service, and a session cannot start from there")
		}
		peers = append(peers, strings.TrimSuffix(net.JoinHostPort(peer.String(), ""), ":")) // an IPv6 address in brackets
	}
	port := u.Port()
	u.Host = strings.TrimSuffix(net.JoinHostPort(host, port), ":")
	if ip != nil {
		return u.String(), nil, nil
	}
	if port == "" {
		port = "443"
	}
	return u.String(), []string{"-c", "http.curloptResolve=" + host + ":" + port + ":" + strings.Join(peers, ",")}, nil
}

func prepareRepositorySource(ctx context.Context, dir, source, ref string) error {
	if err := validateRepositorySource(source, ref); err != nil {
		return err
	}
	fetch, settings, err := repositoryPeer(ctx, source)
	if err != nil {
		return err
	}
	if ref == "" {
		ref = "HEAD"
	}
	if _, err := gitOK(ctx, dir, "init", "--quiet", "."); err != nil {
		return badRequest("could not initialize the repository checkout")
	}
	// gitRun supplies an isolated environment and bounds the command and its output.
	_, code, _, err := gitRunWithHome(ctx, dir, dir, append(settings,
		"-c", "protocol.https.allow=always", "-c", "http.followRedirects=false", "fetch", "--quiet", "--depth=1", "--", fetch, ref)...)
	if err != nil {
		return err
	}
	if code != 0 {
		return badRequest("could not fetch the requested repository and ref")
	}

	if _, err := gitOK(ctx, dir, "checkout", "--quiet", "--detach", "FETCH_HEAD"); err != nil {
		return badRequest("could not check out the requested repository ref")
	}
	if _, err := gitOK(ctx, dir, "remote", "add", "origin", source); err != nil {
		return badRequest("could not record the repository origin")
	}
	return nil
}
