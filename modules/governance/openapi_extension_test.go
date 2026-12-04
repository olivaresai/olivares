// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package governance

import (
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

func TestOperationDocumentationComposition(t *testing.T) {
	before := additionalOperationDocumentation
	t.Cleanup(func() { additionalOperationDocumentation = before })
	additionalOperationDocumentation = func(method, pattern string) (api.ModuleOperationDocumentation, bool) {
		return api.ModuleOperationDocumentation{BodyKind: api.ModuleOperationBodyless}, method == "POST" && pattern == "/fixture"
	}
	m := &Module{}
	if doc, ok := m.OperationDocumentation("POST", "/fixture"); !ok || doc.BodyKind != api.ModuleOperationBodyless {
		t.Fatal("linked declaration lost")
	}
	if _, ok := m.OperationDocumentation("POST", "/unknown"); ok {
		t.Fatal("unknown route classified")
	}
	if doc, ok := m.OperationDocumentation("POST", "/policies"); !ok || doc.BodyKind != api.ModuleOperationJSONBody {
		t.Fatal("built-in declaration replaced")
	}
}
