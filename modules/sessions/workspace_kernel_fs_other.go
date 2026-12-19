// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"context"
	"os"
)

var kernelFSPaths []string

func staticRuntimeAndCredentialDirs() []string { return nil }

func fileKernelVirtualFS(*os.File) (string, bool, error) { return "", false, nil }

func rootKernelVirtualFS(*os.Root) (string, bool, error) { return "", false, nil }

func pathKernelVirtualFS(string) (string, bool, error) { return "", false, nil }

func pathKernelVirtualFSWithTimeout(context.Context, string) (string, bool, error) {
	return "", false, nil
}
