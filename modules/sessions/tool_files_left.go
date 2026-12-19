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
	"fmt"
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
// its own files, since when, its organization, the names of the stored secrets it attached and
// of the variables of the server's environment it forwarded, never a value. The end of the
// launch removes it with the masking done. The next start, before it removes a dead engine's
// run directory, masks that run's tool files of every value the launch handed that can still
// be known: the attached secrets, opened again from the organization's store (a use, in the
// record), the repository read token and the package registry tokens whose files the directory
// holds, and the forwarded variables, as the new engine's environment holds them (a variable no
// longer there cannot be known again: the directory stays and the files are listed, as for a
// secret that cannot be opened again). A granted secret's stand-in and
// the session's own token end with the run, and a managed credential never reaches it.

// toolFilesManifestName is the account a launch leaves in its run's directory.
const toolFilesManifestName = "tool-files.json"

// maxToolFilesManifest bounds what the sweep reads of an account or of a token file.
const maxToolFilesManifest = 1 << 20

// toolFilesManifest is that account. It holds names and paths, never a value.
type toolFilesManifest struct {
	Tenant string   `json:"tenant"`
	Run    string   `json:"run"`
	Roots  []string `json:"roots,omitempty"`
	Files  []string `json:"files,omitempty"`
	// XDG are the XDG homes, masked after Roots and Files. An account an earlier engine left has
	// them among its Roots.
	XDG     []string  `json:"xdg,omitempty"`
	Since   time.Time `json:"since"`
	Secrets []string  `json:"secrets,omitempty"`
	// Forwarded names the variables of the server's environment the launch forwarded to its
	// child (tool_files_forwarded.go).
	Forwarded []string `json:"forwarded,omitempty"`
	// Sealed is every value the run's launches handed its session that the mask needs (the
	// secrets attached and the variables forwarded), sealed under the secret store's key for the
	// run (tool_files_kept.go): the next start, a backup and a later mask mask with exactly those.
	// Empty when no key was in effect, and in an account an engine before this version left.
	Sealed string `json:"sealed,omitempty"`
	// Lost says why values an earlier launch of the run kept could not be opened again when this
	// account was written: what they may be in stays listed until the run is given up.
	Lost string `json:"lost,omitempty"`
	// Listed is the name the files of a pending mask, which is no session's, are listed under
	// (tool_files_giveup.go); empty in a session's own account.
	Listed string `json:"listed,omitempty"`
}

