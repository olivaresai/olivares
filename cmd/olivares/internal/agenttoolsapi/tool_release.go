// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"sync"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// toolReleases keeps the --version line read from each tool program, by its path, with
// the file it was read from: a file replaced at that path (an update) is read again.
type toolReleases struct {
	mu     sync.Mutex
	byPath map[string]toolRelease
}

type toolRelease struct {
	info    fs.FileInfo
	version string
}

// known is the line already read from the file info at path; ok is false when none was.
func (r *toolReleases) known(path string, info fs.FileInfo) (version string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if read, held := r.byPath[path]; held && sameFile(read.info, info) {
		return read.version, true
	}
	return "", false
}

// release is program's --version line, for a tool whose later releases change their
// command line (driverfacts Facts.Later); "" for any other tool, and when the program does
// not answer, which keeps the tool's first forms. It runs confined, in an empty home of its
// own that is removed after it, once per file.
func (m *Module) release(ctx context.Context, driver, program string) string {
	if facts, ok := driverfacts.Lookup(driver); !ok || len(facts.Later) == 0 || program == "" {
		return ""
	}
	path, err := exec.LookPath(program)
	if err != nil {
		return ""
	}
	before, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if version, ok := m.releases.known(path, before); ok {
		return version
	}
	version := m.reportedVersion(ctx, driver, path)
	if version == "" {
		return ""
	}
	if after, err := os.Stat(path); err != nil || !sameFile(before, after) {
		return version
	}
	m.releases.mu.Lock()
	if m.releases.byPath == nil {
		m.releases.byPath = map[string]toolRelease{}
	}
	m.releases.byPath[path] = toolRelease{info: before, version: version}
	m.releases.mu.Unlock()
	return version
}

// reportedVersion is the first line path prints for --version, "" when it does not answer.
// It runs confined, in an empty home of its own that is removed after it.
func (m *Module) reportedVersion(ctx context.Context, driver, path string) string {
	home, err := confine.ChildTempDir()
	if err != nil {
		return ""
	}
	defer confine.RemoveChildTemp(home)
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd, done, err := m.confined(ctx, driver, path, home, []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}, "--version")
	if err != nil {
		return ""
	}
	defer done()
	cmd.Dir = home
	out := &boundedStatusOutput{remaining: maxSignInOutput, truncate: true}
	cmd.Stdout, cmd.Stderr = out, &boundedStatusOutput{remaining: maxSignInOutput, truncate: true}
	if cmd.Run() != nil {
		return ""
	}
	return firstLine(ansiEscape.ReplaceAllString(out.buf.String(), ""))
}

// rememberRelease keeps version, read from program's --version by another read (the
// providers probe), so release does not run it again for the same file.
func (m *Module) rememberRelease(driver, program, version string) {
	if facts, ok := driverfacts.Lookup(driver); !ok || len(facts.Later) == 0 || program == "" {
		return
	}
	path, err := exec.LookPath(program)
	if err != nil {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	m.releases.mu.Lock()
	defer m.releases.mu.Unlock()
	if m.releases.byPath == nil {
		m.releases.byPath = map[string]toolRelease{}
	}
	m.releases.byPath[path] = toolRelease{info: info, version: version}
}

// facts are driver's facts as the release of program runs them (driverfacts ForRelease):
// the login, status and login-method forms of that release.
func (m *Module) facts(ctx context.Context, driver, program string) driverfacts.Facts {
	facts, _ := driverfacts.Lookup(driver)
	return facts.ForRelease(m.release(ctx, driver, program))
}

// sameFile reports whether a and b are the same file with the same size and modification
// time.
func sameFile(a, b fs.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
