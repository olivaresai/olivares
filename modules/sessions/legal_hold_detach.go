// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	// auditActionHoldHardLinkDetached is recorded once for every multi-link regular file
	// detached to a fresh inode under a committed legal hold.
	auditActionHoldHardLinkDetached = "compliance.hold.hardlink.detached"
	// auditActionHoldHardLinkNotDetached is recorded once for every file or directory under a
	// committed legal hold that could not be detached and will be retried by the sweep.
	auditActionHoldHardLinkNotDetached = "compliance.hold.hardlink.not_detached"
)

// detachHardLinkTestHook is nil outside tests. When set, it runs before each hard-link
// detachment and its error records the file as not detached.
var detachHardLinkTestHook func(path string) error

// HoldDetachTarget names a committed legal hold whose covered folders should be enforced and
// have multi-link regular files detached.
type HoldDetachTarget struct {
	HoldID      string
	MatterRef   string
	ScopeKind   string
	DataClass   string
	SubjectKind string
	SubjectRef  string
	Actor       string
	ActorKind   string
}

// NotDetachedFile records one file or directory under an active legal hold that could not be
// detached on this pass and will be retried by the background sweep.
type NotDetachedFile struct {
	FolderRef string
	Path      string
	Reason    string
}

// HoldPlacementOutcome is the honest local enforcement and hard-link detachment result returned
// after a legal hold has been committed.
type HoldPlacementOutcome struct {
	StillEnding []StillEndingWriter
	NotDetached []NotDetachedFile
}

type coveredFolder struct {
	ref  string
	root string
}

type hardLinkDetached struct {
	relPath     string
	oldInode    uint64
	newInode    uint64
	nlinkBefore uint64
}

// EnforceAndDetachLegalHold runs strictly AFTER a legal hold row has committed: first it
// enforces the hold on this node (closing terminals, stopping sessions, closing writable SFTP
// sessions, waiting up to legalHoldDrainTimeout), and then it detaches every multi-link regular
// file in the covered folders under the committed hold. Obstacles never veto the hold: any
// remaining writers and any files that could not be detached are reported honestly and retried
// by the background sweep.
func (m *Module) EnforceAndDetachLegalHold(ctx context.Context, tenant model.TenantID, target HoldDetachTarget) (HoldPlacementOutcome, error) {
	if m == nil || m.Data == nil {
		return HoldPlacementOutcome{}, nil
	}
	still, enforceErr := m.enforceLegalHolds(ctx, tenant, true)
	notDetached, detachErr := m.DetachLegalHoldFolders(ctx, tenant, target)
	if len(still) > 0 || len(notDetached) > 0 || enforceErr != nil || detachErr != nil {
		m.markHoldDetachPending(tenant, true)
	}
	var err error
	if enforceErr != nil {
		err = enforceErr
	} else if detachErr != nil {
		err = detachErr
	}
	return HoldPlacementOutcome{
		StillEnding: still,
		NotDetached: notDetached,
	}, err
}

// DetachLegalHoldFolders walks every folder covered by the committed hold target using open
// directory descriptors, detaching multi-link regular files to fresh inodes and batch-auditing
// every detachment and every un-detachable file. It never vetoes hold placement.
func (m *Module) DetachLegalHoldFolders(ctx context.Context, tenant model.TenantID, target HoldDetachTarget) ([]NotDetachedFile, error) {
	if m == nil || m.Data == nil {
		return nil, nil
	}
	folders, unjudged := m.foldersCoveredByTarget(ctx, tenant, target)
	notDetached, err := m.detachHardLinksInFolders(ctx, tenant, folders, target.HoldID, target.MatterRef, target.Actor, target.ActorKind)
	if len(notDetached) > 0 {
		m.markHoldDetachPending(tenant, true)
	}
	// What is unresolved in the folders of other holds stays known.
	others := slices.DeleteFunc(m.PendingNotDetachedFiles(tenant), func(f NotDetachedFile) bool {
		return slices.ContainsFunc(folders, func(c coveredFolder) bool { return c.ref == f.FolderRef })
	})
	m.setTenantNotDetached(tenant, append(others, notDetached...))
	if unjudged != nil {
		err = errors.Join(fmt.Errorf("could not list folders covered by the hold: %w", unjudged), err)
	}
	return notDetached, err
}

