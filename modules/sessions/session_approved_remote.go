// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A CONFINED SESSION'S APPROVED PUSH REMOTES.
//
// A session whose network is confined, to its provider or to its vendor's hosts on
// its own sign-in, may also reach the push remote of each repository binding the
// organization approved for the run's workspace. The binding's credential never
// enters the session: the agent pushes with whatever it has, and the engine's own
// publication path stays the one that holds the organization's credential. A remote
// the agent adds itself is no destination, because the proxy admits only listed
// endpoints.
//
// At the network layer the proxy enforces host:port destinations (TLS CONNECT does
// not inspect repository paths). Repository-level matching and restriction are
// enforced via ApprovedRemoteScope and ApprovedRemoteAllowlist (and recorded in
// launch diagnostics when SessionApprovedRemoteScopes is wired) so callers and
// guards verify exact canonical scheme/host/port/owner/repo paths while keeping
// the host:port egress allowlist coherent.

// sessionRelayEndpoints is the most hook and session relays a launch adds to its
// policy (egress.MaxEndpoints counts them).
const sessionRelayEndpoints = 3

var (
	// ErrApprovedRemoteInvalid is returned when a remote URL or scope is malformed,
	// carries embedded credentials, or lacks a valid canonical repository path.
	ErrApprovedRemoteInvalid = errors.New("sessions: approved remote is invalid")
	// ErrApprovedRemoteDenied is returned when a remote URL does not match any
	// approved repository scope.
	ErrApprovedRemoteDenied = errors.New("sessions: remote is not an approved repository")
)

// ApprovedRemoteScope is one canonical repository-level remote grant:
// scheme://host:port/owner/repo (normalized lowercase host and repository path,
// explicit port, no credentials, no query or fragment, no .git suffix).
type ApprovedRemoteScope struct {
	Scheme     string
	Host       string
	Port       string
	Repository string
}

// SessionApprovedRemotes lists the push endpoints of the repository bindings
// approved for a workspace, each as scheme://host:port/ with no path, user or
// token. The composition root binds it; unbound, no remote is granted.
type SessionApprovedRemotes interface {
	ApprovedRemotes(ctx context.Context, tenant model.TenantID, workspace model.ID) ([]string, error)
}

// SessionApprovedRemoteScopes is an optional extension of SessionApprovedRemotes
// that provides repository-scoped approved remotes (exact canonical owner/repo
// paths) in addition to network-layer host:port reachability.
type SessionApprovedRemoteScopes interface {
	ApprovedRemoteScopes(ctx context.Context, tenant model.TenantID, workspace model.ID) ([]ApprovedRemoteScope, error)
}

// ApprovedRemoteAllowlist holds validated, canonical repository-level remote
// scopes and enforces exact repository matching while deriving coherent
// host:port origins for the network-layer egress allowlist.
type ApprovedRemoteAllowlist struct {
	scopes []ApprovedRemoteScope
}

// NewApprovedRemoteAllowlist validates, canonicalizes, and deduplicates scopes.
// It fails closed if any scope is invalid.
func NewApprovedRemoteAllowlist(scopes []ApprovedRemoteScope) (*ApprovedRemoteAllowlist, error) {
	out := make([]ApprovedRemoteScope, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, s := range scopes {
		canon, err := canonicalizeApprovedRemoteScope(s)
		if err != nil {
			return nil, err
		}
		key := canon.Canonical()
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, canon)
	}
	return &ApprovedRemoteAllowlist{scopes: out}, nil
}

// Scopes returns a defensive copy of the canonical approved repository scopes.
func (a *ApprovedRemoteAllowlist) Scopes() []ApprovedRemoteScope {
	if a == nil || len(a.scopes) == 0 {
		return nil
	}
	return slices.Clone(a.scopes)
}

// Allows reports whether rawRemote matches an exact approved repository scope.
func (a *ApprovedRemoteAllowlist) Allows(rawRemote string) bool {
	if a == nil || len(a.scopes) == 0 {
		return false
	}
	cand, err := ParseApprovedRemoteScope(rawRemote)
	if err != nil {
		return false
	}
	for _, s := range a.scopes {
		if s == cand {
			return true
		}
	}
	return false
}

