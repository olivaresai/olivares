// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A folder's records class is a legal hold plus a retention period (retention_days).
// Both protect the bytes of the folder: an edit that destroys them (overwriting a
// file, moving or deleting an entry) is refused with 423, and creating a file is not
// an edit of that kind.

// holdSubjectFolder is the legal-hold subject kind that names a registered folder;
// its ref is the folder's workspace_ref (docs/contracts open vocabulary).
const holdSubjectFolder = "workspace"

// maxRetentionDays bounds retention_days like the retention schedules of the
// compliance module (1 to 36500).
const maxRetentionDays = 36500

// HoldGate says whether an active legal hold covers one subject. The composition
// root adapts the compliance module's CheckHold; modules never import each other.
// An error means the hold cannot be ruled out, and the edit is refused.
type HoldGate interface {
	Check(ctx context.Context, tenant model.TenantID, subjectKind, subjectRef string) (held bool, err error)
}

// WithHoldGate wires the legal-hold gate. Without it no folder is ever held.
func WithHoldGate(g HoldGate) Option {
	return func(m *Module) { m.holdGate = g }
}

// detachedStoreWriteBound bounds a store write a destruction under the disposition barrier
// makes detached from its caller: the tenant's hold placements wait for the destruction.
const detachedStoreWriteBound = 30 * time.Second

// holdWindowTestHook is nil outside tests. A destruction a legal hold can stop calls it with
// its name: at "enter", before it takes the disposition barrier, and at "destroy", once the
// holds cleared it and before anything is destroyed.
var holdWindowTestHook atomic.Pointer[func(op, point string)]

func holdWindow(op, point string) {
	if hook := holdWindowTestHook.Load(); hook != nil {
		(*hook)(op, point)
	}
}

// underLegalHolds runs destroy, which asks the legal holds and then destroys, inside the
// store's disposition barrier for tenant: placing or releasing a hold of tenant waits until
// destroy returns, and destroy runs only after every hold answered before it committed. So a
// hold answered active either came first, and destroy's own check refuses, or waited for
// destroy to finish. Without a hold gate nothing is held and destroy just runs. A store that
// offers no barrier cannot rule a hold out, and the destruction is refused (fail closed).
func (m *Module) underLegalHolds(ctx context.Context, tenant model.TenantID, op string, destroy func(context.Context) error) error {
	if m.holdGate == nil {
		return destroy(ctx)
	}
	barrier, ok := m.Data.(store.DispositionBarrier)
	if !ok {
		m.warnf("sessions: the store offers no disposition barrier; refusing a destruction a legal hold could stop (fail closed)")
		return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; nothing was changed"}, "legal_hold_unavailable"}
	}
	holdWindow(op, "enter")
	// The holds are asked inside destroy (the gate reads them in a transaction of its own,
	// which the barrier's read scope must not nest), still under the barrier's lock.
	return barrier.WithDispositionBarrier(ctx, tenant, func(store.Scope) error { return nil }, destroy)
}

// guardRecords refuses an edit that would destroy the bytes at the given absolute
// paths while the folder is under a legal hold or inside its retention period. A
// path that does not exist yet has nothing to destroy. The hold gate calls into
// another module, so the edit has not started when it is asked.
func (m *Module) guardRecords(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, targets ...string) error {
	var existing []string
	for _, abs := range targets {
		if ws.exists(abs) {
			existing = append(existing, abs)
		}
	}
	if len(existing) == 0 {
		return nil
	}
	if err := m.guardFolderRecords(ctx, tenant, ws, existing...); err != nil {
		return err
	}
	// References registered before a policy was set must not bypass it either.
	folders, err := m.recordsFolders(ctx, tenant)
	if err != nil {
		return err
	}
	for _, folder := range folders {
		if folder.ref == ws.ref {
			continue
		}
		for _, target := range existing {
			if !pathsOverlap(target, folder.rootReal) {
				continue
			}
			if pathWithin(folder.rootReal, target) {
				target = folder.rootReal
			}
			if err := m.guardFolderRecords(ctx, tenant, folder, target); err != nil {
				return err
			}
		}
	}
	return nil
}

