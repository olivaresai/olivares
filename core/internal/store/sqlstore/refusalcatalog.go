// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/migrate"
	"github.com/olivaresai/olivares/core/model"
)

// refusalTallyDescriptor keeps, in place, how many refusals each enforcement point made on
// each UTC day, per organization the refused calls named (empty for calls that named none):
// one row per point, day and organization in the auth partition, incremented by
// CountRefusal. A point that refuses unauthenticated or flooding calls (the inference
// proxy, the A2A gate) counts there instead of writing a ledger record per refusal, so a
// flood adds to a number and never to the rows. Core v38 creates it, with its tenant
// isolation guard, on every database, fresh or existing (coreRefusalTallyMigration); v2
// and v21 do not render it (refusalTallyRelation).
var refusalTallyDescriptor = model.EntityDescriptor{
	Kind:  "core.refusal_tally",
	Table: "refusal_tallies",
	Fields: []model.FieldSpec{
		pdecl(field("point", model.KindText, false),
			model.None("the id of an enforcement point, a fixed word: core/model/refusal.go:17, cmd/olivares/refusalcount.go:19, cmd/olivares/refusalcount.go:20")),
		pdecl(field("day", model.KindText, false),
			model.None("a UTC calendar day: core/model/refusal.go:19, core/model/refusal.go:30")),
		// Text, not a nullable id: "" is the refusals of calls that named no organization, and
		// the unique index must hold for them too (NULLs are distinct in a unique index).
		pdecl(field("organization", model.KindText, false),
			model.None("the id of the organization a refused call named, or empty: core/model/refusal.go:24")),
		field("refusals", model.KindInt, false),
	},
	Indexes: []model.IndexSpec{
		{Name: "refusal_tallies_point_day_org_uniq", Columns: []string{"tenant_id", "point", "day", "organization"}, Unique: true},
		{Name: "refusal_tallies_day", Columns: []string{"tenant_id", "day"}},
	},
}

var refusalTallyCodec = model.Codec[model.RefusalTally]{
	Base: func(e *model.RefusalTally) *model.BaseFields { return &e.BaseFields },
	Encode: func(e model.RefusalTally) (model.Record, error) {
		return model.Record{"point": e.Point, "day": e.Day, "organization": e.Organization.String(), "refusals": e.Refusals}, nil
	},
	Decode: func(b model.BaseFields, r model.Record) (model.RefusalTally, error) {
		return model.RefusalTally{BaseFields: b, Point: r.String("point"), Day: r.String("day"),
			Organization: model.TenantID(r.String("organization")), Refusals: r.Int("refusals")}, nil
	},
}

// refusalTallyRelation reports whether kind is the refusal tally relation, which v2 and v21
// keep out of their historical DDL.
func refusalTallyRelation(kind model.Kind) bool {
	return kind == refusalTallyDescriptor.Kind
}

// CountRefusal adds one refusal to point's tally of the UTC day of at for org, creating the
// row on its first refusal. Two first refusals racing on one row meet the unique index: the
// loser adds to the winner's row.
func (a *authScope) CountRefusal(ctx context.Context, point string, org model.TenantID, at model.Timestamp) error {
	if point == "" || at.IsZero() {
		return fmt.Errorf("sqlstore: a refusal needs its point and time")
	}
	day := model.RefusalDay(at.Time())
	repo := a.ts.repo(refusalTallyDescriptor)
	query := fmt.Sprintf("UPDATE %s SET refusals = refusals + 1 WHERE tenant_id = ? AND point = ? AND day = ? AND organization = ?%s",
		repo.relation(), repo.softDeleteClause())
	repo.guard(query)
	add := func() (bool, error) {
		result, err := a.ts.tx.ExecContext(ctx, a.ts.s.dia.Rebind(query), a.ts.tenant.String(), point, day, org.String())
		if err != nil {
			return false, mapWriteErr(err)
		}
		rows, err := result.RowsAffected()
		return rows > 0, err
	}
	if done, err := add(); err != nil || done {
		return err
	}
	_, err := newTypedRepo(repo, refusalTallyCodec).Create(ctx, model.RefusalTally{Point: point, Day: day, Organization: org, Refusals: 1})
	if err == nil {
		return nil
	}
	if done, again := add(); again == nil && done {
		return nil
	}
	return err
}

// RefusalTallies lists the tallies of one UTC day: at most one per point and organization.
func (a *authScope) RefusalTallies(ctx context.Context, day string) ([]model.RefusalTally, error) {
	repo := newTypedRepo(a.ts.repo(refusalTallyDescriptor), refusalTallyCodec)
	var out []model.RefusalTally
	cursor := ""
	for {
		page, next, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: "day", Op: model.OpEq, Value: day}}, Limit: 100, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if !next.HasMore {
			return out, nil
		}
		cursor = next.Cursor
	}
}

// coreRefusalTallyMigration creates the refusal tally whole: the table, its indexes and its
// tenant isolation guard, rendered by the same statements a fresh database runs, in this
// migration's one transaction with its tracking row. A database that already holds the
// relation keeps it and its rows; reconcileColumnsTx then adds only an absent nullable
// column or index.
func coreRefusalTallyMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreRefusalTallyVersion, Name: "refusal_tally", Exec: func(ctx context.Context, tx *sql.Tx) error {
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{refusalTallyDescriptor})
	}}
}
