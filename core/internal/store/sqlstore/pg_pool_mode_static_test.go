// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/store"
)

var (
	directQueryMethods = map[string]bool{
		"Query":           true,
		"QueryContext":    true,
		"QueryRow":        true,
		"QueryRowContext": true,
		"Exec":            true,
		"ExecContext":     true,
	}
	txPinningCalls = map[string]bool{
		"pinTxSearchPath":      true,
		"PinTxSearchPath":      true,
		"BindTenant":           true,
		"bindDirectoryTenant":  true,
		"ClearTenant":          true,
		"clearDirectoryTenant": true,
	}
	// auditReader.ListOrgs returns ErrEnumerationNotAuthoritative on Postgres
	// before BeginTx and only executes on SQLite.
	sqliteOnlyBeginTxFuncs = map[string]bool{
		"(*auditReader).ListOrgs": true,
	}
	// Non-runtime-pooler direct DDL/provisioning/diagnostic functions that never
	// execute through a transaction-mode application pooler.
	nonRuntimePoolDirectFuncs = map[string]bool{
		"ensureDatabase":                 true,
		"grantOwnerSchemaCreate":         true,
		"grantAppDML":                    true,
		"provisionRecordingPurge":        true,
		"provisionRecordingPurgeRole":    true,
		"provisionRecordingPurgeRoutine": true,
		"execAll":                        true,
		"execAllTx":                      true,
		"blockingSessions":               true,
		"listMigrationTrackingTables":    true,
		"readTrackingTable":              true,
		"withMigrationLock":              true,
	}
)

// TestNoUnqualifiedDirectPoolQueriesBypassTxSearchPathPin is a static ratchet
// ensuring runtime queries on any *sql.DB or *sql.DB-fed dialect.Querier in
// sqlstore never bypass transaction-local search_path pinning in PostgreSQL
// transaction pool mode.
func TestNoUnqualifiedDirectPoolQueriesBypassTxSearchPathPin(t *testing.T) {
	t.Parallel()

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read sqlstore directory: %v", err)
	}

	fset := token.NewFileSet()
	files := make(map[string]*ast.File)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files[name] = file
	}

	violations := findDirectPoolQueryViolations(fset, files)
	for _, v := range violations {
		t.Error(v)
	}
}