// recordsFolders reads every registration in this tenant, including disabled
// folders: disabling a reference must not disable preservation of its bytes.
// Complete the view before consulting the hold gate (another module's store).
func (m *Module) recordsFolders(ctx context.Context, tenant model.TenantID) ([]*resolvedWorkspace, error) {
	var folders []*resolvedWorkspace
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		q := model.Query{Limit: 500}
		for {
			rows, page, err := repo.List(ctx, q)
			if err != nil {
				return err
			}
			for _, row := range rows {
				folders = append(folders, &resolvedWorkspace{ref: row.String(colWsRef), rootReal: row.String(colWsRootPath), retentionDays: row.Int(colWsRetentionDays)})
			}
			if !page.HasMore {
				return nil
			}
			if page.Cursor == "" || page.Cursor == q.Cursor {
				return fmt.Errorf("folder records registry pagination did not advance")
			}
			q.Cursor = page.Cursor
		}
	})
	return folders, err
}

// A registration may not grant a fresh reference to preserved bytes, or drop
// their policy. Retention must be explicitly removed before deregistration.
func (m *Module) guardRecordsRegistration(ctx context.Context, tenant model.TenantID, root string) error {
	folders, err := m.recordsFolders(ctx, tenant)
	if err != nil {
		return err
	}
	for _, folder := range folders {
		if !folderPathTouch(root, folder.rootReal).touches() {
			continue
		}
		if err := m.guardFolderHold(ctx, tenant, folder.ref); err != nil {
			return err
		}
		if folder.retentionDays > 0 {
			return &codedRunErr{&runErr{http.StatusLocked, "this folder has a retention period; overlapping registrations cannot be changed"}, "retention_period"}
		}
	}
	return nil
}

// The legal-hold subject kinds a session's record answers to besides its folder: the
// session, the person who launched it and the agent it ran for (the compliance module's
// subject kinds, modules/compliance/dataclass.go), plus the provider account, terminal and
// tool-files scopes used by destructive operations on those surfaces.
const (
	holdSubjectSession         = "session"
	holdSubjectUser            = "user"
	holdSubjectAgent           = "agent"
	holdSubjectProviderAccount = "provider_account"
	holdSubjectTerminal        = "terminal"
	holdSubjectToolFiles       = "tool_files"
)

// isLegalHoldErr reports whether err is a coded 423 legal_hold refusal.
func isLegalHoldErr(err error) bool {
	var ce *codedRunErr
	return errors.As(err, &ce) && ce.code == "legal_hold"
}

// isLegalHoldUnavailableErr reports whether err is a coded 503 legal_hold_unavailable refusal.
func isLegalHoldUnavailableErr(err error) bool {
	var ce *codedRunErr
	return errors.As(err, &ce) && ce.code == "legal_hold_unavailable"
}

// guardSubjectsHold asks m.holdGate about every distinct non-empty (kind, ref) pair in
// subjects. A tenant-wide hold matches any check, so callers must pass at least one
// non-empty subject. Any check error fails closed (503 legal_hold_unavailable); any active
// hold refuses with 423 legal_hold.
func (m *Module) guardSubjectsHold(ctx context.Context, tenant model.TenantID, subjects [][2]string, what, refusedMsg string) error {
	if m.holdGate == nil {
		return nil
	}
	seen := make(map[[2]string]bool, len(subjects))
	for _, s := range subjects {
		if s[0] == "" || s[1] == "" || seen[s] {
			continue
		}
		seen[s] = true
		held, err := m.holdGate.Check(ctx, tenant, s[0], s[1])
		if err != nil {
			m.warnf("sessions: legal-hold check failed; refusing destruction (fail closed)", "what", what, "subject_kind", s[0], "err", redactErr(err))
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; " + what + " is kept"}, "legal_hold_unavailable"}
		}
		if held {
			return &codedRunErr{&runErr{http.StatusLocked, refusedMsg}, "legal_hold"}
		}
	}
	return nil
}

