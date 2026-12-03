// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// What a launch leaves so that its tool's files are masked when the engine never ends it.
// The tool's own files are masked when the launch's process ends (tool_files_mask.go,
// finalize), which an engine killed with signal 9 never runs. So a launch that hands its
// session a value writes toolFilesManifestName in its run's directory (<data>/run/<run ref>),
// beside the launch files the next start removes (run_files_sweep.go): where its tool keeps
// its own files, since when, its organization and the names of the stored secrets it
// attached, never a value. The end of the launch removes it with the masking done. The next
// start, before it removes a dead engine's run directory, masks that run's tool files of every
// value the launch handed that can still be known: the attached secrets, opened again from
// the organization's store (a use, in the record), and the repository read token and the
// package registry tokens whose files the directory holds. A granted secret's stand-in and
// the session's own token end with the run, and a managed credential never reaches it.

// toolFilesManifestName is the account a launch leaves in its run's directory.
const toolFilesManifestName = "tool-files.json"

// maxToolFilesManifest bounds what the sweep reads of an account or of a token file.
const maxToolFilesManifest = 1 << 20

// toolFilesManifest is that account. It holds names and paths, never a value.
type toolFilesManifest struct {
	Tenant  string    `json:"tenant"`
	Run     string    `json:"run"`
	Roots   []string  `json:"roots,omitempty"`
	Files   []string  `json:"files,omitempty"`
	Since   time.Time `json:"since"`
	Secrets []string  `json:"secrets,omitempty"`
}

// launchToolFiles is where the launch's tool keeps its own files (toolFilesOf), and, for a
// launch that hands its session a value an engine that starts after this one could mask, the
// account it leaves in its run's directory.
func (m *Module) launchToolFiles(tenant model.TenantID, runRef string, p CreateRunParams, spec LaunchSpec, since time.Time) toolFiles {
	tf := toolFilesOf(launchDriverKey(p), spec, since)
	if len(tf.roots) == 0 && len(tf.files) == 0 {
		return tf
	}
	if len(p.SecretEnv) == 0 && p.gitReadToken == "" && len(p.registryTokens) == 0 {
		return tf
	}
	roots := m.runFileRoots()
	if len(roots) == 0 {
		return tf
	}
	// The names only point: the next start opens the ones the run's row recorded, and an account
	// that names others is not trusted.
	secrets := attachedSecretNames(p.SecretEnv)
	raw, err := json.Marshal(toolFilesManifest{Tenant: tenant.String(), Run: runRef, Roots: tf.roots, Files: tf.files, Since: tf.since, Secrets: secrets})
	if err != nil {
		return tf
	}
	dir := filepath.Join(roots[0], runRef)
	path := filepath.Join(dir, toolFilesManifestName)
	if err = os.MkdirAll(dir, 0o700); err == nil {
		err = os.WriteFile(path, raw, 0o600)
	}
	if err != nil {
		m.warnf("sessions: the account of where the tool keeps its files could not be left; an engine that dies before this session ends cannot mask them",
			"run_ref", runRef, "reason", err.Error())
		return tf
	}
	tf.manifest = path
	return tf
}

