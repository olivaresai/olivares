// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The values a launch hands its session, kept sealed in its run's own account.
//
// The mask of a tool's files needs the very values the session was given. While the launch runs
// the engine holds them; once its process has ended they are masked out and gone. An engine that
// dies before that, a backup taken while the session runs, and a mask that could not finish at
// the session's end all need them again later. Asking the server again is not the same value: a
// variable of the server's environment can be changed or removed, and a stored secret rotated, in
// between. So a launch keeps every value it hands its session that the mask needs (the secrets an
// administrator attached and the variables it forwarded) sealed under the secret store's key
// (Dependencies.MaskSealer, the store's own envelope, bound to the organization and the run) in
// its run's account (toolFilesManifest.Sealed), in the run's directory under the engine's data
// directory, which no backup carries. Nothing else holds them: never a log, an audit line, an API
// answer or an error. The account, and the sealed values with it, go when the run's mask is proven
// complete; they stay only while a file of that run is still listed as unproven
// (tool_files_unproven.go), and giving the run up (GiveUpRunMask) removes them.

// runValuesScope binds a run's kept values to its organization and the run: they open under no
// other scope, and no stored secret's scope is one of these.
func runValuesScope(tenant, run string) model.TenantID {
	return model.TenantID("\x00run-handed-values|" + tenant + "|" + run)
}

// keptValues is what an account keeps sealed: the values handed to the session and, for a run
// whose row may be deleted while files remain on disk (shared home or home left on disk), the
// proven homes of the run, authenticated under the secret store's key for the organization and run.
type keptValues struct {
	Values []string `json:"values"`
	Homes  []string `json:"homes,omitempty"`
}

// errNoMaskSealer is a launch whose values cannot be kept: no secret store key is in effect.
var errNoMaskSealer = errors.New("no secret store key is in effect to keep them sealed under")

// sealKeptValues seals values for the run under sealer. The clear copy is wiped once sealed.
func sealKeptValues(ctx context.Context, sealer auth.SecretSealer, tenant, run string, values []string) (string, error) {
	return sealKeptPayload(ctx, sealer, tenant, run, keptValues{Values: values})
}

// sealKeptPayload seals payload for the run under sealer. The clear copy is wiped once sealed.
func sealKeptPayload(ctx context.Context, sealer auth.SecretSealer, tenant, run string, payload keptValues) (string, error) {
	if sealer == nil {
		return "", errNoMaskSealer
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	defer clear(raw)
	return sealer.Seal(ctx, runValuesScope(tenant, run), raw)
}

// errKeptValuesClosed is a run's kept values that do not open under the key in effect.
var errKeptValuesClosed = errors.New("the values its launch kept sealed do not open under the secret store's key in effect")

// openKeptValues opens a run's kept values under sealer. Its errors name no value.
func openKeptValues(ctx context.Context, sealer auth.SecretSealer, tenant, run, sealed string) ([]string, error) {
	kept, err := openKeptPayload(ctx, sealer, tenant, run, sealed)
	if err != nil {
		return nil, err
	}
	return kept.Values, nil
}

// openKeptPayload opens a run's kept payload (values and authenticated homes) under sealer.
// Its errors name no value.
func openKeptPayload(ctx context.Context, sealer auth.SecretSealer, tenant, run, sealed string) (keptValues, error) {
	if sealer == nil {
		return keptValues{}, errors.New("the values its launch kept sealed need the secret store's key, and none is in effect")
	}
	raw, err := sealer.Open(ctx, runValuesScope(tenant, run), sealed)
	if err != nil {
		return keptValues{}, errKeptValuesClosed
	}
	defer clear(raw)
	var kept keptValues
	if err := json.Unmarshal(raw, &kept); err != nil {
		return keptValues{}, errors.New("the values its launch kept sealed could not be read")
	}
	return kept, nil
}

// attachedValues are the values of the secrets an administrator attached that the launch hands
// its child (a grant's value never reaches it, so it is not among them).
func attachedValues(values []EnvVar) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v.Value != "" && !slices.Contains(out, v.Value) {
			out = append(out, v.Value)
		}
	}
	return out
}

// errNotKept is a variable of the server's environment a run forwarded whose value its launch did
// not keep: the account an engine before this version left, or a launch with no secret store key
// in effect. Its value cannot be known again, and the variable's present value is never used.
func errNotKept(name string) error {
	return fmt.Errorf("the value of %s it was forwarded was not kept sealed at its launch, so it cannot be known again", name)
}

