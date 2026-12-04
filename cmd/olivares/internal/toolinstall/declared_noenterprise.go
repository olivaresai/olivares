// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package toolinstall

import (
	"context"
	"os"
	"strings"
)

// A selected plan or receipt from the licensed build takes the refusal path.
// The ordinary vendor plans have no declaration. Program is the entry a stored
// receipt names, read by detection to find the installed executable.
type ToolDeclaration struct {
	SourceURL string `json:"source_url"`
	Version   string `json:"version"`
	Program   string `json:"program"`
}

func (*ToolDeclaration) Driver() string { return "" }

type declaredProvider struct{ PackageProviderV2 }

func (*declaredProvider) prepare(context.Context, *PlanV2) error { return DeclaredToolRefusal() }

func declaredProgram(driver string) string { return strings.TrimPrefix(driver, "declared-") }

func DeclaredToolRefusal() error {
	return refuse(KindEditionRequired, "Declared tools and the catalog are part of Olivares AI Business; this tool was installed under a license that carried them")
}

func (e *Engine) requestV2Provider(req RequestV2) (PackageProviderV2, error) {
	if req.Declaration != nil {
		return nil, DeclaredToolRefusal()
	}
	return e.v2Provider(req.Driver)
}

func declaredSelection(RequestV2) (SelectionV2, error) { return SelectionV2{}, DeclaredToolRefusal() }
func validateDeclaredSelection(*SelectionV2) error     { return DeclaredToolRefusal() }
func verifyDeclaredReceipt(context.Context, *os.Root, string, *ReceiptV2) error {
	return DeclaredToolRefusal()
}
