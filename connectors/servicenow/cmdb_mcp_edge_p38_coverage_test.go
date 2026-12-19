// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package servicenow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

const p38SysID1 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const p38SysID2 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

type p38CMDBSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p38CMDBSink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := o.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestServiceNowCMDBClientValidationP38(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]string
		wantErr  string
	}{
		{
			name:     "invalid URL with query",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.test/?a=1", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid instance URL",
		},
		{
			name:     "plain HTTP non-loopback rejected",
			settings: map[string]string{cfgInstanceURL: "http://inst.example.test", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "TLS is required",
		},
		{
			name:     "invalid source_ref rejected",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.test", "source_ref": "bad ref!", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid source or resource identifier",
		},
		{
			name:     "invalid sys_id rejected",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.test", "sys_id": "not-32-hex", cfgUsername: "u", cfgPassword: "p"},
			wantErr:  "invalid source or resource identifier",
		},
		{
			name:     "basic auth missing password or colon in username",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.test", cfgAuthMode: authBasic, cfgUsername: "bad:user", cfgPassword: "p"},
			wantErr:  "basic credentials are required",
		},
		{
			name:     "bearer auth newline rejected",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.test", cfgAuthMode: authBearer, cfgToken: "tok\n"},
			wantErr:  "bearer credential is required",
		},
		{
			name:     "unsupported auth mode",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.test", cfgAuthMode: "oauth"},
			wantErr:  "invalid authentication mode",
		},
		{
			name:     "page_size out of range",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.test", cfgUsername: "u", cfgPassword: "p", "page_size": "1001"},
			wantErr:  "invalid collection bounds",
		},
		{
			name:     "max_pages out of range",
			settings: map[string]string{cfgInstanceURL: "https://inst.example.test", cfgUsername: "u", cfgPassword: "p", "max_pages": "0"},
			wantErr:  "invalid collection bounds",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newCMDBClient(sdk.Config{Settings: tc.settings})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("newCMDBClient err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestServiceNowCMDBGatherEdgeCasesP38(t *testing.T) {
	// Unopened source returns error.
	unopened := NewCMDBSource()
	if err := unopened.Gather(context.Background(), &p38CMDBSink{}); err == nil {
		t.Fatal("expected error when Gather called before Open")
	}

	// Duplicate sys_id across pages is rejected.
	t.Run("duplicate resource rejected", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Total-Count", "2")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]string{
					{"sys_id": p38SysID1, "name": "srv-1", "sys_class_name": "cmdb_ci_server", "sys_updated_on": "2026-07-01 10:00:00"},
				},
			})
		}))
		defer srv.Close()

		src := NewCMDBSource()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgInstanceURL: srv.URL,
			cfgAuthMode:    authBasic,
			cfgUsername:    "svc",
			cfgPassword:    "pass",
			"page_size":    "1",
			"max_pages":    "3",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = src.Close(context.Background()) }()

		err := src.Gather(context.Background(), &p38CMDBSink{})
		if err == nil || !strings.Contains(err.Error(), "duplicate resource") {
			t.Fatalf("expected duplicate resource error, got %v", err)
		}
	})

	// Changing X-Total-Count mid-collection is rejected.
	t.Run("changing total count rejected", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("sysparm_offset") == "0" {
				w.Header().Set("X-Total-Count", "2")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"result": []map[string]string{
						{"sys_id": p38SysID1, "name": "srv-1", "sys_class_name": "cmdb_ci_server", "sys_updated_on": "2026-07-01 10:00:00"},
					},
				})
				return
			}
			w.Header().Set("X-Total-Count", "3")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]string{
					{"sys_id": p38SysID2, "name": "srv-2", "sys_class_name": "cmdb_ci_server", "sys_updated_on": "2026-07-01 10:00:00"},
				},
			})
		}))
		defer srv.Close()

		src := NewCMDBSource()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgInstanceURL: srv.URL,
			cfgAuthMode:    authBearer,
			cfgToken:       "tok-1",
			"page_size":    "1",
			"max_pages":    "3",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = src.Close(context.Background()) }()

		err := src.Gather(context.Background(), &p38CMDBSink{})
		if err == nil || !strings.Contains(err.Error(), "incomplete or changing collection") {
			t.Fatalf("expected changing collection error, got %v", err)
		}
	})

	// Sink emission error propagates.
	t.Run("sink error propagates", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Total-Count", "1")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]string{
					{"sys_id": p38SysID1, "name": "srv-1", "sys_class_name": "cmdb_ci_server", "sys_updated_on": "2026-07-01 10:00:00"},
				},
			})
		}))
		defer srv.Close()

		src := NewCMDBSource()
		if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgInstanceURL: srv.URL,
			cfgAuthMode:    authBearer,
			cfgToken:       "tok-1",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = src.Close(context.Background()) }()

		wantErr := errors.New("sink error")
		if err := src.Gather(context.Background(), &p38CMDBSink{err: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather err = %v, want %v", err, wantErr)
		}
	})
}

