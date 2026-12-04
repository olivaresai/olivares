// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

func TestProtocolBindingReconcileMuxRefusesUnwiredProtocol(t *testing.T) {
	mux := newProtocolBindingReconcileMux()
	_, err := mux.TestProtocolBinding(context.Background(), model.NewTenantID(),
		sessions.ProtocolBindingReconcileRequest{
			Binding: sessions.ProtocolBinding{Protocol: sessions.BindingProtocolMCP},
		})
	if err == nil {
		t.Fatal("expected unwired MCP protocol to be refused")
	}
}
