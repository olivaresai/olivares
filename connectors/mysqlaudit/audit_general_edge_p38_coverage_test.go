// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mysqlaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p38MySQLSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p38MySQLSink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := o.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestMySQLAuditOpenValidationAndDescriptorP38(t *testing.T) {
	if d := New().Descriptor(); d.Name != Name || d.Type != sdk.TypeSource || d.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", d)
	}

	t.Run("missing log_path rejected", func(t *testing.T) {
		s := New()
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"log_path": "  "}})
		if err == nil || !strings.Contains(err.Error(), "log_path is required") {
			t.Fatalf("err = %v, want log_path is required", err)
		}
	})

	t.Run("unsupported format rejected", func(t *testing.T) {
		s := New()
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"log_path": "/tmp/audit.log",
			"format":   "xml_log",
		}})
		if err == nil || !strings.Contains(err.Error(), "unsupported format") {
			t.Fatalf("err = %v, want unsupported format", err)
		}
	})

	t.Run("valid format normalized and Close returns nil", func(t *testing.T) {
		s := New()
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"log_path":        "/tmp/audit.log",
			"format":          " GENERAL_LOG ",
			"follow":          "false",
			"shared_accounts": "app_pool,svc@10.0.0.1",
		}})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if s.format != formatGeneralLog || s.follow {
			t.Errorf("format=%q follow=%v, want general_log/false", s.format, s.follow)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
}

func TestMySQLAuditGatherMariaDBAndGeneralLogP38(t *testing.T) {
	t.Run("mariadb_audit covers table ops, queries with commas, shared accounts, and skips", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "mariadb.log")
		content := strings.Join([]string{
			"not-enough-commas",
			"20260701 10:00:00,db01,alice,10.0.0.5,1,10,CONNECT,sales,,0",
			"20260701 10:00:01,db01,,10.0.0.5,1,11,READ,sales,orders,0",
			"bad-ts,db01,alice,10.0.0.5,1,12,READ,sales,orders,0",
			"20260701 10:00:02,db01,alice,10.0.0.5,1,13,READ,sales,`orders`,0",
			"20260701 10:00:03,db01,pool_svc,,1,14,DROP,,temp_tbl,0",
			"20260701 10:00:04,db01,alice,10.0.0.5,1,15,QUERY_DML,sales,'INSERT INTO orders (a, b) VALUES (1, 2)',0",
			"20260701 10:00:05,db01,alice,10.0.0.5,1,16,QUERY_DML,,'SELECT 1',0",
			"20260701 10:00:06,db01,alice,10.0.0.5,1,17,READ,sales,``,0",
		}, "\n") + "\n"
		if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write log: %v", err)
		}

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"log_path":        logPath,
			"format":          formatMariaDBAudit,
			"follow":          "false",
			"shared_accounts": "pool_svc",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}

		sink := &p38MySQLSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.edges) != 3 {
			t.Fatalf("edges = %d, want 3 (%+v)", len(sink.edges), sink.edges)
		}

		// Edge 0: TABLE READ on sales.orders
		if sink.edges[0].OriginRef != "alice@10.0.0.5" || sink.edges[0].ResourceKind != "mysql.table" || sink.edges[0].ResourceRef != "sales.orders" || sink.edges[0].Mode != model.ModeRead {
			t.Errorf("edge[0] = %+v", sink.edges[0])
		}
		// Edge 1: TABLE DROP on temp_tbl (no db, no host, shared account -> approximate)
		if sink.edges[1].OriginRef != "pool_svc" || sink.edges[1].ResourceRef != "temp_tbl" || sink.edges[1].Mode != model.ModeWrite || sink.edges[1].Confidence != model.ConfidenceApproximate {
			t.Errorf("edge[1] = %+v", sink.edges[1])
		}
		// Edge 2: QUERY_DML INSERT on sales
		if sink.edges[2].ResourceKind != "mysql.database" || sink.edges[2].ResourceRef != "sales" || sink.edges[2].Mode != model.ModeWrite || sink.edges[2].ToolRef != "INSERT" {
			t.Errorf("edge[2] = %+v", sink.edges[2])
		}
	})

	t.Run("general_log session state machine with Connect, Init DB, USE, Change user, Quit", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "general.log")
		content := strings.Join([]string{
			"/usr/sbin/mysqld, Version: 8.0.36. started with:",
			"2026-07-01T10:00:00.000000Z\t7 Query\tSELECT 1", // unattributed before Connect
			"2026-07-01T10:00:01.000000Z\t7 Connect\tbob@10.0.0.8 on  using SSL/TLS",
			"2026-07-01T10:00:02.000000Z\t7 Query\tSELECT 1", // no db yet
			"2026-07-01T10:00:03.000000Z\t7 Init DB\tanalytics",
			"2026-07-01T10:00:04.000000Z\t7 Query\tSELECT * FROM metrics",
			"  WHERE id = 1", // continuation line ignored
			"2026-07-01T10:00:05.000000Z\t7 Query\tUSE `billing`;",
			"2026-07-01T10:00:06.000000Z\t7 Query\tUPDATE invoices SET paid = 1",
			"2026-07-01T10:00:07.000000Z\t7 Change user\tcarol@10.0.0.9 on hr",
			"2026-07-01T10:00:08.000000Z\t7 Query\tSET @x = 1",
			"2026-07-01T10:00:09.000000Z\t7 Quit",
			"2026-07-01T10:00:10.000000Z\t7 Query\tSELECT * FROM employees", // after Quit -> dropped
		}, "\n") + "\n"
		if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write general log: %v", err)
		}

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"log_path": logPath,
			"format":   formatGeneralLog,
			"follow":   "false",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}

		sink := &p38MySQLSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.edges) != 3 {
			t.Fatalf("edges = %d, want 3 (%+v)", len(sink.edges), sink.edges)
		}
		if sink.edges[0].OriginRef != "bob@10.0.0.8" || sink.edges[0].ResourceRef != "analytics" || sink.edges[0].Mode != model.ModeRead {
			t.Errorf("edge[0] = %+v", sink.edges[0])
		}
		if sink.edges[1].OriginRef != "bob@10.0.0.8" || sink.edges[1].ResourceRef != "billing" || sink.edges[1].Mode != model.ModeWrite {
			t.Errorf("edge[1] = %+v", sink.edges[1])
		}
		if sink.edges[2].OriginRef != "carol@10.0.0.9" || sink.edges[2].ResourceRef != "hr" || sink.edges[2].Mode != model.ModeUnknown || sink.edges[2].ToolRef != "SET" {
			t.Errorf("edge[2] = %+v", sink.edges[2])
		}

		// Sink error propagates.
		wantErr := errors.New("emit failed")
		if err := s.Gather(context.Background(), &p38MySQLSink{err: wantErr}); !errors.Is(err, wantErr) {
			t.Errorf("Gather err = %v, want %v", err, wantErr)
		}
	})
}