// PendingNotDetachedFiles returns the last known unresolved not-detached files for tenant on
// this node (empty once the sweep detaches them).
func (m *Module) PendingNotDetachedFiles(tenant model.TenantID) []NotDetachedFile {
	if m == nil {
		return nil
	}
	m.holdDetachMu.Lock()
	defer m.holdDetachMu.Unlock()
	return slices.Clone(m.holdNotDetached[tenant])
}

func (m *Module) markHoldDetachPending(tenant model.TenantID, pending bool) {
	m.holdDetachMu.Lock()
	defer m.holdDetachMu.Unlock()
	if m.holdDetachPending == nil {
		m.holdDetachPending = map[model.TenantID]bool{}
	}
	if pending {
		m.holdDetachPending[tenant] = true
	} else {
		delete(m.holdDetachPending, tenant)
	}
}

func (m *Module) isHoldDetachPending(tenant model.TenantID) bool {
	m.holdDetachMu.Lock()
	defer m.holdDetachMu.Unlock()
	return m.holdDetachPending[tenant]
}

func (m *Module) setTenantNotDetached(tenant model.TenantID, items []NotDetachedFile) {
	m.holdDetachMu.Lock()
	defer m.holdDetachMu.Unlock()
	if m.holdNotDetached == nil {
		m.holdNotDetached = map[model.TenantID][]NotDetachedFile{}
	}
	if len(items) == 0 {
		delete(m.holdNotDetached, tenant)
		return
	}
	m.holdNotDetached[tenant] = slices.Clone(items)
}

// detachActiveHeldFolders walks every folder currently covered by an active legal hold in
// tenant and detaches any regular file whose link count is above 1 (closing the window where a
// writer created a hard link immediately before being stopped at placement, after a still_ending
// writer finally exits, or while no server ran the sessions). A folder that cannot be judged
// does not keep the others from it.
func (m *Module) detachActiveHeldFolders(ctx context.Context, tenant model.TenantID) ([]NotDetachedFile, error) {
	if m == nil || m.Data == nil || m.holdGate == nil {
		return nil, nil
	}
	folders, err := m.recordsFolders(ctx, tenant)
	if err != nil {
		return nil, err
	}
	own, err := m.listOwnFolders(ctx, tenant)
	if err != nil {
		return nil, err
	}
	ownHeld, err := m.heldOwnFolders(ctx, tenant, own)
	if err != nil {
		return nil, err
	}
	held, err := m.foldersUnderHold(ctx, tenant, nil)
	if err != nil {
		return nil, err
	}
	defer held.close()
	covered, unjudged := held.coveredFolders(folders, own, ownHeld)
	notDetached, err := m.detachHardLinksInFolders(ctx, tenant, covered, "", "", legalHoldStopActor, model.ActorSystem)
	m.setTenantNotDetached(tenant, notDetached)
	return notDetached, errors.Join(unjudged, err)
}

// coveredFolders are the registered folders, and the sessions' own folders, that a folder of k
// touches, and the own folders that ownHeld marks (nil for none). The error names what could
// not be judged.
func (k *keptFolders) coveredFolders(folders []*resolvedWorkspace, own []ownFolderEntry, ownHeld []bool) (covered []coveredFolder, unjudged error) {
	touches := func(ref, root string) bool {
		f, err := k.touching(&resolvedWorkspace{rootReal: root})
		if err != nil {
			unjudged = errors.Join(unjudged, fmt.Errorf("could not tell whether folder %s is covered by a legal hold: %w", ref, err))
		}
		return f != nil
	}
	for _, f := range folders {
		if touches(f.ref, f.rootReal) {
			covered = append(covered, coveredFolder{ref: f.ref, root: f.rootReal})
		}
	}
	for i, o := range own {
		ref := runTerminalKey(o.runRef)
		if len(ownHeld) > 0 && ownHeld[i] || touches(ref, o.root) {
			covered = append(covered, coveredFolder{ref: ref, root: o.root})
		}
	}
	return covered, unjudged
}

