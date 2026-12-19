// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package oasf

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func validOASFRecord() Record {
	return Record{
		Authors:       []string{"alice@example.com"},
		CreatedAt:     "2026-06-11T12:00:00Z",
		Description:   "Triage assistant agent",
		Name:          "triage-bot",
		SchemaVersion: SchemaVersion,
		Skills:        []Skill{{ID: 101, Name: "incident_triage"}},
		Version:       "1.2.3",
	}
}

func TestRecordRefAndValidateReasonCoverage(t *testing.T) {
	base := validOASFRecord()
	if got := base.Ref(); got != "oasf:triage-bot@1.2.3" {
		t.Errorf("Ref() = %q, want oasf:triage-bot@1.2.3", got)
	}
	if reason := base.validateReason(); reason != "" {
		t.Errorf("valid record validateReason() = %q, want empty", reason)
	}

	tests := []struct {
		name   string
		mutate func(*Record)
		want   string
	}{
		{name: "missing name", mutate: func(r *Record) { r.Name = "  " }, want: "missing_name"},
		{name: "missing version", mutate: func(r *Record) { r.Version = "" }, want: "missing_version"},
		{name: "missing schema_version", mutate: func(r *Record) { r.SchemaVersion = "" }, want: "missing_schema_version"},
		{name: "missing description", mutate: func(r *Record) { r.Description = " " }, want: "missing_description"},
		{name: "missing authors", mutate: func(r *Record) { r.Authors = nil }, want: "missing_authors"},
		{name: "missing created_at", mutate: func(r *Record) { r.CreatedAt = "" }, want: "missing_created_at"},
		{name: "missing skills", mutate: func(r *Record) { r.Skills = nil }, want: "missing_skills"},
		{name: "bad created_at", mutate: func(r *Record) { r.CreatedAt = "2026-06-11" }, want: "created_at_not_rfc3339"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := validOASFRecord()
			tc.mutate(&rec)
			if got := rec.validateReason(); got != tc.want {
				t.Errorf("validateReason() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestImportExportAndParseRecordCoverage(t *testing.T) {
	rec := validOASFRecord()
	rec.SchemaVersion = ""
	raw, err := Export(rec)
	if err != nil {
		t.Fatalf("Export() unexpected error: %v", err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Errorf("Export() should end with trailing newline")
	}
	parsed, err := Import(raw)
	if err != nil {
		t.Fatalf("Import() unexpected error: %v", err)
	}
	if parsed.SchemaVersion != SchemaVersion || parsed.Ref() != "oasf:triage-bot@1.2.3" {
		t.Errorf("Import(Export(rec)) = %+v", parsed)
	}

	if _, err := Import([]byte(`{bad json`)); err == nil {
		t.Errorf("Import(bad json) expected error")
	}
	if _, err := Import([]byte(`{"name":"only-name"}`)); err == nil {
		t.Errorf("Import(incomplete) expected error")
	}

	parseTests := []struct {
		name        string
		raw         string
		wantReason  string
		wantName    string
		wantVersion string
	}{
		{
			name:       "not json",
			raw:        `not-a-json-object`,
			wantReason: "not_json",
		},
		{
			name:        "wrong field type salvages name and version",
			raw:         `{"name":"salvaged","version":"2.0.0","skills":"not-an-array"}`,
			wantReason:  "wrong_field_type",
			wantName:    "salvaged",
			wantVersion: "2.0.0",
		},
		{
			name:        "valid json missing required field",
			raw:         `{"name":"incomplete","version":"1.0.0"}`,
			wantReason:  "missing_schema_version",
			wantName:    "incomplete",
			wantVersion: "1.0.0",
		},
	}

	for _, tc := range parseTests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := parseRecord(json.RawMessage(tc.raw))
			if reason != tc.wantReason {
				t.Errorf("parseRecord() reason = %q, want %q", reason, tc.wantReason)
			}
			if got.Name != tc.wantName || got.Version != tc.wantVersion {
				t.Errorf("parseRecord() salvaged = (%q, %q), want (%q, %q)", got.Name, got.Version, tc.wantName, tc.wantVersion)
			}
		})
	}
}

func TestVerifiableCredentialAndParseBadgeCoverage(t *testing.T) {
	t.Run("recordRef object and quoted string forms", func(t *testing.T) {
		tests := []struct {
			name    string
			raw     string
			wantRef string
			wantOK  bool
		}{
			{
				name:    "object badge",
				raw:     `{"credentialSubject":{"badge":{"name":"agent-a","version":"1.0.0"}}}`,
				wantRef: "oasf:agent-a@1.0.0",
				wantOK:  true,
			},
			{
				name:    "json-quoted string badge",
				raw:     `{"credentialSubject":{"badge":"{\"name\":\"agent-b\",\"version\":\"2.1.0\"}"}}`,
				wantRef: "oasf:agent-b@2.1.0",
				wantOK:  true,
			},
			{
				name:   "missing version",
				raw:    `{"credentialSubject":{"badge":{"name":"agent-c"}}}`,
				wantOK: false,
			},
			{
				name:   "empty badge",
				raw:    `{"credentialSubject":{}}`,
				wantOK: false,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				vc, ok := parseVC([]byte(tc.raw))
				if !ok {
					t.Fatalf("parseVC() failed for %s", tc.raw)
				}
				ref, gotOK := vc.recordRef()
				if gotOK != tc.wantOK || ref != tc.wantRef {
					t.Errorf("recordRef() = (%q, %v), want (%q, %v)", ref, gotOK, tc.wantRef, tc.wantOK)
				}
			})
		}
	})

	t.Run("schemaTolerated", func(t *testing.T) {
		tests := []struct {
			name string
			raw  string
			want bool
		}{
			{name: "absent tolerated", raw: `{}`, want: true},
			{name: "null tolerated", raw: `{"credentialSchema":null}`, want: true},
			{name: "object current host", raw: `{"credentialSchema":{"id":"https://schema.oasf.outshift.com/1.0.0"}}`, want: true},
			{name: "object legacy host", raw: `{"credentialSchema":{"id":"https://schema.oasf.agntcy.org/1.0.0"}}`, want: true},
			{name: "array matching host", raw: `{"credentialSchema":[{"id":"https://other.example/x"},{"id":"https://schema.oasf.outshift.com/1.0.0"}]}`, want: true},
			{name: "array non-matching host", raw: `{"credentialSchema":[{"id":"https://other.example/x"}]}`, want: false},
			{name: "malformed schema", raw: `{"credentialSchema":123}`, want: false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				vc, ok := parseVC([]byte(tc.raw))
				if !ok {
					t.Fatalf("parseVC() failed")
				}
				if got := vc.schemaTolerated(); got != tc.want {
					t.Errorf("schemaTolerated() = %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("parseBadge invalid and embedded envelope paths", func(t *testing.T) {
		tests := []struct {
			name       string
			data       string
			wantStatus string
		}{
			{name: "empty body", data: "   ", wantStatus: badgeInvalid},
			{name: "malformed json object", data: "{bad", wantStatus: badgeInvalid},
			{name: "unknown envelope_type", data: `{"envelope_type":"UNKNOWN","value":{}}`, wantStatus: badgeInvalid},
			{name: "jose envelope with non-string value", data: `{"envelope_type":"JOSE","value":123}`, wantStatus: badgeInvalid},
			{name: "malformed json string", data: `"unterminated`, wantStatus: badgeInvalid},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				out, err := parseBadge(context.Background(), nil, []byte(tc.data), "file:test.badge")
				if err != nil {
					t.Fatalf("parseBadge() unexpected error: %v", err)
				}
				if out.status != tc.wantStatus {
					t.Errorf("parseBadge() status = %q, want %q", out.status, tc.wantStatus)
				}
			})
		}
	})
}
