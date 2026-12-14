// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package editionswitch

import "errors"

func tryFileLock(string) (func(), bool, error) {
	return nil, false, errors.New("edition-switch is only supported on Unix systems")
}

func readRegularNoFollow(string, int64) ([]byte, error) {
	return nil, errors.New("edition-switch is only supported on Unix systems")
}

func readRootOwnedNoFollow(string, int64, bool) ([]byte, error) {
	return nil, errors.New("edition-switch is only supported on Unix systems")
}
