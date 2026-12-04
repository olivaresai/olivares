// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Kept separate so the runtime specifications can run before this API exists.
// The check is the call below: it stops compiling the day ResolveFor drops the explicit use
// context from its signature (a method value is never nil, so there is nothing to test at run time).
func TestSecretUsePublicContract(t *testing.T) {
	requireResolveForSignature((*auth.SecretStore).ResolveFor)
}

func requireResolveForSignature(func(*auth.SecretStore, context.Context, model.TenantID, string, auth.SecretUse) ([]byte, error)) {
}
