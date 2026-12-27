// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/gitguard"
)

// Every git a person's terminal runs is the guard (an internal design note (not shipped)): the engine's own
// binary, which stands for git by its name. It runs the real git only in a repository whose
// configuration runs nothing, or that the person accepted as it is now, and refuses any other
// whole. An agent in a session writes the folders a person's terminal works in; without the
// guard, a filter, an alias, a pager or a hook it planted in a repository there would run in
// the person's next git command, with the person's own logins.
//
// The guard is a copy of the engine's binary in the tools directory (gitGuardInstall), where
// a person's terminal runs installed programs in place and nothing but the engine writes. In
// the terminal's mount namespace it is bound over every real git: the one on PATH and the one
// in Git's exec path, which Git itself runs for a submodule, a hook's git or a local push. The
// real git is bound onto a placeholder beside the guard, which only the guard runs. A host
// with no mount namespace for the terminal gets the guard first on PATH only, and says so.

// gitGuardDir is the guard's directory under the tools directory.
const gitGuardDir = GitGuardDir

// GitGuardDir is the guard's directory under the tools directory. A backup does not carry it:
// the engine installs the guard again, from its own binary, before a terminal starts.
const GitGuardDir = ".git-guard"

// gitGuardFiles is the installed guard.
type gitGuardFiles struct {
	// dir is <tools>/.git-guard/<digest of the engine's binary>; bin/git is the guard and
	// real-git the placeholder the real git is bound onto.
	dir, guard, placeholder string
	// installed is the guard's file as installed (present).
	installed os.FileInfo
	// execPath is the real Git's exec path, and gits every real git a person's git could
	// run: the PATH's and the exec path's, resolved, one per file.
	execPath string
	gits     []string
}

// gitGuardTestRoot is where the package's tests keep the guard of a module composed with no
// tools directory; a server never sets it, and its terminal is refused without one.
var gitGuardTestRoot string

var gitGuardOnce struct {
	sync.Mutex
	files *gitGuardFiles
	err   error
	root  string
}

// gitGuardInstall installs the guard under the tools directory once per engine run: nil and
// no error on a host with no git. A guard installed earlier in the run that is no longer there
// as it was installed (its directory removed or replaced: a restore of the data directory, an
// operator's cleanup) is installed again, so no terminal is given a guard that is not there.
func (m *Module) gitGuardInstall() (*gitGuardFiles, error) {
	root := m.managedToolRoot
	if root == "" {
		root = gitGuardTestRoot
	}
	gitGuardOnce.Lock()
	defer gitGuardOnce.Unlock()
	if gitGuardOnce.root == root && (gitGuardOnce.err != nil || gitGuardOnce.files != nil && gitGuardOnce.files.present()) {
		return gitGuardOnce.files, gitGuardOnce.err
	}
	files, err := installGitGuard(root)
	gitGuardOnce.files, gitGuardOnce.err, gitGuardOnce.root = files, err, root
	return files, err
}

// dashedGitHelpers are Git's server/remote dashed commands whose wrappers are always
// placed beside bin/git for the PATH-only fallback and bound over even when shipped as
// separate files rather than hardlinks to git.
var dashedGitHelpers = []string{"git-upload-pack", "git-receive-pack", "git-upload-archive"}

