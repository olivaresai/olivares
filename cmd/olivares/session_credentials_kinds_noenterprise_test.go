// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix && !enterprise

package main

// sessionCredentialKinds are the credentials a launch hands its child in a Community build
// (TestSessionCredentialsEndWithTheSession): the hook PEP bearer and the work token. The
// communication token is the licensed build's (EDITIONS K3).
var sessionCredentialKinds = []string{"hook PEP bearer", "work token"}
