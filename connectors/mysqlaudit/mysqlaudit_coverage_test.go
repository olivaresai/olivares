// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mysqlaudit

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestMySQLAuditDescriptorOpenCloseCoverage(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Errorf("unexpected Descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) != 4 {
		t.Errorf("ConfigFields len = %d, want 4", len(desc.ConfigFields))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}

	t.Run("missing log_path", func(t *testing.T) {
		err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{}})
		if err == nil || !strings.Contains(err.Error(), "log_path is required") {
			t.Fatalf("Open() = %v, want log_path required error", err)
		}
	})

	t.Run("unsupported format", func(t *testing.T) {
		err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
			"log_path": "/tmp/audit.log",
			"format":   "xml_log",
		}})
		if err == nil || !strings.Contains(err.Error(), "unsupported format") {
			t.Fatalf("Open() = %v, want unsupported format error", err)
		}
	})

	t.Run("case-insensitive general_log format and follow false", func(t *testing.T) {
		src := New()
		err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"log_path":        "/tmp/general.log",
			"format":          " GENERAL_LOG ",
			"follow":          "false",
			"shared_accounts": "pooled_user",
		}})
		if err != nil {
			t.Fatalf("Open() = %v", err)
		}
		if src.format != formatGeneralLog || src.follow {
			t.Errorf("format=%q follow=%v, want %q / false", src.format, src.follow, formatGeneralLog)
		}
	})
}

