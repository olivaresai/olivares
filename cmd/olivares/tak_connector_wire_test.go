// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

// TestS349TAKConnectorWired is the wire-proof that the TAK connector is a real,
// reachable capability of the production binary, not merged code that no server path
// exercises ("merged code != delivered capability"): the tak connector is CONSTRUCTIBLE
// through buildInProcSource, the exact in-process source builder the production
// `serve`/`collector` wiring calls (wireSources → buildInProcSource, sources.go). A green
// run means an operator's OLIVARES_SOURCES_CONFIG entry `{"kind":"tak"}` resolves to a
// live connector whose stable descriptor name is "olivares.tak", not an "unknown kind"
// WARN. That the CoT feed is scopeable through source bindings (P6, Engineer) is proved
// in the licensed build, which carries them (TestS349TAKCoTFeedScopeable).
func TestS349TAKConnectorWired(t *testing.T) {
	conn, ok := buildInProcSource("tak")
	if !ok {
		t.Fatal("buildInProcSource(\"tak\") = _, false: the tak connector is NOT wired into the production source builder")
	}
	if conn == nil {
		t.Fatal("buildInProcSource(\"tak\") returned a nil sdk.SourceConnector")
	}
	var _ sdk.SourceConnector = conn //nolint:staticcheck // QF1011: the production wiring depends on exactly this type
	if got := conn.Descriptor().Name; got != "olivares.tak" {
		t.Fatalf("tak connector Descriptor().Name = %q, want %q", got, "olivares.tak")
	}
}
