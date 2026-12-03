// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix && !linux

package dataowner

import "os"

// holdEntry and holdPath hold nothing here: without a path-only open, an open of the file
// itself could have effects (a device, a FIFO) and its close would drop the POSIX locks
// this process holds on it (a SQLite store's). An entry is known by its number alone.
func holdEntry(*os.Root, string) (*os.File, error) { return nil, nil }

func holdPath(string) (*os.File, error) { return nil, nil }
