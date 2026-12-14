// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

// SELinux is Linux's: off Linux no policy can be asked.
func selinuxDirAccess(string, string, bool) error { return errSELinuxCannotLook }