// runHoldSubjects returns the legal-hold subjects for one run record. When includeWorkspace
// is true, its registered workspace is included alongside its session, launcher and agent.
func runHoldSubjects(rec model.Record, runRef string, includeWorkspace bool) [][2]string {
	subjects := [][2]string{
		{holdSubjectSession, rec.String(colRunClaimSID)},
		{holdSubjectSession, runRef},
		{holdSubjectUser, rec.String(colRunLauncherUserID)},
		{holdSubjectAgent, rec.String(colRunAgentRef)},
	}
	if includeWorkspace {
		subjects = append(subjects, [2]string{holdSubjectFolder, rec.String(colWorkspaceRef)})
	}
	return subjects
}

// guardRunRecordHold refuses to delete a run's record while a legal hold covers it: a hold on
// its session (the canonical session it ran as, or the run itself), on the person who
// launched it, or on the agent it ran for. The hold gate is wired in every edition; a check
// that fails refuses the deletion (fail closed). Without a gate nothing is held.
func (m *Module) guardRunRecordHold(ctx context.Context, tenant model.TenantID, runRef string) error {
	if m.holdGate == nil {
		return nil
	}
	var subjects [][2]string
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, runRef)
		if err != nil {
			return err
		}
		subjects = runHoldSubjects(rec, runRef, false)
		return nil
	}); err != nil {
		return err
	}
	return m.guardSubjectsHold(ctx, tenant, subjects, "the session record",
		"this session's records are under a legal hold; its record cannot be deleted until the hold is released")
}

// guardRunDestructionHold refuses a destructive operation on a run (release/cleanup,
// checkpoint rewind, attachment eviction) while a legal hold covers the session, its
// launcher, its agent, its registered folder, or the tenant.
func (m *Module) guardRunDestructionHold(ctx context.Context, tenant model.TenantID, runRef, what, refusedMsg string) error {
	if m.holdGate == nil {
		return nil
	}
	var subjects [][2]string
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, runRef)
		if err != nil {
			return err
		}
		subjects = runHoldSubjects(rec, runRef, true)
		return nil
	}); err != nil {
		return err
	}
	return m.guardSubjectsHold(ctx, tenant, subjects, what, refusedMsg)
}

// guardRunOrSessionHold checks legal holds for a run whose row may already be absent (for
// example, a dead engine's run directory swept on startup). When the row exists, every run
// subject is checked; when absent, the session ref itself is still checked (which also
// catches tenant-wide holds). Store read errors fail closed.
func (m *Module) guardRunOrSessionHold(ctx context.Context, tenant model.TenantID, runRef, what, refusedMsg string) error {
	if m.holdGate == nil {
		return nil
	}
	subjects := [][2]string{{holdSubjectSession, runRef}}
	if m.Data != nil {
		err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err := findRunRec(ctx, repo, runRef)
			if err != nil {
				var re *runErr
				if errors.As(err, &re) && re.status == http.StatusNotFound {
					return nil
				}
				return err
			}
			subjects = runHoldSubjects(rec, runRef, true)
			return nil
		})
		if err != nil {
			m.warnf("sessions: could not read session for legal-hold check; refusing destruction (fail closed)", "run_ref", runRef, "what", what, "err", redactErr(err))
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; " + what + " is kept"}, "legal_hold_unavailable"}
		}
	}
	return m.guardSubjectsHold(ctx, tenant, subjects, what, refusedMsg)
}

// guardFolderTreeHold refuses a folder-wide destructive capability (such as writable SFTP
// access) while a legal hold covers ws or any overlapping registered folder in tenant.
func (m *Module) guardFolderTreeHold(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace) error {
	if m.holdGate == nil || ws == nil {
		return nil
	}
	if err := m.guardFolderHold(ctx, tenant, ws.ref); err != nil {
		return err
	}
	folders, err := m.recordsFolders(ctx, tenant)
	if err != nil {
		m.warnf("sessions: could not list registered folders for legal-hold check; refusing (fail closed)", "workspace_ref", ws.ref, "err", redactErr(err))
		return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; the edit is refused"}, "legal_hold_unavailable"}
	}
	for _, folder := range folders {
		if folder.ref == ws.ref {
			continue
		}
		if pathsOverlap(ws.rootReal, folder.rootReal) {
			if err := m.guardFolderHold(ctx, tenant, folder.ref); err != nil {
				return err
			}
		}
	}
	return nil
}

