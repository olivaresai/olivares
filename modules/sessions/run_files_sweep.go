// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A launch writes its files under <data>/run/<run ref>: a GitHub read token (git_read), a
// package registry token (the profile's registries), the session's MCP and hook settings,
// and the Business credential broker's directories. Each goes when its run ends. An engine
// killed with signal 9 runs none of that, and its sessions end with it (the session guard),
// so when the next engine starts no run of that directory is alive and what it holds is
// only left over. sweepRunFiles removes it, before any session is restored.

// sweptRunRoots are the runs directories this process has swept, or left to another engine.
// An engine sweeps at its first start only: after a Stop and a Start in one process, runs
// of its own may still be ending.
var sweptRunRoots sync.Map

// sweepRunFiles removes the run directories a previous engine left in each runs directory
// this module writes launch files under. It first holds the children's temporary root, the
// lock every engine on this data directory holds for its life (an engine of 0.9 included),
// so a second engine on it (a --reuse-port hand-over, serving beside the previous one, which
// keeps its live sessions' files here) removes nothing.
func (m *Module) sweepRunFiles() {
	// Marked before the hold: while another engine holds the data directory this process never
	// sweeps it, even once it holds it later (its own sessions are live by then).
	var roots []string
	for _, root := range m.runFileRoots() {
		if _, done := sweptRunRoots.LoadOrStore(root, true); !done {
			roots = append(roots, root)
		}
	}
	if len(roots) == 0 {
		return
	}
	switch err := confine.HoldChildTemp(); {
	case errors.Is(err, confine.ErrChildTempHeld):
		m.warnf("sessions: another engine serves this data directory; the launch files of its sessions were left in place")
		return
	case errors.Is(err, confine.ErrNoChildTempRoot):
		return
	case err != nil:
		m.warnf("sessions: the data directory could not be held for the start-up sweep of the runs directory; nothing was removed", "err", redactErr(err))
		return
	}
	m.clearRunRoots(roots)
}

// clearRunRoots removes what the runs of engines that ended left in the runs directories roots; the
// caller holds their data directory, and no run of its own is alive in it.
func (m *Module) clearRunRoots(roots []string) {
	for _, root := range roots {
		removed, err := sweepRunRoot(root, m.maskLeftToolFiles)
		if err != nil {
			m.warnf("sessions: the start-up sweep of the runs directory did not complete; what the runs of a previous engine left there stays until a later start", "root", root, "err", redactErr(err))
		}
		if removed > 0 && m.log != nil {
			m.log.Info("sessions: removed the launch files of runs a previous engine left (their tokens included)", "root", root, "runs", removed)
		}
	}
}

// runFileRoots are the runs directories of the data directories the launch writers use. In
// an engine they are one: the composition gives every writer the same data directory.
func (m *Module) runFileRoots() []string {
	var roots []string
	for _, dir := range []string{m.rt.hookDataDir, m.rt.GitReadDataDir, m.rt.credentialDataDir} {
		if !filepath.IsAbs(dir) {
			continue
		}
		root := filepath.Join(filepath.Clean(dir), "run")
		seen := false
		for _, r := range roots {
			seen = seen || r == root
		}
		if !seen {
			roots = append(roots, root)
		}
	}
	return roots
}

// sweepRunRoot removes every directory in root whose name is a run reference; the caller holds the
// data directory. before, when set, is called with each such directory first (the masking of
// the tool's files its run left, tool_files_left.go); a directory it keeps (false) stays for a
// later start. A link, a file or another name is left in place and named in the error, and so
// is a root that is not a directory: nothing is followed out of it.
func sweepRunRoot(root string, before func(dir string) bool) (int, error) {
	info, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, fmt.Errorf("%s is not a directory; nothing was swept", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	removed := 0
	var errs []error
	for _, e := range entries {
		// ReadDir's type is the entry's own: a link is no directory here.
		if !e.IsDir() || !runDirName(e.Name()) {
			errs = append(errs, fmt.Errorf("left %s in place: it is not a run's directory", e.Name()))
			continue
		}
		if before != nil && !before(filepath.Join(root, e.Name())) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}

// runDirName reports a run reference spelled as the engine mints one (model.NewID).
func runDirName(name string) bool {
	id, err := model.ParseID(name)
	return err == nil && !id.IsZero() && id.String() == name
}
