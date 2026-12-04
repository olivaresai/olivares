// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"slices"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A session launched in a test pins its destinations through the test's resolver, not the
// host's DNS: a Codex session on its own sign-in asks it for chatgpt.com.
func TestASessionTestsProxyResolvesItsDestinationsWithoutTheHostsDNS(t *testing.T) {
	confine.RequireLandlock(t, 1)
	m, _, tenant, prof := codexHarness(t, AuthSourceAccountHome)
	resolver, ok := m.egressResolver.(*testEgressResolver)
	if !ok {
		t.Fatalf("the runtime harness gives the module no test resolver: %T", m.egressResolver)
	}
	setCodexFixture(t, prof, codexFixture{ThreadID: "thread-dns", Account: "apikey"})
	dto, err := codexLaunch(t, m, tenant, prof)
	if err != nil {
		t.Fatal(err)
	}
	lr, _ := m.rt.getLive(tenant, dto.RunRef)
	reapOwnedChild(t, lr)
	if names := resolver.names(); !slices.Contains(names, "chatgpt.com") {
		t.Fatalf("the session proxy did not ask the test's resolver for chatgpt.com; it asked for %q", names)
	}
}
