// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/core/model"
)

// WHAT A PERSON CONFINED TO A DEPARTMENT READS.
//
// A confined membership means the person works ONLY within their department: a confined
// Scope serves the rows its department's lineage selects and refuses everything else
// (ConfineWorkspace). Working there still needs a few things the department does not hold.
// This file is the whole list of them. Each entry is named, read-only and tested; anything
// not on it, and every write outside the department, stays refused.
//
//  1. Folders (confinedFolderKind): the folders of the department, and the folders of the
//     organization (its default workspace) that a live grant names to the person or to a
//     group of the person's department or of a department above it, with the folders below
//     a granted one. Their Resources answer Get, so the folder routes can check the grant.
//     A folder of another department is never listed, granted or not, and only a folder of
//     the folder registry counts (model.FolderRegistryURIPrefix): a session secret or a
//     shared vault, which anchor on folder Resources too, is never reached this way.
//  2. The rows a request's own admission named (ConfinedReads.Admitted): the provider profile
//     a launch's assignment admitted, which the launch re-reads inside its own save
//     transaction to prove it unchanged. Only a Get of exactly that row id answers, read-only,
//     and only in the transaction the admission was marked for; every List is refused.
//  3. The launch's own session records (ConfinedReads.Launch): the alias of the run the
//     person is starting or resuming, the session identity rows it resolves through, and
//     the workspace that identity names. The engine reads them by id with its own authority
//     before the launch's save, and the save re-reads each one by id, under its own lock, to
//     prove the run's communication workspace unchanged (the sessions module's K3 stamp).
//     Only a Get of exactly those ids answers, read-only, and only in the transaction they
//     were marked for; every other read of their kinds keeps its own rule, and while they
//     are marked every write of those kinds is refused.
//
// The rest of what the person's work needs never reaches a confined Scope, so it is not an
// entry here, and the organization's rows it reads stay refused to that Scope:
//
//   - the readiness of the AI tools they may launch with: the engine computes it with its own
//     authority and filters it by the person's assignments before answering (the sessions
//     module's readiness route); the organization's provider keys and profiles themselves are
//     never read through the person's Scope;
//   - the organization's AI terms, read, and the person's own acceptance written, with the
//     tenant and the person named explicitly by the terms module;
//   - their own permission ceiling, read for the caller only by the session permission module;
//   - the assignments, grants and department standards that decide what they may use and what
//     their sessions carry: tenant policy the engine reads with its own authority, as an
//     admission does.

// confinedFolderKind is the folder registry. A folder's row id is its folder Resource's id
// (the sessions module registers both under one id), so one id set admits both.
const confinedFolderKind model.Kind = "sessions.workspace"

// GrantSubjects names a confined person for their grants: the person, and their group
// subjects (their own groups and the groups filed in their department or above it).
type GrantSubjects struct {
	User   model.ID
	Groups []string
}

// ConfinedFolderGrants returns the folder Resources a live grant names to who, read from raw,
// the tenant's own Scope inside the same transaction. The confined Scope keeps the ones in
// the organization's default workspace and the folders below them.
type ConfinedFolderGrants func(ctx context.Context, raw Scope, who GrantSubjects) ([]model.ID, error)

// ConfinedReads carries what the allowlist needs about the person: who they are for their
// grants and the reader of the grants (entry 1), the rows their request's own admission
// named (entry 2) and the launch's own session records (entry 3). A zero value admits the department's own folders only.
type ConfinedReads struct {
	Who          GrantSubjects
	FolderGrants ConfinedFolderGrants
	// Admitted are the rows the request's own admission named, by kind: a launch's provider
	// profile, which its assignment admitted, re-read inside the launch's own transaction to
	// prove it unchanged. Exactly those rows answer, read-only; no other row of their kinds.
	Admitted map[model.Kind][]model.ID
	// Launch are the launch's own session records (entry 3).
	Launch LaunchRecords
}

// LaunchRecords are the rows a launch's save re-reads by id to prove its own session
// unchanged (entry 3): Rows by kind (the run's alias and the identities it resolves
// through) and the Workspace its identity names.
type LaunchRecords struct {
	Rows      map[model.Kind][]model.ID
	Workspace model.ID
}

// ConfineWorkspaceWith is ConfineWorkspaceFor a person, owner, with what the allowlist above
// needs about them. Everything ConfineWorkspaceFor refuses, it refuses.
func ConfineWorkspaceWith(ctx context.Context, raw Scope, workspaceID, owner model.ID, reads ConfinedReads) (Scope, error) {
	confined, err := confineWorkspaceWith(ctx, raw, workspaceID, owner, reads)
	if err != nil {
		return nil, err
	}
	return forwardWorkspaceAuthorityPorts(confined, raw)
}

