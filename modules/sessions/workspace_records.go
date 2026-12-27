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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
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

// ScopedHoldGate is a HoldGate that answers for many subjects of one kind in one read. An
// act asks about every registered folder of the organization (keptFolders); without it each
// one is a read of its own.
type ScopedHoldGate interface {
	CheckInScope(ctx context.Context, sc store.Scope, subjectKind string, subjectRefs []string) (held []bool, err error)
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
// holds cleared it and before anything is destroyed. The detachment of a held file's other hard
// links calls it at "copied", before the copy takes the file's name.
var holdWindowTestHook atomic.Pointer[func(op, point string)]

func holdWindow(op, point string) {
	if hook := holdWindowTestHook.Load(); hook != nil {
		(*hook)(op, point)
	}
}

// underLegalHolds runs destroy, which asks the legal holds and the retention periods and then
// destroys, as an act of the store's disposition barrier for tenant: placing or changing a
// hold or a retention period waits until destroy returns, and destroy runs only after every
// change answered before it committed. So a hold answered active either came first, and
// destroy's own check refuses, or waited for destroy to finish. Acts do not wait for each
// other. A store that offers no barrier cannot rule a hold out, and with a hold gate the
// destruction is refused (fail closed).
func (m *Module) underLegalHolds(ctx context.Context, tenant model.TenantID, op string, destroy func(context.Context) error) error {
	barrier, ok := m.Data.(store.DispositionBarrier)
	if m.holdGate == nil && (!ok || tenant.IsZero()) {
		return destroy(ctx)
	}
	if !ok {
		m.warnf("sessions: the store offers no disposition barrier; refusing a destruction a legal hold could stop (fail closed)")
		return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; nothing was changed"}, "legal_hold_unavailable"}
	}
	holdWindow(op, "enter")
	// The holds are asked inside destroy (the gate reads them in a transaction of its own,
	// which the barrier's read scope must not nest), still under the barrier's lock.
	return barrier.WithDispositionBarrier(ctx, tenant, func(store.Scope) error { return nil }, destroy)
}

// onEntries runs act, which removes, renames or replaces entries (namedEntry), once nothing
// the organization keeps stands there. It holds the disposition barrier, then the path lock
// of each entry, so two acts of one path take turns; first asks what else could refuse the
// request there (nil for nothing). own is the folder the request holds, nil for none.
func (m *Module) onEntries(ctx context.Context, tenant model.TenantID, op string, own *resolvedWorkspace, first func(context.Context) error, entries []*namedEntry, act func(context.Context) error) error {
	return m.underLegalHolds(ctx, tenant, op, func(ctx context.Context) error {
		if first != nil {
			if err := first(ctx); err != nil {
				return err
			}
		}
		defer m.rawWrites.lockEntries(entries)()
		if err := m.guardEntries(ctx, tenant, own, entries...); err != nil {
			return err
		}
		holdWindow(op, "destroy")
		return act(ctx)
	})
}

// whileTaken runs act, and again when somebody took a name that was free (nameTaken) once
// what stands there now was judged like the rest.
func (m *Module) whileTaken(ctx context.Context, tenant model.TenantID, own *resolvedWorkspace, entries []*namedEntry, act func() error) error {
	for range 3 {
		err := act()
		if !nameTaken(err) {
			return err
		}
		if err := m.guardEntries(ctx, tenant, own, entries...); err != nil {
			return err
		}
	}
	return errEntryChanged
}

func legalHoldUnavailableErr() error {
	return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; the edit is refused"}, "legal_hold_unavailable"}
}

func legalHoldFolderRefusedErr() error {
	return &codedRunErr{&runErr{http.StatusLocked, "this folder is under a legal hold; its files and registration cannot be changed"}, "legal_hold"}
}

func retentionPeriodErr(msg string) error {
	return &codedRunErr{&runErr{http.StatusLocked, msg}, "retention_period"}
}

// isRetentionErr reports whether err is a coded 423 retention_period refusal.
func isRetentionErr(err error) bool {
	var ce *codedRunErr
	return errors.As(err, &ce) && ce.code == "retention_period"
}

// recordsRule is what the organization keeps at a place of a folder: everything, under a
// legal hold, or what changed after cutoff, under a retention period of days. The zero rule
// is that of a place nobody judged, and keeps everything.
type recordsRule struct {
	judged bool
	held   bool
	days   int64
	cutoff time.Time
}

func (r recordsRule) keeps() bool { return !r.judged || r.held || r.days > 0 }

// with is r and o together: a hold, and the longer of the two periods.
func (r recordsRule) with(o recordsRule) recordsRule {
	if !o.judged {
		return r
	}
	r.held = r.held || o.held
	if o.days > r.days {
		r.days, r.cutoff = o.days, o.cutoff
	}
	return r
}

// refuses is why something last changed at mtime is kept, or nil.
func (r recordsRule) refuses(mtime time.Time) error {
	switch {
	case !r.judged:
		return legalHoldUnavailableErr()
	case r.held:
		return legalHoldFolderRefusedErr()
	case r.days > 0 && mtime.After(r.cutoff):
		return retentionPeriodErr(fmt.Sprintf("this folder keeps its files for %d days after their last change; an entry here is kept until %s",
			r.days, mtime.Add(time.Duration(r.days)*24*time.Hour).UTC().Format(time.DateOnly)))
	}
	return nil
}

// fsPlace is a directory as its file system has it: the file system and the path in it.
type fsPlace struct{ dev, path string }

// dirPlace says where a directory is, whatever name or mount led to it: the identity of the
// directory and of each one above it, so another spelling of a name or a mount of a kept
// folder leads to the same answer, and its place in its own file system (Linux), so a mount
// of a part of a kept folder does too.
type dirPlace struct {
	at    string
	above []fileID // the directory first
	fs    fsPlace
}

// placeOf is the place of dir, which was opened at the path abs. Where the kernel tells the
// path of an open directory (Linux) it is that one, so a directory renamed since is judged
// where it is now; elsewhere dir must still be the one at abs.
func placeOf(dir *os.File, abs string, mounts mountTable) (p dirPlace, err error) {
	p.at = abs
	if fileScopeSupported {
		p.at, err = openedPath(dir)
	} else {
		err = dirIs(dir, abs)
	}
	if err != nil {
		return dirPlace{}, err
	}
	up := "."
	for range strings.Count(strings.TrimSuffix(p.at, "/"), "/") + 1 {
		var st unix.Stat_t
		if err := unix.Fstatat(int(dir.Fd()), up, &st, 0); err != nil {
			return dirPlace{}, err
		}
		p.above = append(p.above, statID(&st))
		up = filepath.Join(up, "..")
	}
	if fileScopeSupported {
		if now, err := openedPath(dir); err != nil || now != p.at {
			return dirPlace{}, errRootChanged // renamed while its place was read
		}
	}
	p.fs, err = mounts.place(dir, p.at)
	return p, err
}

// inside reports whether p is the directory o or lies below it.
func (p dirPlace) inside(o dirPlace) bool {
	return slices.Contains(p.above, o.above[0]) || p.fs.dev != "" && p.fs.dev == o.fs.dev && within(o.fs.path, p.fs.path)
}

// child is the place of the directory id, named base in p.
func (p dirPlace) child(base string, id fileID) dirPlace {
	return dirPlace{at: filepath.Join(p.at, base), above: append([]fileID{id}, p.above...), fs: fsPlace{p.fs.dev, filepath.Join(p.fs.path, base)}}
}

// keptFolder is a registered folder the organization keeps files in, open where it is now.
type keptFolder struct {
	ref, root string
	rule      recordsRule
	open      *os.File // nil when it cannot be opened at its registered path
	place     dirPlace
}

// missing is the refusal of a change near a kept folder that cannot be opened: its directory
// may have another name there now. It says what to do.
func (k *keptFolder) missing() error {
	return &codedRunErr{&runErr{http.StatusServiceUnavailable, fmt.Sprintf(
		"legal-hold check unavailable; the edit is refused because protected folder %s cannot be opened at its registered path (restore or remount the folder, or release its hold and set retention_days to 0 before deregistering)", k.ref),
	}, "legal_hold_unavailable"}
}

// keptFolders are the folders of one organization under a legal hold or a retention period.
type keptFolders struct {
	list   []keptFolder
	byDir  map[fileID]recordsRule
	mounts mountTable
}

func (k *keptFolders) close() {
	for _, f := range k.list {
		if f.open != nil {
			_ = f.open.Close()
		}
	}
}

// below reports whether the kept folder f, or a mount of a part of it, lies below p.
func (k *keptFolders) below(p dirPlace, f *keptFolder) bool {
	return f.place.inside(p) || k.mounts.showsBelow(p.at, f.place.fs)
}

// overlapping is the first kept folder that is p, lies in it or holds it, whatever led to
// either, or nil. One that cannot be opened is told by its registered path.
func (k *keptFolders) overlapping(p dirPlace) *keptFolder {
	for i := range k.list {
		f := &k.list[i]
		if f.open == nil && folderPathTouch(p.at, f.root).touches() || f.open != nil && (p.inside(f.place) || k.below(p, f)) {
			return f
		}
	}
	return nil
}

// place opens folder and says where it is.
func (k *keptFolders) place(folder *resolvedWorkspace) (dirPlace, error) {
	dir, at, err := openRegistered(folder)
	if err != nil {
		return dirPlace{}, err
	}
	defer dir.Close()
	return placeOf(dir, at, k.mounts)
}

// touching is overlapping for a folder told by its path, or by the handle a request holds. A
// path that names nothing is judged by its name alone: it holds nothing to change.
func (k *keptFolders) touching(folder *resolvedWorkspace) (*keptFolder, error) {
	if len(k.list) == 0 {
		return nil, nil
	}
	for i := range k.list {
		if folderPathTouch(folder.rootReal, k.list[i].root).touches() {
			return &k.list[i], nil
		}
	}
	at, err := k.place(folder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return k.overlapping(at), nil
}

// add opens folder, whose registration f names, and keeps it under f's rule. One that cannot
// be opened is kept too, told by its registered path (overlapping), and the reason returned.
func (k *keptFolders) add(f keptFolder, folder *resolvedWorkspace) error {
	dir, at, err := openRegistered(folder)
	if err == nil {
		if f.place, err = placeOf(dir, at, k.mounts); err != nil {
			_ = dir.Close()
		} else {
			f.open = dir
			id := f.place.above[0]
			k.byDir[id] = f.rule.with(k.byDir[id])
		}
	}
	k.list = append(k.list, f)
	return err
}

// keptFolders reads which registered folders of tenant are kept, disabled ones included:
// disabling a reference must not disable the preservation of its bytes. It opens each, so
// what follows is decided by the directories themselves. Under the disposition barrier no
// hold or period is added until the act is over. own is a folder the request holds already:
// it is judged by that handle.
func (m *Module) keptFolders(ctx context.Context, tenant model.TenantID, own *resolvedWorkspace) (*keptFolders, error) {
	return m.readKeptFolders(ctx, tenant, own, false)
}

// foldersUnderHold is keptFolders for the legal holds alone (folderUnderHold).
func (m *Module) foldersUnderHold(ctx context.Context, tenant model.TenantID, own *resolvedWorkspace) (*keptFolders, error) {
	return m.readKeptFolders(ctx, tenant, own, true)
}

func (m *Module) readKeptFolders(ctx context.Context, tenant model.TenantID, own *resolvedWorkspace, holdsOnly bool) (*keptFolders, error) {
	// The holds and the folder registry are the organization's. The store of a person confined
	// to a department refuses the first and hides the folders of the others, which may hold or
	// lie in the folder of this request, so both are read with the engine's authority.
	ctx = api.EngineAuthority(ctx)
	folders, err := m.recordsFolders(ctx, tenant)
	if own != nil && !slices.ContainsFunc(folders, func(f *resolvedWorkspace) bool { return f.ref == own.ref }) {
		folders = append(folders, own)
	}
	var held []bool
	if err == nil {
		held, err = m.heldFolders(ctx, tenant, folders)
	}
	kept := &keptFolders{byDir: map[fileID]recordsRule{}}
	now := m.clock.Now().Time()
	for i, folder := range folders {
		if err != nil {
			break
		}
		f := keptFolder{ref: folder.ref, root: folder.rootReal, rule: recordsRule{judged: true, held: held[i]}}
		if folder.retentionDays > 0 && !holdsOnly {
			f.rule.days, f.rule.cutoff = folder.retentionDays, now.Add(-time.Duration(folder.retentionDays)*24*time.Hour)
		}
		if !f.rule.keeps() {
			continue
		}
		if len(kept.list) == 0 {
			kept.mounts, err = readMounts()
		}
		if own != nil && own.root != nil && own.ref == folder.ref {
			folder = own
		}
		// The sweep of the holds asks every ten seconds (startLegalHoldSweep).
		if derr := kept.add(f, folder); derr != nil && (!holdsOnly || m.useRefused.take("held/"+tenant.String()+"/"+f.ref, m.now())) {
			m.warnf("sessions: a folder under a legal hold or a retention period cannot be opened; restore or remount it at its registered path, or release its hold and set retention_days to 0",
				"workspace_ref", f.ref, "err", redactErr(derr))
		}
	}
	if err != nil {
		kept.close()
		m.warnf("sessions: could not read the folders' legal holds and retention periods; refusing (fail closed)", "err", redactErr(err))
		return nil, legalHoldUnavailableErr()
	}
	return kept, nil
}

// openRegistered opens the directory a folder's registered path leads to now, or the one the
// request holds, and returns its path with every link resolved: a name above it may have
// become a link since the folder was registered.
func openRegistered(folder *resolvedWorkspace) (dir *os.File, at string, err error) {
	if folder.root != nil {
		dir, err = folder.root.Open(".")
		return dir, folder.rootReal, err
	}
	at, info, err := resolveRoot(folder.rootReal)
	if err != nil {
		return nil, "", err
	}
	if !info.IsDir() { // the open of a pipe would wait for its writer
		return nil, "", &fs.PathError{Op: "open", Path: at, Err: unix.ENOTDIR}
	}
	root, err := openRoot(at)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	dir, err = root.Open(".")
	return dir, at, err
}

// heldFolders asks the hold gate about each folder, in one read when the gate can.
func (m *Module) heldFolders(ctx context.Context, tenant model.TenantID, folders []*resolvedWorkspace) ([]bool, error) {
	refs := make([]string, len(folders))
	for i, folder := range folders {
		refs[i] = folder.ref
	}
	return m.heldSubjects(ctx, tenant, holdSubjectFolder, refs)
}

// heldSubjects asks the hold gate about each of refs, subjects of one kind, in one read when
// the gate can.
func (m *Module) heldSubjects(ctx context.Context, tenant model.TenantID, kind string, refs []string) (held []bool, err error) {
	held = make([]bool, len(refs))
	if m.holdGate == nil || len(refs) == 0 {
		return held, nil
	}
	if gate, ok := m.holdGate.(ScopedHoldGate); ok && m.Data != nil {
		err = m.Data.View(ctx, tenant, func(sc store.Scope) (err error) {
			held, err = gate.CheckInScope(ctx, sc, kind, refs)
			return err
		})
		if err == nil && len(held) != len(refs) {
			err = errors.New("the legal-hold gate did not answer for every subject")
		}
		return held, err
	}
	for i, ref := range refs {
		if held[i], err = m.holdGate.Check(ctx, tenant, kind, ref); err != nil {
			return nil, err
		}
	}
	return held, nil
}

// guardEntries is the one check before a file of a folder is removed, renamed or replaced.
// It looks at what stands at each entry's name and decides, on the open directories, whether
// a legal hold or a retention period keeps it or something below it, and refuses what is
// kept. While a kept folder cannot be opened, nothing that stands in a folder which overlaps
// its registered path is changed. A free name holds nothing to keep and passes; the entry's
// rule then has it taken only while it is free.
func (m *Module) guardEntries(ctx context.Context, tenant model.TenantID, own *resolvedWorkspace, entries ...*namedEntry) error {
	kept, err := m.keptFolders(ctx, tenant, own)
	if err != nil {
		return err
	}
	defer kept.close()
	var missing error
	for _, e := range entries {
		if err := e.look(); err != nil {
			return mapFSErr(err)
		}
		if e.dir == nil {
			continue // no directory, so nothing in it; one made since is not judged
		}
		e.rule, e.kept, e.keptBelow = recordsRule{judged: true}, kept.byDir, false
		if len(kept.list) == 0 {
			continue
		}
		in, err := placeOf(e.dir, e.dirAbs, kept.mounts)
		if err != nil {
			return mapFSErr(errFileNotExist) // the directory is gone, or no longer where it was opened
		}
		if err := m.guardEntry(kept, own, in, e); isLegalHoldUnavailableErr(err) {
			missing = err // another entry of the request may be known to be kept
		} else if err != nil {
			return err
		}
	}
	return missing
}

func (m *Module) guardEntry(kept *keptFolders, own *resolvedWorkspace, in dirPlace, e *namedEntry) error {
	for i := range kept.list {
		f := &kept.list[i]
		at := folderPathTouch(e.abs, f.root).touches()
		switch {
		case f.open == nil && !at && (own == nil || !folderPathTouch(own.rootReal, f.root).touches()):
			// Neither the entry nor the request's folder has anything to do with it.
		case f.open == nil && !e.exists:
			e.rule = recordsRule{} // it cannot be told what keeps this place
			return nil
		case f.open == nil && f.rule.held && at:
			return legalHoldFolderRefusedErr()
		case f.open == nil:
			return f.missing()
		case in.inside(f.place), within(f.root, e.abs), kept.mounts.shows(filepath.Join(in.at, e.base), f.place.fs),
			e.isDir() && in.child(e.base, statID(&e.st)).inside(f.place):
			e.rule = e.rule.with(f.rule)
		case e.isDir() && kept.below(in.child(e.base, statID(&e.st)), f):
			e.keptBelow = true
			if err := m.keptErr(keptIn(f.open, ".", f.rule, kept.byDir)); err != nil {
				return err
			}
		}
	}
	if !e.exists {
		return nil
	}
	return m.keptErr(e.refuses(e.base))
}

// keptErr is err as the answer of a retention check: its refusal, or 503 when the check
// itself failed. A thing that went meanwhile is the act's to find.
func (m *Module) keptErr(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err == nil, errors.As(err, new(*codedRunErr)):
		return err
	}
	m.warnf("sessions: retention period check failed; refusing the folder edit (fail closed)", "err", redactErr(err))
	return &codedRunErr{&runErr{http.StatusServiceUnavailable, "retention period check failed; the edit is refused"}, "retention_period"}
}

// recordsFolders reads every registration in this tenant, disabled folders included, with the
// engine's authority (api.EngineAuthority): which of them overlap a path decides whether its
// bytes are kept, whichever department the person asking is placed in, and no row of it is
// returned to them.
func (m *Module) recordsFolders(ctx context.Context, tenant model.TenantID) ([]*resolvedWorkspace, error) {
	if m.Data == nil {
		return nil, nil
	}
	var folders []*resolvedWorkspace
	err := m.Data.View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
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

// guardFolderOverlap refuses a request for the whole folder at root while a kept folder of
// tenant is it, lies in it or holds it: 423 with the hold's answer or, under a retention
// period, retained's.
func (m *Module) guardFolderOverlap(ctx context.Context, tenant model.TenantID, own *resolvedWorkspace, folder *resolvedWorkspace, retained func(days int64) error) error {
	kept, err := m.keptFolders(ctx, tenant, own)
	if err != nil {
		return err
	}
	defer kept.close()
	if len(kept.list) == 0 {
		return nil
	}
	at, err := kept.place(folder)
	if err != nil {
		return mapFSErr(err)
	}
	f := kept.overlapping(at)
	switch {
	case f == nil:
		return nil
	case f.rule.held:
		return legalHoldFolderRefusedErr()
	}
	return retained(f.rule.days)
}

func retainedRegistrationErr(int64) error {
	return retentionPeriodErr("this folder has a retention period; overlapping registrations cannot be changed")
}

// A registration may not grant a fresh reference to preserved bytes, or drop
// their policy. Retention must be explicitly removed before deregistration.
func (m *Module) guardRecordsRegistration(ctx context.Context, tenant model.TenantID, root string) error {
	return m.guardFolderOverlap(ctx, tenant, nil, &resolvedWorkspace{rootReal: root}, retainedRegistrationErr)
}

// guardRecordsDeregistration is guardRecordsRegistration for the removal of ref's own
// registration. A folder that is itself kept is never deregistered. One that is not, and
// whose directory cannot be opened any more, is judged by its registered path alone, so an
// operator can always remove a dead registration that no kept folder touches.
func (m *Module) guardRecordsDeregistration(ctx context.Context, tenant model.TenantID, ref, root string) error {
	folder := &resolvedWorkspace{ref: ref, rootReal: root}
	dir, _, err := openRegistered(folder)
	if err == nil {
		_ = dir.Close()
		return m.guardFolderOverlap(ctx, tenant, nil, folder, retainedRegistrationErr)
	}
	kept, err := m.keptFolders(ctx, tenant, nil)
	if err != nil {
		return err
	}
	defer kept.close()
	for _, f := range kept.list {
		switch {
		case f.ref != ref && !folderPathTouch(root, f.root).touches():
		case f.rule.held:
			return legalHoldFolderRefusedErr()
		default:
			return retainedRegistrationErr(0)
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

// The holds are the organization's, and so are the rows that say what a hold can name. The store
// of a person confined to a department refuses the first and hides the second where they belong
// to another department, so the guards below read both with the engine's authority and answer
// only their decision. The two that start from the caller's own session (guardRunRecordHold,
// guardRunDestructionHold) read that one row with the caller's rights: a session the caller may
// not see stays unknown to them, and its row names all its subjects.

// guardSubjectsHold asks m.holdGate about every distinct non-empty (kind, ref) pair in
// subjects. A tenant-wide hold matches any check, so callers must pass at least one
// non-empty subject. Any check error fails closed (503 legal_hold_unavailable); any active
// hold refuses with 423 legal_hold.
func (m *Module) guardSubjectsHold(ctx context.Context, tenant model.TenantID, subjects [][2]string, what, refusedMsg string) error {
	if m.holdGate == nil {
		return nil
	}
	ctx = api.EngineAuthority(ctx)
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
	ctx = api.EngineAuthority(ctx)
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

// guardFolderTreeHold refuses writable SFTP access to ws, which can change any file of it,
// while a legal hold or a retention period covers the folder or one that overlaps it.
func (m *Module) guardFolderTreeHold(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace) error {
	return m.guardFolderOverlap(ctx, tenant, ws, ws, func(days int64) error {
		return retentionPeriodErr(fmt.Sprintf("this folder keeps its files for %d days after their last change; writable SFTP access is refused while retention is active", days))
	})
}

// folderHoldUnreadErr is the refusal of a start in a folder, or of what else would have used
// it, while the legal holds on it cannot be read. No file was being edited.
func folderHoldUnreadErr() error {
	return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; nothing was opened in this folder"}, "legal_hold_unavailable"}
}

// folderUnderHold reports whether a legal hold covers folder: a held registered folder is it,
// lies in it or holds it, whatever name or mount led to either. The start of a program, its
// registration, the sweep that ends what started before a hold, the console's Git and the
// release of a session all go by this one answer, so none refuses what another let start. A
// retention period is not asked: it keeps files from an edit by their age (guardEntries), and
// people go on working in a folder that has one. A hold that cannot be read, or a folder that
// does not answer while another is held, refuses what was asked (503 legal_hold_unavailable).
func (m *Module) folderUnderHold(ctx context.Context, tenant model.TenantID, folder *resolvedWorkspace) (bool, error) {
	if m.holdGate == nil || folder == nil || folder.rootReal == "" {
		return false, nil
	}
	var own *resolvedWorkspace
	if folder.ref != "" {
		own = folder
	}
	held, err := m.foldersUnderHold(ctx, tenant, own)
	if err != nil {
		return false, folderHoldUnreadErr()
	}
	defer held.close()
	f, err := held.touching(folder)
	if err != nil {
		m.warnf("sessions: could not tell whether a folder is one under a legal hold; refusing (fail closed)", "workspace_ref", folder.ref, "err", redactErr(err))
		return false, folderHoldUnreadErr()
	}
	return f != nil, nil
}

// PathUnderLegalHold is folderUnderHold for a directory granted to a program by its path: a
// read_only_folders entry, a session's own folder, an MCP server's directory argument.
func (m *Module) PathUnderLegalHold(ctx context.Context, tenant model.TenantID, abs string) (bool, error) {
	return m.folderUnderHold(ctx, tenant, &resolvedWorkspace{rootReal: abs})
}

// heldOrReadOnly reports whether a session in ws (nil: its own folder, held when ownHeld) is
// launched read-only: its registered folder is read-only (a hold makes it so too:
// resolveLaunchWorkspace), or a legal hold covers its own folder.
func heldOrReadOnly(ws *resolvedWorkspace, ownHeld bool) bool {
	return ownHeld || ws != nil && ws.mountMode == mountRO
}

// heldFolders returns every folder covered by an active legal hold that a program started in
// ws can reach: heldFiles, plus the Git directories of the held repository ws is a linked worktree
// of (heldGitDirs). LaunchSpec.HeldFolders carries these paths to the runner so each gets
// a read-only bind mount at every Landlock ABI (or 423 legal_hold when mounts are unavailable).
func (ws *resolvedWorkspace) heldFolders() []string {
	return append(ws.heldFiles(), ws.heldGitDirs()...)
}

// heldFiles returns the folders of ws's files that an active legal hold covers: ws.rootReal when
// ws itself is held, plus any path in ws.readOnlyFolders that overlaps a held folder.
func (ws *resolvedWorkspace) heldFiles() []string {
	if ws == nil {
		return nil
	}
	var out []string
	if ws.underHold {
		out = appendUniquePath(out, ws.rootReal)
	}
	for _, p := range ws.heldReadOnlyFolders {
		out = appendUniquePath(out, p)
	}
	return out
}

// ownFolderHeld reports whether a legal hold covers a session's own folder, the one the engine
// made for a session that names no registered folder: a hold on one of subjects (the session, the
// person it acts for, its agent) or on the whole organization preserves what the session holds,
// and its own folder is covered as a registered folder under a hold is. A hold that cannot be
// read refuses what was asked (503 legal_hold_unavailable), as it does for a registered folder.
func (m *Module) ownFolderHeld(ctx context.Context, tenant model.TenantID, subjects [][2]string) (bool, error) {
	switch err := m.guardSubjectsHold(ctx, tenant, subjects, "the session's folder", "the session's folder is under a legal hold"); {
	case err == nil:
		return false, nil
	case isLegalHoldErr(err):
		return true, nil
	case isLegalHoldUnavailableErr(err):
		return false, folderHoldUnreadErr()
	default:
		return false, err
	}
}

// runFolderHeld is ownFolderHeld for a stored session, whose own folder may also be, hold or
// lie in a registered one under a hold (folderUnderHold): false for a session in a registered
// folder, whose hold the folder's resolution answers (resolveLaunchWorkspace).
func (m *Module) runFolderHeld(ctx context.Context, tenant model.TenantID, rec model.Record, runRef string) (bool, error) {
	if rec.String(colWorkspaceRef) != "" {
		return false, nil
	}
	if held, err := m.ownFolderHeld(ctx, tenant, runHoldSubjects(rec, runRef, false)); err != nil || held {
		return held, err
	}
	return m.PathUnderLegalHold(ctx, tenant, rec.String(colRunWorkspacePath))
}

// refuseHeldRemote refuses a session on another node (node, run_on) whose folder, or the Git
// repository it is a linked worktree of, a legal hold
// covers, unless that node keeps a held folder read-only (HoldEnforcingPlacement): a node of an
// older version, of another system or without confinement would start it writable. The refusal
// names the node.
func (m *Module) refuseHeldRemote(ctx context.Context, tenant model.TenantID, node string, held bool) error {
	if node == "" || !held {
		return nil
	}
	refused := &codedRunErr{&runErr{http.StatusLocked, "this session's folder, or its Git repository, is under a legal hold, and the node " + node +
		" does not say it keeps a folder under a legal hold read-only (it may run an older version, another system, or no confinement); start the session on this server"}, "legal_hold"}
	enforcer, ok := m.rt.RunPlacement.(HoldEnforcingPlacement)
	if !ok {
		return refused
	}
	enforces, err := enforcer.EnforcesLegalHolds(ctx, tenant, node)
	if err != nil {
		m.warnf("sessions: could not ask a node whether it keeps held folders read-only; the session is refused", "node", node, "err", redactErr(err))
		return refused
	}
	if !enforces {
		return refused
	}
	return nil
}

// HeldHostLimit exports heldHostLimit for callers outside sessions (such as managed local MCP
// servers in cmd/olivares) so a host-limit failure on any held folder answers 423 legal_hold.
func HeldHostLimit(held []string, err error) error {
	return heldHostLimit(held, err)
}

// pathCoveredBy reports whether path is one of covered, the folders a launch bound read-only
// (LaunchSpec.HeldFolders), or lies in one. Both are canonical since the launch, and nothing is
// asked of the file system: the runtime's locks are held, and a file server that does not
// answer must not hold them.
func pathCoveredBy(path string, covered []string) bool {
	if path == "" {
		return true
	}
	return slices.ContainsFunc(covered, func(c string) bool {
		return c != "" && within(filepath.Clean(c), filepath.Clean(path))
	})
}

func allPathsCovered(paths, covered []string) bool {
	for _, p := range paths {
		if !pathCoveredBy(p, covered) {
			return false
		}
	}
	return true
}

// heldHostLimit answers a program this host could not confine (confine.HostLimitError) in a folder
// a legal hold covers (held, LaunchSpec.HeldFolders): 423 legal_hold, saying the folder is under
// a legal hold, that this host cannot open it read-only, and what the host lacks. Any other error,
// or a folder no hold covers, is returned as it is.
func heldHostLimit(held []string, err error) error {
	var host *confine.HostLimitError
	if len(held) == 0 || !errors.As(err, &host) {
		return err
	}
	return &codedRunErr{&runErr{http.StatusLocked, "this folder, or its Git repository, is under a legal hold, and this host cannot open it read-only: " + host.Msg}, "legal_hold"}
}

// childStartRefusal answers a terminal or the console's Git that this host could not confine
// (confine.HostLimitError): in a folder under a legal hold, 423 (heldHostLimit); elsewhere 502,
// as a session launch is answered (launchFailedErr). Any other error is returned as it is.
func childStartRefusal(held []string, what string, err error) error {
	var host *confine.HostLimitError
	if !errors.As(err, &host) {
		return err
	}
	if len(held) > 0 {
		return heldHostLimit(held, err)
	}
	return launchFailedErr(what, err)
}

// guardProviderAccountHold refuses emptying or masking a provider account's home while a
// legal hold covers the account, its owner, any session that ran on it, or the tenant.
func (m *Module) guardProviderAccountHold(ctx context.Context, tenant model.TenantID, ref, what, refusedMsg string) error {
	if m.holdGate == nil {
		return nil
	}
	ctx = api.EngineAuthority(ctx)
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
	ctx = api.EngineAuthority(ctx)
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
	ctx = api.EngineAuthority(ctx)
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
		held, err := m.holdGate.Check(api.EngineAuthority(ctx), tenant, holdSubjectFolder, ref)
		if err != nil {
			m.warnf("sessions: legal-hold check failed; refusing the folder edit (fail closed)", "err", redactErr(err))
			return legalHoldUnavailableErr()
		}
		if held {
			return legalHoldFolderRefusedErr()
		}
	}
	return nil
}
