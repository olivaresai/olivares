// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"testing"
	"time"
)

// The bound of one native status process holds the slowest `opencode auth list` measured on a
// 2-vCPU server, the documented minimum (24.4 s under load; 15.2-16.0 s idle), so most reads get
// the tool's real answer. A 15 s bound timed those reads out and disabled Start. It stays inside
// the provider probe's own bound, which runs it.
func TestStatusTimeoutHoldsTheSlowestMeasuredRead(t *testing.T) {
	const slowestMeasured = 24400 * time.Millisecond
	if statusTimeout <= slowestMeasured {
		t.Fatalf("statusTimeout = %s, want above the slowest measured auth list (%s)", statusTimeout, slowestMeasured)
	}
	if statusTimeout >= providerProbeTimeout {
		t.Fatalf("statusTimeout = %s, want inside providerProbeTimeout (%s)", statusTimeout, providerProbeTimeout)
	}
}
