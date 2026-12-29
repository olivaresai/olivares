// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// defaultLimit and maxLimit bound a List page.
const (
	defaultLimit = 100
	maxLimit     = 1000
)

// genericRepo is the one CRUD/SQL-generation engine, shared by every typed core
// repository and every module GenericRepo. It is always pinned to one tenant:
// it stamps tenant_id on writes from the pinned tenant (never the caller) and
// appends the tenant predicate on every read, update and delete. There is no
// code path through it that omits the tenant scope.
type genericRepo struct {
	scope           *tenantScope
	tx              *sql.Tx
	tenant          model.TenantID
	dia             dialect.Dialect
	desc            model.EntityDescriptor
	clock           model.Clock
	audit           *auditLog // non-nil only for Audited descriptors
	debug           bool
	readOnly        bool // set in a View scope: writes are rejected
	engineQualified bool // pin closed-inventory engine relations past TEMP/search_path shadows
	// transactionStamp is present on repositories issued by tenantScope. Only the
	// explicit store.TransactionStampedGenericRepo methods consume it; ordinary
	// GenericRepo writes retain their established application-clock behavior.
	transactionStamp func() (model.Timestamp, bool)
	poison           func(error)
	// origin and writeGuard are the custodial write gate (P2 / W1). writeGuard
	// is non-nil only on a repository a tenant Scope issued; origin is ordinary
	// unless the scope built this repository for the engine's own authority
	// touch or for a bound custodial handle. See custodial_write_gate.go.
	origin     writeOrigin
	writeGuard func(scopeWriteOp, writeOrigin, model.Kind, model.ID) error
	// userRefs is the write seam (userrefseam.go): non-nil on a repository a
	// business-tenant Scope issued, it refuses a counted reference to an account
	// whose authority the transaction has not pinned.
	userRefs func(context.Context, []userReference) error
	// scanTargets, when non-nil, supplies the Scan destinations for get and List
	// in place of a scanState's own. Only policy snapshot reads install it, on a
	// value copy; the zero value keeps the established typed targets.
	scanTargets func(*scanState) []any
}

var _ store.TransactionStampedGenericRepo = (*genericRepo)(nil)

// Descriptor returns the entity's schema declaration (store.GenericRepo). The
// EntityDescriptor value carries slices (Fields, Indexes, Checks); they are
// declaration-time data owned by the registry and never mutated after boot, so
// the value copy Go makes here is the whole isolation this needs.
func (r *genericRepo) Descriptor() model.EntityDescriptor { return r.desc }

// Create stamps the base fields from the pinned tenant and inserts the row,
// allocating a fresh id.
func (r *genericRepo) Create(ctx context.Context, in model.Record) (model.Record, error) { //nolint:staticcheck // ST1016: migration code: the migration-immutability gate hashes its AST
	return r.insertWithIDAt(ctx, in, model.NewID(), r.clock.Now())
}

func (r *genericRepo) CreateAtTransactionTime(
	ctx context.Context,
	in model.Record,
) (model.Record, error) {
	if r.readOnly {
		return nil, store.ErrReadOnly
	}
	now, err := r.observedTransactionStamp()
	if err != nil {
		return nil, err
	}
	return r.insertWithIDAt(ctx, in, model.NewID(), now)
}

// CreateWithID inserts the row under exactly id after validating the operation's
// deliberately narrower identifier contract. ParseID remains permissive for
// legacy read paths; preassigned write ids must be canonical lowercase RFC 4122
// UUIDv7 values and are never silently replaced.
func (r *genericRepo) CreateWithID(
	ctx context.Context, id model.ID, in model.Record,
) (model.Record, error) {
	if r.readOnly {
		return nil, store.ErrReadOnly
	}
	if err := validateCreateID(id); err != nil {
		return nil, err
	}
	return r.insertWithIDAt(ctx, in, id, r.clock.Now())
}

func (r *genericRepo) CreateWithIDAtTransactionTime(
	ctx context.Context,
	id model.ID,
	in model.Record,
) (model.Record, error) {
	if r.readOnly {
		return nil, store.ErrReadOnly
	}
	if err := validateCreateID(id); err != nil {
		return nil, err
	}
	now, err := r.observedTransactionStamp()
	if err != nil {
		return nil, err
	}
	return r.insertWithIDAt(ctx, in, id, now)
}