// pendingAccount reads the account an earlier launch of the run left in its directory: one whose
// mask did not complete (its session ended with a file listed, or its engine died and the next
// start could not finish it). Its kept values are opened so the new launch keeps them too and its
// end masks with them; what cannot be opened is said, and the earlier account's names and paths
// stay, so the start's sweep lists what they cannot finish.
func (m *Module) pendingAccount(ctx context.Context, path string, tenant model.TenantID, run string) (toolFilesManifest, []string, []string, bool) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return toolFilesManifest{}, nil, nil, false
	}
	defer root.Close()
	raw, err := readRootFile(root, filepath.Base(path))
	if err != nil {
		return toolFilesManifest{}, nil, nil, false
	}
	var prev toolFilesManifest
	if json.Unmarshal(raw, &prev) != nil || prev.Run != run || prev.Tenant != tenant.String() {
		return toolFilesManifest{}, nil, nil, false
	}
	if prev.Sealed == "" {
		return prev, nil, nil, true
	}
	kept, err := openKeptPayload(ctx, m.rt.MaskSealer, prev.Tenant, run, prev.Sealed)
	if err != nil {
		m.warnf("sessions: the values an earlier launch of this session kept sealed could not be opened; what they may be in stays listed",
			"run_ref", run, "reason", err.Error())
		return prev, nil, nil, true
	}
	return prev, kept.Values, kept.Homes, true
}

// mergeAccount joins the account an earlier launch of the run left (prev) into the new one: the
// paths, names and earliest time of both, so the account names everything still to be masked.
func mergeAccount(next, prev toolFilesManifest) toolFilesManifest {
	union := func(a, b []string) []string {
		out := slices.Clone(a)
		for _, s := range b {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		return out
	}
	next.Roots, next.Files, next.XDG = union(next.Roots, prev.Roots), union(next.Files, prev.Files), union(next.XDG, prev.XDG)
	next.Secrets, next.Forwarded = union(next.Secrets, prev.Secrets), union(next.Forwarded, prev.Forwarded)
	slices.Sort(next.Secrets)
	if !prev.Since.IsZero() && (next.Since.IsZero() || prev.Since.Before(next.Since)) {
		next.Since = prev.Since
	}
	return next
}

// KeptRunValues are the values every run's account in dataDir keeps sealed, opened under sealer:
// what a backup masks out of the tools' files it carries, besides every value the store holds,
// so a session's value reaches no bundle whatever became of the server's environment or the store
// since it was handed. An account whose values cannot be opened (no key in effect, or not this
// store's) answers auth.ErrNoSecretSealer: the backup then carries none of the trees those values
// could be in, as it does when the store's own values cannot be opened. The caller wipes what it
// gets.
func KeptRunValues(ctx context.Context, dataDir string, sealer auth.SecretSealer) ([][]byte, error) {
	runs := filepath.Join(dataDir, "run")
	entries, err := os.ReadDir(runs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var values [][]byte
	wipe := func() {
		for _, v := range values {
			clear(v)
		}
	}
	for _, e := range entries {
		if !e.IsDir() || !runDirName(e.Name()) {
			continue
		}
		left, ok, err := readRunAccount(filepath.Join(runs, e.Name()))
		if err != nil {
			wipe()
			return nil, fmt.Errorf("session %s: its account of the values it was handed could not be read: %w", e.Name(), err)
		}
		if !ok {
			continue
		}
		if left.Sealed == "" {
			// An account that kept no value (one an engine before this version left): what it
			// forwarded cannot be known again, by a backup or anything else, and the start's
			// sweep listed its files (UnprovenToolFiles); a backup carries them and names them.
			continue
		}
		if sealer == nil {
			wipe()
			return nil, fmt.Errorf("%w: session %s keeps the values it was handed sealed under it", auth.ErrNoSecretSealer, e.Name())
		}
		kept, err := openKeptValues(ctx, sealer, left.Tenant, left.Run, left.Sealed)
		if err != nil {
			wipe()
			return nil, fmt.Errorf("%w: session %s: %s", auth.ErrNoSecretSealer, e.Name(), err.Error())
		}
		for _, v := range kept {
			values = append(values, []byte(v))
		}
	}
	return values, nil
}

// readRunAccount reads the account in a run's directory dir. ok is false when it has none.
func readRunAccount(dir string) (toolFilesManifest, bool, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return toolFilesManifest{}, false, nil
	}
	defer root.Close()
	raw, err := readRootFile(root, toolFilesManifestName)
	if errors.Is(err, os.ErrNotExist) {
		return toolFilesManifest{}, false, nil
	}
	if err != nil {
		return toolFilesManifest{}, false, err
	}
	var left toolFilesManifest
	if err := json.Unmarshal(raw, &left); err != nil || left.Run != filepath.Base(dir) {
		return toolFilesManifest{}, false, errors.New("its account could not be read")
	}
	return left, true, nil
}

// ResealRunValues seals again under next the values every run's account in dataDir keeps sealed
// under current, for a rotation of the secret store's key (`olivares keys rotate-store`, which
// runs with no engine serving dataDir), so the next start, a backup and a later mask still open
// them. An account next already opens is left as it is, so a rotation run again finishes what an
// interrupted one began, and so is one current does not open either (its values were already
// beyond the store's key: its next start lists what they may be in). It answers how many accounts
// it sealed again and how many it could not open; its errors name no value.
func ResealRunValues(ctx context.Context, dataDir string, current, next auth.SecretSealer) (resealed, unopened int, err error) {
	runs := filepath.Join(dataDir, "run")
	entries, err := os.ReadDir(runs)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	for _, e := range entries {
		if !e.IsDir() || !runDirName(e.Name()) {
			continue
		}
		dir := filepath.Join(runs, e.Name())
		left, ok, err := readRunAccount(dir)
		if err != nil {
			return resealed, unopened, fmt.Errorf("session %s: its account of the values it was handed could not be read: %w", e.Name(), err)
		}
		if !ok || left.Sealed == "" {
			continue
		}
		if kept, err := openKeptPayload(ctx, next, left.Tenant, left.Run, left.Sealed); err == nil {
			clear(kept.Values)
			continue
		}
		kept, oerr := openKeptPayload(ctx, current, left.Tenant, left.Run, left.Sealed)
		if oerr != nil {
			unopened++
			continue
		}
		left.Sealed, err = sealKeptPayload(ctx, next, left.Tenant, left.Run, kept)
		clear(kept.Values)
		if err != nil {
			return resealed, unopened, fmt.Errorf("session %s: the values it was handed could not be sealed with the new key", e.Name())
		}
		raw, err := json.Marshal(left)
		if err != nil {
			return resealed, unopened, err
		}
		if err := writeFileAtomic(filepath.Join(dir, toolFilesManifestName), raw); err != nil {
			return resealed, unopened, fmt.Errorf("session %s: its account could not be written: %w", e.Name(), err)
		}
		resealed++
	}
	return resealed, unopened, nil
}

// pendingMasks keeps two ends of sessions from masking one run's files at once.
var pendingMasks sync.Mutex

// finishPendingRuns masks again, once a session of this engine let go of its files, the runs
// whose mask did not complete and whose account is still in their directory (a store another
// session held, a file that could not be opened) when they lie in one of homes and no session of
// this engine still runs there: with the values each kept sealed, by the sweep's own mask
// (maskLeftToolFiles). A run whose mask is now complete leaves the list, and its account goes.
func (m *Module) finishPendingRuns(homes []string, tenant model.TenantID, except string) {
	if len(homes) == 0 {
		return
	}
	pendingMasks.Lock()
	defer pendingMasks.Unlock()
	busy := m.homesInUse(tenant, except)
	for _, root := range m.runFileRoots() {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !runDirName(e.Name()) || e.Name() == except {
				continue
			}
			dir := filepath.Join(root, e.Name())
			left, ok, err := readRunAccount(dir)
			paths := append(append(slices.Clone(left.Roots), left.Files...), left.XDG...)
			if err != nil || !ok || !pathsMeet(paths, homes) {
				continue
			}
			if lr, ok := m.rt.getLive(model.TenantID(left.Tenant), left.Run); (ok && !endHandled(lr)) || pathsMeet(paths, busy) {
				continue
			}
			if m.maskLeftToolFiles(dir) {
				m.endRunAccount(filepath.Join(dir, toolFilesManifestName), left.Run)
				if left.Listed != "" {
					// A pending mask's directory holds its account alone.
					_ = os.RemoveAll(dir)
				}
				if m.log != nil {
					m.log.Info("sessions: the mask of a session's tool files that could not be completed at its end is now complete", "run_ref", left.Run)
				}
			}
		}
	}
}