// heldOwnFolders says of each of own whether a hold on its session, the person or the agent of
// the session, or the organization covers it (ownFolderHeld), with one read for each kind of
// subject when the gate can: an organization keeps the folders of all its sessions.
func (m *Module) heldOwnFolders(ctx context.Context, tenant model.TenantID, own []ownFolderEntry) ([]bool, error) {
	refs := map[string][]string{}
	for _, o := range own {
		for _, s := range o.subjects {
			if s[1] != "" {
				refs[s[0]] = append(refs[s[0]], s[1])
			}
		}
	}
	held := map[[2]string]bool{}
	for kind, of := range refs {
		slices.Sort(of)
		of = slices.Compact(of)
		is, err := m.heldSubjects(ctx, tenant, kind, of)
		if err != nil {
			return nil, fmt.Errorf("could not read the legal holds on the sessions' own folders: %w", err)
		}
		for i, ref := range of {
			held[[2]string{kind, ref}] = is[i]
		}
	}
	covered := make([]bool, len(own))
	for i, o := range own {
		covered[i] = slices.ContainsFunc(o.subjects, func(s [2]string) bool { return held[s] })
	}
	return covered, nil
}

type ownFolderEntry struct {
	runRef   string
	root     string
	subjects [][2]string
}

func (m *Module) listOwnFolders(ctx context.Context, tenant model.TenantID) ([]ownFolderEntry, error) {
	var out []ownFolderEntry
	err := m.Data.View(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		return eachRow(ctx, repo, nil, func(row model.Record) error {
			if row.String(colWorkspaceRef) != "" || !row.Bool(colRunWorkspaceDirOwned) {
				return nil
			}
			dir := row.String(colRunWorkspacePath)
			if dir == "" {
				return nil
			}
			ref := row.String(colRunRef)
			out = append(out, ownFolderEntry{
				runRef:   ref,
				root:     resolvedPath(dir),
				subjects: runHoldSubjects(row, ref, false),
			})
			return nil
		})
	})
	return out, err
}

func (m *Module) foldersCoveredByTarget(ctx context.Context, tenant model.TenantID, target HoldDetachTarget) ([]coveredFolder, error) {
	if target.ScopeKind == "data_class" {
		return nil, nil
	}
	folders, err := m.recordsFolders(ctx, tenant)
	if err != nil {
		return nil, err
	}
	own, err := m.listOwnFolders(ctx, tenant)
	if err != nil {
		return nil, err
	}
	var out []coveredFolder
	switch target.ScopeKind {
	case "tenant":
		for _, f := range folders {
			out = append(out, coveredFolder{ref: f.ref, root: f.rootReal})
		}
		for _, o := range own {
			out = append(out, coveredFolder{ref: runTerminalKey(o.runRef), root: o.root})
		}
	case "subject":
		switch target.SubjectKind {
		case holdSubjectFolder:
			// What touches the folder this hold names, whatever other holds cover.
			i := slices.IndexFunc(folders, func(f *resolvedWorkspace) bool { return f.ref == target.SubjectRef })
			if i < 0 {
				return nil, nil
			}
			named := &keptFolders{byDir: map[fileID]recordsRule{}}
			if named.mounts, err = readMounts(); err != nil {
				return nil, err
			}
			defer named.close()
			// One that cannot be opened is told by its registered path, and the walk reports it.
			_ = named.add(keptFolder{ref: folders[i].ref, root: folders[i].rootReal, rule: recordsRule{judged: true, held: true}}, folders[i])
			return named.coveredFolders(folders, own, nil)
		case holdSubjectSession, holdSubjectUser, holdSubjectAgent:
			for _, o := range own {
				for _, s := range o.subjects {
					if s[0] == target.SubjectKind && s[1] == target.SubjectRef {
						out = append(out, coveredFolder{ref: runTerminalKey(o.runRef), root: o.root})
						break
					}
				}
			}
		}
	}
	return out, nil
}

