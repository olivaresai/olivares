// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package dr

import "os"

// probeRoom reads no filesystem off Linux: the restore checks no room there (the server's supported
// systems are Linux; the CLI on other systems restores into a folder of its own).
func probeRoom(string) (RoomFilesystem, int, bool) { return RoomFilesystem{}, 0, false }

func heldBy(string, uint64) (uint64, bool) { return 0, false }

// CheckRestoreMounts reads no mount table off Linux.
func CheckRestoreMounts([]RestoreDestination) error { return nil }

// lockScratch takes no lock off Linux, and removeIfUnlocked removes nothing there.
func lockScratch(string) *os.File { return nil }

func removeIfUnlocked(string) {}
