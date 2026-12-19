// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Giving up the mask of a session, and the masks no session's run holds.
//
// A run whose mask did not complete keeps its account, with the values it was handed sealed, so
// a later mask finishes it: when the session that held a file ends (finishPendingRuns) and at
// every start. What cannot be finished at all (a value its launch could not keep, a file the mask
// cannot rewrite) stays listed, and the account with it, until an administrator gives the run up:
// what can be masked is masked once more, the rest stays listed for good (a backup names it while
// the file is there), and the account goes with the values it kept.
//
// The masks of variables forwarded by hand (MaskForwardedVariables) and of what sessions of an
// engine before this version left (maskForwardedValuesLeftBefore) are no session's: a file they
// could not finish because a session held it is kept in an account of its own (keepPendingMask),
// with the values sealed, in the runs directory under a reference of its own and the name it is
// listed under (Listed), so the end of the session that held it, or the next start, masks it
// again as a session's own.

// pendingMaskSince is the time a pending mask's account gives as its launch: every file of it is
// masked whatever its age, since the value may have been written at any time before.
var pendingMaskSince = time.Unix(0, 0).UTC()

// pendingMaskName reports a name a pending mask is listed under (no session's run).
func pendingMaskName(name string) bool {
	return name == forwardedValuesByHandRun || name == forwardedValuesLeftRun
}

// keepPendingMask keeps, for a mask of the tenant's shared homes that could not finish paths
// (listed under listed), the values it masks with sealed in an account of its own, so the end of
// the session holding a path, or the next start, masks it again and its entry leaves the list.
// With no key in effect nothing is kept: the paths stay listed, as they are. It reports whether
// the account was left.
func (m *Module) keepPendingMask(ctx context.Context, tenant model.TenantID, listed string, paths, values []string) bool {
	roots := m.runFileRoots()
	if len(paths) == 0 || len(values) == 0 || len(roots) == 0 || !pendingMaskName(listed) {
		return false
	}
	run := model.NewID().String()
	sealed, err := sealKeptValues(ctx, m.rt.MaskSealer, tenant.String(), run, values)
	if err != nil {
		m.warnf("sessions: the values of a mask that could not finish could not be kept sealed to mask its files again later; they stay listed",
			"listed_as", listed, "reason", err.Error())
		return false
	}
	account := toolFilesManifest{Tenant: tenant.String(), Run: run, Since: pendingMaskSince, Sealed: sealed, Listed: listed}
	for _, path := range paths {
		if !leftPath(path) {
			continue
		}
		if info, err := os.Lstat(path); err == nil && info.IsDir() {
			account.Roots = append(account.Roots, path)
		} else {
			account.Files = append(account.Files, path)
		}
	}
	raw, err := json.Marshal(account)
	if err == nil {
		dir := filepath.Join(roots[0], run)
		if err = os.MkdirAll(dir, 0o700); err == nil {
			err = writeFileAtomic(filepath.Join(dir, toolFilesManifestName), raw)
		}
	}
	if err != nil {
		m.warnf("sessions: the account of a mask that could not finish could not be left; its files stay listed",
			"listed_as", listed, "reason", err.Error())
		return false
	}
	return true
}

// sharedHomesOf are the homes of the tenant's profiles where another person's session can run
// (sharedSignInHome), as a launch on each gives them: the only places a pending mask may touch.
func (m *Module) sharedHomesOf(ctx context.Context, tenant model.TenantID) ([]string, error) {
	env, err := m.localEnvironment()
	if err != nil {
		return nil, err
	}
	var homes []string
	q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env)}, Limit: accountNamePageSize}
	for {
		profiles, page, err := m.ListProfiles(launchConfig(ctx), tenant, "", q)
		if err != nil {
			return nil, err
		}
		for _, prof := range profiles {
			if !m.sharedSignInHome(prof) {
				continue
			}
			snap := ProviderHomeSnapshot{Driver: prof.Driver, ConfigHome: prof.ConfigHome, UserHome: prof.UserHome}
			for _, home := range toolFilesOf(prof.Driver, LaunchSpec{Env: m.profileHomeEnv(snap)}, time.Time{}).homes {
				if !slices.Contains(homes, home) {
					homes = append(homes, home)
				}
			}
		}
		if !page.HasMore || page.Cursor == "" {
			return homes, nil
		}
		q.Cursor = page.Cursor
	}
}

