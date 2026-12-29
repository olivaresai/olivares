// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
)

var errCutRead = errors.New("fixture: the read was cut")

// cutReads is a database whose every query gives one row and then fails.
type cutReads struct{}

func (cutReads) Connect(context.Context) (driver.Conn, error) { return cutReads{}, nil }
func (cutReads) Driver() driver.Driver                        { return nil }
func (cutReads) Prepare(string) (driver.Stmt, error)          { return nil, errors.New("fixture: not used") }
func (cutReads) Close() error                                 { return nil }
func (cutReads) Begin() (driver.Tx, error)                    { return cutReads{}, nil }
func (cutReads) Commit() error                                { return nil }
func (cutReads) Rollback() error                              { return nil }
func (cutReads) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return &cutRows{}, nil
}

type cutRows struct{ given bool }

func (*cutRows) Columns() []string { return []string{"schema_name", "object_type"} }
func (*cutRows) Close() error      { return nil }
func (r *cutRows) Next(dest []driver.Value) error {
	if r.given {
		return errCutRead
	}
	r.given = true
	dest[0], dest[1] = "main", "view"
	return nil
}

// A list of objects whose read was cut is not taken for the whole list.
func TestACutReadOfADirectoryRelationIsAnError(t *testing.T) {
	db := sql.OpenDB(cutReads{})
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, _, err := inspectSQLiteCoreDirectoryRelation(t.Context(), tx, "core_users"); !errors.Is(err, errCutRead) {
		t.Fatalf("a read that was cut after one row: %v", err)
	}
}
