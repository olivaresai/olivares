// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package main

func inspectFileOwner(string) (string, string) { return "owner unavailable", "unknown" }

func accountSpecForDir(string) string { return "olivares:olivares" }