// launchToolFiles is where the launch's tool keeps its own files (toolFilesOf), and, for a
// launch that hands its session a value an engine that starts after this one could mask, the
// account it leaves in its run's directory.
func (m *Module) launchToolFiles(tenant model.TenantID, runRef string, p CreateRunParams, spec LaunchSpec, since time.Time) toolFiles {
	tf := toolFilesOf(launchDriverKey(p), spec, since)
	if len(tf.roots) == 0 && len(tf.files) == 0 && len(tf.xdg) == 0 {
		return tf
	}
	tf.forwardedNames, tf.forwarded = forwardedValues(spec)
	roots := m.runFileRoots()
	if len(roots) == 0 {
		return tf
	}
	dir := filepath.Join(roots[0], runRef)
	path := filepath.Join(dir, toolFilesManifestName)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// What an earlier launch of this run left still to be masked joins this launch's account.
	prev, pending, prevHomes, hasPrev := m.pendingAccount(ctx, path, tenant, runRef)
	tf.kept = pending
	if len(p.SecretEnv) == 0 && p.gitReadToken == "" && len(p.registryTokens) == 0 && len(tf.forwarded) == 0 && !hasPrev {
		return tf
	}
	// The names only point: the next start checks them against the run's row, and an account that
	// names others is not trusted. The values are kept sealed, never in the clear.
	account := toolFilesManifest{Tenant: tenant.String(), Run: runRef, Roots: tf.roots, Files: tf.files, XDG: tf.xdg, Since: tf.since,
		Secrets: attachedSecretNames(p.SecretEnv), Forwarded: tf.forwardedNames}
	if hasPrev {
		account = mergeAccount(account, prev)
		tf.roots, tf.files, tf.xdg, tf.since = account.Roots, account.Files, account.XDG, account.Since
		switch {
		case prev.Lost != "":
			account.Lost = prev.Lost
		case prev.Sealed != "" && pending == nil:
			account.Lost = errKeptValuesClosed.Error()
		}
		tf.lost = account.Lost
	}
	keep := attachedValues(p.secretEnvValues)
	for _, v := range append(slices.Clone(tf.forwarded), pending...) {
		if !slices.Contains(keep, v) {
			keep = append(keep, v)
		}
	}
	if len(keep) > 0 {
		var homes []string
		if p.ProviderHome != nil {
			for _, home := range []string{p.ProviderHome.ConfigHome, p.ProviderHome.UserHome} {
				if leftPath(home) && !slices.Contains(homes, home) {
					homes = append(homes, home)
				}
			}
		}
		if len(homes) == 0 {
			for _, home := range tf.homes {
				if leftPath(home) && !slices.Contains(homes, home) {
					homes = append(homes, home)
				}
			}
		}
		for _, home := range prevHomes {
			if leftPath(home) && !slices.Contains(homes, home) {
				homes = append(homes, home)
			}
		}
		sealed, serr := sealKeptPayload(ctx, m.rt.MaskSealer, tenant.String(), runRef, keptValues{Values: keep, Homes: homes})
		if serr != nil {
			m.warnf("sessions: the values this session is handed could not be kept sealed for the mask of its tool's files; after a crash they cannot be known again, and a backup leaves the tools' files out while it runs",
				"run_ref", runRef, "reason", serr.Error())
		}
		account.Sealed = sealed
	}
	raw, err := json.Marshal(account)
	if err != nil {
		return tf
	}
	if err = os.MkdirAll(dir, 0o700); err == nil {
		err = writeFileAtomic(path, raw)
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
// again, and what may still hold a value is listed (UnprovenToolFiles).
// A failure is logged by the run, never with a value.
func (m *Module) maskLeftToolFiles(dir string) bool {
	return m.maskLeftToolFilesWithBarrier(dir, true)
}

// maskLeftToolFilesInBarrier is maskLeftToolFiles called when the caller already holds the
// tenant's disposition barrier and has already verified no legal hold covers the run.
func (m *Module) maskLeftToolFilesInBarrier(dir string) bool {
	return m.maskLeftToolFilesWithBarrier(dir, false)
}

func (m *Module) maskLeftToolFilesWithBarrier(dir string, useBarrier bool) bool {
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
	run := filepath.Base(dir)
	// only: the paths whose entries this mask answers for, for a pending mask that shares its
	// name with others; nil for a run's own, whose entries are all its.
	var only []string
	keep := func(reason string, err error) bool {
		// What an earlier attempt listed and this one proved goes; what this one could not
		// prove is listed again.
		if cerr := clearUnprovenEntries(m.engineDataDir(), run, only); cerr != nil {
			m.warnf("sessions: the listed files of a session whose mask did not finish could not be cleared before they were listed again",
				"run", run, "reason", cerr.Error())
		}
		m.warnf("sessions: the tool's files of a session whose mask did not finish could not all be masked; its account stays for a later mask, and what may still hold a value is listed",
			"run", run, "reason", reason,
			"remedy", "what a later mask cannot finish (a value that cannot be known again, a file the mask cannot rewrite) stays listed until an administrator gives the mask up: olivares session give-up-mask "+run)
		if _, lerr := noteUnprovenMasks(m.engineDataDir(), run, err, now); lerr != nil {
			m.warnf("sessions: the tool's files of a session whose mask did not finish could not be listed",
				"run", run, "reason", lerr.Error())
		}
		return false
	}
	left, homes, err := m.boundLeftAccount(ctx, dir, raw, err)
	run = listedAs(left.toolFilesManifest, dir)
	if left.Listed != "" {
		only = append(append(append(only, left.Roots...), left.Files...), left.XDG...)
	}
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
	for _, path := range left.XDG {
		if leftPath(path) {
			tf.xdg = append(tf.xdg, path)
		} else {
			unbound = append(unbound, errors.New("its account names a path that is not absolute and clean"))
		}
	}
	for _, path := range left.Roots {
		switch {
		case leftPath(path) && len(left.XDG) == 0 && xdgHomeLike(path):
			// An earlier engine's account keeps the XDG homes among the roots: masked last.
			tf.xdg = append(tf.xdg, path)
		case leftPath(path):
			tf.roots = append(tf.roots, path)
		default:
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
	var unopened []error
	if left.Lost != "" {
		unopened = append(unopened, errors.New(left.Lost))
	}
	// The very values its session was given, as its launch kept them sealed: neither the store
	// nor the server's environment is asked again, so a secret rotated or a variable changed or
	// removed since changes nothing, and nothing is masked with a value the session never had.
	var kept []string
	if left.Sealed != "" {
		opened, err := openKeptValues(ctx, m.rt.MaskSealer, left.Tenant, left.Run, left.Sealed)
		if err != nil {
			unopened = append(unopened, err)
		}
		kept = opened
	} else {
		// An account an engine before this version left, or one no key could seal.
		unopened = append(unopened, m.reopenAttached(ctx, left, &values)...)
		for _, name := range left.Forwarded {
			unopened = append(unopened, errNotKept(name))
		}
	}
	r := newSecretRedactor([]SecretEnvRef{{Env: leftValueName, Secret: leftValueName}}, values)
	needles := append(r.maskNeedles(), forwardedNeedles(kept)...)
	clear(kept)
	var maskErr error
	if useBarrier && left.Tenant != "" {
		tid := model.TenantID(left.Tenant)
		maskErr = m.underLegalHolds(ctx, tid, "tool-files-mask-left", func(ctx context.Context) error {
			var herr error
			if left.Listed == "" && left.Run != "" {
				herr = m.guardRunOrSessionHold(ctx, tid, left.Run, "the tool's files",
					"this session is under a legal hold; its tool files cannot be masked in place until the hold is released")
			} else {
				herr = m.guardSharedHomesHold(ctx, tid, run, tf.paths(), "the tool's files",
					"a legal hold covers this provider home, user or session; tool files cannot be masked in place until the hold is released")
			}
			if herr != nil {
				var held []error
				for _, path := range tf.paths() {
					held = append(held, &unprovenMask{path: path, reason: herr})
				}
				if len(held) == 0 {
					return herr
				}
				return errors.Join(held...)
			}
			holdWindow("tool-files-mask-left", "destroy")
			_, merr := maskToolFiles(ctx, tf, needles)
			return merr
		})
		if isLegalHoldErr(maskErr) || isLegalHoldUnavailableErr(maskErr) {
			if len(unprovenMasks(maskErr)) > 0 {
				return keep(maskErr.Error(), maskErr)
			}
			return keep(maskErr.Error(), &unprovenMask{path: dir, reason: maskErr})
		}
	} else {
		_, maskErr = maskToolFiles(ctx, tf, needles)
	}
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
		for _, path := range append(append(slices.Clone(tf.roots), tf.files...), tf.xdg...) {
			listed = append(listed, &unprovenMask{path: path, reason: unopened[0]})
		}
		return keep(unopened[0].Error(), errors.Join(listed...))
	case maskErr != nil:
		return keep(strings.SplitN(maskErr.Error(), "\n", 2)[0], maskErr)
	}
	// Complete and proven: what an earlier start listed for this run ends with it; for a pending
	// mask, which shares its name with others, what it names.
	if err := clearUnprovenEntries(m.engineDataDir(), run, only); err != nil {
		m.warnf("sessions: the listed files of a run a dead engine left could not be cleared after its mask completed",
			"run", run, "reason", err.Error())
	}
	return true
}

// secretChangedAt is the part of the vault port that says when a stored secret's value last
// changed (cmd/olivares providerSecretVault).
type secretChangedAt interface {
	ChangedAt(ctx context.Context, tenant model.TenantID, name string) (time.Time, error)
}

// reopenAttached opens again, for an account that kept no value (an engine before this version
// left it), the secrets its run attached, as its row recorded them, and adds each to values: only
// a secret the store proves unchanged since the launch, so its value is the one the session was
// given. Each it cannot is said, never with a value.
func (m *Module) reopenAttached(ctx context.Context, left boundAccount, values *[]EnvVar) []error {
	var unopened []error
	for _, name := range left.attached {
		if !strings.HasPrefix(name, secretEnvPrefix) || m.rt.ProviderVault == nil {
			unopened = append(unopened, errors.New("a secret it attached cannot be opened again here"))
			continue
		}
		changes, ok := m.rt.ProviderVault.(secretChangedAt)
		if !ok {
			unopened = append(unopened, fmt.Errorf("the value of %s it was given was not kept, and this store cannot say whether it was changed since", name))
			continue
		}
		at, err := changes.ChangedAt(ctx, left.tenant, name)
		switch {
		case err != nil:
			unopened = append(unopened, fmt.Errorf("the value of %s it was given was not kept, and the store could not say when it last changed", name))
			continue
		case at.After(left.Since.Add(toolFilesMargin)):
			unopened = append(unopened, fmt.Errorf("%s was changed in the store after its session was given it, and the value it was given was not kept, so it cannot be known again", name))
			continue
		}
		value, err := m.rt.ProviderVault.Open(auth.WithSecretUse(ctx, auth.SecretUse{Kind: auth.SecretUseEngine, Session: left.Run}), left.tenant, name)
		if err != nil {
			m.warnf("sessions: a secret a dead engine's run attached could not be opened again to mask the tool's files of it",
				"run_ref", left.Run, "secret", name, "reason", redactErr(err))
			unopened = append(unopened, errors.New("a secret it attached could not be opened again"))
			continue
		}
		*values = append(*values, EnvVar{Name: leftValueName, Value: string(value)})
		clear(value)
	}
	return unopened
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
	if left.Listed != "" {
		// A pending mask is no session's: what it names must lie in a home of the organization
		// where another person's session can run, the only places such a mask touches.
		if !pendingMaskName(left.Listed) || len(left.Secrets) > 0 || len(left.Forwarded) > 0 {
			return left, nil, errors.New("its account is not one this engine writes")
		}
		homes, err := m.sharedHomesOf(ctx, tenant)
		if err != nil || len(homes) == 0 {
			return left, nil, errors.New("the homes where other people's sessions run could not be read, or none is left")
		}
		left.secretsMatch = true
		return left, homes, nil
	}
	rec, err := m.loadRun(ctx, tenant, left.Run)
	if err != nil {
		// A deleted session whose tool files stayed on disk (a shared sign-in home, or a session
		// home retirement could not remove) keeps its account sealed under the secret store's key:
		// the authenticated homes inside Sealed bind it after the row is gone, and maskLeftToolFiles
		// uses only those sealed values.
		if left.Sealed != "" {
			if kept, oerr := openKeptPayload(ctx, m.rt.MaskSealer, left.Tenant, left.Run, left.Sealed); oerr == nil {
				clear(kept.Values)
				var homes []string
				for _, home := range kept.Homes {
					if leftPath(home) && !slices.Contains(homes, home) {
						homes = append(homes, home)
					}
				}
				if len(homes) > 0 {
					left.secretsMatch = true
					return left, homes, nil
				}
			}
		}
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

// xdgHomeLike reports a path that is an XDG home where a launch keeps it in HOME (.cache, .config,
// .local/share, .local/state): an account an earlier engine left names them among its roots.
func xdgHomeLike(path string) bool {
	for _, under := range []string{"/.cache", "/.config", "/.local/share", "/.local/state"} {
		if strings.HasSuffix(path, under) {
			return true
		}
	}
	return false
}