// insertWithIDAt is the common stamped insert used by the ordinary and
// transaction-time create paths.
// Its callers alone choose the id: Create generates one and CreateWithID first
// proves the supplied value satisfies the strict public contract.
func (r *genericRepo) insertWithIDAt(
	ctx context.Context,
	in model.Record,
	id model.ID,
	now model.Timestamp,
) (model.Record, error) {
	if r.readOnly {
		return nil, store.ErrReadOnly
	}
	if err := r.noteWrite(id); err != nil {
		return nil, err
	}
	if r.desc.Preservation == model.PreservationAuthority {
		if r.scope == nil {
			return nil, store.ErrInvalidDescriptor
		}
		if err := r.scope.lockDisposition(ctx, dispositionChange); err != nil {
			return nil, err
		}
		if _, err := r.scope.Org(ctx); err != nil {
			return nil, err
		}
	}
	out := make(model.Record, len(in)+6)
	for _, f := range r.desc.Fields {
		out[f.Name] = redactField(f, in[f.Name])
	}
	if err := r.checkUserReferences(ctx, out); err != nil {
		return nil, err
	}
	base := model.BaseFields{
		ID:        id,
		TenantID:  r.tenant, // stamped from the scope, never the caller
		CreatedAt: now,
		UpdatedAt: now,
		Version:   1,
	}
	baseToRecord(out, base, r.desc.SoftDelete)

	cols := r.desc.AllColumns()
	args := make([]any, len(cols))
	for i, c := range cols {
		args[i] = out[c]
	}
	q := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		r.relation(), strings.Join(cols, ", "), placeholders(len(cols)))
	result, err := r.tx.ExecContext(ctx, r.dia.Rebind(q), args...)
	if err != nil {
		return nil, mapWriteErr(err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if rows != 1 {
		return nil, fmt.Errorf("insert into %s affected %d rows, want exactly one",
			r.desc.Table, rows)
	}
	if err := r.maybeAudit(ctx, "create", base.ID); err != nil {
		return nil, err
	}
	return out, nil
}

func validateCreateID(id model.ID) error {
	raw := id.String()
	if id.IsZero() {
		return store.ErrInvalidID
	}
	u, err := uuid.Parse(raw)
	if err != nil || u.String() != raw ||
		u.Version() != uuid.Version(7) || u.Variant() != uuid.RFC4122 {
		return store.ErrInvalidID
	}
	return nil
}

// Get returns the row by id within the pinned tenant, or ErrNotFound.
func (r *genericRepo) Get(ctx context.Context, id model.ID) (model.Record, error) {
	return r.get(ctx, id, false)
}

// Lock returns a row while fencing concurrent updates until the surrounding
// Mutate transaction commits. PostgreSQL needs an explicit row lock. SQLite's
// single-writer transaction is already the fence once the caller has acquired
// write authority; issuing FOR UPDATE there would be invalid SQL.
func (r *genericRepo) Lock(ctx context.Context, id model.ID) (model.Record, error) {
	if r.readOnly {
		return nil, store.ErrReadOnly
	}
	if err := r.noteLock(id); err != nil {
		return nil, err
	}
	if r.dia.Name() == store.EngineSQLite {
		// database/sql starts SQLite transactions deferred. A read alone would not
		// yet own the engine's single writer slot, so another process could update
		// the authorization fact before this transaction commits. Reserve that slot
		// through the engine-owned scope row, not through a semantic no-op UPDATE of
		// the fact itself: directory guards correctly treat every source UPDATE as a
		// write and would otherwise make a read fence require writer generation.
		// #nosec G202 -- the relation comes from dialect.ScopeTenantTable and is quoted; the SET is fixed and the runtime tenant is bound by the ? in the WHERE, not in the SET
		q := "UPDATE main." + quoteIdent(dialect.ScopeTenantTable) +
			" SET tenant_id = tenant_id WHERE tenant_id = ?"
		result, err := r.tx.ExecContext(ctx, q, r.tenant.String())
		if err != nil {
			return nil, mapWriteErr(err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if rows != 1 {
			return nil, fmt.Errorf("SQLite read fence found %d tenant scope rows, want exactly one", rows)
		}
	}
	return r.get(ctx, id, true)
}

func (r *genericRepo) get(ctx context.Context, id model.ID, lock bool) (model.Record, error) {
	cols := r.desc.AllColumns()
	q := fmt.Sprintf("SELECT %s FROM %s WHERE id = ? AND tenant_id = ?%s",
		strings.Join(cols, ", "), r.relation(), r.softDeleteClause())
	if lock {
		q += rowLockSuffix(r.dia.Name())
	}
	r.guard(q)
	st, err := newScanState(r.desc, cols)
	if err != nil {
		return nil, err
	}
	row := r.tx.QueryRowContext(ctx, r.dia.Rebind(q), id.String(), r.tenant.String())
	if err := row.Scan(r.scanDests(st)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		return nil, err
	}
	return st.record(), nil
}

// scanDests returns the destinations one get or List row scans into.
func (r *genericRepo) scanDests(st *scanState) []any {
	if r.scanTargets == nil {
		return st.dests
	}
	return r.scanTargets(st)
}

func rowLockSuffix(engine store.Engine) string {
	if engine == store.EnginePostgres {
		return " FOR UPDATE"
	}
	return ""
}

// List returns a page of rows in the pinned tenant matching q.
func (r *genericRepo) List(ctx context.Context, q model.Query) ([]model.Record, model.Page, error) {
	cols := r.desc.AllColumns()
	where, args, err := r.whereClause(q.Filters, q.IncludeDeleted)
	if err != nil {
		return nil, model.Page{}, err
	}

	orderBy, customSort, err := r.orderClause(q.Sort)
	if err != nil {
		return nil, model.Page{}, err
	}
	if q.Cursor != "" {
		// The keyset cursor is only meaningful for the default id ordering; a
		// custom sort would make "id > cursor" skip or duplicate rows.
		if customSort {
			return nil, model.Page{}, store.ErrCursorWithSort
		}
		where = append(where, "id > ?")
		args = append(args, q.Cursor)
	}

	limit := q.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}

	sqlText := fmt.Sprintf("SELECT %s FROM %s WHERE %s ORDER BY %s LIMIT %d",
		strings.Join(cols, ", "), r.relation(), strings.Join(where, " AND "), orderBy, limit+1)
	r.guard(sqlText)

	rows, err := r.tx.QueryContext(ctx, r.dia.Rebind(sqlText), args...)
	if err != nil {
		return nil, model.Page{}, err
	}
	defer rows.Close()

	// A5 (2026-10-02): the scan plan is built ONCE per query. It used to be
	// rebuilt for every row (AU2-09: 12.29 us of plan work per 64-field row,
	// vs ~79 ns with the plan hoisted). Reusing the destinations across rows is
	// safe by construction: record() materializes each row into a fresh map
	// before the next Scan overwrites the pointers, and database/sql hands
	// *[]byte destinations freshly-allocated bytes per scan (only sql.RawBytes
	// aliases, and these dests are never RawBytes).
	st, err := newScanState(r.desc, cols)
	if err != nil {
		return nil, model.Page{}, err
	}
	dests := r.scanDests(st)
	var out []model.Record
	for rows.Next() {
		if err := rows.Scan(dests...); err != nil {
			return nil, model.Page{}, err
		}
		out = append(out, st.record())
	}
	if err := rows.Err(); err != nil {
		return nil, model.Page{}, err
	}

	page := model.Page{}
	if len(out) > limit {
		out = out[:limit]
		page.HasMore = true
		if !customSort {
			page.Cursor = out[len(out)-1].String(model.ColID)
		}
	}
	return out, page, nil
}

// distinctProjectionStatement is one rendered projection: dialect-neutral text
// with "?" placeholders, its bound values in order, and the number of
// alternative arms it unions (0 when the projection carries no alternative
// group and is the single common arm).
type distinctProjectionStatement struct {
	text string
	args []any
	arms int
}

// renderDistinctProjection renders store.DistinctProjection as ONE
// parameterized statement.
//
// Without alternatives it is one arm: the distinct, ascending values of the
// declared column under the tenant predicate, the soft-delete predicate, the
// caller's ANDed filters and the optional exclusive keyset anchor, reading
// limit+1 values.
//
// With alternatives every alternative becomes its own arm carrying ALL of the
// common predicates plus the alternative's own ANDed filters, ordered and capped
// at limit+1 on its own; the arms are unioned (which deduplicates), ordered by
// the column and capped at limit+1 again. The union of the arms' first limit+1
// values contains the first limit+1 values of the ORed predicate — a value among
// the global first limit+1 is preceded by fewer than limit+1 values of any
// alternative that carries it — so the page and its lookahead are identical to
// the single ORed statement. What differs is the plan: each arm keeps its
// alternative's equality columns as leading index bounds, so the rows examined
// scale with the arms and the page instead of with every row of the confinement
// that fails the alternatives (measured on PostgreSQL, where one ORed group over
// several subjects dropped the subject bound and scanned the whole workspace
// range).
//
// It shares filterFragment with List, so every column name is validated against
// the descriptor and every value is bound; the only rendered identifiers are the
// declared column, the relation and the arm aliases.
func (r *genericRepo) renderDistinctProjection(
	p store.DistinctProjection,
) (distinctProjectionStatement, error) {
	if err := p.Validate(); err != nil {
		return distinctProjectionStatement{}, err
	}
	if _, ok := r.desc.KindOfColumn(p.Column); !ok {
		return distinctProjectionStatement{}, fmt.Errorf(
			"%w: unknown projection column %q", store.ErrUnknownEntity, p.Column,
		)
	}
	common := []string{"tenant_id = ?"}
	commonArgs := []any{r.tenant.String()}
	if r.desc.SoftDelete {
		common = append(common, "deleted_at IS NULL")
	}
	common = append(common, p.Column+" IS NOT NULL")
	for _, f := range p.Filters {
		frag, vals, err := r.filterFragment(f)
		if err != nil {
			return distinctProjectionStatement{}, err
		}
		common = append(common, frag)
		commonArgs = append(commonArgs, vals...)
	}
	if p.After != "" {
		common = append(common, p.Column+" > ?")
		commonArgs = append(commonArgs, p.After)
	}
	limit := p.Limit + 1
	arm := func(extra []string) string {
		where := append(append([]string(nil), common...), extra...)
		return fmt.Sprintf("SELECT DISTINCT %s FROM %s WHERE %s ORDER BY %s ASC LIMIT %d",
			p.Column, r.relation(), strings.Join(where, " AND "), p.Column, limit)
	}
	if len(p.AnyOf) == 0 {
		return distinctProjectionStatement{text: arm(nil), args: commonArgs}, nil
	}
	members := make([]string, 0, len(p.AnyOf))
	args := make([]any, 0, p.BoundValues())
	for index, alternative := range p.AnyOf {
		parts := make([]string, 0, len(alternative))
		args = append(args, commonArgs...)
		for _, f := range alternative {
			frag, vals, err := r.filterFragment(f)
			if err != nil {
				return distinctProjectionStatement{}, err
			}
			parts = append(parts, frag)
			args = append(args, vals...)
		}
		members = append(members, fmt.Sprintf("SELECT %s FROM (%s) AS a%d", p.Column, arm(parts), index))
	}
	text := fmt.Sprintf("%s ORDER BY %s ASC LIMIT %d", strings.Join(members, " UNION "), p.Column, limit)
	if len(args) > store.DistinctProjectionMaxBoundValues {
		// Validate already counted this with the same arithmetic; the render-time
		// check keeps the ceiling deny-closed against any future divergence.
		return distinctProjectionStatement{}, fmt.Errorf(
			"%w: %d bound values exceed %d", store.ErrInvalidProjection, len(args),
			store.DistinctProjectionMaxBoundValues,
		)
	}
	return distinctProjectionStatement{text: text, args: args, arms: len(p.AnyOf)}, nil
}

// ProjectDistinct answers store.DistinctProjector by executing the statement
// renderDistinctProjection renders: one statement per call, never one per
// value or per alternative. It reads limit+1 values to report HasMore and
// never projects NULL.
func (r *genericRepo) ProjectDistinct(
	ctx context.Context,
	p store.DistinctProjection,
) (store.DistinctPage, error) {
	statement, err := r.renderDistinctProjection(p)
	if err != nil {
		return store.DistinctPage{}, err
	}
	r.guard(statement.text)

	rows, err := r.tx.QueryContext(ctx, r.dia.Rebind(statement.text), statement.args...)
	if err != nil {
		return store.DistinctPage{}, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return store.DistinctPage{}, err
		}
		out = append(out, value)
	}
	if err := rows.Err(); err != nil {
		return store.DistinctPage{}, err
	}
	page := store.DistinctPage{Values: out}
	if len(out) > p.Limit {
		page.Values = out[:p.Limit]
		page.HasMore = true
	}
	return page, nil
}

var _ store.DistinctProjector = (*genericRepo)(nil)

// Update modifies a row, enforcing optimistic concurrency. The record must
// carry id and version.
func (r *genericRepo) Update(ctx context.Context, in model.Record) (model.Record, error) {
	return r.updateAt(ctx, in, r.clock.Now())
}

func (r *genericRepo) UpdateAtTransactionTime(
	ctx context.Context,
	in model.Record,
) (model.Record, error) {
	if r.readOnly {
		return nil, store.ErrReadOnly
	}
	now, err := r.observedTransactionStamp()
	if err != nil {
		return nil, err
	}
	return r.updateAt(ctx, in, now)
}

func (r *genericRepo) updateAt(
	ctx context.Context,
	in model.Record,
	now model.Timestamp,
) (model.Record, error) {
	if r.readOnly {
		return nil, store.ErrReadOnly
	}
	if r.desc.AppendOnly {
		return nil, store.ErrAppendOnly
	}
	id := model.ID(in.String(model.ColID))
	version := in.Int(model.ColVersion)
	if id.IsZero() {
		return nil, store.ErrNotFound
	}
	if err := r.noteWrite(id); err != nil {
		return nil, err
	}
	if err := r.checkDisposition(ctx, id, in); err != nil {
		r.noteDispositionFailure(err)
		return nil, err
	}
	if err := r.checkChangedUserReferences(ctx, id, in); err != nil {
		return nil, err
	}
	set := make([]string, 0, len(r.desc.Fields)+2)
	args := make([]any, 0, len(r.desc.Fields)+5)
	for _, f := range r.desc.Fields {
		set = append(set, f.Name+" = ?")
		args = append(args, redactField(f, in[f.Name]))
	}
	set = append(set, "updated_at = ?", "version = version + 1")
	args = append(args, now.String())
	args = append(args, id.String(), r.tenant.String(), version)

	q := fmt.Sprintf("UPDATE %s SET %s WHERE id = ? AND tenant_id = ? AND version = ?%s",
		r.relation(), strings.Join(set, ", "), r.softDeleteClause())
	r.guard(q)
	res, err := r.tx.ExecContext(ctx, r.dia.Rebind(q), args...)
	if err != nil {
		return nil, mapWriteErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		// Distinguish a missing/other-tenant row from a stale version.
		if _, gerr := r.Get(ctx, id); errors.Is(gerr, store.ErrNotFound) {
			return nil, store.ErrNotFound
		}
		return nil, store.ErrConflict
	}
	if err := r.maybeAudit(ctx, "update", id); err != nil {
		return nil, err
	}
	return r.Get(ctx, id)
}

// Delete soft-deletes (or hard-deletes) a row in the pinned tenant.
func (r *genericRepo) Delete(ctx context.Context, id model.ID) error {
	if r.readOnly {
		return store.ErrReadOnly
	}
	if r.desc.AppendOnly {
		return store.ErrAppendOnly
	}
	if err := r.noteWrite(id); err != nil {
		return err
	}
	if err := r.CheckDelete(ctx, id); err != nil {
		r.noteDispositionFailure(err)
		return err
	}
	var q string
	var args []any
	if r.desc.SoftDelete {
		now := r.clock.Now()
		q = fmt.Sprintf(
			"UPDATE %s SET deleted_at = ?, updated_at = ?, version = version + 1"+
				" WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL",
			r.relation(),
		)
		args = []any{now.String(), now.String(), id.String(), r.tenant.String()}
	} else {
		q = fmt.Sprintf("DELETE FROM %s WHERE id = ? AND tenant_id = ?", r.relation())
		args = []any{id.String(), r.tenant.String()}
	}
	r.guard(q)
	res, err := r.tx.ExecContext(ctx, r.dia.Rebind(q), args...)
	if err != nil {
		return mapWriteErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return r.maybeAudit(ctx, "delete", id)
}

func (r *genericRepo) observedTransactionStamp() (model.Timestamp, error) {
	if r.transactionStamp != nil {
		if now, observed := r.transactionStamp(); observed {
			return now, nil
		}
	}
	return model.Timestamp{}, store.ErrTransactionTimeNotObserved
}

// softDeleteClause restricts reads/updates to live rows for soft-deletable
// entities.
func (r *genericRepo) softDeleteClause() string {
	if r.desc.SoftDelete {
		return " AND deleted_at IS NULL"
	}
	return ""
}

func (r *genericRepo) relation() string {
	if r.engineQualified {
		return directoryWriterRelation(r.dia, r.desc.Table)
	}
	return r.desc.Table
}

// whereClause renders the predicates of a read of this tenant's rows, to be joined with AND,
// and their bound values.
func (r *genericRepo) whereClause(filters []model.Filter, includeDeleted bool) ([]string, []any, error) {
	where, args := []string{"tenant_id = ?"}, []any{r.tenant.String()}
	if !includeDeleted && r.desc.SoftDelete {
		where = append(where, "deleted_at IS NULL")
	}
	for _, f := range filters {
		frag, vals, err := r.filterFragment(f)
		if err != nil {
			return nil, nil, err
		}
		where = append(where, frag)
		args = append(args, vals...)
	}
	return where, args, nil
}

// filterFragment renders one validated filter predicate and returns its bound
// value. An unknown column or operator is rejected (column-name injection
// guard).
func (r *genericRepo) filterFragment(f model.Filter) (string, []any, error) {
	kind, ok := r.desc.KindOfColumn(f.Column)
	if !ok {
		return "", nil, fmt.Errorf("%w: unknown filter column %q", store.ErrUnknownEntity, f.Column)
	}
	// OpEqOrUnset renders "= ? OR IS NULL", plus "OR = ''" for a text column,
	// because an unset ID reaches TEXT storage as the empty string while a
	// nullable UUID column stores NULL (codec_helpers encOptID). Rendering both
	// keeps the predicate correct across the two encodings a lineage column may
	// legitimately use, and it stays in SQL so the keyset page stays honest.
	if f.Op == model.OpIn {
		frag, vals, err := inFragment(f)
		if err != nil {
			return "", nil, err
		}
		return frag, vals, nil
	}
	if f.Op == model.OpEqOrUnset {
		frag := "(" + f.Column + " = ? OR " + f.Column + " IS NULL"
		if kind == model.KindText {
			frag += " OR " + f.Column + " = ''"
		}
		return frag + ")", []any{f.Value}, nil
	}
	// OpUnsetOrGt renders "IS NULL OR > ?": an optional deadline that is absent
	// ("never") or still ahead of the bound instant. Like OpEqOrUnset it stays in
	// SQL so Limit, HasMore and keyset anchors keep their meaning.
	if f.Op == model.OpUnsetOrGt {
		return "(" + f.Column + " IS NULL OR " + f.Column + " > ?)", []any{f.Value}, nil
	}
	if f.Op == model.OpIsNull {
		return f.Column + " IS NULL", nil, nil
	}
	if f.Op == model.OpNotNull {
		return f.Column + " IS NOT NULL", nil, nil
	}
	var op string
	switch f.Op {
	case model.OpEq:
		op = "="
	case model.OpNe:
		op = "<>"
	case model.OpLt:
		op = "<"
	case model.OpLte:
		op = "<="
	case model.OpGt:
		op = ">"
	case model.OpGte:
		op = ">="
	case model.OpLike:
		op = "LIKE ? ESCAPE '\\'"
	case model.OpLikeFold:
		pattern, ok := f.Value.(string)
		if !ok {
			return "", nil, fmt.Errorf("invalid pattern type %T for column %q", f.Value, f.Column)
		}
		if r.dia.Name() == store.EngineSQLite {
			return f.Column + " LIKE ? ESCAPE '\\'", []any{pattern}, nil // its LIKE ignores the case of A to Z
		}
		// The "C" collation lowers A to Z only, so the pattern is lowered the same way.
		lowered := strings.Map(func(c rune) rune {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			return c
		}, pattern)
		return "lower(" + f.Column + ` COLLATE "C") LIKE ? ESCAPE '\'`, []any{lowered}, nil
	default:
		return "", nil, fmt.Errorf("invalid filter operator %q", f.Op)
	}
	if f.Op == model.OpLike {
		return f.Column + " " + op, []any{f.Value}, nil
	}
	return f.Column + " " + op + " ?", []any{f.Value}, nil
}

// inFragment renders "col IN (?, ?, ...)" binding each element as its own
// placeholder. The set must be non-empty and scalar; interpolation is never
// involved, so an id that happens to contain SQL text binds as a value.
func inFragment(f model.Filter) (string, []any, error) {
	var vals []any
	switch set := f.Value.(type) {
	case []string:
		vals = make([]any, len(set))
		for i, v := range set {
			vals[i] = v
		}
	case []model.ID:
		vals = make([]any, len(set))
		for i, v := range set {
			vals[i] = string(v)
		}
	case []any:
		vals = set
	default:
		return "", nil, fmt.Errorf("invalid IN set type %T for column %q", f.Value, f.Column)
	}
	if len(vals) == 0 {
		return "", nil, fmt.Errorf("invalid IN set for column %q: empty", f.Column)
	}
	for i, v := range vals {
		switch v.(type) {
		case string, int64, int, float64, bool:
		default:
			return "", nil, fmt.Errorf("invalid IN set element %d of column %q: %T is not a scalar", i, f.Column, v)
		}
	}
	return f.Column + " IN (" + strings.TrimRight(strings.Repeat("?, ", len(vals)), ", ") + ")", vals, nil
}

// orderClause renders the ORDER BY, always ending with id as the stable
// tiebreaker. customSort reports whether the caller supplied any sort term
// (which disables the id keyset cursor).
func (r *genericRepo) orderClause(sorts []model.Sort) (string, bool, error) {
	var terms []string
	hasExplicitID := false
	for _, s := range sorts {
		if _, ok := r.desc.KindOfColumn(s.Column); !ok {
			return "", false, fmt.Errorf("%w: unknown sort column %q", store.ErrUnknownEntity, s.Column)
		}
		dir := "ASC"
		if s.Desc {
			dir = "DESC"
		}
		terms = append(terms, s.Column+" "+dir)
		if s.Column == model.ColID {
			hasExplicitID = true
		}
	}
	custom := len(terms) > 0
	// An explicit id term is already a total, stable tiebreaker. Appending the
	// opposite implicit direction would be redundant semantically and can force a
	// temporary sort instead of an exact reverse index scan.
	if !hasExplicitID {
		terms = append(terms, "id ASC")
	}
	return strings.Join(terms, ", "), custom, nil
}

// guard panics in debug builds if a generated statement against a tenant table
// lacks a tenant predicate — a tripwire for any future code path that forgets
// to scope. It is a no-op in production builds.
func (r *genericRepo) guard(query string) {
	if r.debug && !strings.Contains(query, "tenant_id") {
		panic("sqlstore: tenant-table statement without tenant predicate: " + query)
	}
}

// maybeAudit emits an audit event for a mutation when the descriptor is Audited.
func (r *genericRepo) maybeAudit(ctx context.Context, verb string, id model.ID) error {
	if !r.desc.Audited || r.audit == nil {
		return nil
	}
	_, err := r.audit.Append(ctx, model.AuditDraft{
		Actor:      model.ActorSystem,
		ActorKind:  model.ActorSystem,
		Action:     string(r.desc.Kind.Name()) + "." + verb,
		TargetKind: r.desc.Kind,
		TargetID:   id,
	})
	return err
}

// redactField enforces FieldSpec.Redact on the write path (docs/SECURITY-HARDENING.md, minimal
// data): a field DECLARED sensitive is never persisted raw. The engine replaces
// the value with a one-way SHA-256 digest — a stable token that still supports
// deduplication/correlation but cannot disclose the original. This is the
// engine-level defense-in-depth backstop: even if a connector/module forgets to
// scrub a Redact field in its handler, the store guarantees the raw value never
// lands. A nil/empty value is left untouched (NULL stays NULL). Only KindText/
// KindBytes carry Redact (the registry rejects it elsewhere), so v is a string or
// []byte. A module that needs a usable, partially-scrubbed value must scrub it in
// its handler and NOT set Redact — Redact means "store only a hash".
func redactField(f model.FieldSpec, v any) any {
	if !f.Redact {
		return v
	}
	switch x := v.(type) {
	case string:
		if x == "" {
			return x
		}
		sum := sha256.Sum256([]byte(x))
		return "sha256:" + hex.EncodeToString(sum[:])
	case []byte:
		if len(x) == 0 {
			return x
		}
		sum := sha256.Sum256(x)
		return sum[:]
	default:
		return v // nil or NULL: nothing to redact
	}
}

// placeholders returns "?, ?, …" with n placeholders.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?, ", n-1) + "?"
}

// mapWriteErr maps a driver write error to a store sentinel where recognizable
// (a unique-constraint violation becomes ErrConflict; a backend-availability
// failure becomes ErrStoreUnavailable), else returns it as-is.
func mapWriteErr(err error) error {
	if err == nil {
		return nil
	}
	// Availability first: a lost connection is never a constraint, and
	// its text must not fall through the substring matches below. Multi-%w so
	// the ORIGINAL chain (driver.ErrBadConn, net.Error, context deadlines) stays
	// matchable with errors.Is — existing consumers depend on it (round-3 item 3).
	if isBackendUnavailable(err) {
		return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, err)
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate"):
		return fmt.Errorf("%w: %v", store.ErrConflict, err)
	case strings.Contains(msg, "append-only"):
		return fmt.Errorf("%w: %v", store.ErrAppendOnly, err)
	case strings.Contains(msg, "tenant scope violation"):
		return fmt.Errorf("%w: %v", store.ErrTenantViolation, err)
	default:
		return err
	}
}