func findDirectPoolQueryViolations(fset *token.FileSet, files map[string]*ast.File) []string {
	// Index all function declarations and their *sql.DB / dialect.Querier params.
	type funcInfo struct {
		decl          *ast.FuncDecl
		name          string
		dbParams      map[string]bool
		querierParams map[string]bool
		paramTypes    []string // "db", "querier", or ""
	}
	funcsByName := make(map[string]*funcInfo)
	var allFuncs []*funcInfo

	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			fi := &funcInfo{
				decl:          fn,
				name:          formatFuncDeclName(fn),
				dbParams:      make(map[string]bool),
				querierParams: make(map[string]bool),
			}
			if fn.Type.Params != nil {
				for _, field := range fn.Type.Params.List {
					kind := classifyParamType(field.Type)
					if len(field.Names) == 0 {
						fi.paramTypes = append(fi.paramTypes, kind)
						continue
					}
					for _, id := range field.Names {
						fi.paramTypes = append(fi.paramTypes, kind)
						switch kind {
						case "db":
							fi.dbParams[id.Name] = true
						case "querier":
							fi.querierParams[id.Name] = true
						}
					}
				}
			}
			allFuncs = append(allFuncs, fi)
			if fn.Recv == nil {
				funcsByName[fi.name] = fi
			}
		}
	}

	// Propagate which dialect.Querier functions can receive an unpinned *sql.DB
	// directly or transitively (ignoring calls inside withPinnedReadOnlyQuerier
	// closures, where the callback parameter is a pinned *sql.Tx in tx mode).
	querierFedByDB := make(map[string]bool)
	changed := true
	for changed {
		changed = false
		for _, fi := range allFuncs {
			if nonRuntimePoolDirectFuncs[fi.name] {
				continue
			}
			ast.Inspect(fi.decl.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				calleeID, ok := call.Fun.(*ast.Ident)
				if !ok {
					return true
				}
				callee, ok := funcsByName[calleeID.Name]
				if !ok || len(callee.querierParams) == 0 || querierFedByDB[callee.name] {
					return true
				}
				for i, arg := range call.Args {
					if i >= len(callee.paramTypes) || callee.paramTypes[i] != "querier" {
						continue
					}
					if exprIsDB(arg, fi.dbParams) || (querierFedByDB[fi.name] && exprIsQuerier(arg, fi.querierParams)) {
						querierFedByDB[callee.name] = true
						changed = true
						break
					}
				}
				return true
			})
		}
	}

	var violations []string
	for _, fi := range allFuncs {
		if nonRuntimePoolDirectFuncs[fi.name] {
			continue
		}
		localExprs := collectLocalStringExprs(fi.decl.Body)
		checkQuerier := querierFedByDB[fi.name]

		var stack []ast.Node
		ast.Inspect(fi.decl.Body, func(n ast.Node) bool {
			if n == nil {
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
				return false
			}
			stack = append(stack, n)

			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			method := sel.Sel.Name
			isDBRecv := exprIsDB(sel.X, fi.dbParams)
			isQuerierRecv := checkQuerier && exprIsQuerier(sel.X, fi.querierParams)
			if !isDBRecv && !isQuerierRecv {
				return true
			}

			if directQueryMethods[method] {
				if isCallGuardedByTxPinOrSQLite(stack) {
					return true
				}
				sqlArg := queryArgExpr(method, call.Args)
				if sqlArg != nil && exprUsesEngineQualifiedTable(sqlArg, localExprs) {
					return true
				}
				if sqlText, ok := resolveSQLText(sqlArg, localExprs); ok && sqlUsesOnlyPGCatalogRelations(sqlText) {
					return true
				}
				pos := fset.Position(call.Pos())
				violations = append(violations, fmt.Sprintf(
					"%s:%d (%s): direct %s on *sql.DB/dialect.Querier must be per-call guarded by needsTxSearchPathPin + pinTxSearchPath, use engineQualifiedTable, or reference pg_catalog.* exclusively in every FROM/JOIN",
					pos.Filename, pos.Line, fi.name, method))
				return true
			}

			if method == "BeginTx" && isDBRecv {
				if sqliteOnlyBeginTxFuncs[fi.name] {
					return true
				}
				if beginTxHasPinInEnclosingBlock(stack) {
					return true
				}
				pos := fset.Position(call.Pos())
				violations = append(violations, fmt.Sprintf(
					"%s:%d (%s): runtime pool BeginTx must pin transaction-local search_path (pinTxSearchPath / BindTenant / ClearTenant)",
					pos.Filename, pos.Line, fi.name))
			}
			return true
		})
	}
	return violations
}

func classifyParamType(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		if sel, ok := t.X.(*ast.SelectorExpr); ok && isIdentNamed(sel.X, "sql") && sel.Sel.Name == "DB" {
			return "db"
		}
	case *ast.SelectorExpr:
		if isIdentNamed(t.X, "dialect") && t.Sel.Name == "Querier" {
			return "querier"
		}
	}
	return ""
}

func exprIsDB(expr ast.Expr, dbParams map[string]bool) bool {
	switch e := expr.(type) {
	case *ast.SelectorExpr:
		return e.Sel.Name == "db" || e.Sel.Name == "adminDB"
	case *ast.Ident:
		return dbParams[e.Name]
	}
	return false
}

func exprIsQuerier(expr ast.Expr, querierParams map[string]bool) bool {
	id, ok := expr.(*ast.Ident)
	return ok && querierParams[id.Name]
}

// isCallGuardedByTxPinOrSQLite checks per-call (using the AST ancestor stack)
// whether the current call is either:
//  1. inside the Else branch of an `if needsTxSearchPathPin(...)` whose Then
//     branch pins the transaction, OR
//  2. preceded in an enclosing block by a sibling `if needsTxSearchPathPin(...)`
//     that pins the transaction and unconditionally returns, OR
//  3. inside an `if` branch restricted to non-Postgres (SQLite) engines.
func isCallGuardedByTxPinOrSQLite(stack []ast.Node) bool {
	for i := len(stack) - 1; i >= 0; i-- {
		switch node := stack[i].(type) {
		case *ast.IfStmt:
			if i+1 < len(stack) && stack[i+1] == node.Else {
				if exprContainsCall(node.Cond, map[string]bool{"needsTxSearchPathPin": true}) &&
					stmtContainsCall(node.Body, txPinningCalls) {
					return true
				}
			}
			if i+1 < len(stack) && stack[i+1] == node.Body {
				if isNonPostgresCondition(node.Cond) {
					return true
				}
			}
		case *ast.BlockStmt:
			if i+1 >= len(stack) {
				continue
			}
			child := stack[i+1]
			for _, stmt := range node.List {
				if stmt == child {
					break
				}
				ifStmt, ok := stmt.(*ast.IfStmt)
				if !ok {
					continue
				}
				if exprContainsCall(ifStmt.Cond, map[string]bool{"needsTxSearchPathPin": true}) &&
					stmtContainsCall(ifStmt.Body, txPinningCalls) &&
					blockEndsWithReturn(ifStmt.Body) {
					return true
				}
			}
		}
	}
	return false
}