// confinedFolders is entry 1, resolved once per Scope on first use: a transaction reads one
// snapshot, and a Scope never outlives its transaction.
type confinedFolders struct {
	once     sync.Once
	admitted map[model.ID]bool // every folder the person may see
	granted  map[model.ID]bool // the ones outside the department, admitted by a grant
	err      error
}

// folderPageLimit bounds each folder read; folderRowLimit bounds the whole walk.
const folderPageLimit, folderRowLimit = 500, 100000

func (s *workspaceConfinedScope) admittedFolders(ctx context.Context) (*confinedFolders, error) {
	f := &s.folders
	f.once.Do(func() {
		f.admitted, f.granted = map[model.ID]bool{}, map[model.ID]bool{}
		folder := model.Filter{Column: "kind", Op: model.OpEq, Value: "folder"}
		own := model.Query{Limit: folderPageLimit, Filters: []model.Filter{folder, s.b.filterFor(agentLineage)}}
		if f.err = WalkPages(ctx, s.raw.Resources().List, own, folderRowLimit, func(rows []model.Resource) error {
			for _, r := range rows {
				f.admitted[r.ID] = true
			}
			return nil
		}); f.err != nil || s.reads.FolderGrants == nil || s.b.isDefault() {
			return
		}
		var refs []model.ID
		if refs, f.err = s.reads.FolderGrants(ctx, s.raw, s.reads.Who); f.err != nil || len(refs) == 0 {
			return
		}
		named := map[string]bool{}
		for _, ref := range refs {
			named[ref.String()] = true
		}
		// The organization's folders: the default workspace's, unset or named.
		org := model.Query{Limit: folderPageLimit, Filters: []model.Filter{folder,
			{Column: "workspace_id", Op: model.OpEqOrUnset, Value: s.b.defaultID.String()}}}
		f.err = WalkPages(ctx, s.raw.Resources().List, org, folderRowLimit, func(rows []model.Resource) error {
			for _, r := range rows {
				// Only a folder of the folder registry: a secret or a vault anchors on a
				// Resource of kind folder too, and is never reached this way. A grant on a
				// folder reaches the folders below it: the folder or any folder on its
				// materialized path ("/<root>/…/<self>") is named.
				if !strings.HasPrefix(r.URI, model.FolderRegistryURIPrefix) {
					continue
				}
				if named[r.ID.String()] || slices.ContainsFunc(strings.Split(r.Path, "/"), func(id string) bool { return id != "" && named[id] }) {
					f.admitted[r.ID], f.granted[r.ID] = true, true
				}
			}
			return nil
		})
	})
	if f.err != nil {
		return nil, f.err
	}
	return f, nil
}

// confinedRead selects the allowlist entry for kind, given its raw repository: the folder
// registry (entry 1) or a row the request's admission named (entry 2). ok=false means kind
// is not on the allowlist, and the lineage rules decide it.
func (s *workspaceConfinedScope) confinedRead(kind model.Kind, raw GenericRepo) (GenericRepo, bool) {
	if kind == confinedFolderKind {
		return confinedReadOnlyRepo{raw: raw, kind: kind, admitted: func(ctx context.Context) (map[model.ID]bool, error) {
			f, err := s.admittedFolders(ctx)
			if err != nil {
				return nil, err
			}
			return f.admitted, nil
		}}, true
	}
	if ids := s.reads.Admitted[kind]; len(ids) > 0 {
		admitted := make(map[model.ID]bool, len(ids))
		for _, id := range ids {
			admitted[id] = true
		}
		return confinedReadOnlyRepo{raw: raw, kind: kind, getOnly: true, admitted: func(context.Context) (map[model.ID]bool, error) {
			return admitted, nil
		}}, true
	}
	return nil, false
}

// grantedFolder reports whether id is a folder outside the department that entry 1 admits.
func (s *workspaceConfinedScope) grantedFolder(ctx context.Context, id model.ID) (bool, error) {
	f, err := s.admittedFolders(ctx)
	if err != nil {
		return false, err
	}
	return f.granted[id], nil
}

// confinedReadOnlyRepo serves an allowlisted entity read-only: only the rows whose id is
// admitted. Every write is refused. The raw handle is a named field, so no writable surface
// is promoted.
type confinedReadOnlyRepo struct {
	raw      GenericRepo
	kind     model.Kind
	admitted func(context.Context) (map[model.ID]bool, error)
	// getOnly answers a Get of an admitted row and refuses every List (entry 2).
	getOnly bool
}

var _ GenericRepo = confinedReadOnlyRepo{}