// isBackendUnavailable reports a connection-level failure at the SQL boundary
// (review P2): the database is unreachable, as opposed to it rejecting a
// statement. Covered shapes: database/sql's driver.ErrBadConn, a Postgres
// SQLSTATE class-08 "Connection Exception", and transport errors implementing
// net.Error (dial/reset/timeout, which pgx surfaces as *net.OpError).
// Constraint, serialization and ordinary statement failures deliberately do
// NOT match — they stay write faults.
func isBackendUnavailable(err error) bool {
	if errors.Is(err, driver.ErrBadConn) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return strings.HasPrefix(pgErr.Code, "08")
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

// wrapUnavailableErr wraps err in store.ErrStoreUnavailable when it is a
// backend-availability failure (the twin of mapWriteErr's first case, applied
// to reads and to sqlStore.Mutate's own SQL returns); any other error passes
// through untouched, and an already-wrapped error is not double-wrapped.
// Multi-%w keeps the original chain matchable (round-3 item 3).
func wrapUnavailableErr(err error) error {
	if err == nil || errors.Is(err, store.ErrStoreUnavailable) || !isBackendUnavailable(err) {
		return err
	}
	return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, err)
}

// isPoolResetErr reports that the pooled connection under a store transaction
// was ended before the transaction could start: pgx's closed-connection error
// (pgconn.ErrConnClosed, reached through its unexported connLockError), which
// database/sql does not retry, and the 57Pxx session-ending codes a restart,
// failover, idle-session timeout or administrator termination delivers to the
// first request on that connection. 57014 query_canceled is
// statement-level and stays a write fault. 57P04 (database dropped) is not a
// reset: a retry cannot succeed against a database that no longer exists.
//
// It is a separate function from isBackendUnavailable on purpose: that one is
// fingerprinted by the migration-immutability gate (scripts/check-migration-hashes.py),
// and changing it would rewrite the hash of every migration constructor.
func isPoolResetErr(err error) bool {
	if errors.Is(err, pgconn.ErrConnClosed) {
		return true
	}
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "57P") && pgErr.Code != "57P04"
}