// maskLeftToolFiles masks the tool's files of the run whose directory dir a dead engine left,
// as its account names them, before the sweep removes the directory. It reports whether the
// directory may go: a directory without an account may, and so may one whose mask is complete
// and proven. A mask that cannot be proven refuses rather than ships: when the account is not
// bound to its run, a value cannot be known again, or a file's mask fails, the directory (the
// account and the token files, the only trail of those values) stays for the next start to try
// again, and what may still hold a value is listed for the backup to refuse (UnprovenToolFiles).
// A failure is logged by the run, never with a value.
func (m *Module) maskLeftToolFiles(dir string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return true
	}
	defer root.Close()
	raw, err := readRootFile(root, toolFilesManifestName)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	now := time.Now()
	keep := func(reason string, err error) bool {
		m.warnf("sessions: the tool's files of a run a dead engine left could not all be masked; its directory stays for the next start, and a backup refuses while they may hold a value",
			"run", filepath.Base(dir), "reason", reason)
		if _, lerr := noteUnprovenMasks(m.engineDataDir(), filepath.Base(dir), err, now); lerr != nil {
			m.warnf("sessions: the tool's files of a run a dead engine left could not be listed for the backup to refuse",
				"run", filepath.Base(dir), "reason", lerr.Error())
		}
		return false
	}
	left, homes, err := m.boundLeftAccount(ctx, dir, raw, err)
	if err != nil {
		// Nothing the account names can be trusted: the directory itself is what is listed.
		return keep(err.Error(), &unprovenMask{path: dir, reason: err})
	}
	var values []EnvVar
	// The tokens the launch wrote for the session, from their files in this directory.
	for _, token := range leftTokens(root) {
		values = append(values, EnvVar{Name: leftValueName, Value: token})
	}
	// Every folder is opened through the run's homes (openToolDir), which no component of a path
	// can leave; where a path lies only picks the home.
	tf := toolFiles{since: left.Since, homes: homes}
	var unbound []error
	for _, path := range left.Roots {
		if leftPath(path) {
			tf.roots = append(tf.roots, path)
		} else {
			unbound = append(unbound, errors.New("its account names a path that is not absolute and clean"))
		}
	}
	for _, path := range left.Files {
		if leftPath(path) {
			tf.files = append(tf.files, path)
		} else {
			unbound = append(unbound, errors.New("its account names a path that is not absolute and clean"))
		}
	}
	if !left.secretsMatch {
		unbound = append(unbound, errors.New("its account names other secrets than the ones its run's row recorded"))
	}
	// The secrets the run attached, as its row recorded them, opened again from the store.
	var unopened []error
	for _, name := range left.attached {
		if !strings.HasPrefix(name, secretEnvPrefix) || m.rt.ProviderVault == nil {
			unopened = append(unopened, errors.New("a secret it attached cannot be opened again here"))
			continue
		}
		value, err := m.rt.ProviderVault.Open(auth.WithSecretUse(ctx, auth.SecretUse{Kind: auth.SecretUseEngine, Session: left.Run}), left.tenant, name)
		if err != nil {
			m.warnf("sessions: a secret a dead engine's run attached could not be opened again to mask the tool's files of it",
				"run_ref", left.Run, "secret", name, "reason", redactErr(err))
			unopened = append(unopened, errors.New("a secret it attached could not be opened again"))
			continue
		}
		values = append(values, EnvVar{Name: leftValueName, Value: string(value)})
		clear(value)
	}
	r := newSecretRedactor([]SecretEnvRef{{Env: leftValueName, Secret: leftValueName}}, values)
	_, maskErr := maskToolFiles(ctx, tf, r.maskNeedles())
	// A path in none of the run's homes is the account's word alone: the directory is what is
	// listed, never a path it names.
	var listed []error
	outside := false
	for _, u := range unprovenMasks(maskErr) {
		if errors.Is(u.reason, errOutsideHomes) {
			outside = true
			continue
		}
		listed = append(listed, u)
	}
	if outside {
		unbound = append(unbound, errors.New("its account names a path outside the run's homes"))
	}
	switch {
	case len(unbound) > 0:
		// What the account named outside the run's homes was not touched; the directory is listed.
		return keep(unbound[0].Error(), errors.Join(append(listed, &unprovenMask{path: dir, reason: unbound[0]})...))
	case len(unopened) > 0:
		// A value that could not be known again may be in any of the tool's files.
		for _, path := range append(slices.Clone(tf.roots), tf.files...) {
			listed = append(listed, &unprovenMask{path: path, reason: unopened[0]})
		}
		return keep(unopened[0].Error(), errors.Join(listed...))
	case maskErr != nil:
		return keep(strings.SplitN(maskErr.Error(), "\n", 2)[0], maskErr)
	}
	// Complete and proven: what an earlier start listed for this run ends with it.
	if err := clearUnprovenRun(m.engineDataDir(), filepath.Base(dir)); err != nil {
		m.warnf("sessions: the listed files of a run a dead engine left could not be cleared after its mask completed",
			"run", filepath.Base(dir), "reason", err.Error())
	}
	return true
}

