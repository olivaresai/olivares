// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"context"
	"io/fs"
)

type heldMount struct {
	Target   string
	Dev, Ino uint64
}

func heldDirectoryOf(fs.FileInfo) *HeldDirectory { return nil }

func heldMountsOf(LaunchSpec) ([]heldMount, error) { return nil, nil }

// prepareContainerFolders refuses: off Linux the runtime's containers run in a virtual
// machine, whose file share does not show them this host's identities (containerFolderAnswer).
func prepareContainerFolders(context.Context, []heldMount, []string) ([]string, string, func() error, func(), error) {
	return nil, "", nil, nil, errContainerFoldersNeedLinux
}

// prepareContainerFoldersIn refuses as prepareContainerFolders does: the folder check and its
// key file are Linux's alone.
func prepareContainerFoldersIn(context.Context, string, []heldMount, []string) ([]string, string, func() error, func(), error) {
	return nil, "", nil, nil, errContainerFoldersNeedLinux
}

func prepareContainerFoldersWithLauncher(context.Context, string, []heldMount, string, bool, []string) ([]string, string, func() error, func(), error) {
	return nil, "", nil, nil, errContainerFoldersNeedLinux
}

func handlesContainerFolders([]string) bool { return false }

func runContainerFolders([]string) int { return 126 }