// wrapBeginErr wraps a failure to start a store transaction (BeginTx, and the
// tenant binding that opens it, on the request-path entry points: View, Mutate,
// the selective envelopes, System, the audit reader and rollout transitions) in
// store.ErrStoreUnavailable, which is where the first request after a pool
// reset fails: measured on PostgreSQL 16, pgx's "conn closed" comes
// out of BeginTx itself. A failure on a later statement of an open transaction
// keeps the wrapUnavailableErr rule. Every other error takes that rule
// unchanged.
func wrapBeginErr(err error) error {
	if err != nil && isPoolResetErr(err) && !errors.Is(err, store.ErrStoreUnavailable) {
		return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, err)
	}
	return wrapUnavailableErr(err)
}

// viewBeginErr classifies a failure to start a read transaction. Once the
// caller's own context is done, database/sql returns ctx.Err(), and
// context.DeadlineExceeded satisfies net.Error, so wrapBeginErr would report a
// caller's deadline as a database outage. That is a caller fault: it stays
// unwrapped (the regression review). Mutate keeps wrapBeginErr unchanged: it already
// reported a caller's deadline as unavailable before the regression, and that
// published answer is not changed here. System and the audit reader's reads,
// request-path entries too, use this one.
func viewBeginErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	return wrapBeginErr(wrapSQLiteBusyErr(err))
}