// Verify checks that rawRemote is a valid remote matching an approved repository
// scope, returning ErrApprovedRemoteInvalid or ErrApprovedRemoteDenied otherwise
// without echoing any embedded credentials.
func (a *ApprovedRemoteAllowlist) Verify(rawRemote string) error {
	cand, err := ParseApprovedRemoteScope(rawRemote)
	if err != nil {
		return err
	}
	if a != nil {
		for _, s := range a.scopes {
			if s == cand {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: %s", ErrApprovedRemoteDenied, cand.Canonical())
}

// NetworkOrigins returns the deduplicated HTTP/HTTPS scheme://host:port/ origins
// needed by the network-layer egress policy for these scopes. SSH scopes are
// omitted because the engine pushes to SSH remotes rather than tunneling them
// through a confined session proxy.
func (a *ApprovedRemoteAllowlist) NetworkOrigins() []string {
	if a == nil || len(a.scopes) == 0 {
		return nil
	}
	var origins []string
	for _, s := range a.scopes {
		if s.Scheme != "https" && s.Scheme != "http" {
			continue
		}
		origin := s.Origin()
		if !slices.Contains(origins, origin) {
			origins = append(origins, origin)
		}
	}
	return origins
}

// Origin returns the canonical network-layer scheme://host:port/ origin for s.
func (s ApprovedRemoteScope) Origin() string {
	return s.Scheme + "://" + net.JoinHostPort(s.Host, s.Port) + "/"
}

// Canonical returns the canonical repository-scoped URL scheme://host:port/owner/repo.
func (s ApprovedRemoteScope) Canonical() string {
	return s.Origin() + s.Repository
}

// Validate checks that s is a well-formed repository-scoped remote.
func (s ApprovedRemoteScope) Validate() error {
	_, err := canonicalizeApprovedRemoteScope(s)
	return err
}

// Matches reports whether rawRemote parses to the exact same canonical
// scheme, host, port, and repository path as s.
func (s ApprovedRemoteScope) Matches(rawRemote string) bool {
	canon, err := canonicalizeApprovedRemoteScope(s)
	if err != nil {
		return false
	}
	cand, err := ParseApprovedRemoteScope(rawRemote)
	if err != nil {
		return false
	}
	return canon == cand
}

// ParseApprovedRemoteScope parses an HTTP, HTTPS, SSH URL, or SCP-style SSH
// Git remote into a canonical ApprovedRemoteScope. Embedded HTTP(S) credentials,
// SSH passwords, query strings, fragments, path traversal, percent-encoding
// escapes, wildcards, and bare host-only URLs without a repository path are
// rejected.
func ParseApprovedRemoteScope(raw string) (ApprovedRemoteScope, error) {
	if raw == "" || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: empty or contains control/whitespace characters", ErrApprovedRemoteInvalid)
	}
	// SCP-style SSH syntax: [user@]host:owner/repo[.git] (no scheme separator).
	if !strings.Contains(raw, "://") {
		return parseSCPApprovedRemote(raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: malformed URL", ErrApprovedRemoteInvalid)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: query, fragment, or opaque path not permitted", ErrApprovedRemoteInvalid)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https", "http":
		if u.User != nil {
			return ApprovedRemoteScope{}, fmt.Errorf("%w: embedded credentials are not permitted", ErrApprovedRemoteInvalid)
		}
	case "ssh":
		if u.User != nil {
			if _, hasPass := u.User.Password(); hasPass {
				return ApprovedRemoteScope{}, fmt.Errorf("%w: embedded ssh password is not permitted", ErrApprovedRemoteInvalid)
			}
		}
	default:
		return ApprovedRemoteScope{}, fmt.Errorf("%w: unsupported scheme %q", ErrApprovedRemoteInvalid, scheme)
	}
	if strings.Contains(u.RawPath, "%") || strings.Contains(raw, "%") {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: percent-encoded characters are not permitted", ErrApprovedRemoteInvalid)
	}
	return canonicalizeApprovedRemoteScope(ApprovedRemoteScope{
		Scheme:     scheme,
		Host:       u.Hostname(),
		Port:       u.Port(),
		Repository: u.Path,
	})
}

func parseSCPApprovedRemote(raw string) (ApprovedRemoteScope, error) {
	if strings.ContainsAny(raw, "?#%") {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: invalid scp remote syntax", ErrApprovedRemoteInvalid)
	}
	var hostPart, repoPart string
	if idx := strings.Index(raw, "]:"); idx > 0 {
		hostPart, repoPart = raw[:idx+1], raw[idx+2:]
	} else {
		colon := strings.IndexByte(raw, ':')
		if colon <= 0 || colon == len(raw)-1 {
			return ApprovedRemoteScope{}, fmt.Errorf("%w: missing scheme or scp host separator", ErrApprovedRemoteInvalid)
		}
		hostPart, repoPart = raw[:colon], raw[colon+1:]
	}
	if repoPart == "" || strings.Contains(hostPart, "/") || strings.Contains(hostPart, "\\") {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: invalid scp host", ErrApprovedRemoteInvalid)
	}
	if at := strings.LastIndexByte(hostPart, '@'); at >= 0 {
		user := hostPart[:at]
		hostPart = hostPart[at+1:]
		// Reject empty user or embedded password/extra '@' in user part.
		if user == "" || strings.ContainsAny(user, ":@") {
			return ApprovedRemoteScope{}, fmt.Errorf("%w: invalid scp user", ErrApprovedRemoteInvalid)
		}
	}
	if strings.HasPrefix(hostPart, "[") && strings.HasSuffix(hostPart, "]") {
		hostPart = hostPart[1 : len(hostPart)-1]
	}
	return canonicalizeApprovedRemoteScope(ApprovedRemoteScope{
		Scheme:     "ssh",
		Host:       hostPart,
		Port:       "22",
		Repository: repoPart,
	})
}

func canonicalizeApprovedRemoteScope(s ApprovedRemoteScope) (ApprovedRemoteScope, error) {
	scheme := strings.ToLower(strings.TrimSpace(s.Scheme))
	defaultPort, ok := map[string]string{"https": "443", "http": "80", "ssh": "22"}[scheme]
	if !ok {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: unsupported scheme", ErrApprovedRemoteInvalid)
	}
	host := strings.ToLower(strings.TrimSpace(s.Host))
	if host == "" || len(host) > 253 ||
		strings.IndexFunc(host, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: invalid host", ErrApprovedRemoteInvalid)
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else if strings.ContainsAny(host, "*/\\%@:?#[]") {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: invalid host", ErrApprovedRemoteInvalid)
	}
	port := strings.TrimSpace(s.Port)
	if port == "" {
		port = defaultPort
	}
	portNum, err := strconv.Atoi(port)
	if err != nil || portNum < 1 || portNum > 65535 {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: invalid port", ErrApprovedRemoteInvalid)
	}
	repo, ok := canonicalApprovedRepoPath(s.Repository)
	if !ok {
		return ApprovedRemoteScope{}, fmt.Errorf("%w: invalid repository path", ErrApprovedRemoteInvalid)
	}
	return ApprovedRemoteScope{
		Scheme:     scheme,
		Host:       host,
		Port:       strconv.Itoa(portNum),
		Repository: repo,
	}, nil
}

// canonicalApprovedRepoPath normalizes and validates a Git repository path such
// as "owner/repo" or "group/subgroup/repo". It strips one leading/trailing slash
// and an optional ".git" suffix, lowercases the result, and requires at least
// two safe path segments with no dot traversal or special characters.
func canonicalApprovedRepoPath(raw string) (string, bool) {
	if raw == "" || strings.Contains(raw, "\\") || strings.Contains(raw, "%") ||
		strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return "", false
	}
	p := strings.TrimPrefix(raw, "/")
	p = strings.TrimSuffix(p, "/")
	if p == "" || len(p) > 512 {
		return "", false
	}
	segments := strings.Split(p, "/")
	if len(segments) < 2 {
		return "", false
	}
	last := segments[len(segments)-1]
	if strings.HasSuffix(strings.ToLower(last), ".git") {
		last = last[:len(last)-4]
		segments[len(segments)-1] = last
	}
	for i, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
		for _, r := range seg {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			default:
				return "", false
			}
		}
		segments[i] = strings.ToLower(seg)
	}
	return strings.Join(segments, "/"), true
}