func TestServiceNowCMDBReaderAndMCPProtocolP38(t *testing.T) {
	// NewCMDBReader requires sys_id.
	if _, err := NewCMDBReader(sdk.Config{Settings: map[string]string{
		cfgInstanceURL: "https://inst.example.test",
		cfgAuthMode:    authBearer,
		cfgToken:       "tok",
	}}); err == nil || !strings.Contains(err.Error(), "configure one resource identifier") {
		t.Fatalf("expected missing sys_id error, got %v", err)
	}

	// Mismatched sys_id returned by server is rejected.
	t.Run("unexpected resource identifier", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]string{
					"sys_id":         p38SysID2,
					"name":           "wrong-srv",
					"sys_class_name": "cmdb_ci_server",
					"sys_updated_on": "2026-07-01 10:00:00",
				},
			})
		}))
		defer srv.Close()

		reader, err := NewCMDBReader(sdk.Config{Settings: map[string]string{
			cfgInstanceURL: srv.URL,
			cfgAuthMode:    authBearer,
			cfgToken:       "tok",
			"sys_id":       p38SysID1,
		}})
		if err != nil {
			t.Fatalf("NewCMDBReader: %v", err)
		}
		if _, err := reader.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "unexpected resource identifier") {
			t.Fatalf("expected unexpected resource identifier error, got %v", err)
		}
	})

	// MCP stdio protocol: invalid JSON, notification ignored, tools/list before init,
	// initialize, ping, tools/list, tools/call with invalid args, unknown method, tools/call success.
	t.Run("ServeCMDBMCP protocol matrix", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": map[string]string{
					"sys_id":         p38SysID1,
					"name":           "app-db-01",
					"sys_class_name": "cmdb_ci_db_instance",
					"sys_updated_on": "2026-07-01 10:00:00",
				},
			})
		}))
		defer srv.Close()

		reader, err := NewCMDBReader(sdk.Config{Settings: map[string]string{
			cfgInstanceURL: srv.URL,
			cfgAuthMode:    authBearer,
			cfgToken:       "tok",
			"sys_id":       p38SysID1,
		}})
		if err != nil {
			t.Fatalf("NewCMDBReader: %v", err)
		}

		inputLines := strings.Join([]string{
			`not-json`,
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
			`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
			`{"jsonrpc":"2.0","id":2,"method":"initialize"}`,
			`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
			`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`,
			`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"read_cmdb_resource","arguments":{"extra":1}}}`,
			`{"jsonrpc":"2.0","id":6,"method":"unknown/method"}`,
			`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"read_cmdb_resource","arguments":{}}}`,
		}, "\n") + "\n"

		var out bytes.Buffer
		if err := reader.ServeCMDBMCP(context.Background(), strings.NewReader(inputLines), &out); err != nil {
			t.Fatalf("ServeCMDBMCP: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		// 9 inputs minus 1 notification = 8 responses.
		if len(lines) != 8 {
			t.Fatalf("got %d responses, want 8:\n%s", len(lines), out.String())
		}
		if !strings.Contains(lines[0], "-32600") {
			t.Errorf("line[0] expected invalid request -32600, got %s", lines[0])
		}
		if !strings.Contains(lines[1], "Initialize the adapter first") {
			t.Errorf("line[1] expected uninitialized error, got %s", lines[1])
		}
		if !strings.Contains(lines[2], "olivares-servicenow-cmdb") {
			t.Errorf("line[2] expected initialize result, got %s", lines[2])
		}
		if !strings.Contains(lines[4], "read_cmdb_resource") {
			t.Errorf("line[4] expected tools/list result, got %s", lines[4])
		}
		if !strings.Contains(lines[5], "-32602") {
			t.Errorf("line[5] expected invalid params -32602, got %s", lines[5])
		}
		if !strings.Contains(lines[6], "-32601") {
			t.Errorf("line[6] expected method not found -32601, got %s", lines[6])
		}
		if !strings.Contains(lines[7], "app-db-01") || !strings.Contains(lines[7], `"isError":false`) {
			t.Errorf("line[7] expected successful tools/call, got %s", lines[7])
		}
	})
}

func TestServiceNowDecodeCMDBResourceErrorsP38(t *testing.T) {
	if _, err := decodeCMDBResource(json.RawMessage(`{"sys_id":"short","name":"a","sys_class_name":"c","sys_updated_on":"2026-07-01 00:00:00"}`)); err == nil {
		t.Error("expected error for invalid sys_id")
	}
	if _, err := decodeCMDBResource(json.RawMessage(`{"sys_id":"` + p38SysID1 + `","name":"a","sys_class_name":"cmdb_ci","sys_updated_on":"bad-time"}`)); err == nil || !strings.Contains(err.Error(), "invalid resource update time") {
		t.Errorf("expected invalid update time error, got %v", err)
	}
	if d := NewCMDBSource().Descriptor(); d.Name != "olivares.servicenow.cmdb" || d.APIVersion != sdk.APIVersion {
		t.Errorf("unexpected descriptor: %+v", d)
	}
}