func installGitGuard(root string) (*gitGuardFiles, error) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		return nil, nil // no git: nothing to guard
	}
	out, err := exec.Command(realGit, "--exec-path").Output() // #nosec G204 -- realGit resolved via exec.LookPath("git") with fixed --exec-path argument; no shell
	if err != nil {
		return nil, fmt.Errorf("ask git for its exec path: %w", err)
	}
	files := &gitGuardFiles{execPath: filepath.Clean(strings.TrimSpace(string(out)))}
	dirs := append(filepath.SplitList(os.Getenv("PATH")), files.execPath)
	if resolvedReal, err := filepath.EvalSymlinks(realGit); err == nil {
		dirs = append(dirs, filepath.Dir(resolvedReal))
	}
	var gitInfos []os.FileInfo
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		p, err := filepath.EvalSymlinks(filepath.Join(dir, "git"))
		if err != nil {
			continue
		}
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			gitInfos = append(gitInfos, info)
		}
	}
	sameAsGit := func(info os.FileInfo) bool {
		for _, ref := range gitInfos {
			if os.SameFile(info, ref) {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	seenDirs := map[string]bool{}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) || seenDirs[dir] {
			continue
		}
		seenDirs[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if name != "git" && !strings.HasPrefix(name, "git-") {
				continue
			}
			p, err := filepath.EvalSymlinks(filepath.Join(dir, name))
			if err != nil || seen[p] {
				continue
			}
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if name != "git" && !slices.Contains(dashedGitHelpers, name) && !sameAsGit(info) {
				continue
			}
			seen[p] = true
			files.gits = append(files.gits, p)
		}
	}
	if root == "" {
		return nil, errors.New("this server has no tools directory to keep the Git guard in")
	}
	// Read from the image this engine runs, whatever its path names by now.
	self, err := confine.SelfImage()
	if err != nil {
		return nil, err
	}
	digest, err := gitGuardDigest(self)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(root, gitGuardDir)
	files.dir = filepath.Join(base, digest[:24])
	files.guard = filepath.Join(files.dir, "bin", "git")
	files.placeholder = filepath.Join(files.dir, "real-git")
	if !gitGuardComplete(files.guard, digest) {
		if err := writeGitGuard(base, files.dir, self); err != nil {
			return nil, err
		}
	}
	if files.installed, err = os.Lstat(files.guard); err != nil {
		return nil, err
	}
	// Older engines' guards: a terminal they serve holds its bind, not the path.
	if entries, err := os.ReadDir(base); err == nil {
		for _, e := range entries {
			if p := filepath.Join(base, e.Name()); p != files.dir {
				_ = os.RemoveAll(p)
			}
		}
	}
	return files, nil
}

