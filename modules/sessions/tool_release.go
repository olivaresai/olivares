// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"io/fs"
	"os"
	"sync"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// toolReleaseCache keeps the --version line this engine's probe read from each tool
// program, by path, with the file it read it from: a file replaced at the same path (an
// update, a reinstall) is probed again.
type toolReleaseCache struct {
	mu     sync.Mutex
	byPath map[string]toolRelease
}

type toolRelease struct {
	info    fs.FileInfo
	version string
}

// launchRelease is the --version line of the program a launch of driver runs, for a tool
// whose later releases change their command line (driverfacts Facts.Later): the profile's
// own probe when it ran one, else this engine's bounded, confined version probe of that
// file, read once per file. It is "" for any other tool, and when the probe cannot tell:
// the launch then takes the tool's first forms, as every launch did before versions were
// read, and a later release refuses them with its own message.
func (m *Module) launchRelease(ctx context.Context, driver, program string, identity fs.FileInfo, probed *ProbedProgram) string {
	if facts, ok := driverfacts.Lookup(driver); !ok || len(facts.Later) == 0 {
		return ""
	}
	if probed != nil {
		return probed.Version
	}
	if program == "" || identity == nil || m.rt.probeProgram == nil {
		return ""
	}
	cache := &m.toolReleases
	cache.mu.Lock()
	known, ok := cache.byPath[program]
	cache.mu.Unlock()
	if ok && sameToolFile(known.info, identity) {
		return known.version
	}
	got, err := m.rt.probeProgram(ctx, driver, program)
	if err != nil || got.Info == nil || !sameToolFile(got.Info, identity) {
		m.warnf("sessions: the tool's version probe did not answer for the program this launch runs; it starts with the tool's first command forms",
			"driver", driver, "path", program, "error", redactErr(err))
		return ""
	}
	cache.mu.Lock()
	if cache.byPath == nil {
		cache.byPath = map[string]toolRelease{}
	}
	cache.byPath[program] = toolRelease{info: got.Info, version: got.Version}
	cache.mu.Unlock()
	return got.Version
}

// sameToolFile reports whether a and b are the same file with the same size and
// modification time, as probedIsLaunched compares them.
func sameToolFile(a, b fs.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