func TestMySQLAuditParseHelpersEdgeCasesCoverage(t *testing.T) {
	t.Run("parseAuditLine malformed inputs", func(t *testing.T) {
		bad := []string{
			"",
			"too,few,commas",
			"20260603 10:23:45,srv,usr,host,1,2,READ,db,no_retcode_comma",
		}
		for _, line := range bad {
			if _, ok := parseAuditLine(line); ok {
				t.Errorf("parseAuditLine(%q) = ok, want false", line)
			}
		}
	})

	t.Run("parseGeneralLine edge cases", func(t *testing.T) {
		// Valid 2-column Quit line (no argument column).
		e, ok := parseGeneralLine("2026-06-03T10:23:45Z\t42 Quit")
		if !ok || e.connID != "42" || e.command != "Quit" || e.argument != "" {
			t.Errorf("parseGeneralLine(Quit) = (%+v, %v)", e, ok)
		}
		// Malformed lines.
		bad := []string{
			"no-tabs-here",
			"not-a-timestamp\t42 Query\tSELECT 1",
			"2026-06-03T10:23:45Z\t42NoSpace\tSELECT 1",
		}
		for _, line := range bad {
			if _, ok := parseGeneralLine(line); ok {
				t.Errorf("parseGeneralLine(%q) = ok, want false", line)
			}
		}
	})

	t.Run("parseConnectArg empty and whitespace", func(t *testing.T) {
		if uh, db := parseConnectArg("   "); uh != "" || db != "" {
			t.Errorf("parseConnectArg(spaces) = (%q, %q), want empty", uh, db)
		}
	})

	t.Run("dbFromUse edge cases", func(t *testing.T) {
		if db, ok := dbFromUse("USE"); !ok || db != "" {
			t.Errorf("dbFromUse(USE) = (%q, %v), want (\"\", true)", db, ok)
		}
		if db, ok := dbFromUse("'USE `salesdb`;'"); !ok || db != "salesdb" {
			t.Errorf("dbFromUse(quoted) = (%q, %v), want (salesdb, true)", db, ok)
		}
	})

	t.Run("firstWord delimiters", func(t *testing.T) {
		cases := map[string]string{
			"select\t1": "SELECT",
			"insert\n2": "INSERT",
			"call(1)":   "CALL",
			"show":      "SHOW",
			"":          "",
		}
		for in, want := range cases {
			if got := firstWord(in); got != want {
				t.Errorf("firstWord(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("parseTime layouts", func(t *testing.T) {
		want := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
		for _, s := range []string{
			"20260603 10:23:45",
			"2026-06-03 10:23:45",
			"2026-06-03T10:23:45Z",
			"2026-06-03T10:23:45.000000Z",
		} {
			got, ok := parseTime(s, mariaTimeLayouts)
			if !ok || !got.Equal(want) || got.Location() != time.UTC {
				t.Errorf("parseTime(%q) = (%v, %v), want %v UTC", s, got, ok, want)
			}
		}
		if _, ok := parseTime("invalid", mariaTimeLayouts); ok {
			t.Error("parseTime(invalid) = ok, want false")
		}
	})
}

func TestMySQLAuditBuildEdgesCoverage(t *testing.T) {
	s := &Source{shared: identity.ParseSharedAccounts("shared_user")}

	t.Run("buildAuditEdge skips invalid and non-data events", func(t *testing.T) {
		skips := []struct {
			name string
			ev   mariaEvent
		}{
			{"empty user", mariaEvent{timestamp: "20260603 10:23:45", operation: "READ", database: "db", object: "tbl"}},
			{"bad timestamp", mariaEvent{timestamp: "nope", user: "u", operation: "READ", database: "db", object: "tbl"}},
			{"table op empty object", mariaEvent{timestamp: "20260603 10:23:45", user: "u", operation: "READ", database: "db", object: "``"}},
			{"query op empty db", mariaEvent{timestamp: "20260603 10:23:45", user: "u", operation: "QUERY_DML", database: "", object: "SELECT 1"}},
			{"connect op", mariaEvent{timestamp: "20260603 10:23:45", user: "u", operation: "CONNECT", database: "db"}},
		}
		for _, tc := range skips {
			t.Run(tc.name, func(t *testing.T) {
				if _, ok := s.buildAuditEdge(tc.ev); ok {
					t.Errorf("expected ok=false for %+v", tc.ev)
				}
			})
		}
	})

	t.Run("buildAuditEdge table without host or db and shared account", func(t *testing.T) {
		edge, ok := s.buildAuditEdge(mariaEvent{
			timestamp: "20260603 10:23:45",
			user:      "shared_user",
			host:      "",
			operation: "WRITE",
			database:  "",
			object:    "`orders`",
		})
		if !ok {
			t.Fatal("expected ok=true")
		}
		if edge.OriginRef != "shared_user" || edge.ResourceKind != "mysql.table" || edge.ResourceRef != "orders" {
			t.Errorf("unexpected edge: %+v", edge)
		}
		if edge.Mode != model.ModeWrite || edge.Confidence != model.ConfidenceApproximate {
			t.Errorf("mode=%q conf=%q, want write / approximate", edge.Mode, edge.Confidence)
		}
	})

	t.Run("buildGeneralEdge skips unattributed or bad timestamp", func(t *testing.T) {
		validEntry := genEntry{timestamp: "2026-06-03T10:23:45Z", connID: "1", command: "Query", argument: "SELECT 1"}
		if _, ok := s.buildGeneralEdge(validEntry, genConn{userHost: "", db: "sales"}); ok {
			t.Error("expected ok=false for empty userHost")
		}
		if _, ok := s.buildGeneralEdge(validEntry, genConn{userHost: "u@h", db: ""}); ok {
			t.Error("expected ok=false for empty db")
		}
		badTS := genEntry{timestamp: "bad", connID: "1", command: "Query", argument: "SELECT 1"}
		if _, ok := s.buildGeneralEdge(badTS, genConn{userHost: "u@h", db: "sales"}); ok {
			t.Error("expected ok=false for bad timestamp")
		}
		edge, ok := s.buildGeneralEdge(validEntry, genConn{userHost: "shared_user@10.0.0.1", db: "sales"})
		if !ok {
			t.Fatal("expected ok=true for valid general edge")
		}
		if edge.Confidence != model.ConfidenceApproximate || edge.ToolRef != "SELECT" || edge.Mode != model.ModeRead {
			t.Errorf("unexpected general edge: %+v", edge)
		}
	})
}