// writeGitGuard stages the guard and the placeholder, then renames the directory into place.
func writeGitGuard(base, dir, self string) error {
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(base, ".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := os.Chmod(stage, 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(stage, "bin"), 0o755); err != nil {
		return err
	}
	src, err := os.Open(self)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(filepath.Join(stage, "bin", "git"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	gitBin := filepath.Join(stage, "bin", "git")
	for _, name := range dashedGitHelpers {
		linkDst := filepath.Join(stage, "bin", name)
		if err := os.Link(gitBin, linkDst); err != nil {
			if err := copyExecutable(gitBin, linkDst); err != nil {
				return err
			}
		}
	}
	// The placeholder is empty and runnable: unbound, the guard does not take it for git.
	if err := os.WriteFile(filepath.Join(stage, "real-git"), nil, 0o755); err != nil {
		return err
	}
	_ = os.RemoveAll(dir)
	return os.Rename(stage, dir)
}

// present reports, without reading it again, whether the installed guard is still there: the
// same file at its path, and its empty placeholder beside it.
func (f *gitGuardFiles) present() bool {
	guard, err := os.Lstat(f.guard)
	return err == nil && os.SameFile(guard, f.installed) && gitGuardPlaceholderEmpty(f.placeholder)
}

// gitGuardPlaceholderEmpty reports whether the placeholder the real git is bound onto is an
// empty regular file: unbound, the guard does not take it for git.
func gitGuardPlaceholderEmpty(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode().IsRegular() && info.Size() == 0
}

// gitGuardComplete reports whether the guard at guard is this engine's own binary (digest),
// with its dashed helpers and its empty placeholder. A guard restored from a backup taken
// before backups left it out is used only when it is byte for byte this engine's binary;
// another engine's is replaced, and removed with every other engine's guard directory.
func gitGuardComplete(guard, digest string) bool {
	if !gitGuardPlaceholderEmpty(filepath.Join(filepath.Dir(filepath.Dir(guard)), "real-git")) {
		return false
	}
	if have, err := gitGuardDigest(guard); err != nil || have != digest {
		return false
	}
	binDir := filepath.Dir(guard)
	guardInfo, err := os.Lstat(guard)
	if err != nil || !guardInfo.Mode().IsRegular() {
		return false
	}
	for _, name := range dashedGitHelpers {
		p := filepath.Join(binDir, name)
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		if !os.SameFile(guardInfo, info) {
			if have, err := gitGuardDigest(p); err != nil || have != digest {
				return false
			}
		}
	}
	return true
}

func copyExecutable(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

func gitGuardDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// errGitGuardUnavailable refuses a terminal whose git cannot be guarded.
var errGitGuardUnavailable = &runErr{http.StatusServiceUnavailable, "the terminal was not started: this server could not prepare the guard its git runs under; an administrator finds the cause in the server log"}

// withGitGuard makes every git the terminal of spec runs the guard, in folder ws, for the
// person user of tenant ("" for none: nothing is accepted).
func (m *Module) withGitGuard(ctx context.Context, spec *LaunchSpec, ws *resolvedWorkspace, tenant model.TenantID, user string) error {
	files, err := m.gitGuardInstall()
	if err != nil {
		m.warnf("sessions: the Git guard could not be installed", "error", err.Error())
		return errGitGuardUnavailable
	}
	if files == nil {
		return nil
	}
	path := os.Getenv("PATH")
	for _, e := range spec.Env {
		if e.Name == "PATH" {
			path = e.Value
		}
	}
	setLaunchEnv(spec, "PATH", filepath.Dir(files.guard)+string(os.PathListSeparator)+path)
	env := []EnvVar{
		{Name: gitguard.EnvReal, Value: files.placeholder},
		{Name: gitguard.EnvExecPath, Value: files.execPath},
		{Name: gitguard.EnvFolder, Value: ws.rootReal},
		{Name: gitguard.EnvFolders, Value: strings.Join(m.gitGuardFolders(ctx, tenant, ws), "\n")},
	}
	if dir := m.gitTrustDir(tenant, user, true); dir != "" {
		env = append(env, EnvVar{Name: gitguard.EnvAccepted, Value: filepath.Join(dir, gitTrustFile)})
		spec.AllowRead(dir)
	}
	if ws.shared() {
		env = append(env, EnvVar{Name: gitguard.EnvHooks, Value: "none"})
	}
	for _, e := range env {
		setLaunchEnv(spec, e.Name, e.Value)
	}
	spec.AllowRead(files.dir)
	// The real git first, onto the placeholder, while its path is still the real one.
	over := []confine.BindOver{{Source: filepath.Join(files.execPath, "git"), Target: files.placeholder}}
	if resolved, err := filepath.EvalSymlinks(over[0].Source); err == nil {
		over[0].Source = resolved
	}
	for _, g := range files.gits {
		over = append(over, confine.BindOver{Source: files.guard, Target: g})
	}
	spec.ConfinementMounts.Over = append(spec.ConfinementMounts.Over, over...)
	return nil
}

// gitGuardFolders are every directory an agent may write: the tenant's registered folders,
// the personal folders', the sessions' own folders' and the worktrees' roots. git-lfs must not
// be in any of them (gitguard.Where.Folders).
func (m *Module) gitGuardFolders(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace) []string {
	var roots []string
	for _, r := range []string{ws.rootReal, m.rt.personalFilesRoot, m.rt.sessionWorkspaceRoot, m.rt.worktreeRoot} {
		if r != "" && !slices.Contains(roots, r) {
			roots = append(roots, r)
		}
	}
	if list, err := m.listWorkspaces(ctx, tenant, model.Query{Limit: 1000}); err == nil {
		for _, w := range list.Items {
			if w.RootPath != "" && !slices.Contains(roots, w.RootPath) {
				roots = append(roots, w.RootPath)
			}
		}
	}
	return roots
}
