// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"fmt"

	"github.com/olivaresai/olivares/core/model"
)

// ListInheritedExtension reads append-only children of one parent, never a child
// collection or a repository handle. Call it within View: the parent recheck and
// child query then share the tenant's stable read snapshot. parentID is the
// canonical stored row ID already authorized by the caller's row gate.
//
// A confined scope's ordinary Ext remains closed for these children. Only this
// engine-owned reader can access the raw child repository, after validating its
// declared relation and re-reading the parent through the ORIGINAL confinement.
// Its mandatory child filter comes from that stored parent, not caller input.
func ListInheritedExtension(ctx context.Context, sc Scope, kind model.Kind, parentID model.ID, q model.Query) ([]model.Record, model.Page, error) {
	if sc == nil {
		return nil, model.Page{}, ErrLineageUnavailable
	}
	parsed, err := model.ParseID(parentID.String())
	if err != nil || parsed != parentID {
		return nil, model.Page{}, ErrNotFound
	}
	raw := sc
	if confined, ok := sc.(interface{ inheritedReadScope() Scope }); ok {
		raw = confined.inheritedReadScope()
	}
	children, err := raw.Ext(kind)
	if err != nil {
		return nil, model.Page{}, err
	}
	child := children.Descriptor()
	if child.Kind != kind || !kind.Valid() {
		return nil, model.Page{}, fmt.Errorf("%w: invalid inherited read child", ErrLineageUnavailable)
	}
	spec := child.WorkspaceInheritedRead
	if !spec.Declared() {
		return nil, model.Page{}, denied(string(kind))
	}
	parents, err := sc.Ext(spec.ParentKind)
	if err != nil {
		return nil, model.Page{}, err
	}
	if err := model.ValidateInheritedWorkspaceRead(child, parents.Descriptor()); err != nil {
		return nil, model.Page{}, fmt.Errorf("%w: invalid inherited read relation", ErrLineageUnavailable)
	}
	parent, err := parents.Get(ctx, parentID)
	if err != nil {
		return nil, model.Page{}, err
	}
	key := parent.String(spec.ParentColumn)
	if parent.String(model.ColID) != parentID.String() || parent.String(model.ColTenantID) != sc.Tenant().String() || key == "" {
		return nil, model.Page{}, fmt.Errorf("%w: invalid inherited read parent", ErrLineageUnavailable)
	}
	return children.List(ctx, forceQuery(q, model.Filter{Column: spec.Column, Op: model.OpEq, Value: key}))
}

// AppendInheritedExtension inserts one append-only child under one parent, the write that
// ListInheritedExtension reads back: a person confined to a department appends to
// the log of their own session on every request on it (a launch, a stop). Only a child that
// opts in (WorkspaceInheritedAppend) is written. In the caller's transaction the relation is
// validated, the parent must exist and is read through the ORIGINAL confinement, so it is
// inside the person's department, and the child's parent key is the stored parent's, never
// the caller's: a row naming another parent is refused. It inserts only; a confined scope's
// ordinary Ext stays closed for these children, so nothing updates or deletes them.
func AppendInheritedExtension(ctx context.Context, sc Scope, kind model.Kind, parentID model.ID, rec model.Record) (model.Record, error) {
	if sc == nil {
		return nil, ErrLineageUnavailable
	}
	parsed, err := model.ParseID(parentID.String())
	if err != nil || parsed != parentID {
		return nil, ErrNotFound
	}
	raw := sc
	if confined, ok := sc.(interface{ inheritedReadScope() Scope }); ok {
		raw = confined.inheritedReadScope()
	}
	children, err := raw.Ext(kind)
	if err != nil {
		return nil, err
	}
	child := children.Descriptor()
	if child.Kind != kind || !kind.Valid() {
		return nil, fmt.Errorf("%w: invalid inherited append child", ErrLineageUnavailable)
	}
	spec := child.WorkspaceInheritedRead
	if !spec.Declared() || !child.WorkspaceInheritedAppend {
		// Appending is a named opt-in of the child (WorkspaceInheritedAppend), never implied
		// by its inherited read.
		return nil, deniedWrite(string(kind) + " is not appended through its parent")
	}
	parents, err := sc.Ext(spec.ParentKind)
	if err != nil {
		return nil, err
	}
	if err := model.ValidateInheritedWorkspaceRead(child, parents.Descriptor()); err != nil {
		return nil, fmt.Errorf("%w: invalid inherited append relation", ErrLineageUnavailable)
	}
	parent, err := parents.Get(ctx, parentID)
	if err != nil {
		return nil, err
	}
	key := parent.String(spec.ParentColumn)
	if parent.String(model.ColID) != parentID.String() || parent.String(model.ColTenantID) != sc.Tenant().String() || key == "" {
		return nil, fmt.Errorf("%w: invalid inherited append parent", ErrLineageUnavailable)
	}
	if named := rec.String(spec.Column); named != "" && named != key {
		return nil, fmt.Errorf("%w: the child names another parent", ErrLineageUnavailable)
	}
	out := make(model.Record, len(rec)+1)
	for k, v := range rec {
		out[k] = v
	}
	out[spec.Column] = key
	return children.Create(ctx, out)
}
