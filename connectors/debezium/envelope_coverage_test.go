// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package debezium

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestParseChangeCoverage(t *testing.T) {
	tests := []struct {
		name      string
		raw       []byte
		wantOK    bool
		wantOp    string
		wantTable string
		wantTS    int64
	}{
		{name: "empty_tombstone", raw: nil, wantOK: false},
		{name: "invalid_json", raw: []byte("{not-json"), wantOK: false},
		{name: "missing_op", raw: []byte(`{"source":{"connector":"postgresql","table":"users"}}`), wantOK: false},
		{
			name:      "mongodb_collection_fallback_and_source_ts",
			raw:       []byte(`{"op":"c","source":{"connector":"mongodb","name":"atlas","db":"app","collection":"events","ts_ms":1717670005000}}`),
			wantOK:    true,
			wantOp:    opCreate,
			wantTable: "events",
			wantTS:    1717670005000,
		},
		{
			name:      "schema_payload_wrapper_prefers_envelope_ts",
			raw:       []byte(`{"schema":{"type":"struct"},"payload":{"op":"r","ts_ms":1717670009999,"source":{"connector":"postgresql","name":"pg1","db":"core","schema":"public","table":"accounts","ts_ms":1717670000000}}}`),
			wantOK:    true,
			wantOp:    opRead,
			wantTable: "accounts",
			wantTS:    1717670009999,
		},
		{
			name:   "wrapper_with_malformed_payload",
			raw:    []byte(`{"payload":"not-an-object"}`),
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseChange(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("parseChange() ok = %v, want %v (change=%+v)", ok, tc.wantOK, got)
			}
			if !tc.wantOK {
				return
			}
			if got.Op != tc.wantOp || got.Table != tc.wantTable || got.TSMs != tc.wantTS {
				t.Errorf("parseChange() = %+v, want op=%q table=%q ts=%d", got, tc.wantOp, tc.wantTable, tc.wantTS)
			}
		})
	}
}

func TestModeForOpCoverage(t *testing.T) {
	tests := []struct {
		op   string
		want model.AccessMode
	}{
		{op: opRead, want: model.ModeRead},
		{op: opCreate, want: model.ModeWrite},
		{op: opUpdate, want: model.ModeWrite},
		{op: opDelete, want: model.ModeWrite},
		{op: opTruncate, want: model.ModeWrite},
		{op: opMessage, want: model.ModeUnknown},
		{op: "", want: model.ModeUnknown},
		{op: "unknown", want: model.ModeUnknown},
	}

	for _, tc := range tests {
		t.Run("op_"+tc.op, func(t *testing.T) {
			if got := modeForOp(tc.op); got != tc.want {
				t.Errorf("modeForOp(%q) = %q, want %q", tc.op, got, tc.want)
			}
		})
	}
}

func TestChangeTableRefCoverage(t *testing.T) {
	tests := []struct {
		name string
		ch   change
		want string
	}{
		{name: "db_schema_table", ch: change{DB: "shop", Schema: "public", Table: "orders"}, want: "shop.public.orders"},
		{name: "db_table_mysql", ch: change{DB: "sales", Table: "invoices"}, want: "sales.invoices"},
		{name: "schema_table_only", ch: change{Schema: "audit", Table: "events"}, want: "audit.events"},
		{name: "table_only", ch: change{Table: "items"}, want: "items"},
		{name: "all_empty", ch: change{}, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ch.tableRef(); got != tc.want {
				t.Errorf("tableRef() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChangeSourceRefCoverage(t *testing.T) {
	tests := []struct {
		name string
		ch   change
		want string
	}{
		{name: "connector_and_server", ch: change{Connector: "postgresql", Server: "prod-db"}, want: "postgresql:prod-db"},
		{name: "server_only", ch: change{Server: "prod-db"}, want: "prod-db"},
		{name: "connector_only", ch: change{Connector: "mysql"}, want: "mysql"},
		{name: "fallback_default", ch: change{}, want: "debezium"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ch.sourceRef(); got != tc.want {
				t.Errorf("sourceRef() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChangeEdgesCoverage(t *testing.T) {
	at := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		ch       change
		wantLen  int
		wantMode model.AccessMode
		wantOrig string
		wantRes  string
	}{
		{
			name:    "message_op_yields_no_edges",
			ch:      change{Op: opMessage, Connector: "postgresql", Server: "pg1", Table: "t"},
			wantLen: 0,
		},
		{
			name:    "empty_table_yields_no_edges",
			ch:      change{Op: opCreate, Connector: "postgresql", Server: "pg1"},
			wantLen: 0,
		},
		{
			name:     "snapshot_read_emits_read_edge",
			ch:       change{Op: opRead, Connector: "postgresql", Server: "pg1", DB: "app", Schema: "public", Table: "users"},
			wantLen:  1,
			wantMode: model.ModeRead,
			wantOrig: "postgresql:pg1",
			wantRes:  "app.public.users",
		},
		{
			name:     "truncate_emits_write_edge",
			ch:       change{Op: opTruncate, Server: "erp", DB: "fin", Table: "ledger"},
			wantLen:  1,
			wantMode: model.ModeWrite,
			wantOrig: "erp",
			wantRes:  "fin.ledger",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			edges := tc.ch.edges(at)
			if len(edges) != tc.wantLen {
				t.Fatalf("edges() len = %d, want %d (%+v)", len(edges), tc.wantLen, edges)
			}
			if tc.wantLen == 0 {
				return
			}
			e := edges[0]
			if e.OriginKind != kindCDCSource || e.OriginRef != tc.wantOrig {
				t.Errorf("origin = (%q, %q), want (%q, %q)", e.OriginKind, e.OriginRef, kindCDCSource, tc.wantOrig)
			}
			if e.ResourceKind != kindCDCTable || e.ResourceRef != tc.wantRes {
				t.Errorf("resource = (%q, %q), want (%q, %q)", e.ResourceKind, e.ResourceRef, kindCDCTable, tc.wantRes)
			}
			if e.Mode != tc.wantMode || e.Confidence != model.ConfidenceApproximate || e.ToolRef != tc.ch.Op || !e.ObservedAt.Equal(at) {
				t.Errorf("unexpected edge metadata: %+v", e)
			}
		})
	}
}
