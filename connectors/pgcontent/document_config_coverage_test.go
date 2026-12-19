// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pgcontent

import (
	"testing"
	"time"
)

func TestParseTimeoutAndMaxRowsTable(t *testing.T) {
	timeoutCases := []struct {
		name    string
		in      string
		want    time.Duration
		wantErr bool
	}{
		{name: "empty uses default", in: "", want: defaultStatementTimeout},
		{name: "valid duration", in: "15s", want: 15 * time.Second},
		{name: "zero errors", in: "0s", wantErr: true},
		{name: "negative errors", in: "-2s", wantErr: true},
		{name: "invalid syntax errors", in: "not-a-duration", wantErr: true},
	}
	for _, tc := range timeoutCases {
		t.Run("timeout/"+tc.name, func(t *testing.T) {
			got, err := parseTimeout(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("parseTimeout(%q) = (%v, %v), want (%v, nil)", tc.in, got, err, tc.want)
			}
		})
	}

	maxRowCases := []struct {
		name    string
		in      string
		want    int
		wantErr bool
	}{
		{name: "empty uses default", in: "", want: defaultMaxRows},
		{name: "valid integer", in: "250", want: 250},
		{name: "above ceiling clamped", in: "99999999", want: maxRowsCeiling},
		{name: "zero errors", in: "0", wantErr: true},
		{name: "negative errors", in: "-10", wantErr: true},
		{name: "non-numeric errors", in: "abc", wantErr: true},
	}
	for _, tc := range maxRowCases {
		t.Run("maxRows/"+tc.name, func(t *testing.T) {
			got, err := parseMaxRows(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %d", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("parseMaxRows(%q) = (%d, %v), want (%d, nil)", tc.in, got, err, tc.want)
			}
		})
	}
}

