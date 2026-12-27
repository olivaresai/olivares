// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/suspension"
)

// The server said «store up» and «healthy» with a damaged database file (a ping reads nothing).
// Every health surface repeats what the last check of the file found; what the check reported is
// for administrators only.
func TestHealthSurfacesNameADamagedDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "olivares.db")
	var st store.Store
	h := newHarnessOpts(t, func(o *api.Options) {
		inner, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: path}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = inner.Close() })
		if err := inner.System(ctx, func(sys store.SystemScope) error {
			_, err := sys.EnsureSystemTenant(ctx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		st = suspension.Guard(inner, nil) // the server's store is always guarded
		o.Store, o.Authenticator = st, auth.NewAuthenticator(st, nil)
	})
	admin := h.adminLogin()
	checker, ok := st.(interface{ CheckIntegrity(context.Context) error })
	if !ok {
		t.Fatal("the guarded store cannot check its database file")
	}
	get := func(path string) resp {
		t.Helper()
		token := ""
		if strings.HasPrefix(path, "/v1/console/") {
			token = admin
		}
		r := h.do("GET", path, token, nil, nil)
		if r.code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, r.code, r.raw)
		}
		return r
	}
	component := func(r resp) map[string]any {
		t.Helper()
		for _, c := range r.body["components"].([]any) {
			if c := c.(map[string]any); c["name"] == "store" {
				return c
			}
		}
		t.Fatalf("no store component: %s", r.raw)
		return nil
	}
	expect := func(when, storeState, database string, healthy bool) {
		t.Helper()
		for _, probe := range []string{"/readyz", "/pod-readyz"} {
			if r := get(probe); r.body["status"] != "ok" || r.body["store"] != storeState {
				t.Errorf("%s: %s = %s; want status ok, store %s", when, probe, r.raw, storeState)
			}
		}
		status := get("/status")
		c := component(status)
		db, _ := c["database"].(map[string]any)
		if db["state"] != database || (database == "unchecked") != (db["checked_at"] == nil) || db["damage"] != nil {
			t.Errorf("%s: /status names the database %v; want %s with its time and no detail", when, db, database)
		}
		if healthy != (c["status"] == "operational") || healthy != (c["reason"] == nil) || (!healthy && status.body["status"] != "degraded") {
			t.Errorf("%s: /status = %s; healthy %t", when, status.raw, healthy)
		}
		if got := get("/v1/server-info").body["database_damaged"]; (got == true) == healthy {
			t.Errorf("%s: server-info database_damaged = %v; healthy %t", when, got, healthy)
		}
		summary := get("/v1/console/health-summary").body
		detail, _ := summary["database"].(map[string]any)
		if summary["healthy"] != healthy || summary["ready"] != true || detail["state"] != database || (detail["damage"] == nil) != healthy {
			t.Errorf("%s: health summary healthy=%v ready=%v database=%v; want healthy %t and %s", when, summary["healthy"], summary["ready"], detail, healthy, database)
		}
	}
	expect("before the first check", "up", "unchecked", true)
	if err := checker.CheckIntegrity(ctx); err != nil {
		t.Fatal(err)
	}
	expect("an intact file", "up", "intact", true)

	damageDatabase(t, path)
	if err := checker.CheckIntegrity(ctx); err != nil {
		t.Fatal(err)
	}
	expect("a damaged file", "damaged", "damaged", false)

	started := time.Now()
	get("/readyz")
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("/readyz took %s: it must repeat the last result, not read the file", took)
	}
}

// damageDatabase puts zeros over one page of a table of its own in the open database at path.
func damageDatabase(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // test
	db.SetMaxOpenConns(1)
	for _, statement := range []string{
		"CREATE TABLE damaged_probe (id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
		"INSERT INTO damaged_probe (body) SELECT hex(zeroblob(400)) FROM (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 200) SELECT i FROM n)",
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	var root, size, busy, logged, moved int64
	if err := db.QueryRow("SELECT rootpage FROM sqlite_master WHERE name = 'damaged_probe'").Scan(&root); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA page_size").Scan(&size); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &moved); err != nil || busy != 0 {
		t.Fatalf("empty the write-ahead log: busy=%d, %v", busy, err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(make([]byte, size), (root-1)*size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