// guardPathRecordsHold checks legal holds and retention periods for an existing file path
// against ws (if any) and every registered folder in tenant whose root overlaps abs.
func (m *Module) guardPathRecordsHold(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, abs string) error {
	if ws != nil {
		return m.guardRecords(ctx, tenant, ws, abs)
	}
	if m.holdGate == nil || m.Data == nil {
		return nil
	}
	folders, err := m.recordsFolders(ctx, tenant)
	if err != nil {
		m.warnf("sessions: could not list registered folders for legal-hold check; refusing (fail closed)", "err", redactErr(err))
		return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; the edit is refused"}, "legal_hold_unavailable"}
	}
	for _, folder := range folders {
		if !pathsOverlap(abs, folder.rootReal) {
			continue
		}
		target := abs
		if pathWithin(folder.rootReal, target) {
			target = folder.rootReal
		}
		if err := m.guardFolderRecords(ctx, tenant, folder, target); err != nil {
			return err
		}
	}
	return nil
}

// guardProviderAccountHold refuses emptying or masking a provider account's home while a
// legal hold covers the account, its owner, any session that ran on it, or the tenant.
func (m *Module) guardProviderAccountHold(ctx context.Context, tenant model.TenantID, ref, what, refusedMsg string) error {
	if m.holdGate == nil {
		return nil
	}
	subjects := [][2]string{{holdSubjectProviderAccount, ref}}
	if m.Data != nil {
		err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			rec, err := findProfileRec(ctx, sc, ref)
			if err != nil && !errors.Is(err, ErrProfileNotFound) {
				return err
			}
			if err == nil {
				if owner := rec.String(colPPOwnerRef); owner != "" {
					subjects = append(subjects, [2]string{holdSubjectUser, owner})
				}
			}
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			return eachRow(ctx, runs, []model.Filter{eq(colRunProfileID, ref)}, func(row model.Record) error {
				subjects = append(subjects, runHoldSubjects(row, row.String(colRunRef), true)...)
				return nil
			})
		})
		if err != nil {
			m.warnf("sessions: could not read provider account runs for legal-hold check; refusing (fail closed)", "account", ref, "err", redactErr(err))
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; " + what + " is kept"}, "legal_hold_unavailable"}
		}
	}
	return m.guardSubjectsHold(ctx, tenant, subjects, what, refusedMsg)
}

// guardSharedHomesHold refuses masking or giving up pending masks in shared provider homes
// while a legal hold covers the organization, tool-files subject, any owning shared provider
// account, its owner, or any session that ran on that account. If shared-home ownership
// cannot be resolved while m.holdGate != nil, it fails closed with 503 legal_hold_unavailable.
func (m *Module) guardSharedHomesHold(ctx context.Context, tenant model.TenantID, runLabel string, targetPaths []string, what, refusedMsg string) error {
	if m.holdGate == nil {
		return nil
	}
	if runLabel != "" {
		if err := m.guardSubjectsHold(ctx, tenant, [][2]string{{holdSubjectToolFiles, runLabel}}, what, refusedMsg); err != nil {
			return err
		}
	}
	env, err := m.localEnvironment()
	if err != nil {
		m.warnf("sessions: could not resolve local environment for shared-home legal-hold check; refusing (fail closed)", "err", redactErr(err))
		return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; " + what + " is kept"}, "legal_hold_unavailable"}
	}
	type sharedProfileHomes struct {
		ref   string
		homes []string
	}
	var shared []sharedProfileHomes
	q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env)}, Limit: accountNamePageSize}
	for {
		profiles, page, err := m.ListProfiles(launchConfig(ctx), tenant, "", q)
		if err != nil {
			m.warnf("sessions: could not list profiles for shared-home legal-hold check; refusing (fail closed)", "err", redactErr(err))
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; " + what + " is kept"}, "legal_hold_unavailable"}
		}
		for _, prof := range profiles {
			if !m.sharedSignInHome(prof) {
				continue
			}
			snap := ProviderHomeSnapshot{Driver: prof.Driver, ConfigHome: prof.ConfigHome, UserHome: prof.UserHome}
			homes := toolFilesOf(prof.Driver, LaunchSpec{Env: m.profileHomeEnv(snap)}, time.Time{}).homes
			shared = append(shared, sharedProfileHomes{ref: prof.Ref, homes: homes})
		}
		if !page.HasMore || page.Cursor == "" {
			break
		}
		q.Cursor = page.Cursor
	}
	if len(shared) == 0 {
		m.warnf("sessions: no shared provider homes resolved for legal-hold ownership check; refusing (fail closed)", "run", runLabel)
		return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; " + what + " is kept"}, "legal_hold_unavailable"}
	}
	var matched []string
	if len(targetPaths) == 0 {
		for _, sp := range shared {
			matched = append(matched, sp.ref)
		}
	} else {
		matchedSet := make(map[string]bool, len(shared))
		for _, p := range targetPaths {
			if p == "" {
				continue
			}
			ownerFound := false
			for _, sp := range shared {
				if slices.ContainsFunc(sp.homes, func(home string) bool { return p == home || liesIn(p, home) }) {
					ownerFound = true
					if !matchedSet[sp.ref] {
						matchedSet[sp.ref] = true
						matched = append(matched, sp.ref)
					}
				}
			}
			if !ownerFound {
				m.warnf("sessions: could not resolve shared provider home ownership for path; refusing (fail closed)", "run", runLabel)
				return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; " + what + " is kept"}, "legal_hold_unavailable"}
			}
		}
		if len(matched) == 0 {
			for _, sp := range shared {
				matched = append(matched, sp.ref)
			}
		}
	}
	for _, ref := range matched {
		if err := m.guardProviderAccountHold(ctx, tenant, ref, what, refusedMsg); err != nil {
			return err
		}
	}
	return nil
}