func isNonPostgresCondition(cond ast.Expr) bool {
	bin, ok := cond.(*ast.BinaryExpr)
	if !ok {
		return false
	}
	isEnginePostgres := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		return ok && isIdentNamed(sel.X, "store") && sel.Sel.Name == "EnginePostgres"
	}
	isEngineSQLite := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		return ok && isIdentNamed(sel.X, "store") && sel.Sel.Name == "EngineSQLite"
	}
	if bin.Op == token.NEQ && (isEnginePostgres(bin.X) || isEnginePostgres(bin.Y)) {
		return true
	}
	if bin.Op == token.EQL && (isEngineSQLite(bin.X) || isEngineSQLite(bin.Y)) {
		return true
	}
	return false
}

func blockEndsWithReturn(block *ast.BlockStmt) bool {
	if block == nil || len(block.List) == 0 {
		return false
	}
	_, ok := block.List[len(block.List)-1].(*ast.ReturnStmt)
	return ok
}

func beginTxHasPinInEnclosingBlock(stack []ast.Node) bool {
	for i := len(stack) - 1; i >= 0; i-- {
		block, ok := stack[i].(*ast.BlockStmt)
		if !ok {
			continue
		}
		if stmtContainsCall(block, txPinningCalls) {
			return true
		}
	}
	return false
}

func queryArgExpr(method string, args []ast.Expr) ast.Expr {
	if strings.HasSuffix(method, "Context") {
		if len(args) >= 2 {
			return args[1]
		}
		return nil
	}
	if len(args) >= 1 {
		return args[0]
	}
	return nil
}

func collectLocalStringExprs(body *ast.BlockStmt) map[string]ast.Expr {
	out := make(map[string]ast.Expr)
	ast.Inspect(body, func(n ast.Node) bool {
		switch stmt := n.(type) {
		case *ast.AssignStmt:
			if len(stmt.Lhs) == len(stmt.Rhs) {
				for i, lhs := range stmt.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						out[id.Name] = stmt.Rhs[i]
					}
				}
			}
		case *ast.ValueSpec:
			if len(stmt.Names) == len(stmt.Values) {
				for i, id := range stmt.Names {
					out[id.Name] = stmt.Values[i]
				}
			}
		}
		return true
	})
	return out
}

func exprUsesEngineQualifiedTable(expr ast.Expr, locals map[string]ast.Expr) bool {
	return exprUsesEngineQualifiedTableDepth(expr, locals, 0)
}

func exprUsesEngineQualifiedTableDepth(expr ast.Expr, locals map[string]ast.Expr, depth int) bool {
	if expr == nil || depth > 6 {
		return false
	}
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		switch v := n.(type) {
		case *ast.CallExpr:
			if id, ok := v.Fun.(*ast.Ident); ok && id.Name == "engineQualifiedTable" {
				found = true
				return false
			}
		case *ast.Ident:
			if rhs, ok := locals[v.Name]; ok && rhs != expr {
				if exprUsesEngineQualifiedTableDepth(rhs, locals, depth+1) {
					found = true
					return false
				}
			}
		}
		return !found
	})
	return found
}

// resolveSQLText extracts a static SQL skeleton from expr, preserving string
// literals and replacing dynamic concatenations with a sentinel token so
// unqualified dynamic table names after FROM/JOIN fail closed.
func resolveSQLText(expr ast.Expr, locals map[string]ast.Expr) (string, bool) {
	return resolveSQLTextDepth(expr, locals, 0)
}