// configureApprovedRemotes adds the run's approved push remotes to a confined
// launch's network. https and http go with the providers, which may resolve to a
// private address (a forge is often on the organization's network). An ssh remote is
// not granted: the proxy tunnels ssh only to a public administrator-listed host, and
// one on a reserved address would refuse the whole launch; the organization's own
// push goes through the engine, with its credential, not through the session.
// A failure to list them does not refuse the launch: the session keeps its
// boundary and the remote is simply not granted.
func (m *Module) configureApprovedRemotes(ctx context.Context, tenant model.TenantID, runRef string, p *CreateRunParams, spec *LaunchSpec) {
	if m.rt.ApprovedRemotes == nil || spec.NetworkPolicy == nil || spec.NetworkPolicy.Open {
		// A session held to no host reaches its remotes on the organization's network.
		return
	}
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		m.warnf("sessions: the approved push remotes were not read; none is granted", "run_ref", runRef, "err", redactErr(err))
		return
	}
	workspaceID := model.ID(rec.String(colRunAuthzWorkspaceID))
	if scoped, ok := m.rt.ApprovedRemotes.(SessionApprovedRemoteScopes); ok {
		m.configureScopedApprovedRemotes(ctx, tenant, runRef, workspaceID, scoped, p, spec.NetworkPolicy)
		return
	}
	remotes, err := m.rt.ApprovedRemotes.ApprovedRemotes(ctx, tenant, workspaceID)
	if err != nil {
		m.warnf("sessions: the approved push remotes were not read; none is granted", "run_ref", runRef, "err", redactErr(err))
		return
	}
	policy := spec.NetworkPolicy
	var granted []string
	for _, raw := range remotes {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			m.warnf("sessions: an approved push remote is malformed; it is not granted", "run_ref", runRef)
			continue
		}
		if slices.Contains(granted, raw) {
			continue
		}
		// The hook and session relays are added later in the launch: their room
		// is kept.
		if len(policy.Providers)+len(policy.PublicProviders)+max(len(policy.Controls), sessionRelayEndpoints) >= egress.MaxEndpoints {
			m.warnf("sessions: the session's network has no room for more endpoints; an approved push remote is not granted", "run_ref", runRef, "remote", raw)
			continue
		}
		switch u.Scheme {
		case "https", "http":
			// The first provider is the session's bound endpoint, the one its key
			// is checked against: a remote never takes that place.
			if len(policy.Providers) == 0 {
				m.warnf("sessions: the session's network has no bound provider; an approved push remote is not granted", "run_ref", runRef, "remote", raw)
				continue
			}
			widenNetwork(policy, raw)
		case "ssh":
			m.warnf("sessions: an approved ssh push remote is not a session destination; the engine pushes to it", "run_ref", runRef, "remote", raw)
			continue
		default:
			m.warnf("sessions: an approved push remote has no supported scheme; it is not granted", "run_ref", runRef, "remote", raw)
			continue
		}
		granted = append(granted, raw)
	}
	if len(granted) != 0 {
		p.egressDetail = strings.TrimSpace(p.egressDetail + " approved remotes " + strings.Join(granted, ","))
	}
}

