//go:build contract && linux

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package protocolcontract

import "time"

// testHangBound is how long a test waits for concurrent work that must finish before it
// reports a hang. A correct run returns at once; the bound is minutes because a loaded
// gate host can take far longer than a few seconds to schedule a healthy test, and a
// wall-clock failure there says nothing about the code.
const testHangBound = 2 * time.Minute //nolint:unused // used by cmd/olivares/internal/toolinstall/protocolcontract/process_test.go (//go:build contract && linux)
