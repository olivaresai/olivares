// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/sensitivity"
	"github.com/olivaresai/olivares/modules/sessions"
)

// workContentGuard keeps the modules independent: sessions owns the port and
// the composition root adapts the canonical security detector. Content is refused for a
// credential it gives, not for code that names one.
type workContentGuard struct{}

func (workContentGuard) Inspect(_ context.Context, _ model.TenantID, _ model.ID, _ string, content []byte) (sessions.ContentDecision, error) {
	for _, hit := range sensitivity.ClassifyWritten(string(content)) {
		if hit.Class == sensitivity.SecretCredential {
			return sessions.ContentDecision{Allowed: false, Code: "secret_rejected"}, nil
		}
	}
	return sessions.ContentDecision{Allowed: true, Code: "clean"}, nil
}

// workAgentLifecycle is implemented by governance in the composition root.
// Keeping only scalar model vocabulary here preserves the module boundary:
// sessions never imports governance, and cmd never interprets lifecycle rows.
type workAgentLifecycle interface {
	AgentEligibleForWork(context.Context, model.TenantID, string) (bool, error)
}
