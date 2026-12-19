// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

func TestParseApprovedRemoteScope_CanonicalForms(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		raw       string
		want      ApprovedRemoteScope
		origin    string
		canonical string
	}{
		{
			name:      "https default port with .git",
			raw:       "https://GitHub.COM/Acme/Widgets.git",
			want:      ApprovedRemoteScope{Scheme: "https", Host: "github.com", Port: "443", Repository: "acme/widgets"},
			origin:    "https://github.com:443/",
			canonical: "https://github.com:443/acme/widgets",
		},
		{
			name:      "https explicit port and trailing slash",
			raw:       "https://forge.example.test:8443/Org/SubGroup/Repo/",
			want:      ApprovedRemoteScope{Scheme: "https", Host: "forge.example.test", Port: "8443", Repository: "org/subgroup/repo"},
			origin:    "https://forge.example.test:8443/",
			canonical: "https://forge.example.test:8443/org/subgroup/repo",
		},
		{
			name:      "http default port",
			raw:       "http://git.internal.local/team/service",
			want:      ApprovedRemoteScope{Scheme: "http", Host: "git.internal.local", Port: "80", Repository: "team/service"},
			origin:    "http://git.internal.local:80/",
			canonical: "http://git.internal.local:80/team/service",
		},
		{
			name:      "ssh URL with git user and explicit port",
			raw:       "ssh://git@forge.example.test:2222/acme/widgets.git",
			want:      ApprovedRemoteScope{Scheme: "ssh", Host: "forge.example.test", Port: "2222", Repository: "acme/widgets"},
			origin:    "ssh://forge.example.test:2222/",
			canonical: "ssh://forge.example.test:2222/acme/widgets",
		},
		{
			name:      "scp style ssh remote",
			raw:       "git@Forge.Example.Test:Acme/Widgets.git",
			want:      ApprovedRemoteScope{Scheme: "ssh", Host: "forge.example.test", Port: "22", Repository: "acme/widgets"},
			origin:    "ssh://forge.example.test:22/",
			canonical: "ssh://forge.example.test:22/acme/widgets",
		},
		{
			name:      "ipv6 https host",
			raw:       "https://[2001:db8::1]:8443/acme/widgets.git",
			want:      ApprovedRemoteScope{Scheme: "https", Host: "2001:db8::1", Port: "8443", Repository: "acme/widgets"},
			origin:    "https://[2001:db8::1]:8443/",
			canonical: "https://[2001:db8::1]:8443/acme/widgets",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseApprovedRemoteScope(tc.raw)
			if err != nil {
				t.Fatalf("ParseApprovedRemoteScope(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			if got.Origin() != tc.origin {
				t.Fatalf("Origin() = %q, want %q", got.Origin(), tc.origin)
			}
			if got.Canonical() != tc.canonical {
				t.Fatalf("Canonical() = %q, want %q", got.Canonical(), tc.canonical)
			}
		})
	}
}

func TestParseApprovedRemoteScope_RejectsMalformedAndUnsafeInputs(t *testing.T) {
	t.Parallel()

	bad := []string{
		"",
		"   ",
		"https://forge.example.test/",
		"https://forge.example.test:8443",
		"https://forge.example.test/single-segment",
		"https://forge.example.test/acme/.git",
		"https://bot:secret-canary@forge.example.test/acme/widgets.git",
		"https://token@forge.example.test/acme/widgets.git",
		"ssh://git:secret-pass@forge.example.test/acme/widgets.git",
		"git:secret@forge.example.test:acme/widgets.git",
		"https://forge.example.test/acme/../other/widgets.git",
		"https://forge.example.test/acme/./widgets.git",
		"https://forge.example.test/acme/%2e%2e/other.git",
		"https://forge.example.test/acme/widgets%2fextra.git",
		"https://forge.example.test/acme/widgets?ref=main",
		"https://forge.example.test/acme/widgets#frag",
		"https://forge.example.test/acme/widgets\n",
		"https://*.example.test/acme/widgets",
		"file:///srv/git/acme/widgets.git",
		"git://forge.example.test/acme/widgets.git",
		"https://forge.example.test:0/acme/widgets",
		"https://forge.example.test:70000/acme/widgets",
		"https://forge.example.test/acme//widgets",
		"https://forge.example.test/acme\\widgets/repo",
	}

	for _, raw := range bad {
		if got, err := ParseApprovedRemoteScope(raw); err == nil {
			t.Errorf("ParseApprovedRemoteScope(%q) succeeded with %+v, want error", raw, got)
		} else if !errors.Is(err, ErrApprovedRemoteInvalid) {
			t.Errorf("ParseApprovedRemoteScope(%q) err = %v, want ErrApprovedRemoteInvalid", raw, err)
		}
	}
}