// listedAs is the name an account's files are listed under: its run's, or the pending mask's.
func listedAs(left toolFilesManifest, dir string) string {
	if pendingMaskName(left.Listed) {
		return left.Listed
	}
	return filepath.Base(dir)
}

// errNoMaskToGiveUp answers a run that keeps no account and lists no file in the caller's
// organization.
var errNoMaskToGiveUp = &runErr{http.StatusNotFound, "no mask of this session's tool files is waiting: it completed, it was given up, or the session is not in your organization"}

// GiveUpReport is what giving up the mask of a run did, or with DryRun would do.
type GiveUpReport struct {
	Run    string `json:"run"`
	DryRun bool   `json:"dry_run,omitempty"`
	// Paths are the folders and files its account names: what is masked once more.
	Paths []string `json:"paths,omitempty"`
	// Listed are the files that stay listed for good (with DryRun: listed now).
	Listed []string `json:"listed,omitempty"`
	// Complete says the last mask proved every path: nothing stays listed.
	Complete bool `json:"complete"`
	// Removed says the account went, with the values it kept sealed.
	Removed bool `json:"removed"`
}

// GiveUpRunMask gives up the mask of the tool's files of run (a session's reference, or a name a
// pending mask is listed under) in tenant: it masks once more what can be masked with the values
// the run kept, keeps what it cannot listed for good, and removes the run's account with the
// values it kept sealed, so no start tries again. With dryRun it changes nothing and says what it
// would mask and what is listed now. A session that still runs is refused.
func (m *Module) GiveUpRunMask(ctx context.Context, tenant model.TenantID, run string, dryRun bool) (GiveUpReport, error) {
	report := GiveUpReport{Run: run, DryRun: dryRun}
	if !runDirName(run) && !pendingMaskName(run) {
		return report, badRequest("run: name a session's reference, " + forwardedValuesByHandRun + " or " + forwardedValuesLeftRun)
	}
	pendingMasks.Lock()
	defer pendingMasks.Unlock()
	dirs := m.accountDirsOf(tenant, run)
	listed, err := m.listedFor(ctx, tenant, run)
	if err != nil {
		return report, err
	}
	// What is listed under a session's reference is the caller's only when the session is: by
	// its account, or by its row.
	if len(dirs) == 0 && runDirName(run) && len(listed) > 0 {
		if _, err := m.loadRun(ctx, tenant, run); err != nil {
			listed = nil
		}
	}
	if len(dirs) == 0 && len(listed) == 0 {
		return report, errNoMaskToGiveUp
	}
	if runDirName(run) {
		if lr, ok := m.rt.getLive(tenant, run); ok && !endHandled(lr) {
			return report, conflictErr("the session still runs: its mask is done when it ends. Stop it first, or wait for it to end")
		}
	}
	for _, dir := range dirs {
		if left, ok, _ := readRunAccount(dir); ok {
			report.Paths = append(report.Paths, append(append(slices.Clone(left.Roots), left.Files...), left.XDG...)...)
		}
	}
	if busy := m.homesInUse(tenant, run); len(busy) > 0 {
		if pathsMeet(report.Paths, busy) || m.hasActiveListedInHomes(run, listed, busy) {
			return report, conflictErr("another session still runs in this home: its end masks these files. Stop it first, or wait for it to end")
		}
	}
	if dryRun {
		report.Listed = listed
		report.Complete = len(listed) == 0
		return report, nil
	}
	// Giving up a run's mask runs one final in-place mask pass and removes the run's
	// pending manifest directory. Ask the legal holds under the store's disposition barrier
	// before modifying any tool file or deleting the manifest.
	if err := m.underLegalHolds(ctx, tenant, "tool-files-giveup", func(ctx context.Context) error {
		if runDirName(run) {
			if herr := m.guardRunOrSessionHold(ctx, tenant, run, "the tool's files",
				"this session is under a legal hold; its tool files cannot be masked or given up until the hold is released"); herr != nil {
				return herr
			}
		} else {
			targetPaths := append(slices.Clone(report.Paths), listed...)
			if herr := m.guardSharedHomesHold(ctx, tenant, run, targetPaths, "the tool's files",
				"a legal hold covers this provider home, user or session; pending tool-file masks cannot be given up until the hold is released"); herr != nil {
				return herr
			}
		}
		holdWindow("tool-files-giveup", "destroy")
		for _, dir := range dirs {
			m.maskLeftToolFilesInBarrier(dir)
			// The account and the values it kept go; what the mask could not prove stays listed.
			if err := os.Remove(filepath.Join(dir, toolFilesManifestName)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if pendingMaskName(run) {
				_ = os.RemoveAll(dir)
			}
		}
		return nil
	}); err != nil {
		return report, err
	}
	report.Removed = len(dirs) > 0
	if report.Listed, err = m.listedFor(ctx, tenant, run); err != nil {
		return report, err
	}
	// What stays is listed for good: no later mask, of this session or another, ends it.
	if err := markGivenUp(m.engineDataDir(), run, report.Listed); err != nil {
		return report, err
	}
	report.Complete = len(report.Listed) == 0
	if m.log != nil {
		m.log.Info("sessions: the mask of a session's tool files was given up; what it could not prove stays listed",
			"run_ref", run, "listed", len(report.Listed))
	}
	return report, nil
}

// accountDirsOf are the run directories whose account is run's in tenant: the run's own, or the
// pending masks listed under run.
func (m *Module) accountDirsOf(tenant model.TenantID, run string) []string {
	var dirs []string
	for _, root := range m.runFileRoots() {
		if runDirName(run) {
			dir := filepath.Join(root, run)
			if left, ok, err := readRunAccount(dir); err == nil && ok && left.Tenant == tenant.String() && left.Listed == "" {
				dirs = append(dirs, dir)
			}
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !runDirName(e.Name()) {
				continue
			}
			dir := filepath.Join(root, e.Name())
			if left, ok, err := readRunAccount(dir); err == nil && ok && left.Tenant == tenant.String() && left.Listed == run {
				dirs = append(dirs, dir)
			}
		}
	}
	return dirs
}

// listedFor are the paths listed under run that are tenant's to see: under a pending mask's name,
// which every organization's masks share, those in tenant's shared homes alone.
func (m *Module) listedFor(ctx context.Context, tenant model.TenantID, run string) ([]string, error) {
	data := m.engineDataDir()
	if data == "" {
		return nil, nil
	}
	all, err := UnprovenToolFiles(data)
	if err != nil {
		return nil, err
	}
	var homes []string
	if pendingMaskName(run) {
		if homes, err = m.sharedHomesOf(ctx, tenant); err != nil {
			return nil, err
		}
	}
	var paths []string
	for _, u := range all {
		if u.Run != run {
			continue
		}
		if pendingMaskName(run) && !slices.ContainsFunc(homes, func(home string) bool { return u.Path == home || liesIn(u.Path, home) }) {
			continue
		}
		paths = append(paths, u.Path)
	}
	return paths, nil
}

// giveUpMaskBody is the request of POST /tool-file-masks/give-up.
type giveUpMaskBody struct {
	Run    string `json:"run"`
	DryRun bool   `json:"dry_run"`
}

// handleGiveUpRunMask gives up the mask of a run's tool files (GiveUpRunMask); it needs tenant
// administration, as the values it was handed do.
func (m *Module) handleGiveUpRunMask(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.mayUseSecretEnv(r.Context(), mc) {
		writeRunErr(w, r, forbiddenErr("giving up the mask of a session's tool files needs tenant administration"))
		return
	}
	var body giveUpMaskBody
	if !decodeJSONBody(w, r, &body) {
		return
	}
	run := strings.TrimSpace(body.Run)
	report, err := m.GiveUpRunMask(r.Context(), mc.Tenant, run, body.DryRun)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if !body.DryRun && m.Data != nil {
		auditCtx := api.DetachRequestContext(context.WithoutCancel(r.Context()))
		var targetID model.ID
		if runDirName(run) {
			if rec, lerr := m.loadRun(auditCtx, mc.Tenant, run); lerr == nil {
				if id, perr := model.ParseID(rec.String(model.ColID)); perr == nil {
					targetID = id
				}
			}
		}
		if aerr := m.Data.Mutate(auditCtx, mc.Tenant, func(sc store.Scope) error {
			ev, err := sc.Audit().Append(auditCtx, model.AuditDraft{
				Actor:      mc.Principal.Actor(),
				ActorKind:  mc.Principal.ActorKind(),
				Action:     "sessions.tool_file_mask.given_up",
				TargetKind: runKind,
				TargetID:   targetID,
				Meta: map[string]any{
					"run_ref":      run,
					"listed_count": len(report.Listed),
					"complete":     report.Complete,
					"removed":      report.Removed,
				},
			})
			if err == nil && ev.Seq == 0 {
				return errors.New("tool file mask give-up audit was not retained")
			}
			return err
		}); aerr != nil {
			m.warnf("sessions: could not record tool file mask give-up in audit ledger", "run_ref", run, "error", redactErr(aerr))
			writeRunErr(w, r, aerr)
			return
		}
	}
	writeJSON(w, http.StatusOK, report)
}

// hasActiveListedInHomes reports whether any non-given-up unproven entry of run lies in busy.
func (m *Module) hasActiveListedInHomes(run string, listed, busy []string) bool {
	if len(listed) == 0 || len(busy) == 0 {
		return false
	}
	all, err := UnprovenToolFiles(m.engineDataDir())
	if err != nil {
		return false
	}
	var active []string
	for _, u := range all {
		if u.Run == run && !u.GivenUp && slices.Contains(listed, u.Path) {
			active = append(active, u.Path)
		}
	}
	return pathsMeet(active, busy)
}

// cleanDeletedRunMask cleans up a deleted session's sealed tool-files account only when no
// unmasked files remain on disk (its own session home was retired cleanly, no other live session
// holds its paths, and none of its account or unproven paths remain on disk). When files remain on
// disk (a shared sign-in home, or a session home that could not be retired), the sealed account
// stays intact so backups (KeptRunValues), finishPendingRuns, and crash recovery still mask them,
// and unproven entries are never marked GivenUp by session deletion: only an explicit tenant-admin
// give-up-mask can give them up.
func (m *Module) cleanDeletedRunMask(ctx context.Context, tenant model.TenantID, runRef string, rec model.Record, left *SessionHomeLeft) {
	pendingMasks.Lock()
	defer pendingMasks.Unlock()
	manifest := m.runAccountPath(runRef)
	if manifest == "" {
		return
	}
	dir := filepath.Dir(manifest)
	acct, hasAcct, err := readRunAccount(dir)
	if err != nil || (hasAcct && (acct.Tenant != tenant.String() || acct.Listed != "")) {
		return
	}
	keepIntact := left != nil || !ranInSessionHome(tenant, rec)
	if !keepIntact {
		paths := append(append(slices.Clone(acct.Roots), acct.Files...), acct.XDG...)
		if pathsMeet(paths, m.homesInUse(tenant, runRef)) {
			keepIntact = true
		}
		for _, p := range paths {
			if _, serr := os.Lstat(p); !errors.Is(serr, os.ErrNotExist) {
				keepIntact = true
				break
			}
		}
	}
	if !keepIntact {
		if all, uerr := UnprovenToolFiles(m.engineDataDir()); uerr == nil {
			for _, u := range all {
				if u.Run == runRef {
					keepIntact = true
					break
				}
			}
		} else {
			keepIntact = true
		}
	}
	if keepIntact {
		// Ensure an existing sealed account carries the run's proven homes inside its AEAD
		// envelope before the run row is removed, so finishPendingRuns and crash recovery still
		// bind it safely.
		if hasAcct && acct.Sealed != "" {
			if kept, oerr := openKeptPayload(ctx, m.rt.MaskSealer, acct.Tenant, acct.Run, acct.Sealed); oerr == nil {
				if len(kept.Homes) == 0 {
					snap := storedProfileSnapshot(rec)
					for _, home := range []string{snap.ConfigHome, snap.UserHome} {
						if leftPath(home) && !slices.Contains(kept.Homes, home) {
							kept.Homes = append(kept.Homes, home)
						}
					}
					if len(kept.Homes) > 0 {
						if sealed, serr := sealKeptPayload(ctx, m.rt.MaskSealer, acct.Tenant, acct.Run, kept); serr == nil {
							acct.Sealed = sealed
							if raw, merr := json.Marshal(acct); merr == nil {
								_ = writeFileAtomic(manifest, raw)
							}
						}
					}
				}
				clear(kept.Values)
			}
		}
		return
	}
	if hasAcct {
		m.endRunAccount(manifest, runRef)
	}
}