func resolveSQLTextDepth(expr ast.Expr, locals map[string]ast.Expr, depth int) (string, bool) {
	if expr == nil || depth > 6 {
		return "", false
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		unq, err := strconv.Unquote(e.Value)
		if err != nil {
			return "", false
		}
		return unq, true
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		l, lok := resolveSQLTextDepth(e.X, locals, depth+1)
		r, rok := resolveSQLTextDepth(e.Y, locals, depth+1)
		if !lok && !rok {
			return "", false
		}
		if !lok {
			l = " __dynamic__ "
		}
		if !rok {
			r = " __dynamic__ "
		}
		return l + r, true
	case *ast.Ident:
		if rhs, ok := locals[e.Name]; ok && rhs != expr {
			return resolveSQLTextDepth(rhs, locals, depth+1)
		}
		return "", false
	case *ast.CallExpr:
		// Unwrap dia.Rebind(sql)
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Rebind" && len(e.Args) == 1 {
			return resolveSQLTextDepth(e.Args[0], locals, depth+1)
		}
		return "", false
	case *ast.ParenExpr:
		return resolveSQLTextDepth(e.X, locals, depth+1)
	}
	return "", false
}

var (
	cteNameRE     = regexp.MustCompile(`(?i)(?:\bWITH\s+(?:RECURSIVE\s+)?|,\s*)([a-zA-Z_][a-zA-Z0-9_]*)\s+AS\s*\(`)
	fromJoinRelRE = regexp.MustCompile(`(?i)\b(?:FROM|JOIN)\s+(\(|[a-zA-Z0-9_."$]+)`)
	extractFromRE = regexp.MustCompile(`(?i)\b(?:EXTRACT|TRIM)\s*\([^)]*\bFROM\b`)
	safeNoFromSQL = regexp.MustCompile(`(?i)^\s*(?:SELECT\s+(?:pg_catalog\.[a-zA-Z0-9_]+\s*\(|CURRENT_USER\b|CURRENT_SCHEMA\b)|SHOW\s+[a-zA-Z0-9_]+\s*$)`)
)

// sqlUsesOnlyPGCatalogRelations verifies that every FROM/JOIN target in sqlText
// (excluding subqueries and CTEs defined in the same statement) is explicitly
// qualified with pg_catalog.. Statements with no FROM/JOIN are allowed only when
// they invoke a pg_catalog.* function, CURRENT_USER, or SHOW.
func sqlUsesOnlyPGCatalogRelations(sqlText string) bool {
	cleaned := strings.TrimSpace(sqlText)
	if cleaned == "" {
		return false
	}
	// Strip EXTRACT(... FROM ...) / TRIM(... FROM ...) so their FROM is not
	// mistaken for a table clause.
	cleaned = extractFromRE.ReplaceAllString(cleaned, " ")

	ctes := make(map[string]bool)
	for _, m := range cteNameRE.FindAllStringSubmatch(cleaned, -1) {
		ctes[strings.ToLower(m[1])] = true
	}

	matches := fromJoinRelRE.FindAllStringSubmatch(cleaned, -1)
	if len(matches) == 0 {
		return safeNoFromSQL.MatchString(cleaned)
	}
	checkedAny := false
	for _, m := range matches {
		target := strings.TrimSpace(m[1])
		if target == "(" {
			// Subquery — its inner FROM/JOIN will be matched separately.
			continue
		}
		unquoted := strings.ReplaceAll(target, `"`, "")
		lower := strings.ToLower(unquoted)
		if ctes[lower] {
			continue
		}
		if !strings.HasPrefix(lower, "pg_catalog.") {
			return false
		}
		checkedAny = true
	}
	return checkedAny || safeNoFromSQL.MatchString(cleaned)
}

