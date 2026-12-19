// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package siemwire_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/siemwire"
)

func TestCatalogSurfaceSetsInvariantsCoverage(t *testing.T) {
	cases := []struct {
		name        string
		set         siemwire.FormatSet
		wantSurface string
		wantDefault siemwire.FormatToken
		wantCount   int
	}{
		{"ledger export", siemwire.LedgerExportFormats(), "ledger export", siemwire.TokenCEF, 7},
		{"ledger pull export", siemwire.LedgerPullExportFormats(), "ledger pull export", siemwire.TokenCEF, 9},
		{"eventing sink", siemwire.EventingSinkFormats(), "eventing sink", siemwire.TokenOCSF, 7},
		{"notification connector", siemwire.NotificationConnectorFormats(), "notification connector", siemwire.TokenJSON, 8},
		{"syslog connector", siemwire.SyslogConnectorFormats(), "syslog connector", siemwire.TokenSyslog, 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.set.Surface(); got != tc.wantSurface {
				t.Errorf("Surface() = %q, want %q", got, tc.wantSurface)
			}
			if got := tc.set.Default(); got != tc.wantDefault {
				t.Errorf("Default() = %q, want %q", got, tc.wantDefault)
			}
			if !tc.set.Valid(tc.set.Default()) {
				t.Errorf("Default() %q is not Valid() in its own set", tc.set.Default())
			}

			tokens := tc.set.Tokens()
			if len(tokens) != tc.wantCount {
				t.Fatalf("len(Tokens()) = %d, want %d", len(tokens), tc.wantCount)
			}

			seen := make(map[siemwire.FormatToken]struct{}, len(tokens))
			parts := make([]string, len(tokens))
			for i, tok := range tokens {
				if _, dup := seen[tok]; dup {
					t.Errorf("duplicate token %q in %s", tok, tc.name)
				}
				seen[tok] = struct{}{}
				parts[i] = string(tok)
				if !tc.set.Valid(tok) {
					t.Errorf("Valid(%q) = false, want true", tok)
				}
				if canon := siemwire.Canonical(tok); !tc.set.Valid(canon) {
					t.Errorf("Canonical(%q) = %q is not Valid() in %s", tok, canon, tc.name)
				}
			}

			wantList := strings.Join(parts, "|")
			if got := tc.set.List(); got != wantList {
				t.Errorf("List() = %q, want %q", got, wantList)
			}

			// Mutating the slice returned by Tokens() must not affect the set.
			origFirst := tokens[0]
			tokens[0] = siemwire.FormatToken("corrupted")
			if again := tc.set.Tokens(); again[0] != origFirst {
				t.Errorf("Tokens() returned aliased slice: got %q, want %q", again[0], origFirst)
			}

			for _, bad := range []siemwire.FormatToken{"", "CEF", " cef ", "ecs", "udm", "xml"} {
				if tc.set.Valid(bad) {
					t.Errorf("Valid(%q) = true in %s, want false", bad, tc.name)
				}
			}
		})
	}
}

func TestCatalogZeroFormatSetCoverage(t *testing.T) {
	var zero siemwire.FormatSet
	if zero.Surface() != "" {
		t.Errorf("zero.Surface() = %q, want empty", zero.Surface())
	}
	if zero.Default() != "" {
		t.Errorf("zero.Default() = %q, want empty", zero.Default())
	}
	if len(zero.Tokens()) != 0 {
		t.Errorf("len(zero.Tokens()) = %d, want 0", len(zero.Tokens()))
	}
	if zero.List() != "" {
		t.Errorf("zero.List() = %q, want empty", zero.List())
	}
	if zero.Valid(siemwire.TokenCEF) || zero.Valid("") {
		t.Errorf("zero.Valid() must return false")
	}
}

func TestCatalogCanonicalTableCoverage(t *testing.T) {
	cases := []struct {
		in   siemwire.FormatToken
		want siemwire.FormatToken
	}{
		{siemwire.TokenOTLPEnvelope, siemwire.TokenOTLP},
		{siemwire.TokenOTLP, siemwire.TokenOTLP},
		{siemwire.TokenOTLPLogRecord, siemwire.TokenOTLPLogRecord},
		{siemwire.TokenJSON, siemwire.TokenJSON},
		{siemwire.TokenCEF, siemwire.TokenCEF},
		{siemwire.TokenLEEF, siemwire.TokenLEEF},
		{siemwire.TokenSyslog, siemwire.TokenSyslog},
		{siemwire.TokenOCSF, siemwire.TokenOCSF},
		{siemwire.TokenASIM, siemwire.TokenASIM},
		{siemwire.TokenCSV, siemwire.TokenCSV},
		{"", ""},
		{"OTLP_ENVELOPE", "OTLP_ENVELOPE"},
		{" otlp_envelope ", " otlp_envelope "},
		{"unknown", "unknown"},
	}

	for _, tc := range cases {
		if got := siemwire.Canonical(tc.in); got != tc.want {
			t.Errorf("Canonical(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCatalogSurfaceBoundaryExclusionsCoverage(t *testing.T) {
	if siemwire.OCSFVersion != "1.8.0" {
		t.Errorf("OCSFVersion = %q, want 1.8.0", siemwire.OCSFVersion)
	}

	ledger := siemwire.LedgerExportFormats()
	pull := siemwire.LedgerPullExportFormats()
	sink := siemwire.EventingSinkFormats()
	notif := siemwire.NotificationConnectorFormats()
	syslog := siemwire.SyslogConnectorFormats()

	cases := []struct {
		name  string
		set   siemwire.FormatSet
		token siemwire.FormatToken
		want  bool
	}{
		{"csv on pull", pull, siemwire.TokenCSV, true},
		{"csv absent from ledger", ledger, siemwire.TokenCSV, false},
		{"csv absent from sink", sink, siemwire.TokenCSV, false},
		{"csv absent from notif", notif, siemwire.TokenCSV, false},
		{"csv absent from syslog", syslog, siemwire.TokenCSV, false},
		{"asim on notif", notif, siemwire.TokenASIM, true},
		{"asim absent from ledger", ledger, siemwire.TokenASIM, false},
		{"asim absent from sink", sink, siemwire.TokenASIM, false},
		{"asim absent from syslog", syslog, siemwire.TokenASIM, false},
		{"otlp_log_record on ledger", ledger, siemwire.TokenOTLPLogRecord, true},
		{"otlp_log_record on pull", pull, siemwire.TokenOTLPLogRecord, true},
		{"otlp_log_record absent from sink", sink, siemwire.TokenOTLPLogRecord, false},
		{"otlp_log_record absent from syslog", syslog, siemwire.TokenOTLPLogRecord, false},
		{"json absent from ledger", ledger, siemwire.TokenJSON, false},
		{"json absent from syslog", syslog, siemwire.TokenJSON, false},
		{"json on pull", pull, siemwire.TokenJSON, true},
		{"json on sink", sink, siemwire.TokenJSON, true},
		{"json on notif", notif, siemwire.TokenJSON, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.set.Valid(tc.token); got != tc.want {
				t.Errorf("%s.Valid(%q) = %v, want %v", tc.set.Surface(), tc.token, got, tc.want)
			}
		})
	}

	if !slices.Equal(syslog.Tokens(), []siemwire.FormatToken{siemwire.TokenSyslog, siemwire.TokenCEF, siemwire.TokenLEEF}) {
		t.Errorf("SyslogConnectorFormats().Tokens() = %v, unexpected order", syslog.Tokens())
	}
}