// isSQLiteBusyErr reports that SQLite refused a statement because another
// connection holds the database: SQLITE_BUSY (5) after busy_timeout ran out, or
// SQLITE_LOCKED (6). Either way the store could not answer, which says nothing
// about the data. The driver's error carries the result code (modernc's
// *sqlite.Error); the extended codes keep the primary one in the low byte. The
// text is the fallback for a chain that was flattened to a string on the way up.
//
// It is separate from isBackendUnavailable on purpose, for the reason
// isPoolResetErr gives: that function is fingerprinted by the migration gate.
func isSQLiteBusyErr(err error) bool {
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		if c := coded.Code() & 0xff; c == 5 || c == 6 {
			return true
		}
	}
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") || strings.Contains(msg, "database is locked")
}

// wrapSQLiteBusyErr marks a busy-database error as store.ErrStoreUnavailable,
// keeping the original chain matchable (multi-%w, as wrapUnavailableErr does).
// It is applied where a READ view starts or runs, where a busy writer only means
// "try again" and nothing was decided or written. Every other error passes
// through untouched, and an already-wrapped error is not double-wrapped.
func wrapSQLiteBusyErr(err error) error {
	if err == nil || errors.Is(err, store.ErrStoreUnavailable) || !isSQLiteBusyErr(err) {
		return err
	}
	return fmt.Errorf("%w: %w", store.ErrStoreUnavailable, err)
}

