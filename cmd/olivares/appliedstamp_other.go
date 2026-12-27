// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package main

import (
	"os"
	"os/exec"
)

// Where the engine does not run in containers no file is identified and no stamp is ever trusted:
// every hand-over verifies in full.
func fileIdentity(os.FileInfo) string { return "" }

func ownedPrivately(os.FileInfo) bool { return false }

// No release is handed over to here, so nothing guards the applied binary beyond its digest.
func slotIsPrivate(os.FileInfo) bool { return true }

func leaseSlot(*os.File) (leased, free bool) { return false, true }

func slotLeaseHolds(*os.File) bool { return true }

func openFilePath(f *os.File) string { return f.Name() }

// probeOpenFile leaves cmd on its path: no release is applied from a data volume here.
func probeOpenFile(*exec.Cmd, *os.File) {}
