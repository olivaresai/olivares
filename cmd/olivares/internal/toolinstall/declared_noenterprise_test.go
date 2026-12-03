// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package toolinstall

import (
	"context"
	"strings"
	"testing"
)

func TestCommunityDeclaredToolRefusalsNameBusinessEdition(t *testing.T) {
	eng := &Engine{}
	req := RequestV2{
		Driver:      "declared-demo",
		Declaration: &ToolDeclaration{SourceURL: "https://example.invalid/demo", Version: "1.0.0", Program: "demo"},
	}

	cases := []struct {
		name string
		err  error
	}{
		{name: "DeclaredToolRefusal", err: DeclaredToolRefusal()},
		{name: "requestV2Provider", err: func() error { _, err := eng.requestV2Provider(req); return err }()},
		{name: "declaredSelection", err: func() error { _, err := declaredSelection(req); return err }()},
		{name: "validateDeclaredSelection", err: validateDeclaredSelection(&SelectionV2{})},
		{name: "verifyDeclaredReceipt", err: verifyDeclaredReceipt(context.Background(), nil, "", &ReceiptV2{})},
		{name: "declaredProvider.prepare", err: (&declaredProvider{}).prepare(context.Background(), &PlanV2{})},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err == nil {
				t.Fatal("expected refusal error, got nil")
			}
			if got := KindOf(tc.err); got != KindEditionRequired {
				t.Fatalf("KindOf(err) = %q, want %q", got, KindEditionRequired)
			}
			msg := tc.err.Error()
			if !strings.Contains(msg, "Olivares AI Business") {
				t.Fatalf("refusal %q does not name Olivares AI Business", msg)
			}
			if strings.Contains(msg, "admit this source") {
				t.Fatalf("Community refusal %q still tells the user to admit in the catalog", msg)
			}
		})
	}
}