func (m *Module) configureScopedApprovedRemotes(
	ctx context.Context,
	tenant model.TenantID,
	runRef string,
	workspaceID model.ID,
	source SessionApprovedRemoteScopes,
	p *CreateRunParams,
	policy *egress.Policy,
) {
	scopes, err := source.ApprovedRemoteScopes(ctx, tenant, workspaceID)
	if err != nil {
		m.warnf("sessions: the approved push remotes were not read; none is granted", "run_ref", runRef, "err", redactErr(err))
		return
	}
	var granted []string
	addedOrigins := make(map[string]struct{}, len(scopes))
	for _, rawScope := range scopes {
		scope, err := canonicalizeApprovedRemoteScope(rawScope)
		if err != nil {
			m.warnf("sessions: an approved push remote scope is malformed; it is not granted", "run_ref", runRef)
			continue
		}
		canonical := scope.Canonical()
		if slices.Contains(granted, canonical) {
			continue
		}
		switch scope.Scheme {
		case "https", "http":
			// The first provider is the session's bound endpoint, the one its key
			// is checked against: a remote never takes that place.
			if len(policy.Providers) == 0 {
				m.warnf("sessions: the session's network has no bound provider; an approved push remote is not granted", "run_ref", runRef, "remote", canonical)
				continue
			}
			origin := scope.Origin()
			if _, exists := addedOrigins[origin]; !exists {
				// The hook and session relays are added later in the launch: their room
				// is kept. Multiple approved repositories on the same origin share one
				// network endpoint slot.
				if !policyHasOrigin(policy, origin) &&
					len(policy.Providers)+len(policy.PublicProviders)+max(len(policy.Controls), sessionRelayEndpoints) >= egress.MaxEndpoints {
					m.warnf("sessions: the session's network has no room for more endpoints; an approved push remote is not granted", "run_ref", runRef, "remote", canonical)
					continue
				}
				widenNetwork(policy, origin)
				addedOrigins[origin] = struct{}{}
			}
			granted = append(granted, canonical)
		case "ssh":
			m.warnf("sessions: an approved ssh push remote is not a session destination; the engine pushes to it", "run_ref", runRef, "remote", canonical)
			continue
		}
	}
	if len(granted) != 0 {
		p.egressDetail = strings.TrimSpace(p.egressDetail + " approved remotes " + strings.Join(granted, ","))
	}
}

func policyHasOrigin(policy *egress.Policy, raw string) bool {
	if !policy.PublicOnly {
		return slices.Contains(policy.Providers, raw)
	}
	if d := grantDestination(raw); d != "" {
		u, err := url.Parse(raw)
		if err == nil {
			return slices.Contains(policy.Granted, u.Scheme+"://"+d)
		}
	}
	return false
}

// widenNetwork adds raw, an https or http URL, to a confined launch's network beside
// its provider. A policy held to a vendor's public hosts (PublicOnly, a session on
// the tool's own sign-in) takes it as a grant instead, whose address the proxy checks
// at its start and which may be on the organization's network: beside the vendor's
// hosts it would be held to a public address and refuse the whole launch there.
func widenNetwork(policy *egress.Policy, raw string) {
	if !policy.PublicOnly {
		if !slices.Contains(policy.Providers, raw) {
			policy.Providers = append(policy.Providers, raw)
		}
		return
	}
	if d := grantDestination(raw); d != "" {
		u, _ := url.Parse(raw)
		grant := u.Scheme + "://" + d
		if !slices.Contains(policy.Granted, grant) {
			policy.Granted = append(policy.Granted, grant)
		}
	}
}
