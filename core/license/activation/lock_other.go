// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package activation

import (
	"context"
	"errors"
)

var errNoLock = errors.New("the key activation's lock is not available on this platform; the published builds are linux and darwin")

// lockActivation refuses where flock does not exist: a write without it could put an older
// refresh token over a newer one. The published builds are linux and darwin.
func lockActivation(string, bool, bool) (func(), error) { return nil, errNoLock }

func serialize(context.Context, string, func()) (func(), error) { return nil, errNoLock }

// LockFailureDiagnostic formats an actionable lock-file failure message.
func LockFailureDiagnostic(_, path string, cause error) string {
	return "cannot lock " + path + ": " + cause.Error()
}

// CheckLockFiles checks lock-file accessibility on unix hosts; no-op elsewhere.
func CheckLockFiles(string) string { return "" }
