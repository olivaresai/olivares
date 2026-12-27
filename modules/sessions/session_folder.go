// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SessionFolderKind says whose folder a session works in, the most private first.
type SessionFolderKind int

const (
	// SessionFolderUnknown: no run holds the session, or its folder is no longer registered.
	SessionFolderUnknown SessionFolderKind = iota
	// SessionFolderPersonal: a person's own folder ("My files").
	SessionFolderPersonal
	// SessionFolderUnregistered: the session named no registered folder, so it works in a
	// directory of its own (a new folder, a cloned repository, another node).
	SessionFolderUnregistered
	// SessionFolderRegistered: a registered folder of the organization.
	SessionFolderRegistered
)

// SessionFolderOf answers whose folder the session behind an approval's session_ref works in,
// read through the caller's scope: governance asks it inside the transaction of an approval read
// or act (governance.UseSessionFolders). The reference is the session's canonical identity; the
// run a publication to a folder's own remote publishes (gitpublish.FolderGateSubject); or, on
// requests older callers opened, the provider's own id (runApprovalSessionRefs). When several
// runs hold it, the most private of their folders answers.
func (m *Module) SessionFolderOf(ctx context.Context, sc store.Scope, sessionRef string) (SessionFolderKind, error) {
	if sessionRef == "" {
		return SessionFolderUnknown, nil
	}
	runs, err := sc.Ext(runKind)
	if err != nil {
		return SessionFolderUnknown, err
	}
	columns := []string{colRunClaimSID}
	if !validCanonicalSID(sessionRef) {
		columns = append(columns, colRunRef, colClaudeSessionID)
	}
	kind, found := SessionFolderRegistered, false
	known := map[string]SessionFolderKind{}
	for _, column := range columns {
		q := model.Query{Filters: []model.Filter{eq(column, sessionRef)}, Limit: 200}
		if err := store.WalkPages(ctx, runs.List, q, store.UnboundedRows, func(rows []model.Record) error {
			for _, run := range rows {
				ref := run.String(colWorkspaceRef)
				of, ok := known[ref]
				if !ok {
					var err error
					if of, err = folderKindOf(ctx, sc, ref); err != nil {
						return err
					}
					known[ref] = of
				}
				kind, found = min(kind, of), true
			}
			return nil
		}); err != nil {
			return SessionFolderUnknown, err
		}
	}
	if !found {
		return SessionFolderUnknown, nil
	}
	return kind, nil
}

// folderKindOf answers for one run's workspace_ref. A folder whose record or owner cannot be
// read is unknown, never the organization's.
func folderKindOf(ctx context.Context, sc store.Scope, ref string) (SessionFolderKind, error) {
	if ref == "" {
		return SessionFolderUnregistered, nil
	}
	folders, err := sc.Ext(workspaceKind)
	if err != nil {
		return SessionFolderUnknown, err
	}
	folder, err := findWorkspaceRec(ctx, folders, ref)
	if errors.Is(err, errWorkspaceNotFound) {
		return SessionFolderUnknown, nil
	}
	if err != nil {
		return SessionFolderUnknown, err
	}
	if folder.String(colWsPersonalRoot) != "" {
		return SessionFolderPersonal, nil
	}
	resource, err := sc.Resources().Get(ctx, model.ID(folder.String(model.ColID)))
	if errors.Is(err, store.ErrNotFound) {
		return SessionFolderUnknown, nil
	}
	if err != nil {
		return SessionFolderUnknown, err
	}
	if strings.HasPrefix(resource.Owner, personalOwnerPrefix) {
		return SessionFolderPersonal, nil
	}
	return SessionFolderRegistered, nil
}