func TestApprovedRemoteScope_ExactRepositoryMatching(t *testing.T) {
	t.Parallel()

	httpsScope, err := ParseApprovedRemoteScope("https://forge.example.test/acme/widgets.git")
	if err != nil {
		t.Fatal(err)
	}

	matchingHTTPS := []string{
		"https://forge.example.test/acme/widgets",
		"https://forge.example.test/acme/widgets.git",
		"https://forge.example.test:443/ACME/WIDGETS/",
		"https://FORGE.EXAMPLE.TEST:443/acme/widgets.git/",
	}
	for _, m := range matchingHTTPS {
		if !httpsScope.Matches(m) {
			t.Errorf("httpsScope.Matches(%q) = false, want true", m)
		}
	}

	deniedHTTPS := []string{
		"https://forge.example.test/acme/other",
		"https://forge.example.test/acme/widgets-evil",
		"https://forge.example.test/acme/widgets/extra",
		"https://forge.example.test/other/widgets",
		"https://forge.example.test:8443/acme/widgets",
		"http://forge.example.test/acme/widgets",
		"ssh://git@forge.example.test/acme/widgets.git",
		"git@forge.example.test:acme/widgets.git",
		"https://user:pass@forge.example.test/acme/widgets.git",
		"https://forge.example.test/acme/other/../widgets.git",
		"https://forge.example.test/acme/widgets?x=1",
	}
	for _, d := range deniedHTTPS {
		if httpsScope.Matches(d) {
			t.Errorf("httpsScope.Matches(%q) = true, want false", d)
		}
	}

	sshScope, err := ParseApprovedRemoteScope("ssh://git@forge.example.test/acme/widgets.git")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{
		"git@forge.example.test:acme/widgets.git",
		"git@forge.example.test:Acme/Widgets",
		"ssh://forge.example.test:22/acme/widgets",
		"ssh://deploy@FORGE.EXAMPLE.TEST/acme/widgets.git",
	} {
		if !sshScope.Matches(m) {
			t.Errorf("sshScope.Matches(%q) = false, want true", m)
		}
	}
	for _, d := range []string{
		"git@forge.example.test:acme/other.git",
		"ssh://git@forge.example.test:2222/acme/widgets.git",
		"https://forge.example.test/acme/widgets.git",
		"ssh://git:pass@forge.example.test/acme/widgets.git",
	} {
		if sshScope.Matches(d) {
			t.Errorf("sshScope.Matches(%q) = true, want false", d)
		}
	}
}

func TestApprovedRemoteAllowlist_VerificationAndNetworkOrigins(t *testing.T) {
	t.Parallel()

	var nilList *ApprovedRemoteAllowlist
	if nilList.Allows("https://forge.example.test/acme/widgets") {
		t.Fatal("nil allowlist allowed a remote")
	}
	if err := nilList.Verify("https://forge.example.test/acme/widgets"); !errors.Is(err, ErrApprovedRemoteDenied) {
		t.Fatalf("nil Verify err = %v, want ErrApprovedRemoteDenied", err)
	}

	s1, err := ParseApprovedRemoteScope("https://forge.example.test:8443/acme/widgets.git")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := ParseApprovedRemoteScope("https://forge.example.test:8443/acme/gears")
	if err != nil {
		t.Fatal(err)
	}
	s3, err := ParseApprovedRemoteScope("git@forge.example.test:acme/widgets.git")
	if err != nil {
		t.Fatal(err)
	}
	list, err := NewApprovedRemoteAllowlist([]ApprovedRemoteScope{s1, s1, s2, s3})
	if err != nil {
		t.Fatalf("NewApprovedRemoteAllowlist: %v", err)
	}

	// Defensive copy on Scopes().
	gotScopes := list.Scopes()
	if len(gotScopes) != 3 {
		t.Fatalf("len(Scopes()) = %d, want 3 deduplicated scopes", len(gotScopes))
	}
	gotScopes[0].Repository = "mutated/repo"
	if list.Scopes()[0].Repository != "acme/widgets" {
		t.Fatal("mutating returned Scopes slice mutated allowlist internals")
	}

	// NetworkOrigins deduplicates shared host:port and omits ssh.
	wantOrigins := []string{"https://forge.example.test:8443/"}
	if got := list.NetworkOrigins(); !slices.Equal(got, wantOrigins) {
		t.Fatalf("NetworkOrigins() = %v, want %v", got, wantOrigins)
	}

	if !list.Allows("https://forge.example.test:8443/acme/widgets") ||
		!list.Allows("https://forge.example.test:8443/acme/gears.git") ||
		!list.Allows("ssh://git@forge.example.test:22/acme/widgets") {
		t.Fatal("allowlist refused an approved repository")
	}
	if list.Allows("https://forge.example.test:8443/acme/unapproved") {
		t.Fatal("allowlist admitted an unapproved repository on the same host:port")
	}

	// Verify rejects embedded credentials without echoing them.
	const secretCanary = "ghp_" + "scope_secret_canary_999"
	err = list.Verify("https://bot:" + secretCanary + "@forge.example.test:8443/acme/widgets")
	if !errors.Is(err, ErrApprovedRemoteInvalid) {
		t.Fatalf("Verify with credential err = %v, want ErrApprovedRemoteInvalid", err)
	}
	if strings.Contains(err.Error(), secretCanary) {
		t.Fatalf("Verify error leaked credential: %v", err)
	}

	// Invalid scope fails NewApprovedRemoteAllowlist closed.
	if _, err := NewApprovedRemoteAllowlist([]ApprovedRemoteScope{{Scheme: "https", Host: "forge.example.test", Repository: "../bad"}}); !errors.Is(err, ErrApprovedRemoteInvalid) {
		t.Fatalf("invalid scope err = %v, want ErrApprovedRemoteInvalid", err)
	}
}