func TestMySQLAuditParseHelpersEdgeCasesP38(t *testing.T) {
	// classifyVerb: non-ASCII, unrecognized, read, write, unknown known verb.
	verbCases := []struct {
		sql      string
		wantMode model.AccessMode
		wantVerb string
	}{
		{"'SELECT id FROM t'", model.ModeRead, "SELECT"},
		{"DESCRIBE users", model.ModeRead, "DESCRIBE"},
		{"TRUNCATE TABLE logs", model.ModeWrite, "TRUNCATE"},
		{"GRANT SELECT ON db.* TO u", model.ModeWrite, "GRANT"},
		{"COMMIT", model.ModeUnknown, "COMMIT"},
		{"FOOBAR something", model.ModeUnknown, "QUERY"},
		{"\u00f1SELECT 1", model.ModeUnknown, "QUERY"},
	}
	for _, tc := range verbCases {
		m, v := classifyVerb(tc.sql)
		if m != tc.wantMode || v != tc.wantVerb {
			t.Errorf("classifyVerb(%q) = (%q, %q), want (%q, %q)", tc.sql, m, v, tc.wantMode, tc.wantVerb)
		}
	}

	// parseConnectArg edge cases
	if u, db := parseConnectArg("onlyuser@host"); u != "onlyuser@host" || db != "" {
		t.Errorf("parseConnectArg(no on) = (%q, %q)", u, db)
	}
	if u, db := parseConnectArg(""); u != "" || db != "" {
		t.Errorf("parseConnectArg(empty) = (%q, %q)", u, db)
	}

	// dbFromUse edge cases
	if db, ok := dbFromUse("USE"); !ok || db != "" {
		t.Errorf("dbFromUse(USE) = (%q, %v)", db, ok)
	}
	if db, ok := dbFromUse("SELECT 1"); ok || db != "" {
		t.Errorf("dbFromUse(SELECT) = (%q, %v)", db, ok)
	}

	// firstWord and userOf
	if got := firstWord("select(1)"); got != "SELECT" {
		t.Errorf("firstWord = %q, want SELECT", got)
	}
	if got := userOf("plainuser"); got != "plainuser" {
		t.Errorf("userOf(plain) = %q, want plainuser", got)
	}
	if got := userOf("alice@10.0.0.1"); got != "alice" {
		t.Errorf("userOf(alice@10.0.0.1) = %q, want alice", got)
	}
}
