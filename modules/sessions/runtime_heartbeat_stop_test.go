// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// «runtime Claim heartbeat failed … err="context canceled"» once per refused start: finalize
// stops the run's credential heartbeat, and a heartbeat stopped while its authority read was
// in flight reported its own cancellation as a failed renewal. A stopped heartbeat logs
// nothing.
func TestAStoppedHeartbeatReportsNoFailure(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(newHomeToolRunner(0)), WithCredentialSource(staticCred()), WithRuntimeCredentialHeartbeatInterval(time.Millisecond))
		buf := &lockedBuffer{}
		m.log = slog.New(slog.NewTextHandler(buf, nil))
		ctx := context.Background()
		dto, err := m.createRun(ctx, tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: ensureRuntimeTestProfileRef(t, m, tenant),
			Actor: "user:u1", ActorKind: "user",
		})
		if err != nil {
			t.Fatal(err)
		}
		lr, ok := m.rt.getLive(tenant, dto.RunRef)
		if !ok || lr.claim.SID == "" {
			t.Fatal("the run holds no live claim")
		}
		m.stopRuntimeCredentialHeartbeat(lr)
		for range 60 {
			m.startRuntimeCredentialHeartbeat(lr)
			time.Sleep(3 * time.Millisecond)
			m.stopRuntimeCredentialHeartbeat(lr)
		}
		time.Sleep(20 * time.Millisecond)
		if out := buf.String(); strings.Contains(out, "heartbeat failed") {
			t.Fatalf("a stopped heartbeat reported a failure: %s", out)
		}
	})
}
