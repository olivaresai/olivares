// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

const otherApprovedWorkspace model.ID = "ws-other"

// fakeApprovedRemotes answers the organization's approved push remotes of a
// workspace and records which workspaces it was asked for.
type fakeApprovedRemotes struct {
	mu    sync.Mutex
	asked []model.ID
}

func (f *fakeApprovedRemotes) ApprovedRemotes(_ context.Context, _ model.TenantID, workspace model.ID) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, workspace)
	if workspace == otherApprovedWorkspace {
		return []string{"https://other.example.test/"}, nil
	}
	return []string{"https://forge.example.test:8443/", "ssh://forge.example.test/"}, nil
}

func (f *fakeApprovedRemotes) workspaces() []model.ID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// A confined session reaches the push remote of its workspace's approved
// repository binding, and nothing else beyond what it had: a remote the agent
// adds itself is not a destination. A session on its own login keeps the host
// network.
func TestApprovedRemoteIsASessionDestination(t *testing.T) {
	t.Parallel()

	// The same launch with no approved remotes wired: the policy before.
	m0, tenant0, runner0, _, _, _, prof0 := boundHarness(t)
	if _, err := launchBound(m0, tenant0, prof0); err != nil {
		t.Fatalf("launch without approved remotes: %v", err)
	}
	before := runner0.lastSpec().NetworkPolicy
	if before == nil {
		t.Fatal("a record-bound session has no network boundary")
	}

	m, tenant, runner, _, _, _, prof := boundHarness(t)
	src := &fakeApprovedRemotes{}
	m.ApprovedRemotes = src
	dto, err := launchBound(m, tenant, prof)
	if err != nil {
		t.Fatalf("launch with approved remotes: %v", err)
	}
	if asked := src.workspaces(); dto.AuthzWorkspaceID == "" || !slices.Equal(asked, []model.ID{model.ID(dto.AuthzWorkspaceID)}) {
		t.Fatalf("approved remotes asked for %v, want the run's workspace %q", asked, dto.AuthzWorkspaceID)
	}
	after := runner.lastSpec().NetworkPolicy
	if after == nil {
		t.Fatal("approved remotes removed the session's network boundary")
	}
	if want := append(slices.Clone(before.Providers), "https://forge.example.test:8443/"); !slices.Equal(after.Providers, want) {
		t.Fatalf("providers = %v, want %v", after.Providers, want)
	}
	// An ssh remote is not granted: the proxy tunnels ssh only to a public listed host,
	// and a forge on the organization's network would refuse the whole launch.
	if !slices.Equal(after.PublicProviders, before.PublicProviders) {
		t.Fatalf("listed providers = %v, want %v unchanged", after.PublicProviders, before.PublicProviders)
	}
	// The relays and the held key are unchanged. The pin is the digest of each launch's own
	// session token, new on every launch, so two launches never share it; each
	// launch's pin must match the token its child holds.
	if len(after.Controls) != len(before.Controls) {
		t.Fatalf("approved remotes changed the relays: %d, before %d", len(after.Controls), len(before.Controls))
	}
	if len(after.ProviderKey) == 0 || string(after.ProviderKey) != string(before.ProviderKey) {
		t.Fatal("approved remotes changed the key the session proxy holds")
	}
	for name, launch := range map[string]*fakeRunner{"before": runner0, "after": runner} {
		policy := launch.lastSpec().NetworkPolicy
		token, ok := envValue(launch.lastSpec(), "ANTHROPIC_API_KEY")
		// The pin is computed from whatever the child holds, so first prove it holds a token
		// made for this launch, not the provider key.
		if !ok || !strings.HasPrefix(token, sessionTokenPrefix) || token == string(policy.ProviderKey) {
			t.Fatalf("the %s launch's child does not hold a session token (present %v)", name, ok)
		}
		if policy.CredentialSHA256 != sha256.Sum256([]byte(token)) {
			t.Fatalf("the %s launch's key pin is not the digest of its session token", name)
		}
	}
	if after.CredentialSHA256 == before.CredentialSHA256 {
		t.Fatal("two launches share one pin: it is not the digest of a token made for each launch")
	}
	for _, u := range append(slices.Clone(after.Providers), after.PublicProviders...) {
		if u == "https://other.example.test/" {
			t.Fatal("another workspace's approved remote reached this session")
		}
	}

	// A session on its own sign-in is held to its vendor's hosts (dev row 7.5b), and
	// the approved remote is its git destination too, beside them.
	fr := &fakeRunner{}
	own, _, ownTenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	stopModuleAtCleanup(t, own)
	own.ApprovedRemotes = &fakeApprovedRemotes{}
	if _, err := createProfiledTestRun(t, own, context.Background(), ownTenant, secretEnvParams(nil, false)); err != nil {
		t.Fatalf("own-login launch: %v", err)
	}
	policy := fr.lastSpec().NetworkPolicy
	if policy == nil {
		t.Fatal("a session on its own sign-in keeps this server's network")
	}
	// Beside the vendor's public hosts the remote is a grant: the proxy checks its
	// address at its start, and a forge on the organization's network does not refuse
	// the launch as a vendor host there would.
	if !slices.Equal(policy.Providers, []string{"https://api.anthropic.com"}) || !slices.Contains(policy.Granted, "https://forge.example.test:8443") {
		t.Fatalf("own-login providers %v grants %v, want the vendor's API and the approved remote granted", policy.Providers, policy.Granted)
	}
}

// What a session is given of an approved binding is its scheme://host:port: a remote
// that carries a user, a password or a path is not granted, and nothing of it reaches
// the launch (dev row 7.1, the binding's credential never enters the session).
func TestApprovedRemoteCarryingACredentialIsNotGranted(t *testing.T) {
	t.Parallel()
	m, tenant, runner, _, _, _, prof := boundHarness(t)
	m.ApprovedRemotes = credentialRemotes{}
	if _, err := launchBound(m, tenant, prof); err != nil {
		t.Fatal(err)
	}
	spec := runner.lastSpec()
	for _, u := range append(slices.Clone(spec.NetworkPolicy.Providers), spec.NetworkPolicy.PublicProviders...) {
		if strings.Contains(u, "forge.example.test") {
			t.Fatalf("a remote carrying a credential or a path was granted: %q", u)
		}
	}
	for _, e := range spec.Env {
		if strings.Contains(e.Value, approvedRemoteCanary) {
			t.Fatalf("the remote's credential reached the session's environment as %s", e.Name)
		}
	}
	for _, a := range spec.Args {
		if strings.Contains(a, approvedRemoteCanary) {
			t.Fatal("the remote's credential reached the session's arguments")
		}
	}
}

const approvedRemoteCanary = "binding-credential-canary-4995"

type credentialRemotes struct{}

func (credentialRemotes) ApprovedRemotes(context.Context, model.TenantID, model.ID) ([]string, error) {
	return []string{"https://bot:" + approvedRemoteCanary + "@forge.example.test/", "https://forge.example.test/acme/widgets.git"}, nil
}