type fakeScopedApprovedRemotes struct {
	scopes []ApprovedRemoteScope
}

func (f fakeScopedApprovedRemotes) ApprovedRemotes(context.Context, model.TenantID, model.ID) ([]string, error) {
	return nil, errors.New("fallback ApprovedRemotes should not be called when SessionApprovedRemoteScopes is implemented")
}

func (f fakeScopedApprovedRemotes) ApprovedRemoteScopes(context.Context, model.TenantID, model.ID) ([]ApprovedRemoteScope, error) {
	return f.scopes, nil
}

func TestConfigureApprovedRemotes_ScopedRepositoryGrantsAndOriginCoherence(t *testing.T) {
	t.Parallel()

	m, tenant, runner, _, _, _, prof := boundHarness(t)
	m.ApprovedRemotes = fakeScopedApprovedRemotes{
		scopes: []ApprovedRemoteScope{
			{Scheme: "https", Host: "Forge.Example.Test", Port: "8443", Repository: "Acme/Widgets.git"},
			{Scheme: "https", Host: "forge.example.test", Port: "8443", Repository: "acme/gears"},
			{Scheme: "ssh", Host: "forge.example.test", Port: "22", Repository: "acme/widgets"},
			// Malformed scope must be skipped without failing the launch.
			{Scheme: "https", Host: "forge.example.test", Port: "8443", Repository: "../escape"},
		},
	}

	dto, err := launchBound(m, tenant, prof)
	if err != nil {
		t.Fatalf("launch with scoped remotes: %v", err)
	}
	spec := runner.lastSpec()
	if spec.NetworkPolicy == nil {
		t.Fatal("expected confined network policy")
	}

	// Two approved repos on the same host:port share a single network origin entry.
	count := 0
	for _, p := range spec.NetworkPolicy.Providers {
		if p == "https://forge.example.test:8443/" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("providers = %v, want https://forge.example.test:8443/ exactly once", spec.NetworkPolicy.Providers)
	}

	// Ledger launch details record exact canonical repository scopes, not bare host:port.
	details := strings.Join(runEventDetails(t, m, tenant, dto.RunRef), "\n")
	if !strings.Contains(details, "https://forge.example.test:8443/acme/widgets") ||
		!strings.Contains(details, "https://forge.example.test:8443/acme/gears") {
		t.Fatalf("ledger details do not record repository-scoped approved remotes:\n%s", details)
	}
	if strings.Contains(details, "ssh://forge.example.test") || strings.Contains(details, "escape") {
		t.Fatalf("ledger details included ssh or malformed scope:\n%s", details)
	}
}

func TestConfigureApprovedRemotes_PublicOnlyAndEndpointBudgetCoherence(t *testing.T) {
	t.Parallel()

	// Verify PublicOnly (own-login) records granted origins cleanly without duplicates.
	policy := &egress.Policy{
		Providers:  []string{"https://api.anthropic.com"},
		PublicOnly: true,
	}
	widenNetwork(policy, "https://forge.example.test:8443/")
	widenNetwork(policy, "https://forge.example.test:8443/")
	if !slices.Equal(policy.Granted, []string{"https://forge.example.test:8443"}) {
		t.Fatalf("Granted = %v, want single deduplicated origin", policy.Granted)
	}

	// Verify provider-bound mode deduplicates identical origins as well.
	bound := &egress.Policy{
		Providers: []string{"https://api.anthropic.com"},
	}
	widenNetwork(bound, "https://forge.example.test:8443/")
	widenNetwork(bound, "https://forge.example.test:8443/")
	if !slices.Equal(bound.Providers, []string{"https://api.anthropic.com", "https://forge.example.test:8443/"}) {
		t.Fatalf("Providers = %v, want deduplicated provider + origin", bound.Providers)
	}
}
