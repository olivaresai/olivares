// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"crypto/ed25519"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
)

// newSecurityModules constructs nothing in a Community build: the security module
// (findings, cases, forensics and inline guardrails) is part of Olivares AI Engineer
// (EDITIONS.md R4, R5), the Community export withholds it, and its namespace answers
// through the registry placeholder, which keeps its tables. The licensed build
// constructs it (wire_security_enterprise.go).
func newSecurityModules(*audit.Signer, []ed25519.PublicKey, *approvalBridge) []api.Module {
	return nil
}
