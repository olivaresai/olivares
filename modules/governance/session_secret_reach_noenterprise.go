// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package governance

import (
	"context"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// SessionSecretReach is the Community type stub for secret reach provenance (Olivares AI Engineer).
type SessionSecretReach struct {
	ID       string
	Secret   string
	Label    string
	InEffect bool
	Grants   []SessionSecretReachGrant
}

// SessionSecretReachGrant is one stored grant on a secret in the reach provenance view.
type SessionSecretReachGrant struct {
	ID          string
	SubjectKind string
	SubjectRef  string
	InEffect    bool
}

// SessionSecretsReachedBy returns no secrets in !enterprise builds because session-secret reach
// provenance is an Olivares AI Engineer capability.
func (*Module) SessionSecretsReachedBy(context.Context, model.TenantID, auth.Principal, SessionSecretDoor) ([]SessionSecretReach, error) {
	return nil, nil
}