// guardPersonHomesHold refuses removing a retired person's homes and own account homes while
// a legal hold covers the person, any of their sessions, any of their own accounts (or
// sessions on them), or the tenant.
func (m *Module) guardPersonHomesHold(ctx context.Context, tenant model.TenantID, user model.ID, runRefs []string, accounts []ownAccountEnd) error {
	if m.holdGate == nil {
		return nil
	}
	subjects := [][2]string{{holdSubjectUser, user.String()}}
	for _, ref := range runRefs {
		if ref != "" {
			subjects = append(subjects, [2]string{holdSubjectSession, ref})
		}
	}
	for _, end := range accounts {
		if end.account.Ref != "" {
			subjects = append(subjects, [2]string{holdSubjectProviderAccount, end.account.Ref})
		}
	}
	if m.Data != nil {
		err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			for _, ref := range runRefs {
				if ref == "" {
					continue
				}
				rec, err := findRunRec(ctx, runs, ref)
				if err != nil {
					var re *runErr
					if errors.As(err, &re) && re.status == http.StatusNotFound {
						continue
					}
					return err
				}
				subjects = append(subjects, runHoldSubjects(rec, ref, true)...)
			}
			for _, end := range accounts {
				if end.account.Ref == "" {
					continue
				}
				if err := eachRow(ctx, runs, []model.Filter{eq(colRunProfileID, end.account.Ref)}, func(row model.Record) error {
					subjects = append(subjects, runHoldSubjects(row, row.String(colRunRef), true)...)
					return nil
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			m.warnf("sessions: could not read person runs for legal-hold check; keeping homes (fail closed)", "user", user.String(), "err", redactErr(err))
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; the person's homes are kept"}, "legal_hold_unavailable"}
		}
	}
	return m.guardSubjectsHold(ctx, tenant, subjects, "the person's homes",
		"a legal hold covers this person or one of their sessions; their homes are kept until the hold is released")
}

// terminalActorUserID extracts the user id from a terminal actor string (such as "user:<id>").
func terminalActorUserID(actor string) string {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return ""
	}
	if uid, ok := strings.CutPrefix(actor, "user:"); ok {
		return strings.TrimSpace(uid)
	}
	if id, err := model.ParseID(actor); err == nil && !id.IsZero() {
		return id.String()
	}
	return ""
}

// guardTerminalHistoryHold refuses deleting recorded terminal output while a legal hold
// covers the terminal's folder, session (or its launcher/agent), user, or tenant.
func (m *Module) guardTerminalHistoryHold(ctx context.Context, tenant model.TenantID, folderRef, sessionRef, actor string) error {
	if m.holdGate == nil {
		return nil
	}
	subjects := make([][2]string, 0, 6)
	if folderRef != "" {
		subjects = append(subjects, [2]string{holdSubjectFolder, folderRef})
	}
	if uid := terminalActorUserID(actor); uid != "" {
		subjects = append(subjects, [2]string{holdSubjectUser, uid})
	}
	if sessionRef != "" {
		subjects = append(subjects, [2]string{holdSubjectSession, sessionRef})
		if m.Data != nil {
			err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(runKind)
				if err != nil {
					return err
				}
				rec, err := findRunRec(ctx, repo, sessionRef)
				if err != nil {
					var re *runErr
					if errors.As(err, &re) && re.status == http.StatusNotFound {
						return nil
					}
					return err
				}
				subjects = append(subjects, runHoldSubjects(rec, sessionRef, true)...)
				return nil
			})
			if err != nil {
				m.warnf("sessions: could not read session for terminal-history legal-hold check; keeping history (fail closed)", "session", sessionRef, "err", redactErr(err))
				return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; the terminal history is kept"}, "legal_hold_unavailable"}
			}
		}
	}
	if len(subjects) == 0 {
		subjects = append(subjects, [2]string{holdSubjectTerminal, "history"})
	}
	return m.guardSubjectsHold(ctx, tenant, subjects, "the terminal history",
		"a legal hold covers this terminal's folder, session or person; its recorded history cannot be removed until the hold is released")
}