func (m *Module) detachHardLinksInFolders(ctx context.Context, tenant model.TenantID, folders []coveredFolder, holdID, matterRef, actor, actorKind string) ([]NotDetachedFile, error) {
	if actor == "" {
		actor = legalHoldStopActor
		actorKind = model.ActorSystem
	}
	if actorKind == "" {
		actorKind = model.ActorSystem
	}
	// The sweep comes back to a file that cannot be detached every ten seconds: the ledger says
	// so once, and again when the reason changes or another hold covers the file.
	known := map[NotDetachedFile]bool{}
	if holdID == "" {
		for _, nd := range m.PendingNotDetachedFiles(tenant) {
			known[nd] = true
		}
	}

	var visited []os.FileInfo
	var allNotDetached []NotDetachedFile
	var auditBatch []model.AuditDraft
	var auditErr error
	flushAudits := func() {
		if len(auditBatch) == 0 {
			return
		}
		batch := auditBatch
		auditBatch = nil
		// What was detached is recorded although the pass is being ended.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachedStoreWriteBound)
		defer cancel()
		auditErr = errors.Join(auditErr, m.Data.Mutate(api.EngineAuthority(ctx), tenant, func(sc store.Scope) error {
			for _, draft := range batch {
				if _, err := sc.Audit().Append(ctx, draft); err != nil {
					return err
				}
			}
			return nil
		}))
	}

	for _, f := range folders {
		if f.root == "" {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		root, info, err := resolveRoot(f.root)
		if err == nil && !info.IsDir() {
			err = errors.New("the folder's path is no directory")
		}
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue // there is nothing to detach
		case err != nil: // reported below
		case slices.ContainsFunc(visited, func(v os.FileInfo) bool { return os.SameFile(v, info) }):
			continue
		default:
			visited = append(visited, info)
		}
		walk := func(detached func(hardLinkDetached), notDetached func(NotDetachedFile)) {
			if err != nil {
				notDetached(NotDetachedFile{FolderRef: f.ref, Path: ".", Reason: formatNotDetachedReason(err)})
				return
			}
			walkAndDetachTree(ctx, root, f.ref, detached, notDetached)
		}
		walk(
			func(res hardLinkDetached) {
				meta := map[string]any{
					"folder_ref":   f.ref,
					"path":         filepath.ToSlash(res.relPath),
					"old_inode":    res.oldInode,
					"new_inode":    res.newInode,
					"nlink_before": res.nlinkBefore,
				}
				if holdID != "" {
					meta["hold_id"] = holdID
				}
				if matterRef != "" {
					meta["matter_ref"] = matterRef
				}
				auditBatch = append(auditBatch, model.AuditDraft{
					Actor:      actor,
					ActorKind:  actorKind,
					Action:     auditActionHoldHardLinkDetached,
					TargetKind: workspaceKind,
					Meta:       meta,
				})
				if len(auditBatch) >= 100 {
					flushAudits()
				}
			},
			func(nd NotDetachedFile) {
				allNotDetached = append(allNotDetached, nd)
				if known[nd] {
					return
				}
				meta := map[string]any{
					"folder_ref": nd.FolderRef,
					"path":       nd.Path,
					"reason":     nd.Reason,
				}
				if holdID != "" {
					meta["hold_id"] = holdID
				}
				if matterRef != "" {
					meta["matter_ref"] = matterRef
				}
				auditBatch = append(auditBatch, model.AuditDraft{
					Actor:      actor,
					ActorKind:  actorKind,
					Action:     auditActionHoldHardLinkNotDetached,
					TargetKind: workspaceKind,
					Meta:       meta,
				})
				if len(auditBatch) >= 100 {
					flushAudits()
				}
			},
		)
	}
	flushAudits()
	if auditErr != nil {
		auditErr = fmt.Errorf("audit hard-link detachment: %w", auditErr)
	}
	return allNotDetached, errors.Join(auditErr, ctx.Err()) // a pass that was ended is not complete
}

func formatNotDetachedReason(err error) string {
	msg := err.Error()
	if strings.HasPrefix(msg, "not detached: ") {
		return msg
	}
	return "not detached: " + msg
}
