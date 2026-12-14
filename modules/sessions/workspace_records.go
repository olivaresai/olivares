// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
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
		if !pathsOverlap(root, folder.rootReal) {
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
// subject kinds, modules/compliance/dataclass.go).
const (
	holdSubjectSession = "session"
	holdSubjectUser    = "user"
	holdSubjectAgent   = "agent"
)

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
		subjects = [][2]string{
			{holdSubjectSession, rec.String(colRunClaimSID)},
			{holdSubjectSession, runRef},
			{holdSubjectUser, rec.String(colRunLauncherUserID)},
			{holdSubjectAgent, rec.String(colRunAgentRef)},
		}
		return nil
	}); err != nil {
		return err
	}
	for _, s := range subjects {
		if s[1] == "" {
			continue
		}
		held, err := m.holdGate.Check(ctx, tenant, s[0], s[1])
		if err != nil {
			m.warnf("sessions: legal-hold check failed; refusing to delete the session record (fail closed)", "run_ref", runRef, "err", redactErr(err))
			return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; the session record is kept"}, "legal_hold_unavailable"}
		}
		if held {
			return &codedRunErr{&runErr{http.StatusLocked, "this session's records are under a legal hold; its record cannot be deleted until the hold is released"}, "legal_hold"}
		}
	}
	return nil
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