func (r confinedReadOnlyRepo) Descriptor() model.EntityDescriptor { return r.raw.Descriptor() }

func (r confinedReadOnlyRepo) Get(ctx context.Context, id model.ID) (model.Record, error) {
	admitted, err := r.admitted(ctx)
	if err != nil {
		return nil, err
	}
	if !admitted[id] {
		return nil, ErrNotFound
	}
	return r.raw.Get(ctx, id)
}

// List adds the admitted ids to the caller's predicates (a caller's own id filter still
// narrows). With none admitted the answer is an empty page: every row was inspected.
func (r confinedReadOnlyRepo) List(ctx context.Context, q model.Query) ([]model.Record, model.Page, error) {
	if r.getOnly {
		return nil, model.Page{}, denied(string(r.kind))
	}
	admitted, err := r.admitted(ctx)
	if err != nil {
		return nil, model.Page{}, err
	}
	if len(admitted) == 0 {
		return []model.Record{}, model.Page{}, nil
	}
	ids := make([]string, 0, len(admitted))
	for id := range admitted {
		ids = append(ids, id.String())
	}
	slices.Sort(ids)
	q.Filters = append(slices.Clone(q.Filters), model.Filter{Column: model.ColID, Op: model.OpIn, Value: ids})
	return r.raw.List(ctx, q)
}

func (r confinedReadOnlyRepo) Create(context.Context, model.Record) (model.Record, error) {
	return nil, r.refuseWrite("create")
}

func (r confinedReadOnlyRepo) CreateWithID(context.Context, model.ID, model.Record) (model.Record, error) {
	return nil, r.refuseWrite("create with id")
}

func (r confinedReadOnlyRepo) Update(context.Context, model.Record) (model.Record, error) {
	return nil, r.refuseWrite("update")
}

func (r confinedReadOnlyRepo) Delete(context.Context, model.ID) error {
	return r.refuseWrite("delete")
}

func (r confinedReadOnlyRepo) refuseWrite(op string) error {
	return deniedWrite(string(r.kind) + " is read-only under workspace confinement: " + op + " refused")
}

// launchRecord serves entry 3 for kind when the transaction was marked with launch records
// of that kind: a Get of a marked id reads the row from raw; every other read goes to rest,
// the kind's own confined repository (or its refusal), so nothing else of the kind becomes
// readable; and every write of the kind is refused. ok=false when kind has no marked rows.
func (s *workspaceConfinedScope) launchRecord(kind model.Kind, raw, rest GenericRepo, refusal error) (GenericRepo, bool) {
	ids := s.reads.Launch.Rows[kind]
	if len(ids) == 0 {
		return nil, false
	}
	marked := make(map[model.ID]bool, len(ids))
	for _, id := range ids {
		marked[id] = true
	}
	return launchRecordRepo{raw: raw, kind: kind, marked: marked, rest: rest, refusal: refusal}, true
}

// launchRecordRepo is entry 3's repository. The raw handle is a named field, so no writable
// surface is promoted.
type launchRecordRepo struct {
	raw    GenericRepo
	kind   model.Kind
	marked map[model.ID]bool
	// rest is the kind's confined repository, nil when the kind is refused (refusal).
	rest    GenericRepo
	refusal error
}

var _ GenericRepo = launchRecordRepo{}

func (r launchRecordRepo) Descriptor() model.EntityDescriptor { return r.raw.Descriptor() }

func (r launchRecordRepo) Get(ctx context.Context, id model.ID) (model.Record, error) {
	if r.marked[id] {
		return r.raw.Get(ctx, id)
	}
	if r.rest == nil {
		return nil, r.refusal
	}
	return r.rest.Get(ctx, id)
}

// List never adds the marked rows: they answer a Get of their id only.
func (r launchRecordRepo) List(ctx context.Context, q model.Query) ([]model.Record, model.Page, error) {
	if r.rest == nil {
		return nil, model.Page{}, r.refusal
	}
	return r.rest.List(ctx, q)
}

func (r launchRecordRepo) Create(context.Context, model.Record) (model.Record, error) {
	return nil, r.refuseWrite("create")
}

func (r launchRecordRepo) CreateWithID(context.Context, model.ID, model.Record) (model.Record, error) {
	return nil, r.refuseWrite("create with id")
}

func (r launchRecordRepo) Update(context.Context, model.Record) (model.Record, error) {
	return nil, r.refuseWrite("update")
}

func (r launchRecordRepo) Delete(context.Context, model.ID) error {
	return r.refuseWrite("delete")
}

func (r launchRecordRepo) refuseWrite(op string) error {
	return deniedWrite(string(r.kind) + " is read-only while a launch re-reads its own records: " + op + " refused")
}
