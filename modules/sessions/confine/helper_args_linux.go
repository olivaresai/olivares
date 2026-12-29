// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"fmt"
	"path/filepath"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// CheckHelperArgs reads the session helper's arguments (those after HelperArg) as RunHelper reads
// them, and acts on none (coreconfine.CheckHelperArgs): a probe, the mount layer and the socket
// filter, then an explicit policy or the session helper's own policy flags and the program.
func CheckHelperArgs(args []string) error {
	rest, err := coreconfine.CheckHelperArgs(args)
	if !errors.Is(err, coreconfine.ErrNotExplicitPolicy) {
		return err
	}
	_, _, _, _, _, _, _, argv, err := decodeSessionArgs(rest)
	if err == nil && !filepath.IsAbs(argv[0]) {
		err = fmt.Errorf("program %q is not an absolute path", argv[0])
	}
	return err
}
