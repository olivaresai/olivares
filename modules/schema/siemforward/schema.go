// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package siemforward declares the table of modules/siemforward. It is a Community
// package: a build that withholds modules/siemforward registers the same table
// through its registry placeholder, so a binary swap between editions finds it.
package siemforward

import (
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Entity: the per-tenant forward cursor — the highest ledger Seq already enqueued
// for SIEM forwarding. It is the at-least-once anchor: a crash or restart resumes
// the walk from this seq, and IngestAudit dedups any record re-walked.
const (
	CursorKind       = model.Kind("siemforward.cursor")
	CursorTable      = "siemforward_cursor"
	ColLastForwarded = "last_forwarded_seq"
)

// Register declares the per-tenant forward cursor.
func Register(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  CursorKind,
		Table: CursorTable,
		Fields: []model.FieldSpec{
			{Name: ColLastForwarded, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			Name:    "siemforward_cursor_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	})
}
