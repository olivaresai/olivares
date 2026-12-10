// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import "errors"

// SELinux is Linux's: off Linux no folder has a label, and selinuxFolderRefusal says nothing.
func isSELinuxDenialErrno(error) bool { return false }

func readFolderLabel(string) (string, error) { return "", errors.ErrUnsupported }

func modeAllows(string, bool) bool { return false }
