// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

// withheldNullContract is empty in a Community build: the Claude adoption routes
// that declare a null are not served here.
var withheldNullContract = map[string]string{}