func (m *Module) guardFolderHold(ctx context.Context, tenant model.TenantID, ref string) error {
	if m.holdGate != nil {
		held, err := m.holdGate.Check(ctx, tenant, holdSubjectFolder, ref)
		if err != nil {
			m.warnf("sessions: legal-hold check failed; refusing the folder edit (fail closed)", "err", redactErr(err))
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; the edit is refused"}, "legal_hold_unavailable"}
		}
		if held {
			return &codedRunErr{&runErr{http.StatusLocked, "this folder is under a legal hold; its files and registration cannot be changed"}, "legal_hold"}
		}
	}
	return nil
}

func (m *Module) guardFolderRecords(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, existing ...string) error {
	if err := m.guardFolderHold(ctx, tenant, ws.ref); err != nil {
		return err
	}
	if ws.retentionDays <= 0 {
		return nil
	}
	period := time.Duration(ws.retentionDays) * 24 * time.Hour
	cutoff := m.clock.Now().Time().Add(-period)
	for _, abs := range existing {
		changed, err := ws.lastChangeAfter(abs, cutoff)
		if err != nil {
			m.warnf("sessions: retention period check failed; refusing the folder edit (fail closed)", "err", redactErr(err))
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, "retention period check failed; the edit is refused"}, "retention_period"}
		}
		if !changed.IsZero() {
			return &codedRunErr{&runErr{http.StatusLocked, fmt.Sprintf("this folder keeps its files for %d days after their last change; an entry here is kept until %s",
				ws.retentionDays, changed.Add(period).UTC().Format(time.DateOnly))}, "retention_period"}
		}
	}
	return nil
}

// lastChangeAfter returns the modification time of the first entry under abs (abs
// included, symbolic links not followed) changed after cutoff, or the zero time. A path in
// the folder this request holds is walked through that root; another registration that
// overlaps it is walked by its name, as it is only judged here.
func (ws *resolvedWorkspace) lastChangeAfter(abs string, cutoff time.Time) (time.Time, error) {
	var found time.Time
	walk := func(dir string, fn fs.WalkDirFunc) error { return filepath.WalkDir(dir, fn) }
	stat := func(p string, d fs.DirEntry) (fs.FileInfo, error) { return d.Info() }
	if name, err := ws.name(abs); err == nil {
		abs = filepath.ToSlash(name)
		walk = func(dir string, fn fs.WalkDirFunc) error { return fs.WalkDir(ws.root.FS(), dir, fn) }
		stat = func(p string, _ fs.DirEntry) (fs.FileInfo, error) { return ws.root.Lstat(filepath.FromSlash(p)) }
	}
	err := walk(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := stat(p, d)
		if err != nil {
			return err
		}
		if info.ModTime().After(cutoff) {
			found = info.ModTime()
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}