func (r *genericRepo) CheckDelete(ctx context.Context, id model.ID) error {
	if r.readOnly {
		return store.ErrReadOnly
	}
	if r.desc.AppendOnly {
		return store.ErrAppendOnly
	}
	return r.checkDisposition(ctx, id, nil)
}

func (r *genericRepo) checkDisposition(ctx context.Context, id model.ID, next model.Record) error {
	if r.scope == nil {
		return store.ErrUnknownEntity
	}
	d, registered := r.scope.s.reg.lookup(r.desc.Kind)
	if !registered || d.Table != r.desc.Table {
		return store.ErrUnknownEntity
	}
	switch d.Preservation {
	case model.PreservationOrdinary:
		return nil
	case model.PreservationMaterial, model.PreservationAuthority:
	default:
		return store.ErrInvalidDescriptor
	}
	mode := dispositionAct
	if d.Preservation == model.PreservationAuthority {
		mode = dispositionChange
	}
	if err := r.scope.lockDisposition(ctx, mode); err != nil {
		return err
	}
	old, err := r.get(ctx, id, true)
	if err != nil {
		return err
	}
	// A hold keeps what is stored. An update that replaces no stored value destroys
	// nothing, so no hold is asked: what comes after a hold is still recorded.
	if next != nil && d.Preservation == model.PreservationMaterial &&
		(len(d.Replaces(old, next)) == 0 || d.PreservesMaterialOnUpdate != nil && d.PreservesMaterialOnUpdate(old, next)) {
		return nil
	}
	policy := r.scope.s.reg.disposition
	if policy == nil {
		return fmt.Errorf("%w: missing disposition authority", store.ErrInvalidDescriptor)
	}
	return policy.CheckDisposition(ctx, r.scope, d.Kind, old, next)
}

func (r *genericRepo) noteDispositionFailure(err error) {
	if errors.Is(err, errRetryWithDispositionLock) {
		return
	}
	if r.scope != nil && r.scope.dispositionFault == nil {
		r.scope.dispositionFault = err
	}
}

func (r *genericRepo) CheckReplacement(ctx context.Context, next model.Record) error {
	if r.readOnly {
		return store.ErrReadOnly
	}
	if r.desc.AppendOnly {
		return store.ErrAppendOnly
	}
	return r.checkDisposition(ctx, model.ID(next.String(model.ColID)), next)
}