func TestNormalizeModeOrDefaultSplitListTable(t *testing.T) {
	modeCases := []struct {
		name string
		in   string
		want string
	}{
		{name: "live lowercase", in: "live", want: modeLive},
		{name: "live uppercase with spaces", in: "  LIVE  ", want: modeLive},
		{name: "export explicit", in: "export", want: modeExport},
		{name: "empty defaults to export", in: "", want: modeExport},
		{name: "unknown defaults to export", in: "streaming", want: modeExport},
	}
	for _, tc := range modeCases {
		t.Run("mode/"+tc.name, func(t *testing.T) {
			if got := normalizeMode(tc.in); got != tc.want {
				t.Fatalf("normalizeMode(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	if got := orDefault("", "fallback"); got != "fallback" {
		t.Fatalf("orDefault empty = %q, want fallback", got)
	}
	if got := orDefault("explicit", "fallback"); got != "explicit" {
		t.Fatalf("orDefault non-empty = %q, want explicit", got)
	}

	if got := splitList(""); got != nil {
		t.Fatalf("splitList empty = %v, want nil", got)
	}
	gotList := splitList(" id , , body, title , ")
	wantList := []string{"id", "body", "title"}
	if len(gotList) != len(wantList) {
		t.Fatalf("splitList = %v, want %v", gotList, wantList)
	}
	for i := range wantList {
		if gotList[i] != wantList[i] {
			t.Errorf("splitList[%d] = %q, want %q", i, gotList[i], wantList[i])
		}
	}
}

func TestSelectColumnsDeduplication(t *testing.T) {
	sc := &sourceConfig{
		keyColumns:   []string{"id", "tenant"},
		bodyColumns:  []string{"summary", "detail"},
		titleColumn:  "summary", // overlaps with bodyColumns
		updatedAtCol: "updated_at",
		aclColumns:   []string{"tenant", "owner_group"}, // tenant overlaps with keyColumns
		classColumn:  "sensitivity",
		sensitiveCol: []string{"ssn", "detail"}, // detail overlaps with bodyColumns
		metadataCol:  []string{"region", "id"},  // id overlaps with keyColumns
	}

	got := sc.selectColumns()
	want := []string{"id", "tenant", "summary", "detail", "updated_at", "owner_group", "sensitivity", "ssn", "region"}
	if len(got) != len(want) {
		t.Fatalf("selectColumns() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("selectColumns()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestDecodeKeysErrorsTable(t *testing.T) {
	sc := &sourceConfig{
		schema:     "public",
		table:      "docs",
		keyColumns: []string{"tenant", "id"},
	}

	// Round-trip keys containing delimiter characters.
	r := row{"tenant": "acme/eu#1", "id": "doc:42"}
	id := sc.docID(r)
	keys, err := sc.decodeKeys(id)
	if err != nil {
		t.Fatalf("decodeKeys(%q): %v", id, err)
	}
	if len(keys) != 2 || keys[0] != "acme/eu#1" || keys[1] != "doc:42" {
		t.Fatalf("decodeKeys(%q) = %v, want [acme/eu#1 doc:42]", id, keys)
	}

	errCases := []struct {
		name  string
		docID string
	}{
		{name: "missing hash separator", docID: "postgres:public.docs/a/b"},
		{name: "wrong number of key parts", docID: "postgres:public.docs#onlyone"},
		{name: "invalid percent escape", docID: "postgres:public.docs#acme/%ZZ"},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := sc.decodeKeys(tc.docID); err == nil {
				t.Fatalf("expected error for %q, got %v", tc.docID, got)
			}
		})
	}
}

func TestContainerBodyTitleACLAndLabels(t *testing.T) {
	containerCases := []struct {
		name string
		sc   sourceConfig
		want string
	}{
		{name: "explicit space_ref wins", sc: sourceConfig{spaceRef: "kb:finance", schema: "public", table: "docs"}, want: "kb:finance"},
		{name: "schema and table", sc: sourceConfig{schema: "app", table: "articles"}, want: "postgres:app.articles"},
		{name: "query fallback", sc: sourceConfig{schema: "app", query: "SELECT 1"}, want: "postgres:app.query"},
	}
	for _, tc := range containerCases {
		t.Run("container/"+tc.name, func(t *testing.T) {
			if got := tc.sc.container(); got != tc.want {
				t.Fatalf("container() = %q, want %q", got, tc.want)
			}
		})
	}

	scSingle := &sourceConfig{
		schema:      "public",
		table:       "notes",
		keyColumns:  []string{"id"},
		bodyColumns: []string{"content"},
		contentType: "text/markdown",
	}
	rSingle := row{"id": "1", "content": "verbatim body"}
	if got := scSingle.body(rSingle); got != "verbatim body" {
		t.Fatalf("single-column body = %q, want verbatim body", got)
	}
	docRef := scSingle.docRef(rSingle)
	if docRef.Title != docRef.DocID || docRef.ContentType != "text/markdown" {
		t.Fatalf("unexpected docRef: %#v", docRef)
	}

	scMulti := &sourceConfig{
		schema:       "public",
		table:        "tickets",
		keyColumns:   []string{"id"},
		bodyColumns:  []string{"subject", "empty_col", "details"},
		titleColumn:  "subject",
		aclColumns:   []string{"team", "blank_acl"},
		aclPrefix:    "group:",
		sensitiveCol: []string{"email", "phone"},
		sensitiveLbl: "pii",
		metadataCol:  []string{"env", "blank_meta"},
	}
	rMulti := row{
		"id":         "42",
		"subject":    "Outage",
		"empty_col":  "",
		"details":    "DB failover",
		"team":       "sre",
		"blank_acl":  "   ",
		"email":      "ops@example.com",
		"phone":      "",
		"env":        "prod",
		"blank_meta": "",
	}
	wantBody := "subject: Outage\n\ndetails: DB failover"
	if got := scMulti.body(rMulti); got != wantBody {
		t.Fatalf("multi-column body = %q, want %q", got, wantBody)
	}
	if got := scMulti.acl(rMulti); len(got) != 1 || got[0] != "group:sre" {
		t.Fatalf("acl = %v, want [group:sre]", got)
	}
	if got := scMulti.externalLabels(rMulti); len(got) != 1 || got[0] != "pii:email" {
		t.Fatalf("externalLabels = %v, want [pii:email]", got)
	}
	attrs := scMulti.attributes(rMulti)
	if attrs["schema"] != "public" || attrs["table"] != "tickets" || attrs["env"] != "prod" {
		t.Fatalf("unexpected attributes: %#v", attrs)
	}
	if _, hasBlank := attrs["blank_meta"]; hasBlank {
		t.Errorf("blank metadata column should not be included")
	}
}

func TestParseTimestampTable(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		wantZero bool
		wantYear int
	}{
		{name: "RFC3339Nano", in: "2026-06-15T14:30:05.123456789Z", wantYear: 2026},
		{name: "RFC3339", in: "2026-06-15T14:30:05+02:00", wantYear: 2026},
		{name: "postgres with offset", in: "2026-06-15 14:30:05.123456+00", wantYear: 2026},
		{name: "postgres microsec", in: "2026-06-15 14:30:05.5", wantYear: 2026},
		{name: "datetime", in: "2026-06-15 14:30:05", wantYear: 2026},
		{name: "date only", in: "2026-06-15", wantYear: 2026},
		{name: "blank", in: "   ", wantZero: true},
		{name: "unparseable", in: "yesterday", wantZero: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseTimestamp(tc.in)
			if tc.wantZero {
				if !got.IsZero() {
					t.Fatalf("parseTimestamp(%q) = %v, want zero", tc.in, got)
				}
				return
			}
			if got.IsZero() || got.Year() != tc.wantYear || got.Location() != time.UTC {
				t.Fatalf("parseTimestamp(%q) = %v, want UTC year %d", tc.in, got, tc.wantYear)
			}
		})
	}
}