// homesInUse are the homes of the sessions of this engine whose process has not ended, but for
// the run except of tenant.
func (m *Module) homesInUse(tenant model.TenantID, except string) []string {
	m.rt.mu.Lock()
	runs := make([]*liveRun, 0, len(m.rt.live))
	for _, lr := range m.rt.live {
		runs = append(runs, lr)
	}
	m.rt.mu.Unlock()
	var homes []string
	for _, lr := range runs {
		if lr.runRef == except && lr.tenant == tenant {
			continue
		}
		lr.mu.Lock()
		ended := lr.finalized
		lr.mu.Unlock()
		if !ended {
			homes = append(homes, lr.toolFiles.homes...)
		}
	}
	return homes
}

// pathsMeet reports whether a path of paths is, holds or lies in one of others.
func pathsMeet(paths, others []string) bool {
	for _, p := range paths {
		for _, o := range others {
			if p == o || liesIn(p, o) || liesIn(o, p) {
				return true
			}
		}
	}
	return false
}

// endHandled reports whether lr's end was handled whole (finalize returned).
func endHandled(lr *liveRun) bool {
	if lr.finalizedCh == nil {
		return false
	}
	select {
	case <-lr.finalizedCh:
		return true
	default:
		return false
	}
}

// runAccountPath is where run's account is, in this engine's runs directory; "" with none.
func (m *Module) runAccountPath(run string) string {
	roots := m.runFileRoots()
	if len(roots) == 0 || !runDirName(run) {
		return ""
	}
	return filepath.Join(roots[0], run, toolFilesManifestName)
}
