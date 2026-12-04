// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"testing"
	"time"
)

// SetSecretKeyCheckWaitForTest shortens how long a node that may not write waits for
// the store's first check value, and how often it looks, for the rest of the test.
func SetSecretKeyCheckWaitForTest(t *testing.T, wait, poll time.Duration) {
	t.Helper()
	w, p := secretKeyCheckWait, secretKeyCheckPoll
	t.Cleanup(func() { secretKeyCheckWait, secretKeyCheckPoll = w, p })
	secretKeyCheckWait, secretKeyCheckPoll = wait, poll
}
