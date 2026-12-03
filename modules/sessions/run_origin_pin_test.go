// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// The pin the Business build's relay relies on (it stamps a remote run's requests with
// Module.RunStamp in egress.OriginHeader): right after a launch, the stamp the launch carries
// (LaunchSpec.Origin, which its proxies and its runner's relay take) is the run's stamp, and the
// engine admits a request stamped with it. A resume is a launch of its own: it carries a new
// stamp, the old launch's stamp is refused from then on, and the new one is admitted.
func TestARunsStampIsItsLaunchsAndAResumeReplacesIt(t *testing.T) {
	ctx := context.Background()
	fr := &fakeRunner{initSID: "sess-stamp-pin"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	stopModuleAtCleanup(t, m)
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:u1", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	stamped := func(stamp string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/session/mcp", nil)
		r.Header.Set(egress.OriginHeader, stamp)
		return r
	}
	first, ok := m.RunStamp(tenant, dto.RunRef)
	if launched := fr.lastSpec(); !ok || first == "" || launched.Origin != first {
		t.Fatalf("right after the launch, the launch carries %q and the run's stamp is %q (%v): want the same", launched.Origin, first, ok)
	}
	if err := m.RequestFromRun(stamped(first), tenant, dto.RunRef); err != nil {
		t.Fatalf("a request stamped with the launch's stamp was refused: %v", err)
	}

	waitFor(t, "the tool's session id captured", func() bool {
		d, _ := m.getRun(ctx, tenant, dto.RunRef)
		return d.ClaudeSessionID == "sess-stamp-pin"
	})
	if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
		t.Fatalf("stopRun: %v", err)
	}
	if _, err := m.resumeRun(ctx, tenant, dto.RunRef, "user:u1", "user", ""); err != nil {
		t.Fatalf("resumeRun: %v", err)
	}
	second, ok := m.RunStamp(tenant, dto.RunRef)
	if resumed := fr.lastSpec(); !ok || second == "" || resumed.Origin != second || second == first {
		t.Fatalf("after the resume, the launch carries %q and the run's stamp is %q (%v); want one new stamp, not the first launch's", resumed.Origin, second, ok)
	}
	if err := m.RequestFromRun(stamped(first), tenant, dto.RunRef); err == nil {
		t.Fatal("after the resume, a request stamped with the first launch's stamp was admitted")
	}
	if err := m.RequestFromRun(stamped(second), tenant, dto.RunRef); err != nil {
		t.Fatalf("after the resume, a request stamped with the new launch's stamp was refused: %v", err)
	}
}