// boundLeftAccount reads the account of the run directory dir (raw, as read, or the error
// reading it) and binds it to its run: the run it names is the directory's own, that run is in
// the store under the organization it names, its homes are the ones the run's row recorded at
// the launch, before the spawn, and the secrets to open again are the ones the row recorded the
// run attached (the account's list only has to agree with them, secretsMatch).
func (m *Module) boundLeftAccount(ctx context.Context, dir string, raw []byte, readErr error) (boundAccount, []string, error) {
	var left boundAccount
	if readErr != nil {
		return left, nil, errors.New("its account could not be read")
	}
	if err := json.Unmarshal(raw, &left.toolFilesManifest); err != nil || left.Since.IsZero() {
		return left, nil, errors.New("its account could not be read")
	}
	if left.Run != filepath.Base(dir) {
		return left, nil, errors.New("its account names another run than its directory's")
	}
	tenant, err := model.ParseTenantID(left.Tenant)
	if err != nil {
		return left, nil, errors.New("its account names no organization")
	}
	left.tenant = tenant
	rec, err := m.loadRun(ctx, tenant, left.Run)
	if err != nil {
		return left, nil, errors.New("its run is not in the store under the organization its account names")
	}
	refs, err := decodeSecretEnv(rec.String(colRunSecretEnv))
	if err != nil {
		return left, nil, errors.New("the secrets its run's row recorded could not be read")
	}
	left.attached = attachedSecretNames(refs)
	named := slices.Clone(left.Secrets)
	slices.Sort(named)
	left.secretsMatch = slices.Equal(slices.Compact(named), left.attached)
	snap := storedProfileSnapshot(rec)
	var homes []string
	for _, home := range []string{snap.ConfigHome, snap.UserHome} {
		if leftPath(home) {
			homes = append(homes, home)
		}
	}
	if len(homes) == 0 {
		return left, nil, errors.New("its run recorded no home at its launch")
	}
	return left, homes, nil
}

// boundAccount is an account bound to its run: the organization it names, parsed, and the
// secrets the run's row recorded it attached.
type boundAccount struct {
	toolFilesManifest
	tenant       model.TenantID
	attached     []string
	secretsMatch bool
}

// attachedSecretNames are the stored secrets whose values a run's child held: the names of
// refs that bind no grant (a grant's value never reaches the child), sorted, once each.
func attachedSecretNames(refs []SecretEnvRef) []string {
	var names []string
	for _, ref := range refs {
		if ref.Grant == "" && ref.Secret != "" {
			names = append(names, ref.Secret)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// leftValueName names, in the redactor of a dead engine's run, the values it masks.
const leftValueName = "\x00left"

// leftPath reports a path an account may name: absolute, clean and not the file system's root.
func leftPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && path != "/"
}

// leftTokens are the tokens a launch wrote in its run's directory for the session: the
// repository read token of its git credential file (git-credential-*, «password=»), and the
// package registry tokens of its npm configuration (npmrc-*, «:_authToken=», JSON-quoted).
func leftTokens(root *os.Root) []string {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil
	}
	var tokens []string
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "git-credential-") && !strings.HasPrefix(name, "npmrc-") {
			continue
		}
		raw, err := readRootFile(root, name)
		if err != nil {
			continue
		}
		lines := bufio.NewScanner(bytes.NewReader(raw))
		for lines.Scan() {
			line := lines.Text()
			if v, ok := strings.CutPrefix(line, "password="); ok && strings.HasPrefix(name, "git-credential-") && v != "" {
				tokens = append(tokens, v)
			}
			if _, quoted, ok := strings.Cut(line, ":_authToken="); ok && strings.HasPrefix(name, "npmrc-") {
				var v string
				if json.Unmarshal([]byte(quoted), &v) == nil && v != "" {
					tokens = append(tokens, v)
				}
			}
		}
	}
	return tokens
}

// readRootFile reads a regular file of root, never following a link, at most
// maxToolFilesManifest bytes.
func readRootFile(root *os.Root, name string) ([]byte, error) {
	if info, err := root.Lstat(name); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxToolFilesManifest))
}