func formatFuncDeclName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	switch rt := fn.Recv.List[0].Type.(type) {
	case *ast.StarExpr:
		if id, ok := rt.X.(*ast.Ident); ok {
			return "(*" + id.Name + ")." + fn.Name.Name
		}
	case *ast.Ident:
		return rt.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

func isIdentNamed(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == name
}

func exprContainsCall(expr ast.Expr, names map[string]bool) bool {
	if expr == nil {
		return false
	}
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			if names[fun.Name] {
				found = true
			}
		case *ast.SelectorExpr:
			if names[fun.Sel.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

func stmtContainsCall(stmt ast.Stmt, names map[string]bool) bool {
	if stmt == nil {
		return false
	}
	found := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			if names[fun.Name] {
				found = true
			}
		case *ast.SelectorExpr:
			if names[fun.Sel.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

func TestSQLUsesOnlyPGCatalogRelations(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		sql  string
		want bool
	}{
		{
			name: "rejects unqualified pg_class despite pg_catalog function call",
			sql:  `SELECT pg_catalog.has_table_privilege(c.oid, 'SELECT') FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace`,
			want: false,
		},
		{
			name: "accepts fully pg_catalog qualified FROM and JOIN",
			sql:  `SELECT pg_catalog.has_table_privilege(c.oid, 'SELECT') FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace`,
			want: true,
		},
		{
			name: "rejects unqualified control table",
			sql:  `SELECT table_name FROM control_appendonly_scope`,
			want: false,
		},
		{
			name: "accepts pg_catalog function with no FROM",
			sql:  `SELECT pg_catalog.has_schema_privilege($1, 'USAGE')`,
			want: true,
		},
		{
			name: "accepts CTE referencing pg_catalog tables",
			sql:  `WITH r AS (SELECT oid FROM pg_catalog.pg_roles) SELECT * FROM r JOIN pg_catalog.pg_class c ON c.relowner = r.oid`,
			want: true,
		},
		{
			name: "rejects CTE referencing unqualified catalog table",
			sql:  `WITH r AS (SELECT oid FROM pg_roles) SELECT * FROM r`,
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := sqlUsesOnlyPGCatalogRelations(tc.sql); got != tc.want {
				t.Fatalf("sqlUsesOnlyPGCatalogRelations(%q) = %v, want %v", tc.sql, got, tc.want)
			}
		})
	}
}

func TestPerCallPinGuardRejectsSiblingUnguardedQuery(t *testing.T) {
	t.Parallel()

	src := `package sqlstore
import (
	"context"
	"database/sql"
	"github.com/olivaresai/olivares/core/internal/store/dialect"
)
func badMixedFunc(ctx context.Context, db *sql.DB, dia dialect.Dialect) error {
	if needsTxSearchPathPin(dia) {
		tx, _ := db.BeginTx(ctx, nil)
		_ = pinTxSearchPath(ctx, tx, dia)
		_ = tx.QueryRowContext(ctx, "SELECT 1")
	} else {
		_ = db.QueryRowContext(ctx, "SELECT id FROM orgs")
	}
	// Unguarded second query in the same function MUST be flagged.
	_, err := db.QueryContext(ctx, "SELECT pg_catalog.has_table_privilege(c.oid, 'SELECT') FROM pg_class c")
	return err
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "synthetic.go", src, 0)
	if err != nil {
		t.Fatalf("parse synthetic source: %v", err)
	}
	violations := findDirectPoolQueryViolations(fset, map[string]*ast.File{"synthetic.go": file})
	if len(violations) != 1 {
		t.Fatalf("expected exactly 1 violation for unguarded second query, got %d: %v", len(violations), violations)
	}
	if !strings.Contains(violations[0], "badMixedFunc") {
		t.Fatalf("unexpected violation message: %s", violations[0])
	}
}

func TestPinBeforeValidateForTransactionMode(t *testing.T) {
	t.Parallel()

	t.Run("no ValidateConnect leaves hook nil with zero connect-time queries", func(t *testing.T) {
		t.Parallel()
		cfg, err := pgx.ParseConfig("postgres://app:pw@127.0.0.1:6432/olivares")
		if err != nil {
			t.Fatalf("ParseConfig: %v", err)
		}
		cfg.ValidateConnect = nil
		got := pinBeforeValidateForTransactionMode(cfg, dialect.EngineSchema)
		if got.ValidateConnect != nil {
			t.Fatal("expected nil ValidateConnect in transaction mode when no prior validator exists")
		}
	})

	t.Run("existing ValidateConnect is wrapped for transaction-local pinning", func(t *testing.T) {
		t.Parallel()
		cfg, err := pgx.ParseConfig("postgres://app:pw@127.0.0.1:6432/olivares")
		if err != nil {
			t.Fatalf("ParseConfig: %v", err)
		}
		cfg.ValidateConnect = func(context.Context, *pgconn.PgConn) error { return nil }
		got := pinBeforeValidateForTransactionMode(cfg, dialect.EngineSchema)
		if got.ValidateConnect == nil {
			t.Fatal("expected wrapped ValidateConnect when prior validator is set")
		}
	})
}

func TestEngineQualifiedTableAndNeedsTxSearchPathPin(t *testing.T) {
	t.Parallel()

	pgTxDia, ok := dialect.NewForAppRoleWithPoolMode(store.EnginePostgres, dialect.DefaultAppRole, store.PGPoolModeTransaction)
	if !ok {
		t.Fatal("NewForAppRoleWithPoolMode(postgres, transaction) returned !ok")
	}
	if !needsTxSearchPathPin(pgTxDia) {
		t.Fatal("needsTxSearchPathPin(postgres, transaction) = false, want true")
	}
	if got, want := engineQualifiedTable(pgTxDia, dialect.ControlRolloutStateTable), dialect.EngineSchema+"."+dialect.ControlRolloutStateTable; got != want {
		t.Fatalf("engineQualifiedTable(postgres) = %q, want %q", got, want)
	}

	pgSessionDia, ok := dialect.NewForAppRoleWithPoolMode(store.EnginePostgres, dialect.DefaultAppRole, store.PGPoolModeSession)
	if !ok {
		t.Fatal("NewForAppRoleWithPoolMode(postgres, session) returned !ok")
	}
	if needsTxSearchPathPin(pgSessionDia) {
		t.Fatal("needsTxSearchPathPin(postgres, session) = true, want false")
	}

	sqliteDia, ok := dialect.New(store.EngineSQLite)
	if !ok {
		t.Fatal("dialect.New(sqlite) returned !ok")
	}
	if needsTxSearchPathPin(sqliteDia) {
		t.Fatal("needsTxSearchPathPin(sqlite) = true, want false")
	}
	if got, want := engineQualifiedTable(sqliteDia, dialect.ControlRolloutStateTable), dialect.ControlRolloutStateTable; got != want {
		t.Fatalf("engineQualifiedTable(sqlite) = %q, want %q", got, want)
	}
}

type stubDirectRoleDialect struct {
	dialect.Dialect
	posture     dialect.RolePosture
	postureErr  error
	identity    string
	identityErr error
}

func (s stubDirectRoleDialect) ConnRolePosture(context.Context, dialect.Querier) (dialect.RolePosture, error) {
	return s.posture, s.postureErr
}

func (s stubDirectRoleDialect) ConnRoleIdentity(context.Context, dialect.Querier) (string, error) {
	return s.identity, s.identityErr
}

func TestVerifyDirectPoolMatchesAppRole(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	appKnown := guardRoleFact{Role: "olivares_app", Known: true}

	t.Run("matches via ConnRolePosture", func(t *testing.T) {
		t.Parallel()
		dia := stubDirectRoleDialect{posture: dialect.RolePosture{Role: "olivares_app"}}
		if err := verifyDirectPoolMatchesAppRole(ctx, dia, nil, appKnown); err != nil {
			t.Fatalf("expected match, got error: %v", err)
		}
	})

	t.Run("matches via ConnRoleIdentity fallback", func(t *testing.T) {
		t.Parallel()
		dia := stubDirectRoleDialect{
			postureErr: errors.New("pg_roles revoked"),
			identity:   "olivares_app",
		}
		if err := verifyDirectPoolMatchesAppRole(ctx, dia, nil, appKnown); err != nil {
			t.Fatalf("expected identity fallback match, got error: %v", err)
		}
	})

	t.Run("refuses role mismatch fail-closed", func(t *testing.T) {
		t.Parallel()
		dia := stubDirectRoleDialect{posture: dialect.RolePosture{Role: "olivares_owner"}}
		err := verifyDirectPoolMatchesAppRole(ctx, dia, nil, appKnown)
		if err == nil {
			t.Fatal("expected refusal when direct pool role differs from app role")
		}
		if !strings.Contains(err.Error(), "olivares_owner") || !strings.Contains(err.Error(), "olivares_app") {
			t.Fatalf("error %q must name both roles for diagnosis", err.Error())
		}
		if strings.Contains(err.Error(), "postgres://") {
			t.Fatalf("error %q must not echo DSN credentials", err.Error())
		}
	})

	t.Run("refuses unknown app role fail-closed", func(t *testing.T) {
		t.Parallel()
		dia := stubDirectRoleDialect{posture: dialect.RolePosture{Role: "olivares_app"}}
		if err := verifyDirectPoolMatchesAppRole(ctx, dia, nil, guardRoleFact{}); err == nil {
			t.Fatal("expected refusal when app role identity is unknown")
		}
	})

	t.Run("refuses unreadable direct pool role fail-closed", func(t *testing.T) {
		t.Parallel()
		dia := stubDirectRoleDialect{
			postureErr:  errors.New("pg_roles revoked"),
			identityErr: errors.New("connection failed"),
		}
		if err := verifyDirectPoolMatchesAppRole(ctx, dia, nil, appKnown); err == nil {
			t.Fatal("expected refusal when direct pool role cannot be read")
		}
	})
}
